package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

type escalationMediaAttachment struct {
	DeviceID         string
	ChatJID          string
	GatewayMessageID string
	SourcePath       string
	MediaType        string
	DetectedKind     string
	Filename         string
	MimeType         string
	SizeBytes        int64
}

type escalationParams struct {
	BrandID         uuid.UUID
	ConversationID  *uuid.UUID
	OrderID         *uuid.UUID
	OrderCode       string
	AIRunID         *uuid.UUID
	DeviceID        string
	CustomerName    string
	CustomerPhone   string
	CustomerWAJID   string
	ClientMessage   string
	IdempotencyKey  string
	ReasonCategory  string
	Summary         string
	Question        string
	MediaAttachment *escalationMediaAttachment
}

type escalationDTO struct {
	ID                 uuid.UUID  `json:"id"`
	BrandID            uuid.UUID  `json:"brand_id"`
	BrandName          string     `json:"brand_name"`
	BrandColor         string     `json:"brand_color"`
	ConversationID     *uuid.UUID `json:"conversation_id"`
	OrderID            *uuid.UUID `json:"order_id"`
	AIRunID            *uuid.UUID `json:"ai_run_id"`
	IdempotencyKey     string     `json:"idempotency_key"`
	ReasonCategory     string     `json:"reason_category"`
	Summary            string     `json:"summary"`
	Question           string     `json:"question"`
	OwnerPhoneSnapshot string     `json:"owner_phone_snapshot"`
	Status             string     `json:"status"`
	Attempts           int        `json:"attempts"`
	GatewayMessageID   string     `json:"gateway_message_id"`
	LastError          string     `json:"last_error"`
	SentAt             *time.Time `json:"sent_at"`
	ResolvedAt         *time.Time `json:"resolved_at"`
	CreatedAt          time.Time  `json:"created_at"`
}

func shouldEscalateAIOutput(out ai.StructuredResponse, msgText string, triggers []string) (bool, string, string) {
	allow := make(map[string]bool, len(triggers))
	for _, t := range triggers {
		allow[strings.ToLower(strings.TrimSpace(t))] = true
	}
	if out.NeedsEscalation {
		cat := strings.TrimSpace(strings.ToLower(out.EscalationReason))
		if cat == "" {
			cat = "out_of_policy"
		}
		// Respect disabled "nego" trigger even if the LLM attempts to flag it.
		if cat == "nego" && !allow["nego"] {
			return false, "", ""
		}
		q := strings.TrimSpace(out.EscalationQuestion)
		if q == "" {
			q = "Apakah permintaan pelanggan ini dapat disetujui?"
		}
		return true, cat, q
	}
	intent := strings.ToLower(strings.TrimSpace(out.Intent))
	lower := strings.ToLower(msgText)
	switch {
	case (intent == "refund" || strings.Contains(lower, "refund") || strings.Contains(lower, "pengembalian dana")) && allow["refund"]:
		return true, "refund", "Apakah pengecualian pengembalian dana dapat diberikan?"
	case (intent == "complaint" || strings.Contains(lower, "komplain") || strings.Contains(lower, "kecewa")) && allow["complaint"]:
		return true, "complaint", "Bagaimana tindak lanjut untuk keluhan pelanggan ini?"
	case (out.NeedsOwnerPrice || intent == "custom_quote_pending_owner" || strings.Contains(lower, "nego")) && allow["nego"]:
		return true, "nego", "Berapa penawaran harga khusus yang dapat diberikan?"
	case (intent == "payment_dispute" || out.SecurityFlag != "") && allow["payment_dispute"]:
		return true, "payment_dispute", "Mohon verifikasi status pembayaran atau permintaan pelanggan ini."
	case intent == "unknown_info" || intent == "unknown":
		return true, "unknown_info", "AI belum memiliki data untuk menjawab pesan klien ini. Mohon dicek langsung ya."
	case intent == "unreadable_attachment" || intent == "attachment_unreadable":
		return true, "unreadable_attachment", "Lampiran klien tidak dapat dibaca oleh AI. Mohon dicek langsung dan reply pesan ini dengan jawaban/arahan Anda."
	case intent == "fallback_owner" && allow["fallback_owner"]:
		return true, "fallback_owner", "Mohon arahan untuk pesan pelanggan ini."
	case intent == "out_of_policy" && allow["out_of_policy"]:
		return true, "out_of_policy", "Apakah pengecualian kebijakan dapat diberikan?"
	}
	return false, "", ""
}

func (s *Server) sendEscalationMediaToOwnerLive(
	ctx context.Context,
	live *gateway.LiveGOWAGateway,
	sendDev, ownerJID, caption string,
	media *escalationMediaAttachment,
) (string, error) {
	if media == nil {
		return "", fmt.Errorf("media kosong")
	}
	if media.SizeBytes > maxAttachmentExtractBytes {
		return "", fmt.Errorf("ukuran media melebihi batas (%d MB)", maxAttachmentExtractBytes/(1<<20))
	}
	raw, err := s.downloadAndReadGowaAttachment(ctx, media.DeviceID, media.ChatJID, media.GatewayMessageID, media.SourcePath)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || len(raw) > maxAttachmentExtractBytes {
		return "", fmt.Errorf("ukuran media tidak valid (%d byte)", len(raw))
	}

	mt := strings.ToLower(strings.TrimSpace(media.MediaType))
	dk := strings.ToLower(strings.TrimSpace(media.DetectedKind))
	filename := strings.TrimSpace(filepath.Base(media.Filename))
	endpoint := "/send/file"
	fieldName := "file"
	isAudio := false

	switch {
	case mt == "video" || dk == "video":
		endpoint = "/send/video"
		fieldName = "video"
		if filename == "" || filename == "." {
			filename = "lampiran.mp4"
		}
	case mt == "audio" || mt == "ptt" || dk == "audio":
		endpoint = "/send/audio"
		fieldName = "audio"
		isAudio = true
		if filename == "" || filename == "." {
			filename = "audio.ogg"
		}
	case mt == "image" || dk == "image":
		endpoint = "/send/image"
		fieldName = "image"
		if filename == "" || filename == "." {
			filename = "lampiran.jpg"
		}
	default:
		if filename == "" || filename == "." {
			filename = "lampiran"
		}
	}

	sendBytes := raw
	sendMIME := strings.TrimSpace(media.MimeType)
	if endpoint == "/send/image" {
		if convBytes, convName, convMIME, cerr := ensureGowaSendableImage(ctx, raw, filename); cerr == nil {
			sendBytes = convBytes
			filename = convName
			sendMIME = convMIME
		}
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("phone", ownerJID)
	if !isAudio && strings.TrimSpace(caption) != "" {
		_ = mw.WriteField("caption", caption)
	}
	var partErr error
	if endpoint == "/send/image" && sendMIME != "" {
		part, perr := createMultipartFileWithMIME(mw, fieldName, filename, sendMIME)
		if perr != nil {
			partErr = perr
		} else if _, werr := part.Write(sendBytes); werr != nil {
			partErr = werr
		}
	} else {
		part, perr := mw.CreateFormFile(fieldName, filename)
		if perr != nil {
			partErr = perr
		} else if _, werr := part.Write(sendBytes); werr != nil {
			partErr = werr
		}
	}
	if partErr != nil {
		return "", partErr
	}
	_ = mw.Close()

	code, respRaw, err := live.ProxyMultipart(ctx, endpoint, sendDev, mw.FormDataContentType(), &buf)
	if err != nil {
		return "", err
	}
	if code < 200 || code >= 300 {
		return "", fmt.Errorf("gowa %s HTTP %d: %s", endpoint, code, strings.TrimSpace(string(respRaw)))
	}
	var parsed struct {
		Results struct {
			MessageID string `json:"message_id"`
		} `json:"results"`
	}
	_ = json.Unmarshal(respRaw, &parsed)

	// Audio messages cannot carry a caption on WhatsApp, so send the escalation card right below it
	// and return the card's message ID so Owner can swipe-reply directly with answer/price.
	if isAudio {
		tCode, tRaw, tErr := live.ProxyJSON(ctx, http.MethodPost, "/send/message", sendDev, map[string]any{
			"phone":   ownerJID,
			"message": caption,
		})
		if tErr == nil && tCode >= 200 && tCode < 300 {
			var tParsed struct {
				Results struct {
					MessageID string `json:"message_id"`
				} `json:"results"`
			}
			_ = json.Unmarshal(tRaw, &tParsed)
			if strings.TrimSpace(tParsed.Results.MessageID) != "" {
				return tParsed.Results.MessageID, nil
			}
		}
		return "", fmt.Errorf("audio terkirim tapi kartu eskalasi gagal dikirim")
	}
	return parsed.Results.MessageID, nil
}

func (s *Server) notifyOwnersEscalation(ctx context.Context, brandID uuid.UUID, title, body, escID string) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM users WHERE role = 'owner' AND is_active = TRUE`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var uid uuid.UUID
		if rows.Scan(&uid) == nil {
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO notifications (id, user_id, brand_id, title, body, category, object_type, object_id)
				VALUES ($1,$2,$3,$4,$5,'escalation','ai_escalation',$6)
			`, uuid.New(), uid, brandID, title, body, escID)
			s.hub.SendToUser(uid, ws.Event{
				Type: "escalation.alert",
				Payload: map[string]any{
					"id": escID, "brand_id": brandID, "title": title, "body": body,
				},
			})
		}
	}
}

// triggerAIEscalation sends an internal WhatsApp alert to the Owner's private number.
// Guarantees:
// - Strictly idempotent per idempotency_key (never sends duplicates if already 'sent').
// - NEVER sends to customer conversation or redirects to any other contact if owner WA is empty/fails.
// - Retries automatically up to EscalationMaxRetries (default 1) before creating an in-app failure warning.
func (s *Server) triggerAIEscalation(ctx context.Context, p escalationParams) (escalationDTO, error) {
	key := strings.TrimSpace(p.IdempotencyKey)
	if key == "" {
		convPart := "none"
		if p.ConversationID != nil {
			convPart = p.ConversationID.String()
		}
		key = fmt.Sprintf("esc:%s:%s:%d", p.BrandID, convPart, time.Now().UnixNano())
	}

	brandName, brandColor := s.loadBrandNameAndColor(ctx, p.BrandID)
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	maxRetries := gcfg.EscalationMaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	if maxRetries > 3 {
		maxRetries = 3
	}

	// Idempotency check: if already sent or resolved, never send a duplicate!
	var existing escalationDTO
	err := s.pool.QueryRow(ctx, `
		SELECT id, brand_id, conversation_id, order_id, ai_run_id, idempotency_key,
		       reason_category, summary, question, owner_phone_snapshot, status,
		       attempts, gateway_message_id, last_error, sent_at, resolved_at, created_at
		FROM ai_escalations WHERE idempotency_key = $1
	`, key).Scan(
		&existing.ID, &existing.BrandID, &existing.ConversationID, &existing.OrderID, &existing.AIRunID,
		&existing.IdempotencyKey, &existing.ReasonCategory, &existing.Summary, &existing.Question,
		&existing.OwnerPhoneSnapshot, &existing.Status, &existing.Attempts, &existing.GatewayMessageID,
		&existing.LastError, &existing.SentAt, &existing.ResolvedAt, &existing.CreatedAt,
	)
	if err == nil && (existing.Status == "sent" || existing.Status == "resolved") {
		existing.BrandName = brandName
		existing.BrandColor = brandColor
		return existing, nil
	}

	escID := existing.ID
	if escID == uuid.Nil {
		escID = uuid.New()
		_, err = s.pool.Exec(ctx, `
			INSERT INTO ai_escalations (
				id, brand_id, conversation_id, order_id, ai_run_id, idempotency_key,
				reason_category, summary, question, owner_phone_snapshot, status, attempts
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',0)
			ON CONFLICT (idempotency_key) DO NOTHING
		`, escID, p.BrandID, p.ConversationID, p.OrderID, p.AIRunID, key,
			p.ReasonCategory, p.Summary, p.Question, ownerPhone)
		if err != nil {
			return escalationDTO{}, err
		}
		// Re-fetch in case of race
		_ = s.pool.QueryRow(ctx, `SELECT id, status, attempts, gateway_message_id, sent_at FROM ai_escalations WHERE idempotency_key = $1`, key).
			Scan(&escID, &existing.Status, &existing.Attempts, &existing.GatewayMessageID, &existing.SentAt)
		if existing.Status == "sent" || existing.Status == "resolved" {
			existing.ID = escID
			existing.BrandID = p.BrandID
			existing.BrandName = brandName
			existing.BrandColor = brandColor
			return existing, nil
		}
	}

	resDTO := escalationDTO{
		ID:                 escID,
		BrandID:            p.BrandID,
		BrandName:          brandName,
		BrandColor:         brandColor,
		ConversationID:     p.ConversationID,
		OrderID:            p.OrderID,
		AIRunID:            p.AIRunID,
		IdempotencyKey:     key,
		ReasonCategory:     p.ReasonCategory,
		Summary:            p.Summary,
		Question:           p.Question,
		OwnerPhoneSnapshot: ownerPhone,
		CreatedAt:          time.Now().UTC(),
	}

	// Empty owner phone: NEVER mark sent, NEVER redirect to any other contact!
	if ownerPhone == "" {
		errMsg := "Nomor WhatsApp Owner belum diatur di Pengaturan Global."
		_, _ = s.pool.Exec(ctx, `
			UPDATE ai_escalations SET status='failed', owner_phone_snapshot='', last_error=$2, updated_at=NOW() WHERE id=$1
		`, escID, errMsg)
		resDTO.Status = "failed"
		resDTO.LastError = errMsg
		s.notifyOwnersEscalation(ctx, p.BrandID, "Eskalasi AI Gagal • "+brandName, errMsg+" "+p.Summary, escID.String())
		return resDTO, nil
	}

	refLabel := "Percakapan Pelanggan"
	if strings.TrimSpace(p.OrderCode) != "" {
		refLabel = "Pesanan " + strings.TrimSpace(p.OrderCode)
	}
	baseURL := strings.TrimRight(strings.TrimSpace(s.cfg.PublicURL), "/")
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://127.0.0.1:%d", s.cfg.Port)
	}
	internalLink := baseURL + "/inbox"
	if p.OrderID != nil {
		internalLink = fmt.Sprintf("%s/orders/%s", baseURL, p.OrderID.String())
	} else if strings.TrimSpace(p.CustomerWAJID) != "" {
		internalLink = fmt.Sprintf("%s/inbox?jid=%s", baseURL, url.QueryEscape(strings.TrimSpace(p.CustomerWAJID)))
	} else if p.ConversationID != nil {
		internalLink = fmt.Sprintf("%s/inbox?conv=%s", baseURL, p.ConversationID.String())
	}

	var msgText string
	devLabel := strings.TrimSpace(p.DeviceID)
	if devLabel == "" {
		devLabel = "-"
	}
	cName := strings.TrimSpace(p.CustomerName)
	cPhone := strings.TrimSpace(p.CustomerPhone)
	if cPhone == "" && strings.TrimSpace(p.CustomerWAJID) != "" {
		cPhone = strings.Split(strings.TrimSpace(p.CustomerWAJID), "@")[0]
	}
	clientLabel := cName
	if cPhone != "" && cPhone != cName {
		if clientLabel != "" {
			clientLabel += " (" + cPhone + ")"
		} else {
			clientLabel = cPhone
		}
	}
	if clientLabel == "" {
		clientLabel = "Pelanggan"
	}
	quote := strings.TrimSpace(p.ClientMessage)
	if len([]rune(quote)) > 400 {
		quote = string([]rune(quote)[:400]) + "…"
	}
	reasonLine := strings.TrimSpace(p.Summary)
	if reasonLine == "" {
		reasonLine = "Perlu dicek langsung oleh owner"
	}

	isPriceQuote := p.ReasonCategory == "needs_owner_price" || p.ReasonCategory == "custom_quote"
	isUnreadableAtt := p.ReasonCategory == "unreadable_attachment"
	if isPriceQuote {
		msgText = fmt.Sprintf("💰 *CEK HARGA FLEKSIBEL*\n\n• Brand: %s\n• Referensi: %s\n• Sesi WA: %s\n• Klien: %s",
			brandName, refLabel, devLabel, clientLabel)
		msgText += "\n\n📝 *Detail Tugas*\n" + reasonLine
		if quote != "" {
			msgText += fmt.Sprintf("\n\n💬 *Pesan Klien*\n\"%s\"", quote)
		}
		if q := strings.TrimSpace(p.Question); q != "" {
			msgText += "\n\n📌 *Catatan*\n" + q
		}
		msgText += "\n\n👉 *Reply pesan ini dengan harga fix*\n• Contoh: 150k dp 50k\n• Contoh: 150k lunas\n• Contoh: 200k (DP 20–30% otomatis)"
		msgText += "\n\n🔗 Buka di Ping!:\n" + internalLink
	} else if isUnreadableAtt {
		msgText = fmt.Sprintf("📎 *LAMPIRAN PERLU CEK OWNER*\n\n• Brand: %s\n• Sesi WA: %s\n• Klien: %s\n• Referensi: %s\n• Lampiran: %s",
			brandName, devLabel, clientLabel, refLabel, reasonLine)
		if quote != "" {
			msgText += fmt.Sprintf("\n\n💬 *Pesan / Caption Klien*\n\"%s\"", quote)
		}
		if q := strings.TrimSpace(p.Question); q != "" {
			msgText += "\n\n📌 *Catatan*\n" + q
		}
		msgText += "\n\n👉 *Reply pesan ini* dengan jawaban/harga/arahan singkat — AI akan merapikannya dengan sopan dan langsung mengirimkannya ke klien (jika ada harga, DP & QRIS otomatis disiapkan)."
		msgText += "\n\n🔗 Buka di Ping!:\n" + internalLink
	} else {
		msgText = fmt.Sprintf("🔔 *PERLU CEK OWNER*\n\n• Brand: %s\n• Sesi WA: %s\n• Klien: %s\n• Referensi: %s\n• Alasan: %s",
			brandName, devLabel, clientLabel, refLabel, reasonLine)
		if quote != "" {
			msgText += fmt.Sprintf("\n\n💬 *Pesan Klien*\n\"%s\"", quote)
		}
		if q := strings.TrimSpace(p.Question); q != "" {
			msgText += "\n\n📌 *Catatan*\n" + q
		}
		msgText += "\n\n👉 *Reply pesan ini* dengan jawaban/arahan singkat — AI akan merapikannya dengan sopan dan langsung mengirimkannya ke klien."
		msgText += "\n\n🔗 Buka di Ping!:\n" + internalLink
	}

	ownerJID := ownerPhone + "@s.whatsapp.net"
	dev := strings.TrimSpace(p.DeviceID)
	if dev == "" {
		if devs := s.listDeviceIDsForBrand(ctx, p.BrandID); len(devs) > 0 {
			dev = devs[0]
		}
	}

	var gwMsgID string
	var usedDev string
	var lastErr error
	attempts := 0
	totalTries := 1 + maxRetries // Decision A2: default 1 initial + 1 automatic retry = 2 tries
	for i := 0; i < totalTries; i++ {
		attempts++
		if live, ok := s.liveGOWA(); ok {
			sendDev := s.resolveLiveSendDevice(ctx, live, dev)
			usedDev = sendDev
			if i == 0 && p.MediaAttachment != nil {
				if mID, merr := s.sendEscalationMediaToOwnerLive(ctx, live, sendDev, ownerJID, msgText, p.MediaAttachment); merr == nil && strings.TrimSpace(mID) != "" {
					gwMsgID = mID
					lastErr = nil
					break
				} else if merr != nil {
					slog.Warn("ai escalation media forward failed, falling back to text", "esc_id", escID, "err", merr)
				}
			}
			code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", sendDev, map[string]any{
				"phone":   ownerJID,
				"message": msgText,
			})
			if err != nil {
				lastErr = err
			} else if code < 200 || code >= 300 {
				lastErr = errString(string(raw))
			} else {
				var parsed struct {
					Results struct {
						MessageID string `json:"message_id"`
					} `json:"results"`
				}
				_ = json.Unmarshal(raw, &parsed)
				gwMsgID = parsed.Results.MessageID
				lastErr = nil
				break
			}
		} else {
			resp, err := s.gw.SendText(ctx, struct {
				To              string `json:"to"`
				Body            string `json:"body"`
				QuotedMessageID string `json:"quoted_message_id,omitempty"`
			}{To: ownerJID, Body: msgText})
			if err == nil {
				gwMsgID = resp.GatewayMessageID
				lastErr = nil
				break
			}
			lastErr = err
		}
	}

	if lastErr != nil {
		slog.Warn("ai escalation to owner WA failed", "esc_id", escID, "brand", brandName, "attempts", attempts, "err", lastErr)
		_, _ = s.pool.Exec(ctx, `
			UPDATE ai_escalations
			SET status='failed', owner_phone_snapshot=$2, attempts=attempts+$3, last_error=$4, updated_at=NOW()
			WHERE id=$1
		`, escID, ownerPhone, attempts, lastErr.Error())
		resDTO.Status = "failed"
		resDTO.Attempts = attempts
		resDTO.LastError = lastErr.Error()
		s.notifyOwnersEscalation(ctx, p.BrandID, "Eskalasi AI Gagal • "+brandName,
			fmt.Sprintf("Gagal mengirim ke WA Owner (%s) setelah %d percobaan: %s", ownerPhone, attempts, lastErr.Error()), escID.String())
		return resDTO, nil
	}

	now := time.Now().UTC()
	_, _ = s.pool.Exec(ctx, `
		UPDATE ai_escalations
		SET status='sent', owner_phone_snapshot=$2, attempts=attempts+$3, gateway_message_id=$4, last_error='', sent_at=$5, updated_at=NOW()
		WHERE id=$1
	`, escID, ownerPhone, attempts, gwMsgID, now)
	s.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType:             "ai_escalation",
		SourceID:               &escID,
		BrandID:                &p.BrandID,
		ConversationID:         p.ConversationID,
		OwnerPhone:             ownerPhone,
		DeviceID:               usedDev,
		NotifyGatewayMessageID: gwMsgID,
		Summary:                p.Summary,
	})
	resDTO.Status = "sent"
	resDTO.Attempts = attempts
	resDTO.GatewayMessageID = gwMsgID
	resDTO.SentAt = &now
	s.notifyOwnersEscalation(ctx, p.BrandID, "Eskalasi AI • "+brandName,
		fmt.Sprintf("%s • %s", refLabel, p.Summary), escID.String())
	return resDTO, nil
}

func (s *Server) handleListEscalations(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, code, msg := s.resolveBrandFilter(r.Context(), r, p)
	if code != 0 {
		writeJSON(w, code, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	var rows interface {
		Next() bool
		Scan(...any) error
		Close()
	}
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT e.id, e.brand_id, b.name, b.color_token, e.conversation_id, e.order_id, e.ai_run_id,
			       e.idempotency_key, e.reason_category, e.summary, e.question, e.owner_phone_snapshot,
			       e.status, e.attempts, e.gateway_message_id, e.last_error, e.sent_at, e.resolved_at, e.created_at
			FROM ai_escalations e
			JOIN brands b ON b.id = e.brand_id
			WHERE e.brand_id = $1
			ORDER BY e.created_at DESC LIMIT 100
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT e.id, e.brand_id, b.name, b.color_token, e.conversation_id, e.order_id, e.ai_run_id,
			       e.idempotency_key, e.reason_category, e.summary, e.question, e.owner_phone_snapshot,
			       e.status, e.attempts, e.gateway_message_id, e.last_error, e.sent_at, e.resolved_at, e.created_at
			FROM ai_escalations e
			JOIN brands b ON b.id = e.brand_id
			ORDER BY e.created_at DESC LIMIT 100
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]escalationDTO, 0)
	for rows.Next() {
		var it escalationDTO
		if rows.Scan(
			&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.ConversationID, &it.OrderID, &it.AIRunID,
			&it.IdempotencyKey, &it.ReasonCategory, &it.Summary, &it.Question, &it.OwnerPhoneSnapshot,
			&it.Status, &it.Attempts, &it.GatewayMessageID, &it.LastError, &it.SentAt, &it.ResolvedAt, &it.CreatedAt,
		) == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleRetryEscalation(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var p escalationParams
	err = s.pool.QueryRow(r.Context(), `
		SELECT brand_id, conversation_id, order_id, ai_run_id, idempotency_key, reason_category, summary, question
		FROM ai_escalations WHERE id = $1
	`, id).Scan(&p.BrandID, &p.ConversationID, &p.OrderID, &p.AIRunID, &p.IdempotencyKey, &p.ReasonCategory, &p.Summary, &p.Question)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if p.OrderID != nil {
		_ = s.pool.QueryRow(r.Context(), `SELECT order_code FROM orders WHERE id=$1`, *p.OrderID).Scan(&p.OrderCode)
	}
	dto, err := s.triggerAIEscalation(r.Context(), p)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "retry_error", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleResolveEscalation(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE ai_escalations SET status='resolved', resolved_at=NOW(), updated_at=NOW() WHERE id=$1`, id)
	s.markOwnerCallReminderAnswered(r.Context(), "ai_escalation", id)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "resolved"})
}

func (s *Server) sendOwnerWAQuoteMessage(ctx context.Context, deviceID, ownerJID, replyToGWMsgID, text string) error {
	if live, ok := s.liveGOWA(); ok {
		sendDev := s.resolveLiveSendDevice(ctx, live, strings.TrimSpace(deviceID))
		payload := map[string]any{
			"phone":   ownerJID,
			"message": text,
		}
		if strings.TrimSpace(replyToGWMsgID) != "" {
			payload["reply_message_id"] = strings.TrimSpace(replyToGWMsgID)
		}
		code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", sendDev, payload)
		if err != nil {
			return err
		}
		if code < 200 || code >= 300 {
			return errString(string(raw))
		}
		return nil
	}
	_, err := s.gw.SendText(ctx, struct {
		To              string `json:"to"`
		Body            string `json:"body"`
		QuotedMessageID string `json:"quoted_message_id,omitempty"`
	}{To: ownerJID, Body: text, QuotedMessageID: strings.TrimSpace(replyToGWMsgID)})
	return err
}

// polishOwnerGuidanceForClient turns brief Owner reply guidance into a polite, natural,
// ready-to-send WhatsApp CS reply (never mentioning "owner" and never inventing facts).
func (s *Server) polishOwnerGuidanceForClient(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, clientWAJID, clientName, summary, question, ownerGuidance string,
) (string, error) {
	guidance := strings.TrimSpace(ownerGuidance)
	if guidance == "" {
		return "", fmt.Errorf("balasan owner kosong")
	}
	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled || eff.Mode != "live" || strings.TrimSpace(eff.BaseURL) == "" || strings.TrimSpace(eff.APIKey) == "" {
		return formatListSpacing(formatClientSafeReply(ctx, s, guidance, clientName)), nil
	}

	var agent aiAgentDTO
	if dev := strings.TrimSpace(deviceID); dev != "" {
		var assignedID uuid.UUID
		if s.pool.QueryRow(ctx, `SELECT agent_id FROM session_ai_agents WHERE device_id = $1 LIMIT 1`, dev).Scan(&assignedID) == nil {
			if a, err := s.getAIAgentByID(ctx, assignedID); err == nil && a.IsActive {
				agent = a
			}
		}
	}
	if agent.ID == uuid.Nil && brandID != uuid.Nil {
		var bid uuid.UUID
		if s.pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id = $1 AND is_active = TRUE LIMIT 1`, brandID).Scan(&bid) == nil {
			if a, err := s.getAIAgentByID(ctx, bid); err == nil && a.IsActive {
				agent = a
			}
		}
	}
	if agent.ID == uuid.Nil {
		agent, _ = s.resolveAgentForDevice(ctx, deviceID)
	}

	histCtx := s.loadClientHistoryContext(ctx, brandID, custID, convID)
	recentHistory := make([]string, 0, 6)
	startIdx := len(histCtx.Messages) - 6
	if startIdx < 0 {
		startIdx = 0
	}
	for _, m := range histCtx.Messages[startIdx:] {
		recentHistory = append(recentHistory, fmt.Sprintf("[%s] %s: %s", m.Timestamp, m.Role, m.Body))
	}

	personality := strings.TrimSpace(agent.Personality)
	if personality == "" {
		personality = ai.DefaultGreetingSystemPrompt
	}
	model := eff.Model
	if strings.TrimSpace(agent.ModelOverride) != "" {
		model = strings.TrimSpace(agent.ModelOverride)
	}
	brandDisplayName, _ := s.loadBrandNameAndColor(ctx, brandID)
	provider := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, model)

	out, err := provider.GenerateDraft(ctx, ai.Request{
		BrandName:       brandDisplayName,
		CustomerName:    clientName,
		OmitProfileName: true,
		MessageText:     guidance,
		RecentHistory:   recentHistory,
		HistoryMessages: histCtx.Messages,
		SystemPrompt:    personality,
		Temperature:     agent.Temperature,
		MaxTokens:       agent.MaxTokens,
		ReasoningEffort: eff.ReasoningEffort,
		StageContext: map[string]any{
			"action":              "polish_owner_guidance",
			"owner_guidance":      guidance,
			"escalation_summary":  summary,
			"escalation_question": question,
			"instruction":         "Tim internal baru saja memberikan jawaban/arahan singkat pada field owner_guidance untuk menjawab pertanyaan klien terakhir di history_messages. Rapikan arahan tersebut menjadi balasan WhatsApp CS yang ramah, singkat, santai, dan sopan (1-3 kalimat). Sapa klien hanya dengan 'Kak'. DILARANG menyebut kata 'owner', 'tim internal', atau 'arahan'. DILARANG mengarang informasi/harga/jadwal di luar owner_guidance. Set needs_escalation=false dan isi draft_reply dengan balasan bersih siap kirim ke klien.",
		},
	})
	if err != nil {
		return "", err
	}
	polished := formatListSpacing(formatClientSafeReply(ctx, s, out.DraftReply, clientName))
	if strings.TrimSpace(polished) == "" {
		return "", fmt.Errorf("balasan hasil perapian AI kosong")
	}
	return polished, nil
}

// tryHandleOwnerEscalationReply intercepts a direct WhatsApp reply from the registered Owner
// quoting an ai_escalations message, polishes the Owner's brief answer with AI, sends it to the
// client while keeping ai_mode unchanged, records ai_runs, and confirms back to the Owner.
func (s *Server) tryHandleOwnerEscalationReply(ctx context.Context, p waHookPayload) (bool, map[string]any, int) {
	if p.FromMe || strings.HasSuffix(p.WAJID, "@g.us") {
		return false, nil, 0
	}
	quotedID := strings.TrimSpace(p.QuotedGatewayID)
	ownerGuidance := strings.TrimSpace(p.Body)
	if ownerGuidance == "" {
		return false, nil, 0
	}
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		return false, nil, 0
	}
	senderDigits := normalizeOwnerWAPhone(p.Phone)
	if senderDigits == "" {
		senderDigits = normalizeOwnerWAPhone(strings.Split(p.WAJID, "@")[0])
	}
	if senderDigits != ownerPhone {
		return false, nil, 0
	}

	ownerJID := ownerPhone + "@s.whatsapp.net"
	ownerDev := strings.TrimSpace(p.GatewayAccount)

	var (
		escID        uuid.UUID
		brandID      uuid.UUID
		convID       uuid.UUID
		custID       uuid.UUID
		summary      string
		question     string
		escReason    string
		escStatus    string
		convDeviceID string
		convAIMode   string
		clientWAJID  string
		clientName   string
		clientPhone  string
	)
	if quotedID != "" {
		err := s.pool.QueryRow(ctx, `
			SELECT e.id, e.brand_id, e.conversation_id, e.summary, e.question, COALESCE(e.reason_category, ''), e.status,
			       COALESCE(c.gateway_device_id, ''), COALESCE(c.ai_mode, 'auto'), c.customer_id,
			       COALESCE(cu.wa_jid, ''), COALESCE(cu.name, ''), COALESCE(cu.phone, '')
			FROM ai_escalations e
			JOIN conversations c ON c.id = e.conversation_id
			JOIN customers cu ON cu.id = c.customer_id
			WHERE e.gateway_message_id = $1
			ORDER BY e.created_at DESC
			LIMIT 1
		`, quotedID).Scan(
			&escID, &brandID, &convID, &summary, &question, &escReason, &escStatus,
			&convDeviceID, &convAIMode, &custID,
			&clientWAJID, &clientName, &clientPhone,
		)
		if err != nil {
			return false, nil, 0
		}
	} else {
		// Non-quoted reply fallback: if there is exactly ONE open escalation conversation within 15 minutes,
		// route Owner's reply straight to that client instead of dropping it.
		type openEscRow struct {
			id           uuid.UUID
			brandID      uuid.UUID
			convID       uuid.UUID
			custID       uuid.UUID
			summary      string
			question     string
			reason       string
			status       string
			convDeviceID string
			convAIMode   string
			clientWAJID  string
			clientName   string
			clientPhone  string
		}
		rows, qerr := s.pool.Query(ctx, `
			SELECT e.id, e.brand_id, e.conversation_id, e.summary, e.question, COALESCE(e.reason_category, ''), e.status,
			       COALESCE(c.gateway_device_id, ''), COALESCE(c.ai_mode, 'auto'), c.customer_id,
			       COALESCE(cu.wa_jid, ''), COALESCE(cu.name, ''), COALESCE(cu.phone, '')
			FROM ai_escalations e
			JOIN conversations c ON c.id = e.conversation_id
			JOIN customers cu ON cu.id = c.customer_id
			WHERE e.status = 'sent' AND e.created_at >= NOW() - interval '15 minutes'
			ORDER BY e.created_at DESC
			LIMIT 10
		`)
		if qerr != nil {
			return false, nil, 0
		}
		var openRows []openEscRow
		distinctConvs := make(map[uuid.UUID]bool)
		for rows.Next() {
			var r openEscRow
			if rows.Scan(&r.id, &r.brandID, &r.convID, &r.summary, &r.question, &r.reason, &r.status,
				&r.convDeviceID, &r.convAIMode, &r.custID, &r.clientWAJID, &r.clientName, &r.clientPhone) == nil {
				openRows = append(openRows, r)
				distinctConvs[r.convID] = true
			}
		}
		rows.Close()
		if len(openRows) == 0 {
			return false, nil, 0
		}
		if len(distinctConvs) > 1 {
			_ = s.sendOwnerWAQuoteMessage(ctx, ownerDev, ownerJID, p.GatewayMessageID,
				"Ada lebih dari 1 eskalasi klien yang sedang menunggu. Mohon swipe/reply langsung pesan eskalasi klien yang dimaksud ya.")
			return true, map[string]any{"status": "owner_escalation_ambiguous"}, http.StatusOK
		}
		top := openRows[0]
		escID = top.id
		brandID = top.brandID
		convID = top.convID
		custID = top.custID
		summary = top.summary
		question = top.question
		escReason = top.reason
		escStatus = top.status
		convDeviceID = top.convDeviceID
		convAIMode = top.convAIMode
		clientWAJID = top.clientWAJID
		clientName = top.clientName
		clientPhone = top.clientPhone
	}
	if escStatus == "resolved" {
		return true, map[string]any{"status": "owner_escalation_already_resolved", "escalation_id": escID}, http.StatusOK
	}

	tag, uerr := s.pool.Exec(ctx, `
		UPDATE ai_escalations
		SET status = 'resolved', resolved_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND status = 'sent'
	`, escID)
	if uerr != nil || tag.RowsAffected() == 0 {
		return true, map[string]any{"status": "owner_escalation_duplicate_ignored", "escalation_id": escID}, http.StatusOK
	}
	if ownerDev == "" {
		ownerDev = convDeviceID
	}

	polished, perr := s.polishOwnerGuidanceForClient(ctx, brandID, convID, custID, convDeviceID, clientWAJID, clientName, summary, question, ownerGuidance)
	if perr != nil {
		slog.Warn("owner escalation polish failed", "escalation_id", escID, "conv_id", convID, "err", perr)
		_, _ = s.pool.Exec(ctx, `
			UPDATE ai_escalations
			SET status = 'sent', resolved_at = NULL, last_error = $2, updated_at = NOW()
			WHERE id = $1
		`, escID, perr.Error())
		_ = s.sendOwnerWAQuoteMessage(ctx, ownerDev, ownerJID, p.GatewayMessageID,
			"⚠️ Gagal merapikan balasan lewat AI. Silakan reply ulang pesan eskalasi tadi atau balas langsung di Dashboard Ping!.")
		return true, map[string]any{"status": "owner_escalation_polish_failed", "escalation_id": escID, "error": perr.Error()}, http.StatusOK
	}

	// Parse Owner pricing BEFORE sending to client so auto-calculated DP (when Owner gives total only,
	// including from unknown_info / fallback_owner escalations like "45k") is included cleanly
	// and emitted as 1 single Dynamic QRIS image bubble with the polished text as caption.
	var (
		hasPricing bool
		totalAmt   int64
		dpAmt      int64
		autoDP     bool
	)
	if escReason == "needs_owner_price" || escReason == "unknown_info" || escReason == "fallback_owner" || escReason == "unreadable_attachment" {
		var brandPaySettings []byte
		_ = s.pool.QueryRow(ctx, `SELECT payment_settings FROM brands WHERE id = $1`, brandID).Scan(&brandPaySettings)
		totalAmt, dpAmt, autoDP, hasPricing = parseOwnerFlexiblePricing(ownerGuidance, polished, brandPaySettings)
		if hasPricing && autoDP {
			pLow := strings.ToLower(polished)
			if !strings.Contains(pLow, "dp") && !strings.Contains(pLow, "lunas") {
				polished = strings.TrimSpace(polished) + fmt.Sprintf("\n\nUntuk DP-nya %s ya Kak, sisanya setelah selesai.", formatRupiahID(dpAmt))
			} else if !strings.Contains(pLow, strings.ToLower(formatRupiahID(dpAmt))) && !strings.Contains(pLow, "rp") {
				polished = strings.TrimSpace(polished) + fmt.Sprintf(" (DP %s, sisanya setelah selesai).", formatRupiahID(dpAmt))
			}
		}
	} else {
		totalAmt, dpAmt, hasPricing = parseCustomPriceAndDP(ownerGuidance, polished)
	}

	// Stage the order first when Owner gave pricing so we can emit 1 single QRIS bubble directly (no separate text bubble!).
	var (
		stagedOrderID   uuid.UUID
		stagedOrderCode string
		stagedClientNum int
		orderNote       string
		qrisEmitted     bool
		outGWID         string
		serr            error
	)
	if hasPricing && dpAmt > 0 {
		customTitle := deriveCustomOrderTitle(question, polished, summary)
		if oid, ocode, cNum, oerr := s.upsertCustomOrderForDPOffer(ctx, brandID, convID, custID, customTitle, totalAmt, dpAmt, question); oerr == nil {
			stagedOrderID = oid
			stagedOrderCode = ocode
			stagedClientNum = cNum
			ordLabel := formatClientOrderLabel(stagedClientNum, customTitle, "")
			if ordLabel == "" {
				ordLabel = customTitle
			}
			dpTag := ""
			if autoDP {
				dpTag = " (DP otomatis 20–30%)"
			}
			orderNote = fmt.Sprintf("\n📋 Harga difixkan (%s • Total %s • DP %s%s).", ordLabel, formatRupiahID(totalAmt), formatRupiahID(dpAmt), dpTag)
		} else {
			slog.Warn("custom order upsert from owner reply failed", "escalation_id", escID, "conv_id", convID, "err", oerr)
		}
	}

	sendOrigin := "ai"
	if convAIMode == "manual" {
		sendOrigin = "owner_ui"
	}
	if stagedOrderID != uuid.Nil && dpAmt > 0 {
		isFull := dpAmt >= totalAmt && totalAmt > 0
		if qid, _, alreadySent, qerr := s.emitDPQRISWithCaptionOnce(ctx, brandID, convID, stagedOrderID, stagedOrderCode, convDeviceID, clientWAJID, dpAmt, isFull, polished, false); qerr == nil {
			qrisEmitted = !alreadySent
			outGWID = qid
			if !alreadySent {
				orderNote += " QRIS langsung terkirim (1 bubble)."
			} else {
				orderNote += " (QRIS sudah pernah dikirim sebelumnya, tidak dikirim ulang)."
			}
		} else {
			slog.Warn("owner escalation 1-bubble QRIS failed, falling back to text", "escalation_id", escID, "order_id", stagedOrderID, "err", qerr)
			outGWID, serr = s.sendOutboundStageText(ctx, brandID, convID, convDeviceID, clientWAJID, polished, sendOrigin)
		}
	} else {
		outGWID, serr = s.sendOutboundStageText(ctx, brandID, convID, convDeviceID, clientWAJID, polished, sendOrigin)
	}
	if serr != nil {
		slog.Warn("owner escalation send to client failed", "escalation_id", escID, "conv_id", convID, "err", serr)
		_, _ = s.pool.Exec(ctx, `
			UPDATE ai_escalations
			SET status = 'sent', resolved_at = NULL, last_error = $2, updated_at = NOW()
			WHERE id = $1
		`, escID, serr.Error())
		_ = s.sendOwnerWAQuoteMessage(ctx, ownerDev, ownerJID, p.GatewayMessageID,
			"⚠️ Gagal mengirim balasan ke klien. Silakan reply ulang pesan eskalasi tadi atau balas langsung di Dashboard Ping!.")
		return true, map[string]any{"status": "owner_escalation_send_failed", "escalation_id": escID, "error": serr.Error()}, http.StatusOK
	}
	// Resolve any older dangling open escalations for the same conversation cleanly.
	_, _ = s.pool.Exec(ctx, `
		UPDATE ai_escalations
		SET status = 'resolved', resolved_at = NOW(), updated_at = NOW()
		WHERE conversation_id = $1 AND status = 'sent'
	`, convID)
	s.markOwnerCallReminderAnswered(ctx, "ai_escalation", escID)
	_ = qrisEmitted

	runID := uuid.New()
	sOut := ai.StructuredResponse{
		Intent:     "owner_escalation_reply",
		DraftReply: polished,
		ModelID:    "owner-relay",
	}
	sb, _ := json.Marshal(sOut)
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO ai_runs (id, brand_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, status, usage_purpose, usage_detail)
		SELECT $1, $2, $3, chat_version, 'owner-relay', 'owner-relay-v1', 'owner_escalation_reply', $4, $5, 'sent', 'escalation_reply', 'Rapikan balasan eskalasi Owner'
		FROM conversations WHERE id = $3
	`, runID, brandID, convID, polished, sb)

	clientLabel := strings.TrimSpace(clientName)
	if clientPhone != "" && clientPhone != clientLabel {
		if clientLabel != "" {
			clientLabel += " (" + clientPhone + ")"
		} else {
			clientLabel = clientPhone
		}
	}
	if clientLabel == "" {
		clientLabel = strings.Split(clientWAJID, "@")[0]
	}
	_ = s.sendOwnerWAQuoteMessage(ctx, ownerDev, ownerJID, p.GatewayMessageID,
		fmt.Sprintf("✅ Sudah dikirim ke klien (%s):\n\n\"%s\"%s", clientLabel, polished, orderNote))

	if s.hub != nil {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "message", "device_id": convDeviceID, "chat_jid": clientWAJID, "message_id": outGWID, "origin": sendOrigin,
		}}, "owner")
	}
	return true, map[string]any{
		"status":        "owner_escalation_replied",
		"escalation_id": escID,
		"reply_sent":    polished,
	}, http.StatusOK
}
