package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/ws"
)

func (s *Server) loadAIServiceCatalog(ctx context.Context, brandID ...uuid.UUID) []string {
	var rows interface {
		Next() bool
		Scan(...any) error
		Close()
	}
	var err error
	if len(brandID) > 0 && brandID[0] != uuid.Nil {
		rows, err = s.pool.Query(ctx, `
			SELECT name, category, unit, base_price, is_fixed_price, description FROM services
			WHERE is_active = TRUE AND brand_id = $1
			ORDER BY category ASC, created_at ASC, name ASC LIMIT 50
		`, brandID[0])
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT name, category, unit, base_price, is_fixed_price, description FROM services
			WHERE is_active = TRUE
			ORDER BY category ASC, created_at ASC, name ASC LIMIT 50
		`)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var name, cat, unit, desc string
		var price int64
		var isFixed bool
		if rows.Scan(&name, &cat, &unit, &price, &isFixed, &desc) == nil {
			priceText := formatRupiahID(price) + "/" + unit
			if !isFixed {
				priceText = "mulai dari " + priceText
			}
			if desc != "" {
				out = append(out, fmt.Sprintf("[%s] %s — %s (%s)", cat, name, priceText, desc))
			} else {
				out = append(out, fmt.Sprintf("[%s] %s — %s", cat, name, priceText))
			}
		}
	}
	return out
}

func (s *Server) loadAIPublishedKnowledge(ctx context.Context) []string {
	rows, err := s.pool.Query(ctx, `
		SELECT title, content FROM policy_versions
		WHERE status = 'published' ORDER BY published_at DESC LIMIT 6
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var title, content string
		if rows.Scan(&title, &content) == nil {
			out = append(out, title+": "+content)
		}
	}
	return out
}

func (s *Server) scheduleInboundAI(convID uuid.UUID, deviceID, chatJID string) {
	if convID == uuid.Nil || strings.HasSuffix(chatJID, "@g.us") {
		return
	}
	eff := s.loadEffectiveAIConfig(context.Background())
	if !eff.GlobalEnabled {
		return
	}
	delay := time.Duration(eff.DebounceSec) * time.Second
	if delay < time.Second {
		delay = time.Second
	}

	s.aiDebounceMu.Lock()
	if s.aiDebounceTimers == nil {
		s.aiDebounceTimers = make(map[uuid.UUID]*time.Timer)
	}
	if prev, ok := s.aiDebounceTimers[convID]; ok {
		prev.Stop()
	}
	s.aiDebounceTimers[convID] = time.AfterFunc(delay, func() {
		s.aiDebounceMu.Lock()
		delete(s.aiDebounceTimers, convID)
		s.aiDebounceMu.Unlock()
		s.runInboundAutoAI(convID, deviceID, chatJID)
	})
	s.aiDebounceMu.Unlock()
}

func (s *Server) runInboundAutoAI(convID uuid.UUID, deviceID, chatJID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()

	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled {
		return
	}

	var custID uuid.UUID
	var custName, waJID, aiMode string
	var chatVersion int64
	err := s.pool.QueryRow(ctx, `
		SELECT cv.customer_id, c.name, c.wa_jid, cv.ai_mode, cv.chat_version
		FROM conversations cv
		JOIN customers c ON c.id = cv.customer_id
		WHERE cv.id = $1
	`, convID).Scan(&custID, &custName, &waJID, &aiMode, &chatVersion)
	if err != nil {
		return
	}
	if strings.HasSuffix(waJID, "@g.us") || (aiMode != "auto" && aiMode != "copilot") {
		return
	}

	// Fetch last 8 messages (newest first) to combine consecutive inbound bursts & check owner takeover.
	mrows, err := s.pool.Query(ctx, `
		SELECT direction, body FROM messages
		WHERE conversation_id = $1
		ORDER BY sent_at DESC
		LIMIT 8
	`, convID)
	if err != nil {
		return
	}
	type msgPair struct {
		dir  string
		body string
	}
	recent := make([]msgPair, 0, 8)
	for mrows.Next() {
		var dir, body string
		if mrows.Scan(&dir, &body) == nil {
			recent = append(recent, msgPair{dir: dir, body: strings.TrimSpace(body)})
		}
	}
	mrows.Close()
	if len(recent) == 0 || recent[0].dir != "inbound" {
		return
	}

	// Collect consecutive trailing inbound messages (reverse to chronological order).
	burst := make([]string, 0, len(recent))
	histIdx := 0
	for i, m := range recent {
		if m.dir == "inbound" {
			if m.body != "" {
				burst = append(burst, m.body)
			}
			histIdx = i + 1
		} else {
			break
		}
	}
	if len(burst) == 0 {
		return
	}
	for i, j := 0, len(burst)-1; i < j; i, j = i+1, j-1 {
		burst[i], burst[j] = burst[j], burst[i]
	}
	combinedInbound := strings.Join(burst, "\n")

	history := make([]string, 0, len(recent)-histIdx)
	for i := len(recent) - 1; i >= histIdx; i-- {
		if recent[i].body == "" {
			continue
		}
		prefix := "Pelanggan: "
		if recent[i].dir == "outbound" {
			prefix = "Admin: "
		}
		history = append(history, prefix+recent[i].body)
	}

	// Customer-scoped active order codes (never leak across customers).
	codes := make([]string, 0)
	if orows, oerr := s.pool.Query(ctx, `
		SELECT order_code FROM orders
		WHERE customer_id = $1 AND status IN ('draft','awaiting_initial_payment','active')
		ORDER BY created_at DESC
	`, custID); oerr == nil {
		for orows.Next() {
			var c string
			if orows.Scan(&c) == nil {
				codes = append(codes, c)
			}
		}
		orows.Close()
	}

	// Resolve Brand AI Agent mapped to this WhatsApp session & run Smart Retrieval
	convBrandID, _ := s.resolveBrandForDevice(ctx, deviceID)
	agent, _ := s.resolveAgentForDevice(ctx, deviceID)
	ret := s.retrieveAgentContext(ctx, agent.ID, waJID, combinedInbound, history)
	personality := strings.TrimSpace(agent.Personality)
	if personality == "" {
		personality = eff.SystemPrompt
	}
	model := eff.Model
	if strings.TrimSpace(agent.ModelOverride) != "" {
		model = strings.TrimSpace(agent.ModelOverride)
	}
	var provider ai.Provider
	if eff.Mode == "live" && eff.BaseURL != "" && eff.APIKey != "" {
		provider = ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, model)
	} else {
		provider = ai.NewSimulatorProvider(model)
	}

	out, aiErr := provider.GenerateDraft(ctx, ai.Request{
		CustomerName:     custName,
		MessageText:      combinedInbound,
		ActiveOrderCodes: codes,
		ActiveOrderCount: len(codes),
		SkillSnips:       ret.SkillSnips,
		KnowledgeSnips:   ret.KnowledgeSnips,
		CustomerMemories: ret.CustomerMemories,
		TrainingExamples: ret.TrainingExamples,
		ServiceCatalog:   s.loadAIServiceCatalog(ctx, convBrandID),
		RecentHistory:    history,
		SystemPrompt:     personality,
		Temperature:      agent.Temperature,
		MaxTokens:        agent.MaxTokens,
	})
	var agentIDPtr *uuid.UUID
	if agent.ID != uuid.Nil {
		aid := agent.ID
		agentIDPtr = &aid
	}
	runID := uuid.New()
	if aiErr != nil {
		slog.Warn("inbound auto AI failed", "conv_id", convID, "wa_jid", waJID, "agent", agent.Name, "err", aiErr)
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, intent, status, error_message)
			VALUES ($1,$2,$3,$4,$5,$6,'fallback_owner','failed',$7)
		`, runID, convBrandID, agentIDPtr, convID, chatVersion, model, aiErr.Error())
		return
	}

	// Never leak owner's internal WA number into any customer-facing reply.
	out.DraftReply = sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply)

	// Safely persist benign auto-extracted customer memories scoped strictly to this Brand Agent.
	if agent.ID != uuid.Nil && len(out.MemoryUpdates) > 0 {
		s.applyAutoMemories(ctx, agent.ID, waJID, custName, out.MemoryUpdates)
	}

	structBytes, _ := json.Marshal(out)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, tokens_in, tokens_out, cost_idr, status)
		VALUES ($1,$2,$3,$4,$5,$6,'v2',$7,$8,$9,$10,$11,$12,'drafted')
	`, runID, convBrandID, agentIDPtr, convID, chatVersion, out.ModelID, out.Intent, out.DraftReply, structBytes, out.TokensIn, out.TokensOut, out.CostIDR)
	if err != nil {
		return
	}

	// Page 4 PRD: Escalate to Owner's internal WhatsApp number if AI flags escalation (idempotent, never leaks to customer).
	gcfg := s.loadGlobalSettings(ctx)
	if escNeeded, escCat, escQ := shouldEscalateAIOutput(out, combinedInbound, gcfg.EscalationTriggers); escNeeded {
		var ordPtr *uuid.UUID
		var ordCode string
		if len(codes) > 0 {
			ordCode = codes[0]
			var oid uuid.UUID
			if qerr := s.pool.QueryRow(ctx, `SELECT id FROM orders WHERE order_code=$1 LIMIT 1`, ordCode).Scan(&oid); qerr == nil {
				ordPtr = &oid
			}
		}
		cid := convID
		rid := runID
		summary := "Pelanggan " + custName + " meminta tindak lanjut: " + combinedInbound
		if len(summary) > 220 {
			summary = summary[:220] + "…"
		}
		go func() {
			ectx, ecancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer ecancel()
			_, _ = s.triggerAIEscalation(ectx, escalationParams{
				BrandID:        convBrandID,
				ConversationID: &cid,
				OrderID:        ordPtr,
				OrderCode:      ordCode,
				AIRunID:        &rid,
				DeviceID:       deviceID,
				IdempotencyKey: "esc:" + convBrandID.String() + ":" + convID.String() + ":" + time.Now().Format("2006010215") + ":" + escCat,
				ReasonCategory: escCat,
				Summary:        summary,
				Question:       escQ,
			})
		}()
	}

	if aiMode == "copilot" {
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "ai.draft", "device_id": deviceID, "chat_jid": waJID, "ai_run_id": runID,
		}}, "owner")
		return
	}

	// Re-check immediately before sending: if owner switched to manual or chat advanced, cancel stale reply!
	var curMode string
	var curVer int64
	if err := s.pool.QueryRow(ctx, `SELECT ai_mode, chat_version FROM conversations WHERE id = $1`, convID).Scan(&curMode, &curVer); err != nil {
		return
	}
	if curMode != "auto" || curVer != chatVersion {
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='cancelled', error_message='Konteks chat berubah atau owner mengambil alih' WHERE id=$1`, runID)
		return
	}
	if !s.loadEffectiveAIConfig(ctx).GlobalEnabled {
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='cancelled', error_message='AI global dimatikan sebelum kirim' WHERE id=$1`, runID)
		return
	}

	var gwMsgID string
	var sendErr error
	dev := strings.TrimSpace(deviceID)
	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
		code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, map[string]any{
			"phone":   waJID,
			"message": out.DraftReply,
		})
		if err != nil {
			sendErr = err
		} else if code < 200 || code >= 300 {
			sendErr = errString(string(raw))
		} else {
			var parsed struct {
				Results struct {
					MessageID string `json:"message_id"`
				} `json:"results"`
			}
			_ = json.Unmarshal(raw, &parsed)
			gwMsgID = parsed.Results.MessageID
		}
	} else {
		if dev == "" {
			dev = s.cfg.GowaDeviceID
		}
		resp, err := s.gw.SendText(ctx, struct {
			To              string `json:"to"`
			Body            string `json:"body"`
			QuotedMessageID string `json:"quoted_message_id,omitempty"`
		}{To: waJID, Body: out.DraftReply})
		sendErr = err
		gwMsgID = resp.GatewayMessageID
	}

	if sendErr != nil {
		slog.Warn("inbound auto AI send failed", "conv_id", convID, "wa_jid", waJID, "err", sendErr)
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='failed', error_message=$2 WHERE id=$1`, runID, sendErr.Error())
		return
	}

	now := time.Now().UTC()
	msgID := uuid.New()
	var gwPtr *string
	if gwMsgID != "" {
		g := gwMsgID
		gwPtr = &g
	}
	// Persist sent gateway_message_id immediately with origin='ai' so GOWA webhook echo never triggers phone takeover.
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
		VALUES ($1,$2,$3,$4,'outbound','ai','text',$5,'sent',$6)
		ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
	`, msgID, convID, dev, gwPtr, out.DraftReply, now)

	preview := out.DraftReply
	if len(preview) > 120 {
		preview = preview[:120] + "…"
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE conversations SET last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1
	`, convID, now, preview)
	_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='sent' WHERE id=$1`, runID)

	upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
		DeviceID:    dev,
		ChatJID:     waJID,
		MessageID:   gwMsgID,
		SenderName:  "Anda",
		IsFromMe:    true,
		Content:     out.DraftReply,
		MessageTime: now,
	})
	s.hub.BroadcastToRoles(ws.Event{Type: "inbox.message", Payload: map[string]any{
		"conversation_id": convID, "message_id": msgID, "origin": "ai", "body": out.DraftReply,
	}}, "owner")
	s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
		"event": "message", "device_id": dev, "chat_jid": waJID, "message_id": gwMsgID, "origin": "ai",
	}}, "owner")
}

type errString string

func (e errString) Error() string { return string(e) }
