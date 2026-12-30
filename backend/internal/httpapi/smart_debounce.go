package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

type debounceSlot struct {
	bufferKey  string
	deviceID   string
	chatJID    string
	convID     uuid.UUID
	timer      *time.Timer
	generation uint64
	baseDone   bool
	processing bool
	cancelRun  context.CancelFunc
	traceID    uuid.UUID
}

type debouncedMessage struct {
	ID               uuid.UUID
	GatewayMessageID string
	Body             string
	QuotedGatewayID  string
	AttachmentRef    string
	ReceivedAt       time.Time
}

type debouncedBatch struct {
	BatchID          uuid.UUID
	BufferKey        string
	DeviceID         string
	ChatJID          string
	ConvID           uuid.UUID
	Messages         []debouncedMessage
	CombinedBody     string
	LastGatewayMsgID string
	QuotedGatewayIDs []string
	AttachmentRefs   []string
	StartedAt        time.Time
	WaitMS           int64
	TraceID          uuid.UUID
}

func makeDebounceKey(deviceID string, convID uuid.UUID) string {
	return strings.TrimSpace(deviceID) + ":" + convID.String()
}

func (s *Server) debounceUnit() time.Duration {
	if s.aiDebounceTick > 0 {
		return s.aiDebounceTick
	}
	return time.Second
}

var (
	incompleteTrailingPunctRe   = regexp.MustCompile(`[,:\-(/]\s*$`)
	incompleteTrailingEllipsRe  = regexp.MustCompile(`(?:\.{2,}|…)\s*$`)
	incompleteTrailingConnectRe = regexp.MustCompile(`(?i)(?:^|\s)(tentang|yang|kalau|kalo|misalnya|misal|tapi|tetapi|namun|karena|karna|soalnya|sebab|terus|trus|lalu|kemudian|dengan|untuk|buat|biar|supaya|agar|atau|dan|serta|seperti|kayak|kaya|yakni|yaitu|adalah|dari|ke|di|pada|oleh|jika|apabila|bila|meskipun|walaupun|sedangkan|padahal|maksudnya)$`)
	incompleteLeadPhrases       = []string{
		"saya mau tanya tentang",
		"saya mau pesan yang",
		"mau pesan yang",
		"saya mau order yang",
		"mau tanya tentang",
		"mau nanya tentang",
		"aku mau tanya tentang",
		"saya mau tanya",
		"kalau misalnya",
		"kalo misalnya",
		"jadi gini kak",
		"jadi gini",
		"begini kak",
		"gini kak",
		"untuk harga yang",
		"saya ingin",
		"aku ingin",
		"tapi kalau",
		"tapi kalo",
		"maksud saya",
		"maksud aku",
		"maksudnya",
		"nah kalau",
		"nah kalo",
		"soalnya gini",
		"ceritanya gini",
		"bentar kak",
		"sebentar kak",
		"tunggu kak",
		"terus",
		"trus",
	}
	completeShortMessages = map[string]bool{
		"halo": true, "halo kak": true, "hai": true, "hai kak": true,
		"assalamualaikum": true, "assalamualaikum kak": true,
		"permisi": true, "permisi kak": true, "p": true, "kak": true,
		"oke": true, "okey": true, "ok": true, "oke kak": true, "okey kak": true, "ok kak": true,
		"siap": true, "siap kak": true, "baik": true, "baik kak": true,
		"boleh": true, "boleh kak": true, "mau": true, "mau kak": true,
		"iya": true, "iya kak": true, "ya": true, "ya kak": true,
		"tidak": true, "nggak": true, "gak": true,
		"makasih": true, "makasih kak": true, "terima kasih": true, "terima kasih kak": true,
		"sudah": true, "udah": true, "done": true, "lunas": true, "acc": true,
		"batal": true, "bisa": true, "bisa kak": true, "berapa": true, "berapa kak": true,
	}
)

// isIncompleteClientMessage performs zero-token local rule-based detection
// to judge whether the client's last message looks unfinished.
// Short complete messages, greetings, acks, and messages ending with ?, !, or single . return false.
func isIncompleteClientMessage(msg string) (bool, string) {
	trimmed := strings.TrimSpace(msg)
	if trimmed == "" {
		return false, ""
	}
	// Pure emoji / punctuation without ellipsis is treated as complete.
	hasAlnum := false
	for _, r := range trimmed {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			hasAlnum = true
			break
		}
	}
	if incompleteTrailingEllipsRe.MatchString(trimmed) {
		return true, "trailing_ellipsis"
	}
	if !hasAlnum {
		return false, ""
	}
	// Terminal question/exclamation/single period marks a finished sentence.
	if strings.HasSuffix(trimmed, "?") || strings.HasSuffix(trimmed, "!") {
		return false, ""
	}
	if strings.HasSuffix(trimmed, ".") && !strings.HasSuffix(trimmed, "..") {
		return false, ""
	}
	if incompleteTrailingPunctRe.MatchString(trimmed) {
		return true, "trailing_punct"
	}

	norm := strings.ToLower(strings.Join(strings.Fields(trimmed), " "))
	if completeShortMessages[norm] {
		return false, ""
	}
	for _, phrase := range incompleteLeadPhrases {
		if norm == phrase || strings.HasSuffix(norm, " "+phrase) {
			return true, "incomplete_phrase"
		}
	}
	if incompleteTrailingConnectRe.MatchString(norm) {
		return true, "trailing_connector"
	}
	return false, ""
}

// enqueueInboundDebounce persists an inbound client message into ai_debounce_buffers
// and schedules/resets the per-(device_id, conversation_id) timer without invoking AI.
func (s *Server) enqueueInboundDebounce(ctx context.Context, convID uuid.UUID, deviceID, chatJID, gatewayMsgID, body string) bool {
	return s.enqueueInboundDebounceWithMeta(ctx, convID, deviceID, chatJID, gatewayMsgID, body, "", "")
}

// enqueueInboundDebounceWithMeta persists an inbound client message along with quoted message & attachment metadata.
func (s *Server) enqueueInboundDebounceWithMeta(ctx context.Context, convID uuid.UUID, deviceID, chatJID, gatewayMsgID, body, quotedGWID, attachmentRef string) bool {
	trimmed := strings.TrimSpace(body)
	attRef := strings.TrimSpace(attachmentRef)
	if s.pool == nil || convID == uuid.Nil || strings.HasSuffix(chatJID, "@g.us") || (trimmed == "" && attRef == "") {
		return false
	}
	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled {
		return false
	}
	var aiMode string
	if err := s.pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id = $1`, convID).Scan(&aiMode); err != nil {
		return false
	}
	if aiMode != "auto" && aiMode != "copilot" {
		return false
	}

	dev := strings.TrimSpace(deviceID)
	gwID := strings.TrimSpace(gatewayMsgID)
	qID := strings.TrimSpace(quotedGWID)
	bufferKey := makeDebounceKey(dev, convID)
	now := time.Now().UTC()

	tag, err := s.pool.Exec(ctx, `
		INSERT INTO ai_debounce_buffers (id, buffer_key, device_id, conversation_id, chat_jid, gateway_message_id, body, quoted_gateway_id, attachment_ref, received_at, status)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending')
		ON CONFLICT (device_id, gateway_message_id) WHERE gateway_message_id <> '' DO NOTHING
	`, uuid.New(), bufferKey, dev, convID, chatJID, gwID, trimmed, qID, attRef, now)
	if err != nil {
		slog.Warn("smart_debounce.enqueue_failed", "device_id", dev, "conversation_id", convID, "err", err)
		return false
	}
	if tag.RowsAffected() == 0 {
		slog.Info("smart_debounce.duplicate_ignored", "device_id", dev, "conversation_id", convID, "gateway_message_id", gwID)
		return false
	}

	delaySec := eff.DebounceSec
	if delaySec < 1 {
		delaySec = 10
	}
	delay := time.Duration(delaySec) * s.debounceUnit()
	if !eff.SmartDebounceEnabled {
		delay = 0
		delaySec = 0
	}

	var cancelledTraceID uuid.UUID
	s.aiDebounceMu.Lock()
	if s.aiDebounceSlots == nil {
		s.aiDebounceSlots = make(map[string]*debounceSlot)
	}
	slot, ok := s.aiDebounceSlots[bufferKey]
	if !ok {
		slot = &debounceSlot{
			bufferKey: bufferKey,
			deviceID:  dev,
			chatJID:   chatJID,
			convID:    convID,
		}
		s.aiDebounceSlots[bufferKey] = slot
	}
	if slot.processing && slot.cancelRun != nil {
		cancelledTraceID = slot.traceID
		slot.cancelRun()
		slog.Info("smart_debounce.inflight_cancelled", "device_id", dev, "conversation_id", convID, "generation", slot.generation)
	}
	if slot.traceID == uuid.Nil || cancelledTraceID != uuid.Nil {
		slot.traceID = uuid.Nil
	}
	existingTraceID := slot.traceID
	slot.generation++
	myGen := slot.generation
	slot.baseDone = false
	if slot.timer != nil {
		slot.timer.Stop()
	}
	slot.timer = time.AfterFunc(delay, func() {
		s.onDebounceTimerFired(bufferKey, myGen)
	})
	s.aiDebounceMu.Unlock()

	if cancelledTraceID != uuid.Nil {
		s.finishAITrace(context.Background(), cancelledTraceID, "cancelled", "", "Pesan baru masuk saat AI memproses; digabung ke batch terbaru")
	}
	if existingTraceID == uuid.Nil {
		var trBrandID uuid.UUID
		var trName, trPhone string
		if s.pool != nil {
			_ = s.pool.QueryRow(ctx, `
				SELECT cv.brand_id, COALESCE(c.name,''), COALESCE(c.phone,'')
				FROM conversations cv JOIN customers c ON c.id = cv.customer_id
				WHERE cv.id = $1
			`, convID).Scan(&trBrandID, &trName, &trPhone)
		}
		preview := strings.TrimSpace(body)
		if preview == "" && strings.TrimSpace(attachmentRef) != "" {
			preview = "[Lampiran: " + strings.TrimSpace(attachmentRef) + "]"
		}
		newTID := s.startAITrace(ctx, aiTraceStartParams{
			BrandID:        trBrandID,
			DeviceID:       dev,
			ConversationID: convID,
			CustomerName:   trName,
			CustomerPhone:  trPhone,
			WAJID:          chatJID,
			Kind:           "chat_reply",
			Title:          "Pesan masuk · " + nonEmptyStr(trName, chatJID),
			InputPreview:   preview,
		})
		s.traceStepStart(ctx, newTID, "debounce", "debounce", "Smart Debounce", "Menunggu pesan klien selesai ("+delay.String()+")")
		s.aiDebounceMu.Lock()
		if cur, ok2 := s.aiDebounceSlots[bufferKey]; ok2 && cur.generation == myGen && cur.traceID == uuid.Nil {
			cur.traceID = newTID
		}
		s.aiDebounceMu.Unlock()
	} else {
		s.traceStepStart(ctx, existingTraceID, "debounce", "debounce", "Smart Debounce", "Pesan tambahan masuk; timer direset ("+delay.String()+")")
		if strings.TrimSpace(body) != "" {
			s.traceSetMeta(ctx, existingTraceID, func(d *aiLiveTraceDTO) {
				if d.InputPreview == "" {
					d.InputPreview = truncateTraceText(body, 500)
				} else {
					d.InputPreview = truncateTraceText(d.InputPreview+"\n"+body, 500)
				}
			})
		}
	}

	slog.Info("smart_debounce.buffered",
		"device_id", dev,
		"conversation_id", convID,
		"generation", myGen,
		"delay_sec", delaySec,
		"smart_enabled", eff.SmartDebounceEnabled,
	)
	return true
}

func (s *Server) onDebounceTimerFired(bufferKey string, gen uint64) {
	s.aiDebounceMu.Lock()
	slot, ok := s.aiDebounceSlots[bufferKey]
	if !ok || slot.generation != gen || slot.processing {
		s.aiDebounceMu.Unlock()
		return
	}
	dev := slot.deviceID
	convID := slot.convID
	chatJID := slot.chatJID
	baseDone := slot.baseDone
	s.aiDebounceMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	eff := s.loadEffectiveAIConfig(ctx)
	rows, err := s.pool.Query(ctx, `
		SELECT id, gateway_message_id, body, COALESCE(attachment_ref, ''), received_at
		FROM ai_debounce_buffers
		WHERE buffer_key = $1 AND status = 'pending'
		ORDER BY received_at ASC, id ASC
	`, bufferKey)
	if err != nil {
		cancel()
		slog.Warn("smart_debounce.load_pending_failed", "device_id", dev, "conversation_id", convID, "err", err)
		return
	}
	pending := make([]debouncedMessage, 0, 4)
	for rows.Next() {
		var m debouncedMessage
		if rows.Scan(&m.ID, &m.GatewayMessageID, &m.Body, &m.AttachmentRef, &m.ReceivedAt) == nil {
			pending = append(pending, m)
		}
	}
	rows.Close()
	cancel()

	if len(pending) == 0 {
		s.aiDebounceMu.Lock()
		if cur, exists := s.aiDebounceSlots[bufferKey]; exists && cur.generation == gen && !cur.processing {
			delete(s.aiDebounceSlots, bufferKey)
		}
		s.aiDebounceMu.Unlock()
		return
	}

	// Phase 2: extend wait time once when the last buffered message looks incomplete OR is attachment-only awaiting explanation.
	if eff.SmartDebounceEnabled && eff.IncompleteDetectEnabled && !baseDone {
		lastMsg := pending[len(pending)-1]
		lastBody := lastMsg.Body
		inc, reason := isIncompleteClientMessage(lastBody)
		if !inc && strings.TrimSpace(lastBody) == "" && strings.TrimSpace(lastMsg.AttachmentRef) != "" {
			inc = true
			reason = "attachment_awaiting_explanation"
		}
		if inc {
			extraSec := eff.IncompleteExtraSec
			if extraSec < 1 {
				extraSec = 5
			}
			s.aiDebounceMu.Lock()
			cur, exists := s.aiDebounceSlots[bufferKey]
			if exists && cur.generation == gen && !cur.processing {
				extTID := cur.traceID
				cur.baseDone = true
				cur.timer = time.AfterFunc(time.Duration(extraSec)*s.debounceUnit(), func() {
					s.onDebounceTimerFired(bufferKey, gen)
				})
				s.aiDebounceMu.Unlock()
				if extTID != uuid.Nil {
					s.traceStepStart(context.Background(), extTID, "debounce", "debounce", "Smart Debounce", "Diperpanjang ("+reason+")")
				}
				slog.Info("smart_debounce.extended_incomplete",
					"device_id", dev,
					"conversation_id", convID,
					"generation", gen,
					"extra_sec", extraSec,
					"reason", reason,
					"batch_size", len(pending),
				)
				return
			}
			s.aiDebounceMu.Unlock()
			return
		}
	}

	// Claim pending rows atomically and mark slot as processing.
	batchID := uuid.New()
	s.aiDebounceMu.Lock()
	cur, exists := s.aiDebounceSlots[bufferKey]
	if !exists || cur.generation != gen || cur.processing {
		s.aiDebounceMu.Unlock()
		return
	}
	runCtx, runCancel := context.WithTimeout(context.Background(), 120*time.Second)
	cur.processing = true
	cur.timer = nil
	cur.cancelRun = runCancel
	batchTraceID := cur.traceID
	s.aiDebounceMu.Unlock()
	defer runCancel()

	claimCtx, claimCancel := context.WithTimeout(context.Background(), 10*time.Second)
	cRows, claimErr := s.pool.Query(claimCtx, `
		WITH claimed AS (
			UPDATE ai_debounce_buffers
			SET status = 'processing', batch_id = $2, attempts = attempts + 1, updated_at = NOW()
			WHERE buffer_key = $1 AND status = 'pending'
			RETURNING id, gateway_message_id, body, COALESCE(quoted_gateway_id, '') AS quoted_gateway_id, COALESCE(attachment_ref, '') AS attachment_ref, received_at
		)
		SELECT id, gateway_message_id, body, quoted_gateway_id, attachment_ref, received_at
		FROM claimed
		ORDER BY received_at ASC, id ASC
	`, bufferKey, batchID)
	if claimErr != nil {
		claimCancel()
		slog.Warn("smart_debounce.claim_failed", "device_id", dev, "conversation_id", convID, "err", claimErr)
		s.aiDebounceMu.Lock()
		if sl, ok2 := s.aiDebounceSlots[bufferKey]; ok2 {
			sl.processing = false
			sl.cancelRun = nil
		}
		s.aiDebounceMu.Unlock()
		return
	}
	claimed := make([]debouncedMessage, 0, len(pending))
	bodies := make([]string, 0, len(pending))
	quotedIDs := make([]string, 0)
	attRefs := make([]string, 0)
	var lastGWID string
	var firstRecv time.Time
	for cRows.Next() {
		var m debouncedMessage
		if cRows.Scan(&m.ID, &m.GatewayMessageID, &m.Body, &m.QuotedGatewayID, &m.AttachmentRef, &m.ReceivedAt) == nil {
			if firstRecv.IsZero() {
				firstRecv = m.ReceivedAt
			}
			claimed = append(claimed, m)
			if tb := strings.TrimSpace(m.Body); tb != "" {
				bodies = append(bodies, tb)
			}
			if strings.TrimSpace(m.GatewayMessageID) != "" {
				lastGWID = strings.TrimSpace(m.GatewayMessageID)
			}
			if strings.TrimSpace(m.QuotedGatewayID) != "" {
				quotedIDs = append(quotedIDs, strings.TrimSpace(m.QuotedGatewayID))
			}
			if strings.TrimSpace(m.AttachmentRef) != "" {
				attRefs = append(attRefs, strings.TrimSpace(m.AttachmentRef))
			}
		}
	}
	cRows.Close()
	claimCancel()

	if len(claimed) == 0 {
		s.aiDebounceMu.Lock()
		if sl, ok2 := s.aiDebounceSlots[bufferKey]; ok2 {
			sl.processing = false
			sl.cancelRun = nil
			if sl.generation == gen {
				delete(s.aiDebounceSlots, bufferKey)
			}
		}
		s.aiDebounceMu.Unlock()
		return
	}

	nowStart := time.Now().UTC()
	waitMS := nowStart.Sub(firstRecv).Milliseconds()
	if waitMS < 0 {
		waitMS = 0
	}
	batch := debouncedBatch{
		BatchID:          batchID,
		BufferKey:        bufferKey,
		DeviceID:         dev,
		ChatJID:          chatJID,
		ConvID:           convID,
		Messages:         claimed,
		CombinedBody:     strings.Join(bodies, "\n"),
		LastGatewayMsgID: lastGWID,
		QuotedGatewayIDs: quotedIDs,
		AttachmentRefs:   attRefs,
		StartedAt:        nowStart,
		WaitMS:           waitMS,
		TraceID:          batchTraceID,
	}
	if batchTraceID != uuid.Nil {
		s.traceStepUpdate(runCtx, batchTraceID, "debounce", "done", "Digabung "+strings.TrimSpace(time.Duration(waitMS*int64(time.Millisecond)).String()))
	}

	slog.Info("smart_debounce.flushing",
		"device_id", dev,
		"conversation_id", convID,
		"batch_id", batchID,
		"batch_size", len(claimed),
		"generation", gen,
	)

	var runErr error
	if s.aiAutoBatchHook != nil {
		runErr = s.aiAutoBatchHook(runCtx, batch)
	} else {
		runErr = s.processDebouncedInboundBatch(runCtx, batch)
	}

	postCtx, postCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer postCancel()
	hasNewPending := s.hasNewerPendingDebounce(postCtx, bufferKey, batchID)

	s.aiDebounceMu.Lock()
	superseded := errors.Is(runErr, context.Canceled) || runCtx.Err() == context.Canceled || (s.aiDebounceSlots[bufferKey] != nil && s.aiDebounceSlots[bufferKey].generation != gen)
	s.aiDebounceMu.Unlock()

	if superseded {
		// Revert this batch to pending so old + new messages merge together cleanly in the next flush.
		_, _ = s.pool.Exec(postCtx, `
			UPDATE ai_debounce_buffers
			SET status = 'pending', batch_id = NULL, updated_at = NOW()
			WHERE batch_id = $1 AND status = 'processing'
		`, batchID)
		slog.Info("smart_debounce.superseded_remerged",
			"device_id", dev,
			"conversation_id", convID,
			"batch_id", batchID,
			"batch_size", len(claimed),
		)
	} else if runErr != nil {
		errTxt := runErr.Error()
		if len(errTxt) > 500 {
			errTxt = errTxt[:500]
		}
		_, _ = s.pool.Exec(postCtx, `
			UPDATE ai_debounce_buffers
			SET status = 'failed', last_error = $2, updated_at = NOW()
			WHERE batch_id = $1 AND status = 'processing'
		`, batchID, errTxt)
		slog.Warn("smart_debounce.failed",
			"device_id", dev,
			"conversation_id", convID,
			"batch_id", batchID,
			"batch_size", len(claimed),
			"err", errTxt,
		)
	} else {
		_, _ = s.pool.Exec(postCtx, `
			UPDATE ai_debounce_buffers
			SET status = 'processed', processed_at = NOW(), updated_at = NOW()
			WHERE batch_id = $1 AND status = 'processing'
		`, batchID)
		slog.Info("smart_debounce.processed",
			"device_id", dev,
			"conversation_id", convID,
			"batch_id", batchID,
			"batch_size", len(claimed),
			"wait_ms", batch.WaitMS,
			"duration_ms", time.Since(batch.StartedAt).Milliseconds(),
		)
	}

	s.aiDebounceMu.Lock()
	if sl, ok2 := s.aiDebounceSlots[bufferKey]; ok2 {
		sl.processing = false
		sl.cancelRun = nil
		if (hasNewPending || superseded) && sl.timer == nil {
			sl.generation++
			nextGen := sl.generation
			sl.baseDone = false
			delaySec := eff.DebounceSec
			if delaySec < 1 {
				delaySec = 10
			}
			delay := time.Duration(delaySec) * s.debounceUnit()
			if !eff.SmartDebounceEnabled {
				delay = 0
			}
			sl.timer = time.AfterFunc(delay, func() {
				s.onDebounceTimerFired(bufferKey, nextGen)
			})
		} else if !hasNewPending && !superseded && sl.generation == gen && sl.timer == nil {
			delete(s.aiDebounceSlots, bufferKey)
		}
	}
	s.aiDebounceMu.Unlock()
}

func (s *Server) hasNewerPendingDebounce(ctx context.Context, bufferKey string, currentBatchID uuid.UUID) bool {
	if s.pool == nil || bufferKey == "" {
		return false
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM ai_debounce_buffers
			WHERE buffer_key = $1 AND status = 'pending' AND (batch_id IS NULL OR batch_id <> $2)
		)
	`, bufferKey, currentBatchID).Scan(&exists)
	return err == nil && exists
}

// RecoverPendingDebounceBuffers restores interrupted/pending debounce buffers after a server restart.
func (s *Server) RecoverPendingDebounceBuffers(ctx context.Context) int {
	if s.pool == nil {
		return 0
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE ai_debounce_buffers
		SET status = 'pending', batch_id = NULL, updated_at = NOW()
		WHERE status = 'processing'
	`)
	rows, err := s.pool.Query(ctx, `
		SELECT buffer_key, device_id, conversation_id, chat_jid, MAX(received_at)
		FROM ai_debounce_buffers
		WHERE status = 'pending'
		GROUP BY buffer_key, device_id, conversation_id, chat_jid
	`)
	if err != nil {
		slog.Warn("smart_debounce.recovery_query_failed", "err", err)
		return 0
	}
	defer rows.Close()

	eff := s.loadEffectiveAIConfig(ctx)
	waitDur := time.Duration(eff.DebounceSec) * s.debounceUnit()
	if !eff.SmartDebounceEnabled || waitDur < 0 {
		waitDur = 0
	}

	recovered := 0
	for rows.Next() {
		var key, dev, chatJID string
		var convID uuid.UUID
		var lastRecv time.Time
		if rows.Scan(&key, &dev, &convID, &chatJID, &lastRecv) != nil {
			continue
		}
		delay := time.Until(lastRecv.Add(waitDur))
		if delay < 0 {
			delay = 0
		}

		s.aiDebounceMu.Lock()
		if s.aiDebounceSlots == nil {
			s.aiDebounceSlots = make(map[string]*debounceSlot)
		}
		slot, ok := s.aiDebounceSlots[key]
		if !ok {
			slot = &debounceSlot{
				bufferKey: key,
				deviceID:  dev,
				chatJID:   chatJID,
				convID:    convID,
			}
			s.aiDebounceSlots[key] = slot
		}
		slot.generation++
		myGen := slot.generation
		slot.baseDone = false
		if slot.timer != nil {
			slot.timer.Stop()
		}
		bk := key
		slot.timer = time.AfterFunc(delay, func() {
			s.onDebounceTimerFired(bk, myGen)
		})
		s.aiDebounceMu.Unlock()
		recovered++
	}
	if recovered > 0 {
		slog.Info("smart_debounce.recovered", "slots", recovered)
	}
	// Also retry pending/failed batch replies without re-executing order mutations.
	s.retryFailedBatchReplies(ctx)
	return recovered
}
