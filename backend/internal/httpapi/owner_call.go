package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

type ownerCallReminderInput struct {
	SourceType             string
	SourceID               *uuid.UUID
	BrandID                *uuid.UUID
	ConversationID         *uuid.UUID
	OwnerPhone             string
	DeviceID               string
	NotifyGatewayMessageID string
	Summary                string
}

type ownerCallReminderRow struct {
	ID             uuid.UUID
	SourceType     string
	SourceID       *uuid.UUID
	BrandID        *uuid.UUID
	ConversationID *uuid.UUID
	OwnerPhone     string
	DeviceID       string
	Summary        string
	SentAt         time.Time
	DueAt          time.Time
}

type ownerCallLogDTO struct {
	ID         uuid.UUID  `json:"id"`
	SourceType string     `json:"source_type"`
	Summary    string     `json:"summary"`
	Status     string     `json:"status"`
	CallID     string     `json:"call_id,omitempty"`
	SentAt     time.Time  `json:"sent_at"`
	DueAt      time.Time  `json:"due_at"`
	CalledAt   *time.Time `json:"called_at,omitempty"`
	AnsweredAt *time.Time `json:"answered_at,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
}

func truncateOwnerCallRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "…"
}

func phoneTail(phone string) string {
	if len(phone) <= 4 {
		return phone
	}
	return phone[len(phone)-4:]
}

func (s *Server) scheduleOwnerCallReminder(ctx context.Context, in ownerCallReminderInput) {
	if s.pool == nil {
		return
	}
	gcfg := s.loadGlobalSettings(ctx)
	if !gcfg.isOwnerCallEnabled() {
		return
	}
	ownerPhone := normalizeOwnerWAPhone(in.OwnerPhone)
	if ownerPhone == "" {
		ownerPhone = normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	}
	if ownerPhone == "" {
		return
	}
	dueAt := time.Now().UTC().Add(time.Duration(gcfg.OwnerCallDelayMinutes) * time.Minute)
	summary := truncateOwnerCallRunes(in.Summary, 240)
	devID := strings.TrimSpace(in.DeviceID)
	gwMsgID := strings.TrimSpace(in.NotifyGatewayMessageID)

	if in.SourceID != nil && *in.SourceID != uuid.Nil {
		_, err := s.pool.Exec(ctx, `
			INSERT INTO owner_call_reminders (
				id, source_type, source_id, brand_id, conversation_id,
				owner_phone, device_id, notify_gateway_message_id, summary,
				sent_at, due_at, status, last_error, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW(),$10,'pending','',NOW(),NOW())
			ON CONFLICT (source_type, source_id) WHERE source_id IS NOT NULL DO UPDATE SET
				notify_gateway_message_id = EXCLUDED.notify_gateway_message_id,
				device_id                 = EXCLUDED.device_id,
				owner_phone               = EXCLUDED.owner_phone,
				summary                   = EXCLUDED.summary,
				sent_at                   = NOW(),
				due_at                    = EXCLUDED.due_at,
				status                    = 'pending',
				last_error                = '',
				updated_at                = NOW()
			WHERE owner_call_reminders.status IN ('pending','failed')
		`, uuid.New(), in.SourceType, *in.SourceID, in.BrandID, in.ConversationID,
			ownerPhone, devID, gwMsgID, summary, dueAt)
		if err != nil {
			slog.Warn("owner_call.schedule_failed", "source_type", in.SourceType, "err", err)
		}
		return
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO owner_call_reminders (
			id, source_type, source_id, brand_id, conversation_id,
			owner_phone, device_id, notify_gateway_message_id, summary,
			sent_at, due_at, status, last_error, created_at, updated_at
		) VALUES ($1,$2,NULL,$3,$4,$5,$6,$7,$8,NOW(),$9,'pending','',NOW(),NOW())
	`, uuid.New(), in.SourceType, in.BrandID, in.ConversationID,
		ownerPhone, devID, gwMsgID, summary, dueAt)
	if err != nil {
		slog.Warn("owner_call.schedule_failed", "source_type", in.SourceType, "err", err)
	}
}

func (s *Server) markOwnerCallReminderAnswered(ctx context.Context, sourceType string, sourceID uuid.UUID) {
	if s.pool == nil || sourceID == uuid.Nil {
		return
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE owner_call_reminders
		SET status = 'answered', answered_at = NOW(), updated_at = NOW()
		WHERE source_type = $1 AND source_id = $2 AND status = 'pending'
	`, sourceType, sourceID)
}

func (s *Server) markOwnerCallReminderAnsweredByQuote(ctx context.Context, ownerPhone, quotedGatewayID string) {
	if s.pool == nil {
		return
	}
	ownerPhone = normalizeOwnerWAPhone(ownerPhone)
	quotedGatewayID = strings.TrimSpace(quotedGatewayID)
	if ownerPhone == "" || quotedGatewayID == "" {
		return
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE owner_call_reminders
		SET status = 'answered', answered_at = NOW(), updated_at = NOW()
		WHERE notify_gateway_message_id = $1 AND owner_phone = $2 AND status = 'pending'
	`, quotedGatewayID, ownerPhone)
}

func (s *Server) markOwnerHoldAlertsAnswered(ctx context.Context, ownerPhone string) {
	if s.pool == nil {
		return
	}
	ownerPhone = normalizeOwnerWAPhone(ownerPhone)
	if ownerPhone == "" {
		return
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE owner_call_reminders
		SET status = 'answered', answered_at = NOW(), updated_at = NOW()
		WHERE source_type = 'ai_hold_alert' AND owner_phone = $1 AND status = 'pending'
	`, ownerPhone)
}

func (s *Server) isOwnerReminderStillUnanswered(ctx context.Context, row ownerCallReminderRow) bool {
	switch row.SourceType {
	case "dp_verification":
		if row.SourceID == nil || *row.SourceID == uuid.Nil {
			return false
		}
		var st string
		if err := s.pool.QueryRow(ctx, `SELECT status FROM dp_verification_requests WHERE id = $1`, *row.SourceID).Scan(&st); err != nil {
			return false
		}
		return st == "pending"

	case "revision_approval":
		if row.SourceID == nil || *row.SourceID == uuid.Nil {
			return false
		}
		var st string
		if err := s.pool.QueryRow(ctx, `SELECT status FROM revision_approval_requests WHERE id = $1`, *row.SourceID).Scan(&st); err != nil {
			return false
		}
		return st == "pending"

	case "ai_escalation":
		if row.SourceID == nil || *row.SourceID == uuid.Nil {
			return false
		}
		var st string
		var resolvedAt *time.Time
		if err := s.pool.QueryRow(ctx, `SELECT status, resolved_at FROM ai_escalations WHERE id = $1`, *row.SourceID).Scan(&st, &resolvedAt); err != nil {
			return false
		}
		return st == "sent" && resolvedAt == nil

	case "ai_hold_alert":
		if row.ConversationID == nil || *row.ConversationID == uuid.Nil {
			return true
		}
		var replied bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM messages
				WHERE conversation_id = $1
				  AND direction = 'outbound'
				  AND origin IN ('owner_phone', 'owner_ui')
				  AND created_at > $2
			)
		`, *row.ConversationID, row.SentAt).Scan(&replied); err != nil {
			return true
		}
		return !replied

	default:
		return false
	}
}

func (s *Server) checkOwnerCallStatus(ctx context.Context, deviceID string) (gateway.CallStatusResponse, error) {
	if s.ownerCallStatusFn != nil {
		return s.ownerCallStatusFn(ctx, deviceID)
	}
	if live, ok := s.liveGOWA(); ok {
		return live.CallStatus(ctx, deviceID)
	}
	return gateway.CallStatusResponse{VoIPReady: false, Raw: "simulator"}, nil
}

func (s *Server) invokeOwnerCallStart(ctx context.Context, deviceID, target string, testTone bool) (string, error) {
	if s.ownerCallStartFn != nil {
		return s.ownerCallStartFn(ctx, deviceID, target, testTone)
	}
	if live, ok := s.liveGOWA(); ok {
		resp, err := live.StartCall(ctx, deviceID, target, testTone)
		if err != nil {
			return "", err
		}
		return resp.CallID, nil
	}
	return "", errors.New("mode simulator aktif: hubungkan GOWA live dengan WHATSAPP_VOIP_ENABLED=true untuk menelepon Owner")
}

func (s *Server) invokeOwnerCallHangup(ctx context.Context, deviceID, callID string) error {
	if s.ownerCallHangupFn != nil {
		return s.ownerCallHangupFn(ctx, deviceID, callID)
	}
	if live, ok := s.liveGOWA(); ok {
		return live.HangupCall(ctx, deviceID, callID)
	}
	return nil
}

func (s *Server) scheduleAutoHangup(deviceID, callID string, ringSeconds int) {
	if strings.TrimSpace(callID) == "" {
		return
	}
	wait := s.ownerCallHangupWait
	if wait <= 0 {
		wait = time.Duration(ringSeconds) * time.Second
	}
	go func(dev, cid string, dur time.Duration) {
		time.Sleep(dur)
		hctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := s.invokeOwnerCallHangup(hctx, dev, cid); err != nil {
			low := strings.ToLower(err.Error())
			if !strings.Contains(low, "404") && !strings.Contains(low, "no active") && !strings.Contains(low, "not found") {
				slog.Warn("owner_call.auto_hangup_failed", "device_id", dev, "call_id", cid, "err", err)
			}
		}
	}(deviceID, callID, wait)
}

func (s *Server) resolveOwnerCallDevice(ctx context.Context, preferred string, brandID *uuid.UUID) string {
	dev := strings.TrimSpace(preferred)
	if dev == "" && brandID != nil && *brandID != uuid.Nil {
		if devs := s.listDeviceIDsForBrand(ctx, *brandID); len(devs) > 0 {
			dev = devs[0]
		}
	}
	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
	}
	return dev
}

// processDueOwnerCallReminders checks unanswered owner alerts past due_at, batches per owner phone,
// respects a 3-minute anti-spam cooldown, places a single voice call via GOWA, and schedules auto-hangup.
func (s *Server) processDueOwnerCallReminders(ctx context.Context) int {
	s.ownerCallMu.Lock()
	defer s.ownerCallMu.Unlock()

	if s.pool == nil {
		return 0
	}

	// Mute 10-minute escalation/DP auto-calls while Owner's DND window is active
	// (keep pending reminders intact so they resume once DND ends).
	if _, dndActiveNow, _ := s.resolveEffectiveDND(ctx, s.dndNow()); dndActiveNow {
		slog.Info("owner_call.muted_by_dnd")
		return 0
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, source_type, source_id, brand_id, conversation_id, owner_phone, device_id, summary, sent_at, due_at
		FROM owner_call_reminders
		WHERE status = 'pending' AND due_at <= NOW()
		ORDER BY due_at ASC
		LIMIT 25
	`)
	if err != nil {
		slog.Warn("owner_call.query_due_failed", "err", err)
		return 0
	}
	due := make([]ownerCallReminderRow, 0)
	for rows.Next() {
		var r ownerCallReminderRow
		if scanErr := rows.Scan(&r.ID, &r.SourceType, &r.SourceID, &r.BrandID, &r.ConversationID, &r.OwnerPhone, &r.DeviceID, &r.Summary, &r.SentAt, &r.DueAt); scanErr == nil {
			due = append(due, r)
		}
	}
	rows.Close()
	if len(due) == 0 {
		return 0
	}

	gcfg := s.loadGlobalSettings(ctx)
	if !gcfg.isOwnerCallEnabled() {
		ids := make([]uuid.UUID, 0, len(due))
		for _, r := range due {
			ids = append(ids, r.ID)
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE owner_call_reminders
			SET status = 'cancelled', last_error = 'fitur telepon otomatis dinonaktifkan', updated_at = NOW()
			WHERE id = ANY($1)
		`, ids)
		return 0
	}

	grouped := make(map[string][]ownerCallReminderRow)
	order := make([]string, 0)
	for _, r := range due {
		if !s.isOwnerReminderStillUnanswered(ctx, r) {
			_, _ = s.pool.Exec(ctx, `
				UPDATE owner_call_reminders
				SET status = 'answered', answered_at = NOW(), updated_at = NOW()
				WHERE id = $1 AND status = 'pending'
			`, r.ID)
			continue
		}
		phone := normalizeOwnerWAPhone(r.OwnerPhone)
		if phone == "" {
			_, _ = s.pool.Exec(ctx, `
				UPDATE owner_call_reminders
				SET status = 'cancelled', last_error = 'nomor WA owner tidak valid', updated_at = NOW()
				WHERE id = $1 AND status = 'pending'
			`, r.ID)
			continue
		}
		if _, exists := grouped[phone]; !exists {
			order = append(order, phone)
		}
		grouped[phone] = append(grouped[phone], r)
	}

	callsPlaced := 0
	for _, ownerPhone := range order {
		batch := grouped[ownerPhone]
		if len(batch) == 0 {
			continue
		}

		var inCooldown bool
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM owner_call_reminders
				WHERE owner_phone = $1
				  AND status IN ('calling','called')
				  AND called_at >= NOW() - INTERVAL '3 minutes'
			)
		`, ownerPhone).Scan(&inCooldown)
		if inCooldown {
			continue
		}

		dev := s.resolveOwnerCallDevice(ctx, batch[0].DeviceID, batch[0].BrandID)
		st, stErr := s.checkOwnerCallStatus(ctx, dev)
		if stErr == nil && st.Active {
			slog.Info("owner_call.skipped_active_call", "device_id", dev, "active_call_id", st.CallID)
			continue
		}

		ids := make([]uuid.UUID, 0, len(batch))
		for _, r := range batch {
			ids = append(ids, r.ID)
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE owner_call_reminders
			SET status = 'calling', called_at = NOW(), updated_at = NOW()
			WHERE id = ANY($1)
		`, ids)

		target := ownerPhone + "@s.whatsapp.net"
		callID, callErr := s.invokeOwnerCallStart(ctx, dev, target, true)
		if callErr != nil {
			errMsg := truncateOwnerCallRunes(callErr.Error(), 300)
			slog.Warn("owner_call.start_failed", "owner_phone_tail", phoneTail(ownerPhone), "device_id", dev, "pending_items", len(batch), "err", errMsg)
			_, _ = s.pool.Exec(ctx, `
				UPDATE owner_call_reminders
				SET status = 'failed', last_error = $2, updated_at = NOW()
				WHERE id = ANY($1)
			`, ids, errMsg)
			brandID := defaultBrandID
			if batch[0].BrandID != nil && *batch[0].BrandID != uuid.Nil {
				brandID = *batch[0].BrandID
			}
			if s.hub != nil {
				s.notifyOwnersEscalation(ctx, brandID, "Gagal Menelepon WA Owner",
					fmt.Sprintf("Ada %d pesan menunggu lebih dari %d menit, namun telepon otomatis gagal: %s", len(batch), gcfg.OwnerCallDelayMinutes, errMsg), "")
			}
			continue
		}

		_, _ = s.pool.Exec(ctx, `
			UPDATE owner_call_reminders
			SET status = 'called', call_id = $2, called_at = NOW(), last_error = '', updated_at = NOW()
			WHERE id = ANY($1)
		`, ids, callID)
		callsPlaced++

		slog.Info("owner_call.initiated",
			"owner_phone_tail", phoneTail(ownerPhone),
			"device_id", dev,
			"call_id", callID,
			"pending_items", len(batch),
		)
		if s.hub != nil {
			s.hub.BroadcastToRoles(ws.Event{
				Type: "owner.call_started",
				Payload: map[string]any{
					"device_id":     dev,
					"call_id":       callID,
					"pending_items": len(batch),
					"ring_seconds":  gcfg.OwnerCallRingSeconds,
				},
			}, "owner")
		}
		s.scheduleAutoHangup(dev, callID, gcfg.OwnerCallRingSeconds)
	}
	return callsPlaced
}

func (s *Server) StartOwnerCallWatchdog(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		var lastDraftSweep time.Time
		var lastStorageSweep time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				tctx, cancel := context.WithTimeout(ctx, 25*time.Second)
				_ = s.processOwnerDNDWatchdog(tctx)
				_ = s.processDueOwnerCallReminders(tctx)
				if time.Since(lastDraftSweep) >= time.Minute {
					_ = s.expireStaleOrderDrafts(tctx, nil)
					lastDraftSweep = time.Now()
				}
				if time.Since(lastStorageSweep) >= time.Hour {
					_ = s.processStorageRetentionSweep(tctx)
					lastStorageSweep = time.Now()
				}
				cancel()
			}
		}
	}()
}

func (s *Server) handleGetOwnerCallStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	gcfg := s.loadGlobalSettings(ctx)
	dev := s.resolveOwnerCallDevice(ctx, "", nil)

	voipReady := false
	activeCall := false
	voipMsg := ""

	if s.ownerCallStatusFn != nil {
		st, err := s.ownerCallStatusFn(ctx, dev)
		if err != nil {
			voipMsg = err.Error()
		} else {
			voipReady = st.VoIPReady
			activeCall = st.Active
			if !st.VoIPReady {
				voipMsg = "VoIP belum aktif di GOWA."
			}
		}
	} else if _, ok := s.liveGOWA(); !ok {
		voipMsg = "Mode simulator aktif (GOWA live tidak terhubung)."
	} else {
		st, err := s.checkOwnerCallStatus(ctx, dev)
		if err != nil {
			voipMsg = err.Error()
		} else {
			voipReady = st.VoIPReady
			activeCall = st.Active
			if !st.VoIPReady {
				voipMsg = "Aktifkan WHATSAPP_VOIP_ENABLED=true di GOWA untuk menelepon Owner."
			}
		}
	}

	logs := make([]ownerCallLogDTO, 0)
	if s.pool != nil {
		rows, err := s.pool.Query(ctx, `
			SELECT id, source_type, summary, status, call_id, sent_at, due_at, called_at, answered_at, last_error
			FROM owner_call_reminders
			ORDER BY created_at DESC
			LIMIT 15
		`)
		if err == nil {
			for rows.Next() {
				var it ownerCallLogDTO
				if rows.Scan(&it.ID, &it.SourceType, &it.Summary, &it.Status, &it.CallID, &it.SentAt, &it.DueAt, &it.CalledAt, &it.AnsweredAt, &it.LastError) == nil {
					logs = append(logs, it)
				}
			}
			rows.Close()
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"voip_ready":               voipReady,
		"active_call":              activeCall,
		"voip_message":             voipMsg,
		"device_id":                dev,
		"owner_wa_number":          normalizeOwnerWAPhone(gcfg.OwnerWANumber),
		"owner_call_enabled":       gcfg.isOwnerCallEnabled(),
		"owner_call_delay_minutes": gcfg.OwnerCallDelayMinutes,
		"owner_call_ring_seconds":  gcfg.OwnerCallRingSeconds,
		"recent_logs":              logs,
	})
}

func (s *Server) handleTestOwnerCall(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "owner_wa_missing",
			"message": "Isi dan simpan Nomor WhatsApp Owner terlebih dahulu.",
		})
		return
	}
	dev := s.resolveOwnerCallDevice(ctx, "", nil)
	target := ownerPhone + "@s.whatsapp.net"
	callID, err := s.invokeOwnerCallStart(ctx, dev, target, true)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"error":   "call_failed",
			"message": err.Error(),
		})
		return
	}
	s.scheduleAutoHangup(dev, callID, gcfg.OwnerCallRingSeconds)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "calling",
		"call_id":      callID,
		"device_id":    dev,
		"target":       target,
		"ring_seconds": gcfg.OwnerCallRingSeconds,
	})
}
