package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/qris"
	"github.com/projekgowa/app/internal/ws"
)

const (
	qrisSettingsKey        = "payment_qris"
	defaultQRISProvider    = "GoPay Merchant QRIS"
	defaultQRISCaptionText = "Silakan scan QRIS di atas untuk pembayaran sebesar {{amount}}. Nominal sudah terisi otomatis.\nSetelah transfer, mohon kirimkan bukti pembayarannya ya, Kak. Terima kasih!"
	maxQRISUploadBytes     = 10 * 1024 * 1024 // 10 MB
	maxQRISAmountIDR       = int64(1_000_000_000)
)

type qrisConfig struct {
	Enabled          bool   `json:"enabled"`
	ProviderLabel    string `json:"provider_label"`
	StaticPayload    string `json:"static_payload"`
	MerchantName     string `json:"merchant_name"`
	MerchantCity     string `json:"merchant_city"`
	NMID             string `json:"nmid"`
	Acquirer         string `json:"acquirer"`
	DefaultCaption   string `json:"default_caption"`
	TemplateImageKey string `json:"template_image_key,omitempty"`
	UpdatedAt        string `json:"updated_at"`
}

func (s *Server) qrisTemplateDir() string {
	return filepath.Join(filepath.Dir(s.cfg.UploadDir), "qris_template")
}

func safeQRISTemplatePath(dir, key string) (string, bool) {
	k := strings.TrimSpace(key)
	if k == "" || strings.Contains(k, "..") || strings.ContainsAny(k, `/\`) {
		return "", false
	}
	if filepath.Base(k) != k {
		return "", false
	}
	return filepath.Join(dir, k), true
}

func (s *Server) saveQRISTemplateImage(raw []byte) (string, error) {
	dir := s.qrisTemplateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ext := detectImageExt(raw, ".jpg")
	key := uuid.NewString() + ext
	dst, ok := safeQRISTemplatePath(dir, key)
	if !ok {
		return "", fmt.Errorf("invalid template image key")
	}
	if err := writeFileAtomic(dst, raw); err != nil {
		return "", err
	}
	return key, nil
}

func (s *Server) deleteQRISTemplateImage(key string) {
	p, ok := safeQRISTemplatePath(s.qrisTemplateDir(), key)
	if !ok {
		return
	}
	_ = os.Remove(p)
}

func defaultQRISConfig() qrisConfig {
	return qrisConfig{
		Enabled:        false,
		ProviderLabel:  defaultQRISProvider,
		DefaultCaption: defaultQRISCaptionText,
	}
}

func qrisKeyForBrand(brandID ...uuid.UUID) string {
	if len(brandID) > 0 && brandID[0] != uuid.Nil && brandID[0] != defaultBrandID {
		return qrisSettingsKey + ":" + brandID[0].String()
	}
	return qrisSettingsKey
}

func (s *Server) loadQRISConfig(ctx context.Context, brandID ...uuid.UUID) qrisConfig {
	cfg := defaultQRISConfig()
	if s.pool == nil {
		return cfg
	}
	key := qrisKeyForBrand(brandID...)
	var raw []byte
	if err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, key).Scan(&raw); err != nil {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	if strings.TrimSpace(cfg.ProviderLabel) == "" {
		cfg.ProviderLabel = defaultQRISProvider
	}
	if strings.TrimSpace(cfg.DefaultCaption) == "" {
		cfg.DefaultCaption = defaultQRISCaptionText
	}
	return cfg
}

func (s *Server) saveQRISConfig(ctx context.Context, actorID uuid.UUID, cfg qrisConfig, brandID ...uuid.UUID) error {
	cfg.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	key := qrisKeyForBrand(brandID...)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_by, updated_at)
		VALUES ($1, $2, $3, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
	`, key, b, actorID)
	return err
}

func formatRupiahID(amount int64) string {
	return strings.Replace(qris.FormatRupiah(amount), "Rp ", "Rp", 1)
}

func renderQRISCaption(tpl string, amount int64, label string) string {
	base := strings.TrimSpace(tpl)
	if base == "" {
		base = defaultQRISCaptionText
	}
	out := strings.ReplaceAll(base, "{{amount}}", formatRupiahID(amount))
	out = strings.ReplaceAll(out, "{{label}}", strings.TrimSpace(label))
	return out
}

func (s *Server) qrisResponseMap(cfg qrisConfig) map[string]any {
	return map[string]any{
		"configured":         strings.TrimSpace(cfg.StaticPayload) != "",
		"enabled":            cfg.Enabled,
		"provider_label":     cfg.ProviderLabel,
		"static_payload":     cfg.StaticPayload,
		"merchant_name":      cfg.MerchantName,
		"merchant_city":      cfg.MerchantCity,
		"nmid":               cfg.NMID,
		"acquirer":           cfg.Acquirer,
		"default_caption":    cfg.DefaultCaption,
		"has_template_image": strings.TrimSpace(cfg.TemplateImageKey) != "",
		"updated_at":         cfg.UpdatedAt,
	}
}

func (s *Server) handleGetQRISSettings(w http.ResponseWriter, r *http.Request) {
	var bid uuid.UUID
	if raw := strings.TrimSpace(parseRequestedBrandID(r)); raw != "" && strings.ToLower(raw) != "all" {
		bid, _ = uuid.Parse(raw)
	}
	cfg := s.loadQRISConfig(r.Context(), bid)
	m := s.qrisResponseMap(cfg)
	if bid != uuid.Nil {
		m["brand_id"] = bid
	} else {
		m["brand_id"] = defaultBrandID
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleUpdateQRISSettings(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var bid uuid.UUID
	if raw := strings.TrimSpace(parseRequestedBrandID(r)); raw != "" && strings.ToLower(raw) != "all" {
		bid, _ = uuid.Parse(raw)
	}
	if bid == uuid.Nil {
		bid = defaultBrandID
	}
	cur := s.loadQRISConfig(r.Context(), bid)

	var (
		newPayload  string
		hasPayload  bool
		newEnabled  *bool
		newProvider *string
		newCaption  *string
		imgBytes    []byte
	)

	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(maxQRISUploadBytes + (1 << 20)); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file_too_large", "message": "Ukuran gambar QRIS maksimal 10 MB"})
			return
		}
		if f, _, err := r.FormFile("image"); err == nil {
			defer f.Close()
			data, rerr := io.ReadAll(io.LimitReader(f, maxQRISUploadBytes+1))
			if rerr != nil || len(data) > maxQRISUploadBytes {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_image", "message": "Gagal membaca gambar QRIS (maks 10 MB)"})
				return
			}
			imgBytes = data
		}
		if raw := strings.TrimSpace(r.FormValue("static_payload")); raw != "" {
			newPayload = raw
			hasPayload = true
		}
		if rawEn := strings.TrimSpace(r.FormValue("enabled")); rawEn != "" {
			v := parseBoolField(rawEn, cur.Enabled)
			newEnabled = &v
		}
		if v := strings.TrimSpace(r.FormValue("provider_label")); v != "" {
			newProvider = &v
		}
		if v := r.FormValue("default_caption"); strings.TrimSpace(v) != "" {
			t := strings.TrimSpace(v)
			newCaption = &t
		}
	} else {
		var req struct {
			Enabled        flexBool `json:"enabled"`
			ProviderLabel  *string  `json:"provider_label"`
			StaticPayload  *string  `json:"static_payload"`
			DefaultCaption *string  `json:"default_caption"`
		}
		if err := readJSON(r, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format JSON tidak valid"})
			return
		}
		if req.Enabled.set {
			v := req.Enabled.val
			newEnabled = &v
		}
		if req.ProviderLabel != nil && strings.TrimSpace(*req.ProviderLabel) != "" {
			v := strings.TrimSpace(*req.ProviderLabel)
			newProvider = &v
		}
		if req.StaticPayload != nil && strings.TrimSpace(*req.StaticPayload) != "" {
			newPayload = strings.TrimSpace(*req.StaticPayload)
			hasPayload = true
		}
		if req.DefaultCaption != nil && strings.TrimSpace(*req.DefaultCaption) != "" {
			v := strings.TrimSpace(*req.DefaultCaption)
			newCaption = &v
		}
	}

	if len(imgBytes) > 0 {
		decoded, err := qris.DecodeImage(imgBytes)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_decode_failed", "message": err.Error()})
			return
		}
		newPayload = decoded
		hasPayload = true
	}

	oldTemplateKey := cur.TemplateImageKey
	var newTemplateKey string
	clearOldTemplate := false

	if hasPayload {
		meta, err := qris.ValidateAndParse(newPayload)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_qris_payload", "message": err.Error()})
			return
		}
		if len(imgBytes) > 0 {
			if k, serr := s.saveQRISTemplateImage(imgBytes); serr == nil {
				newTemplateKey = k
				cur.TemplateImageKey = k
				clearOldTemplate = oldTemplateKey != "" && oldTemplateKey != k
			}
		} else if cur.NMID != "" && meta.NMID != "" && !strings.EqualFold(cur.NMID, meta.NMID) {
			cur.TemplateImageKey = ""
			clearOldTemplate = oldTemplateKey != ""
		}
		cur.StaticPayload = strings.TrimSpace(newPayload)
		cur.MerchantName = meta.MerchantName
		cur.MerchantCity = meta.MerchantCity
		cur.NMID = meta.NMID
		cur.Acquirer = meta.Acquirer
	}

	if newProvider != nil {
		cur.ProviderLabel = *newProvider
	}
	if newCaption != nil {
		cur.DefaultCaption = *newCaption
	}
	if newEnabled != nil {
		cur.Enabled = *newEnabled
	}
	if cur.Enabled && strings.TrimSpace(cur.StaticPayload) == "" {
		if newTemplateKey != "" {
			s.deleteQRISTemplateImage(newTemplateKey)
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_not_configured", "message": "Unggah gambar atau isi string QRIS statis terlebih dahulu sebelum mengaktifkan."})
		return
	}

	if err := s.saveQRISConfig(r.Context(), actor.UserID, cur, bid); err != nil {
		if newTemplateKey != "" {
			s.deleteQRISTemplateImage(newTemplateKey)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	if clearOldTemplate {
		s.deleteQRISTemplateImage(oldTemplateKey)
	}
	s.audit(r.Context(), actor, "settings.qris_updated", "app_settings", qrisSettingsKey, map[string]any{
		"enabled":       cur.Enabled,
		"merchant_name": cur.MerchantName,
		"nmid":          cur.NMID,
	})
	writeJSON(w, http.StatusOK, s.qrisResponseMap(cur))
}

func (s *Server) generateDynamicQRISCard(ctx context.Context, amount int64, label string, brandID ...uuid.UUID) (pngBytes []byte, dynPayload string, cfg qrisConfig, err error) {
	cfg = s.loadQRISConfig(ctx, brandID...)
	if strings.TrimSpace(cfg.StaticPayload) == "" {
		return nil, "", cfg, fmt.Errorf("QRIS statis belum diatur di Pengaturan")
	}
	if amount < 1 || amount > maxQRISAmountIDR {
		return nil, "", cfg, fmt.Errorf("nominal harus antara Rp1 sampai Rp1.000.000.000")
	}
	dyn, meta, err := qris.GenerateDynamic(cfg.StaticPayload, amount)
	if err != nil {
		return nil, "", cfg, err
	}
	if key := strings.TrimSpace(cfg.TemplateImageKey); key != "" {
		if p, ok := safeQRISTemplatePath(s.qrisTemplateDir(), key); ok {
			if tplBytes, rerr := os.ReadFile(p); rerr == nil && len(tplBytes) > 0 {
				if out, terr := qris.RenderTemplateCardPNG(tplBytes, dyn, meta, amount); terr == nil {
					return out, dyn, cfg, nil
				}
			}
		}
	}
	pngBytes, err = qris.RenderCardPNG(dyn, meta, amount, label)
	if err != nil {
		return nil, "", cfg, err
	}
	return pngBytes, dyn, cfg, nil
}

func (s *Server) writeQRISPNGResponse(w http.ResponseWriter, r *http.Request, pngBytes []byte, dlName string) {
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	if parseBoolField(r.URL.Query().Get("download"), false) {
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", sanitizeDownloadFilename(dlName, "QRIS.png")))
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(pngBytes)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(pngBytes)
}

func (s *Server) handleRenderQRISImage(w http.ResponseWriter, r *http.Request) {
	rawAmt := strings.TrimSpace(r.URL.Query().Get("amount"))
	amt, err := strconv.ParseInt(rawAmt, 10, 64)
	if err != nil || amt < 1 || amt > maxQRISAmountIDR {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_amount", "message": "Nominal QRIS tidak valid"})
		return
	}
	label := strings.TrimSpace(r.URL.Query().Get("label"))
	var bid uuid.UUID
	if raw := strings.TrimSpace(parseRequestedBrandID(r)); raw != "" && strings.ToLower(raw) != "all" {
		bid, _ = uuid.Parse(raw)
	}
	pngBytes, _, _, err := s.generateDynamicQRISCard(r.Context(), amt, label, bid)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_generate_failed", "message": err.Error()})
		return
	}
	s.writeQRISPNGResponse(w, r, pngBytes, fmt.Sprintf("QRIS-%d.png", amt))
}

func (s *Server) handleGetInvoiceQRISImage(w http.ResponseWriter, r *http.Request) {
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
	var invCode, orderCode string
	var amount int64
	err = s.pool.QueryRow(r.Context(), `
		SELECT i.invoice_code, i.amount, o.order_code
		FROM invoices i
		JOIN orders o ON o.id = i.order_id
		WHERE i.id = $1 AND i.order_id = $2
	`, invID, orderID).Scan(&invCode, &amount, &orderCode)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "invoice_not_found"})
		return
	}
	label := fmt.Sprintf("%s • %s", invCode, orderCode)
	pngBytes, _, _, err := s.generateDynamicQRISCard(r.Context(), amount, label)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_generate_failed", "message": err.Error()})
		return
	}
	s.writeQRISPNGResponse(w, r, pngBytes, fmt.Sprintf("QRIS-%s.png", invCode))
}

func (s *Server) resolveLiveSendDevice(ctx context.Context, live *gateway.LiveGOWAGateway, requested string) string {
	if dev := strings.TrimSpace(requested); dev != "" {
		return dev
	}
	if live != nil {
		if st := live.Status(ctx); strings.TrimSpace(st.DeviceID) != "" {
			return strings.TrimSpace(st.DeviceID)
		}
	}
	return s.cfg.GowaDeviceID
}

func (s *Server) handleGowaSendQRIS(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	jid, err := url.PathUnescape(chi.URLParam(r, "jid"))
	if err != nil || strings.TrimSpace(jid) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_jid"})
		return
	}
	var req struct {
		DeviceID       string `json:"device_id"`
		Amount         int64  `json:"amount"`
		Label          string `json:"label"`
		Caption        string `json:"caption"`
		ReplyMessageID string `json:"reply_message_id"`
		DisplayName    string `json:"display_name"`
	}
	if err := readJSON(r, &req); err != nil || req.Amount < 1 || req.Amount > maxQRISAmountIDR {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_amount", "message": "Masukkan nominal pembayaran yang valid (minimal Rp1)"})
		return
	}

	pngBytes, dynPayload, cfg, err := s.generateDynamicQRISCard(r.Context(), req.Amount, req.Label)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "qris_generate_failed", "message": err.Error()})
		return
	}
	caption := strings.TrimSpace(req.Caption)
	if caption == "" {
		caption = renderQRISCaption(cfg.DefaultCaption, req.Amount, req.Label)
	}
	dev := s.resolveLiveSendDevice(r.Context(), live, req.DeviceID)
	filename := fmt.Sprintf("QRIS-%d.png", req.Amount)

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("phone", jid)
	if caption != "" {
		_ = mw.WriteField("caption", caption)
	}
	if repID := strings.TrimSpace(req.ReplyMessageID); repID != "" {
		_ = mw.WriteField("reply_message_id", repID)
	}
	part, err := createMultipartFileWithMIME(mw, "image", filename, "image/png")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "multipart_error"})
		return
	}
	if _, err := part.Write(pngBytes); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "copy_error"})
		return
	}
	_ = mw.Close()

	code, raw, err := live.ProxyMultipart(r.Context(), "/send/image", dev, mw.FormDataContentType(), &buf)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		var parsed struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &parsed)
		if _, convID, cerr := s.ensureCustomerForJID(r.Context(), jid, req.DisplayName); cerr == nil && parsed.Results.MessageID != "" {
			_, _ = s.pool.Exec(r.Context(), `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1,$2,$3,$4,'outbound','owner_ui','image',$5,'sent',NOW())
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, uuid.New(), convID, dev, parsed.Results.MessageID, caption)
		}
		upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
			DeviceID:    dev,
			ChatJID:     jid,
			MessageID:   parsed.Results.MessageID,
			SenderName:  "Anda",
			IsFromMe:    true,
			MediaType:   "image",
			Filename:    filename,
			Content:     caption,
			MessageTime: time.Now(),
		})
		s.audit(r.Context(), actor, "qris.sent_wa", "chat", jid, map[string]any{
			"amount":      req.Amount,
			"label":       req.Label,
			"merchant":    cfg.MerchantName,
			"payload_len": len(dynPayload),
			"message_id":  parsed.Results.MessageID,
		})
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "message", "device_id": dev, "chat_jid": jid, "message_id": parsed.Results.MessageID,
		}}, "owner")
	}
	proxyWrite(w, code, raw)
}

var (
	mobilePayTriggerRe = regexp.MustCompile(`(?is)^#(?:pay|qris)(?:-|\s+)([^\s]+)(?:\s+([\s\S]+))?$`)
	mobileDigitsOnlyRe = regexp.MustCompile(`^\d+$`)
	mobileDecNumRe     = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
)

// parseMobilePayTrigger parses manual QRIS trigger commands typed from WhatsApp mobile
// (e.g. "#pay-10k", "#pay-50rb DP Makalah", "#pay 75.000 Pelunasan", "#qris-1.5jt").
func parseMobilePayTrigger(raw string) (int64, string, bool) {
	m := mobilePayTriggerRe.FindStringSubmatch(strings.TrimSpace(raw))
	if len(m) < 2 {
		return 0, "", false
	}
	token := strings.ToLower(strings.TrimSpace(m[1]))
	token = strings.TrimPrefix(token, "rp")
	var mult int64 = 1
	switch {
	case strings.HasSuffix(token, "rb"):
		mult = 1000
		token = strings.TrimSuffix(token, "rb")
	case strings.HasSuffix(token, "k"):
		mult = 1000
		token = strings.TrimSuffix(token, "k")
	case strings.HasSuffix(token, "jt"):
		mult = 1_000_000
		token = strings.TrimSuffix(token, "jt")
	}
	var amount int64
	if mult > 1 {
		numStr := strings.ReplaceAll(token, ",", ".")
		if !mobileDecNumRe.MatchString(numStr) {
			return 0, "", false
		}
		f, err := strconv.ParseFloat(numStr, 64)
		if err != nil {
			return 0, "", false
		}
		amount = int64(f*float64(mult) + 0.5)
	} else {
		digits := strings.ReplaceAll(strings.ReplaceAll(token, ".", ""), ",", "")
		if !mobileDigitsOnlyRe.MatchString(digits) {
			return 0, "", false
		}
		n, err := strconv.ParseInt(digits, 10, 64)
		if err != nil {
			return 0, "", false
		}
		amount = n
	}
	if amount < 1 || amount > maxQRISAmountIDR {
		return 0, "", false
	}
	label := ""
	if len(m) >= 3 {
		label = strings.TrimSpace(m[2])
	}
	return amount, label, true
}

// handleMobileQRISTrigger generates a dynamic QRIS PNG for an owner's WhatsApp mobile command
// (#pay-... / #qris-...), revokes the raw command message best-effort, and sends the QRIS image.
func (s *Server) handleMobileQRISTrigger(ctx context.Context, deviceID, chatJID, cmdMsgID, replyToID string, amount int64, label string) {
	live, ok := s.liveGOWA()
	if !ok {
		return
	}
	pngBytes, _, cfg, err := s.generateDynamicQRISCard(ctx, amount, label)
	if err != nil {
		slog.Warn("mobile_qris.generate_failed", "device_id", deviceID, "chat_jid", chatJID, "amount", amount, "err", err)
		return
	}
	dev := s.resolveLiveSendDevice(ctx, live, deviceID)
	caption := renderQRISCaption(cfg.DefaultCaption, amount, label)
	filename := fmt.Sprintf("QRIS-%d.png", amount)

	// Best-effort revoke the raw "#pay-..." command message so the client chat stays clean.
	if strings.TrimSpace(cmdMsgID) != "" {
		revokeEndpoint := fmt.Sprintf("/message/%s/revoke", url.PathEscape(cmdMsgID))
		if rCode, _, rErr := live.ProxyJSON(ctx, http.MethodPost, revokeEndpoint, dev, map[string]any{"phone": chatJID}); rErr != nil || rCode >= 400 {
			slog.Warn("mobile_qris.revoke_failed", "device_id", dev, "chat_jid", chatJID, "msg_id", cmdMsgID, "code", rCode, "err", rErr)
		}
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("phone", chatJID)
	if caption != "" {
		_ = mw.WriteField("caption", caption)
	}
	if repID := strings.TrimSpace(replyToID); repID != "" {
		_ = mw.WriteField("reply_message_id", repID)
	}
	part, err := createMultipartFileWithMIME(mw, "image", filename, "image/png")
	if err != nil {
		slog.Warn("mobile_qris.multipart_failed", "err", err)
		return
	}
	if _, err := part.Write(pngBytes); err != nil {
		slog.Warn("mobile_qris.write_failed", "err", err)
		return
	}
	_ = mw.Close()

	code, raw, err := live.ProxyMultipart(ctx, "/send/image", dev, mw.FormDataContentType(), &buf)
	if err != nil || code < 200 || code >= 300 {
		slog.Warn("mobile_qris.send_failed", "device_id", dev, "chat_jid", chatJID, "amount", amount, "code", code, "err", err)
		return
	}
	var parsed struct {
		Results struct {
			MessageID string `json:"message_id"`
		} `json:"results"`
	}
	_ = json.Unmarshal(raw, &parsed)
	if _, convID, _, cerr := s.ensureCustomerForJIDWithDevice(ctx, dev, chatJID, ""); cerr == nil && parsed.Results.MessageID != "" {
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
			VALUES ($1,$2,$3,$4,'outbound','owner_phone','image',$5,'sent',NOW())
			ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
		`, uuid.New(), convID, dev, parsed.Results.MessageID, caption)
	}
	upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
		DeviceID:    dev,
		ChatJID:     chatJID,
		MessageID:   parsed.Results.MessageID,
		SenderName:  "Anda",
		IsFromMe:    true,
		MediaType:   "image",
		Filename:    filename,
		Content:     caption,
		MessageTime: time.Now(),
	})
	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "message", "device_id": dev, "chat_jid": chatJID, "message_id": parsed.Results.MessageID,
		}}, "owner")
	}
	slog.Info("mobile_qris.sent", "device_id", dev, "chat_jid", chatJID, "amount", amount, "message_id", parsed.Results.MessageID)
}
