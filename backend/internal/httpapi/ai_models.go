package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

var aiModelsTableOnce sync.Once

type aiFeatureDefinition struct {
	FeatureKey            string `json:"feature_key"`
	Label                 string `json:"label"`
	Description           string `json:"description"`
	RequiresVision        bool   `json:"requires_vision"`
	SupportsBrandOverride bool   `json:"supports_brand_override"`
}

var aiFeatureDefinitions = []aiFeatureDefinition{
	{
		FeatureKey:            "chat_reply",
		Label:                 "Balas Chat Klien WA",
		Description:           "Auto-reply, alur order, brainstorming, form & DP (bisa di-override per Brand di Pelatihan AI).",
		RequiresVision:        false,
		SupportsBrandOverride: true,
	},
	{
		FeatureKey:            "app_guide",
		Label:                 "AI Guide Aplikasi",
		Description:           "Chat panduan fitur & bantuan tombol tanda tanya (?) di dalam aplikasi.",
		RequiresVision:        false,
		SupportsBrandOverride: false,
	},
	{
		FeatureKey:            "vision_payment",
		Label:                 "Vision · Bukti Pembayaran",
		Description:           "Baca screenshot transfer, status transaksi, nominal & kanal pembayaran.",
		RequiresVision:        true,
		SupportsBrandOverride: false,
	},
	{
		FeatureKey:            "vision_general",
		Label:                 "Vision · Gambar Soal / Lampiran",
		Description:           "Analisis gambar tugas, soal, panduan klien & lampiran gambar di Copilot.",
		RequiresVision:        true,
		SupportsBrandOverride: false,
	},
	{
		FeatureKey:            "admin_copilot",
		Label:                 "Asisten AI Admin (Panel Kanan Inbox)",
		Description:           "Ringkasan percakapan, analisis revisi & saran order untuk admin di Inbox.",
		RequiresVision:        false,
		SupportsBrandOverride: false,
	},
	{
		FeatureKey:            "manual_draft",
		Label:                 "Draf Manual Inbox",
		Description:           "Tombol 'Buat Draf AI' manual saat admin membalas dari Inbox.",
		RequiresVision:        false,
		SupportsBrandOverride: false,
	},
	{
		FeatureKey:            "order_summary",
		Label:                 "Rangkum Catatan Order & Revisi",
		Description:           "Menyusun ringkasan instruksi tugas & poin revisi formal untuk worker.",
		RequiresVision:        false,
		SupportsBrandOverride: false,
	},
	{
		FeatureKey:            "escalation_reply",
		Label:                 "Rapikan Jawaban Eskalasi Owner",
		Description:           "Merapikan arahan/balasan Owner sebelum dikirim ke chat WhatsApp klien.",
		RequiresVision:        false,
		SupportsBrandOverride: true,
	},
	{
		FeatureKey:            "ai_lab",
		Label:                 "AI Lab & Simulator Pelatihan",
		Description:           "Simulasi percakapan multi-turn, uji balas AI & tracker zona pelatihan.",
		RequiresVision:        false,
		SupportsBrandOverride: true,
	},
}

func isValidAIFeatureKey(key string) bool {
	k := strings.TrimSpace(key)
	for _, f := range aiFeatureDefinitions {
		if f.FeatureKey == k {
			return true
		}
	}
	return false
}

func normalizeAIProviderSlug(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "sumopod", "openai", "gemini", "openrouter", "deepseek", "groq", "zhipu", "custom":
		return strings.ToLower(strings.TrimSpace(raw))
	case "":
		return "sumopod"
	default:
		return "custom"
	}
}

func normalizeOptionalReasoningEffort(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "auto", "low", "medium", "high":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return ""
	}
}

type aiModelRow struct {
	ID               uuid.UUID
	Name             string
	Provider         string
	BaseURL          string
	APIKey           string
	ModelID          string
	ReasoningEffort  string
	SupportsVision   bool
	InputPricePer1M  float64
	OutputPricePer1M float64
	Notes            string
	IsDefault        bool
	IsActive         bool
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type aiModelDTO struct {
	ID                uuid.UUID `json:"id"`
	Name              string    `json:"name"`
	Provider          string    `json:"provider"`
	BaseURL           string    `json:"base_url"`
	UsesGlobalBaseURL bool      `json:"uses_global_base_url"`
	HasCustomAPIKey   bool      `json:"has_custom_api_key"`
	UsesGlobalAPIKey  bool      `json:"uses_global_api_key"`
	APIKeyMasked      string    `json:"api_key_masked"`
	ModelID           string    `json:"model_id"`
	ReasoningEffort   string    `json:"reasoning_effort"`
	SupportsVision    bool      `json:"supports_vision"`
	InputPricePer1M   float64   `json:"input_price_per_1m_usd"`
	OutputPricePer1M  float64   `json:"output_price_per_1m_usd"`
	Notes             string    `json:"notes"`
	IsDefault         bool      `json:"is_default"`
	IsActive          bool      `json:"is_active"`
	AssignedFeatures  []string  `json:"assigned_features"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type aiFeatureModelDTO struct {
	FeatureKey            string     `json:"feature_key"`
	Label                 string     `json:"label"`
	Description           string     `json:"description"`
	RequiresVision        bool       `json:"requires_vision"`
	SupportsBrandOverride bool       `json:"supports_brand_override"`
	AssignedModelID       *uuid.UUID `json:"assigned_model_id"`
	EffectiveModelID      string     `json:"effective_model_id"`
	EffectiveModelName    string     `json:"effective_model_name"`
	EffectiveProvider     string     `json:"effective_provider"`
	EffectiveVision       bool       `json:"effective_supports_vision"`
	Source                string     `json:"source"`
}

type resolvedAIModel struct {
	SavedModelID     *uuid.UUID
	DisplayName      string
	Provider         string
	BaseURL          string
	APIKey           string
	ModelID          string
	ReasoningEffort  string
	SupportsVision   bool
	InputPricePer1M  float64
	OutputPricePer1M float64
	GlobalMode       string
	GlobalEnabled    bool
	Source           string // "agent_override" | "feature_route" | "default_model" | "global_fallback"
}

func (r resolvedAIModel) HasCredentials() bool {
	return strings.TrimSpace(r.BaseURL) != "" && strings.TrimSpace(r.APIKey) != "" && strings.TrimSpace(r.ModelID) != ""
}

func (r resolvedAIModel) IsLiveReady() bool {
	return r.GlobalMode == "live" && r.HasCredentials()
}

func (r resolvedAIModel) NewLiveProvider() *ai.SumoPodProvider {
	return ai.NewSumoPodProvider(r.BaseURL, r.APIKey, r.ModelID).WithCustomPricing(r.InputPricePer1M, r.OutputPricePer1M)
}

func (r resolvedAIModel) NewProvider() ai.Provider {
	if r.IsLiveReady() {
		return r.NewLiveProvider()
	}
	return ai.NewSimulatorProvider(r.ModelID)
}

func (s *Server) ensureAIModelsTables(ctx context.Context) {
	if s.pool == nil {
		return
	}
	aiModelsTableOnce.Do(func() {
		_, _ = s.pool.Exec(ctx, `
			CREATE TABLE IF NOT EXISTS ai_models (
				id UUID PRIMARY KEY,
				name TEXT NOT NULL,
				provider TEXT NOT NULL DEFAULT 'sumopod',
				base_url TEXT NOT NULL DEFAULT '',
				api_key TEXT NOT NULL DEFAULT '',
				model_id TEXT NOT NULL,
				reasoning_effort TEXT NOT NULL DEFAULT '',
				supports_vision BOOLEAN NOT NULL DEFAULT TRUE,
				input_price_per_1m_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
				output_price_per_1m_usd DOUBLE PRECISION NOT NULL DEFAULT 0,
				notes TEXT NOT NULL DEFAULT '',
				is_default BOOLEAN NOT NULL DEFAULT FALSE,
				is_active BOOLEAN NOT NULL DEFAULT TRUE,
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
				updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			);
			CREATE INDEX IF NOT EXISTS idx_ai_models_default_active
				ON ai_models (is_default DESC, is_active DESC, created_at ASC);
			CREATE TABLE IF NOT EXISTS ai_feature_models (
				feature_key TEXT PRIMARY KEY,
				ai_model_id UUID REFERENCES ai_models(id) ON DELETE SET NULL,
				updated_by UUID REFERENCES users(id) ON DELETE SET NULL,
				updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			);
		`)
		var count int
		if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_models`).Scan(&count); err == nil && count == 0 {
			eff := s.loadEffectiveAIConfig(ctx)
			modelID := strings.TrimSpace(eff.Model)
			if modelID == "" {
				modelID = ai.DefaultSumoPodModel
			}
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO ai_models (
					id, name, provider, base_url, api_key, model_id,
					reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
					notes, is_default, is_active
				) VALUES (
					md5('default-primary-ai-model')::uuid,
					'Model Utama (SumoPod)',
					'sumopod',
					'',
					'',
					$1,
					'',
					TRUE,
					0,
					0,
					'Model bawaan yang mewarisi Base URL, API Key, dan Reasoning Effort dari pengaturan global AI & Otomasi.',
					TRUE,
					TRUE
				)
				ON CONFLICT (id) DO NOTHING
			`, modelID)
		}
	})
}

func scanAIModelRow(row interface {
	Scan(dest ...any) error
}) (aiModelRow, error) {
	var m aiModelRow
	err := row.Scan(
		&m.ID, &m.Name, &m.Provider, &m.BaseURL, &m.APIKey, &m.ModelID,
		&m.ReasoningEffort, &m.SupportsVision, &m.InputPricePer1M, &m.OutputPricePer1M,
		&m.Notes, &m.IsDefault, &m.IsActive, &m.CreatedAt, &m.UpdatedAt,
	)
	return m, err
}

func (s *Server) listAIModelRows(ctx context.Context) ([]aiModelRow, error) {
	s.ensureAIModelsTables(ctx)
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, provider, base_url, api_key, model_id,
		       reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
		       notes, is_default, is_active, created_at, updated_at
		FROM ai_models
		ORDER BY is_default DESC, is_active DESC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]aiModelRow, 0)
	for rows.Next() {
		m, err := scanAIModelRow(rows)
		if err == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *Server) loadFeatureModelMap(ctx context.Context) map[string]uuid.UUID {
	s.ensureAIModelsTables(ctx)
	res := make(map[string]uuid.UUID)
	rows, err := s.pool.Query(ctx, `SELECT feature_key, ai_model_id FROM ai_feature_models WHERE ai_model_id IS NOT NULL`)
	if err != nil {
		return res
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		var id uuid.UUID
		if rows.Scan(&k, &id) == nil && id != uuid.Nil {
			res[k] = id
		}
	}
	return res
}

func (s *Server) getAIModelByID(ctx context.Context, id uuid.UUID) (aiModelRow, error) {
	s.ensureAIModelsTables(ctx)
	return scanAIModelRow(s.pool.QueryRow(ctx, `
		SELECT id, name, provider, base_url, api_key, model_id,
		       reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
		       notes, is_default, is_active, created_at, updated_at
		FROM ai_models
		WHERE id = $1
	`, id))
}

func applySavedAIModel(eff effectiveAIConfig, m aiModelRow, source string) resolvedAIModel {
	id := m.ID
	r := resolvedAIModel{
		SavedModelID:     &id,
		DisplayName:      m.Name,
		Provider:         normalizeAIProviderSlug(m.Provider),
		BaseURL:          eff.BaseURL,
		APIKey:           eff.APIKey,
		ModelID:          strings.TrimSpace(m.ModelID),
		ReasoningEffort:  eff.ReasoningEffort,
		SupportsVision:   m.SupportsVision,
		InputPricePer1M:  m.InputPricePer1M,
		OutputPricePer1M: m.OutputPricePer1M,
		GlobalMode:       eff.Mode,
		GlobalEnabled:    eff.GlobalEnabled,
		Source:           source,
	}
	if strings.TrimSpace(m.BaseURL) != "" {
		r.BaseURL = strings.TrimSpace(m.BaseURL)
	}
	if strings.TrimSpace(m.APIKey) != "" {
		r.APIKey = strings.TrimSpace(m.APIKey)
	}
	if norm := normalizeOptionalReasoningEffort(m.ReasoningEffort); norm != "" {
		r.ReasoningEffort = norm
	}
	if r.ModelID == "" {
		r.ModelID = eff.Model
	}
	return r
}

func (s *Server) resolveAIModelForFeature(ctx context.Context, featureKey string, agentModelOverride string) resolvedAIModel {
	eff := s.loadEffectiveAIConfig(ctx)
	fallback := resolvedAIModel{
		DisplayName:     "Pengaturan Global",
		Provider:        "sumopod",
		BaseURL:         eff.BaseURL,
		APIKey:          eff.APIKey,
		ModelID:         eff.Model,
		ReasoningEffort: eff.ReasoningEffort,
		SupportsVision:  true,
		GlobalMode:      eff.Mode,
		GlobalEnabled:   eff.GlobalEnabled,
		Source:          "global_fallback",
	}
	if s.pool == nil {
		return fallback
	}
	s.ensureAIModelsTables(ctx)

	// 1. Per-brand agent override (supports UUID, "model:<uuid>", saved model_id, or legacy raw model ID).
	ov := strings.TrimSpace(agentModelOverride)
	if ov != "" {
		lookup := strings.TrimPrefix(ov, "model:")
		if uid, err := uuid.Parse(lookup); err == nil {
			if m, err := scanAIModelRow(s.pool.QueryRow(ctx, `
				SELECT id, name, provider, base_url, api_key, model_id,
				       reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
				       notes, is_default, is_active, created_at, updated_at
				FROM ai_models WHERE id = $1 AND is_active = TRUE LIMIT 1
			`, uid)); err == nil {
				return applySavedAIModel(eff, m, "agent_override")
			}
		} else {
			if m, err := scanAIModelRow(s.pool.QueryRow(ctx, `
				SELECT id, name, provider, base_url, api_key, model_id,
				       reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
				       notes, is_default, is_active, created_at, updated_at
				FROM ai_models WHERE LOWER(model_id) = LOWER($1) AND is_active = TRUE
				ORDER BY is_default DESC, created_at ASC LIMIT 1
			`, lookup)); err == nil {
				return applySavedAIModel(eff, m, "agent_override")
			}
		}
		// Legacy override string not in ai_models: keep global creds & override model ID.
		legacy := fallback
		legacy.DisplayName = ov
		legacy.ModelID = ov
		legacy.Source = "agent_override"
		return legacy
	}

	// 2. Feature-specific model mapping.
	if fk := strings.TrimSpace(featureKey); fk != "" {
		if m, err := scanAIModelRow(s.pool.QueryRow(ctx, `
			SELECT m.id, m.name, m.provider, m.base_url, m.api_key, m.model_id,
			       m.reasoning_effort, m.supports_vision, m.input_price_per_1m_usd, m.output_price_per_1m_usd,
			       m.notes, m.is_default, m.is_active, m.created_at, m.updated_at
			FROM ai_feature_models fm
			JOIN ai_models m ON m.id = fm.ai_model_id
			WHERE fm.feature_key = $1 AND m.is_active = TRUE
			LIMIT 1
		`, fk)); err == nil {
			return applySavedAIModel(eff, m, "feature_route")
		}
	}

	// 3. Default active saved model.
	if m, err := scanAIModelRow(s.pool.QueryRow(ctx, `
		SELECT id, name, provider, base_url, api_key, model_id,
		       reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
		       notes, is_default, is_active, created_at, updated_at
		FROM ai_models
		WHERE is_default = TRUE AND is_active = TRUE
		ORDER BY created_at ASC LIMIT 1
	`)); err == nil {
		return applySavedAIModel(eff, m, "default_model")
	}

	return fallback
}

func (s *Server) buildAIModelsOverview(ctx context.Context) (map[string]any, error) {
	eff := s.loadEffectiveAIConfig(ctx)
	rows, err := s.listAIModelRows(ctx)
	if err != nil {
		return nil, err
	}
	fmap := s.loadFeatureModelMap(ctx)

	activeByID := make(map[uuid.UUID]aiModelRow, len(rows))
	var defaultModel *aiModelRow
	for i := range rows {
		if rows[i].IsActive {
			activeByID[rows[i].ID] = rows[i]
			if rows[i].IsDefault && defaultModel == nil {
				defaultModel = &rows[i]
			}
		}
	}

	assignedByModel := make(map[uuid.UUID][]string)
	features := make([]aiFeatureModelDTO, 0, len(aiFeatureDefinitions))
	for _, fd := range aiFeatureDefinitions {
		var assignedID *uuid.UUID
		if uid, ok := fmap[fd.FeatureKey]; ok {
			if _, stillActive := activeByID[uid]; stillActive {
				idCopy := uid
				assignedID = &idCopy
				assignedByModel[uid] = append(assignedByModel[uid], fd.FeatureKey)
			}
		}
		dto := aiFeatureModelDTO{
			FeatureKey:            fd.FeatureKey,
			Label:                 fd.Label,
			Description:           fd.Description,
			RequiresVision:        fd.RequiresVision,
			SupportsBrandOverride: fd.SupportsBrandOverride,
			AssignedModelID:       assignedID,
			EffectiveModelID:      eff.Model,
			EffectiveModelName:    "Pengaturan Global",
			EffectiveProvider:     "sumopod",
			EffectiveVision:       true,
			Source:                "global_fallback",
		}
		if assignedID != nil {
			m := activeByID[*assignedID]
			dto.EffectiveModelID = m.ModelID
			dto.EffectiveModelName = m.Name
			dto.EffectiveProvider = normalizeAIProviderSlug(m.Provider)
			dto.EffectiveVision = m.SupportsVision
			dto.Source = "feature_route"
		} else if defaultModel != nil {
			dto.EffectiveModelID = defaultModel.ModelID
			dto.EffectiveModelName = defaultModel.Name
			dto.EffectiveProvider = normalizeAIProviderSlug(defaultModel.Provider)
			dto.EffectiveVision = defaultModel.SupportsVision
			dto.Source = "default_model"
		}
		features = append(features, dto)
	}

	models := make([]aiModelDTO, 0, len(rows))
	for _, m := range rows {
		assigned := assignedByModel[m.ID]
		if assigned == nil {
			assigned = []string{}
		}
		models = append(models, aiModelDTO{
			ID:                m.ID,
			Name:              m.Name,
			Provider:          normalizeAIProviderSlug(m.Provider),
			BaseURL:           m.BaseURL,
			UsesGlobalBaseURL: strings.TrimSpace(m.BaseURL) == "",
			HasCustomAPIKey:   strings.TrimSpace(m.APIKey) != "",
			UsesGlobalAPIKey:  strings.TrimSpace(m.APIKey) == "",
			APIKeyMasked:      maskSecretKey(m.APIKey),
			ModelID:           m.ModelID,
			ReasoningEffort:   m.ReasoningEffort,
			SupportsVision:    m.SupportsVision,
			InputPricePer1M:   m.InputPricePer1M,
			OutputPricePer1M:  m.OutputPricePer1M,
			Notes:             m.Notes,
			IsDefault:         m.IsDefault,
			IsActive:          m.IsActive,
			AssignedFeatures:  assigned,
			CreatedAt:         m.CreatedAt,
			UpdatedAt:         m.UpdatedAt,
		})
	}

	return map[string]any{
		"models":                models,
		"features":              features,
		"global_mode":           eff.Mode,
		"global_base_url":       eff.BaseURL,
		"global_model":          eff.Model,
		"global_api_key_set":    eff.APIKey != "",
		"global_api_key_masked": maskSecretKey(eff.APIKey),
	}, nil
}

func (s *Server) aiModelSummaryCounts(ctx context.Context) (savedCount int, defaultName string, customRoutes int) {
	if s.pool == nil {
		return 0, "", 0
	}
	s.ensureAIModelsTables(ctx)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM ai_models WHERE is_active = TRUE`).Scan(&savedCount)
	_ = s.pool.QueryRow(ctx, `SELECT name FROM ai_models WHERE is_default = TRUE AND is_active = TRUE LIMIT 1`).Scan(&defaultName)
	_ = s.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM ai_feature_models fm
		JOIN ai_models m ON m.id = fm.ai_model_id
		WHERE m.is_active = TRUE
	`).Scan(&customRoutes)
	return savedCount, defaultName, customRoutes
}

func (s *Server) handleListAIModels(w http.ResponseWriter, r *http.Request) {
	data, err := s.buildAIModelsOverview(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal memuat daftar model AI."})
		return
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleCreateAIModel(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	ctx := r.Context()
	s.ensureAIModelsTables(ctx)

	var req struct {
		Name             string  `json:"name"`
		Provider         string  `json:"provider"`
		BaseURL          string  `json:"base_url"`
		APIKey           string  `json:"api_key"`
		ModelID          string  `json:"model_id"`
		ReasoningEffort  string  `json:"reasoning_effort"`
		SupportsVision   *bool   `json:"supports_vision"`
		InputPricePer1M  float64 `json:"input_price_per_1m_usd"`
		OutputPricePer1M float64 `json:"output_price_per_1m_usd"`
		Notes            string  `json:"notes"`
		IsDefault        bool    `json:"is_default"`
		IsActive         *bool   `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format JSON tidak valid."})
		return
	}
	name := strings.TrimSpace(req.Name)
	modelID := strings.TrimSpace(req.ModelID)
	if name == "" || modelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama tampilan dan Model ID wajib diisi."})
		return
	}
	if req.InputPricePer1M < 0 || req.OutputPricePer1M < 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_pricing", "message": "Harga token tidak boleh negatif."})
		return
	}
	supportsVision := true
	if req.SupportsVision != nil {
		supportsVision = *req.SupportsVision
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	if req.IsDefault {
		isActive = true
	}

	provider := normalizeAIProviderSlug(req.Provider)
	baseURL := strings.TrimSpace(req.BaseURL)
	apiKey := strings.TrimSpace(req.APIKey)
	reasoning := normalizeOptionalReasoningEffort(req.ReasoningEffort)
	notes := strings.TrimSpace(req.Notes)
	id := uuid.New()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	var existingCount int
	_ = tx.QueryRow(ctx, `SELECT COUNT(*) FROM ai_models`).Scan(&existingCount)
	makeDefault := req.IsDefault || existingCount == 0
	if makeDefault {
		isActive = true
		_, _ = tx.Exec(ctx, `UPDATE ai_models SET is_default = FALSE, updated_at = NOW() WHERE is_default = TRUE`)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO ai_models (
			id, name, provider, base_url, api_key, model_id,
			reasoning_effort, supports_vision, input_price_per_1m_usd, output_price_per_1m_usd,
			notes, is_default, is_active, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NOW(),NOW())
	`, id, name, provider, baseURL, apiKey, modelID, reasoning, supportsVision, req.InputPricePer1M, req.OutputPricePer1M, notes, makeDefault, isActive); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal menyimpan model AI baru."})
		return
	}
	if makeDefault {
		b, _ := json.Marshal(modelID)
		_, _ = tx.Exec(ctx, `
			INSERT INTO app_settings (key, value, updated_by, updated_at)
			VALUES ('ai_model', $1, $2, NOW())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
		`, b, actor.UserID)
	}
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	s.audit(ctx, actor, "ai.model_created", "ai_model", id.String(), map[string]any{
		"name":            name,
		"provider":        provider,
		"model_id":        modelID,
		"supports_vision": supportsVision,
		"has_custom_key":  apiKey != "",
		"is_default":      makeDefault,
	})
	data, _ := s.buildAIModelsOverview(ctx)
	data["id"] = id
	writeJSON(w, http.StatusCreated, data)
}

func (s *Server) handleUpdateAIModel(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()
	cur, err := s.getAIModelByID(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Model AI tidak ditemukan."})
		return
	}

	var req struct {
		Name             *string  `json:"name"`
		Provider         *string  `json:"provider"`
		BaseURL          *string  `json:"base_url"`
		APIKey           *string  `json:"api_key"`
		ClearAPIKey      bool     `json:"clear_api_key"`
		ModelID          *string  `json:"model_id"`
		ReasoningEffort  *string  `json:"reasoning_effort"`
		SupportsVision   *bool    `json:"supports_vision"`
		InputPricePer1M  *float64 `json:"input_price_per_1m_usd"`
		OutputPricePer1M *float64 `json:"output_price_per_1m_usd"`
		Notes            *string  `json:"notes"`
		IsDefault        *bool    `json:"is_default"`
		IsActive         *bool    `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format JSON tidak valid."})
		return
	}

	if req.Name != nil {
		if v := strings.TrimSpace(*req.Name); v != "" {
			cur.Name = v
		}
	}
	if req.Provider != nil {
		cur.Provider = normalizeAIProviderSlug(*req.Provider)
	}
	if req.BaseURL != nil {
		cur.BaseURL = strings.TrimSpace(*req.BaseURL)
	}
	if req.ClearAPIKey {
		cur.APIKey = ""
	} else if req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "" {
		cur.APIKey = strings.TrimSpace(*req.APIKey)
	}
	if req.ModelID != nil {
		if v := strings.TrimSpace(*req.ModelID); v != "" {
			cur.ModelID = v
		}
	}
	if req.ReasoningEffort != nil {
		cur.ReasoningEffort = normalizeOptionalReasoningEffort(*req.ReasoningEffort)
	}
	if req.SupportsVision != nil {
		cur.SupportsVision = *req.SupportsVision
	}
	if req.InputPricePer1M != nil {
		if *req.InputPricePer1M < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_pricing", "message": "Harga token tidak boleh negatif."})
			return
		}
		cur.InputPricePer1M = *req.InputPricePer1M
	}
	if req.OutputPricePer1M != nil {
		if *req.OutputPricePer1M < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_pricing", "message": "Harga token tidak boleh negatif."})
			return
		}
		cur.OutputPricePer1M = *req.OutputPricePer1M
	}
	if req.Notes != nil {
		cur.Notes = strings.TrimSpace(*req.Notes)
	}
	if req.IsActive != nil {
		cur.IsActive = *req.IsActive
	}
	if req.IsDefault != nil && *req.IsDefault {
		cur.IsDefault = true
		cur.IsActive = true
	}
	if cur.IsDefault && !cur.IsActive {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":   "cannot_disable_default",
			"message": "Tidak bisa menonaktifkan model default. Jadikan model lain sebagai default terlebih dahulu.",
		})
		return
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	if cur.IsDefault {
		_, _ = tx.Exec(ctx, `UPDATE ai_models SET is_default = FALSE, updated_at = NOW() WHERE is_default = TRUE AND id <> $1`, id)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE ai_models
		SET name=$2, provider=$3, base_url=$4, api_key=$5, model_id=$6,
		    reasoning_effort=$7, supports_vision=$8, input_price_per_1m_usd=$9, output_price_per_1m_usd=$10,
		    notes=$11, is_default=$12, is_active=$13, updated_at=NOW()
		WHERE id=$1
	`, id, cur.Name, cur.Provider, cur.BaseURL, cur.APIKey, cur.ModelID,
		cur.ReasoningEffort, cur.SupportsVision, cur.InputPricePer1M, cur.OutputPricePer1M,
		cur.Notes, cur.IsDefault, cur.IsActive); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal memperbarui model AI."})
		return
	}
	if cur.IsDefault {
		b, _ := json.Marshal(cur.ModelID)
		_, _ = tx.Exec(ctx, `
			INSERT INTO app_settings (key, value, updated_by, updated_at)
			VALUES ('ai_model', $1, $2, NOW())
			ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
		`, b, actor.UserID)
	}
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	s.audit(ctx, actor, "ai.model_updated", "ai_model", id.String(), map[string]any{
		"name":            cur.Name,
		"provider":        cur.Provider,
		"model_id":        cur.ModelID,
		"supports_vision": cur.SupportsVision,
		"is_default":      cur.IsDefault,
		"is_active":       cur.IsActive,
		"api_key_cleared": req.ClearAPIKey,
		"api_key_updated": req.APIKey != nil && strings.TrimSpace(*req.APIKey) != "",
	})
	data, _ := s.buildAIModelsOverview(ctx)
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleSetDefaultAIModel(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()
	cur, err := s.getAIModelByID(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Model AI tidak ditemukan."})
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)
	_, _ = tx.Exec(ctx, `UPDATE ai_models SET is_default = FALSE, updated_at = NOW() WHERE is_default = TRUE`)
	_, _ = tx.Exec(ctx, `UPDATE ai_models SET is_default = TRUE, is_active = TRUE, updated_at = NOW() WHERE id = $1`, id)
	b, _ := json.Marshal(cur.ModelID)
	_, _ = tx.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_by, updated_at)
		VALUES ('ai_model', $1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
	`, b, actor.UserID)
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(ctx, actor, "ai.model_default_set", "ai_model", id.String(), map[string]any{
		"name":     cur.Name,
		"model_id": cur.ModelID,
	})
	data, _ := s.buildAIModelsOverview(ctx)
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleDeleteAIModel(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()
	cur, err := s.getAIModelByID(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Model AI tidak ditemukan."})
		return
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `DELETE FROM ai_models WHERE id = $1`, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal menghapus model AI."})
		return
	}
	if cur.IsDefault {
		var nextID uuid.UUID
		var nextModelID string
		if err := tx.QueryRow(ctx, `
			SELECT id, model_id FROM ai_models WHERE is_active = TRUE ORDER BY created_at ASC LIMIT 1
		`).Scan(&nextID, &nextModelID); err == nil {
			_, _ = tx.Exec(ctx, `UPDATE ai_models SET is_default = TRUE, updated_at = NOW() WHERE id = $1`, nextID)
			b, _ := json.Marshal(nextModelID)
			_, _ = tx.Exec(ctx, `
				INSERT INTO app_settings (key, value, updated_by, updated_at)
				VALUES ('ai_model', $1, $2, NOW())
				ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
			`, b, actor.UserID)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(ctx, actor, "ai.model_deleted", "ai_model", id.String(), map[string]any{
		"name":     cur.Name,
		"model_id": cur.ModelID,
	})
	data, _ := s.buildAIModelsOverview(ctx)
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleTestSavedAIModel(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()
	m, err := s.getAIModelByID(ctx, id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Model AI tidak ditemukan."})
		return
	}
	eff := s.loadEffectiveAIConfig(ctx)
	baseURL := eff.BaseURL
	if strings.TrimSpace(m.BaseURL) != "" {
		baseURL = strings.TrimSpace(m.BaseURL)
	}
	apiKey := eff.APIKey
	if strings.TrimSpace(m.APIKey) != "" {
		apiKey = strings.TrimSpace(m.APIKey)
	}
	if strings.TrimSpace(apiKey) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":      false,
			"error":   "api_key_missing",
			"message": "API Key untuk model ini belum diisi (dan API Key global juga kosong).",
		})
		return
	}

	res := ai.NewSumoPodProvider(baseURL, apiKey, m.ModelID).
		WithCustomPricing(m.InputPricePer1M, m.OutputPricePer1M).
		TestConnection(ctx)
	if res.OK {
		usedModel := res.ResolvedModel
		if usedModel == "" {
			usedModel = m.ModelID
		}
		s.recordAIUsage(ctx, aiUsageRecord{
			BrandID:       defaultBrandID,
			ModelID:       usedModel,
			PromptVersion: "model-test-v1",
			UsagePurpose:  "connection_test",
			UsageDetail:   "Tes koneksi model tersimpan: " + m.Name,
			Intent:        "connection_test",
			DraftReply:    res.Reply,
			TokensIn:      res.TokensIn,
			TokensOut:     res.TokensOut,
			CostIDR:       res.CostIDR,
			LatencyMS:     int(res.LatencyMS),
			Status:        "sent",
		})
	}
	s.audit(ctx, actor, "ai.model_tested", "ai_model", id.String(), map[string]any{
		"ok":          res.OK,
		"model_id":    m.ModelID,
		"latency_ms":  res.LatencyMS,
		"http_status": res.HTTPStatus,
	})
	status := http.StatusOK
	if !res.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, res)
}

func (s *Server) handleTestDraftAIModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		ExistingModelID  string  `json:"existing_model_id"`
		Name             string  `json:"name"`
		BaseURL          string  `json:"base_url"`
		APIKey           string  `json:"api_key"`
		ClearAPIKey      bool    `json:"clear_api_key"`
		ModelID          string  `json:"model_id"`
		InputPricePer1M  float64 `json:"input_price_per_1m_usd"`
		OutputPricePer1M float64 `json:"output_price_per_1m_usd"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_json", "message": "Format JSON tidak valid."})
		return
	}
	modelID := strings.TrimSpace(req.ModelID)
	if modelID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "model_id_missing", "message": "Model ID wajib diisi untuk tes koneksi."})
		return
	}

	eff := s.loadEffectiveAIConfig(ctx)
	baseURL := strings.TrimSpace(req.BaseURL)
	apiKey := strings.TrimSpace(req.APIKey)

	if strings.TrimSpace(req.ExistingModelID) != "" {
		if uid, err := uuid.Parse(strings.TrimSpace(req.ExistingModelID)); err == nil {
			if existing, gerr := s.getAIModelByID(ctx, uid); gerr == nil {
				if baseURL == "" {
					baseURL = strings.TrimSpace(existing.BaseURL)
				}
				if apiKey == "" && !req.ClearAPIKey {
					apiKey = strings.TrimSpace(existing.APIKey)
				}
			}
		}
	}
	if baseURL == "" {
		baseURL = eff.BaseURL
	}
	if apiKey == "" {
		apiKey = eff.APIKey
	}
	if apiKey == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":      false,
			"error":   "api_key_missing",
			"message": "API Key belum diisi (dan API Key global juga kosong).",
		})
		return
	}

	res := ai.NewSumoPodProvider(baseURL, apiKey, modelID).
		WithCustomPricing(req.InputPricePer1M, req.OutputPricePer1M).
		TestConnection(ctx)
	if res.OK {
		label := strings.TrimSpace(req.Name)
		if label == "" {
			label = modelID
		}
		usedModel := res.ResolvedModel
		if usedModel == "" {
			usedModel = modelID
		}
		s.recordAIUsage(ctx, aiUsageRecord{
			BrandID:       defaultBrandID,
			ModelID:       usedModel,
			PromptVersion: "model-draft-test-v1",
			UsagePurpose:  "connection_test",
			UsageDetail:   "Tes koneksi draf model: " + label,
			Intent:        "connection_test",
			DraftReply:    res.Reply,
			TokensIn:      res.TokensIn,
			TokensOut:     res.TokensOut,
			CostIDR:       res.CostIDR,
			LatencyMS:     int(res.LatencyMS),
			Status:        "sent",
		})
	}
	status := http.StatusOK
	if !res.OK {
		status = http.StatusBadGateway
	}
	writeJSON(w, status, res)
}

func (s *Server) handleUpdateFeatureModels(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	ctx := r.Context()
	s.ensureAIModelsTables(ctx)

	var req struct {
		FeatureKey string            `json:"feature_key"`
		AIModelID  string            `json:"ai_model_id"`
		Mappings   map[string]string `json:"mappings"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format JSON tidak valid."})
		return
	}
	updates := make(map[string]string)
	for k, v := range req.Mappings {
		updates[strings.TrimSpace(k)] = strings.TrimSpace(v)
	}
	if fk := strings.TrimSpace(req.FeatureKey); fk != "" {
		updates[fk] = strings.TrimSpace(req.AIModelID)
	}
	if len(updates) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Tidak ada pemetaan fitur yang dikirim."})
		return
	}

	// Validate all feature keys & target model IDs before writing.
	parsedTargets := make(map[string]*uuid.UUID, len(updates))
	for fk, rawID := range updates {
		if !isValidAIFeatureKey(fk) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_feature_key", "message": "Fitur AI tidak dikenal: " + fk})
			return
		}
		if rawID == "" || strings.EqualFold(rawID, "default") {
			parsedTargets[fk] = nil
			continue
		}
		uid, err := uuid.Parse(rawID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_model_id", "message": "ID model tidak valid untuk fitur " + fk})
			return
		}
		var active bool
		if err := s.pool.QueryRow(ctx, `SELECT is_active FROM ai_models WHERE id = $1`, uid).Scan(&active); err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "model_not_found", "message": "Model AI tidak ditemukan untuk fitur " + fk})
			return
		}
		if !active {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "model_inactive", "message": "Model AI sedang nonaktif; aktifkan dulu sebelum dipasang ke fitur."})
			return
		}
		idCopy := uid
		parsedTargets[fk] = &idCopy
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	auditMap := map[string]any{}
	for fk, uidPtr := range parsedTargets {
		if uidPtr == nil {
			_, _ = tx.Exec(ctx, `DELETE FROM ai_feature_models WHERE feature_key = $1`, fk)
			auditMap[fk] = "default"
		} else {
			_, _ = tx.Exec(ctx, `
				INSERT INTO ai_feature_models (feature_key, ai_model_id, updated_by, updated_at)
				VALUES ($1, $2, $3, NOW())
				ON CONFLICT (feature_key) DO UPDATE
				SET ai_model_id = EXCLUDED.ai_model_id,
				    updated_by = EXCLUDED.updated_by,
				    updated_at = NOW()
			`, fk, *uidPtr, actor.UserID)
			auditMap[fk] = uidPtr.String()
		}
	}
	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	s.audit(ctx, actor, "ai.feature_models_updated", "setting", "ai_feature_models", auditMap)
	data, _ := s.buildAIModelsOverview(ctx)
	writeJSON(w, http.StatusOK, data)
}
