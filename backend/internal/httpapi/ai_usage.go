package httpapi

import (
	"context"
	"encoding/csv"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

type aiUsagePurposeMeta struct {
	Purpose     string
	Label       string
	Description string
}

var aiUsagePurposeCatalog = map[string]aiUsagePurposeMeta{
	"chat_auto_reply": {
		Purpose:     "chat_auto_reply",
		Label:       "Balas Chat Otomatis",
		Description: "Balasan otomatis AI ke chat klien WhatsApp",
	},
	"chat_copilot_draft": {
		Purpose:     "chat_copilot_draft",
		Label:       "Draf Copilot Chat",
		Description: "Pembuatan draf balasan untuk review admin",
	},
	"stage1_reply": {
		Purpose:     "stage1_reply",
		Label:       "Alur Order & DP (Stage 1)",
		Description: "Penyusunan balasan form, brainstorming, rangkuman & DP",
	},
	"vision_payment_proof": {
		Purpose:     "vision_payment_proof",
		Label:       "Vision · Baca Bukti Bayar",
		Description: "Ekstraksi status, nominal & kanal dari screenshot transfer",
	},
	"vision_general_image": {
		Purpose:     "vision_general_image",
		Label:       "Vision · Baca Gambar / Soal",
		Description: "Analisis & transkripsi gambar tugas/soal klien",
	},
	"stage3_planner": {
		Purpose:     "stage3_planner",
		Label:       "Multi-Order Planner",
		Description: "Perencanaan aksi beberapa pesanan dalam satu chat",
	},
	"order_summary": {
		Purpose:     "order_summary",
		Label:       "Rangkum Catatan Order",
		Description: "Ringkasan instruksi tugas formal untuk panel worker",
	},
	"escalation_reply": {
		Purpose:     "escalation_reply",
		Label:       "Rapikan Jawaban Eskalasi",
		Description: "Perapian balasan Owner sebelum dikirim ke klien",
	},
	"ai_lab_simulator": {
		Purpose:     "ai_lab_simulator",
		Label:       "AI Lab & Simulator",
		Description: "Uji coba & simulasi percakapan di Pusat Pelatihan / AI Lab",
	},
	"manual_draft": {
		Purpose:     "manual_draft",
		Label:       "Draf Manual Inbox",
		Description: "Tombol Buat Draf AI manual dari Inbox",
	},
	"connection_test": {
		Purpose:     "connection_test",
		Label:       "Tes Koneksi & Uji Balas",
		Description: "Pengecekan koneksi API SumoPod & uji respons cepat",
	},
	"fastpath_0token": {
		Purpose:     "fastpath_0token",
		Label:       "Fast-Path (0 Token)",
		Description: "Respon instan rule-based tanpa memanggil API AI",
	},
	"admin_copilot": {
		Purpose:     "admin_copilot",
		Label:       "Asisten AI Admin (Panel Kanan)",
		Description: "Tanya-jawab, ringkasan chat, dan analisis order/revisi dari panel Inbox",
	},
	"app_guide": {
		Purpose:     "app_guide",
		Label:       "AI Guide Aplikasi",
		Description: "Tanya-jawab panduan fitur & troubleshooting di dalam aplikasi",
	},
}

func usagePurposeLabel(purpose string) (string, string) {
	if m, ok := aiUsagePurposeCatalog[strings.TrimSpace(purpose)]; ok {
		return m.Label, m.Description
	}
	p := strings.TrimSpace(purpose)
	if p == "" {
		return "Lainnya", "Pemanggilan AI lainnya"
	}
	return p, "Pemanggilan AI (" + p + ")"
}

type aiUsageRecord struct {
	BrandID        uuid.UUID
	AgentID        *uuid.UUID
	ConversationID *uuid.UUID
	OrderID        *uuid.UUID
	ChatVersion    int64
	ModelID        string
	PromptVersion  string
	UsagePurpose   string
	UsageDetail    string
	Intent         string
	DraftReply     string
	TokensIn       int
	TokensOut      int
	CostIDR        int64
	LatencyMS      int
	Status         string
	ErrorMessage   string
}

func trimRunesMax(s string, max int) string {
	s = strings.TrimSpace(s)
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}

// recordAIUsage safely persists any AI/Vision call into ai_runs without failing the caller.
func (s *Server) recordAIUsage(ctx context.Context, rec aiUsageRecord) {
	if s.pool == nil {
		return
	}
	brandID := rec.BrandID
	if brandID == uuid.Nil {
		brandID = defaultBrandID
	}
	status := strings.TrimSpace(rec.Status)
	if status == "" {
		status = "sent"
	}
	modelID := strings.TrimSpace(rec.ModelID)
	if modelID == "" {
		modelID = "unknown"
	}
	promptVer := strings.TrimSpace(rec.PromptVersion)
	if promptVer == "" {
		promptVer = "v1"
	}
	purpose := strings.TrimSpace(rec.UsagePurpose)
	if purpose == "" {
		purpose = "chat_auto_reply"
	}
	detail := trimRunesMax(rec.UsageDetail, 300)
	if detail == "" {
		detail = rec.Intent
	}
	chatVer := rec.ChatVersion
	if chatVer <= 0 {
		chatVer = 1
	}
	draft := trimRunesMax(rec.DraftReply, 400)
	errMsg := trimRunesMax(rec.ErrorMessage, 400)
	latency := rec.LatencyMS
	if latency < 0 {
		latency = 0
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO ai_runs (
			id, brand_id, agent_id, conversation_id, order_id, chat_version,
			model_id, prompt_version, intent, draft_reply, structured_out,
			tokens_in, tokens_out, cost_idr, status, error_message,
			usage_purpose, usage_detail, latency_ms
		) VALUES (
			$1,$2,$3,$4,$5,$6,
			$7,$8,$9,$10,'{}'::jsonb,
			$11,$12,$13,$14,$15,
			$16,$17,$18
		)
	`, uuid.New(), brandID, rec.AgentID, rec.ConversationID, rec.OrderID, chatVer,
		modelID, promptVer, strings.TrimSpace(rec.Intent), draft,
		rec.TokensIn, rec.TokensOut, rec.CostIDR, status, errMsg,
		purpose, detail, latency,
	)
	if err != nil {
		slog.Warn("ai_usage.record_failed", "purpose", purpose, "model", modelID, "err", err)
	}
}

type aiUsageQueryFilters struct {
	RangeKey    string
	FromTime    *time.Time
	ToTime      *time.Time
	FromLabel   string
	ToLabel     string
	BrandFilter *uuid.UUID
	Purpose     string
	Model       string
	IncludeZero bool
	Search      string
	Limit       int
	Offset      int
}

func (s *Server) parseAIUsageFilters(r *http.Request) (aiUsageQueryFilters, int, string) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		return aiUsageQueryFilters{}, st, msg
	}
	loc := time.FixedZone("WIB", 7*3600)
	now := time.Now().In(loc)
	rangeKey := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("range")))
	fromParam := strings.TrimSpace(r.URL.Query().Get("from"))
	toParam := strings.TrimSpace(r.URL.Query().Get("to"))

	var f aiUsageQueryFilters
	f.BrandFilter = brandFilter
	f.Purpose = strings.TrimSpace(r.URL.Query().Get("purpose"))
	f.Model = strings.TrimSpace(r.URL.Query().Get("model"))
	f.IncludeZero = strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("include_zero")), "true")
	f.Search = strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	f.Limit = 50
	if lv, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && lv > 0 {
		if lv > 200 {
			lv = 200
		}
		f.Limit = lv
	}
	if ov, err := strconv.Atoi(r.URL.Query().Get("offset")); err == nil && ov >= 0 {
		f.Offset = ov
	}

	if fromParam != "" || toParam != "" {
		f.RangeKey = "custom"
		if fromParam != "" {
			if t, err := time.ParseInLocation("2006-01-02", fromParam, loc); err == nil {
				u := t.UTC()
				f.FromTime = &u
				f.FromLabel = fromParam
			}
		}
		if toParam != "" {
			if t, err := time.ParseInLocation("2006-01-02", toParam, loc); err == nil {
				u := t.Add(24 * time.Hour).UTC()
				f.ToTime = &u
				f.ToLabel = toParam
			}
		}
	} else {
		switch rangeKey {
		case "today":
			f.RangeKey = "today"
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
			end := start.Add(24 * time.Hour)
			su, eu := start.UTC(), end.UTC()
			f.FromTime, f.ToTime = &su, &eu
			f.FromLabel, f.ToLabel = start.Format("2006-01-02"), start.Format("2006-01-02")
		case "30d":
			f.RangeKey = "30d"
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -29)
			end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Add(24 * time.Hour)
			su, eu := start.UTC(), end.UTC()
			f.FromTime, f.ToTime = &su, &eu
			f.FromLabel, f.ToLabel = start.Format("2006-01-02"), now.Format("2006-01-02")
		case "all":
			f.RangeKey = "all"
		default:
			f.RangeKey = "7d"
			start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).AddDate(0, 0, -6)
			end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc).Add(24 * time.Hour)
			su, eu := start.UTC(), end.UTC()
			f.FromTime, f.ToTime = &su, &eu
			f.FromLabel, f.ToLabel = start.Format("2006-01-02"), now.Format("2006-01-02")
		}
	}
	return f, 0, ""
}

func buildAIUsageWhere(f aiUsageQueryFilters, applyDetailFilters bool) (string, []any) {
	clauses := []string{"1=1"}
	args := make([]any, 0, 8)
	add := func(expr string, val any) {
		args = append(args, val)
		clauses = append(clauses, strings.ReplaceAll(expr, "?", fmt.Sprintf("$%d", len(args))))
	}
	if f.FromTime != nil {
		add("ar.created_at >= ?", *f.FromTime)
	}
	if f.ToTime != nil {
		add("ar.created_at < ?", *f.ToTime)
	}
	if f.BrandFilter != nil {
		add("ar.brand_id = ?", *f.BrandFilter)
	}
	if applyDetailFilters {
		if !f.IncludeZero && f.Purpose != "fastpath_0token" {
			clauses = append(clauses, "(ar.tokens_in > 0 OR ar.tokens_out > 0 OR ar.status = 'failed' OR ar.usage_purpose IN ('vision_payment_proof','vision_general_image'))")
		}
		if f.Purpose != "" {
			add("ar.usage_purpose = ?", f.Purpose)
		}
		if f.Model != "" {
			add("ar.model_id = ?", f.Model)
		}
		if f.Search != "" {
			add("(LOWER(ar.usage_detail) LIKE '%' || ? || '%' OR LOWER(ar.intent) LIKE '%' || ? || '%' OR LOWER(ar.model_id) LIKE '%' || ? || '%' OR LOWER(COALESCE(c.name,'')) LIKE '%' || ? || '%' OR LOWER(COALESCE(c.phone,'')) LIKE '%' || ? || '%')", f.Search)
		}
	}
	return strings.Join(clauses, " AND "), args
}

func (s *Server) handleGetAIUsageReport(w http.ResponseWriter, r *http.Request) {
	f, st, msg := s.parseAIUsageFilters(r)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	ctx := r.Context()

	// 1. Summary over the date/brand range (counts saved 0-token fast-paths separately).
	baseWhere, baseArgs := buildAIUsageWhere(f, false)
	var (
		totalCalls, llmCalls, visionCalls, failedCalls, savedFastpath int64
		totalTokIn, totalTokOut, totalCost                            int64
	)
	_ = s.pool.QueryRow(ctx, `
		SELECT
			COUNT(*)::bigint,
			COUNT(*) FILTER (WHERE (ar.tokens_in > 0 OR ar.tokens_out > 0) AND ar.usage_purpose NOT IN ('vision_payment_proof','vision_general_image'))::bigint,
			COUNT(*) FILTER (WHERE ar.usage_purpose IN ('vision_payment_proof','vision_general_image'))::bigint,
			COUNT(*) FILTER (WHERE ar.status = 'failed')::bigint,
			COUNT(*) FILTER (WHERE ar.tokens_in = 0 AND ar.tokens_out = 0 AND ar.status <> 'failed' AND ar.usage_purpose NOT IN ('vision_payment_proof','vision_general_image'))::bigint,
			COALESCE(SUM(ar.tokens_in), 0)::bigint,
			COALESCE(SUM(ar.tokens_out), 0)::bigint,
			COALESCE(SUM(ar.cost_idr), 0)::bigint
		FROM ai_runs ar
		WHERE `+baseWhere, baseArgs...).Scan(
		&totalCalls, &llmCalls, &visionCalls, &failedCalls, &savedFastpath,
		&totalTokIn, &totalTokOut, &totalCost,
	)
	totalTokens := totalTokIn + totalTokOut
	billableCalls := llmCalls + visionCalls
	avgTok := int64(0)
	avgCost := int64(0)
	if billableCalls > 0 {
		avgTok = totalTokens / billableCalls
		avgCost = totalCost / billableCalls
	}

	// 2. Breakdown by purpose ("Digunakan Untuk Apa").
	detailWhere, detailArgs := buildAIUsageWhere(f, true)
	type purposeRow struct {
		Purpose     string  `json:"purpose"`
		Label       string  `json:"label"`
		Description string  `json:"description"`
		Calls       int64   `json:"calls"`
		TokensIn    int64   `json:"tokens_in"`
		TokensOut   int64   `json:"tokens_out"`
		TotalTokens int64   `json:"total_tokens"`
		CostIDR     int64   `json:"cost_idr"`
		SharePct    float64 `json:"share_pct"`
	}
	byPurpose := make([]purposeRow, 0)
	if rows, err := s.pool.Query(ctx, `
		SELECT COALESCE(NULLIF(ar.usage_purpose, ''), 'chat_auto_reply') AS p,
		       COUNT(*)::bigint,
		       COALESCE(SUM(ar.tokens_in), 0)::bigint,
		       COALESCE(SUM(ar.tokens_out), 0)::bigint,
		       COALESCE(SUM(ar.cost_idr), 0)::bigint
		FROM ai_runs ar
		LEFT JOIN conversations cv ON cv.id = ar.conversation_id
		LEFT JOIN customers c ON c.id = cv.customer_id
		WHERE `+detailWhere+`
		GROUP BY p
		ORDER BY COALESCE(SUM(ar.cost_idr), 0) DESC, (COALESCE(SUM(ar.tokens_in), 0) + COALESCE(SUM(ar.tokens_out), 0)) DESC, COUNT(*) DESC
	`, detailArgs...); err == nil {
		defer rows.Close()
		var sumTokAll int64
		for rows.Next() {
			var pr purposeRow
			if rows.Scan(&pr.Purpose, &pr.Calls, &pr.TokensIn, &pr.TokensOut, &pr.CostIDR) == nil {
				pr.TotalTokens = pr.TokensIn + pr.TokensOut
				pr.Label, pr.Description = usagePurposeLabel(pr.Purpose)
				sumTokAll += pr.TotalTokens
				byPurpose = append(byPurpose, pr)
			}
		}
		for i := range byPurpose {
			if totalCost > 0 && byPurpose[i].CostIDR > 0 {
				byPurpose[i].SharePct = math.Round(float64(byPurpose[i].CostIDR)*1000.0/float64(totalCost)) / 10.0
			} else if sumTokAll > 0 {
				byPurpose[i].SharePct = math.Round(float64(byPurpose[i].TotalTokens)*1000.0/float64(sumTokAll)) / 10.0
			}
		}
	}

	// 3. Breakdown by model.
	type modelRow struct {
		ModelID     string `json:"model_id"`
		Calls       int64  `json:"calls"`
		TokensIn    int64  `json:"tokens_in"`
		TokensOut   int64  `json:"tokens_out"`
		TotalTokens int64  `json:"total_tokens"`
		CostIDR     int64  `json:"cost_idr"`
	}
	byModel := make([]modelRow, 0)
	if rows, err := s.pool.Query(ctx, `
		SELECT ar.model_id,
		       COUNT(*)::bigint,
		       COALESCE(SUM(ar.tokens_in), 0)::bigint,
		       COALESCE(SUM(ar.tokens_out), 0)::bigint,
		       COALESCE(SUM(ar.cost_idr), 0)::bigint
		FROM ai_runs ar
		LEFT JOIN conversations cv ON cv.id = ar.conversation_id
		LEFT JOIN customers c ON c.id = cv.customer_id
		WHERE `+detailWhere+`
		GROUP BY ar.model_id
		ORDER BY COALESCE(SUM(ar.cost_idr), 0) DESC, (COALESCE(SUM(ar.tokens_in), 0) + COALESCE(SUM(ar.tokens_out), 0)) DESC
	`, detailArgs...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var mr modelRow
			if rows.Scan(&mr.ModelID, &mr.Calls, &mr.TokensIn, &mr.TokensOut, &mr.CostIDR) == nil {
				mr.TotalTokens = mr.TokensIn + mr.TokensOut
				byModel = append(byModel, mr)
			}
		}
	}

	// 4. Daily trend (WIB date).
	type dayRow struct {
		Date        string `json:"date"`
		Calls       int64  `json:"calls"`
		VisionCalls int64  `json:"vision_calls"`
		TokensIn    int64  `json:"tokens_in"`
		TokensOut   int64  `json:"tokens_out"`
		TotalTokens int64  `json:"total_tokens"`
		CostIDR     int64  `json:"cost_idr"`
	}
	byDay := make([]dayRow, 0)
	if rows, err := s.pool.Query(ctx, `
		SELECT to_char(ar.created_at AT TIME ZONE 'Asia/Jakarta', 'YYYY-MM-DD') AS d,
		       COUNT(*)::bigint,
		       COUNT(*) FILTER (WHERE ar.usage_purpose IN ('vision_payment_proof','vision_general_image'))::bigint,
		       COALESCE(SUM(ar.tokens_in), 0)::bigint,
		       COALESCE(SUM(ar.tokens_out), 0)::bigint,
		       COALESCE(SUM(ar.cost_idr), 0)::bigint
		FROM ai_runs ar
		LEFT JOIN conversations cv ON cv.id = ar.conversation_id
		LEFT JOIN customers c ON c.id = cv.customer_id
		WHERE `+detailWhere+`
		GROUP BY d
		ORDER BY d ASC
	`, detailArgs...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var dr dayRow
			if rows.Scan(&dr.Date, &dr.Calls, &dr.VisionCalls, &dr.TokensIn, &dr.TokensOut, &dr.CostIDR) == nil {
				dr.TotalTokens = dr.TokensIn + dr.TokensOut
				byDay = append(byDay, dr)
			}
		}
	}

	// 5. Total matching rows + paginated detail items.
	var totalItems int64
	_ = s.pool.QueryRow(ctx, `
		SELECT COUNT(*)::bigint
		FROM ai_runs ar
		LEFT JOIN conversations cv ON cv.id = ar.conversation_id
		LEFT JOIN customers c ON c.id = cv.customer_id
		WHERE `+detailWhere, detailArgs...).Scan(&totalItems)

	type usageItem struct {
		ID            uuid.UUID  `json:"id"`
		CreatedAt     time.Time  `json:"created_at"`
		BrandID       uuid.UUID  `json:"brand_id"`
		BrandName     string     `json:"brand_name"`
		CustomerName  string     `json:"customer_name"`
		CustomerPhone string     `json:"customer_phone"`
		WAJID         string     `json:"wa_jid"`
		ModelID       string     `json:"model_id"`
		UsagePurpose  string     `json:"usage_purpose"`
		PurposeLabel  string     `json:"purpose_label"`
		UsageDetail   string     `json:"usage_detail"`
		Intent        string     `json:"intent"`
		TokensIn      int        `json:"tokens_in"`
		TokensOut     int        `json:"tokens_out"`
		TotalTokens   int        `json:"total_tokens"`
		CostIDR       int64      `json:"cost_idr"`
		LatencyMS     int        `json:"latency_ms"`
		Status        string     `json:"status"`
		ErrorMessage  string     `json:"error_message"`
		DraftPreview  string     `json:"draft_preview"`
		OrderID       *uuid.UUID `json:"order_id"`
	}
	items := make([]usageItem, 0, f.Limit)
	listArgs := append(append([]any{}, detailArgs...), f.Limit, f.Offset)
	limIdx := len(detailArgs) + 1
	offIdx := len(detailArgs) + 2
	if rows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT ar.id, ar.created_at, ar.brand_id, COALESCE(b.name, ''),
		       COALESCE(c.name, ''), COALESCE(c.phone, ''), COALESCE(c.wa_jid, ''),
		       ar.model_id, COALESCE(NULLIF(ar.usage_purpose, ''), 'chat_auto_reply'),
		       COALESCE(ar.usage_detail, ''), ar.intent,
		       ar.tokens_in, ar.tokens_out, ar.cost_idr, ar.latency_ms,
		       ar.status, ar.error_message, ar.draft_reply, ar.order_id
		FROM ai_runs ar
		LEFT JOIN brands b ON b.id = ar.brand_id
		LEFT JOIN conversations cv ON cv.id = ar.conversation_id
		LEFT JOIN customers c ON c.id = cv.customer_id
		WHERE %s
		ORDER BY ar.created_at DESC
		LIMIT $%d OFFSET $%d
	`, detailWhere, limIdx, offIdx), listArgs...); err == nil {
		defer rows.Close()
		for rows.Next() {
			var it usageItem
			if rows.Scan(
				&it.ID, &it.CreatedAt, &it.BrandID, &it.BrandName,
				&it.CustomerName, &it.CustomerPhone, &it.WAJID,
				&it.ModelID, &it.UsagePurpose, &it.UsageDetail, &it.Intent,
				&it.TokensIn, &it.TokensOut, &it.CostIDR, &it.LatencyMS,
				&it.Status, &it.ErrorMessage, &it.DraftPreview, &it.OrderID,
			) == nil {
				it.TotalTokens = it.TokensIn + it.TokensOut
				it.PurposeLabel, _ = usagePurposeLabel(it.UsagePurpose)
				it.DraftPreview = trimRunesMax(it.DraftPreview, 400)
				items = append(items, it)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"range": f.RangeKey,
		"from":  f.FromLabel,
		"to":    f.ToLabel,
		"summary": map[string]any{
			"total_calls":          totalCalls,
			"llm_calls":            llmCalls,
			"vision_calls":         visionCalls,
			"failed_calls":         failedCalls,
			"saved_fastpath_calls": savedFastpath,
			"total_tokens_in":      totalTokIn,
			"total_tokens_out":     totalTokOut,
			"total_tokens":         totalTokens,
			"total_cost_idr":       totalCost,
			"avg_tokens_per_call":  avgTok,
			"avg_cost_idr":         avgCost,
		},
		"by_purpose":  byPurpose,
		"by_model":    byModel,
		"by_day":      byDay,
		"items":       items,
		"total_items": totalItems,
		"limit":       f.Limit,
		"offset":      f.Offset,
	})
}

func (s *Server) handleExportAIUsageCSV(w http.ResponseWriter, r *http.Request) {
	f, st, msg := s.parseAIUsageFilters(r)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	detailWhere, detailArgs := buildAIUsageWhere(f, true)
	rows, err := s.pool.Query(r.Context(), `
		SELECT to_char(ar.created_at AT TIME ZONE 'Asia/Jakarta', 'YYYY-MM-DD HH24:MI:SS'),
		       COALESCE(b.name, ''), COALESCE(c.name, ''), COALESCE(c.phone, ''),
		       ar.model_id, COALESCE(NULLIF(ar.usage_purpose, ''), 'chat_auto_reply'),
		       COALESCE(ar.usage_detail, ''), ar.intent,
		       ar.tokens_in, ar.tokens_out, ar.cost_idr, ar.latency_ms,
		       ar.status, ar.error_message
		FROM ai_runs ar
		LEFT JOIN brands b ON b.id = ar.brand_id
		LEFT JOIN conversations cv ON cv.id = ar.conversation_id
		LEFT JOIN customers c ON c.id = cv.customer_id
		WHERE `+detailWhere+`
		ORDER BY ar.created_at DESC
		LIMIT 5000
	`, detailArgs...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="laporan-usage-ai.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"Waktu WIB", "Brand", "Klien", "Telepon", "Model", "Kode Kegunaan", "Kegunaan", "Detail", "Intent", "Token In", "Token Out", "Total Token", "Biaya (IDR)", "Latensi (ms)", "Status", "Error"})
	for rows.Next() {
		var wTime, brand, cust, phone, model, purpose, detail, intent, status, errMsg string
		var tIn, tOut, lat int
		var cost int64
		if rows.Scan(&wTime, &brand, &cust, &phone, &model, &purpose, &detail, &intent, &tIn, &tOut, &cost, &lat, &status, &errMsg) == nil {
			pLabel, _ := usagePurposeLabel(purpose)
			_ = cw.Write([]string{
				wTime, brand, cust, phone, model, purpose, pLabel, detail, intent,
				strconv.Itoa(tIn), strconv.Itoa(tOut), strconv.Itoa(tIn + tOut),
				strconv.FormatInt(cost, 10), strconv.Itoa(lat), status, errMsg,
			})
		}
	}
	cw.Flush()
}
