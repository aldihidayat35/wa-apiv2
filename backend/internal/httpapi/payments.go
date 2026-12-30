package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func (s *Server) handleCreateInvoice(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		InvoiceType string `json:"invoice_type"` // dp | full | settlement | addon
		Amount      *int64 `json:"amount"`
		TTLHours    int    `json:"ttl_hours"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	invType := strings.ToLower(strings.TrimSpace(req.InvoiceType))
	if invType == "" {
		invType = "dp"
	}
	if invType != "dp" && invType != "full" && invType != "settlement" && invType != "addon" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_type"})
		return
	}

	ctx := r.Context()
	var netAmt, dpAmt, remAmt int64
	var quoteID *uuid.UUID
	var payStatus string
	err = s.pool.QueryRow(ctx, `
		SELECT net_amount, dp_amount, remaining_amount, active_quote_version_id, payment_status
		FROM orders WHERE id = $1
	`, orderID).Scan(&netAmt, &dpAmt, &remAmt, &quoteID, &payStatus)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "order_not_found"})
		return
	}

	var amount int64
	switch invType {
	case "dp":
		amount = dpAmt
	case "full":
		amount = netAmt
	case "settlement":
		amount = remAmt
	case "addon":
		if req.Amount != nil {
			amount = *req.Amount
		}
	}
	if amount <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "zero_invoice_disallowed", "message": "Tidak dapat membuat invoice Rp0 atau sisa tagihan sudah lunas"})
		return
	}

	// Reuse existing active non-expired invoice of same type & amount
	var exID uuid.UUID
	var exCode, exURL string
	err = s.pool.QueryRow(ctx, `
		SELECT id, invoice_code, payment_url FROM invoices
		WHERE order_id = $1 AND invoice_type = $2 AND amount = $3
		  AND status IN ('created','pending') AND (expires_at IS NULL OR expires_at > NOW())
		LIMIT 1
	`, orderID, invType, amount).Scan(&exID, &exCode, &exURL)
	if err == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"id": exID, "invoice_code": exCode, "invoice_type": invType,
			"amount": amount, "payment_url": exURL, "reused": true,
		})
		return
	}

	if req.TTLHours <= 0 {
		req.TTLHours = 24
	}
	invID := uuid.New()
	invCode := fmt.Sprintf("INV-%s-%s", strings.ToUpper(invType), strings.ToUpper(invID.String()[:6]))
	payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
	exp := time.Now().UTC().Add(time.Duration(req.TTLHours) * time.Hour)

	_, err = s.pool.Exec(ctx, `
		INSERT INTO invoices (id, order_id, quote_version_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending',$7,$8,$9)
	`, invID, orderID, quoteID, invCode, invType, amount, s.cfg.PaymentProvider, payURL, exp)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(ctx, actor, "invoice.created", "invoice", invID.String(), map[string]any{"order_id": orderID, "type": invType, "amount": amount})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": invID, "invoice_code": invCode, "invoice_type": invType,
		"amount": amount, "currency": "IDR", "status": "pending",
		"payment_url": payURL, "expires_at": exp, "reused": false,
	})
}

type paymentHookPayload struct {
	Provider        string `json:"provider"`
	ProviderEventID string `json:"provider_event_id"`
	ProviderTxRef   string `json:"provider_tx_ref"`
	InvoiceCode     string `json:"invoice_code"`
	Amount          int64  `json:"amount"`
	Currency        string `json:"currency"`
	Status          string `json:"status"` // paid | failed | expired
}

func (s *Server) handlePaymentWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "read_error"})
		return
	}
	sig := r.Header.Get("X-Payment-Signature")
	if !verifyHMACSHA256(s.cfg.PaymentWebhookSec, body, sig) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_signature", "message": "Signature callback pembayaran tidak valid"})
		return
	}

	var p paymentHookPayload
	if err := json.Unmarshal(body, &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	res, code, err := s.processPaymentCallback(r.Context(), p, body)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": "payment_failed", "message": err.Error()})
		return
	}
	writeJSON(w, code, res)
}

func (s *Server) handleConfirmManualPayment(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	invID, err := uuid.Parse(chi.URLParam(r, "invoice_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_invoice_id"})
		return
	}
	var req struct {
		Amount      int64  `json:"amount"`
		TransferRef string `json:"transfer_ref"`
		Notes       string `json:"notes"`
	}
	_ = readJSON(r, &req)

	var invCode, invStatus string
	var invAmount int64
	err = s.pool.QueryRow(r.Context(), `
		SELECT invoice_code, amount, status FROM invoices WHERE id=$1 AND order_id=$2
	`, invID, orderID).Scan(&invCode, &invAmount, &invStatus)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "invoice_not_found"})
		return
	}
	if invStatus == "paid" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "already_paid", "message": "Invoice ini sudah tercatat lunas"})
		return
	}
	amount := req.Amount
	if amount <= 0 {
		amount = invAmount
	}
	ref := strings.TrimSpace(req.TransferRef)
	if ref == "" {
		ref = fmt.Sprintf("TRF-MANUAL-%s", strings.ToUpper(uuid.NewString()[:8]))
	}
	p := paymentHookPayload{
		Provider:        "manual_transfer",
		ProviderEventID: "MANUAL-" + uuid.NewString(),
		ProviderTxRef:   ref,
		InvoiceCode:     invCode,
		Amount:          amount,
		Currency:        "IDR",
		Status:          "paid",
	}
	raw, _ := json.Marshal(map[string]any{
		"provider": p.Provider, "provider_event_id": p.ProviderEventID, "provider_tx_ref": ref,
		"invoice_code": invCode, "amount": amount, "currency": "IDR", "status": "paid",
		"confirmed_by": actor.UserID, "notes": strings.TrimSpace(req.Notes),
	})
	res, code, cbErr := s.processPaymentCallback(r.Context(), p, raw)
	if cbErr != nil {
		writeJSON(w, code, map[string]any{"error": "manual_confirm_failed", "message": cbErr.Error()})
		return
	}
	s.audit(r.Context(), actor, "payment.manual_confirmed", "invoice", invID.String(), map[string]any{"order_id": orderID, "invoice_code": invCode, "amount": amount, "transfer_ref": ref, "notes": req.Notes})
	if st, _ := res["order_status"].(string); st == "active" {
		_, _ = s.ensureOrderDeadlineAt(r.Context(), orderID)
		var bID uuid.UUID
		var oCode string
		_ = s.pool.QueryRow(r.Context(), `SELECT brand_id, order_code FROM orders WHERE id=$1`, orderID).Scan(&bID, &oCode)
		headline := "Closing Baru: " + oCode
		if dMap, ok := res["delivery"].(map[string]any); ok {
			if closed, _ := dMap["order_closed"].(bool); closed {
				headline = "Pesanan Selesai: " + oCode
			}
		}
		go s.sendOwnerPriorityQueueUpdate(context.Background(), bID, "", headline)
	}
	writeJSON(w, code, res)
}

const maxInvoicePreviewImages = 5
const maxInvoicePreviewBytes = 10 << 20 // 10 MB per screenshot

func normalizePreviewImageForGOWA(raw []byte, origName string) ([]byte, string, string, error) {
	if len(raw) == 0 {
		return nil, "", "", fmt.Errorf("file gambar kosong")
	}
	if len(raw) > maxInvoicePreviewBytes {
		return nil, "", "", fmt.Errorf("ukuran gambar SS melebihi 10 MB")
	}
	base := strings.TrimSpace(filepath.Base(origName))
	if base == "" || base == "." || base == "/" {
		base = "screenshot"
	}
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if stem == "" {
		stem = "screenshot"
	}
	mime := http.DetectContentType(raw)
	switch mime {
	case "image/png":
		return raw, stem + ".png", "image/png", nil
	case "image/jpeg":
		return raw, stem + ".jpg", "image/jpeg", nil
	}
	// Decode GIF/BMP/other standard formats and convert cleanly to PNG so GOWA v10.9.0 accepts them.
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, "", "", fmt.Errorf("format gambar tidak didukung atau rusak (gunakan PNG/JPG/WebP)")
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return nil, "", "", fmt.Errorf("gagal mengonversi gambar SS ke PNG: %v", err)
	}
	return out.Bytes(), stem + ".png", "image/png", nil
}

func (s *Server) handleSendInvoiceWA(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	invID, err := uuid.Parse(chi.URLParam(r, "invoice_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_invoice_id"})
		return
	}

	type previewImg struct {
		data     []byte
		filename string
		mime     string
	}
	var (
		msgInput       string
		previewCaption string
		sendQRISPtr    *bool
		deviceIDInput  string
		previewImages  []previewImg
	)

	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if perr := r.ParseMultipartForm(32 << 20); perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_multipart", "message": "Format unggahan tidak valid."})
			return
		}
		msgInput = r.FormValue("message")
		previewCaption = strings.TrimSpace(r.FormValue("preview_caption"))
		deviceIDInput = r.FormValue("device_id")
		if sq := strings.ToLower(strings.TrimSpace(r.FormValue("send_qris"))); sq != "" {
			b := sq == "true" || sq == "1" || sq == "yes"
			sendQRISPtr = &b
		}
		if r.MultipartForm != nil {
			files := r.MultipartForm.File["preview_images"]
			if len(files) > maxInvoicePreviewImages {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "too_many_preview_images", "message": fmt.Sprintf("Maksimal %d gambar SS per pengiriman.", maxInvoicePreviewImages)})
				return
			}
			for _, fh := range files {
				f, oerr := fh.Open()
				if oerr != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_preview_image", "message": "Gagal membaca file gambar SS."})
					return
				}
				raw, rerr := io.ReadAll(io.LimitReader(f, maxInvoicePreviewBytes+1))
				f.Close()
				if rerr != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_preview_image", "message": "Gagal membaca isi file gambar SS."})
					return
				}
				normBytes, normName, normMIME, nerr := normalizePreviewImageForGOWA(raw, fh.Filename)
				if nerr != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_preview_image", "message": nerr.Error()})
					return
				}
				previewImages = append(previewImages, previewImg{data: normBytes, filename: normName, mime: normMIME})
			}
		}
	} else {
		var req struct {
			Message        string `json:"message"`
			PreviewCaption string `json:"preview_caption"`
			SendQRIS       *bool  `json:"send_qris"`
			DeviceID       string `json:"device_id"`
		}
		_ = readJSON(r, &req)
		msgInput = req.Message
		previewCaption = strings.TrimSpace(req.PreviewCaption)
		sendQRISPtr = req.SendQRIS
		deviceIDInput = req.DeviceID
	}

	var orderBrandID uuid.UUID
	var invCode, invType, payURL, orderCode, waJID, custName string
	var amount int64
	err = s.pool.QueryRow(r.Context(), `
		SELECT o.brand_id, i.invoice_code, i.invoice_type, i.amount, i.payment_url, o.order_code, c.wa_jid, c.name
		FROM invoices i
		JOIN orders o ON o.id = i.order_id
		JOIN customers c ON c.id = o.customer_id
		WHERE i.id=$1 AND i.order_id=$2
	`, invID, orderID).Scan(&orderBrandID, &invCode, &invType, &amount, &payURL, &orderCode, &waJID, &custName)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "invoice_not_found"})
		return
	}

	qrisBrandID := orderBrandID
	qrisCfg := s.loadQRISConfig(r.Context(), orderBrandID)
	if strings.TrimSpace(qrisCfg.StaticPayload) == "" {
		qrisCfg = s.loadQRISConfig(r.Context())
		qrisBrandID = uuid.Nil
	}
	qrisReady := qrisCfg.Enabled && strings.TrimSpace(qrisCfg.StaticPayload) != ""
	useQRIS := qrisReady
	if sendQRISPtr != nil {
		if *sendQRISPtr && !qrisReady {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_not_configured", "message": "QRIS Dinamis belum diatur atau belum aktif di Pengaturan"})
			return
		}
		useQRIS = *sendQRISPtr
	}

	dev := strings.TrimSpace(deviceIDInput)
	live, isLiveGW := s.liveGOWA()
	if isLiveGW {
		dev = s.resolveLiveSendDevice(r.Context(), live, deviceIDInput)
	} else if dev == "" {
		dev = s.cfg.GowaDeviceID
	}

	sendImageToWA := func(imgBytes []byte, filename, mimeType, caption string) (string, error) {
		var gwMsgID string
		if isLiveGW {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("phone", waJID)
			if caption != "" {
				_ = mw.WriteField("caption", caption)
			}
			part, perr := createMultipartFileWithMIME(mw, "image", filename, mimeType)
			if perr != nil {
				return "", perr
			}
			if _, perr := part.Write(imgBytes); perr != nil {
				return "", perr
			}
			_ = mw.Close()
			code, raw, gwErr := live.ProxyMultipart(r.Context(), "/send/image", dev, mw.FormDataContentType(), &buf)
			if gwErr != nil {
				return "", gwErr
			}
			if code < 200 || code >= 300 {
				return "", fmt.Errorf("GOWA HTTP %d: %s", code, string(raw))
			}
			var parsed struct {
				Results struct {
					MessageID string `json:"message_id"`
				} `json:"results"`
			}
			_ = json.Unmarshal(raw, &parsed)
			gwMsgID = parsed.Results.MessageID
		} else {
			ext := filepath.Ext(filename)
			if ext == "" {
				ext = ".png"
			}
			tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("ping-%s-%d%s", invCode, time.Now().UnixNano(), ext))
			if werr := os.WriteFile(tmpPath, imgBytes, 0o600); werr != nil {
				return "", werr
			}
			defer os.Remove(tmpPath)
			resp, gwErr := s.gw.SendFile(r.Context(), gateway.SendFileRequest{
				To: waJID, FilePath: tmpPath, Filename: filename, Caption: caption, SendAs: "media",
			})
			if gwErr != nil {
				return "", gwErr
			}
			gwMsgID = resp.GatewayMessageID
		}
		if _, convID, cerr := s.ensureCustomerForJID(r.Context(), waJID, custName); cerr == nil && gwMsgID != "" {
			_, _ = s.pool.Exec(r.Context(), `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1,$2,$3,$4,'outbound','owner_ui','image',$5,'sent',NOW())
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, uuid.New(), convID, dev, gwMsgID, caption)
		}
		upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
			DeviceID: dev, ChatJID: waJID, MessageID: gwMsgID, SenderName: "Anda",
			IsFromMe: true, MediaType: "image", Filename: filename, Content: caption, MessageTime: time.Now(),
		})
		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{"event": "message", "device_id": dev, "chat_jid": waJID, "message_id": gwMsgID}}, "owner")
		}
		return gwMsgID, nil
	}

	// Step A: Send attached preview screenshots FIRST (with intro caption on image #1).
	previewMsgIDs := make([]string, 0, len(previewImages))
	if len(previewImages) > 0 {
		if previewCaption == "" {
			switch strings.ToLower(strings.TrimSpace(invType)) {
			case "settlement", "addon":
				previewCaption = "Tugasnya sudah selesai ya Kak 😊 Ini cuplikan/SS hasilnya."
			default:
				previewCaption = "Berikut cuplikan hasilnya ya Kak 😊"
			}
		}
		for i, pi := range previewImages {
			if i > 0 && isLiveGW {
				time.Sleep(500 * time.Millisecond)
			}
			capText := ""
			if i == 0 {
				capText = previewCaption
			}
			pid, perr := sendImageToWA(pi.data, pi.filename, pi.mime, capText)
			if perr != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": "send_preview_failed", "message": fmt.Sprintf("Gagal mengirim gambar SS #%d: %v", i+1, perr)})
				return
			}
			previewMsgIDs = append(previewMsgIDs, pid)
		}
		if isLiveGW {
			time.Sleep(900 * time.Millisecond)
		}
	}

	// Step B: Send Dynamic QRIS card or text invoice AFTER preview screenshots.
	msg := strings.TrimSpace(msgInput)
	if useQRIS {
		label := fmt.Sprintf("%s • %s", invCode, orderCode)
		var pngBytes []byte
		var qerr error
		if qrisBrandID != uuid.Nil {
			pngBytes, _, _, qerr = s.generateDynamicQRISCard(r.Context(), amount, label, qrisBrandID)
		} else {
			pngBytes, _, _, qerr = s.generateDynamicQRISCard(r.Context(), amount, label)
		}
		if qerr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_generate_failed", "message": qerr.Error()})
			return
		}
		if msg == "" {
			switch strings.ToLower(strings.TrimSpace(invType)) {
			case "settlement", "addon":
				msg = fmt.Sprintf("Silakan Kak payment sisanya sebesar %s ya 😊 Setelah terkonfirmasi, file hasilnya akan otomatis terkirim.", formatRupiahID(amount))
			case "dp":
				msg = fmt.Sprintf("Silakan Kak untuk DP sebesar %s ya 😊 Kalau sudah transfer, kabari kami saja.", formatRupiahID(amount))
			default:
				msg = fmt.Sprintf("Silakan Kak untuk pembayaran sebesar %s ya 😊 Kalau sudah transfer, kabari kami saja.", formatRupiahID(amount))
			}
		}
		filename := fmt.Sprintf("QRIS-%s.png", invCode)
		gwMsgID, gwErr := sendImageToWA(pngBytes, filename, "image/png", msg)
		if gwErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "send_failed", "message": gwErr.Error()})
			return
		}
		s.audit(r.Context(), actor, "invoice.sent_wa", "invoice", invID.String(), map[string]any{
			"order_id": orderID, "invoice_code": invCode, "gateway_message_id": gwMsgID, "with_qris": true,
			"preview_count": len(previewMsgIDs), "preview_message_ids": previewMsgIDs,
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "sent", "gateway_message_id": gwMsgID, "to": waJID, "with_qris": true,
			"preview_count": len(previewMsgIDs), "preview_message_ids": previewMsgIDs,
		})
		return
	}

	if msg == "" {
		switch strings.ToLower(strings.TrimSpace(invType)) {
		case "settlement", "addon":
			msg = fmt.Sprintf("Silakan Kak payment sisanya sebesar %s ya 😊 Setelah terkonfirmasi, file hasilnya akan otomatis terkirim.", formatRupiahID(amount))
		case "dp":
			msg = fmt.Sprintf("Silakan Kak untuk DP sebesar %s ya 😊 Kalau sudah transfer, kabari kami saja.", formatRupiahID(amount))
		default:
			msg = fmt.Sprintf("Silakan Kak untuk pembayaran sebesar %s ya 😊 Kalau sudah transfer, kabari kami saja.", formatRupiahID(amount))
		}
		if strings.TrimSpace(payURL) != "" {
			msg += "\n\nTautan: " + strings.TrimSpace(payURL)
		}
	}
	var textGWID string
	if isLiveGW {
		code, raw, gwErr := live.ProxyJSON(r.Context(), http.MethodPost, "/send/message", dev, map[string]any{
			"phone":   waJID,
			"message": msg,
		})
		if gwErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "send_failed", "message": gwErr.Error()})
			return
		}
		if code < 200 || code >= 300 {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "send_failed", "message": fmt.Sprintf("GOWA HTTP %d: %s", code, string(raw))})
			return
		}
		var parsed struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &parsed)
		textGWID = parsed.Results.MessageID
	} else {
		resp, gwErr := s.gw.SendText(r.Context(), gateway.SendTextRequest{To: waJID, Body: msg})
		if gwErr != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "send_failed", "message": gwErr.Error()})
			return
		}
		textGWID = resp.GatewayMessageID
	}
	// Persist sent message ID so GOWA echo does NOT trigger phone takeover
	if _, convID, cerr := s.ensureCustomerForJID(r.Context(), waJID, custName); cerr == nil && textGWID != "" {
		_, _ = s.pool.Exec(r.Context(), `
			INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
			VALUES ($1,$2,$3,$4,'outbound','owner_ui','text',$5,'sent',NOW())
			ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
		`, uuid.New(), convID, dev, textGWID, msg)
	}
	upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
		DeviceID: dev, ChatJID: waJID, MessageID: textGWID, SenderName: "Anda",
		IsFromMe: true, Content: msg, MessageTime: time.Now(),
	})
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{"event": "message", "device_id": dev, "chat_jid": waJID, "message_id": textGWID}}, "owner")
	}
	s.audit(r.Context(), actor, "invoice.sent_wa", "invoice", invID.String(), map[string]any{
		"order_id": orderID, "invoice_code": invCode, "gateway_message_id": textGWID, "with_qris": false,
		"preview_count": len(previewMsgIDs), "preview_message_ids": previewMsgIDs,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "sent", "gateway_message_id": textGWID, "to": waJID, "with_qris": false,
		"preview_count": len(previewMsgIDs), "preview_message_ids": previewMsgIDs,
	})
}

func (s *Server) processPaymentCallback(ctx context.Context, p paymentHookPayload, raw []byte) (map[string]any, int, error) {
	if p.Provider == "" {
		p.Provider = s.cfg.PaymentProvider
	}
	if p.ProviderEventID == "" || p.ProviderTxRef == "" || p.InvoiceCode == "" {
		return nil, http.StatusBadRequest, fmt.Errorf("provider_event_id, provider_tx_ref, dan invoice_code wajib diisi")
	}
	if strings.ToUpper(p.Currency) != "IDR" {
		return nil, http.StatusBadRequest, fmt.Errorf("mata uang harus IDR")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	defer tx.Rollback(ctx)

	// 1. Event-level idempotency (UNIQUE(provider, provider_event_id))
	tag, err := tx.Exec(ctx, `
		INSERT INTO provider_events (id, provider, provider_event_id, provider_tx_ref, event_type, payload, processing_status)
		VALUES ($1,$2,$3,$4,$5,$6,'processing')
		ON CONFLICT (provider, provider_event_id) DO NOTHING
	`, uuid.New(), p.Provider, p.ProviderEventID, p.ProviderTxRef, "payment."+p.Status, raw)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if tag.RowsAffected() == 0 {
		_ = tx.Commit(ctx)
		return map[string]any{"status": "duplicate_event_ignored", "provider_event_id": p.ProviderEventID}, http.StatusOK, nil
	}

	// 2. Lookup invoice
	var invID, orderID uuid.UUID
	var invAmount int64
	var invStatus, invType string
	var invExpires *time.Time
	err = tx.QueryRow(ctx, `
		SELECT id, order_id, amount, status, invoice_type, expires_at
		FROM invoices WHERE invoice_code = $1 FOR UPDATE
	`, p.InvoiceCode).Scan(&invID, &orderID, &invAmount, &invStatus, &invType, &invExpires)
	if err != nil {
		_, _ = tx.Exec(ctx, `UPDATE provider_events SET processing_status='invoice_not_found', processed_at=NOW() WHERE provider=$1 AND provider_event_id=$2`, p.Provider, p.ProviderEventID)
		_ = tx.Commit(ctx)
		return map[string]any{"status": "invoice_not_found", "queued_reconciliation": true}, http.StatusOK, nil
	}

	// 3. Transaction-level idempotency (same tx ref under different event ID!)
	var dupPayID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM payments WHERE provider=$1 AND provider_tx_ref=$2`, p.Provider, p.ProviderTxRef).Scan(&dupPayID); err == nil {
		_, _ = tx.Exec(ctx, `UPDATE provider_events SET processing_status='duplicate_tx_ignored', processed_at=NOW() WHERE provider=$1 AND provider_event_id=$2`, p.Provider, p.ProviderEventID)
		_ = tx.Commit(ctx)
		return map[string]any{"status": "duplicate_tx_ignored", "payment_id": dupPayID}, http.StatusOK, nil
	}

	// Lock order row for monotonic balance & status update (U08)
	var orderStatus, payStatus, orderTitle string
	var netAmt, dpAmt int64
	var custID, orderBrandID uuid.UUID
	err = tx.QueryRow(ctx, `
		SELECT customer_id, brand_id, title, status, payment_status, net_amount, dp_amount
		FROM orders WHERE id = $1 FOR UPDATE
	`, orderID).Scan(&custID, &orderBrandID, &orderTitle, &orderStatus, &payStatus, &netAmt, &dpAmt)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if orderBrandID == uuid.Nil {
		orderBrandID = defaultBrandID
	}

	if p.Status == "expired" || p.Status == "failed" {
		_, _ = tx.Exec(ctx, `UPDATE invoices SET status=$2, updated_at=NOW() WHERE id=$1 AND status NOT IN ('paid')`, invID, p.Status)
		_, _ = tx.Exec(ctx, `UPDATE provider_events SET processing_status='processed', processed_at=NOW() WHERE provider=$1 AND provider_event_id=$2`, p.Provider, p.ProviderEventID)
		_ = tx.Commit(ctx)
		return map[string]any{"status": p.Status, "invoice_code": p.InvoiceCode}, http.StatusOK, nil
	}

	// Determine payment classification
	classification := "verified"
	isExpired := invStatus == "expired" || (invExpires != nil && time.Now().UTC().After(*invExpires))
	if isExpired {
		classification = "needs_reconciliation"
	} else if p.Amount < invAmount {
		classification = "underpaid"
	} else if p.Amount > invAmount {
		classification = "overpaid"
	}

	payID := uuid.New()
	_, err = tx.Exec(ctx, `
		INSERT INTO payments (id, brand_id, invoice_id, order_id, provider, provider_tx_ref, amount, currency, status, paid_at)
		VALUES ($1,$8,$2,$3,$4,$5,$6,'IDR',$7,NOW())
	`, payID, invID, orderID, p.Provider, p.ProviderTxRef, p.Amount, classification, orderBrandID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}

	if classification != "verified" {
		_, _ = tx.Exec(ctx, `UPDATE provider_events SET processing_status=$3, processed_at=NOW() WHERE provider=$1 AND provider_event_id=$2`, p.Provider, p.ProviderEventID, classification)
		_ = tx.Commit(ctx)
		return map[string]any{
			"status":     classification,
			"payment_id": payID,
			"expected":   invAmount,
			"received":   p.Amount,
		}, http.StatusOK, nil
	}

	// Allocate verified payment once (UNIQUE(payment_id))
	_, err = tx.Exec(ctx, `
		INSERT INTO allocations (id, brand_id, payment_id, order_id, invoice_id, allocated_amount)
		VALUES ($1,$6,$2,$3,$4,$5)
	`, uuid.New(), payID, orderID, invID, p.Amount, orderBrandID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	_, _ = tx.Exec(ctx, `UPDATE invoices SET status='paid', paid_at=NOW(), updated_at=NOW() WHERE id=$1`, invID)

	// Recompute order totals monotonically from allocations
	var totalPaid int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(SUM(allocated_amount), 0)::bigint FROM allocations WHERE order_id = $1`, orderID).Scan(&totalPaid)
	rem := netAmt - totalPaid
	if rem < 0 {
		rem = 0
	}

	newPayStatus := payStatus
	if totalPaid >= netAmt && netAmt > 0 {
		newPayStatus = "paid_full"
	} else if totalPaid >= dpAmt && dpAmt > 0 && payStatus != "paid_full" {
		newPayStatus = "dp_paid"
	}

	newOrderStatus := orderStatus
	if (newPayStatus == "dp_paid" || newPayStatus == "paid_full") && (orderStatus == "awaiting_initial_payment" || orderStatus == "draft") {
		newOrderStatus = "active"
	}

	_, _ = tx.Exec(ctx, `
		UPDATE orders
		SET paid_amount = $2, remaining_amount = $3, payment_status = $4, status = $5, updated_at = NOW()
		WHERE id = $1
	`, orderID, totalPaid, rem, newPayStatus, newOrderStatus)

	// Atomically promote unrecorded staging drafts to official recorded orders once DP or full payment is verified.
	var promotedOrderCode string
	var promotedClientOrderNum int
	if newPayStatus == "dp_paid" || newPayStatus == "paid_full" {
		if pCode, pNum, perr := promoteOrderToRecordedTx(ctx, tx, orderID); perr == nil {
			promotedOrderCode = pCode
			promotedClientOrderNum = pNum
		} else {
			return nil, http.StatusInternalServerError, perr
		}
	}

	// Ensure assignment exists once order becomes active
	if newOrderStatus == "active" {
		_, _ = tx.Exec(ctx, `
			INSERT INTO assignments (id, brand_id, order_id, executor_type, status, category, required_skill, public_summary)
			VALUES ($1,$4,$2,'unassigned','pending_assignment','umum','umum',$3)
			ON CONFLICT (order_id) DO NOTHING
		`, uuid.New(), orderID, orderTitle, orderBrandID)
	}

	// Cancel pending payment reminder schedules when paid_full (U15 hook)
	if newPayStatus == "paid_full" {
		_, _ = tx.Exec(ctx, `
			UPDATE schedules SET status='cancelled', cancel_reason='Pesanan sudah lunas', updated_at=NOW()
			WHERE order_id=$1 AND status='scheduled' AND schedule_type='payment_reminder'
		`, orderID)
	}

	// Record commission hook (if affiliate attributed and DP/full verified -> implemented fully in F11)
	if newPayStatus == "dp_paid" || newPayStatus == "paid_full" {
		s.maybeRecordPendingCommissionTx(ctx, tx, orderID, custID)
	}

	// Commit payment & monotonic status first, then check auto-delivery if already approved & paid_full (U07/U14)!
	_, _ = tx.Exec(ctx, `UPDATE provider_events SET processing_status='processed', processed_at=NOW() WHERE provider=$1 AND provider_event_id=$2`, p.Provider, p.ProviderEventID)
	if err := tx.Commit(ctx); err != nil {
		return nil, http.StatusInternalServerError, err
	}

	var deliveryResult map[string]any
	if newPayStatus == "paid_full" {
		if dr, derr := s.queueAndAttemptDelivery(ctx, orderID); derr == nil {
			deliveryResult = dr
		}
	}
	return map[string]any{
		"status":              "verified",
		"payment_id":          payID,
		"order_id":            orderID,
		"order_code":          promotedOrderCode,
		"client_order_number": promotedClientOrderNum,
		"order_status":        newOrderStatus,
		"payment_status":      newPayStatus,
		"paid_amount":         totalPaid,
		"remaining_amount":    rem,
		"delivery":            deliveryResult,
	}, http.StatusOK, nil
}

func (s *Server) handleListReconciliation(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `
		SELECT p.id, p.order_id, o.order_code, COALESCE(i.invoice_code, ''), COALESCE(i.amount, 0),
		       p.provider_tx_ref, p.amount, p.status, p.paid_at
		FROM payments p
		JOIN orders o ON o.id = p.order_id
		LEFT JOIN invoices i ON i.id = p.invoice_id
		WHERE p.status IN ('underpaid','overpaid','needs_reconciliation')
		ORDER BY p.paid_at DESC
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID             uuid.UUID `json:"id"`
		OrderID        uuid.UUID `json:"order_id"`
		OrderCode      string    `json:"order_code"`
		InvoiceCode    string    `json:"invoice_code"`
		ExpectedAmount int64     `json:"expected_amount"`
		ProviderTxRef  string    `json:"provider_tx_ref"`
		ReceivedAmount int64     `json:"received_amount"`
		Status         string    `json:"status"`
		PaidAt         time.Time `json:"paid_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.OrderID, &it.OrderCode, &it.InvoiceCode, &it.ExpectedAmount, &it.ProviderTxRef, &it.ReceivedAmount, &it.Status, &it.PaidAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleResolveReconciliation(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	payID, err := uuid.Parse(chi.URLParam(r, "payment_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		AllocateAmount int64  `json:"allocate_amount"`
		Notes          string `json:"notes"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	var orderID uuid.UUID
	var invID *uuid.UUID
	err = tx.QueryRow(r.Context(), `SELECT order_id, invoice_id FROM payments WHERE id=$1 FOR UPDATE`, payID).Scan(&orderID, &invID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if req.AllocateAmount > 0 {
		_, _ = tx.Exec(r.Context(), `
			INSERT INTO allocations (id, payment_id, order_id, invoice_id, allocated_amount)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT (payment_id) DO NOTHING
		`, uuid.New(), payID, orderID, invID, req.AllocateAmount)
	}
	_, _ = tx.Exec(r.Context(), `UPDATE payments SET status='verified' WHERE id=$1`, payID)
	var totalPaid int64
	_ = tx.QueryRow(r.Context(), `SELECT COALESCE(SUM(allocated_amount),0)::bigint FROM allocations WHERE order_id=$1`, orderID).Scan(&totalPaid)
	_, _ = tx.Exec(r.Context(), `UPDATE orders SET paid_amount=$2, remaining_amount=GREATEST(0, net_amount-$2), updated_at=NOW() WHERE id=$1`, orderID, totalPaid)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "payment.reconciliation_resolved", "payment", payID.String(), map[string]any{"allocated": req.AllocateAmount, "notes": req.Notes})
	writeJSON(w, http.StatusOK, map[string]any{"status": "resolved", "paid_amount": totalPaid})
}

func (s *Server) handleCreateRefund(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		PaymentID uuid.UUID `json:"payment_id"`
		Amount    int64     `json:"amount"`
		Reason    string    `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil || req.Amount <= 0 || strings.TrimSpace(req.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	var orderBrandID uuid.UUID
	_ = tx.QueryRow(r.Context(), `SELECT brand_id FROM orders WHERE id=$1`, orderID).Scan(&orderBrandID)
	if orderBrandID == uuid.Nil {
		orderBrandID = defaultBrandID
	}
	refID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO refunds (id, brand_id, order_id, payment_id, amount, reason, actor_id, gateway_status)
		VALUES ($1,$7,$2,$3,$4,$5,$6,'recorded')
	`, refID, orderID, req.PaymentID, req.Amount, strings.TrimSpace(req.Reason), actor.UserID, orderBrandID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	// AFF-04 / V11: reverse pending/available commission inside same refund transaction
	var commID, affID uuid.UUID
	var commAmt int64
	var commStatus string
	if err := tx.QueryRow(r.Context(), `SELECT id, affiliate_id, computed_amount, status FROM commissions WHERE order_id=$1 FOR UPDATE`, orderID).Scan(&commID, &affID, &commAmt, &commStatus); err == nil {
		if commStatus == "pending" || commStatus == "available" {
			_, _ = tx.Exec(r.Context(), `UPDATE commissions SET status='reversed', updated_at=NOW() WHERE id=$1`, commID)
			_, _ = tx.Exec(r.Context(), `
				INSERT INTO wallet_entries (id, brand_id, affiliate_id, order_id, commission_id, bucket, delta_amount, entry_type, reason, created_by)
				VALUES ($1,$9,$2,$3,$4,$5,$6,'commission_reversed',$7,$8)
			`, uuid.New(), affID, orderID, commID, commStatus, -commAmt, "Refund: "+strings.TrimSpace(req.Reason), actor.UserID, orderBrandID)
		}
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "order.refund_recorded", "order", orderID.String(), map[string]any{"refund_id": refID, "amount": req.Amount, "reason": req.Reason})
	writeJSON(w, http.StatusCreated, map[string]any{"id": refID, "status": "recorded"})
}

func (s *Server) handleSimPaymentWebhook(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SimulationMode {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "simulation_disabled"})
		return
	}
	var p paymentHookPayload
	if err := readJSON(r, &p); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if p.Currency == "" {
		p.Currency = "IDR"
	}
	if p.Status == "" {
		p.Status = "paid"
	}
	if p.ProviderEventID == "" {
		p.ProviderEventID = fmt.Sprintf("SIM-EVT-%d", time.Now().UnixNano())
	}
	if p.ProviderTxRef == "" {
		p.ProviderTxRef = fmt.Sprintf("SIM-TX-%d", time.Now().UnixNano())
	}
	raw, _ := json.Marshal(p)
	// Verify signing path helper is valid
	_ = computeHMACSHA256(s.cfg.PaymentWebhookSec, raw)
	res, code, err := s.processPaymentCallback(r.Context(), p, raw)
	if err != nil {
		writeJSON(w, code, map[string]any{"error": "sim_failed", "message": err.Error()})
		return
	}
	writeJSON(w, code, res)
}
