package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/ws"
)

type escalationParams struct {
	BrandID        uuid.UUID
	ConversationID *uuid.UUID
	OrderID        *uuid.UUID
	OrderCode      string
	AIRunID        *uuid.UUID
	DeviceID       string
	CustomerName   string
	CustomerPhone  string
	CustomerWAJID  string
	ClientMessage  string
	IdempotencyKey string
	ReasonCategory string
	Summary        string
	Question       string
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
	case intent == "fallback_owner" && allow["fallback_owner"]:
		return true, "fallback_owner", "Mohon arahan untuk pesan pelanggan ini."
	case intent == "out_of_policy" && allow["out_of_policy"]:
		return true, "out_of_policy", "Apakah pengecualian kebijakan dapat diberikan?"
	}
	return false, "", ""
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
	if strings.TrimSpace(p.ClientMessage) != "" || strings.TrimSpace(p.CustomerName) != "" || strings.TrimSpace(p.CustomerPhone) != "" {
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
		if len(quote) > 400 {
			quote = quote[:400] + "…"
		}
		reasonLine := strings.TrimSpace(p.Summary)
		if reasonLine == "" {
			reasonLine = "Perlu dicek langsung oleh owner"
		}
		msgText = fmt.Sprintf("🔔 [%s] Perlu Cek Owner (Sesi: %s)\nKlien: %s\nAlasan: %s",
			brandName, devLabel, clientLabel, reasonLine)
		if quote != "" {
			msgText += fmt.Sprintf("\n\nPesan klien:\n\"%s\"", quote)
		}
		if q := strings.TrimSpace(p.Question); q != "" {
			msgText += "\n\nCatatan: " + q
		}
		msgText += "\n\nBuka chat di Ping!: " + internalLink
	} else {
		msgText = fmt.Sprintf("%s • %s. %s %s Buka percakapan di Ping! untuk meninjau (perlu login): %s",
			brandName, refLabel, strings.TrimSpace(p.Summary), strings.TrimSpace(p.Question), internalLink)
	}

	ownerJID := ownerPhone + "@s.whatsapp.net"
	dev := strings.TrimSpace(p.DeviceID)
	if dev == "" {
		if devs := s.listDeviceIDsForBrand(ctx, p.BrandID); len(devs) > 0 {
			dev = devs[0]
		}
	}

	var gwMsgID string
	var lastErr error
	attempts := 0
	totalTries := 1 + maxRetries // Decision A2: default 1 initial + 1 automatic retry = 2 tries
	for i := 0; i < totalTries; i++ {
		attempts++
		if live, ok := s.liveGOWA(); ok {
			sendDev := s.resolveLiveSendDevice(ctx, live, dev)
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
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "resolved"})
}
