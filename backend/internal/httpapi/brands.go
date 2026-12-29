package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/auth"
)

var defaultBrandID = uuid.MustParse("00000000-0000-4000-8000-000000000101")

var brandSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

type brandSummaryDTO struct {
	ID                  uuid.UUID       `json:"id"`
	Slug                string          `json:"slug"`
	Name                string          `json:"name"`
	Tagline             string          `json:"tagline"`
	ColorToken          string          `json:"color_token"`
	AdminContactName    string          `json:"admin_contact_name"`
	AdminContactPhone   string          `json:"admin_contact_phone"`
	WorkingHours        json.RawMessage `json:"working_hours"`
	OrderSettings       json.RawMessage `json:"order_settings"`
	PaymentSettings     json.RawMessage `json:"payment_settings"`
	NotificationSettings json.RawMessage `json:"notification_settings"`
	IsDefault           bool            `json:"is_default"`
	IsActive            bool            `json:"is_active"`
	CanCS               bool            `json:"can_cs,omitempty"`
	DeviceCount         int             `json:"device_count"`
	OrderCount          int             `json:"order_count"`
	TemplateCount       int             `json:"template_count"`
	CustomerCount       int             `json:"customer_count"`
	TeamCount           int             `json:"team_count"`
	AIAgentID           *uuid.UUID      `json:"ai_agent_id,omitempty"`
	CreatedAt           time.Time       `json:"created_at"`
	UpdatedAt           time.Time       `json:"updated_at"`
}

type globalSettingsDTO struct {
	OwnerWANumber              string   `json:"owner_wa_number"`
	DefaultDPPercent           int      `json:"default_dp_percent"`
	DefaultWorkingHours        string   `json:"default_working_hours"`
	DefaultCommissionFirstBps  int      `json:"default_commission_first_bps"`
	DefaultCommissionRepeatBps int      `json:"default_commission_repeat_bps"`
	EscalationTriggers         []string `json:"escalation_triggers"`
	EscalationMaxRetries       int      `json:"escalation_max_retries"`
	OwnerCallEnabled           *bool    `json:"owner_call_enabled"`
	OwnerCallDelayMinutes      int      `json:"owner_call_delay_minutes"`
	OwnerCallRingSeconds       int      `json:"owner_call_ring_seconds"`
}

func boolPtr(v bool) *bool { return &v }

func (g globalSettingsDTO) isOwnerCallEnabled() bool {
	return g.OwnerCallEnabled == nil || *g.OwnerCallEnabled
}

func defaultGlobalSettings() globalSettingsDTO {
	return globalSettingsDTO{
		OwnerWANumber:              "",
		DefaultDPPercent:           30,
		DefaultWorkingHours:        "Sen-Sab 08:00-21:00 WIB",
		DefaultCommissionFirstBps:  1000,
		DefaultCommissionRepeatBps: 500,
		EscalationTriggers:         []string{"complaint", "refund", "payment_dispute", "out_of_policy", "fallback_owner"},
		EscalationMaxRetries:       1,
		OwnerCallEnabled:           boolPtr(true),
		OwnerCallDelayMinutes:      10,
		OwnerCallRingSeconds:       25,
	}
}

func makeBrandSlug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	s = brandSlugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if s == "" {
		s = "brand-" + uuid.NewString()[:8]
	}
	return s
}

func normalizeOwnerWAPhone(raw string) string {
	digits := strings.Builder{}
	for _, r := range raw {
		if r >= '0' && r <= '9' {
			digits.WriteRune(r)
		}
	}
	s := digits.String()
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "0") {
		s = "62" + s[1:]
	} else if !strings.HasPrefix(s, "62") && len(s) >= 8 && len(s) <= 13 {
		s = "62" + s
	}
	return s
}

func (s *Server) ensureDefaultBrand(ctx context.Context) uuid.UUID {
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO brands (id, slug, name, tagline, color_token, is_default, is_active)
		VALUES ($1, 'akademik', 'Akademik', 'Layanan jasa akademik (makalah, PPT, animasi, web).', 'mint', TRUE, TRUE)
		ON CONFLICT (id) DO NOTHING
	`, defaultBrandID)
	return defaultBrandID
}

func (s *Server) loadGlobalSettings(ctx context.Context) globalSettingsDTO {
	cfg := defaultGlobalSettings()
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = 'global_settings'`).Scan(&raw)
	if err != nil || len(raw) == 0 {
		return cfg
	}
	_ = json.Unmarshal(raw, &cfg)
	if cfg.DefaultDPPercent < 0 || cfg.DefaultDPPercent > 100 {
		cfg.DefaultDPPercent = 30
	}
	if cfg.EscalationMaxRetries < 0 {
		cfg.EscalationMaxRetries = 0
	}
	if cfg.EscalationMaxRetries > 3 {
		cfg.EscalationMaxRetries = 3
	}
	if len(cfg.EscalationTriggers) == 0 {
		cfg.EscalationTriggers = defaultGlobalSettings().EscalationTriggers
	}
	if cfg.OwnerCallEnabled == nil {
		cfg.OwnerCallEnabled = boolPtr(true)
	}
	if cfg.OwnerCallDelayMinutes <= 0 {
		cfg.OwnerCallDelayMinutes = 10
	} else if cfg.OwnerCallDelayMinutes > 120 {
		cfg.OwnerCallDelayMinutes = 120
	}
	if cfg.OwnerCallRingSeconds <= 0 {
		cfg.OwnerCallRingSeconds = 25
	} else if cfg.OwnerCallRingSeconds < 10 {
		cfg.OwnerCallRingSeconds = 10
	} else if cfg.OwnerCallRingSeconds > 60 {
		cfg.OwnerCallRingSeconds = 60
	}
	return cfg
}

func (s *Server) loadBrandNameAndColor(ctx context.Context, brandID uuid.UUID) (name, color string) {
	err := s.pool.QueryRow(ctx, `SELECT name, color_token FROM brands WHERE id = $1`, brandID).Scan(&name, &color)
	if err != nil {
		return "Akademik", "mint"
	}
	return name, color
}

func (s *Server) loadUserAssignedBrands(ctx context.Context, userID uuid.UUID) ([]brandSummaryDTO, []uuid.UUID, []uuid.UUID) {
	rows, err := s.pool.Query(ctx, `
		SELECT b.id, b.slug, b.name, b.tagline, b.color_token, b.is_default, b.is_active, uba.can_cs, b.created_at, b.updated_at
		FROM user_brand_assignments uba
		JOIN brands b ON b.id = uba.brand_id
		WHERE uba.user_id = $1 AND b.is_active = TRUE
		ORDER BY b.is_default DESC, b.name ASC
	`, userID)
	if err != nil {
		return []brandSummaryDTO{}, []uuid.UUID{}, []uuid.UUID{}
	}
	defer rows.Close()
	items := make([]brandSummaryDTO, 0)
	ids := make([]uuid.UUID, 0)
	csIDs := make([]uuid.UUID, 0)
	for rows.Next() {
		var b brandSummaryDTO
		if rows.Scan(&b.ID, &b.Slug, &b.Name, &b.Tagline, &b.ColorToken, &b.IsDefault, &b.IsActive, &b.CanCS, &b.CreatedAt, &b.UpdatedAt) == nil {
			items = append(items, b)
			ids = append(ids, b.ID)
			if b.CanCS {
				csIDs = append(csIDs, b.ID)
			}
		}
	}
	return items, ids, csIDs
}

func (s *Server) userHasBrandAccess(ctx context.Context, p *auth.Principal, brandID uuid.UUID, requireCS bool) bool {
	if p == nil {
		return false
	}
	if p.Role == "owner" {
		return true
	}
	var canCS bool
	err := s.pool.QueryRow(ctx, `
		SELECT uba.can_cs
		FROM user_brand_assignments uba
		JOIN brands b ON b.id = uba.brand_id
		WHERE uba.user_id = $1 AND uba.brand_id = $2 AND b.is_active = TRUE
	`, p.UserID, brandID).Scan(&canCS)
	if err != nil {
		return false
	}
	if requireCS && !canCS {
		return false
	}
	return true
}

func parseRequestedBrandID(r *http.Request) string {
	if q := strings.TrimSpace(r.URL.Query().Get("brand_id")); q != "" {
		return q
	}
	if h := strings.TrimSpace(r.Header.Get("X-Brand-Id")); h != "" {
		return h
	}
	return ""
}

// resolveBrandFilter returns:
// - brandID: non-nil when scoped to a single brand
// - allowedIDs: non-nil for non-owner roles (even if empty, meaning zero access)
// - errStatus/errMsg: 400/403 when invalid or forbidden
func (s *Server) resolveBrandFilter(ctx context.Context, r *http.Request, p *auth.Principal) (*uuid.UUID, []uuid.UUID, int, string) {
	reqRaw := strings.ToLower(parseRequestedBrandID(r))
	if p != nil && p.Role == "owner" {
		if reqRaw == "" || reqRaw == "all" {
			return nil, nil, 0, ""
		}
		id, err := uuid.Parse(reqRaw)
		if err != nil {
			return nil, nil, http.StatusBadRequest, "Parameter brand_id tidak valid"
		}
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM brands WHERE id = $1)`, id).Scan(&exists); err != nil || !exists {
			return nil, nil, http.StatusNotFound, "Brand tidak ditemukan"
		}
		return &id, nil, 0, ""
	}
	if p == nil {
		return nil, []uuid.UUID{}, http.StatusUnauthorized, "Sesi tidak valid"
	}
	_, allowed, _ := s.loadUserAssignedBrands(ctx, p.UserID)
	if reqRaw == "" || reqRaw == "all" {
		return nil, allowed, 0, ""
	}
	id, err := uuid.Parse(reqRaw)
	if err != nil {
		return nil, allowed, http.StatusBadRequest, "Parameter brand_id tidak valid"
	}
	for _, aid := range allowed {
		if aid == id {
			return &id, allowed, 0, ""
		}
	}
	return nil, allowed, http.StatusForbidden, "Akses ke brand ini telah dicabut atau tidak diizinkan"
}

// requireTargetBrand resolves the target brand for mutating actions.
// If client explicitly sends X-Brand-Scope: all and provides no brand_id, returns 400 so owner chooses one brand.
func (s *Server) requireTargetBrand(ctx context.Context, r *http.Request, bodyBrandID *uuid.UUID) (uuid.UUID, int, string) {
	if bodyBrandID != nil && *bodyBrandID != uuid.Nil {
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM brands WHERE id = $1)`, *bodyBrandID).Scan(&exists); err != nil || !exists {
			return uuid.Nil, http.StatusNotFound, "Brand tujuan tidak ditemukan"
		}
		return *bodyBrandID, 0, ""
	}
	raw := strings.ToLower(parseRequestedBrandID(r))
	if raw != "" && raw != "all" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return uuid.Nil, http.StatusBadRequest, "Parameter brand_id tidak valid"
		}
		var exists bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM brands WHERE id = $1)`, id).Scan(&exists); err != nil || !exists {
			return uuid.Nil, http.StatusNotFound, "Brand tujuan tidak ditemukan"
		}
		return id, 0, ""
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Brand-Scope")), "all") {
		return uuid.Nil, http.StatusBadRequest, "Pilih satu brand tujuan terlebih dahulu"
	}
	return s.ensureDefaultBrand(ctx), 0, ""
}

func (s *Server) resolveBrandForDevice(ctx context.Context, deviceID string) (uuid.UUID, string) {
	dev := strings.TrimSpace(deviceID)
	if dev != "" {
		var bid uuid.UUID
		var bname string
		if err := s.pool.QueryRow(ctx, `
			SELECT b.id, b.name
			FROM brand_devices bd
			JOIN brands b ON b.id = bd.brand_id
			WHERE bd.device_id = $1
		`, dev).Scan(&bid, &bname); err == nil {
			return bid, bname
		}
		if err := s.pool.QueryRow(ctx, `
			SELECT b.id, b.name
			FROM session_ai_agents sa
			JOIN ai_agents a ON a.id = sa.agent_id
			JOIN brands b ON b.id = COALESCE(a.brand_id, a.id)
			WHERE sa.device_id = $1
		`, dev).Scan(&bid, &bname); err == nil {
			return bid, bname
		}
	}
	defID := s.ensureDefaultBrand(ctx)
	name, _ := s.loadBrandNameAndColor(ctx, defID)
	return defID, name
}

func (s *Server) listDeviceIDsForBrand(ctx context.Context, brandID uuid.UUID) []string {
	rows, err := s.pool.Query(ctx, `SELECT device_id FROM brand_devices WHERE brand_id = $1 ORDER BY device_id`, brandID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var did string
		if rows.Scan(&did) == nil {
			out = append(out, did)
		}
	}
	return out
}

func (s *Server) isOwnerWANumber(ctx context.Context, phoneOrJID string) bool {
	ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(ctx).OwnerWANumber)
	if ownerPhone == "" {
		return false
	}
	candidate := strings.Split(strings.TrimSpace(phoneOrJID), "@")[0]
	return normalizeOwnerWAPhone(candidate) == ownerPhone
}

func sanitizeReplyNoOwnerNumber(ctx context.Context, s *Server, reply string) string {
	ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(ctx).OwnerWANumber)
	if ownerPhone == "" || reply == "" {
		return reply
	}
	out := strings.ReplaceAll(reply, ownerPhone, "[nomor internal]")
	out = strings.ReplaceAll(out, "+"+ownerPhone, "[nomor internal]")
	if strings.HasPrefix(ownerPhone, "62") {
		local := "0" + ownerPhone[2:]
		out = strings.ReplaceAll(out, local, "[nomor internal]")
	}
	return out
}

// --- HTTP Handlers: Brands (Modul 01, 14, 15, 16) ---

func (s *Server) handleListBrands(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	ctx := r.Context()
	s.ensureDefaultBrand(ctx)

	if p.Role != "owner" {
		items, _, _ := s.loadUserAssignedBrands(ctx, p.UserID)
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "has_brand_access": len(items) > 0})
		return
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
			b.id, b.slug, b.name, b.tagline, b.color_token,
			b.admin_contact_name, b.admin_contact_phone,
			b.working_hours, b.order_settings, b.payment_settings, b.notification_settings,
			b.is_default, b.is_active,
			(SELECT COUNT(*) FROM brand_devices bd WHERE bd.brand_id = b.id)::int,
			(SELECT COUNT(*) FROM orders o WHERE o.brand_id = b.id AND o.is_recorded = TRUE)::int,
			(SELECT COUNT(*) FROM templates t WHERE t.brand_id = b.id)::int,
			(SELECT COUNT(*) FROM customers c WHERE c.brand_id = b.id)::int,
			(SELECT COUNT(*) FROM user_brand_assignments uba WHERE uba.brand_id = b.id)::int,
			(SELECT a.id FROM ai_agents a WHERE a.brand_id = b.id LIMIT 1),
			b.created_at, b.updated_at
		FROM brands b
		ORDER BY b.is_default DESC, b.created_at ASC
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	items := make([]brandSummaryDTO, 0)
	for rows.Next() {
		var b brandSummaryDTO
		if err := rows.Scan(
			&b.ID, &b.Slug, &b.Name, &b.Tagline, &b.ColorToken,
			&b.AdminContactName, &b.AdminContactPhone,
			&b.WorkingHours, &b.OrderSettings, &b.PaymentSettings, &b.NotificationSettings,
			&b.IsDefault, &b.IsActive,
			&b.DeviceCount, &b.OrderCount, &b.TemplateCount, &b.CustomerCount, &b.TeamCount,
			&b.AIAgentID,
			&b.CreatedAt, &b.UpdatedAt,
		); err == nil {
			items = append(items, b)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "has_brand_access": true})
}

func (s *Server) handleCreateBrand(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		Name              string `json:"name"`
		Slug              string `json:"slug"`
		Tagline           string `json:"tagline"`
		ColorToken        string `json:"color_token"`
		AdminContactName  string `json:"admin_contact_name"`
		AdminContactPhone string `json:"admin_contact_phone"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_name", "message": "Nama brand wajib diisi"})
		return
	}
	slug := makeBrandSlug(req.Slug)
	if strings.TrimSpace(req.Slug) == "" {
		slug = makeBrandSlug(name)
	}
	color := strings.TrimSpace(req.ColorToken)
	switch color {
	case "mint", "lilac", "lemon", "sky", "coral":
	default:
		color = "lilac"
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	id := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO brands (id, slug, name, tagline, color_token, admin_contact_name, admin_contact_phone, is_default, is_active)
		VALUES ($1,$2,$3,$4,$5,$6,$7,FALSE,TRUE)
	`, id, slug, name, strings.TrimSpace(req.Tagline), color, strings.TrimSpace(req.AdminContactName), strings.TrimSpace(req.AdminContactPhone))
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "brand_exists", "message": "Slug/nama brand sudah digunakan"})
		return
	}

	// Automatically register a clean, isolated AI Agent for this brand (Modul 05).
	_, err = tx.Exec(r.Context(), `
		INSERT INTO ai_agents (id, brand_id, slug, name, brand_label, description, personality, model_override, temperature, max_tokens, is_default, is_active)
		VALUES ($1,$1,$2,$3,$3,$4,'','',0.4,1024,FALSE,TRUE)
	`, id, slug, name, strings.TrimSpace(req.Tagline))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "ai_agent_sync_error", "message": err.Error()})
		return
	}

	// Create an initial commission rule for this brand inheriting global defaults (without linking dynamically).
	gcfg := s.loadGlobalSettings(r.Context())
	_, _ = tx.Exec(r.Context(), `
		INSERT INTO commission_rules (
			id, brand_id, version, customer_discount_type, customer_discount_value,
			first_order_rate_bps, first_order_cap, repeat_order_rate_bps, repeat_order_cap,
			basis, min_withdrawal, point_conversion_rate, payout_eta_days, is_active, created_by
		) VALUES ($1,$2,1,'fixed',0,$3,50000,$4,25000,'after_discount',50000,1,2,TRUE,$5)
		ON CONFLICT (brand_id, version) DO NOTHING
	`, uuid.New(), id, gcfg.DefaultCommissionFirstBps, gcfg.DefaultCommissionRepeatBps, actor.UserID)

	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "brand.created", "brand", id.String(), map[string]any{"name": name, "slug": slug})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":          id,
		"slug":        slug,
		"name":        name,
		"tagline":     strings.TrimSpace(req.Tagline),
		"color_token": color,
		"ai_agent_id": id,
		"is_active":   true,
	})
}

func (s *Server) handleUpdateBrand(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	brandID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Name                 *string         `json:"name"`
		Tagline              *string         `json:"tagline"`
		ColorToken           *string         `json:"color_token"`
		AdminContactName     *string         `json:"admin_contact_name"`
		AdminContactPhone    *string         `json:"admin_contact_phone"`
		WorkingHours         json.RawMessage `json:"working_hours"`
		OrderSettings        json.RawMessage `json:"order_settings"`
		PaymentSettings      json.RawMessage `json:"payment_settings"`
		NotificationSettings json.RawMessage `json:"notification_settings"`
		IsActive             *bool           `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	var curName, curTag, curColor, curAdminName, curAdminPhone string
	var curWH, curOrd, curPay, curNotif []byte
	var curDefault, curActive bool
	err = tx.QueryRow(r.Context(), `
		SELECT name, tagline, color_token, admin_contact_name, admin_contact_phone,
		       working_hours, order_settings, payment_settings, notification_settings,
		       is_default, is_active
		FROM brands WHERE id = $1 FOR UPDATE
	`, brandID).Scan(&curName, &curTag, &curColor, &curAdminName, &curAdminPhone, &curWH, &curOrd, &curPay, &curNotif, &curDefault, &curActive)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Brand tidak ditemukan"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		curName = strings.TrimSpace(*req.Name)
	}
	if req.Tagline != nil {
		curTag = strings.TrimSpace(*req.Tagline)
	}
	if req.ColorToken != nil {
		switch strings.TrimSpace(*req.ColorToken) {
		case "mint", "lilac", "lemon", "sky", "coral":
			curColor = strings.TrimSpace(*req.ColorToken)
		}
	}
	if req.AdminContactName != nil {
		curAdminName = strings.TrimSpace(*req.AdminContactName)
	}
	if req.AdminContactPhone != nil {
		curAdminPhone = strings.TrimSpace(*req.AdminContactPhone)
	}
	if len(req.WorkingHours) > 0 && string(req.WorkingHours) != "null" {
		curWH = req.WorkingHours
	}
	if len(req.OrderSettings) > 0 && string(req.OrderSettings) != "null" {
		curOrd = req.OrderSettings
	}
	if len(req.PaymentSettings) > 0 && string(req.PaymentSettings) != "null" {
		curPay = req.PaymentSettings
	}
	if len(req.NotificationSettings) > 0 && string(req.NotificationSettings) != "null" {
		curNotif = req.NotificationSettings
	}
	if req.IsActive != nil && !curDefault {
		curActive = *req.IsActive
	}

	_, err = tx.Exec(r.Context(), `
		UPDATE brands
		SET name=$2, tagline=$3, color_token=$4, admin_contact_name=$5, admin_contact_phone=$6,
		    working_hours=$7, order_settings=$8, payment_settings=$9, notification_settings=$10,
		    is_active=$11, updated_at=NOW()
		WHERE id=$1
	`, brandID, curName, curTag, curColor, curAdminName, curAdminPhone, curWH, curOrd, curPay, curNotif, curActive)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "update_error"})
		return
	}

	// Keep linked AI Agent label/name synced while preserving exact Brand ID & full history.
	_, _ = tx.Exec(r.Context(), `
		UPDATE ai_agents SET name=$2, brand_label=$2, description=$3, is_active=$4, updated_at=NOW()
		WHERE brand_id=$1
	`, brandID, curName, curTag, curActive)

	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "brand.updated", "brand", brandID.String(), map[string]any{"name": curName, "is_active": curActive})
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          brandID,
		"name":        curName,
		"tagline":     curTag,
		"color_token": curColor,
		"is_active":   curActive,
	})
}

func (s *Server) handleListBrandAssignments(w http.ResponseWriter, r *http.Request) {
	brandID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT u.id, u.full_name, u.email, u.role, u.is_active, uba.can_cs, uba.created_at
		FROM user_brand_assignments uba
		JOIN users u ON u.id = uba.user_id
		WHERE uba.brand_id = $1
		ORDER BY u.role ASC, u.full_name ASC
	`, brandID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		UserID    uuid.UUID `json:"user_id"`
		FullName  string    `json:"full_name"`
		Email     string    `json:"email"`
		Role      string    `json:"role"`
		IsActive  bool      `json:"is_active"`
		CanCS     bool      `json:"can_cs"`
		CreatedAt time.Time `json:"created_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if rows.Scan(&it.UserID, &it.FullName, &it.Email, &it.Role, &it.IsActive, &it.CanCS, &it.CreatedAt) == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleUpdateBrandAssignments(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	brandID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Assignments []struct {
			UserID uuid.UUID `json:"user_id"`
			CanCS  bool      `json:"can_cs"`
		} `json:"assignments"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	_, _ = tx.Exec(r.Context(), `DELETE FROM user_brand_assignments WHERE brand_id = $1`, brandID)
	for _, a := range req.Assignments {
		var role string
		if err := tx.QueryRow(r.Context(), `SELECT role FROM users WHERE id = $1`, a.UserID).Scan(&role); err != nil || role == "owner" {
			continue
		}
		canCS := a.CanCS && role == "worker"
		_, _ = tx.Exec(r.Context(), `
			INSERT INTO user_brand_assignments (user_id, brand_id, can_cs, created_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (user_id, brand_id) DO UPDATE SET can_cs = EXCLUDED.can_cs
		`, a.UserID, brandID, canCS, actor.UserID)
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "brand.assignments_updated", "brand", brandID.String(), map[string]any{"count": len(req.Assignments)})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "count": len(req.Assignments)})
}

func (s *Server) handleUpdateUserBrands(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	userID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Brands []struct {
			BrandID uuid.UUID `json:"brand_id"`
			CanCS   bool      `json:"can_cs"`
		} `json:"brands"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	var role string
	if err := s.pool.QueryRow(r.Context(), `SELECT role FROM users WHERE id = $1`, userID).Scan(&role); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "user_not_found"})
		return
	}
	if role == "owner" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "owner_has_all_brands", "message": "Owner otomatis memiliki akses ke seluruh brand"})
		return
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	_, _ = tx.Exec(r.Context(), `DELETE FROM user_brand_assignments WHERE user_id = $1`, userID)
	for _, b := range req.Brands {
		canCS := b.CanCS && role == "worker"
		_, _ = tx.Exec(r.Context(), `
			INSERT INTO user_brand_assignments (user_id, brand_id, can_cs, created_by)
			VALUES ($1,$2,$3,$4)
			ON CONFLICT (user_id, brand_id) DO UPDATE SET can_cs = EXCLUDED.can_cs
		`, userID, b.BrandID, canCS, actor.UserID)
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "user.brands_updated", "user", userID.String(), map[string]any{"count": len(req.Brands)})
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "user_id": userID, "count": len(req.Brands)})
}

func (s *Server) handleAssignDeviceBrand(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	deviceID := strings.TrimSpace(chi.URLParam(r, "device_id"))
	if deviceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_device_id"})
		return
	}
	var req struct {
		BrandID uuid.UUID `json:"brand_id"`
	}
	if err := readJSON(r, &req); err != nil || req.BrandID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_brand_id", "message": "Pilih brand tujuan"})
		return
	}
	var bname, bcolor string
	if err := s.pool.QueryRow(r.Context(), `SELECT name, color_token FROM brands WHERE id = $1`, req.BrandID).Scan(&bname, &bcolor); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "brand_not_found"})
		return
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	_, err = tx.Exec(r.Context(), `
		INSERT INTO brand_devices (device_id, brand_id, updated_at)
		VALUES ($1,$2,NOW())
		ON CONFLICT (device_id) DO UPDATE SET brand_id = EXCLUDED.brand_id, updated_at = NOW()
	`, deviceID, req.BrandID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	// Automatically sync this session's AI Agent to the brand's AI Agent.
	var agentID uuid.UUID
	var agentName string
	if err := tx.QueryRow(r.Context(), `SELECT id, name FROM ai_agents WHERE brand_id = $1 LIMIT 1`, req.BrandID).Scan(&agentID, &agentName); err == nil {
		_, _ = tx.Exec(r.Context(), `
			INSERT INTO session_ai_agents (device_id, agent_id, updated_at)
			VALUES ($1,$2,NOW())
			ON CONFLICT (device_id) DO UPDATE SET agent_id = EXCLUDED.agent_id, updated_at = NOW()
		`, deviceID, agentID)
	}

	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "device.brand_assigned", "device", deviceID, map[string]any{"brand_id": req.BrandID, "brand_name": bname})
	writeJSON(w, http.StatusOK, map[string]any{
		"device_id":     deviceID,
		"brand_id":      req.BrandID,
		"brand_name":    bname,
		"brand_color":   bcolor,
		"ai_agent_id":   agentID,
		"ai_agent_name": agentName,
	})
}

func (s *Server) handleGetGlobalSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.loadGlobalSettings(r.Context()))
}

func (s *Server) handleUpdateGlobalSettings(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req globalSettingsDTO
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	req.OwnerWANumber = normalizeOwnerWAPhone(req.OwnerWANumber)
	if req.DefaultDPPercent < 0 || req.DefaultDPPercent > 100 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_dp", "message": "DP bawaan harus 0-100%"})
		return
	}
	if req.EscalationMaxRetries < 0 {
		req.EscalationMaxRetries = 0
	}
	if req.EscalationMaxRetries > 3 {
		req.EscalationMaxRetries = 3
	}
	if len(req.EscalationTriggers) == 0 {
		req.EscalationTriggers = defaultGlobalSettings().EscalationTriggers
	}
	if strings.TrimSpace(req.DefaultWorkingHours) == "" {
		req.DefaultWorkingHours = "Sen-Sab 08:00-21:00 WIB"
	}
	if req.OwnerCallEnabled == nil {
		req.OwnerCallEnabled = boolPtr(true)
	}
	if req.OwnerCallDelayMinutes <= 0 {
		req.OwnerCallDelayMinutes = 10
	} else if req.OwnerCallDelayMinutes > 120 {
		req.OwnerCallDelayMinutes = 120
	}
	if req.OwnerCallRingSeconds <= 0 {
		req.OwnerCallRingSeconds = 25
	} else if req.OwnerCallRingSeconds < 10 {
		req.OwnerCallRingSeconds = 10
	} else if req.OwnerCallRingSeconds > 60 {
		req.OwnerCallRingSeconds = 60
	}

	b, _ := json.Marshal(req)
	_, err := s.pool.Exec(r.Context(), `
		INSERT INTO app_settings (key, value, updated_by, updated_at)
		VALUES ('global_settings', $1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = NOW()
	`, b, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	// Note: intentionally NEVER overwrites existing brand-specific settings or existing commission rules!
	s.audit(r.Context(), actor, "settings.global_updated", "settings", "global_settings", map[string]any{"has_owner_wa": req.OwnerWANumber != ""})
	writeJSON(w, http.StatusOK, req)
}
