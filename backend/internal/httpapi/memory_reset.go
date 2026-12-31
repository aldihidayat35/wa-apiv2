package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/ws"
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

// expireStaleOrderDrafts silently cancels unrecorded unpaid drafts inactive longer than
// ai_draft_auto_expire_hours (default 24h), excluding any draft awaiting Owner payment ACC.
// Also soft-resets conversations.memory_reset_at so AI doesn't collide with abandoned draft context,
// while preserving full chat messages, active recorded orders, and on-demand chat recall.
func (s *Server) expireStaleOrderDrafts(ctx context.Context, convIDFilter *uuid.UUID) int {
	if s.pool == nil {
		return 0
	}
	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.DraftAutoExpireEnabled || eff.DraftAutoExpireHours <= 0 {
		return 0
	}
	now := s.dndNow()
	cutoff := now.Add(-time.Duration(eff.DraftAutoExpireHours) * time.Hour)

	rows, err := s.pool.Query(ctx, `
		SELECT o.id, o.brand_id, o.conversation_id, COALESCE(c.wa_jid, '')
		FROM orders o
		LEFT JOIN customers c ON c.id = o.customer_id
		WHERE COALESCE(o.is_recorded, FALSE) = FALSE
		  AND COALESCE(o.payment_status, 'unpaid') = 'unpaid'
		  AND o.status IN ('draft', 'awaiting_initial_payment')
		  AND COALESCE(o.agent_stage, '') <> 'MENUNGGU_VERIFIKASI_OWNER'
		  AND NOT EXISTS (
		      SELECT 1 FROM dp_verification_requests dv
		      WHERE dv.order_id = o.id AND dv.status = 'pending'
		  )
		  AND o.updated_at <= $1
		  AND ($2::uuid IS NULL OR o.conversation_id = $2)
		ORDER BY o.updated_at ASC
		LIMIT 50
	`, cutoff, convIDFilter)
	if err != nil {
		slog.Warn("draft_auto_expire.query_failed", "err", err)
		return 0
	}
	type staleDraftRow struct {
		id      uuid.UUID
		brandID uuid.UUID
		convID  *uuid.UUID
		waJID   string
	}
	candidates := make([]staleDraftRow, 0)
	for rows.Next() {
		var r staleDraftRow
		if rows.Scan(&r.id, &r.brandID, &r.convID, &r.waJID) == nil {
			candidates = append(candidates, r)
		}
	}
	rows.Close()
	if len(candidates) == 0 {
		return 0
	}

	expired := 0
	for _, cand := range candidates {
		tx, terr := s.pool.Begin(ctx)
		if terr != nil {
			continue
		}
		_, _ = tx.Exec(ctx, `
			UPDATE invoices SET status = 'cancelled', updated_at = NOW()
			WHERE order_id = $1 AND status IN ('created', 'pending')
		`, cand.id)
		tag, uerr := tx.Exec(ctx, `
			UPDATE orders
			SET status = 'cancelled', agent_stage = NULL, updated_at = NOW()
			WHERE id = $1
			  AND COALESCE(is_recorded, FALSE) = FALSE
			  AND COALESCE(payment_status, 'unpaid') = 'unpaid'
			  AND status IN ('draft', 'awaiting_initial_payment')
			  AND COALESCE(agent_stage, '') <> 'MENUNGGU_VERIFIKASI_OWNER'
		`, cand.id)
		if uerr != nil || tag.RowsAffected() == 0 {
			_ = tx.Rollback(ctx)
			continue
		}
		if cand.convID != nil && *cand.convID != uuid.Nil {
			_, _ = tx.Exec(ctx, `
				UPDATE conversations
				SET memory_reset_at = GREATEST(COALESCE(memory_reset_at, '-infinity'::timestamptz), $2),
				    active_order_id = CASE WHEN active_order_id = $3 THEN NULL ELSE active_order_id END,
				    updated_at = NOW()
				WHERE id = $1
			`, *cand.convID, now, cand.id)
			if _, err := tx.Exec(ctx, `
				UPDATE conversation_pending_clarifications
				SET status = 'cancelled', updated_at = NOW()
				WHERE conversation_id = $1 AND status = 'pending'
			`, *cand.convID); err != nil {
				slog.Warn("draft_auto_expire.clear_clarification_failed", "order_id", cand.id, "err", err)
			}
			if strings.TrimSpace(cand.waJID) != "" {
				_, _ = tx.Exec(ctx, `
					UPDATE ai_agent_memories
					SET archived_at = NOW(), updated_at = NOW()
					WHERE customer_wa_jid = $1
					  AND archived_at IS NULL
					  AND agent_id IN (SELECT id FROM ai_agents WHERE brand_id = $2)
				`, strings.TrimSpace(cand.waJID), cand.brandID)
			}
		}
		if cerr := tx.Commit(ctx); cerr != nil {
			slog.Warn("draft_auto_expire.commit_failed", "order_id", cand.id, "err", cerr)
			continue
		}
		expired++
		slog.Info("draft_auto_expire.expired", "order_id", cand.id, "conversation_id", cand.convID, "max_hours", eff.DraftAutoExpireHours)
		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{
				Type: "order.updated",
				Payload: map[string]any{
					"order_id": cand.id,
					"brand_id": cand.brandID,
					"status":   "cancelled",
					"reason":   "draft_auto_expired",
				},
			}, "owner")
		}
	}
	return expired
}

func (s *Server) loadConversationPendingDraft(ctx context.Context, convID uuid.UUID) *pendingDraftDTO {
	if s.pool == nil || convID == uuid.Nil {
		return nil
	}
	_ = s.expireStaleOrderDrafts(ctx, &convID)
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
	if _, err := tx.Exec(ctx, `UPDATE invoices SET status='cancelled', updated_at=NOW() WHERE order_id=$1 AND status IN ('created','pending')`, orderID); err != nil {
		slog.Error("discard_order_draft.cancel_invoices_failed", "order_id", orderID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal membatalkan tagihan draft"})
		return
	}
	if _, err := tx.Exec(ctx, `
		UPDATE owner_call_reminders
		SET status='cancelled', updated_at=NOW()
		WHERE source_type='dp_verification'
		  AND source_id IN (SELECT id FROM dp_verification_requests WHERE order_id=$1)
		  AND status='pending'
	`, orderID); err != nil {
		slog.Error("discard_order_draft.cancel_call_reminders_failed", "order_id", orderID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal membatalkan pengingat telepon draft"})
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE dp_verification_requests SET status='cancelled', updated_at=NOW() WHERE order_id=$1 AND status='pending'`, orderID); err != nil {
		slog.Error("discard_order_draft.cancel_dp_verify_failed", "order_id", orderID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal membatalkan permintaan verifikasi DP"})
		return
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET status='cancelled', agent_stage=NULL, updated_at=NOW() WHERE id=$1`, orderID); err != nil {
		slog.Error("discard_order_draft.cancel_order_failed", "order_id", orderID, "err", err)
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal membatalkan draft pesanan"})
		return
	}
	if convID != nil {
		if _, err := tx.Exec(ctx, `UPDATE conversations SET active_order_id=NULL, updated_at=NOW() WHERE id=$1 AND active_order_id=$2`, *convID, orderID); err != nil {
			slog.Error("discard_order_draft.clear_active_order_failed", "order_id", orderID, "conv_id", *convID, "err", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal membersihkan tautan draft aktif"})
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		slog.Error("discard_order_draft.commit_failed", "order_id", orderID, "err", err)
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
	var verifiedAt time.Time
	qerr := s.pool.QueryRow(ctx, `
		SELECT dv.order_id, o.order_code, dv.expected_amount, dv.verified_at
		FROM dp_verification_requests dv
		JOIN orders o ON o.id = dv.order_id
		WHERE dv.brand_id = $1
		  AND dv.conversation_id = $2
		  AND dv.status = 'verified'
		  AND dv.verified_at >= NOW() - interval '30 minutes'
		ORDER BY dv.verified_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&orderID, &orderCode, &expectedAmt, &verifiedAt)
	if qerr != nil {
		return false, "", nil
	}

	// Never send late payment-proof acknowledgment more than once for the same verified payment.
	var alreadyAcked bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM ai_runs
			WHERE brand_id = $1
			  AND conversation_id = $2
			  AND intent = 'late_payment_proof_ack'
			  AND created_at >= $3
		)
	`, brandID, convID, verifiedAt).Scan(&alreadyAcked)
	if alreadyAcked {
		return false, "", nil
	}

	reply = "Siap Kak, bukti bayarnya sudah masuk ya. Pembayaran sudah terkonfirmasi dan pesanannya sedang diproses 😊"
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

var numberedListItemRe = regexp.MustCompile(`(?m)(?:^|\s)1[.)]\s*\S.*(?:^|\s)2[.)]\s*\S`)

func batchContainsGatewayMessageID(batch debouncedBatch, gwID string) bool {
	gwID = strings.TrimSpace(gwID)
	if gwID == "" {
		return false
	}
	for _, m := range batch.Messages {
		if strings.TrimSpace(m.GatewayMessageID) == gwID || strings.TrimSpace(m.QuotedGatewayID) == gwID {
			return true
		}
	}
	for _, q := range batch.QuotedGatewayIDs {
		if strings.TrimSpace(q) == gwID {
			return true
		}
	}
	return false
}

func isActiveOrderAdditionalInstruction(msg string) bool {
	clean := strings.TrimSpace(msg)
	if len(clean) < 8 {
		return false
	}
	if _, isAck := isTinyEmojiOrThanksAck(clean); isAck {
		return false
	}
	low := strings.ToLower(clean)
	for _, block := range []string{
		"apakah sudah", "udah selesai", "sudah selesai", "udah jadi", "sudah jadi",
		"gimana progres", "gmn progres", "progresnya", "progressnya",
		"belum ya", "blm ya", "kapan selesai", "kapan jadi", "cek progres",
		"revisi", "batal", "cancel",
		"order lagi", "pesan lagi", "mau joki", "mau order", "mau pesan",
		"sudah bayar", "udah bayar", "sudah tf", "udah tf", "sudah transfer", "udah transfer",
		"bukti bayar", "bukti tf", "bukti transfer",
	} {
		if strings.Contains(low, block) {
			return false
		}
	}
	// Numbered instruction list (e.g. "1.Exclude Quotes, 2.Exclude Bibliography")
	if numberedListItemRe.MatchString(strings.ReplaceAll(clean, "\n", " ")) {
		return true
	}
	for _, kw := range []string{
		"filter", "exclude", "aktifin", "aktifkan", "pakai ", "pake ",
		"catatan", "tambahan", "jangan lupa", "tolong masukin", "tolong tambah",
		"format", "judul", "nama ", "nim", "dosen", "kampus", "deadline",
		"referensi", "daftar pustaka", "kutipan", "halaman", "font", "spasi", "bab ",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// tryHandleActiveOrderAdditionalInstruction records concrete client instructions sent after an order
// is already active/DIPROSES (e.g., Turnitin filter exclusions), appends them to orders.summary_text,
// orders.brief_notes, and a new order_briefs version, notifies Owner WA concisely, and replies warmly
// without repeating any payment confirmation text.
func (s *Server) tryHandleActiveOrderAdditionalInstruction(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, custName, inboundText, inboundMsgID string,
	autoSend bool,
) (handled bool, reply string) {
	if s.pool == nil || !isActiveOrderAdditionalInstruction(inboundText) {
		return false, ""
	}
	var orderID uuid.UUID
	var orderCode, orderTitle, summaryText string
	var rawNotes []byte
	qerr := s.pool.QueryRow(ctx, `
		SELECT id, order_code, title, COALESCE(summary_text, ''), COALESCE(brief_notes, '[]'::jsonb)
		FROM orders
		WHERE brand_id = $1
		  AND conversation_id = $2
		  AND is_recorded = TRUE
		  AND status = 'active'
		  AND COALESCE(agent_stage, '') = 'DIPROSES'
		ORDER BY updated_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&orderID, &orderCode, &orderTitle, &summaryText, &rawNotes)
	if qerr != nil {
		return false, ""
	}

	cleanText := strings.TrimSpace(inboundText)
	if cleanText == "" {
		return false, ""
	}
	var notes []StageBriefNote
	_ = json.Unmarshal(rawNotes, &notes)
	notes = append(notes, StageBriefNote{
		Text:        cleanText,
		SourceMsgID: strings.TrimSpace(inboundMsgID),
		Scope:       "additional_instruction",
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	})
	notesB, _ := json.Marshal(notes)

	newSummary := strings.TrimSpace(summaryText)
	noteLine := "Catatan Tambahan Klien: " + cleanText
	if newSummary == "" {
		newSummary = noteLine
	} else if !strings.Contains(strings.ToLower(newSummary), strings.ToLower(cleanText)) {
		newSummary = newSummary + "\n" + noteLine
	}

	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return false, ""
	}
	if _, uerr := tx.Exec(ctx, `
		UPDATE orders
		SET brief_notes = $2,
		    summary_text = $3,
		    summary_version = GREATEST(COALESCE(summary_version, 0), 0) + 1,
		    updated_at = NOW()
		WHERE id = $1
	`, orderID, notesB, newSummary); uerr != nil {
		_ = tx.Rollback(ctx)
		return false, ""
	}

	var nextBriefVer int
	var prevDeliv, prevSpecs, prevOwnerNotes string
	var prevDeadline *time.Time
	_ = tx.QueryRow(ctx, `
		SELECT COALESCE(version, 0), COALESCE(deliverables, $2), COALESCE(specs, ''), deadline_at, COALESCE(owner_notes, '')
		FROM order_briefs WHERE order_id = $1 ORDER BY version DESC LIMIT 1
	`, orderID, orderTitle).Scan(&nextBriefVer, &prevDeliv, &prevSpecs, &prevDeadline, &prevOwnerNotes)
	if prevDeliv == "" {
		prevDeliv = orderTitle
	}
	if prevSpecs == "" {
		prevSpecs = newSummary
	} else if !strings.Contains(strings.ToLower(prevSpecs), strings.ToLower(cleanText)) {
		prevSpecs = prevSpecs + "\n" + noteLine
	}
	if _, berr := tx.Exec(ctx, `
		INSERT INTO order_briefs (id, order_id, version, deliverables, specs, deadline_at, owner_notes, worker_visible_summary)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`, uuid.New(), orderID, nextBriefVer+1, prevDeliv, prevSpecs, prevDeadline, prevOwnerNotes, newSummary); berr != nil {
		_ = tx.Rollback(ctx)
		return false, ""
	}
	if cerr := tx.Commit(ctx); cerr != nil {
		return false, ""
	}

	// Forward concise alert to Owner WA so additional client instructions are never missed.
	ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(ctx).OwnerWANumber)
	if ownerPhone != "" {
		if live, ok := s.liveGOWA(); ok {
			brandName, _ := s.loadBrandNameAndColor(ctx, brandID)
			phone := strings.Split(waJID, "@")[0]
			d := s.resolveLiveSendDevice(ctx, live, deviceID)
			alertMsg := fmt.Sprintf(
				"📝 *CATATAN TAMBAHAN ORDER*\n\n• Brand: %s\n• Order: %s — %s\n• Klien: %s (%s)\n• Tambahan:\n%s\n\nSudah otomatis ditambahkan ke catatan order.",
				brandName, orderCode, orderTitle, custName, phone, cleanText,
			)
			_, _, _ = live.ProxyJSON(ctx, http.MethodPost, "/send/message", d, map[string]any{
				"phone":   ownerPhone + "@s.whatsapp.net",
				"message": alertMsg,
			})
		}
	}

	fallback := "Siap Kak, catatannya sudah kami masukkan ke pesanan dan langsung diteruskan ke tim ya 😊"
	reply = s.composeStageReplyWithAI(ctx, brandID, convID, custID, deviceID, waJID, custName, cleanText, map[string]any{
		"stage":                  "DIPROSES",
		"action":                 "additional_instruction_recorded",
		"order_code":             orderCode,
		"service_name":           orderTitle,
		"instruction_text":       cleanText,
		"forbid_payment_mention": true,
		"instruction":            "Konfirmasi singkat & ramah bahwa instruksi/catatan tambahan klien (instruction_text) sudah dimasukkan ke pesanan dan diteruskan ke tim. DILARANG menyebut bukti pembayaran, konfirmasi bayar, atau status lunas.",
	}, fallback)
	if autoSend {
		if _, serr := s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai"); serr != nil {
			slog.Warn("active_order_note.reply_failed", "order_id", orderID, "err", serr)
		}
	}
	slog.Info("active_order_note.recorded", "order_id", orderID, "order_code", orderCode, "conv_id", convID)
	return true, reply
}

func hasReorderOrNewOrderSignal(msg string, hasNonProofDoc bool) bool {
	if hasNonProofDoc {
		return true
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	for _, kw := range []string{
		"file baru", "dokumen baru", "cek lagi", "cek ulang", "di cek lagi", "dicek lagi",
		"order lagi", "pesan lagi", "reorder", "re-order", "pre-order", "preorder",
		"yang baru", "yg baru", "order baru", "mau cek", "mau pesan", "mau order",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

const paymentProofCheckAckMessage = "Siap Kak, kami cek dulu pembayarannya ya 😊"

// hasRecentPaymentCheckAck avoids duplicate "kami cek dulu pembayarannya" replies when a client sends multiple screenshots back-to-back.
func (s *Server) hasRecentPaymentCheckAck(ctx context.Context, convID uuid.UUID) bool {
	if s.pool == nil || convID == uuid.Nil {
		return false
	}
	var exists bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM messages
			WHERE conversation_id = $1 AND direction = 'outbound' AND origin = 'ai'
			  AND (LOWER(COALESCE(body, '')) LIKE '%kami cek dulu pembayarannya%'
			       OR LOWER(COALESCE(body, '')) LIKE '%pembayaran masih dalam pengecekan%')
			  AND sent_at >= NOW() - interval '3 minutes'
		)
	`, convID).Scan(&exists)
	return exists
}

// tryHandleProactivePaymentProof handles unsolicited/reorder payment-proof screenshots
// (e.g., returning client paid directly to a previous QRIS before a new invoice was issued).
// It reconciles the intended service/amount, creates or updates a staging draft order + pending invoice +
// dp_verification_requests row, links any accompanying document attachment, notifies Owner WA for Reply ACC,
// and replies warmly without confirming payment success prematurely.
func (s *Server) tryHandleProactivePaymentProof(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, custName, combinedInbound string,
	waitedAtts []chatAttachmentRow,
	proof *paymentProofAlertPayload,
	autoSend bool,
) (handled bool, reply string, err error) {
	if s.pool == nil || proof == nil || convID == uuid.Nil {
		return false, "", nil
	}

	hasNonProofDoc := false
	for _, a := range waitedAtts {
		if a.ID == proof.AttachmentID || a.GatewayMessageID == proof.SourceMsgID {
			continue
		}
		if a.InferredRole != "payment_proof" {
			hasNonProofDoc = true
			break
		}
	}

	// Check existing unpaid pre-payment draft order.
	var draftID uuid.UUID
	var draftCode, draftTitle string
	var draftSvcID *uuid.UUID
	var draftNet int64
	hasDraft := s.pool.QueryRow(ctx, `
		SELECT id, order_code, title, service_id, COALESCE(net_amount, 0)
		FROM orders
		WHERE brand_id = $1 AND conversation_id = $2
		  AND status = 'draft' AND COALESCE(payment_status, 'unpaid') = 'unpaid'
		  AND COALESCE(agent_stage, '') IN ('SAPAAN_AWAL', 'MENUNGGU_FORM', 'VALIDASI_FORM', 'GALI_KEBUTUHAN', 'MENUNGGU_SETUJU_DP')
		ORDER BY updated_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&draftID, &draftCode, &draftTitle, &draftSvcID, &draftNet) == nil

	// If an ACTIVE (not closed/cancelled) order was verified < 30m ago AND there is no unpaid draft
	// AND no reorder/new-file signal, let tryHandleLatePaymentProofAfterACC handle it as a duplicate proof.
	var recentActiveVerified bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1
			FROM dp_verification_requests dv
			JOIN orders o ON o.id = dv.order_id
			WHERE dv.brand_id = $1 AND dv.conversation_id = $2
			  AND dv.status = 'verified'
			  AND dv.verified_at >= NOW() - interval '30 minutes'
			  AND o.status = 'active'
		)
	`, brandID, convID).Scan(&recentActiveVerified)
	if recentActiveVerified && !hasDraft && !hasReorderOrNewOrderSignal(combinedInbound, hasNonProofDoc) {
		return false, "", nil
	}

	proofAmt := int64(0)
	if proof.Analysis != nil && proof.Analysis.Amount > 0 {
		proofAmt = proof.Analysis.Amount
	}

	// Resolve intended service & amount strictly from chat context, active draft, or recent closed order
	// (including clean multiples like Rp20.000 = 2 × Rp10.000 Cek Turnitin).
	// NEVER blindly guess an unrelated catalog service purely by exact price!
	var resolvedSvcID *uuid.UUID
	var resolvedSvcCode, resolvedTitle string
	resolvedAmt := proofAmt
	if mID, mCode, mName, mPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, combinedInbound); matched && mPrice > 0 {
		sid := mID
		resolvedSvcID = &sid
		resolvedSvcCode = mCode
		resolvedTitle = mName
		resolvedAmt = mPrice
		if proofAmt > mPrice && proofAmt%mPrice == 0 && proofAmt/mPrice <= 10 {
			resolvedAmt = proofAmt
			resolvedTitle = fmt.Sprintf("%s (%d file)", mName, proofAmt/mPrice)
		}
	} else {
		// 1) Match existing unpaid draft order (exact or clean multiple up to 10x).
		if hasDraft && draftNet > 0 {
			if proofAmt == 0 || draftNet == proofAmt {
				resolvedSvcID = draftSvcID
				resolvedTitle = draftTitle
				resolvedAmt = draftNet
			} else if proofAmt > draftNet && proofAmt%draftNet == 0 && proofAmt/draftNet <= 10 {
				qty := proofAmt / draftNet
				resolvedSvcID = draftSvcID
				resolvedTitle = fmt.Sprintf("%s (%d file)", draftTitle, qty)
				resolvedAmt = proofAmt
			}
		}
		// 2) Match client's most recent closed order's active service (exact or clean multiple up to 10x, e.g. 2× Cek Turnitin = Rp20.000).
		if resolvedSvcID == nil && (resolvedTitle == "" || !hasDraft) {
			var pID uuid.UUID
			var pCode, pName string
			var pPrice int64
			if s.pool.QueryRow(ctx, `
				SELECT s.id, s.code, s.name, s.base_price
				FROM orders o
				JOIN services s ON s.id = o.service_id
				WHERE o.brand_id = $1 AND o.customer_id = $2
				  AND o.status = 'closed' AND s.is_active = TRUE
				ORDER BY o.updated_at DESC
				LIMIT 1
			`, brandID, custID).Scan(&pID, &pCode, &pName, &pPrice) == nil && pPrice > 0 {
				if proofAmt == 0 || pPrice == proofAmt {
					sid := pID
					resolvedSvcID = &sid
					resolvedSvcCode = pCode
					resolvedTitle = pName
					resolvedAmt = pPrice
				} else if proofAmt > pPrice && proofAmt%pPrice == 0 && proofAmt/pPrice <= 10 {
					sid := pID
					qty := proofAmt / pPrice
					resolvedSvcID = &sid
					resolvedSvcCode = pCode
					resolvedTitle = fmt.Sprintf("%s (%d file)", pName, qty)
					resolvedAmt = proofAmt
				}
			}
		}
		// 3) Check recent conversation messages (last 60 min, respecting memory_reset_at) for an explicitly named service matching proofAmt or clean multiple.
		if resolvedSvcID == nil && proofAmt > 0 {
			resetAt := s.loadConversationMemoryResetAt(ctx, convID)
			if mRows, merr := s.pool.Query(ctx, `
				SELECT COALESCE(body, '') FROM messages
				WHERE conversation_id = $1 AND direction IN ('inbound', 'outbound')
				  AND sent_at >= NOW() - interval '60 minutes'
				  AND ($2::timestamptz IS NULL OR sent_at >= $2)
				ORDER BY sent_at DESC LIMIT 10
			`, convID, resetAt); merr == nil {
				var recentTexts []string
				for mRows.Next() {
					var rb string
					if mRows.Scan(&rb) == nil && strings.TrimSpace(rb) != "" {
						recentTexts = append(recentTexts, rb)
					}
				}
				mRows.Close()
				for _, rb := range recentTexts {
					if mID, mCode, mName, mPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, rb); matched && mPrice > 0 {
						if proofAmt == mPrice {
							sid := mID
							resolvedSvcID = &sid
							resolvedSvcCode = mCode
							resolvedTitle = mName
							resolvedAmt = mPrice
							break
						}
						if proofAmt > mPrice && proofAmt%mPrice == 0 && proofAmt/mPrice <= 10 {
							sid := mID
							qty := proofAmt / mPrice
							resolvedSvcID = &sid
							resolvedSvcCode = mCode
							resolvedTitle = fmt.Sprintf("%s (%d file)", mName, qty)
							resolvedAmt = proofAmt
							break
						}
					}
				}
			}
		}
		// 4) No confident match -> DO NOT create a bogus draft order! Forward proof + Vision data to Owner WA
		// and reply briefly to client once ("Siap Kak, kami cek dulu pembayarannya ya 😊").
		if resolvedTitle == "" {
			if _, _, uerr := s.sendOwnerUnmatchedPaymentProofAlert(ctx, brandID, convID, deviceID, custName, waJID, proof); uerr != nil {
				slog.Warn("proactive_payment_proof.unmatched_alert_failed", "conv_id", convID, "err", uerr)
			}
			slog.Info("proactive_payment_proof.unmatched_forwarded_owner",
				"conv_id", convID,
				"amount", proofAmt,
				"has_doc", hasNonProofDoc,
			)
			reply = ""
			if !s.hasRecentPaymentCheckAck(ctx, convID) {
				reply = paymentProofCheckAckMessage
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
			}
			return true, reply, nil
		}
	}
	if resolvedAmt <= 0 {
		return false, "", nil
	}

	isFull := isUpfrontFullPaymentService(resolvedSvcCode, resolvedTitle) || (proofAmt > 0 && proofAmt >= resolvedAmt)
	invType := "dp"
	invPrefix := "INV-DP"
	dpPct := 30
	expectedAmt := resolvedAmt
	if isFull {
		invType = "full"
		invPrefix = "INV-FULL"
		dpPct = 100
	} else {
		var brandPaySettings json.RawMessage
		_ = s.pool.QueryRow(ctx, `SELECT payment_settings FROM brands WHERE id = $1`, brandID).Scan(&brandPaySettings)
		if calcDP, calcPct, _, needsOwner, _ := resolveDPForService(resolvedSvcCode, resolvedTitle, resolvedAmt, brandPaySettings); !needsOwner && calcDP > 0 {
			expectedAmt = calcDP
			dpPct = calcPct
		} else if proofAmt > 0 && proofAmt < resolvedAmt {
			expectedAmt = proofAmt
		}
	}

	orderID := draftID
	orderCode := draftCode
	now := time.Now().UTC()
	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return false, "", terr
	}
	if hasDraft {
		_, uerr := tx.Exec(ctx, `
			UPDATE orders
			SET service_id = COALESCE($2, service_id),
			    title = $3,
			    total_amount = $4, net_amount = $4, remaining_amount = $4,
			    dp_percent = $5, dp_amount = $6, dp_offered_amount = $6,
			    dp_offered_at = COALESCE(dp_offered_at, $7),
			    payment_reported_at = $7,
			    agent_stage = $8,
			    last_question_type = 'await_owner_acc',
			    updated_at = $7
			WHERE id = $1
		`, orderID, resolvedSvcID, resolvedTitle, resolvedAmt, dpPct, expectedAmt, now, StageMenungguVerifikasiOwner)
		if uerr != nil {
			_ = tx.Rollback(ctx)
			return false, "", uerr
		}
	} else {
		orderID = uuid.New()
		orderCode = stagingOrderCode(orderID)
		_, ierr := tx.Exec(ctx, `
			INSERT INTO orders (
				id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
				latest_source, agent_stage, dp_offered_amount, dp_offered_at, payment_reported_at,
				last_question_type, is_recorded
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
				$8,0,$8,$9,$10,0,$8,
				'whatsapp',$11,$10,$12,$12,
				'await_owner_acc',FALSE
			)
		`, orderID, brandID, convID, orderCode, custID, resolvedSvcID, resolvedTitle, resolvedAmt, dpPct, expectedAmt, StageMenungguVerifikasiOwner, now)
		if ierr != nil {
			_ = tx.Rollback(ctx)
			return false, "", ierr
		}
	}
	_, _ = tx.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = $3 WHERE id = $1`, convID, orderID, now)
	_, _ = tx.Exec(ctx, `
		UPDATE invoices SET status = 'cancelled', updated_at = $2
		WHERE order_id = $1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
	`, orderID, now)
	invID := uuid.New()
	invCode := fmt.Sprintf("%s-%s", invPrefix, strings.ToUpper(invID.String()[:6]))
	payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
	exp := now.Add(24 * time.Hour)
	if _, perr := tx.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending','qris_manual_acc',$7,$8)
	`, invID, brandID, orderID, invCode, invType, expectedAmt, payURL, exp); perr != nil {
		_ = tx.Rollback(ctx)
		return false, "", perr
	}
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	verID := uuid.New()
	if _, verr := tx.Exec(ctx, `
		INSERT INTO dp_verification_requests (
			id, brand_id, order_id, conversation_id, invoice_id, expected_amount, payment_ref, owner_phone_snapshot, status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending')
	`, verID, brandID, orderID, convID, invID, expectedAmt, proof.Filename, ownerPhone); verr != nil {
		_ = tx.Rollback(ctx)
		return false, "", verr
	}
	if cerr := tx.Commit(ctx); cerr != nil {
		return false, "", cerr
	}

	// Link all attachments in this batch (proof image + accompanying new document) to the reconciled order.
	for _, a := range waitedAtts {
		_, _ = s.pool.Exec(ctx, `UPDATE chat_attachments SET linked_order_id = $2, updated_at = NOW() WHERE id = $1`, a.ID, orderID)
	}

	// Forward proof to Owner WA and send a single brief check-ack to the client (deduped within 3m).
	reply = ""
	if !s.hasRecentPaymentCheckAck(ctx, convID) {
		reply = paymentProofCheckAckMessage
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
	}

	notifyDev, notifyMsgID, nerr := s.sendOwnerPaymentVerificationAlert(ctx, ownerPaymentAlertParams{
		BrandID: brandID, OrderID: orderID, ConvID: convID, InvID: invID,
		OrderCode: orderCode, InvCode: invCode, DeviceID: deviceID,
		Amount: expectedAmt, PaymentRef: proof.Filename, Proof: proof,
	})
	if nerr != nil {
		_, _ = s.pool.Exec(ctx, `
			UPDATE dp_verification_requests SET status='failed', notify_device_id=$2, last_error=$3, updated_at=NOW()
			WHERE id=$1
		`, verID, notifyDev, nerr.Error())
	} else {
		_, _ = s.pool.Exec(ctx, `
			UPDATE dp_verification_requests SET notify_device_id=$2, notify_gateway_message_id=$3, updated_at=NOW()
			WHERE id=$1
		`, verID, notifyDev, notifyMsgID)
		s.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
			SourceType:             "dp_verification",
			SourceID:               &verID,
			BrandID:                &brandID,
			ConversationID:         &convID,
			OwnerPhone:             ownerPhone,
			DeviceID:               notifyDev,
			NotifyGatewayMessageID: notifyMsgID,
			Summary:                fmt.Sprintf("Verifikasi pembayaran proaktif Rp%d (%s)", expectedAmt, orderCode),
		})
	}
	slog.Info("proactive_payment_proof.owner_notified",
		"order_id", orderID,
		"order_code", orderCode,
		"service", resolvedTitle,
		"amount", expectedAmt,
		"has_doc", hasNonProofDoc,
	)
	return true, reply, nil
}
