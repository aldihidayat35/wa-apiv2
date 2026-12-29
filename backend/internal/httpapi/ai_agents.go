package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/ai"
)

var defaultAIAgentID = uuid.MustParse("00000000-0000-4000-8000-000000000101")

const maxKnowledgeUploadBytes = 10 * 1024 * 1024 // 10 MB

type aiAgentDTO struct {
	ID              uuid.UUID `json:"id"`
	Slug            string    `json:"slug"`
	Name            string    `json:"name"`
	BrandLabel      string    `json:"brand_label"`
	Description     string    `json:"description"`
	Personality     string    `json:"personality"`
	ModelOverride   string    `json:"model_override"`
	Temperature     float64   `json:"temperature"`
	MaxTokens       int       `json:"max_tokens"`
	IsDefault       bool      `json:"is_default"`
	IsActive        bool      `json:"is_active"`
	SkillsCount     int       `json:"skills_count"`
	KnowledgeCount  int       `json:"knowledge_count"`
	MemoriesCount   int       `json:"memories_count"`
	ExamplesCount   int       `json:"examples_count"`
	AssignedDevices []string  `json:"assigned_devices"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

func slugifyAgentName(name string) string {
	low := strings.ToLower(strings.TrimSpace(name))
	re := regexp.MustCompile(`[^a-z0-9]+`)
	s := strings.Trim(re.ReplaceAllString(low, "-"), "-")
	if s == "" {
		return "brand-" + uuid.NewString()[:6]
	}
	return s
}

func normalizeStringSlice(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool)
	for _, raw := range items {
		for _, part := range strings.Split(raw, ",") {
			t := strings.TrimSpace(part)
			if t == "" {
				continue
			}
			key := strings.ToLower(t)
			if !seen[key] {
				seen[key] = true
				out = append(out, t)
			}
		}
	}
	return out
}

func (s *Server) ensureDefaultAIAgent(ctx context.Context) (uuid.UUID, error) {
	eff := s.loadEffectiveAIConfig(ctx)
	defaultPersonality := strings.TrimSpace(eff.SystemPrompt)
	if defaultPersonality == "" {
		defaultPersonality = ai.DefaultGreetingSystemPrompt
	}

	_, err := s.pool.Exec(ctx, `
		INSERT INTO ai_agents (id, slug, name, brand_label, description, personality, model_override, temperature, max_tokens, is_default, is_active)
		VALUES ($1, 'akademik', 'Akademik', 'Brand A · Akademik', 'AI Agent utama untuk layanan jasa akademik (makalah, PPT, animasi, web).', $2, '', 0.2, 8192, TRUE, TRUE)
		ON CONFLICT (id) DO NOTHING
	`, defaultAIAgentID, defaultPersonality)
	if err != nil {
		return uuid.Nil, err
	}

	// Fill personality if seeded empty by SQL migration
	_, _ = s.pool.Exec(ctx, `UPDATE ai_agents SET personality = $2 WHERE id = $1 AND TRIM(personality) = ''`, defaultAIAgentID, defaultPersonality)

	// One-time bootstrap: seed Skill #1 "Sapaan Awal" if default agent has 0 skills
	var skillCount int
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_skills WHERE agent_id = $1`, defaultAIAgentID).Scan(&skillCount)
	if skillCount == 0 {
		qa, _ := json.Marshal([]map[string]string{
			{"user": "Assalamualaikum kak", "assistant": "Waalaikumsalam, Kak! Ada yang bisa kami bantu hari ini? Kami melayani pembuatan makalah, PPT, video animasi, sampai web."},
			{"user": "Halo kak permisi", "assistant": "Halo Kak, salam kenal! Boleh cerita kebutuhan layanan atau tenggat waktunya?"},
		})
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO ai_skills (id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active)
			VALUES ($1, $2, 'Sapaan Awal', 'sapaan', 'always', 100, $3, $4, $5, TRUE)
		`, uuid.New(), defaultAIAgentID, []string{"halo", "hai", "assalamualaikum", "permisi", "selamat pagi", "selamat siang", "selamat malam"},
			"Balas sapaan pelanggan secara hangat dan singkat (2-4 kalimat natural seperti admin manusia). Jawab Waalaikumsalam jika pelanggan mengucap salam, tanyakan kebutuhan layanan dan tenggat waktu secara ringan.",
			qa)
	}
	var unknownSkillExists bool
	_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ai_skills WHERE agent_id = $1 AND LOWER(name) = LOWER('Eskalasi Jawaban Tidak Diketahui'))`, defaultAIAgentID).Scan(&unknownSkillExists)
	if !unknownSkillExists {
		uqa := []byte("[]")
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO ai_skills (id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active)
			VALUES ($1, $2, 'Eskalasi Jawaban Tidak Diketahui', 'guardrail', 'always', 95, $3, $4, $5, TRUE)
		`, uuid.New(), defaultAIAgentID,
			[]string{"progres", "progress", "sudah sampai mana", "sudah jadi", "kapan jadi", "gimana tugas", "belum ada info"},
			"JIKA Anda tidak memiliki data/fakta yang pasti pada active_order_statuses, past_orders, history_messages, Knowledge Base, maupun Katalog — misalnya klien menanyakan progres pesanan lama dari sesi WhatsApp yang baru dihubungkan, menanyakan file/kesepakatan yang tidak ada di riwayat, atau bertanya hal teknis/kebijakan yang tidak Anda ketahui jawabannya:\n1. DILARANG mengarang jawaban, menebak status pengerjaan, atau menjawab kaku seperti \"belum ada pesanan tercatat di sistem kami\".\n2. WAJIB set needs_escalation=true, escalation_reason=\"unknown_info\", dan isi escalation_question dengan ringkasan hal yang perlu dicek tim/owner.\n3. WAJIB set draft_reply=\"\" (kosong) — JANGAN mengirim \"Baik, kami cek dulu ya Kak\" atau balasan tahanan apa pun ke klien. Sistem akan langsung meneruskan pertanyaan ini ke WA Owner secara senyap, dan setelah Owner me-reply pesan eskalasi tersebut, AI akan merapikan & mengirim jawabannya ke klien.\n4. PENGECUALIAN: Jika klien hanya menyapa, menanyakan layanan/harga katalog, menawar harga (tetap tolak sopan tanpa eskalasi), atau membuat order baru, tangani seperti biasa tanpa eskalasi.",
			uqa)
	}

	// One-time bootstrap: migrate published policy_versions into ai_knowledge_items if default agent has 0 KB items
	var kbCount int
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM ai_knowledge_items WHERE agent_id = $1`, defaultAIAgentID).Scan(&kbCount)
	if kbCount == 0 {
		if rows, qerr := s.pool.Query(ctx, `SELECT title, category, slug, content FROM policy_versions WHERE status='published' ORDER BY published_at DESC LIMIT 20`); qerr == nil {
			for rows.Next() {
				var title, cat, slug, content string
				if rows.Scan(&title, &cat, &slug, &content) == nil && strings.TrimSpace(content) != "" {
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO ai_knowledge_items (id, agent_id, title, category, tags, content, source_type, source_filename, is_active)
						VALUES ($1, $2, $3, $4, $5, $6, 'migrated', '', TRUE)
					`, uuid.New(), defaultAIAgentID, title, cat, []string{slug, cat}, content)
				}
			}
			rows.Close()
		}
	}

	var id uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE is_default = TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&id); err != nil {
		return defaultAIAgentID, nil
	}
	return id, nil
}

func (s *Server) getAIAgentByID(ctx context.Context, id uuid.UUID) (aiAgentDTO, error) {
	var a aiAgentDTO
	err := s.pool.QueryRow(ctx, `
		SELECT a.id, a.slug, a.name, a.brand_label, a.description, a.personality,
		       a.model_override, a.temperature, a.max_tokens, a.is_default, a.is_active,
		       (SELECT COUNT(*)::int FROM ai_skills sk WHERE sk.agent_id = a.id),
		       (SELECT COUNT(*)::int FROM ai_knowledge_items kb WHERE kb.agent_id = a.id),
		       (SELECT COUNT(*)::int FROM ai_agent_memories m WHERE m.agent_id = a.id),
		       (SELECT COUNT(*)::int FROM ai_training_examples ex WHERE ex.agent_id = a.id),
		       COALESCE((SELECT ARRAY_AGG(sa.device_id ORDER BY sa.device_id) FROM session_ai_agents sa WHERE sa.agent_id = a.id), '{}'::text[]),
		       a.created_at, a.updated_at
		FROM ai_agents a
		WHERE a.id = $1
	`, id).Scan(
		&a.ID, &a.Slug, &a.Name, &a.BrandLabel, &a.Description, &a.Personality,
		&a.ModelOverride, &a.Temperature, &a.MaxTokens, &a.IsDefault, &a.IsActive,
		&a.SkillsCount, &a.KnowledgeCount, &a.MemoriesCount, &a.ExamplesCount,
		&a.AssignedDevices, &a.CreatedAt, &a.UpdatedAt,
	)
	if a.AssignedDevices == nil {
		a.AssignedDevices = []string{}
	}
	return a, err
}

func (s *Server) resolveAgentForDevice(ctx context.Context, deviceID string) (aiAgentDTO, error) {
	defID, err := s.ensureDefaultAIAgent(ctx)
	if err != nil {
		return aiAgentDTO{}, err
	}
	dev := strings.TrimSpace(deviceID)
	if dev != "" {
		var assignedID uuid.UUID
		if qerr := s.pool.QueryRow(ctx, `SELECT agent_id FROM session_ai_agents WHERE device_id = $1 LIMIT 1`, dev).Scan(&assignedID); qerr == nil {
			if agent, aerr := s.getAIAgentByID(ctx, assignedID); aerr == nil && agent.IsActive {
				return agent, nil
			}
		}
	}
	return s.getAIAgentByID(ctx, defID)
}

// --- AI Agent Manager Endpoints ---

func (s *Server) handleListAIAgents(w http.ResponseWriter, r *http.Request) {
	_, _ = s.ensureDefaultAIAgent(r.Context())
	rows, err := s.pool.Query(r.Context(), `
		SELECT a.id, a.slug, a.name, a.brand_label, a.description, a.personality,
		       a.model_override, a.temperature, a.max_tokens, a.is_default, a.is_active,
		       (SELECT COUNT(*)::int FROM ai_skills sk WHERE sk.agent_id = a.id),
		       (SELECT COUNT(*)::int FROM ai_knowledge_items kb WHERE kb.agent_id = a.id),
		       (SELECT COUNT(*)::int FROM ai_agent_memories m WHERE m.agent_id = a.id),
		       (SELECT COUNT(*)::int FROM ai_training_examples ex WHERE ex.agent_id = a.id),
		       COALESCE((SELECT ARRAY_AGG(sa.device_id ORDER BY sa.device_id) FROM session_ai_agents sa WHERE sa.agent_id = a.id), '{}'::text[]),
		       a.created_at, a.updated_at
		FROM ai_agents a
		ORDER BY a.is_default DESC, LOWER(a.name) ASC
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	defer rows.Close()
	out := make([]aiAgentDTO, 0)
	for rows.Next() {
		var a aiAgentDTO
		if rows.Scan(
			&a.ID, &a.Slug, &a.Name, &a.BrandLabel, &a.Description, &a.Personality,
			&a.ModelOverride, &a.Temperature, &a.MaxTokens, &a.IsDefault, &a.IsActive,
			&a.SkillsCount, &a.KnowledgeCount, &a.MemoriesCount, &a.ExamplesCount,
			&a.AssignedDevices, &a.CreatedAt, &a.UpdatedAt,
		) == nil {
			if a.AssignedDevices == nil {
				a.AssignedDevices = []string{}
			}
			out = append(out, a)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateAIAgent(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name          string   `json:"name"`
		BrandLabel    string   `json:"brand_label"`
		Description   string   `json:"description"`
		Personality   string   `json:"personality"`
		ModelOverride string   `json:"model_override"`
		Temperature   *float64 `json:"temperature"`
		MaxTokens     *int     `json:"max_tokens"`
		IsActive      *bool    `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama Brand AI Agent wajib diisi"})
		return
	}
	name := strings.TrimSpace(req.Name)
	slug := slugifyAgentName(name)
	var exists bool
	_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM ai_agents WHERE slug = $1) OR EXISTS(SELECT 1 FROM brands WHERE slug = $1)`, slug).Scan(&exists)
	if exists {
		slug = slug + "-" + uuid.NewString()[:4]
	}
	label := strings.TrimSpace(req.BrandLabel)
	if label == "" {
		label = name
	}
	personality := strings.TrimSpace(req.Personality)
	if personality == "" {
		personality = ai.DefaultGreetingSystemPrompt
	}
	temp := 0.2
	if req.Temperature != nil && *req.Temperature > 0 && *req.Temperature <= 1.5 {
		temp = *req.Temperature
	}
	maxTok := 1024
	if req.MaxTokens != nil && *req.MaxTokens >= 256 && *req.MaxTokens <= 4096 {
		maxTok = *req.MaxTokens
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	id := uuid.New()
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())
	// Sync brand record so every agent created here automatically becomes a full Brand (Modul 01/05).
	_, err = tx.Exec(r.Context(), `
		INSERT INTO brands (id, slug, name, tagline, color_token, is_default, is_active)
		VALUES ($1,$2,$3,$4,'lilac',FALSE,$5)
		ON CONFLICT (id) DO NOTHING
	`, id, slug, name, strings.TrimSpace(req.Description), active)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	_, err = tx.Exec(r.Context(), `
		INSERT INTO ai_agents (id, brand_id, slug, name, brand_label, description, personality, model_override, temperature, max_tokens, is_default, is_active)
		VALUES ($1,$1,$2,$3,$4,$5,$6,$7,$8,$9,FALSE,$10)
	`, id, slug, name, label, strings.TrimSpace(req.Description), personality, strings.TrimSpace(req.ModelOverride), temp, maxTok, active)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	dto, _ := s.getAIAgentByID(r.Context(), id)
	writeJSON(w, http.StatusCreated, dto)
}

func (s *Server) handleUpdateAIAgent(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	cur, err := s.getAIAgentByID(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Brand AI Agent tidak ditemukan"})
		return
	}
	var req struct {
		Name          *string  `json:"name"`
		BrandLabel    *string  `json:"brand_label"`
		Description   *string  `json:"description"`
		Personality   *string  `json:"personality"`
		ModelOverride *string  `json:"model_override"`
		Temperature   *float64 `json:"temperature"`
		MaxTokens     *int     `json:"max_tokens"`
		IsActive      *bool    `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		cur.Name = strings.TrimSpace(*req.Name)
	}
	if req.BrandLabel != nil {
		cur.BrandLabel = strings.TrimSpace(*req.BrandLabel)
	}
	if req.Description != nil {
		cur.Description = strings.TrimSpace(*req.Description)
	}
	if req.Personality != nil {
		cur.Personality = strings.TrimSpace(*req.Personality)
	}
	if req.ModelOverride != nil {
		cur.ModelOverride = strings.TrimSpace(*req.ModelOverride)
	}
	if req.Temperature != nil && *req.Temperature > 0 && *req.Temperature <= 1.5 {
		cur.Temperature = *req.Temperature
	}
	if req.MaxTokens != nil && *req.MaxTokens >= 256 && *req.MaxTokens <= 4096 {
		cur.MaxTokens = *req.MaxTokens
	}
	if req.IsActive != nil {
		cur.IsActive = *req.IsActive
	}
	_, err = s.pool.Exec(r.Context(), `
		UPDATE ai_agents
		SET name=$2, brand_label=$3, description=$4, personality=$5, model_override=$6,
		    temperature=$7, max_tokens=$8, is_active=$9, updated_at=NOW()
		WHERE id=$1
	`, id, cur.Name, cur.BrandLabel, cur.Description, cur.Personality, cur.ModelOverride, cur.Temperature, cur.MaxTokens, cur.IsActive)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	dto, _ := s.getAIAgentByID(r.Context(), id)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteAIAgent(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var isDefault bool
	if err := s.pool.QueryRow(r.Context(), `SELECT is_default FROM ai_agents WHERE id=$1`, id).Scan(&isDefault); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if isDefault {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot_delete_default", "message": "Brand AI Agent bawaan (Akademik) tidak dapat dihapus"})
		return
	}
	defID, _ := s.ensureDefaultAIAgent(r.Context())
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())
	_, _ = tx.Exec(r.Context(), `UPDATE session_ai_agents SET agent_id=$2, updated_at=NOW() WHERE agent_id=$1`, id, defID)
	_, _ = tx.Exec(r.Context(), `DELETE FROM ai_agents WHERE id=$1`, id)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "reassigned_to": defID})
}

func (s *Server) handleAssignSessionAIAgent(w http.ResponseWriter, r *http.Request) {
	deviceID, err := url.PathUnescape(chi.URLParam(r, "device_id"))
	if err != nil || strings.TrimSpace(deviceID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_device_id"})
		return
	}
	deviceID = strings.TrimSpace(deviceID)
	var req struct {
		AgentID string `json:"agent_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	var aid uuid.UUID
	if strings.TrimSpace(req.AgentID) == "" {
		aid, err = s.ensureDefaultAIAgent(r.Context())
	} else {
		aid, err = uuid.Parse(strings.TrimSpace(req.AgentID))
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_agent_id"})
		return
	}
	var aname string
	if err := s.pool.QueryRow(r.Context(), `SELECT name FROM ai_agents WHERE id=$1`, aid).Scan(&aname); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "agent_not_found", "message": "Brand AI Agent tidak ditemukan"})
		return
	}
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO session_ai_agents (device_id, agent_id, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (device_id) DO UPDATE SET agent_id = EXCLUDED.agent_id, updated_at = NOW()
	`, deviceID, aid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	// Keep brand_devices synced to the agent's brand_id.
	var bid uuid.UUID
	if qerr := s.pool.QueryRow(r.Context(), `SELECT COALESCE(brand_id, id) FROM ai_agents WHERE id=$1`, aid).Scan(&bid); qerr == nil {
		_, _ = s.pool.Exec(r.Context(), `
			INSERT INTO brand_devices (device_id, brand_id, updated_at)
			VALUES ($1, $2, NOW())
			ON CONFLICT (device_id) DO UPDATE SET brand_id = EXCLUDED.brand_id, updated_at = NOW()
		`, deviceID, bid)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_id":     deviceID,
		"ai_agent_id":   aid,
		"ai_agent_name": aname,
	})
}

// --- Skills CRUD ---

type aiSkillDTO struct {
	ID              uuid.UUID       `json:"id"`
	AgentID         uuid.UUID       `json:"agent_id"`
	Name            string          `json:"name"`
	Category        string          `json:"category"`
	ActivationMode  string          `json:"activation_mode"`
	Priority        int             `json:"priority"`
	TriggerKeywords []string        `json:"trigger_keywords"`
	Instructions    string          `json:"instructions"`
	SampleQA        json.RawMessage `json:"sample_qa"`
	IsActive        bool            `json:"is_active"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

func (s *Server) handleListAgentSkills(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active, created_at, updated_at
		FROM ai_skills WHERE agent_id = $1
		ORDER BY (activation_mode = 'always') DESC, priority DESC, LOWER(name) ASC
	`, agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]aiSkillDTO, 0)
	for rows.Next() {
		var sk aiSkillDTO
		if rows.Scan(&sk.ID, &sk.AgentID, &sk.Name, &sk.Category, &sk.ActivationMode, &sk.Priority, &sk.TriggerKeywords, &sk.Instructions, &sk.SampleQA, &sk.IsActive, &sk.CreatedAt, &sk.UpdatedAt) == nil {
			if sk.TriggerKeywords == nil {
				sk.TriggerKeywords = []string{}
			}
			if len(sk.SampleQA) == 0 {
				sk.SampleQA = json.RawMessage(`[]`)
			}
			out = append(out, sk)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateAgentSkill(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Name            string          `json:"name"`
		Category        string          `json:"category"`
		ActivationMode  string          `json:"activation_mode"`
		Priority        *int            `json:"priority"`
		TriggerKeywords []string        `json:"trigger_keywords"`
		Instructions    string          `json:"instructions"`
		SampleQA        json.RawMessage `json:"sample_qa"`
		IsActive        *bool           `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Instructions) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama dan instruksi skill wajib diisi"})
		return
	}
	mode := "triggered"
	if req.ActivationMode == "always" {
		mode = "always"
	}
	cat := strings.TrimSpace(req.Category)
	if cat == "" {
		cat = "umum"
	}
	prio := 50
	if req.Priority != nil {
		prio = *req.Priority
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	qa := req.SampleQA
	if len(qa) == 0 {
		qa = json.RawMessage(`[]`)
	}
	id := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO ai_skills (id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, id, agentID, strings.TrimSpace(req.Name), cat, mode, prio, normalizeStringSlice(req.TriggerKeywords), strings.TrimSpace(req.Instructions), qa, active)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "created"})
}

func (s *Server) handleUpdateAgentSkill(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	skillID, err := uuid.Parse(chi.URLParam(r, "skill_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_skill_id"})
		return
	}
	var req struct {
		Name            string          `json:"name"`
		Category        string          `json:"category"`
		ActivationMode  string          `json:"activation_mode"`
		Priority        *int            `json:"priority"`
		TriggerKeywords []string        `json:"trigger_keywords"`
		Instructions    string          `json:"instructions"`
		SampleQA        json.RawMessage `json:"sample_qa"`
		IsActive        *bool           `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.Instructions) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama dan instruksi skill wajib diisi"})
		return
	}
	mode := "triggered"
	if req.ActivationMode == "always" {
		mode = "always"
	}
	cat := strings.TrimSpace(req.Category)
	if cat == "" {
		cat = "umum"
	}
	prio := 50
	if req.Priority != nil {
		prio = *req.Priority
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	qa := req.SampleQA
	if len(qa) == 0 {
		qa = json.RawMessage(`[]`)
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE ai_skills
		SET name=$3, category=$4, activation_mode=$5, priority=$6, trigger_keywords=$7,
		    instructions=$8, sample_qa=$9, is_active=$10, updated_at=NOW()
		WHERE id=$1 AND agent_id=$2
	`, skillID, agentID, strings.TrimSpace(req.Name), cat, mode, prio, normalizeStringSlice(req.TriggerKeywords), strings.TrimSpace(req.Instructions), qa, active)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": skillID, "status": "updated"})
}

func (s *Server) handlePatchAgentSkillStatus(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	skillID, err := uuid.Parse(chi.URLParam(r, "skill_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_skill_id"})
		return
	}
	var req struct {
		IsActive flexBool `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || !req.IsActive.set {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE ai_skills SET is_active=$3, updated_at=NOW() WHERE id=$1 AND agent_id=$2`, skillID, agentID, req.IsActive.val)
	if err != nil || tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": skillID, "is_active": req.IsActive.val})
}

func (s *Server) handleDeleteAgentSkill(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	skillID, err := uuid.Parse(chi.URLParam(r, "skill_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_skill_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM ai_skills WHERE id=$1 AND agent_id=$2`, skillID, agentID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// --- Knowledge Base CRUD & Document Upload ---

type aiKnowledgeDTO struct {
	ID             uuid.UUID `json:"id"`
	AgentID        uuid.UUID `json:"agent_id"`
	Title          string    `json:"title"`
	Category       string    `json:"category"`
	Tags           []string  `json:"tags"`
	Content        string    `json:"content"`
	SourceType     string    `json:"source_type"`
	SourceFilename string    `json:"source_filename"`
	IsActive       bool      `json:"is_active"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

func (s *Server) handleListAgentKnowledge(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	cat := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("category")))
	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	args := []any{agentID}
	where := []string{"agent_id = $1"}
	if cat != "" && cat != "all" {
		args = append(args, cat)
		where = append(where, fmt.Sprintf("LOWER(category) = $%d", len(args)))
	}
	if q != "" {
		args = append(args, "%"+q+"%")
		idx := len(args)
		where = append(where, fmt.Sprintf("(LOWER(title) LIKE $%d OR LOWER(content) LIKE $%d OR LOWER(array_to_string(tags, ' ')) LIKE $%d)", idx, idx, idx))
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, agent_id, title, category, tags, content, source_type, source_filename, is_active, created_at, updated_at
		FROM ai_knowledge_items
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY updated_at DESC LIMIT 300
	`, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]aiKnowledgeDTO, 0)
	for rows.Next() {
		var it aiKnowledgeDTO
		if rows.Scan(&it.ID, &it.AgentID, &it.Title, &it.Category, &it.Tags, &it.Content, &it.SourceType, &it.SourceFilename, &it.IsActive, &it.CreatedAt, &it.UpdatedAt) == nil {
			if it.Tags == nil {
				it.Tags = []string{}
			}
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateAgentKnowledge(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Title    string   `json:"title"`
		Category string   `json:"category"`
		Tags     []string `json:"tags"`
		Content  string   `json:"content"`
		IsActive *bool    `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Judul dan isi data pengetahuan wajib diisi"})
		return
	}
	cat := strings.TrimSpace(req.Category)
	if cat == "" {
		cat = "faq"
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	id := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO ai_knowledge_items (id, agent_id, title, category, tags, content, source_type, source_filename, is_active)
		VALUES ($1,$2,$3,$4,$5,$6,'manual','', $7)
	`, id, agentID, strings.TrimSpace(req.Title), cat, normalizeStringSlice(req.Tags), strings.TrimSpace(req.Content), active)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "created"})
}

func (s *Server) handleUpdateAgentKnowledge(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	itemID, err := uuid.Parse(chi.URLParam(r, "item_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_item_id"})
		return
	}
	var req struct {
		Title    string   `json:"title"`
		Category string   `json:"category"`
		Tags     []string `json:"tags"`
		Content  string   `json:"content"`
		IsActive *bool    `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Title) == "" || strings.TrimSpace(req.Content) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	cat := strings.TrimSpace(req.Category)
	if cat == "" {
		cat = "faq"
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE ai_knowledge_items
		SET title=$3, category=$4, tags=$5, content=$6, is_active=$7, updated_at=NOW()
		WHERE id=$1 AND agent_id=$2
	`, itemID, agentID, strings.TrimSpace(req.Title), cat, normalizeStringSlice(req.Tags), strings.TrimSpace(req.Content), active)
	if err != nil || tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": itemID, "status": "updated"})
}

func (s *Server) handleDeleteAgentKnowledge(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	itemID, err := uuid.Parse(chi.URLParam(r, "item_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_item_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM ai_knowledge_items WHERE id=$1 AND agent_id=$2`, itemID, agentID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

func extractDocxText(raw []byte) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("file DOCX tidak valid: %w", err)
	}
	var docFile *zip.File
	for _, f := range zr.File {
		if f.Name == "word/document.xml" {
			docFile = f
			break
		}
	}
	if docFile == nil {
		return "", errors.New("word/document.xml tidak ditemukan di file DOCX")
	}
	rc, err := docFile.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()
	xmlBytes, err := io.ReadAll(io.LimitReader(rc, 5<<20))
	if err != nil {
		return "", err
	}
	dec := xml.NewDecoder(bytes.NewReader(xmlBytes))
	var b strings.Builder
	for {
		tok, derr := dec.Token()
		if errors.Is(derr, io.EOF) {
			break
		}
		if derr != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "p" || t.Name.Local == "tr" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
			} else if t.Name.Local == "tab" {
				b.WriteString("\t")
			}
		case xml.CharData:
			b.Write(t)
		}
	}
	return strings.TrimSpace(b.String()), nil
}

func extractPDFText(ctx context.Context, raw []byte) (string, error) {
	pdftotext, err := exec.LookPath("pdftotext")
	if err != nil || pdftotext == "" {
		return "", errors.New("utilitas pdftotext belum tersedia di server untuk ekstraksi PDF")
	}
	tmpDir, err := os.MkdirTemp("", "ping-kbpdf-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)
	inPath := filepath.Join(tmpDir, "doc.pdf")
	outPath := filepath.Join(tmpDir, "doc.txt")
	if err := os.WriteFile(inPath, raw, 0o600); err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := exec.CommandContext(cctx, pdftotext, "-layout", inPath, outPath).Run(); err != nil {
		return "", fmt.Errorf("gagal mengekstrak teks PDF: %w", err)
	}
	txt, err := os.ReadFile(outPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(txt)), nil
}

func extractKnowledgeText(ctx context.Context, raw []byte, filename string) (string, error) {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".txt", ".md":
		return strings.TrimSpace(string(raw)), nil
	case ".csv":
		r := csv.NewReader(bytes.NewReader(raw))
		r.FieldsPerRecord = -1
		rows, err := r.ReadAll()
		if err != nil {
			return strings.TrimSpace(string(raw)), nil
		}
		var b strings.Builder
		var headers []string
		for i, row := range rows {
			if i == 0 {
				headers = row
				continue
			}
			parts := make([]string, 0, len(row))
			for j, val := range row {
				v := strings.TrimSpace(val)
				if v == "" {
					continue
				}
				if j < len(headers) && strings.TrimSpace(headers[j]) != "" {
					parts = append(parts, strings.TrimSpace(headers[j])+": "+v)
				} else {
					parts = append(parts, v)
				}
			}
			if len(parts) > 0 {
				b.WriteString(strings.Join(parts, " | ") + "\n")
			}
		}
		return strings.TrimSpace(b.String()), nil
	case ".json":
		var parsed any
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return strings.TrimSpace(string(raw)), nil
		}
		pretty, _ := json.MarshalIndent(parsed, "", "  ")
		return strings.TrimSpace(string(pretty)), nil
	case ".docx":
		return extractDocxText(raw)
	case ".pdf":
		return extractPDFText(ctx, raw)
	default:
		return "", fmt.Errorf("format file %q belum didukung (gunakan .txt, .md, .csv, .json, .docx, atau .pdf)", ext)
	}
}

func chunkKnowledgeText(text string, maxRunes int) []string {
	clean := strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if clean == "" {
		return nil
	}
	if utf8.RuneCountInString(clean) <= maxRunes {
		return []string{clean}
	}
	paras := strings.Split(clean, "\n\n")
	chunks := make([]string, 0)
	var cur strings.Builder
	flush := func() {
		s := strings.TrimSpace(cur.String())
		if s != "" {
			chunks = append(chunks, s)
		}
		cur.Reset()
	}
	for _, p := range paras {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if cur.Len() > 0 && utf8.RuneCountInString(cur.String())+utf8.RuneCountInString(p)+2 > maxRunes {
			flush()
		}
		if utf8.RuneCountInString(p) > maxRunes {
			runes := []rune(p)
			for len(runes) > 0 {
				n := maxRunes
				if len(runes) < n {
					n = len(runes)
				}
				flush()
				chunks = append(chunks, strings.TrimSpace(string(runes[:n])))
				runes = runes[n:]
			}
			continue
		}
		if cur.Len() > 0 {
			cur.WriteString("\n\n")
		}
		cur.WriteString(p)
	}
	flush()
	return chunks
}

func (s *Server) handleUploadAgentKnowledge(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	if err := r.ParseMultipartForm(maxKnowledgeUploadBytes + (1 << 20)); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file_too_large", "message": "Ukuran file maksimal 10 MB"})
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_file", "message": "Pilih file dokumen terlebih dahulu"})
		return
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxKnowledgeUploadBytes+1))
	if err != nil || len(raw) > maxKnowledgeUploadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "file_too_large", "message": "Ukuran file maksimal 10 MB"})
		return
	}

	text, err := extractKnowledgeText(r.Context(), raw, hdr.Filename)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "extract_failed", "message": err.Error()})
		return
	}
	chunks := chunkKnowledgeText(text, 1200)
	if len(chunks) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_document", "message": "Tidak ada teks terbaca di dalam dokumen"})
		return
	}
	cat := strings.TrimSpace(r.FormValue("category"))
	if cat == "" {
		cat = "dokumen"
	}
	tags := normalizeStringSlice([]string{r.FormValue("tags"), strings.TrimPrefix(strings.ToLower(filepath.Ext(hdr.Filename)), ".")})
	baseTitle := strings.TrimSpace(r.FormValue("title"))
	if baseTitle == "" {
		baseTitle = strings.TrimSuffix(filepath.Base(hdr.Filename), filepath.Ext(hdr.Filename))
	}

	created := 0
	for i, ch := range chunks {
		title := baseTitle
		if len(chunks) > 1 {
			title = fmt.Sprintf("%s (Bagian %d/%d)", baseTitle, i+1, len(chunks))
		}
		_, ierr := s.pool.Exec(r.Context(), `
			INSERT INTO ai_knowledge_items (id, agent_id, title, category, tags, content, source_type, source_filename, is_active)
			VALUES ($1,$2,$3,$4,$5,$6,'file',$7,TRUE)
		`, uuid.New(), agentID, title, cat, tags, ch, sanitizeDownloadFilename(hdr.Filename, "dokumen.txt"))
		if ierr == nil {
			created++
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"status":          "uploaded",
		"filename":        hdr.Filename,
		"chunks_created":  created,
		"total_extracted": len(text),
	})
}

// --- Customer Memory CRUD ---

type aiMemoryDTO struct {
	ID            uuid.UUID `json:"id"`
	AgentID       uuid.UUID `json:"agent_id"`
	CustomerWAJID string    `json:"customer_wa_jid"`
	CustomerName  string    `json:"customer_name"`
	MemoryKey     string    `json:"memory_key"`
	MemoryValue   string    `json:"memory_value"`
	Source        string    `json:"source"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (s *Server) handleListAgentMemories(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	waJID := strings.TrimSpace(r.URL.Query().Get("wa_jid"))
	args := []any{agentID}
	where := []string{"agent_id = $1"}
	if waJID != "" {
		args = append(args, waJID)
		where = append(where, fmt.Sprintf("customer_wa_jid = $%d", len(args)))
	}
	if q != "" {
		args = append(args, "%"+q+"%")
		idx := len(args)
		where = append(where, fmt.Sprintf("(LOWER(customer_name) LIKE $%d OR LOWER(customer_wa_jid) LIKE $%d OR LOWER(memory_key) LIKE $%d OR LOWER(memory_value) LIKE $%d)", idx, idx, idx, idx))
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, agent_id, customer_wa_jid, customer_name, memory_key, memory_value, source, updated_at
		FROM ai_agent_memories
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY updated_at DESC LIMIT 200
	`, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]aiMemoryDTO, 0)
	for rows.Next() {
		var m aiMemoryDTO
		if rows.Scan(&m.ID, &m.AgentID, &m.CustomerWAJID, &m.CustomerName, &m.MemoryKey, &m.MemoryValue, &m.Source, &m.UpdatedAt) == nil {
			out = append(out, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleUpsertAgentMemory(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		CustomerWAJID string `json:"customer_wa_jid"`
		CustomerName  string `json:"customer_name"`
		MemoryKey     string `json:"memory_key"`
		MemoryValue   string `json:"memory_value"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.CustomerWAJID) == "" || strings.TrimSpace(req.MemoryKey) == "" || strings.TrimSpace(req.MemoryValue) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nomor/JID pelanggan, key, dan nilai memori wajib diisi"})
		return
	}
	key, ok := isSafeMemoryKey(req.MemoryKey)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "forbidden_memory_key", "message": "Key memori tidak boleh berisi data pembayaran, saldo, harga, atau status pesanan"})
		return
	}
	id := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO ai_agent_memories (id, agent_id, customer_wa_jid, customer_name, memory_key, memory_value, source, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'manual',NOW())
		ON CONFLICT (agent_id, customer_wa_jid, memory_key) DO UPDATE SET
			customer_name = EXCLUDED.customer_name,
			memory_value = EXCLUDED.memory_value,
			source = 'manual',
			updated_at = NOW()
	`, id, agentID, strings.TrimSpace(req.CustomerWAJID), strings.TrimSpace(req.CustomerName), key, strings.TrimSpace(req.MemoryValue))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "saved", "memory_key": key})
}

func (s *Server) handleDeleteAgentMemory(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	memID, err := uuid.Parse(chi.URLParam(r, "mem_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_mem_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM ai_agent_memories WHERE id=$1 AND agent_id=$2`, memID, agentID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// --- Training Examples (Hasil Pelatihan) ---

type aiExampleDTO struct {
	ID          uuid.UUID  `json:"id"`
	AgentID     uuid.UUID  `json:"agent_id"`
	SkillID     *uuid.UUID `json:"skill_id"`
	UserMessage string     `json:"user_message"`
	IdealReply  string     `json:"ideal_reply"`
	Notes       string     `json:"notes"`
	Source      string     `json:"source"`
	IsActive    bool       `json:"is_active"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

func (s *Server) handleListAgentExamples(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active, created_at, updated_at
		FROM ai_training_examples WHERE agent_id = $1
		ORDER BY updated_at DESC LIMIT 200
	`, agentID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]aiExampleDTO, 0)
	for rows.Next() {
		var ex aiExampleDTO
		if rows.Scan(&ex.ID, &ex.AgentID, &ex.SkillID, &ex.UserMessage, &ex.IdealReply, &ex.Notes, &ex.Source, &ex.IsActive, &ex.CreatedAt, &ex.UpdatedAt) == nil {
			out = append(out, ex)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateAgentExample(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		SkillID     *uuid.UUID `json:"skill_id"`
		UserMessage string     `json:"user_message"`
		IdealReply  string     `json:"ideal_reply"`
		Notes       string     `json:"notes"`
		Source      string     `json:"source"`
		IsActive    *bool      `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.UserMessage) == "" || strings.TrimSpace(req.IdealReply) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Pertanyaan pelanggan dan jawaban ideal wajib diisi"})
		return
	}
	src := strings.TrimSpace(req.Source)
	if src == "" {
		src = "simulator"
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	id := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO ai_training_examples (id, agent_id, skill_id, user_message, ideal_reply, notes, source, is_active)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`, id, agentID, req.SkillID, strings.TrimSpace(req.UserMessage), strings.TrimSpace(req.IdealReply), strings.TrimSpace(req.Notes), src, active)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "created"})
}

func (s *Server) handleUpdateAgentExample(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	exID, err := uuid.Parse(chi.URLParam(r, "ex_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_ex_id"})
		return
	}
	var req struct {
		SkillID     *uuid.UUID `json:"skill_id"`
		UserMessage string     `json:"user_message"`
		IdealReply  string     `json:"ideal_reply"`
		Notes       string     `json:"notes"`
		IsActive    *bool      `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.UserMessage) == "" || strings.TrimSpace(req.IdealReply) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	tag, err := s.pool.Exec(r.Context(), `
		UPDATE ai_training_examples
		SET skill_id=$3, user_message=$4, ideal_reply=$5, notes=$6, is_active=$7, updated_at=NOW()
		WHERE id=$1 AND agent_id=$2
	`, exID, agentID, req.SkillID, strings.TrimSpace(req.UserMessage), strings.TrimSpace(req.IdealReply), strings.TrimSpace(req.Notes), active)
	if err != nil || tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": exID, "status": "updated"})
}

func (s *Server) handleDeleteAgentExample(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	exID, err := uuid.Parse(chi.URLParam(r, "ex_id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_ex_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM ai_training_examples WHERE id=$1 AND agent_id=$2`, exID, agentID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// --- Per-Agent Export & Import JSON Backup ---

func (s *Server) handleExportAIAgent(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	agent, err := s.getAIAgentByID(r.Context(), agentID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	skills := make([]map[string]any, 0)
	if rows, err := s.pool.Query(r.Context(), `
		SELECT name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active
		FROM ai_skills WHERE agent_id=$1 ORDER BY priority DESC, LOWER(name)
	`, agentID); err == nil {
		for rows.Next() {
			var name, cat, mode, instr string
			var prio int
			var kws []string
			var qa json.RawMessage
			var active bool
			if rows.Scan(&name, &cat, &mode, &prio, &kws, &instr, &qa, &active) == nil {
				skills = append(skills, map[string]any{
					"name": name, "category": cat, "activation_mode": mode, "priority": prio,
					"trigger_keywords": kws, "instructions": instr, "sample_qa": qa, "is_active": active,
				})
			}
		}
		rows.Close()
	}
	knowledge := make([]map[string]any, 0)
	if rows, err := s.pool.Query(r.Context(), `
		SELECT title, category, tags, content, source_type, source_filename, is_active
		FROM ai_knowledge_items WHERE agent_id=$1 ORDER BY LOWER(title)
	`, agentID); err == nil {
		for rows.Next() {
			var title, cat, content, srcType, srcFn string
			var tags []string
			var active bool
			if rows.Scan(&title, &cat, &tags, &content, &srcType, &srcFn, &active) == nil {
				knowledge = append(knowledge, map[string]any{
					"title": title, "category": cat, "tags": tags, "content": content,
					"source_type": srcType, "source_filename": srcFn, "is_active": active,
				})
			}
		}
		rows.Close()
	}
	examples := make([]map[string]any, 0)
	if rows, err := s.pool.Query(r.Context(), `
		SELECT user_message, ideal_reply, notes, source, is_active
		FROM ai_training_examples WHERE agent_id=$1 ORDER BY created_at
	`, agentID); err == nil {
		for rows.Next() {
			var um, ir, notes, src string
			var active bool
			if rows.Scan(&um, &ir, &notes, &src, &active) == nil {
				examples = append(examples, map[string]any{
					"user_message": um, "ideal_reply": ir, "notes": notes, "source": src, "is_active": active,
				})
			}
		}
		rows.Close()
	}

	fn := fmt.Sprintf("ai-agent-%s-%s.json", agent.Slug, time.Now().In(s.cfg.Location).Format("2006-01-02"))
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", fn))
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"version":     "1.0",
		"exported_at": time.Now().In(s.cfg.Location).Format(time.RFC3339),
		"agent": map[string]any{
			"name": agent.Name, "brand_label": agent.BrandLabel, "description": agent.Description,
			"personality": agent.Personality, "model_override": agent.ModelOverride,
			"temperature": agent.Temperature, "max_tokens": agent.MaxTokens,
		},
		"skills":    skills,
		"knowledge": knowledge,
		"examples":  examples,
	})
}

func (s *Server) handleImportAIAgent(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	if _, err := s.getAIAgentByID(r.Context(), agentID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	var raw []byte
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		_ = r.ParseMultipartForm(10 << 20)
		f, _, ferr := r.FormFile("file")
		if ferr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_file"})
			return
		}
		defer f.Close()
		raw, _ = io.ReadAll(io.LimitReader(f, 10<<20))
	} else {
		defer r.Body.Close()
		raw, _ = io.ReadAll(io.LimitReader(r.Body, 10<<20))
	}
	var payload struct {
		Agent *struct {
			Personality string `json:"personality"`
		} `json:"agent"`
		Skills []struct {
			Name            string          `json:"name"`
			Category        string          `json:"category"`
			ActivationMode  string          `json:"activation_mode"`
			Priority        int             `json:"priority"`
			TriggerKeywords []string        `json:"trigger_keywords"`
			Instructions    string          `json:"instructions"`
			SampleQA        json.RawMessage `json:"sample_qa"`
			IsActive        flexBool        `json:"is_active"`
		} `json:"skills"`
		Knowledge []struct {
			Title    string   `json:"title"`
			Category string   `json:"category"`
			Tags     []string `json:"tags"`
			Content  string   `json:"content"`
			IsActive flexBool `json:"is_active"`
		} `json:"knowledge"`
		Examples []struct {
			UserMessage string   `json:"user_message"`
			IdealReply  string   `json:"ideal_reply"`
			Notes       string   `json:"notes"`
			IsActive    flexBool `json:"is_active"`
		} `json:"examples"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format backup JSON AI Agent tidak valid"})
		return
	}
	if payload.Agent != nil && strings.TrimSpace(payload.Agent.Personality) != "" {
		_, _ = s.pool.Exec(r.Context(), `UPDATE ai_agents SET personality=$2, updated_at=NOW() WHERE id=$1`, agentID, strings.TrimSpace(payload.Agent.Personality))
	}
	skillsAdded, kbAdded, exAdded := 0, 0, 0
	for _, sk := range payload.Skills {
		if strings.TrimSpace(sk.Name) == "" || strings.TrimSpace(sk.Instructions) == "" {
			continue
		}
		active := true
		if sk.IsActive.set {
			active = sk.IsActive.val
		}
		mode := "triggered"
		if sk.ActivationMode == "always" {
			mode = "always"
		}
		qa := sk.SampleQA
		if len(qa) == 0 {
			qa = json.RawMessage(`[]`)
		}
		var exID uuid.UUID
		if s.pool.QueryRow(r.Context(), `SELECT id FROM ai_skills WHERE agent_id=$1 AND LOWER(name)=LOWER($2) LIMIT 1`, agentID, strings.TrimSpace(sk.Name)).Scan(&exID) == nil {
			_, _ = s.pool.Exec(r.Context(), `UPDATE ai_skills SET category=$2, activation_mode=$3, priority=$4, trigger_keywords=$5, instructions=$6, sample_qa=$7, is_active=$8, updated_at=NOW() WHERE id=$1`,
				exID, sk.Category, mode, sk.Priority, normalizeStringSlice(sk.TriggerKeywords), sk.Instructions, qa, active)
		} else {
			_, _ = s.pool.Exec(r.Context(), `INSERT INTO ai_skills (id, agent_id, name, category, activation_mode, priority, trigger_keywords, instructions, sample_qa, is_active) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				uuid.New(), agentID, strings.TrimSpace(sk.Name), sk.Category, mode, sk.Priority, normalizeStringSlice(sk.TriggerKeywords), sk.Instructions, qa, active)
		}
		skillsAdded++
	}
	for _, kb := range payload.Knowledge {
		if strings.TrimSpace(kb.Title) == "" || strings.TrimSpace(kb.Content) == "" {
			continue
		}
		active := true
		if kb.IsActive.set {
			active = kb.IsActive.val
		}
		var exID uuid.UUID
		if s.pool.QueryRow(r.Context(), `SELECT id FROM ai_knowledge_items WHERE agent_id=$1 AND LOWER(title)=LOWER($2) LIMIT 1`, agentID, strings.TrimSpace(kb.Title)).Scan(&exID) == nil {
			_, _ = s.pool.Exec(r.Context(), `UPDATE ai_knowledge_items SET category=$2, tags=$3, content=$4, is_active=$5, updated_at=NOW() WHERE id=$1`,
				exID, kb.Category, normalizeStringSlice(kb.Tags), kb.Content, active)
		} else {
			_, _ = s.pool.Exec(r.Context(), `INSERT INTO ai_knowledge_items (id, agent_id, title, category, tags, content, source_type, source_filename, is_active) VALUES ($1,$2,$3,$4,$5,$6,'import','', $7)`,
				uuid.New(), agentID, strings.TrimSpace(kb.Title), kb.Category, normalizeStringSlice(kb.Tags), kb.Content, active)
		}
		kbAdded++
	}
	for _, ex := range payload.Examples {
		if strings.TrimSpace(ex.UserMessage) == "" || strings.TrimSpace(ex.IdealReply) == "" {
			continue
		}
		active := true
		if ex.IsActive.set {
			active = ex.IsActive.val
		}
		_, _ = s.pool.Exec(r.Context(), `INSERT INTO ai_training_examples (id, agent_id, user_message, ideal_reply, notes, source, is_active) VALUES ($1,$2,$3,$4,$5,'import',$6)`,
			uuid.New(), agentID, strings.TrimSpace(ex.UserMessage), strings.TrimSpace(ex.IdealReply), strings.TrimSpace(ex.Notes), active)
		exAdded++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "imported",
		"skills_synced":   skillsAdded,
		"knowledge_saved": kbAdded,
		"examples_added":  exAdded,
	})
}

// --- Multi-Turn Per-Agent Simulator ---

func (s *Server) handleSimulateAIAgent(w http.ResponseWriter, r *http.Request) {
	agentID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	agent, err := s.getAIAgentByID(r.Context(), agentID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	var req struct {
		CustomerName   string `json:"customer_name"`
		CustomerWAJID  string `json:"customer_wa_jid"`
		MessageText    string `json:"message_text"`
		SaveAutoMemory bool   `json:"save_auto_memory"`
		History        []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"history"`
	}
	var uploadedFiles []simUploadedFile
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if perr := r.ParseMultipartForm(32 << 20); perr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_multipart", "message": "Format upload lampiran tidak valid"})
			return
		}
		req.CustomerName = r.FormValue("customer_name")
		req.CustomerWAJID = r.FormValue("customer_wa_jid")
		req.MessageText = r.FormValue("message_text")
		req.SaveAutoMemory = strings.EqualFold(r.FormValue("save_auto_memory"), "true") || r.FormValue("save_auto_memory") == "1"
		req.History = parseSimHistoryJSON(r.FormValue("history"))
		uploadedFiles = readUploadedFilesFromMultipart(r.MultipartForm)
	} else if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_input", "message": "Format request tidak valid"})
		return
	}
	if strings.TrimSpace(req.MessageText) == "" && len(uploadedFiles) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid_input", "message": "Pesan uji coba atau lampiran wajib diisi"})
		return
	}
	custName := strings.TrimSpace(req.CustomerName)
	if custName == "" {
		custName = "Kakak"
	}
	history := make([]string, 0, len(req.History))
	for _, h := range req.History {
		c := strings.TrimSpace(h.Content)
		if c == "" {
			continue
		}
		if strings.ToLower(h.Role) == "assistant" {
			history = append(history, "Admin: "+c)
		} else {
			history = append(history, "Pelanggan: "+c)
		}
	}

	ctx := r.Context()
	provider, eff, _ := s.buildAIProviderForAgent(ctx, agent)
	aiAtts, attSummaries, imgGate, _ := s.extractSimulatorAttachments(ctx, uploadedFiles, strings.TrimSpace(req.MessageText), false, 0, 0)

	ret := s.retrieveAgentContext(ctx, agentID, req.CustomerWAJID, req.MessageText, history)
	personality := strings.TrimSpace(agent.Personality)
	if personality == "" {
		personality = ai.DefaultGreetingSystemPrompt
	}

	var agentBrandID uuid.UUID
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(brand_id, id) FROM ai_agents WHERE id = $1`, agentID).Scan(&agentBrandID)
	var histCtx ClientHistoryContext
	if jid := strings.TrimSpace(req.CustomerWAJID); jid != "" {
		var scustID, sconvID uuid.UUID
		if s.pool.QueryRow(ctx, `SELECT id FROM customers WHERE brand_id = $1 AND wa_jid = $2 LIMIT 1`, agentBrandID, jid).Scan(&scustID) == nil {
			_ = s.pool.QueryRow(ctx, `SELECT id FROM conversations WHERE brand_id = $1 AND customer_id = $2 LIMIT 1`, agentBrandID, scustID).Scan(&sconvID)
			histCtx = s.loadClientHistoryContext(ctx, agentBrandID, scustID, sconvID)
		}
	}
	start := time.Now()
	out, genErr := provider.GenerateDraft(ctx, ai.Request{
		CustomerName:       custName,
		OmitProfileName:    true,
		MessageText:        strings.TrimSpace(req.MessageText),
		Attachments:        aiAtts,
		SkillSnips:         ret.SkillSnips,
		KnowledgeSnips:     ret.KnowledgeSnips,
		CustomerMemories:   ret.CustomerMemories,
		TrainingExamples:   ret.TrainingExamples,
		ServiceCatalog:     s.loadAIServiceCatalog(ctx, agentBrandID),
		RecentHistory:      history,
		HistoryMessages:    histCtx.Messages,
		PastOrders:         histCtx.PastOrders,
		HistoryUnavailable: histCtx.HistoryUnavailable,
		SystemPrompt:       personality,
		Temperature:        agent.Temperature,
		MaxTokens:          agent.MaxTokens,
		ReasoningEffort:    eff.ReasoningEffort,
	})
	if genErr == nil {
		out.DraftReply = sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply), custName)
	}
	latencyMS := time.Since(start).Milliseconds()
	var simAgPtr *uuid.UUID
	if agentID != uuid.Nil {
		aid := agentID
		simAgPtr = &aid
	}
	if genErr != nil {
		s.recordAIUsage(ctx, aiUsageRecord{
			BrandID:       agentBrandID,
			AgentID:       simAgPtr,
			ModelID:       eff.Model,
			PromptVersion: "training-sim-v1",
			UsagePurpose:  "ai_lab_simulator",
			UsageDetail:   "Simulator AI Training · gagal",
			Intent:        "ai_lab_simulator",
			LatencyMS:     int(latencyMS),
			Status:        "failed",
			ErrorMessage:  genErr.Error(),
		})
		writeJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "ai_failed", "message": genErr.Error(), "latency_ms": latencyMS})
		return
	}
	s.recordAIUsage(ctx, aiUsageRecord{
		BrandID:       agentBrandID,
		AgentID:       simAgPtr,
		ModelID:       out.ModelID,
		PromptVersion: "training-sim-v1",
		UsagePurpose:  "ai_lab_simulator",
		UsageDetail:   "Simulator AI Training · " + out.Intent,
		Intent:        out.Intent,
		DraftReply:    out.DraftReply,
		TokensIn:      out.TokensIn,
		TokensOut:     out.TokensOut,
		CostIDR:       out.CostIDR,
		LatencyMS:     int(latencyMS),
		Status:        "sent",
	})

	var savedMem []ai.MemoryUpdate
	if req.SaveAutoMemory && strings.TrimSpace(req.CustomerWAJID) != "" && len(out.MemoryUpdates) > 0 {
		savedMem = s.applyAutoMemories(ctx, agentID, req.CustomerWAJID, custName, out.MemoryUpdates)
	}

	detectedZone := inferZoneFromSimulateResult(out.Intent, out.NeedsEscalation, out.NeedsOwnerPrice, imgGate)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"agent_id":            agent.ID,
		"agent_name":          agent.Name,
		"model_id":            out.ModelID,
		"intent":              out.Intent,
		"detected_zone":       detectedZone,
		"draft_reply":         out.DraftReply,
		"latency_ms":          latencyMS,
		"tokens_in":           out.TokensIn,
		"tokens_out":          out.TokensOut,
		"cost_idr":            out.CostIDR,
		"matched_skills":      ret.MatchedSkills,
		"matched_knowledge":   ret.MatchedKnowledge,
		"matched_memories":    ret.MatchedMemories,
		"matched_examples":    ret.MatchedExamples,
		"memory_updates":      out.MemoryUpdates,
		"saved_memories":      savedMem,
		"image_gate_report":   ptrIfActiveGate(imgGate),
		"attachments_summary": attSummaries,
	})
}
