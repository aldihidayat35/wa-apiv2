package httpapi

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/auth"
)

// stagingOrderCode returns a temporary code for unrecorded pre-DP drafts so
// official ORD-YYYY-NNN sequential codes are only consumed after DP/full ACC.
func stagingOrderCode(id uuid.UUID) string {
	return "DRAFT-" + strings.ToUpper(id.String()[:6])
}

// promoteOrderToRecordedTx atomically promotes an unrecorded pre-DP staging order
// to an official recorded order with a sequential ORD-YYYY-NNN code and client_order_number.
// Idempotent: if is_recorded is already TRUE, returns existing code and number unchanged.
func promoteOrderToRecordedTx(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) (orderCode string, clientOrderNum int, err error) {
	var (
		brandID    uuid.UUID
		custID     uuid.UUID
		isRecorded bool
	)
	if err = tx.QueryRow(ctx, `
		SELECT brand_id, customer_id, order_code, COALESCE(client_order_number, 0), COALESCE(is_recorded, TRUE)
		FROM orders
		WHERE id = $1
		FOR UPDATE
	`, orderID).Scan(&brandID, &custID, &orderCode, &clientOrderNum, &isRecorded); err != nil {
		return "", 0, err
	}
	if isRecorded {
		return orderCode, clientOrderNum, nil
	}
	if brandID == uuid.Nil {
		brandID = defaultBrandID
	}
	newCode := orderCode
	if newCode == "" || strings.HasPrefix(strings.ToUpper(newCode), "DRAFT-") {
		var seq int64
		_ = tx.QueryRow(ctx, `SELECT COUNT(*) + 1 FROM orders WHERE brand_id = $1 AND is_recorded = TRUE`, brandID).Scan(&seq)
		newCode = fmt.Sprintf("ORD-%d-%03d-%s", time.Now().Year(), seq, strings.ToUpper(orderID.String()[:3]))
	}
	newNum := clientOrderNum
	if newNum <= 0 {
		n, nerr := allocateClientOrderNumberTx(ctx, tx, brandID, custID)
		if nerr != nil {
			return "", 0, nerr
		}
		newNum = n
	}
	var numPtr *int
	if newNum > 0 {
		nn := newNum
		numPtr = &nn
	}
	if _, err = tx.Exec(ctx, `
		UPDATE orders
		SET is_recorded = TRUE,
		    recorded_at = COALESCE(recorded_at, NOW()),
		    order_code = $2,
		    client_order_number = $3,
		    updated_at = NOW()
		WHERE id = $1
	`, orderID, newCode, numPtr); err != nil {
		return "", 0, err
	}
	return newCode, newNum, nil
}

// loadConversationMemoryResetAt returns the memory_reset_at timestamp for convID (or nil).
func (s *Server) loadConversationMemoryResetAt(ctx context.Context, convID uuid.UUID) *time.Time {
	if s.pool == nil || convID == uuid.Nil {
		return nil
	}
	var resetAt *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT memory_reset_at FROM conversations WHERE id = $1`, convID).Scan(&resetAt); err != nil {
		return nil
	}
	return resetAt
}

// pendingDraftDTO represents an unrecorded pre-DP staging draft surfaced as a compact banner in Inbox.
type pendingDraftDTO struct {
	ID                     uuid.UUID  `json:"id"`
	Title                  string     `json:"title"`
	ServiceName            string     `json:"service_name"`
	AgentStage             string     `json:"agent_stage"`
	TotalAmount            int64      `json:"total_amount"`
	DPAmount               int64      `json:"dp_amount"`
	DPQRISSentAt           *time.Time `json:"dp_qris_sent_at"`
	PaymentReportedAt      *time.Time `json:"payment_reported_at"`
	HasPendingVerification bool       `json:"has_pending_verification"`
	UpdatedAt              time.Time  `json:"updated_at"`
}

func (s *Server) loadConversationPendingDraft(ctx context.Context, convID uuid.UUID) *pendingDraftDTO {
	if s.pool == nil || convID == uuid.Nil {
		return nil
	}
	var d pendingDraftDTO
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.title, COALESCE(sv.name, o.title), COALESCE(o.agent_stage, ''),
		       COALESCE(o.net_amount, o.total_amount, 0),
		       COALESCE(NULLIF(o.dp_offered_amount, 0), NULLIF(o.dp_amount, 0), 0),
		       o.dp_qris_sent_at, o.payment_reported_at,
		       EXISTS(SELECT 1 FROM dp_verification_requests dv WHERE dv.order_id = o.id AND dv.status = 'pending'),
		       o.updated_at
		FROM orders o
		LEFT JOIN services sv ON sv.id = o.service_id
		WHERE o.conversation_id = $1
		  AND o.is_recorded = FALSE
		  AND o.status IN ('draft', 'awaiting_initial_payment')
		  AND o.payment_status = 'unpaid'
		ORDER BY o.updated_at DESC
		LIMIT 1
	`, convID).Scan(
		&d.ID, &d.Title, &d.ServiceName, &d.AgentStage,
		&d.TotalAmount, &d.DPAmount, &d.DPQRISSentAt, &d.PaymentReportedAt,
		&d.HasPendingVerification, &d.UpdatedAt,
	)
	if err != nil {
		return nil
	}
	return &d
}

// applyConversationMemoryAction resets or restores AI memory for a conversation without
// ever deleting chat messages or recorded orders.
func (s *Server) applyConversationMemoryAction(ctx context.Context, convID, brandID uuid.UUID, waJID string, actorUserID *uuid.UUID, mode string) (map[string]any, int, error) {
	if mode == "" {
		mode = "reset"
	}
	if mode != "reset" && mode != "restore" {
		return nil, http.StatusBadRequest, fmt.Errorf("mode harus 'reset' atau 'restore'")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	defer tx.Rollback(ctx)

	if brandID == uuid.Nil || strings.TrimSpace(waJID) == "" {
		_ = tx.QueryRow(ctx, `
			SELECT cv.brand_id, COALESCE(c.wa_jid, '')
			FROM conversations cv
			JOIN customers c ON c.id = cv.customer_id
			WHERE cv.id = $1
		`, convID).Scan(&brandID, &waJID)
	}

	if mode == "reset" {
		var resetAt time.Time
		if err = tx.QueryRow(ctx, `
			UPDATE conversations
			SET memory_reset_at = NOW(),
			    memory_reset_by = $2,
			    active_order_id = NULL,
			    updated_at = NOW()
			WHERE id = $1
			RETURNING memory_reset_at
		`, convID, actorUserID).Scan(&resetAt); err != nil {
			return nil, http.StatusNotFound, fmt.Errorf("percakapan tidak ditemukan")
		}
		if strings.TrimSpace(waJID) != "" {
			_, _ = tx.Exec(ctx, `
				UPDATE ai_agent_memories
				SET archived_at = NOW(), updated_at = NOW()
				WHERE customer_wa_jid = $1
				  AND archived_at IS NULL
				  AND agent_id IN (SELECT id FROM ai_agents WHERE brand_id = $2)
			`, strings.TrimSpace(waJID), brandID)
		}
		_, _ = tx.Exec(ctx, `
			UPDATE orders
			SET status = 'cancelled', agent_stage = NULL, updated_at = NOW()
			WHERE conversation_id = $1
			  AND is_recorded = FALSE
			  AND payment_status = 'unpaid'
			  AND status IN ('draft', 'awaiting_initial_payment')
		`, convID)
		_, _ = tx.Exec(ctx, `
			UPDATE conversation_pending_clarifications
			SET status = 'expired', updated_at = NOW()
			WHERE conversation_id = $1 AND status = 'pending'
		`, convID)
		if err = tx.Commit(ctx); err != nil {
			return nil, http.StatusInternalServerError, err
		}
		return map[string]any{
			"status":          "reset",
			"conversation_id": convID,
			"memory_reset_at": resetAt,
		}, http.StatusOK, nil
	}

	// mode == "restore"
	tag, err := tx.Exec(ctx, `
		UPDATE conversations
		SET memory_reset_at = NULL,
		    memory_reset_by = NULL,
		    updated_at = NOW()
		WHERE id = $1
	`, convID)
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if tag.RowsAffected() == 0 {
		return nil, http.StatusNotFound, fmt.Errorf("percakapan tidak ditemukan")
	}
	if strings.TrimSpace(waJID) != "" {
		_, _ = tx.Exec(ctx, `
			UPDATE ai_agent_memories
			SET archived_at = NULL, updated_at = NOW()
			WHERE customer_wa_jid = $1
			  AND archived_at IS NOT NULL
			  AND agent_id IN (SELECT id FROM ai_agents WHERE brand_id = $2)
		`, strings.TrimSpace(waJID), brandID)
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, http.StatusInternalServerError, err
	}
	return map[string]any{
		"status":          "restored",
		"conversation_id": convID,
		"memory_reset_at": nil,
	}, http.StatusOK, nil
}

func (s *Server) handleGowaChatMemoryReset(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	jid := strings.TrimSpace(chi.URLParam(r, "jid"))
	if jid == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_jid"})
		return
	}
	var req struct {
		DeviceID string `json:"device_id"`
		Mode     string `json:"mode"`
	}
	_ = readJSON(r, &req)
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" {
		deviceID = strings.TrimSpace(r.URL.Query().Get("device_id"))
	}
	if deviceID == "" {
		deviceID = "wa-default"
	}
	brandID, _ := s.resolveBrandForDevice(r.Context(), deviceID)
	if brandID == uuid.Nil {
		brandID = s.ensureDefaultBrand(r.Context())
	}
	_, convID, _, err := s.ensureCustomerForJIDWithDevice(r.Context(), deviceID, jid, "")
	if err != nil || convID == uuid.Nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "ensure_conversation_failed"})
		return
	}
	var actorID *uuid.UUID
	if p.UserID != uuid.Nil {
		uid := p.UserID
		actorID = &uid
	}
	resp, code, aerr := s.applyConversationMemoryAction(r.Context(), convID, brandID, jid, actorID, strings.ToLower(strings.TrimSpace(req.Mode)))
	if aerr != nil {
		writeJSON(w, code, map[string]any{"error": "memory_reset_failed", "message": aerr.Error()})
		return
	}
	writeJSON(w, code, resp)
}

func (s *Server) handleConvMemoryReset(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Mode string `json:"mode"`
	}
	_ = readJSON(r, &req)
	var actorID *uuid.UUID
	if p.UserID != uuid.Nil {
		uid := p.UserID
		actorID = &uid
	}
	resp, code, aerr := s.applyConversationMemoryAction(r.Context(), convID, uuid.Nil, "", actorID, strings.ToLower(strings.TrimSpace(req.Mode)))
	if aerr != nil {
		writeJSON(w, code, map[string]any{"error": "memory_reset_failed", "message": aerr.Error()})
		return
	}
	writeJSON(w, code, resp)
}

func (s *Server) handleDiscardOrderDraft(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var isRecorded bool
	var payStatus string
	var convID *uuid.UUID
	if err := tx.QueryRow(ctx, `
		SELECT COALESCE(is_recorded, TRUE), COALESCE(payment_status, 'unpaid'), conversation_id
		FROM orders WHERE id = $1 FOR UPDATE
	`, orderID).Scan(&isRecorded, &payStatus, &convID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if isRecorded || payStatus != "unpaid" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "cannot_discard_recorded",
			"message": "Pesanan ini sudah tercatat/dibayar. Gunakan tombol Batal Pesanan.",
		})
		return
	}
	_, _ = tx.Exec(ctx, `UPDATE invoices SET status='cancelled', updated_at=NOW() WHERE order_id=$1 AND status IN ('created','pending')`, orderID)
	_, _ = tx.Exec(ctx, `UPDATE dp_verification_requests SET status='rejected', updated_at=NOW() WHERE order_id=$1 AND status='pending'`, orderID)
	_, _ = tx.Exec(ctx, `UPDATE orders SET status='cancelled', agent_stage=NULL, updated_at=NOW() WHERE id=$1`, orderID)
	if convID != nil {
		_, _ = tx.Exec(ctx, `UPDATE conversations SET active_order_id=NULL, updated_at=NOW() WHERE id=$1 AND active_order_id=$2`, *convID, orderID)
	}
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(ctx, actor, "order.draft_discarded", "order", orderID.String(), map[string]any{"order_id": orderID})
	writeJSON(w, http.StatusOK, map[string]any{"status": "discarded", "order_id": orderID})
}

// tryHandleLatePaymentProofAfterACC responds warmly when a client sends a payment-proof screenshot
// shortly after Owner already ACC'd the payment (within 30 minutes), and alerts Owner if amount differs.
func (s *Server) tryHandleLatePaymentProofAfterACC(
	ctx context.Context,
	brandID, convID uuid.UUID,
	deviceID, waJID string,
	proof *paymentProofAlertPayload,
	autoSend bool,
) (handled bool, reply string, err error) {
	if s.pool == nil || proof == nil || convID == uuid.Nil {
		return false, "", nil
	}
	// Only trigger when NO unpaid order is currently awaiting payment/verification.
	awaiting, _ := s.hasPendingPaymentOrderForConv(ctx, brandID, convID)
	if awaiting {
		return false, "", nil
	}
	var orderID uuid.UUID
	var orderCode string
	var expectedAmt int64
	qerr := s.pool.QueryRow(ctx, `
		SELECT dv.order_id, o.order_code, dv.expected_amount
		FROM dp_verification_requests dv
		JOIN orders o ON o.id = dv.order_id
		WHERE dv.brand_id = $1
		  AND dv.conversation_id = $2
		  AND dv.status = 'verified'
		  AND dv.verified_at >= NOW() - interval '30 minutes'
		ORDER BY dv.verified_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&orderID, &orderCode, &expectedAmt)
	if qerr != nil {
		return false, "", nil
	}

	reply = "Terima kasih Kak, bukti pembayarannya sudah kami terima dan simpan ya. Pembayaran tadi sudah terkonfirmasi dan pesanannya sedang kami proses 😊"
	if autoSend {
		if _, serr := s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai"); serr != nil {
			slog.Warn("late_payment_proof.reply_failed", "order_id", orderID, "err", serr)
		}
	}

	// Alert Owner only if Vision extracted a concrete amount that differs from expected_amount.
	if proof.Analysis != nil && proof.Analysis.Amount > 0 && expectedAmt > 0 && proof.Analysis.Amount != expectedAmt {
		ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(ctx).OwnerWANumber)
		if ownerPhone != "" {
			if live, ok := s.liveGOWA(); ok {
				d := s.resolveLiveSendDevice(ctx, live, deviceID)
				alertMsg := fmt.Sprintf(
					"ℹ️ Bukti Bayar Susulan — Nominal Berbeda\n\n• Order: %s\n• Tagihan ACC: %s\n• Terbaca di struk: %s\n\nMohon dicek ulang ya.",
					orderCode,
					formatRupiahID(expectedAmt),
					formatRupiahID(proof.Analysis.Amount),
				)
				_, _, _ = live.ProxyJSON(ctx, http.MethodPost, "/send/message", d, map[string]any{
					"phone":   ownerPhone + "@s.whatsapp.net",
					"message": alertMsg,
				})
			}
		}
	}
	return true, reply, nil
}
