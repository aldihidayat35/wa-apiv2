package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

type effectiveAIConfig struct {
	GlobalEnabled           bool
	Mode                    string
	BaseURL                 string
	APIKey                  string
	Model                   string
	ReasoningEffort         string
	SmartDebounceEnabled    bool
	DebounceSec             int
	IncompleteDetectEnabled bool
	IncompleteExtraSec      int
	DraftAutoExpireEnabled  bool
	DraftAutoExpireHours    int
	SystemPrompt            string
}

func normalizeReasoningEffort(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "auto", "low", "medium", "high":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "high"
	}
}

func (s *Server) loadEffectiveAIConfig(ctx context.Context) effectiveAIConfig {
	eff := effectiveAIConfig{
		GlobalEnabled:           s.cfg.AIGlobalEnabled,
		Mode:                    s.cfg.AIMode,
		BaseURL:                 s.cfg.AIBaseURL,
		APIKey:                  s.cfg.AIAPIKey,
		Model:                   s.cfg.AIModel,
		ReasoningEffort:         "high",
		SmartDebounceEnabled:    true,
		DebounceSec:             s.cfg.AIDebounceSec,
		IncompleteDetectEnabled: true,
		IncompleteExtraSec:      5,
		DraftAutoExpireEnabled:  true,
		DraftAutoExpireHours:    24,
		SystemPrompt:            ai.DefaultGreetingSystemPrompt,
	}
	if eff.Mode == "" {
		eff.Mode = "simulator"
	}
	if eff.DebounceSec <= 0 {
		eff.DebounceSec = 10
	}
	if strings.TrimSpace(eff.BaseURL) == "" {
		eff.BaseURL = ai.DefaultSumoPodBaseURL
	}
	if strings.TrimSpace(eff.Model) == "" || strings.EqualFold(eff.Model, "GLM-5.3-Flash") {
		eff.Model = ai.DefaultSumoPodModel
	}
	rows, err := s.pool.Query(ctx, `
		SELECT key, value FROM app_settings
		WHERE key IN (
			'ai_global_enabled','ai_mode','ai_base_url','ai_api_key','ai_model','ai_reasoning_effort',
			'ai_smart_debounce_enabled','ai_debounce_seconds','ai_incomplete_detect_enabled','ai_incomplete_extra_seconds',
			'ai_draft_auto_expire_enabled','ai_draft_auto_expire_hours',
			'ai_system_prompt'
		)
	`)
	if err != nil {
		return eff
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var raw json.RawMessage
		if rows.Scan(&k, &raw) != nil {
			continue
		}
		switch k {
		case "ai_global_enabled":
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				eff.GlobalEnabled = b
			}
		case "ai_mode":
			var v string
			if json.Unmarshal(raw, &v) == nil && (v == "simulator" || v == "live") {
				eff.Mode = v
			}
		case "ai_base_url":
			var v string
			if json.Unmarshal(raw, &v) == nil {
				eff.BaseURL = strings.TrimSpace(v)
			}
		case "ai_api_key":
			var v string
			if json.Unmarshal(raw, &v) == nil {
				eff.APIKey = strings.TrimSpace(v)
			}
		case "ai_model":
			var v string
			if json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != "" {
				eff.Model = strings.TrimSpace(v)
			}
		case "ai_reasoning_effort":
			var v string
			if json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != "" {
				eff.ReasoningEffort = normalizeReasoningEffort(v)
			}
		case "ai_smart_debounce_enabled":
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				eff.SmartDebounceEnabled = b
			}
		case "ai_debounce_seconds":
			var n int
			if json.Unmarshal(raw, &n) == nil && n >= 1 && n <= 60 {
				eff.DebounceSec = n
			}
		case "ai_incomplete_detect_enabled":
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				eff.IncompleteDetectEnabled = b
			}
		case "ai_incomplete_extra_seconds":
			var n int
			if json.Unmarshal(raw, &n) == nil && n >= 1 && n <= 30 {
				eff.IncompleteExtraSec = n
			}
		case "ai_draft_auto_expire_enabled":
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				eff.DraftAutoExpireEnabled = b
			}
		case "ai_draft_auto_expire_hours":
			var n int
			if json.Unmarshal(raw, &n) == nil && n >= 1 && n <= 168 {
				eff.DraftAutoExpireHours = n
			}
		case "ai_system_prompt":
			var v string
			if json.Unmarshal(raw, &v) == nil && strings.TrimSpace(v) != "" {
				eff.SystemPrompt = strings.TrimSpace(v)
			}
		}
	}
	return eff
}

func (s *Server) aiProvider(ctx context.Context) ai.Provider {
	eff := s.loadEffectiveAIConfig(ctx)
	if eff.Mode == "live" && eff.BaseURL != "" && eff.APIKey != "" {
		return ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
	}
	return ai.NewSimulatorProvider(eff.Model)
}

func (s *Server) isAIGlobalEnabled(r *http.Request) bool {
	return s.loadEffectiveAIConfig(r.Context()).GlobalEnabled
}

func (s *Server) handleGenerateAIDraft(w http.ResponseWriter, r *http.Request) {
	convID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	if !s.isAIGlobalEnabled(r) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "ai_globally_disabled", "message": "AI global sedang dinonaktifkan oleh owner"})
		return
	}

	var req struct {
		MessageText     string             `json:"message_text"`
		QuotedOrderCode string             `json:"quoted_order_code"`
		AttachmentMeta  *ai.AttachmentMeta `json:"attachment_meta"`
		ForceCopilot    bool               `json:"force_copilot"`
	}
	_ = readJSON(r, &req)

	ctx := r.Context()
	var custID, convBrandID uuid.UUID
	var custName, waJID, aiMode string
	var chatVersion int64
	err = s.pool.QueryRow(ctx, `
		SELECT cv.brand_id, cv.customer_id, c.name, c.wa_jid, cv.ai_mode, cv.chat_version
		FROM conversations cv JOIN customers c ON c.id = cv.customer_id WHERE cv.id = $1
	`, convID).Scan(&convBrandID, &custID, &custName, &waJID, &aiMode, &chatVersion)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	// Safety rule: strictly disable AI on WhatsApp group chats!
	if strings.HasSuffix(waJID, "@g.us") {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "group_ai_disabled", "message": "AI selalu dinonaktifkan pada chat grup"})
		return
	}
	if aiMode == "manual" && !req.ForceCopilot {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "manual_mode", "message": "Percakapan dalam mode Manual — AI berhenti membalas"})
		return
	}

	if strings.TrimSpace(req.MessageText) == "" {
		_ = s.pool.QueryRow(ctx, `
			SELECT body FROM messages WHERE conversation_id = $1 AND direction = 'inbound' ORDER BY sent_at DESC LIMIT 1
		`, convID).Scan(&req.MessageText)
	}

	// Strictly scope context to THIS brand & customer's orders only (no cross-customer/brand data leak!)
	codes := make([]string, 0)
	orows, err := s.pool.Query(ctx, `
		SELECT order_code FROM orders
		WHERE brand_id = $1 AND customer_id = $2 AND status IN ('draft','awaiting_initial_payment','active')
		ORDER BY created_at DESC
	`, convBrandID, custID)
	if err == nil {
		defer orows.Close()
		for orows.Next() {
			var c string
			if err := orows.Scan(&c); err == nil {
				codes = append(codes, c)
			}
		}
	}

	// Knowledge base published entries, brand service catalog & budgeted Stage 2 history
	kn := s.loadAIPublishedKnowledge(ctx)
	catalog := s.loadAIServiceCatalog(ctx, convBrandID)
	histCtx := s.loadClientHistoryContextForMessage(ctx, convBrandID, custID, convID, req.MessageText, nil)

	effAI := s.loadEffectiveAIConfig(ctx)
	resolved := s.resolveAIModelForFeature(ctx, "manual_draft", "")
	out, aiErr := resolved.NewProvider().GenerateDraft(ctx, ai.Request{
		CustomerName:       custName,
		OmitProfileName:    true,
		MessageText:        req.MessageText,
		ActiveOrderCodes:   codes,
		ActiveOrderCount:   len(codes),
		QuotedOrderCode:    req.QuotedOrderCode,
		AttachmentMeta:     req.AttachmentMeta,
		KnowledgeSnips:     kn,
		ServiceCatalog:     catalog,
		HistoryMessages:    histCtx.Messages,
		PastOrders:         histCtx.PastOrders,
		HistoryUnavailable: histCtx.HistoryUnavailable,
		SystemPrompt:       effAI.SystemPrompt,
		ReasoningEffort:    resolved.ReasoningEffort,
	})
	if aiErr == nil {
		out.DraftReply = sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply), custName)
	}
	runID := uuid.New()
	if aiErr != nil {
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO ai_runs (id, conversation_id, chat_version, model_id, intent, status, error_message, usage_purpose, usage_detail)
			VALUES ($1,$2,$3,$4,'fallback_owner','failed',$5,'manual_draft','Gagal buat draf manual Inbox')
		`, runID, convID, chatVersion, resolved.ModelID, aiErr.Error())
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "ai_failed", "message": "Model AI gagal merespons; pesan dialihkan ke antrean owner", "ai_run_id": runID})
		return
	}

	structBytes, _ := json.Marshal(out)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO ai_runs (id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, tokens_in, tokens_out, cost_idr, status, usage_purpose, usage_detail)
		VALUES ($1,$2,$3,$4,'v1',$5,$6,$7,$8,$9,$10,'drafted','manual_draft','Buat draf manual Inbox')
	`, runID, convID, chatVersion, out.ModelID, out.Intent, out.DraftReply, structBytes, out.TokensIn, out.TokensOut, out.CostIDR)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"ai_run_id":    runID,
		"chat_version": chatVersion,
		"response":     out,
	})
}

func (s *Server) handleApproveAIDraft(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	runID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		EditedReply   string `json:"edited_reply"`
		OwnerApproved bool   `json:"owner_approved"`
	}
	_ = readJSON(r, &req)

	if !s.isAIGlobalEnabled(r) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "ai_globally_disabled"})
		return
	}

	ctx := r.Context()
	var convID uuid.UUID
	var draftChatVer int64
	var status, origDraft, waJID, aiMode string
	var curChatVer int64
	err = s.pool.QueryRow(ctx, `
		SELECT ar.conversation_id, ar.chat_version, ar.status, ar.draft_reply, c.wa_jid, cv.ai_mode, cv.chat_version
		FROM ai_runs ar
		JOIN conversations cv ON cv.id = ar.conversation_id
		JOIN customers c ON c.id = cv.customer_id
		WHERE ar.id = $1
	`, runID).Scan(&convID, &draftChatVer, &status, &origDraft, &waJID, &aiMode, &curChatVer)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if strings.HasSuffix(waJID, "@g.us") {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "group_ai_disabled"})
		return
	}
	if status != "drafted" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "draft_not_active", "status": status})
		return
	}
	// Re-check right before send: if mode changed to manual (and not explicit owner-clicked send) or chat advanced, cancel stale draft!
	if (aiMode == "manual" && !req.OwnerApproved) || draftChatVer != curChatVer {
		_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status='cancelled', error_message='Konteks chat berubah atau owner mengambil alih' WHERE id=$1`, runID)
		writeJSON(w, http.StatusConflict, map[string]any{"error": "stale_draft_cancelled", "message": "Draf dibatalkan karena percakapan telah berubah atau mode Manual aktif"})
		return
	}

	finalReply := origDraft
	edited := false
	if strings.TrimSpace(req.EditedReply) != "" && strings.TrimSpace(req.EditedReply) != origDraft {
		finalReply = strings.TrimSpace(req.EditedReply)
		edited = true
	}

	resp, gwErr := s.gw.SendText(ctx, struct {
		To              string `json:"to"`
		Body            string `json:"body"`
		QuotedMessageID string `json:"quoted_message_id,omitempty"`
	}{To: waJID, Body: finalReply})

	delStatus := "sent"
	var gwMsgID *string
	if gwErr != nil {
		delStatus = "queued"
	} else if resp.GatewayMessageID != "" {
		idCopy := resp.GatewayMessageID
		gwMsgID = &idCopy
	}
	now := time.Now().UTC()
	msgID := uuid.New()
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
		VALUES ($1,$2,$3,$4,'outbound','ai','text',$5,$6,$7)
	`, msgID, convID, s.cfg.GowaDeviceID, gwMsgID, finalReply, delStatus, now)
	_, _ = s.pool.Exec(ctx, `UPDATE conversations SET last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1`, convID, now, finalReply)

	newRunStatus := "sent"
	if edited {
		newRunStatus = "edited"
		_, _ = s.pool.Exec(ctx, `INSERT INTO ai_feedback (id, ai_run_id, reviewer_id, original_draft, corrected_reply) VALUES ($1,$2,$3,$4,$5)`, uuid.New(), runID, actor.UserID, origDraft, finalReply)
	}
	_, _ = s.pool.Exec(ctx, `UPDATE ai_runs SET status=$2 WHERE id=$1`, runID, newRunStatus)
	writeJSON(w, http.StatusOK, map[string]any{"status": newRunStatus, "message_id": msgID, "delivery_status": delStatus})
}

func (s *Server) handleCancelAIDraft(w http.ResponseWriter, r *http.Request) {
	runID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE ai_runs SET status='cancelled', error_message='Dibatalkan owner' WHERE id=$1 AND status='drafted'`, runID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "cancelled"})
}

func (s *Server) handleListAIRuns(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, conversation_id, model_id, intent, draft_reply, tokens_in, tokens_out, cost_idr, status, error_message, created_at
		FROM ai_runs ORDER BY created_at DESC LIMIT 50
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID             uuid.UUID  `json:"id"`
		ConversationID *uuid.UUID `json:"conversation_id"`
		ModelID        string     `json:"model_id"`
		Intent         string     `json:"intent"`
		DraftReply     string     `json:"draft_reply"`
		TokensIn       int        `json:"tokens_in"`
		TokensOut      int        `json:"tokens_out"`
		CostIDR        int64      `json:"cost_idr"`
		Status         string     `json:"status"`
		ErrorMessage   string     `json:"error_message"`
		CreatedAt      time.Time  `json:"created_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.ConversationID, &it.ModelID, &it.Intent, &it.DraftReply, &it.TokensIn, &it.TokensOut, &it.CostIDR, &it.Status, &it.ErrorMessage, &it.CreatedAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func maskSecretKey(k string) string {
	k = strings.TrimSpace(k)
	if k == "" {
		return ""
	}
	if len(k) <= 6 {
		return "••••••"
	}
	return k[:3] + "••••" + k[len(k)-3:]
}

func (s *Server) handleGetAISettings(w http.ResponseWriter, r *http.Request) {
	eff := s.loadEffectiveAIConfig(r.Context())
	savedCount, defaultName, customRoutes := s.aiModelSummaryCounts(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ai_global_enabled":           eff.GlobalEnabled,
		"ai_mode":                     eff.Mode,
		"ai_base_url":                 eff.BaseURL,
		"ai_model":                    eff.Model,
		"ai_reasoning_effort":         eff.ReasoningEffort,
		"smart_debounce_enabled":      eff.SmartDebounceEnabled,
		"debounce_seconds":            eff.DebounceSec,
		"incomplete_detect_enabled":   eff.IncompleteDetectEnabled,
		"incomplete_extra_seconds":    eff.IncompleteExtraSec,
		"draft_auto_expire_enabled":   eff.DraftAutoExpireEnabled,
		"draft_auto_expire_hours":     eff.DraftAutoExpireHours,
		"ai_system_prompt":            eff.SystemPrompt,
		"ai_api_key_set":              eff.APIKey != "",
		"ai_api_key_masked":           maskSecretKey(eff.APIKey),
		"saved_models_count":          savedCount,
		"default_model_name":          defaultName,
		"custom_feature_routes_count": customRoutes,
	})
}

func (s *Server) handleUpdateAISettings(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		AIGlobalEnabled         *bool   `json:"ai_global_enabled"`
		AIMode                  *string `json:"ai_mode"`
		AIBaseURL               *string `json:"ai_base_url"`
		AIAPIKey                *string `json:"ai_api_key"`
		AIModel                 *string `json:"ai_model"`
		AIReasoningEffort       *string `json:"ai_reasoning_effort"`
		SmartDebounceEnabled    *bool   `json:"smart_debounce_enabled"`
		DebounceSeconds         *int    `json:"debounce_seconds"`
		IncompleteDetectEnabled *bool   `json:"incomplete_detect_enabled"`
		IncompleteExtraSeconds  *int    `json:"incomplete_extra_seconds"`
		DraftAutoExpireEnabled  *bool   `json:"draft_auto_expire_enabled"`
		DraftAutoExpireHours    *int    `json:"draft_auto_expire_hours"`
		AISystemPrompt          *string `json:"ai_system_prompt"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	upsert := func(key string, val any) {
		b, _ := json.Marshal(val)
		_, _ = s.pool.Exec(r.Context(), `
			INSERT INTO app_settings (key, value, updated_by, updated_at)
			VALUES ($1, $2, $3, NOW())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
		`, key, b, actor.UserID)
	}
	changed := map[string]any{}
	if req.AIGlobalEnabled != nil {
		upsert("ai_global_enabled", *req.AIGlobalEnabled)
		changed["ai_global_enabled"] = *req.AIGlobalEnabled
	}
	if req.AIMode != nil && (*req.AIMode == "simulator" || *req.AIMode == "live") {
		upsert("ai_mode", *req.AIMode)
		changed["ai_mode"] = *req.AIMode
	}
	if req.AIBaseURL != nil {
		v := strings.TrimSpace(*req.AIBaseURL)
		upsert("ai_base_url", v)
		changed["ai_base_url"] = v
	}
	if req.AIAPIKey != nil && strings.TrimSpace(*req.AIAPIKey) != "" {
		upsert("ai_api_key", strings.TrimSpace(*req.AIAPIKey))
		changed["ai_api_key_updated"] = true
	}
	if req.AIModel != nil && strings.TrimSpace(*req.AIModel) != "" {
		v := strings.TrimSpace(*req.AIModel)
		upsert("ai_model", v)
		changed["ai_model"] = v
	}
	if req.AIReasoningEffort != nil && strings.TrimSpace(*req.AIReasoningEffort) != "" {
		v := normalizeReasoningEffort(*req.AIReasoningEffort)
		upsert("ai_reasoning_effort", v)
		changed["ai_reasoning_effort"] = v
	}
	if req.SmartDebounceEnabled != nil {
		upsert("ai_smart_debounce_enabled", *req.SmartDebounceEnabled)
		changed["smart_debounce_enabled"] = *req.SmartDebounceEnabled
	}
	if req.DebounceSeconds != nil {
		n := *req.DebounceSeconds
		if n < 1 {
			n = 1
		} else if n > 60 {
			n = 60
		}
		upsert("ai_debounce_seconds", n)
		changed["debounce_seconds"] = n
	}
	if req.IncompleteDetectEnabled != nil {
		upsert("ai_incomplete_detect_enabled", *req.IncompleteDetectEnabled)
		changed["incomplete_detect_enabled"] = *req.IncompleteDetectEnabled
	}
	if req.IncompleteExtraSeconds != nil {
		n := *req.IncompleteExtraSeconds
		if n < 1 {
			n = 1
		} else if n > 30 {
			n = 30
		}
		upsert("ai_incomplete_extra_seconds", n)
		changed["incomplete_extra_seconds"] = n
	}
	if req.DraftAutoExpireEnabled != nil {
		upsert("ai_draft_auto_expire_enabled", *req.DraftAutoExpireEnabled)
		changed["draft_auto_expire_enabled"] = *req.DraftAutoExpireEnabled
	}
	if req.DraftAutoExpireHours != nil {
		n := *req.DraftAutoExpireHours
		if n < 1 {
			n = 1
		} else if n > 168 {
			n = 168
		}
		upsert("ai_draft_auto_expire_hours", n)
		changed["draft_auto_expire_hours"] = n
	}
	if req.AISystemPrompt != nil && strings.TrimSpace(*req.AISystemPrompt) != "" {
		v := strings.TrimSpace(*req.AISystemPrompt)
		upsert("ai_system_prompt", v)
		changed["ai_system_prompt_updated"] = true
	}
	s.audit(r.Context(), actor, "ai.settings_updated", "setting", "ai", changed)
	eff := s.loadEffectiveAIConfig(r.Context())
	savedCount, defaultName, customRoutes := s.aiModelSummaryCounts(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"ai_global_enabled":           eff.GlobalEnabled,
		"ai_mode":                     eff.Mode,
		"ai_base_url":                 eff.BaseURL,
		"ai_model":                    eff.Model,
		"ai_reasoning_effort":         eff.ReasoningEffort,
		"smart_debounce_enabled":      eff.SmartDebounceEnabled,
		"debounce_seconds":            eff.DebounceSec,
		"incomplete_detect_enabled":   eff.IncompleteDetectEnabled,
		"incomplete_extra_seconds":    eff.IncompleteExtraSec,
		"draft_auto_expire_enabled":   eff.DraftAutoExpireEnabled,
		"draft_auto_expire_hours":     eff.DraftAutoExpireHours,
		"ai_system_prompt":            eff.SystemPrompt,
		"ai_api_key_set":              eff.APIKey != "",
		"ai_api_key_masked":           maskSecretKey(eff.APIKey),
		"saved_models_count":          savedCount,
		"default_model_name":          defaultName,
		"custom_feature_routes_count": customRoutes,
	})
}

func (s *Server) handleTestAIReply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CustomerName   string `json:"customer_name"`
		MessageText    string `json:"message_text"`
		AISystemPrompt string `json:"ai_system_prompt"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.MessageText) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_input", "message": "Pesan contoh wajib diisi."})
		return
	}
	custName := strings.TrimSpace(req.CustomerName)
	if custName == "" {
		custName = "Kakak"
	}
	ctx := r.Context()
	eff := s.loadEffectiveAIConfig(ctx)
	sysPrompt := strings.TrimSpace(req.AISystemPrompt)
	if sysPrompt == "" {
		sysPrompt = eff.SystemPrompt
	}

	start := time.Now()
	resolved := s.resolveAIModelForFeature(ctx, "ai_lab", "")
	out, err := resolved.NewProvider().GenerateDraft(ctx, ai.Request{
		CustomerName:    custName,
		MessageText:     strings.TrimSpace(req.MessageText),
		KnowledgeSnips:  s.loadAIPublishedKnowledge(ctx),
		ServiceCatalog:  s.loadAIServiceCatalog(ctx),
		SystemPrompt:    sysPrompt,
		ReasoningEffort: resolved.ReasoningEffort,
	})
	latencyMS := time.Since(start).Milliseconds()
	if err != nil {
		s.recordAIUsage(ctx, aiUsageRecord{
			BrandID:       defaultBrandID,
			ModelID:       resolved.ModelID,
			PromptVersion: "test-reply-v1",
			UsagePurpose:  "connection_test",
			UsageDetail:   "Gagal uji balas AI di halaman Otomasi",
			Intent:        "test_reply",
			LatencyMS:     int(latencyMS),
			Status:        "failed",
			ErrorMessage:  err.Error(),
		})
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":         false,
			"error":      "ai_reply_failed",
			"message":    err.Error(),
			"latency_ms": latencyMS,
		})
		return
	}
	s.recordAIUsage(ctx, aiUsageRecord{
		BrandID:       defaultBrandID,
		ModelID:       out.ModelID,
		PromptVersion: "test-reply-v1",
		UsagePurpose:  "connection_test",
		UsageDetail:   "Uji balas AI di halaman Otomasi",
		Intent:        out.Intent,
		DraftReply:    out.DraftReply,
		TokensIn:      out.TokensIn,
		TokensOut:     out.TokensOut,
		CostIDR:       out.CostIDR,
		LatencyMS:     int(latencyMS),
		Status:        "sent",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"intent":      out.Intent,
		"draft_reply": out.DraftReply,
		"model_id":    out.ModelID,
		"tokens_in":   out.TokensIn,
		"tokens_out":  out.TokensOut,
		"cost_idr":    out.CostIDR,
		"latency_ms":  latencyMS,
	})
}

func (s *Server) handleTestAIConnection(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		AIBaseURL *string `json:"ai_base_url"`
		AIAPIKey  *string `json:"ai_api_key"`
		AIModel   *string `json:"ai_model"`
	}
	_ = readJSON(r, &req)

	eff := s.loadEffectiveAIConfig(r.Context())
	baseURL := eff.BaseURL
	apiKey := eff.APIKey
	model := eff.Model
	if req.AIBaseURL != nil && strings.TrimSpace(*req.AIBaseURL) != "" {
		baseURL = strings.TrimSpace(*req.AIBaseURL)
	}
	if req.AIAPIKey != nil && strings.TrimSpace(*req.AIAPIKey) != "" {
		apiKey = strings.TrimSpace(*req.AIAPIKey)
	}
	if req.AIModel != nil && strings.TrimSpace(*req.AIModel) != "" {
		model = strings.TrimSpace(*req.AIModel)
	}

	if strings.TrimSpace(apiKey) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":      false,
			"error":   "api_key_missing",
			"message": "API Key SumoPod belum diisi. Salin API Key (sk-...) dari dashboard SumoPod lalu tempel di kolom API Key.",
		})
		return
	}

	res := ai.NewSumoPodProvider(baseURL, apiKey, model).TestConnection(r.Context())
	if res.OK {
		s.recordAIUsage(r.Context(), aiUsageRecord{
			BrandID:       defaultBrandID,
			ModelID:       res.ResolvedModel,
			PromptVersion: "conn-test-v1",
			UsagePurpose:  "connection_test",
			UsageDetail:   "Tes koneksi SumoPod",
			Intent:        "connection_test",
			DraftReply:    res.Reply,
			TokensIn:      res.TokensIn,
			TokensOut:     res.TokensOut,
			CostIDR:       res.CostIDR,
			LatencyMS:     int(res.LatencyMS),
			Status:        "sent",
		})
	}
	s.audit(r.Context(), actor, "ai.connection_tested", "setting", "ai", map[string]any{
		"ok":          res.OK,
		"model":       res.Model,
		"latency_ms":  res.LatencyMS,
		"http_status": res.HTTPStatus,
	})
	status := http.StatusOK
	if !res.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, res)
}

func (s *Server) handleListKnowledge(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, slug, title, category, content, version, status, published_at, created_at
		FROM policy_versions ORDER BY created_at DESC LIMIT 100
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID          uuid.UUID  `json:"id"`
		Slug        string     `json:"slug"`
		Title       string     `json:"title"`
		Category    string     `json:"category"`
		Content     string     `json:"content"`
		Version     int        `json:"version"`
		Status      string     `json:"status"`
		PublishedAt *time.Time `json:"published_at"`
		CreatedAt   time.Time  `json:"created_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.Slug, &it.Title, &it.Category, &it.Content, &it.Version, &it.Status, &it.PublishedAt, &it.CreatedAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateKnowledge(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Slug     string `json:"slug"`
		Title    string `json:"title"`
		Category string `json:"category"`
		Content  string `json:"content"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Slug) == "" || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	if req.Category == "" {
		req.Category = "faq"
	}
	var nextVer int
	_ = s.pool.QueryRow(r.Context(), `SELECT COALESCE(MAX(version), 0) + 1 FROM policy_versions WHERE slug = $1`, req.Slug).Scan(&nextVer)
	id := uuid.New()
	_, err := s.pool.Exec(r.Context(), `
		INSERT INTO policy_versions (id, slug, title, category, content, version, status)
		VALUES ($1,$2,$3,$4,$5,$6,'draft')
	`, id, strings.ToLower(strings.TrimSpace(req.Slug)), strings.TrimSpace(req.Title), req.Category, req.Content, nextVer)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "version": nextVer, "status": "draft"})
}

func (s *Server) handlePublishKnowledge(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var slug string
	if err := s.pool.QueryRow(r.Context(), `SELECT slug FROM policy_versions WHERE id=$1`, id).Scan(&slug); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE policy_versions SET status='archived' WHERE slug=$1 AND status='published'`, slug)
	_, _ = s.pool.Exec(r.Context(), `UPDATE policy_versions SET status='published', approved_by=$2, published_at=NOW() WHERE id=$1`, id, actor.UserID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "published"})
}

func (s *Server) handleSaveOrderBrief(w http.ResponseWriter, r *http.Request) {
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Deliverables         string `json:"deliverables"`
		Specs                string `json:"specs"`
		OwnerNotes           string `json:"owner_notes"`
		WorkerVisibleSummary string `json:"worker_visible_summary"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	var nextVer int
	_ = s.pool.QueryRow(r.Context(), `SELECT COALESCE(MAX(version), 0) + 1 FROM order_briefs WHERE order_id=$1`, orderID).Scan(&nextVer)
	id := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO order_briefs (id, order_id, version, deliverables, specs, owner_notes, worker_visible_summary)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
	`, id, orderID, nextVer, req.Deliverables, req.Specs, req.OwnerNotes, req.WorkerVisibleSummary)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE assignments SET brief_snapshot_version=$2, public_summary=CASE WHEN $3<>'' THEN $3 ELSE public_summary END, updated_at=NOW() WHERE order_id=$1`, orderID, nextVer, req.WorkerVisibleSummary)
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "version": nextVer})
}
