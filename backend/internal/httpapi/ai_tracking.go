package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/ws"
)

const (
	aiTraceMaxInMemory = 150
	aiTraceMaxInDB     = 500
)

type aiTraceStep struct {
	Key        string     `json:"key"`
	Phase      string     `json:"phase"`
	Label      string     `json:"label"`
	Status     string     `json:"status"` // running | done | skipped | failed | cancelled
	Detail     string     `json:"detail,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	EndedAt    *time.Time `json:"ended_at,omitempty"`
	DurationMS int64      `json:"duration_ms"`
}

type aiLiveTraceDTO struct {
	ID             uuid.UUID            `json:"id"`
	BrandID        *uuid.UUID           `json:"brand_id,omitempty"`
	BrandName      string               `json:"brand_name,omitempty"`
	DeviceID       string               `json:"device_id,omitempty"`
	ConversationID *uuid.UUID           `json:"conversation_id,omitempty"`
	CustomerName   string               `json:"customer_name,omitempty"`
	CustomerPhone  string               `json:"customer_phone,omitempty"`
	WAJID          string               `json:"wa_jid,omitempty"`
	Kind           string               `json:"kind"`   // chat_reply | stage1_order | vision_image | vision_payment | file_extract | admin_copilot
	Title          string               `json:"title"`
	Status         string               `json:"status"` // running | completed | failed | cancelled | escalated | silent
	Intent         string               `json:"intent,omitempty"`
	ModelID        string               `json:"model_id,omitempty"`
	InputPreview   string               `json:"input_preview,omitempty"`
	OutputPreview  string               `json:"output_preview,omitempty"`
	ErrorReason    string               `json:"error_reason,omitempty"`
	ReasoningText  string               `json:"reasoning_text,omitempty"`
	Analysis       *ai.ResponseAnalysis `json:"analysis,omitempty"`
	Steps          []aiTraceStep        `json:"steps"`
	TokensIn       int                  `json:"tokens_in"`
	TokensOut      int                  `json:"tokens_out"`
	CostIDR        int64                `json:"cost_idr"`
	DurationMS     int64                `json:"duration_ms"`
	StartedAt      time.Time            `json:"started_at"`
	EndedAt        *time.Time           `json:"ended_at,omitempty"`
	UpdatedAt      time.Time            `json:"updated_at"`
}

type aiLiveTraceRecord struct {
	dto aiLiveTraceDTO
}

type aiTraceStartParams struct {
	BrandID        uuid.UUID
	DeviceID       string
	ConversationID uuid.UUID
	CustomerName   string
	CustomerPhone  string
	WAJID          string
	Kind           string
	Title          string
	ModelID        string
	InputPreview   string
}

func cloneAITraceDTO(src aiLiveTraceDTO) aiLiveTraceDTO {
	cp := src
	if src.Steps != nil {
		cp.Steps = make([]aiTraceStep, len(src.Steps))
		copy(cp.Steps, src.Steps)
	} else {
		cp.Steps = []aiTraceStep{}
	}
	if src.Analysis != nil {
		an := *src.Analysis
		if src.Analysis.VerifiedFacts != nil {
			an.VerifiedFacts = append([]string(nil), src.Analysis.VerifiedFacts...)
		}
		if src.Analysis.AssumptionsBlocked != nil {
			an.AssumptionsBlocked = append([]string(nil), src.Analysis.AssumptionsBlocked...)
		}
		cp.Analysis = &an
	}
	return cp
}

func truncateTraceText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || s == "" {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func (s *Server) ensureTraceMapsLocked() {
	if s.aiTraces == nil {
		s.aiTraces = make(map[uuid.UUID]*aiLiveTraceRecord)
	}
	if s.aiActiveConvTrace == nil {
		s.aiActiveConvTrace = make(map[uuid.UUID]uuid.UUID)
	}
}

func (s *Server) broadcastAITrace(snap aiLiveTraceDTO) {
	if s.hub == nil {
		return
	}
	s.hub.BroadcastToRoles(ws.Event{
		Type:      "ai.trace",
		Payload:   snap,
		Timestamp: time.Now().UTC(),
	}, "owner")
}

func (s *Server) persistAITrace(ctx context.Context, snap aiLiveTraceDTO) {
	if s.pool == nil {
		return
	}
	stepsJSON, _ := json.Marshal(snap.Steps)
	var analysisJSON []byte
	if snap.Analysis != nil {
		analysisJSON, _ = json.Marshal(snap.Analysis)
	}
	var pctx context.Context
	var cancel context.CancelFunc
	if ctx == nil || ctx.Err() != nil {
		pctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	} else {
		pctx, cancel = context.WithTimeout(ctx, 3*time.Second)
	}
	defer cancel()

	_, _ = s.pool.Exec(pctx, `
		INSERT INTO ai_live_traces (
			id, brand_id, device_id, conversation_id, customer_name, customer_phone, wa_jid,
			kind, title, status, intent, model_id, input_preview, output_preview, error_reason,
			reasoning_text, analysis, steps, tokens_in, tokens_out, cost_idr, duration_ms,
			started_at, ended_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,
			$8,$9,$10,$11,$12,$13,$14,$15,
			$16,$17,$18,$19,$20,$21,$22,
			$23,$24,$25
		)
		ON CONFLICT (id) DO UPDATE SET
			brand_id        = COALESCE(EXCLUDED.brand_id, ai_live_traces.brand_id),
			device_id       = EXCLUDED.device_id,
			conversation_id = COALESCE(EXCLUDED.conversation_id, ai_live_traces.conversation_id),
			customer_name   = EXCLUDED.customer_name,
			customer_phone  = EXCLUDED.customer_phone,
			wa_jid          = EXCLUDED.wa_jid,
			kind            = EXCLUDED.kind,
			title           = EXCLUDED.title,
			status          = EXCLUDED.status,
			intent          = EXCLUDED.intent,
			model_id        = EXCLUDED.model_id,
			input_preview   = EXCLUDED.input_preview,
			output_preview  = EXCLUDED.output_preview,
			error_reason    = EXCLUDED.error_reason,
			reasoning_text  = EXCLUDED.reasoning_text,
			analysis        = EXCLUDED.analysis,
			steps           = EXCLUDED.steps,
			tokens_in       = EXCLUDED.tokens_in,
			tokens_out      = EXCLUDED.tokens_out,
			cost_idr        = EXCLUDED.cost_idr,
			duration_ms     = EXCLUDED.duration_ms,
			ended_at        = EXCLUDED.ended_at,
			updated_at      = EXCLUDED.updated_at
	`,
		snap.ID, snap.BrandID, snap.DeviceID, snap.ConversationID,
		truncateTraceText(snap.CustomerName, 120),
		truncateTraceText(snap.CustomerPhone, 48),
		truncateTraceText(snap.WAJID, 120),
		snap.Kind,
		truncateTraceText(snap.Title, 180),
		snap.Status,
		truncateTraceText(snap.Intent, 80),
		truncateTraceText(snap.ModelID, 80),
		truncateTraceText(snap.InputPreview, 500),
		truncateTraceText(snap.OutputPreview, 800),
		truncateTraceText(snap.ErrorReason, 600),
		truncateTraceText(snap.ReasoningText, 6000),
		nullIfEmptyBytes(analysisJSON),
		stepsJSON,
		snap.TokensIn, snap.TokensOut, snap.CostIDR, int(snap.DurationMS),
		snap.StartedAt, snap.EndedAt, snap.UpdatedAt,
	)
}

func nullIfEmptyBytes(b []byte) any {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	return b
}

func (s *Server) pruneInMemoryTracesLocked() {
	if len(s.aiTraces) <= aiTraceMaxInMemory {
		return
	}
	type entry struct {
		id      uuid.UUID
		started time.Time
		running bool
	}
	list := make([]entry, 0, len(s.aiTraces))
	for id, rec := range s.aiTraces {
		list = append(list, entry{id: id, started: rec.dto.StartedAt, running: rec.dto.Status == "running"})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].running != list[j].running {
			return !list[i].running // drop finished first
		}
		return list[i].started.Before(list[j].started)
	})
	drop := len(s.aiTraces) - aiTraceMaxInMemory
	for i := 0; i < drop && i < len(list); i++ {
		if list[i].running {
			break
		}
		delete(s.aiTraces, list[i].id)
	}
}

func (s *Server) startAITrace(ctx context.Context, p aiTraceStartParams) uuid.UUID {
	if s == nil {
		return uuid.Nil
	}
	id := uuid.New()
	now := time.Now().UTC()
	var brandPtr *uuid.UUID
	brandName := ""
	if p.BrandID != uuid.Nil {
		bid := p.BrandID
		brandPtr = &bid
		if s.pool != nil {
			_ = s.pool.QueryRow(ctx, `SELECT COALESCE(name,'') FROM brands WHERE id=$1`, p.BrandID).Scan(&brandName)
		}
	}
	var convPtr *uuid.UUID
	if p.ConversationID != uuid.Nil {
		cid := p.ConversationID
		convPtr = &cid
	}
	kind := strings.TrimSpace(p.Kind)
	if kind == "" {
		kind = "chat_reply"
	}
	title := strings.TrimSpace(p.Title)
	if title == "" {
		title = "Proses AI"
	}
	phone := strings.TrimSpace(p.CustomerPhone)
	if phone == "" && strings.Contains(p.WAJID, "@") {
		phone = strings.Split(p.WAJID, "@")[0]
	}

	dto := aiLiveTraceDTO{
		ID:             id,
		BrandID:        brandPtr,
		BrandName:      brandName,
		DeviceID:       strings.TrimSpace(p.DeviceID),
		ConversationID: convPtr,
		CustomerName:   strings.TrimSpace(p.CustomerName),
		CustomerPhone:  phone,
		WAJID:          strings.TrimSpace(p.WAJID),
		Kind:           kind,
		Title:          title,
		Status:         "running",
		ModelID:        strings.TrimSpace(p.ModelID),
		InputPreview:   truncateTraceText(p.InputPreview, 500),
		Steps:          []aiTraceStep{},
		StartedAt:      now,
		UpdatedAt:      now,
	}

	s.aiTraceMu.Lock()
	s.ensureTraceMapsLocked()
	s.aiTraces[id] = &aiLiveTraceRecord{dto: dto}
	if p.ConversationID != uuid.Nil && (kind == "chat_reply" || kind == "stage1_order") {
		s.aiActiveConvTrace[p.ConversationID] = id
	}
	snap := cloneAITraceDTO(dto)
	s.aiTraceMu.Unlock()

	s.broadcastAITrace(snap)
	s.persistAITrace(ctx, snap)
	return id
}

func (s *Server) activeTraceForConv(convID uuid.UUID) uuid.UUID {
	if s == nil || convID == uuid.Nil {
		return uuid.Nil
	}
	s.aiTraceMu.Lock()
	defer s.aiTraceMu.Unlock()
	if s.aiActiveConvTrace == nil {
		return uuid.Nil
	}
	id, ok := s.aiActiveConvTrace[convID]
	if !ok || id == uuid.Nil {
		return uuid.Nil
	}
	rec, exists := s.aiTraces[id]
	if !exists || rec.dto.Status != "running" {
		return uuid.Nil
	}
	return id
}

func (s *Server) traceStepStart(ctx context.Context, traceID uuid.UUID, key, phase, label, detail string) {
	if s == nil || traceID == uuid.Nil {
		return
	}
	now := time.Now().UTC()
	var snap aiLiveTraceDTO
	found := false

	s.aiTraceMu.Lock()
	if rec, ok := s.aiTraces[traceID]; ok {
		found = true
		updated := false
		for i := range rec.dto.Steps {
			if rec.dto.Steps[i].Key == key {
				rec.dto.Steps[i].Phase = phase
				rec.dto.Steps[i].Label = label
				rec.dto.Steps[i].Status = "running"
				rec.dto.Steps[i].Detail = truncateTraceText(detail, 400)
				rec.dto.Steps[i].EndedAt = nil
				updated = true
				break
			}
		}
		if !updated {
			rec.dto.Steps = append(rec.dto.Steps, aiTraceStep{
				Key:       key,
				Phase:     phase,
				Label:     label,
				Status:    "running",
				Detail:    truncateTraceText(detail, 400),
				StartedAt: now,
			})
		}
		rec.dto.UpdatedAt = now
		rec.dto.DurationMS = now.Sub(rec.dto.StartedAt).Milliseconds()
		snap = cloneAITraceDTO(rec.dto)
	}
	s.aiTraceMu.Unlock()

	if !found {
		return
	}
	s.broadcastAITrace(snap)
	s.persistAITrace(ctx, snap)
}

func (s *Server) traceStepUpdate(ctx context.Context, traceID uuid.UUID, key, status, detail string) {
	if s == nil || traceID == uuid.Nil {
		return
	}
	now := time.Now().UTC()
	var snap aiLiveTraceDTO
	found := false

	s.aiTraceMu.Lock()
	if rec, ok := s.aiTraces[traceID]; ok {
		found = true
		for i := range rec.dto.Steps {
			if rec.dto.Steps[i].Key == key {
				rec.dto.Steps[i].Status = status
				if detail != "" {
					rec.dto.Steps[i].Detail = truncateTraceText(detail, 400)
				}
				if status != "running" {
					end := now
					rec.dto.Steps[i].EndedAt = &end
					rec.dto.Steps[i].DurationMS = end.Sub(rec.dto.Steps[i].StartedAt).Milliseconds()
				}
				break
			}
		}
		rec.dto.UpdatedAt = now
		rec.dto.DurationMS = now.Sub(rec.dto.StartedAt).Milliseconds()
		snap = cloneAITraceDTO(rec.dto)
	}
	s.aiTraceMu.Unlock()

	if !found {
		return
	}
	s.broadcastAITrace(snap)
	s.persistAITrace(ctx, snap)
}

func (s *Server) traceSetMeta(ctx context.Context, traceID uuid.UUID, fn func(*aiLiveTraceDTO)) {
	if s == nil || traceID == uuid.Nil || fn == nil {
		return
	}
	var snap aiLiveTraceDTO
	found := false

	s.aiTraceMu.Lock()
	if rec, ok := s.aiTraces[traceID]; ok {
		found = true
		fn(&rec.dto)
		rec.dto.UpdatedAt = time.Now().UTC()
		snap = cloneAITraceDTO(rec.dto)
	}
	s.aiTraceMu.Unlock()

	if !found {
		return
	}
	s.broadcastAITrace(snap)
	s.persistAITrace(ctx, snap)
}

func (s *Server) finishAITrace(ctx context.Context, traceID uuid.UUID, status, outputPreview, errorReason string) {
	if s == nil || traceID == uuid.Nil {
		return
	}
	if status == "" {
		status = "completed"
	}
	now := time.Now().UTC()
	var snap aiLiveTraceDTO
	found := false

	s.aiTraceMu.Lock()
	if rec, ok := s.aiTraces[traceID]; ok {
		found = true
		// Don't overwrite an already finalized trace with a fallback defer.
		if rec.dto.Status != "running" {
			s.aiTraceMu.Unlock()
			return
		}
		rec.dto.Status = status
		end := now
		rec.dto.EndedAt = &end
		rec.dto.UpdatedAt = now
		rec.dto.DurationMS = now.Sub(rec.dto.StartedAt).Milliseconds()
		if outputPreview != "" {
			rec.dto.OutputPreview = truncateTraceText(outputPreview, 800)
		}
		if errorReason != "" {
			rec.dto.ErrorReason = truncateTraceText(errorReason, 600)
		}
		stepFallbackStatus := "done"
		if status == "failed" {
			stepFallbackStatus = "failed"
		} else if status == "cancelled" {
			stepFallbackStatus = "cancelled"
		}
		for i := range rec.dto.Steps {
			if rec.dto.Steps[i].Status == "running" {
				rec.dto.Steps[i].Status = stepFallbackStatus
				stEnd := now
				rec.dto.Steps[i].EndedAt = &stEnd
				rec.dto.Steps[i].DurationMS = stEnd.Sub(rec.dto.Steps[i].StartedAt).Milliseconds()
			}
		}
		if rec.dto.ConversationID != nil {
			if cur, exists := s.aiActiveConvTrace[*rec.dto.ConversationID]; exists && cur == traceID {
				delete(s.aiActiveConvTrace, *rec.dto.ConversationID)
			}
		}
		snap = cloneAITraceDTO(rec.dto)
		s.pruneInMemoryTracesLocked()
	}
	s.aiTraceMu.Unlock()

	if !found {
		return
	}
	s.broadcastAITrace(snap)
	s.persistAITrace(ctx, snap)

	if s.pool != nil {
		go func() {
			pctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			_, _ = s.pool.Exec(pctx, `
				DELETE FROM ai_live_traces
				WHERE status <> 'running'
				  AND id NOT IN (
				      SELECT id FROM ai_live_traces ORDER BY started_at DESC LIMIT $1
				  )
			`, aiTraceMaxInDB)
		}()
	}
}

func (s *Server) handleListAITraces(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	brandFilter := strings.TrimSpace(q.Get("brand_id"))
	if strings.EqualFold(brandFilter, "all") {
		brandFilter = ""
	}
	statusFilter := strings.ToLower(strings.TrimSpace(q.Get("status")))
	if statusFilter == "all" {
		statusFilter = ""
	}
	kindFilter := strings.ToLower(strings.TrimSpace(q.Get("kind")))
	if kindFilter == "all" {
		kindFilter = ""
	}
	devFilter := strings.TrimSpace(q.Get("device_id"))
	search := strings.ToLower(strings.TrimSpace(q.Get("q")))

	limit := 50
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			limit = n
		}
	}
	if limit > 200 {
		limit = 200
	}
	offset := 0
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			offset = n
		}
	}

	items := make([]aiLiveTraceDTO, 0)
	seen := make(map[uuid.UUID]bool)

	// Always include live in-memory running traces first so zero-latency state is visible.
	s.aiTraceMu.Lock()
	activeRunning := 0
	for _, rec := range s.aiTraces {
		if rec.dto.Status == "running" {
			activeRunning++
		}
	}
	if offset == 0 {
		for _, rec := range s.aiTraces {
			if rec.dto.Status != "running" {
				continue
			}
			d := cloneAITraceDTO(rec.dto)
			if brandFilter != "" && (d.BrandID == nil || d.BrandID.String() != brandFilter) {
				continue
			}
			if statusFilter != "" && d.Status != statusFilter {
				continue
			}
			if kindFilter != "" && d.Kind != kindFilter {
				continue
			}
			if devFilter != "" && d.DeviceID != devFilter {
				continue
			}
			if search != "" {
				hay := strings.ToLower(strings.Join([]string{d.Title, d.CustomerName, d.CustomerPhone, d.Intent, d.ErrorReason, d.InputPreview, d.OutputPreview}, " "))
				if !strings.Contains(hay, search) {
					continue
				}
			}
			seen[d.ID] = true
			items = append(items, d)
		}
	}
	s.aiTraceMu.Unlock()

	sort.Slice(items, func(i, j int) bool {
		return items[i].StartedAt.After(items[j].StartedAt)
	})

	conds := []string{"1=1"}
	args := []any{}
	argIdx := 1
	if brandFilter != "" {
		if bid, err := uuid.Parse(brandFilter); err == nil {
			conds = append(conds, "t.brand_id = $"+strconv.Itoa(argIdx))
			args = append(args, bid)
			argIdx++
		}
	}
	if statusFilter != "" {
		conds = append(conds, "t.status = $"+strconv.Itoa(argIdx))
		args = append(args, statusFilter)
		argIdx++
	}
	if kindFilter != "" {
		conds = append(conds, "t.kind = $"+strconv.Itoa(argIdx))
		args = append(args, kindFilter)
		argIdx++
	}
	if devFilter != "" {
		conds = append(conds, "t.device_id = $"+strconv.Itoa(argIdx))
		args = append(args, devFilter)
		argIdx++
	}
	if search != "" {
		pat := "%" + search + "%"
		conds = append(conds, "(LOWER(t.title) LIKE $"+strconv.Itoa(argIdx)+" OR LOWER(t.customer_name) LIKE $"+strconv.Itoa(argIdx)+" OR LOWER(t.customer_phone) LIKE $"+strconv.Itoa(argIdx)+" OR LOWER(t.intent) LIKE $"+strconv.Itoa(argIdx)+" OR LOWER(t.error_reason) LIKE $"+strconv.Itoa(argIdx)+" OR LOWER(t.input_preview) LIKE $"+strconv.Itoa(argIdx)+" OR LOWER(t.output_preview) LIKE $"+strconv.Itoa(argIdx)+")")
		args = append(args, pat)
		argIdx++
	}
	whereSQL := strings.Join(conds, " AND ")

	totalItems := len(items)
	var totalToday, completedToday, failedToday, escalatedToday, avgDurMS int
	if s.pool != nil {
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_live_traces t WHERE `+whereSQL, args...).Scan(&totalItems)

		qArgs := append(append([]any{}, args...), limit, offset)
		rows, err := s.pool.Query(ctx, `
			SELECT t.id, t.brand_id, COALESCE(b.name,''), t.device_id, t.conversation_id,
			       t.customer_name, t.customer_phone, t.wa_jid, t.kind, t.title, t.status,
			       t.intent, t.model_id, t.input_preview, t.output_preview, t.error_reason,
			       t.reasoning_text, t.analysis, t.steps,
			       t.tokens_in, t.tokens_out, t.cost_idr, t.duration_ms,
			       t.started_at, t.ended_at, t.updated_at
			FROM ai_live_traces t
			LEFT JOIN brands b ON b.id = t.brand_id
			WHERE `+whereSQL+`
			ORDER BY t.started_at DESC
			LIMIT $`+strconv.Itoa(argIdx)+` OFFSET $`+strconv.Itoa(argIdx+1), qArgs...)
		if err == nil {
			for rows.Next() {
				var it aiLiveTraceDTO
				var rawAnalysis, rawSteps []byte
				var dur int
				if rows.Scan(
					&it.ID, &it.BrandID, &it.BrandName, &it.DeviceID, &it.ConversationID,
					&it.CustomerName, &it.CustomerPhone, &it.WAJID, &it.Kind, &it.Title, &it.Status,
					&it.Intent, &it.ModelID, &it.InputPreview, &it.OutputPreview, &it.ErrorReason,
					&it.ReasoningText, &rawAnalysis, &rawSteps,
					&it.TokensIn, &it.TokensOut, &it.CostIDR, &dur,
					&it.StartedAt, &it.EndedAt, &it.UpdatedAt,
				) == nil {
					if seen[it.ID] {
						continue
					}
					it.DurationMS = int64(dur)
					if len(rawAnalysis) > 0 && string(rawAnalysis) != "null" {
						var an ai.ResponseAnalysis
						if json.Unmarshal(rawAnalysis, &an) == nil {
							it.Analysis = &an
						}
					}
					if len(rawSteps) > 0 {
						_ = json.Unmarshal(rawSteps, &it.Steps)
					}
					if it.Steps == nil {
						it.Steps = []aiTraceStep{}
					}
					items = append(items, it)
				}
			}
			rows.Close()
		}

		// Today's KPI summary in business timezone
		loc := s.businessLocation()
		nowLocal := time.Now().In(loc)
		dayStartUTC := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc).UTC()
		sumArgs := []any{dayStartUTC}
		sumCond := "started_at >= $1"
		if brandFilter != "" {
			if bid, err := uuid.Parse(brandFilter); err == nil {
				sumCond += " AND brand_id = $2"
				sumArgs = append(sumArgs, bid)
			}
		}
		_ = s.pool.QueryRow(ctx, `
			SELECT COUNT(*),
			       COUNT(*) FILTER (WHERE status IN ('completed','silent')),
			       COUNT(*) FILTER (WHERE status = 'failed'),
			       COUNT(*) FILTER (WHERE status = 'escalated'),
			       COALESCE(ROUND(AVG(duration_ms) FILTER (WHERE status <> 'running' AND duration_ms > 0)), 0)::int
			FROM ai_live_traces
			WHERE `+sumCond, sumArgs...).Scan(&totalToday, &completedToday, &failedToday, &escalatedToday, &avgDurMS)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"summary": map[string]any{
			"active_running":  activeRunning,
			"total_today":     totalToday,
			"completed_today": completedToday,
			"failed_today":    failedToday,
			"escalated_today": escalatedToday,
			"avg_duration_ms": avgDurMS,
		},
		"items":       items,
		"total_items": totalItems,
		"limit":       limit,
		"offset":      offset,
	})
}

func (s *Server) handleGetAITrace(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	s.aiTraceMu.Lock()
	if rec, ok := s.aiTraces[id]; ok {
		snap := cloneAITraceDTO(rec.dto)
		s.aiTraceMu.Unlock()
		writeJSON(w, http.StatusOK, snap)
		return
	}
	s.aiTraceMu.Unlock()

	if s.pool == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	var it aiLiveTraceDTO
	var rawAnalysis, rawSteps []byte
	var dur int
	if qerr := s.pool.QueryRow(r.Context(), `
		SELECT t.id, t.brand_id, COALESCE(b.name,''), t.device_id, t.conversation_id,
		       t.customer_name, t.customer_phone, t.wa_jid, t.kind, t.title, t.status,
		       t.intent, t.model_id, t.input_preview, t.output_preview, t.error_reason,
		       t.reasoning_text, t.analysis, t.steps,
		       t.tokens_in, t.tokens_out, t.cost_idr, t.duration_ms,
		       t.started_at, t.ended_at, t.updated_at
		FROM ai_live_traces t
		LEFT JOIN brands b ON b.id = t.brand_id
		WHERE t.id = $1
	`, id).Scan(
		&it.ID, &it.BrandID, &it.BrandName, &it.DeviceID, &it.ConversationID,
		&it.CustomerName, &it.CustomerPhone, &it.WAJID, &it.Kind, &it.Title, &it.Status,
		&it.Intent, &it.ModelID, &it.InputPreview, &it.OutputPreview, &it.ErrorReason,
		&it.ReasoningText, &rawAnalysis, &rawSteps,
		&it.TokensIn, &it.TokensOut, &it.CostIDR, &dur,
		&it.StartedAt, &it.EndedAt, &it.UpdatedAt,
	); qerr != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	it.DurationMS = int64(dur)
	if len(rawAnalysis) > 0 && string(rawAnalysis) != "null" {
		var an ai.ResponseAnalysis
		if json.Unmarshal(rawAnalysis, &an) == nil {
			it.Analysis = &an
		}
	}
	if len(rawSteps) > 0 {
		_ = json.Unmarshal(rawSteps, &it.Steps)
	}
	if it.Steps == nil {
		it.Steps = []aiTraceStep{}
	}
	writeJSON(w, http.StatusOK, it)
}

func (s *Server) handleClearAITraces(w http.ResponseWriter, r *http.Request) {
	var deleted int64
	if s.pool != nil {
		if tag, err := s.pool.Exec(r.Context(), `DELETE FROM ai_live_traces WHERE status <> 'running'`); err == nil {
			deleted = tag.RowsAffected()
		}
	}
	s.aiTraceMu.Lock()
	for id, rec := range s.aiTraces {
		if rec.dto.Status != "running" {
			delete(s.aiTraces, id)
		}
	}
	s.aiTraceMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"deleted_count": deleted})
}
