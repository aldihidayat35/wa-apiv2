package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/ws"
)

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	var rows interface {
		Next() bool
		Scan(...any) error
		Close()
	}
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT s.id, s.brand_id, b.name, b.color_token, s.code, s.name, s.category, s.skill_required, s.unit, s.base_price, s.duration_days, s.revision_limit, s.is_fixed_price, s.is_active, COALESCE(s.inactive_reason, ''), s.description, s.form_config, s.effective_from, s.updated_at
			FROM services s JOIN brands b ON b.id = s.brand_id
			WHERE s.brand_id = $1
			ORDER BY s.category ASC, s.created_at ASC, s.name ASC
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT s.id, s.brand_id, b.name, b.color_token, s.code, s.name, s.category, s.skill_required, s.unit, s.base_price, s.duration_days, s.revision_limit, s.is_fixed_price, s.is_active, COALESCE(s.inactive_reason, ''), s.description, s.form_config, s.effective_from, s.updated_at
			FROM services s JOIN brands b ON b.id = s.brand_id
			ORDER BY b.name ASC, s.category ASC, s.created_at ASC, s.name ASC
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type svc struct {
		ID             uuid.UUID       `json:"id"`
		BrandID        uuid.UUID       `json:"brand_id"`
		BrandName      string          `json:"brand_name"`
		BrandColor     string          `json:"brand_color"`
		Code           string          `json:"code"`
		Name           string          `json:"name"`
		Category       string          `json:"category"`
		SkillRequired  string          `json:"skill_required"`
		Unit           string          `json:"unit"`
		BasePrice      int64           `json:"base_price"`
		DurationDays   int             `json:"duration_days"`
		RevisionLimit  int             `json:"revision_limit"`
		IsFixedPrice   bool            `json:"is_fixed_price"`
		IsActive       bool            `json:"is_active"`
		InactiveReason string          `json:"inactive_reason"`
		Description    string          `json:"description"`
		FormConfig     json.RawMessage `json:"form_config"`
		EffectiveFrom  time.Time       `json:"effective_from"`
		UpdatedAt      time.Time       `json:"updated_at"`
	}
	out := make([]svc, 0)
	for rows.Next() {
		var it svc
		if err := rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.Code, &it.Name, &it.Category, &it.SkillRequired, &it.Unit, &it.BasePrice, &it.DurationDays, &it.RevisionLimit, &it.IsFixedPrice, &it.IsActive, &it.InactiveReason, &it.Description, &it.FormConfig, &it.EffectiveFrom, &it.UpdatedAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateService(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		BrandID       *uuid.UUID `json:"brand_id"`
		Code          string     `json:"code"`
		Name          string     `json:"name"`
		Category      string     `json:"category"`
		SkillRequired string     `json:"skill_required"`
		Unit          string     `json:"unit"`
		BasePrice     int64      `json:"base_price"`
		DurationDays  int        `json:"duration_days"`
		RevisionLimit int        `json:"revision_limit"`
		IsFixedPrice   *bool           `json:"is_fixed_price"`
		InactiveReason string          `json:"inactive_reason"`
		Description    string          `json:"description"`
		FormConfig     json.RawMessage `json:"form_config"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	brandID, st, msg := s.requireTargetBrand(r.Context(), r, req.BrandID)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "brand_required", "message": msg})
		return
	}
	code := strings.ToUpper(strings.TrimSpace(req.Code))
	name := strings.TrimSpace(req.Name)
	skill := strings.ToLower(strings.TrimSpace(req.SkillRequired))
	cat := strings.TrimSpace(req.Category)
	unit := strings.TrimSpace(req.Unit)
	desc := strings.TrimSpace(req.Description)
	inactiveReason := strings.TrimSpace(req.InactiveReason)
	formCfg := req.FormConfig
	if len(formCfg) == 0 || string(formCfg) == "null" {
		formCfg = json.RawMessage(`{}`)
	}
	if code == "" || name == "" || skill == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Kode, nama layanan, dan keahlian wajib diisi"})
		return
	}
	if cat == "" {
		cat = "Umum"
	}
	if unit == "" {
		unit = "paket"
	}
	if req.BasePrice < 0 {
		req.BasePrice = 0
	}
	if req.DurationDays <= 0 {
		req.DurationDays = 3
	}
	if req.RevisionLimit < 0 {
		req.RevisionLimit = 0
	}
	fixed := true
	if req.IsFixedPrice != nil {
		fixed = *req.IsFixedPrice
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	svcID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, inactive_reason, description, form_config)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,TRUE,$12,$13,$14)
	`, svcID, brandID, code, name, cat, skill, unit, req.BasePrice, req.DurationDays, req.RevisionLimit, fixed, inactiveReason, desc, formCfg)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "service_exists", "message": "Kode layanan sudah ada di brand ini atau data tidak valid"})
		return
	}

	snap, _ := json.Marshal(map[string]any{
		"name": name, "code": code, "category": cat, "skill_required": skill,
		"unit": unit, "price": req.BasePrice, "duration_days": req.DurationDays,
		"revision_limit": req.RevisionLimit, "is_fixed_price": fixed, "description": desc,
	})
	pvID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO price_versions (id, service_id, version, price, snapshot, created_by)
		VALUES ($1,$2,1,$3,$4,$5)
	`, pvID, svcID, req.BasePrice, snap, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "price_version_error"})
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "catalog.service_created", "service", svcID.String(), map[string]any{"brand_id": brandID, "code": code, "base_price": req.BasePrice})
	writeJSON(w, http.StatusCreated, map[string]any{"id": svcID, "brand_id": brandID, "code": code, "price_version_id": pvID})
}

func (s *Server) handleUpdateService(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Name          *string `json:"name"`
		Category      *string `json:"category"`
		SkillRequired *string `json:"skill_required"`
		Unit          *string `json:"unit"`
		Description   *string `json:"description"`
		BasePrice     *int64  `json:"base_price"`
		DurationDays  *int    `json:"duration_days"`
		RevisionLimit *int    `json:"revision_limit"`
		IsFixedPrice   *bool           `json:"is_fixed_price"`
		IsActive       *bool           `json:"is_active"`
		InactiveReason *string         `json:"inactive_reason"`
		FormConfig     json.RawMessage `json:"form_config"`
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

	var name, code, cat, skill, unit, desc, inactiveReason string
	var price int64
	var dur, rev int
	var fixed, active bool
	var curFormCfg []byte
	err = tx.QueryRow(r.Context(), `
		SELECT name, code, category, skill_required, unit, description, COALESCE(inactive_reason, ''), form_config, base_price, duration_days, revision_limit, is_fixed_price, is_active
		FROM services WHERE id = $1 FOR UPDATE
	`, id).Scan(&name, &code, &cat, &skill, &unit, &desc, &inactiveReason, &curFormCfg, &price, &dur, &rev, &fixed, &active)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	oldPrice := price
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		name = strings.TrimSpace(*req.Name)
	}
	if req.Category != nil && strings.TrimSpace(*req.Category) != "" {
		cat = strings.TrimSpace(*req.Category)
	}
	if req.SkillRequired != nil && strings.TrimSpace(*req.SkillRequired) != "" {
		skill = strings.ToLower(strings.TrimSpace(*req.SkillRequired))
	}
	if req.Unit != nil && strings.TrimSpace(*req.Unit) != "" {
		unit = strings.TrimSpace(*req.Unit)
	}
	if req.Description != nil {
		desc = strings.TrimSpace(*req.Description)
	}
	if len(req.FormConfig) > 0 && string(req.FormConfig) != "null" {
		curFormCfg = req.FormConfig
	}
	if req.BasePrice != nil && *req.BasePrice >= 0 {
		price = *req.BasePrice
	}
	if req.DurationDays != nil && *req.DurationDays > 0 {
		dur = *req.DurationDays
	}
	if req.RevisionLimit != nil && *req.RevisionLimit >= 0 {
		rev = *req.RevisionLimit
	}
	if req.IsFixedPrice != nil {
		fixed = *req.IsFixedPrice
	}
	if req.IsActive != nil {
		active = *req.IsActive
	}
	if req.InactiveReason != nil {
		inactiveReason = strings.TrimSpace(*req.InactiveReason)
	}

	_, err = tx.Exec(r.Context(), `
		UPDATE services SET name=$2, category=$3, skill_required=$4, unit=$5, description=$6, form_config=$7, base_price=$8, duration_days=$9, revision_limit=$10, is_fixed_price=$11, is_active=$12, inactive_reason=$13, updated_at=NOW()
		WHERE id=$1
	`, id, name, cat, skill, unit, desc, curFormCfg, price, dur, rev, fixed, active, inactiveReason)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	// Immutable price version snapshot (existing orders/quotes remain untouched!)
	var nextVer int
	_ = tx.QueryRow(r.Context(), `SELECT COALESCE(MAX(version), 0) + 1 FROM price_versions WHERE service_id = $1`, id).Scan(&nextVer)
	snap, _ := json.Marshal(map[string]any{
		"name": name, "code": code, "category": cat, "skill_required": skill,
		"unit": unit, "description": desc,
		"old_price": oldPrice, "new_price": price, "duration_days": dur, "revision_limit": rev,
	})
	pvID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO price_versions (id, service_id, version, price, snapshot, created_by)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, pvID, id, nextVer, price, snap, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "catalog.price_version_created", "service", id.String(), map[string]any{"version": nextVer, "old_price": oldPrice, "new_price": price})
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "base_price": price, "price_version": nextVer, "price_version_id": pvID, "is_active": active, "inactive_reason": inactiveReason})
}

func (s *Server) handleDeleteService(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var brandID uuid.UUID
	var code, name string
	err = s.pool.QueryRow(r.Context(), `
		DELETE FROM services WHERE id = $1 RETURNING brand_id, code, name
	`, id).Scan(&brandID, &code, &name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Layanan tidak ditemukan"})
		return
	}
	s.audit(r.Context(), actor, "catalog.service_deleted", "service", id.String(), map[string]any{"brand_id": brandID, "code": code, "name": name})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

func (s *Server) handleListPriceVersions(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, version, price, snapshot, effective_from, created_at
		FROM price_versions WHERE service_id = $1 ORDER BY version DESC
	`, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type pv struct {
		ID            uuid.UUID       `json:"id"`
		Version       int             `json:"version"`
		Price         int64           `json:"price"`
		Snapshot      json.RawMessage `json:"snapshot"`
		EffectiveFrom time.Time       `json:"effective_from"`
		CreatedAt     time.Time       `json:"created_at"`
	}
	out := make([]pv, 0)
	for rows.Next() {
		var it pv
		if err := rows.Scan(&it.ID, &it.Version, &it.Price, &it.Snapshot, &it.EffectiveFrom, &it.CreatedAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		BrandID              *uuid.UUID `json:"brand_id"`
		CustomerID           uuid.UUID  `json:"customer_id"`
		ServiceID            *uuid.UUID `json:"service_id"`
		Title                string     `json:"title"`
		Scope                string     `json:"scope"`
		DiscountAmount       int64      `json:"discount_amount"`
		DPPercent            *int       `json:"dp_percent"`
		DeadlineAt           *time.Time `json:"deadline_at"`
		NeedsOwnerPrice      bool       `json:"needs_owner_price"`
		CustomTotal          *int64     `json:"custom_total"`
		RepeatFromOrderID    *uuid.UUID `json:"repeat_from_order_id"`
		ReferralCode         string     `json:"referral_code"`
		LatestSource         string     `json:"latest_source"`
		AutoAccept           bool       `json:"auto_accept"`
		AutoCreateInvoice    bool       `json:"auto_create_invoice"`
		InitialPaymentStatus string     `json:"initial_payment_status"` // "" | unpaid | dp_paid | paid_full
		InitialTransferRef   string     `json:"initial_transfer_ref"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	isRepeat := false
	if req.RepeatFromOrderID != nil {
		var prevCust uuid.UUID
		var prevSvc *uuid.UUID
		var prevTitle string
		err := tx.QueryRow(ctx, `SELECT customer_id, service_id, title FROM orders WHERE id = $1`, *req.RepeatFromOrderID).Scan(&prevCust, &prevSvc, &prevTitle)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "repeat_order_not_found"})
			return
		}
		isRepeat = true
		if req.CustomerID == uuid.Nil {
			req.CustomerID = prevCust
		}
		if req.ServiceID == nil {
			req.ServiceID = prevSvc
		}
		if strings.TrimSpace(req.Title) == "" {
			req.Title = prevTitle + " (Repeat)"
		}
	}

	if req.CustomerID == uuid.Nil || strings.TrimSpace(req.Title) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Pelanggan dan judul pesanan wajib diisi"})
		return
	}

	// Preserve permanent referral attribution from customer
	var refAffID *uuid.UUID
	_ = tx.QueryRow(ctx, `SELECT referred_by_affiliate_id FROM customers WHERE id = $1`, req.CustomerID).Scan(&refAffID)

	// Optional referral code validation & conflict check (AFF-01)
	var refCodeID *uuid.UUID
	var refConflict bool
	if code := strings.TrimSpace(strings.ToUpper(req.ReferralCode)); code != "" {
		var rcID, rcAffID uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id, affiliate_id FROM referral_codes WHERE upper(code) = $1 AND is_active = TRUE`, code).Scan(&rcID, &rcAffID)
		if err == nil {
			if refAffID != nil && *refAffID != rcAffID {
				refConflict = true
				_, _ = tx.Exec(ctx, `
					INSERT INTO customer_attributions (id, customer_id, affiliate_id, referral_code_id, first_source, conflict_status)
					VALUES ($1, $2, $3, $4, 'referral', 'pending_review')
					ON CONFLICT (customer_id) DO UPDATE SET conflict_status = 'pending_review'
				`, uuid.New(), req.CustomerID, *refAffID, rcID)
			} else if refAffID == nil {
				refAffID = &rcAffID
				refCodeID = &rcID
				_, _ = tx.Exec(ctx, `UPDATE customers SET referred_by_affiliate_id = $2 WHERE id = $1`, req.CustomerID, rcAffID)
				_, _ = tx.Exec(ctx, `
					INSERT INTO customer_attributions (id, customer_id, affiliate_id, referral_code_id, first_source, conflict_status)
					VALUES ($1, $2, $3, $4, 'referral', 'none')
					ON CONFLICT (customer_id) DO NOTHING
				`, uuid.New(), req.CustomerID, rcAffID, rcID)
			} else {
				refCodeID = &rcID
			}
		}
	}

	// Always fetch CURRENT service price (never old order price on repeat order!)
	var basePrice int64
	var durDays = 3
	var isFixed = true
	var latestPVID *uuid.UUID
	if req.ServiceID != nil {
		err := tx.QueryRow(ctx, `
			SELECT base_price, duration_days, is_fixed_price FROM services WHERE id = $1
		`, *req.ServiceID).Scan(&basePrice, &durDays, &isFixed)
		if err == nil {
			var pv uuid.UUID
			if err := tx.QueryRow(ctx, `SELECT id FROM price_versions WHERE service_id = $1 ORDER BY version DESC LIMIT 1`, *req.ServiceID).Scan(&pv); err == nil {
				latestPVID = &pv
			}
		}
	}
	needsOwnerPrice := req.NeedsOwnerPrice || !isFixed || basePrice == 0
	subtotal := basePrice
	if req.CustomTotal != nil {
		subtotal = *req.CustomTotal
		needsOwnerPrice = true
	}

	dpPct := 30
	if req.DPPercent != nil && *req.DPPercent >= 0 && *req.DPPercent <= 100 {
		dpPct = *req.DPPercent
	}
	discount := req.DiscountAmount
	if discount < 0 {
		discount = 0
	}
	if discount > subtotal {
		discount = subtotal
	}
	netAmount := subtotal - discount
	dpAmt := (netAmount * int64(dpPct)) / 100
	if netAmount == 0 {
		dpAmt = 0
	}

	initPay := strings.ToLower(strings.TrimSpace(req.InitialPaymentStatus))
	ownerFastTrack := actor.Role == "owner" && (req.AutoAccept || initPay == "dp_paid" || initPay == "paid_full") && netAmount > 0
	initialOrderStatus := "draft"
	quoteStatus := "sent"
	if needsOwnerPrice {
		quoteStatus = "pending_owner"
	}
	if ownerFastTrack {
		needsOwnerPrice = false
		quoteStatus = "accepted"
		initialOrderStatus = "awaiting_initial_payment"
	}

	var seq int64
	_ = tx.QueryRow(ctx, `SELECT COUNT(*) + 1 FROM orders`).Scan(&seq)
	orderCode := fmt.Sprintf("ORD-%d-%03d-%s", time.Now().Year(), seq, strings.ToUpper(uuid.NewString()[:3]))
	orderID := uuid.New()
	deadline := time.Now().UTC().Add(time.Duration(durDays) * 24 * time.Hour)
	if req.DeadlineAt != nil && !req.DeadlineAt.IsZero() {
		deadline = req.DeadlineAt.UTC()
	}
	latestSource := req.LatestSource
	if latestSource == "" {
		latestSource = "whatsapp"
	}

	// Determine order brand_id strictly (explicit -> service -> customer -> default)
	var orderBrandID uuid.UUID
	if req.BrandID != nil && *req.BrandID != uuid.Nil {
		orderBrandID = *req.BrandID
	} else if req.ServiceID != nil {
		_ = tx.QueryRow(ctx, `SELECT brand_id FROM services WHERE id = $1`, *req.ServiceID).Scan(&orderBrandID)
	}
	if orderBrandID == uuid.Nil {
		_ = tx.QueryRow(ctx, `SELECT brand_id FROM customers WHERE id = $1`, req.CustomerID).Scan(&orderBrandID)
	}
	if orderBrandID == uuid.Nil {
		orderBrandID = s.ensureDefaultBrand(ctx)
	}

	// Allocate permanent atomic client_order_number strictly scoped to (brand_id, customer_id)
	clientNum, _ := allocateClientOrderNumberTx(ctx, tx, orderBrandID, req.CustomerID)
	var clientNumPtr *int
	if clientNum > 0 {
		cn := clientNum
		clientNumPtr = &cn
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO orders (
			id, brand_id, order_code, customer_id, service_id, title, status, payment_status,
			total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
			deadline_at, referral_code_id, affiliate_id, is_repeat_order, needs_owner_price, latest_source, client_order_number
		) VALUES (
			$1, $18, $2, $3, $4, $5, $17, 'unpaid',
			$6, $7, $8, $9, $10, 0, $8,
			$11, $12, $13, $14, $15, $16, $19
		)
	`, orderID, orderCode, req.CustomerID, req.ServiceID, strings.TrimSpace(req.Title), subtotal, discount, netAmount, dpPct, dpAmt, deadline, refCodeID, refAffID, isRepeat, needsOwnerPrice, latestSource, initialOrderStatus, orderBrandID, clientNumPtr)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}

	quoteID := uuid.New()
	scope := req.Scope
	if scope == "" {
		scope = req.Title
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO quote_versions (id, order_id, version, scope, deadline_at, subtotal, discount, total, dp_amount, status, service_price_version_id, created_by)
		VALUES ($1, $2, 1, $3, $4, $5, $6, $7, $8, $9, $10, $11)
	`, quoteID, orderID, scope, deadline, subtotal, discount, netAmount, dpAmt, quoteStatus, latestPVID, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "quote_error"})
		return
	}
	_, _ = tx.Exec(ctx, `UPDATE orders SET active_quote_version_id = $2 WHERE id = $1`, orderID, quoteID)

	// Initial brief
	_, _ = tx.Exec(ctx, `
		INSERT INTO order_briefs (id, order_id, version, deliverables, specs, deadline_at, worker_visible_summary)
		VALUES ($1, $2, 1, $3, $4, $5, $6)
	`, uuid.New(), orderID, req.Title, scope, deadline, scope)

	// Optional fast-track auto-invoice creation inside the same transaction
	var createdInvID *uuid.UUID
	var createdInvCode, createdInvType, createdPayURL string
	var createdInvAmt int64
	shouldCreateInv := (req.AutoCreateInvoice || initPay == "dp_paid" || initPay == "paid_full") && netAmount > 0
	if shouldCreateInv {
		if initPay == "paid_full" || dpPct == 100 || dpAmt <= 0 {
			createdInvType = "full"
			createdInvAmt = netAmount
		} else {
			createdInvType = "dp"
			createdInvAmt = dpAmt
		}
		iid := uuid.New()
		createdInvID = &iid
		createdInvCode = fmt.Sprintf("INV-%s-%s", strings.ToUpper(createdInvType), strings.ToUpper(iid.String()[:6]))
		createdPayURL = fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, createdInvCode)
		exp := time.Now().UTC().Add(24 * time.Hour)
		if _, err := tx.Exec(ctx, `
			INSERT INTO invoices (id, brand_id, order_id, quote_version_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
			VALUES ($1,$10,$2,$3,$4,$5,$6,'IDR','pending',$7,$8,$9)
		`, iid, orderID, quoteID, createdInvCode, createdInvType, createdInvAmt, s.cfg.PaymentProvider, createdPayURL, exp, orderBrandID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "invoice_error"})
			return
		}
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}

	finalOrderStatus := initialOrderStatus
	finalPayStatus := "unpaid"
	var finalPaid int64 = 0
	finalRem := netAmount

	// Owner marked initial payment as already received -> flow through canonical idempotent ledger
	if actor.Role == "owner" && (initPay == "dp_paid" || initPay == "paid_full") && createdInvCode != "" {
		ref := strings.TrimSpace(req.InitialTransferRef)
		if ref == "" {
			ref = fmt.Sprintf("TRF-INIT-%s", strings.ToUpper(uuid.NewString()[:8]))
		}
		p := paymentHookPayload{
			Provider:        "manual_transfer",
			ProviderEventID: "INIT-" + uuid.NewString(),
			ProviderTxRef:   ref,
			InvoiceCode:     createdInvCode,
			Amount:          createdInvAmt,
			Currency:        "IDR",
			Status:          "paid",
		}
		raw, _ := json.Marshal(map[string]any{
			"provider": p.Provider, "provider_event_id": p.ProviderEventID, "provider_tx_ref": ref,
			"invoice_code": createdInvCode, "amount": createdInvAmt, "currency": "IDR", "status": "paid",
			"confirmed_by": actor.UserID, "source": "owner_fast_track_create",
		})
		if cbRes, _, cbErr := s.processPaymentCallback(ctx, p, raw); cbErr == nil {
			if st, ok := cbRes["order_status"].(string); ok && st != "" {
				finalOrderStatus = st
			}
			if ps, ok := cbRes["payment_status"].(string); ok && ps != "" {
				finalPayStatus = ps
			}
			if pa, ok := cbRes["paid_amount"].(int64); ok {
				finalPaid = pa
			}
			if rm, ok := cbRes["remaining_amount"].(int64); ok {
				finalRem = rm
			}
		}
	}

	s.audit(ctx, actor, "order.created", "order", orderID.String(), map[string]any{
		"order_code": orderCode, "is_repeat": isRepeat, "referral_conflict": refConflict,
		"owner_fast_track": ownerFastTrack, "initial_payment_status": finalPayStatus,
	})
	if finalOrderStatus == "active" {
		_, _ = s.ensureOrderDeadlineAt(ctx, orderID)
		go s.sendOwnerPriorityQueueUpdate(context.Background(), orderBrandID, "", "Pesanan Baru: "+orderCode)
	}
	resp := map[string]any{
		"id":                orderID,
		"order_code":        orderCode,
		"quote_id":          quoteID,
		"quote_status":      quoteStatus,
		"status":            finalOrderStatus,
		"payment_status":    finalPayStatus,
		"net_amount":        netAmount,
		"discount_amount":   discount,
		"dp_amount":         dpAmt,
		"paid_amount":       finalPaid,
		"remaining_amount":  finalRem,
		"is_repeat_order":   isRepeat,
		"needs_owner_price": needsOwnerPrice,
		"affiliate_id":      refAffID,
		"referral_conflict": refConflict,
	}
	if createdInvID != nil {
		resp["invoice_id"] = *createdInvID
		resp["invoice_code"] = createdInvCode
		resp["invoice_type"] = createdInvType
		resp["invoice_amount"] = createdInvAmt
		resp["payment_url"] = createdPayURL
	}
	writeJSON(w, http.StatusCreated, resp)
}

func (s *Server) handleGetOrderDetail(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	ctx := r.Context()

	var code, title, status, payStatus, custName, custPhone, custWAJID, latestSrc string
	var custID uuid.UUID
	var affID, activeQuoteID, approvedSubID *uuid.UUID
	var total, disc, net, dpAmt, paid, rem int64
	var dpPct int
	var deadline *time.Time
	var isRepeat, needsPrice bool
	var agentStage, summaryText *string
	var summaryVer int
	var confirmedVer *int
	var dpOfferedAmt *int64
	var dpQRISSentAt, paymentReportedAt *time.Time
	var rawFormData, rawMissing, rawOpenQs, rawBriefNotes []byte
	var clientOrderNum int
	var groupID *uuid.UUID
	var groupCode, topic, description, specialInstr, sourceMsgRef string
	var groupPos, version int
	var pageCount *int
	err = s.pool.QueryRow(ctx, `
		SELECT o.order_code, o.customer_id, c.name, c.phone, c.wa_jid, o.title, o.status, o.payment_status,
		       o.total_amount, o.discount_amount, o.net_amount, o.dp_percent, o.dp_amount, o.paid_amount, o.remaining_amount,
		       o.deadline_at, o.active_quote_version_id, o.approved_submission_id, o.affiliate_id,
		       o.is_repeat_order, o.needs_owner_price, o.latest_source,
		       o.agent_stage, o.summary_text, o.summary_version, o.client_confirmed_summary_version,
		       o.dp_offered_amount, o.dp_qris_sent_at, o.payment_reported_at,
		       o.form_data, o.missing_fields, o.open_questions, o.brief_notes,
		       COALESCE(o.client_order_number, 0), o.group_id, COALESCE(og.group_code, ''), COALESCE(o.group_position, 1),
		       COALESCE(o.topic, ''), COALESCE(o.description, ''), o.page_count,
		       COALESCE(o.special_instructions, ''), COALESCE(o.source_message_ref, ''), COALESCE(o.version, 1)
		FROM orders o
		JOIN customers c ON c.id = o.customer_id
		LEFT JOIN order_groups og ON og.id = o.group_id
		WHERE o.id = $1
	`, id).Scan(&code, &custID, &custName, &custPhone, &custWAJID, &title, &status, &payStatus, &total, &disc, &net, &dpPct, &dpAmt, &paid, &rem, &deadline, &activeQuoteID, &approvedSubID, &affID, &isRepeat, &needsPrice, &latestSrc, &agentStage, &summaryText, &summaryVer, &confirmedVer, &dpOfferedAmt, &dpQRISSentAt, &paymentReportedAt, &rawFormData, &rawMissing, &rawOpenQs, &rawBriefNotes, &clientOrderNum, &groupID, &groupCode, &groupPos, &topic, &description, &pageCount, &specialInstr, &sourceMsgRef, &version)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	// Quotes
	type qRow struct {
		ID        uuid.UUID `json:"id"`
		Version   int       `json:"version"`
		Scope     string    `json:"scope"`
		Subtotal  int64     `json:"subtotal"`
		Discount  int64     `json:"discount"`
		Total     int64     `json:"total"`
		DPAmount  int64     `json:"dp_amount"`
		Status    string    `json:"status"`
		CreatedAt time.Time `json:"created_at"`
	}
	quotes := make([]qRow, 0)
	if qr, err := s.pool.Query(ctx, `SELECT id, version, scope, subtotal, discount, total, dp_amount, status, created_at FROM quote_versions WHERE order_id=$1 ORDER BY version DESC`, id); err == nil {
		defer qr.Close()
		for qr.Next() {
			var q qRow
			if err := qr.Scan(&q.ID, &q.Version, &q.Scope, &q.Subtotal, &q.Discount, &q.Total, &q.DPAmount, &q.Status, &q.CreatedAt); err == nil {
				quotes = append(quotes, q)
			}
		}
	}

	// Invoices
	type invRow struct {
		ID          uuid.UUID `json:"id"`
		InvoiceCode string    `json:"invoice_code"`
		InvoiceType string    `json:"invoice_type"`
		Amount      int64     `json:"amount"`
		Status      string    `json:"status"`
		PaymentURL  string    `json:"payment_url"`
		ExpiresAt   *time.Time `json:"expires_at"`
		PaidAt      *time.Time `json:"paid_at"`
	}
	invoices := make([]invRow, 0)
	if ir, err := s.pool.Query(ctx, `SELECT id, invoice_code, invoice_type, amount, status, payment_url, expires_at, paid_at FROM invoices WHERE order_id=$1 ORDER BY created_at DESC`, id); err == nil {
		defer ir.Close()
		for ir.Next() {
			var iv invRow
			if err := ir.Scan(&iv.ID, &iv.InvoiceCode, &iv.InvoiceType, &iv.Amount, &iv.Status, &iv.PaymentURL, &iv.ExpiresAt, &iv.PaidAt); err == nil {
				invoices = append(invoices, iv)
			}
		}
	}

	// Assignment
	var jobInfo map[string]any
	var aID uuid.UUID
	var aExec, aStatus, aCat, aSkill, aPub, aHold string
	var aWorker *uuid.UUID
	var aFee int64
	if err := s.pool.QueryRow(ctx, `SELECT id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary, COALESCE(hold_reason, '') FROM assignments WHERE order_id=$1`, id).
		Scan(&aID, &aExec, &aStatus, &aWorker, &aFee, &aCat, &aSkill, &aPub, &aHold); err == nil {
		jobInfo = map[string]any{
			"id": aID, "executor_type": aExec, "status": aStatus, "worker_id": aWorker,
			"worker_fee": aFee, "category": aCat, "required_skill": aSkill, "public_summary": aPub,
			"hold_reason": aHold,
		}
	}

	// Latest brief
	var brief map[string]any
	var bVer int
	var bDeliv, bSpecs, bOwner, bWorker string
	if err := s.pool.QueryRow(ctx, `SELECT version, deliverables, specs, owner_notes, worker_visible_summary FROM order_briefs WHERE order_id=$1 ORDER BY version DESC LIMIT 1`, id).
		Scan(&bVer, &bDeliv, &bSpecs, &bOwner, &bWorker); err == nil {
		brief = map[string]any{"version": bVer, "deliverables": bDeliv, "specs": bSpecs, "owner_notes": bOwner, "worker_visible_summary": bWorker}
	}

	// Assets
	type assetRow struct {
		ID              uuid.UUID `json:"id"`
		Kind            string    `json:"kind"`
		Filename        string    `json:"filename"`
		MimeType        string    `json:"mime_type"`
		SizeBytes       int64     `json:"size_bytes"`
		IsWorkerVisible bool      `json:"is_worker_visible"`
		CreatedAt       time.Time `json:"created_at"`
	}
	assets := make([]assetRow, 0)
	if ar, err := s.pool.Query(ctx, `SELECT id, kind, filename, mime_type, size_bytes, is_worker_visible, created_at FROM assets WHERE order_id=$1 ORDER BY created_at DESC`, id); err == nil {
		defer ar.Close()
		for ar.Next() {
			var a assetRow
			if err := ar.Scan(&a.ID, &a.Kind, &a.Filename, &a.MimeType, &a.SizeBytes, &a.IsWorkerVisible, &a.CreatedAt); err == nil {
				assets = append(assets, a)
			}
		}
	}

	// Submissions with files & reviews
	type subFileRow struct {
		ID        uuid.UUID `json:"id"`
		AssetID   uuid.UUID `json:"asset_id"`
		Filename  string    `json:"filename"`
		MimeType  string    `json:"mime_type"`
		SizeBytes int64     `json:"size_bytes"`
		SortOrder int       `json:"sort_order"`
		Caption   string    `json:"caption"`
		SendAs    string    `json:"send_as"`
	}
	type subReviewRow struct {
		Decision  string    `json:"decision"`
		Notes     string    `json:"notes"`
		CreatedAt time.Time `json:"created_at"`
	}
	type subRow struct {
		ID              uuid.UUID      `json:"id"`
		Version         int            `json:"version"`
		BriefVersion    int            `json:"brief_version"`
		Status          string         `json:"status"`
		Notes           string         `json:"notes"`
		SubmittedAt     time.Time      `json:"submitted_at"`
		SubmittedByName string         `json:"submitted_by_name"`
		Files           []subFileRow   `json:"files"`
		Reviews         []subReviewRow `json:"reviews"`
	}
	submissions := make([]subRow, 0)
	if sr, err := s.pool.Query(ctx, `
		SELECT s.id, s.version, s.brief_version, s.status, s.notes, s.submitted_at, COALESCE(u.full_name, '')
		FROM submissions s LEFT JOIN users u ON u.id=s.submitted_by
		WHERE s.order_id=$1 ORDER BY s.version DESC
	`, id); err == nil {
		for sr.Next() {
			var sub subRow
			sub.Files = make([]subFileRow, 0)
			sub.Reviews = make([]subReviewRow, 0)
			if err := sr.Scan(&sub.ID, &sub.Version, &sub.BriefVersion, &sub.Status, &sub.Notes, &sub.SubmittedAt, &sub.SubmittedByName); err == nil {
				submissions = append(submissions, sub)
			}
		}
		sr.Close()
		for idx := range submissions {
			if fr, ferr := s.pool.Query(ctx, `
				SELECT sf.id, sf.asset_id, a.filename, a.mime_type, a.size_bytes, sf.sort_order, sf.caption, sf.send_as
				FROM submission_files sf JOIN assets a ON a.id=sf.asset_id
				WHERE sf.submission_id=$1 ORDER BY sf.sort_order ASC
			`, submissions[idx].ID); ferr == nil {
				for fr.Next() {
					var f subFileRow
					if fr.Scan(&f.ID, &f.AssetID, &f.Filename, &f.MimeType, &f.SizeBytes, &f.SortOrder, &f.Caption, &f.SendAs) == nil {
						submissions[idx].Files = append(submissions[idx].Files, f)
					}
				}
				fr.Close()
			}
			if rr, rerr := s.pool.Query(ctx, `
				SELECT decision, notes, created_at FROM reviews WHERE submission_id=$1 ORDER BY created_at DESC
			`, submissions[idx].ID); rerr == nil {
				for rr.Next() {
					var rv subReviewRow
					if rr.Scan(&rv.Decision, &rv.Notes, &rv.CreatedAt) == nil {
						submissions[idx].Reviews = append(submissions[idx].Reviews, rv)
					}
				}
				rr.Close()
			}
		}
	}

	// Deliveries
	type delRow struct {
		ID               uuid.UUID  `json:"id"`
		SubmissionID     uuid.UUID  `json:"submission_id"`
		SortOrder        int        `json:"sort_order"`
		Filename         string     `json:"filename"`
		Status           string     `json:"status"`
		GatewayMessageID *string    `json:"gateway_message_id"`
		Attempts         int        `json:"attempts"`
		LastError        string     `json:"last_error"`
		SentAt           *time.Time `json:"sent_at"`
	}
	deliveries := make([]delRow, 0)
	if dr, err := s.pool.Query(ctx, `
		SELECT d.id, d.submission_id, sf.sort_order, a.filename, d.status, d.gateway_message_id, d.attempts, d.last_error, d.sent_at
		FROM deliveries d JOIN submission_files sf ON sf.id=d.submission_file_id JOIN assets a ON a.id=sf.asset_id
		WHERE d.order_id=$1 ORDER BY d.sort_order ASC
	`, id); err == nil {
		defer dr.Close()
		for dr.Next() {
			var d delRow
			if dr.Scan(&d.ID, &d.SubmissionID, &d.SortOrder, &d.Filename, &d.Status, &d.GatewayMessageID, &d.Attempts, &d.LastError, &d.SentAt) == nil {
				deliveries = append(deliveries, d)
			}
		}
	}

	// Payments
	type payRow struct {
		ID            uuid.UUID  `json:"id"`
		InvoiceID     *uuid.UUID `json:"invoice_id"`
		Provider      string     `json:"provider"`
		ProviderTxRef string     `json:"provider_tx_ref"`
		Amount        int64      `json:"amount"`
		Status        string     `json:"status"`
		PaidAt        time.Time  `json:"paid_at"`
	}
	payments := make([]payRow, 0)
	if pr, err := s.pool.Query(ctx, `SELECT id, invoice_id, provider, provider_tx_ref, amount, status, paid_at FROM payments WHERE order_id=$1 ORDER BY paid_at DESC`, id); err == nil {
		defer pr.Close()
		for pr.Next() {
			var p payRow
			if pr.Scan(&p.ID, &p.InvoiceID, &p.Provider, &p.ProviderTxRef, &p.Amount, &p.Status, &p.PaidAt) == nil {
				payments = append(payments, p)
			}
		}
	}

	var dpVerify map[string]any
	var dvID uuid.UUID
	var dvStatus, dvErr string
	var dvAmt int64
	var dvVerifiedAt *time.Time
	if s.pool.QueryRow(ctx, `
		SELECT id, status, expected_amount, last_error, verified_at
		FROM dp_verification_requests WHERE order_id=$1 ORDER BY created_at DESC LIMIT 1
	`, id).Scan(&dvID, &dvStatus, &dvAmt, &dvErr, &dvVerifiedAt) == nil {
		dpVerify = map[string]any{
			"id": dvID, "status": dvStatus, "expected_amount": dvAmt,
			"last_error": dvErr, "verified_at": dvVerifiedAt,
		}
	}

	type revApprovalRow struct {
		ID              uuid.UUID  `json:"id"`
		Status          string     `json:"status"`
		RevisionSummary string     `json:"revision_summary"`
		RejectReason    string     `json:"reject_reason"`
		DecidedAt       *time.Time `json:"decided_at"`
		CreatedAt       time.Time  `json:"created_at"`
	}
	revApprovals := make([]revApprovalRow, 0)
	if rar, err := s.pool.Query(ctx, `
		SELECT id, status, revision_summary, COALESCE(reject_reason, ''), decided_at, created_at
		FROM revision_approval_requests
		WHERE order_id = $1
		ORDER BY created_at DESC
		LIMIT 10
	`, id); err == nil {
		defer rar.Close()
		for rar.Next() {
			var ra revApprovalRow
			if rar.Scan(&ra.ID, &ra.Status, &ra.RevisionSummary, &ra.RejectReason, &ra.DecidedAt, &ra.CreatedAt) == nil {
				revApprovals = append(revApprovals, ra)
			}
		}
	}

	type changeHistRow struct {
		ID               uuid.UUID       `json:"id"`
		ActionType       string          `json:"action_type"`
		SourceMessageRef string          `json:"source_message_ref"`
		BeforeSnapshot   json.RawMessage `json:"before_snapshot"`
		AfterSnapshot    json.RawMessage `json:"after_snapshot"`
		Note             string          `json:"note"`
		CreatedAt        time.Time       `json:"created_at"`
	}
	changeHistory := make([]changeHistRow, 0)
	if chr, cerr := s.pool.Query(ctx, `
		SELECT id, action_type, source_message_ref, before_snapshot, after_snapshot, note, created_at
		FROM order_change_history
		WHERE order_id = $1
		ORDER BY created_at DESC
		LIMIT 30
	`, id); cerr == nil {
		defer chr.Close()
		for chr.Next() {
			var ch changeHistRow
			if chr.Scan(&ch.ID, &ch.ActionType, &ch.SourceMessageRef, &ch.BeforeSnapshot, &ch.AfterSnapshot, &ch.Note, &ch.CreatedAt) == nil {
				changeHistory = append(changeHistory, ch)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"order": map[string]any{
			"id": id, "order_code": code, "client_order_number": clientOrderNum, "client_order_label": formatClientOrderNumber(clientOrderNum),
			"group_id": groupID, "group_code": groupCode, "group_position": groupPos,
			"topic": topic, "description": description, "page_count": pageCount,
			"special_instructions": specialInstr, "source_message_ref": sourceMsgRef, "version": version,
			"customer_id": custID, "customer_name": custName, "customer_phone": custPhone, "customer_wa_jid": custWAJID,
			"title": title, "status": status, "payment_status": payStatus,
			"total_amount": total, "discount_amount": disc, "net_amount": net,
			"dp_percent": dpPct, "dp_amount": dpAmt, "paid_amount": paid, "remaining_amount": rem,
			"deadline_at": deadline, "active_quote_version_id": activeQuoteID, "approved_submission_id": approvedSubID,
			"affiliate_id": affID, "is_repeat_order": isRepeat, "needs_owner_price": needsPrice, "latest_source": latestSrc,
			"agent_stage": agentStage, "summary_text": summaryText, "summary_version": summaryVer,
			"client_confirmed_summary_version": confirmedVer, "dp_offered_amount": dpOfferedAmt,
			"dp_qris_sent_at": dpQRISSentAt, "payment_reported_at": paymentReportedAt,
			"form_data": json.RawMessage(rawFormData), "missing_fields": json.RawMessage(rawMissing),
			"open_questions": json.RawMessage(rawOpenQs), "brief_notes": json.RawMessage(rawBriefNotes),
		},
		"change_history":     changeHistory,
		"dp_verification":    dpVerify,
		"revision_approvals": revApprovals,
		"quotes":             quotes,
		"invoices":           invoices,
		"assignment":         jobInfo,
		"brief":              brief,
		"assets":             assets,
		"submissions":        submissions,
		"deliveries":         deliveries,
		"payments":           payments,
	})
}

// handlePatchOrderDetails updates structured Stage 3 order details with optimistic version locking and audit history.
func (s *Server) handlePatchOrderDetails(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		ExpectedVersion     *int       `json:"expected_version"`
		Title               *string    `json:"title"`
		Topic               *string    `json:"topic"`
		Description         *string    `json:"description"`
		PageCount           *int       `json:"page_count"`
		DeadlineAt          *time.Time `json:"deadline_at"`
		SpecialInstructions *string    `json:"special_instructions"`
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

	var brandID uuid.UUID
	var convIDPtr *uuid.UUID
	var curVer int
	var curTitle, curTopic, curDesc, curSpec, curStatus, orderCode string
	var isRecorded bool
	var curPages *int
	var curDL *time.Time
	err = tx.QueryRow(r.Context(), `
		SELECT brand_id, conversation_id, COALESCE(version, 1), title, COALESCE(topic,''), COALESCE(description,''),
		       page_count, deadline_at, COALESCE(special_instructions,''), status, order_code, COALESCE(is_recorded, FALSE)
		FROM orders WHERE id = $1 FOR UPDATE
	`, orderID).Scan(&brandID, &convIDPtr, &curVer, &curTitle, &curTopic, &curDesc, &curPages, &curDL, &curSpec, &curStatus, &orderCode, &isRecorded)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if req.ExpectedVersion != nil && *req.ExpectedVersion != curVer {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "version_conflict", "message": "Data pesanan sudah berubah, silakan muat ulang."})
		return
	}
	before := map[string]any{"title": curTitle, "topic": curTopic, "description": curDesc, "page_count": curPages, "deadline_at": curDL, "special_instructions": curSpec}
	if req.Title != nil && strings.TrimSpace(*req.Title) != "" {
		curTitle = strings.TrimSpace(*req.Title)
	}
	if req.Topic != nil {
		curTopic = strings.TrimSpace(*req.Topic)
	}
	if req.Description != nil {
		curDesc = strings.TrimSpace(*req.Description)
	}
	if req.PageCount != nil {
		if *req.PageCount > 0 {
			p := *req.PageCount
			curPages = &p
		} else {
			curPages = nil
		}
	}
	deadlineChanged := false
	if req.DeadlineAt != nil {
		du := req.DeadlineAt.UTC()
		if curDL == nil || !curDL.Equal(du) {
			deadlineChanged = true
		}
		curDL = &du
	}
	if req.SpecialInstructions != nil {
		curSpec = strings.TrimSpace(*req.SpecialInstructions)
	}
	miss := s.computeOrderMissingFields(curTopic, curPages, curDL)
	missB, _ := json.Marshal(miss)
	if _, err := tx.Exec(r.Context(), `
		UPDATE orders
		SET title=$2, topic=$3, description=$4, page_count=$5, deadline_at=$6, special_instructions=$7,
		    missing_fields=$8, version=version+1, updated_at=NOW()
		WHERE id=$1
	`, orderID, curTitle, curTopic, curDesc, curPages, curDL, curSpec, missB); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	after := map[string]any{"title": curTitle, "topic": curTopic, "description": curDesc, "page_count": curPages, "deadline_at": curDL, "special_instructions": curSpec}
	recordOrderChangeHistoryTx(r.Context(), tx, brandID, orderID, convIDPtr, "ADMIN_EDIT", "", before, after, "Diubah oleh "+actor.FullName)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	if deadlineChanged && curStatus == "active" && isRecorded {
		s.sendOwnerPriorityQueueUpdate(r.Context(), brandID, "", "Update Deadline: "+orderCode)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": orderID, "version": curVer + 1, "title": curTitle, "topic": curTopic,
		"description": curDesc, "page_count": curPages, "deadline_at": curDL,
		"special_instructions": curSpec, "missing_fields": miss,
	})
}

func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id", "message": "ID pesanan tidak valid"})
		return
	}
	var req struct {
		Reason         string `json:"reason"`
		DeviceID       string `json:"device_id"`
		NotifyCustomer *bool  `json:"notify_customer"`
		CustomMessage  string `json:"custom_message"`
	}
	_ = readJSON(r, &req)
	notifyCustomer := true
	if req.NotifyCustomer != nil {
		notifyCustomer = *req.NotifyCustomer
	}
	reason := strings.TrimSpace(req.Reason)
	defaultReason := false
	if reason == "" {
		reason = "Dibatalkan oleh owner"
		defaultReason = true
	}

	var brandID, customerID, convID uuid.UUID
	var orderCode, title, topic, curStatus, custName, waJID, convDeviceID string
	var clientOrderNum int
	var isRecorded bool
	err = s.pool.QueryRow(r.Context(), `
		SELECT o.brand_id, o.customer_id, o.order_code, o.title, COALESCE(o.topic, ''),
		       COALESCE(o.client_order_number, 0), o.status, COALESCE(o.is_recorded, FALSE),
		       c.name, c.wa_jid,
		       COALESCE(cv.id, '00000000-0000-0000-0000-000000000000'::uuid),
		       COALESCE(cv.gateway_device_id, '')
		FROM orders o
		JOIN customers c ON c.id = o.customer_id
		LEFT JOIN conversations cv ON cv.customer_id = c.id
		WHERE o.id = $1
		LIMIT 1
	`, orderID).Scan(
		&brandID, &customerID, &orderCode, &title, &topic,
		&clientOrderNum, &curStatus, &isRecorded, &custName, &waJID, &convID, &convDeviceID,
	)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Pesanan tidak ditemukan"})
		return
	}
	if actor != nil && actor.Role == "worker" && !s.userHasBrandAccess(r.Context(), actor, brandID, true) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "cs_forbidden", "message": "Anda tidak memiliki akses CS untuk membatalkan pesanan brand ini"})
		return
	}
	if curStatus == "closed" || curStatus == "cancelled" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "cannot_cancel", "message": "Pesanan sudah selesai atau sudah dibatalkan"})
		return
	}

	tag, err := s.pool.Exec(r.Context(), `
		UPDATE orders SET status='cancelled', agent_stage=NULL, updated_at=NOW()
		WHERE id=$1 AND status NOT IN ('closed','cancelled')
	`, orderID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": "Gagal membatalkan pesanan"})
		return
	}
	if tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "cannot_cancel", "message": "Pesanan sudah selesai atau sudah dibatalkan"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `
		UPDATE schedules SET status='cancelled', cancel_reason=$2, updated_at=NOW()
		WHERE order_id=$1 AND status='scheduled'
	`, orderID, reason)
	_, _ = s.pool.Exec(r.Context(), `
		UPDATE invoices SET status='cancelled', updated_at=NOW()
		WHERE order_id=$1 AND status IN ('created','pending')
	`, orderID)
	_, _ = s.pool.Exec(r.Context(), `
		UPDATE payment_verifications SET status='cancelled', updated_at=NOW()
		WHERE order_id=$1 AND status='pending'
	`, orderID)

	beforeSnap, _ := json.Marshal(map[string]any{"status": curStatus})
	afterSnap, _ := json.Marshal(map[string]any{"status": "cancelled"})
	var convPtr *uuid.UUID
	if convID != uuid.Nil {
		cid := convID
		convPtr = &cid
	}
	_, _ = s.pool.Exec(r.Context(), `
		INSERT INTO order_change_history (id, brand_id, order_id, conversation_id, action_type, before_snapshot, after_snapshot, note)
		VALUES ($1, $2, $3, $4, 'cancel', $5, $6, $7)
	`, uuid.New(), brandID, orderID, convPtr, beforeSnap, afterSnap, reason)

	notified := false
	notifyErr := ""
	notifyMsg := ""
	gwMsgID := ""

	cleanJID := strings.TrimSpace(waJID)
	if notifyCustomer && cleanJID != "" && !strings.HasSuffix(strings.ToLower(cleanJID), "@g.us") {
		orderLabel := strings.TrimSpace(formatClientOrderLabel(clientOrderNum, title, topic))
		if orderLabel == "" {
			orderLabel = strings.TrimSpace(title)
		}
		if orderLabel == "" {
			orderLabel = "pesanan Anda"
		}
		if strings.TrimSpace(req.CustomMessage) != "" {
			notifyMsg = formatClientSafeReply(r.Context(), s, strings.TrimSpace(req.CustomMessage), "")
		}
		if notifyMsg == "" {
			if !defaultReason && !strings.EqualFold(reason, "Dibatalkan oleh owner") {
				notifyMsg = fmt.Sprintf(
					"Halo Kak, kami informasikan bahwa pesanan %s telah dibatalkan.\n\nAlasan: %s\n\nJika Kakak ingin memesan kembali atau ada yang ingin ditanyakan, silakan hubungi kami kapan saja ya 😊",
					orderLabel, reason,
				)
			} else {
				notifyMsg = fmt.Sprintf(
					"Halo Kak, kami informasikan bahwa pesanan %s telah dibatalkan.\n\nJika Kakak ingin memesan kembali atau ada yang ingin ditanyakan, silakan hubungi kami kapan saja ya 😊",
					orderLabel,
				)
			}
		}

		sendDeviceID := strings.TrimSpace(req.DeviceID)
		if sendDeviceID == "" {
			sendDeviceID = strings.TrimSpace(convDeviceID)
		}
		if sendDeviceID == "" {
			_ = s.pool.QueryRow(r.Context(), `SELECT device_id FROM brand_devices WHERE brand_id = $1 LIMIT 1`, brandID).Scan(&sendDeviceID)
		}
		if sendDeviceID == "" {
			sendDeviceID = s.cfg.GowaDeviceID
		}
		if convID == uuid.Nil {
			_, convID, _, _ = s.ensureCustomerForJIDWithDevice(r.Context(), sendDeviceID, cleanJID, custName)
		}
		var sendErr error
		gwMsgID, sendErr = s.sendOutboundStageText(r.Context(), brandID, convID, sendDeviceID, cleanJID, notifyMsg, "owner_ui")
		if sendErr != nil {
			notifyErr = sendErr.Error()
		} else {
			notified = true
			s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
				"event": "message", "device_id": sendDeviceID, "chat_jid": cleanJID, "message_id": gwMsgID,
			}}, "owner")
		}
	}

	s.audit(r.Context(), actor, "order.cancelled", "order", orderID.String(), map[string]any{
		"order_code":         orderCode,
		"reason":             reason,
		"notified":           notified,
		"notify_error":       notifyErr,
		"gateway_message_id": gwMsgID,
	})
	if curStatus == "active" && isRecorded {
		s.sendOwnerPriorityQueueUpdate(r.Context(), brandID, strings.TrimSpace(convDeviceID), "Pesanan Dibatalkan: "+orderCode)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":             "cancelled",
		"reason":             reason,
		"notified":           notified,
		"notify_error":       notifyErr,
		"notify_message":     notifyMsg,
		"gateway_message_id": gwMsgID,
	})
}

func (s *Server) handleApproveOrderPrice(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Scope     string `json:"scope"`
		Subtotal  int64  `json:"subtotal"`
		Discount  int64  `json:"discount"`
		DPPercent int    `json:"dp_percent"`
		Notes     string `json:"notes"`
		Reject    bool   `json:"reject"`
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

	if req.Reject {
		_, _ = tx.Exec(r.Context(), `UPDATE quote_versions SET status='rejected' WHERE order_id=$1 AND status IN ('pending_owner','sent')`, orderID)
		_, _ = tx.Exec(r.Context(), `UPDATE orders SET needs_owner_price=FALSE, updated_at=NOW() WHERE id=$1`, orderID)
		_, _ = tx.Exec(r.Context(), `INSERT INTO approvals (id, order_id, approval_type, status, decided_by, notes, decided_at) VALUES ($1,$2,'custom_price','rejected',$3,$4,NOW())`, uuid.New(), orderID, actor.UserID, req.Notes)
		_ = tx.Commit(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"status": "rejected"})
		return
	}
	if req.Subtotal <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_amount", "message": "Harga harus lebih besar dari 0"})
		return
	}
	if req.DPPercent <= 0 || req.DPPercent > 100 {
		req.DPPercent = 30
	}
	total := req.Subtotal - req.Discount
	if total < 0 {
		total = 0
	}
	dpAmt := (total * int64(req.DPPercent)) / 100

	_, _ = tx.Exec(r.Context(), `UPDATE quote_versions SET status='superseded' WHERE order_id=$1 AND status IN ('pending_owner','sent')`, orderID)
	var nextVer int
	_ = tx.QueryRow(r.Context(), `SELECT COALESCE(MAX(version), 0) + 1 FROM quote_versions WHERE order_id = $1`, orderID).Scan(&nextVer)
	qid := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO quote_versions (id, order_id, version, scope, subtotal, discount, total, dp_amount, status, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'sent',$9)
	`, qid, orderID, nextVer, req.Scope, req.Subtotal, req.Discount, total, dpAmt, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	_, _ = tx.Exec(r.Context(), `
		UPDATE orders SET total_amount=$2, discount_amount=$3, net_amount=$4, dp_percent=$5, dp_amount=$6, remaining_amount=GREATEST(0, $4 - paid_amount),
		                  active_quote_version_id=$7, needs_owner_price=FALSE, updated_at=NOW()
		WHERE id=$1
	`, orderID, req.Subtotal, req.Discount, total, req.DPPercent, dpAmt, qid)
	_, _ = tx.Exec(r.Context(), `INSERT INTO approvals (id, order_id, approval_type, status, decided_by, notes, decided_at) VALUES ($1,$2,'custom_price','approved',$3,$4,NOW())`, uuid.New(), orderID, actor.UserID, req.Notes)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "order.price_approved", "order", orderID.String(), map[string]any{"quote_version": nextVer, "total": total, "dp_amount": dpAmt})
	writeJSON(w, http.StatusOK, map[string]any{"quote_id": qid, "version": nextVer, "total": total, "dp_amount": dpAmt, "status": "sent"})
}

func (s *Server) handleAcceptQuote(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		QuoteID uuid.UUID `json:"quote_id"`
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

	var qStatus string
	var sub, disc, total, dp int64
	err = tx.QueryRow(r.Context(), `SELECT status, subtotal, discount, total, dp_amount FROM quote_versions WHERE id=$1 AND order_id=$2 FOR UPDATE`, req.QuoteID, orderID).
		Scan(&qStatus, &sub, &disc, &total, &dp)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "quote_not_found"})
		return
	}
	if qStatus == "accepted" {
		_ = tx.Commit(r.Context())
		writeJSON(w, http.StatusOK, map[string]any{"status": "accepted", "idempotent": true})
		return
	}
	if qStatus != "sent" {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "quote_not_acceptable", "message": "Penawaran sudah diganti atau belum disetujui owner"})
		return
	}
	_, _ = tx.Exec(r.Context(), `UPDATE quote_versions SET status='superseded' WHERE order_id=$1 AND id<>$2 AND status='sent'`, orderID, req.QuoteID)
	_, _ = tx.Exec(r.Context(), `UPDATE quote_versions SET status='accepted' WHERE id=$1`, req.QuoteID)
	_, _ = tx.Exec(r.Context(), `
		UPDATE orders SET total_amount=$2, discount_amount=$3, net_amount=$4, dp_amount=$5, remaining_amount=GREATEST(0, $4 - paid_amount),
		                  active_quote_version_id=$6, status=CASE WHEN status='draft' THEN 'awaiting_initial_payment' ELSE status END, updated_at=NOW()
		WHERE id=$1
	`, orderID, sub, disc, total, dp, req.QuoteID)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "order.quote_accepted", "order", orderID.String(), map[string]any{"quote_id": req.QuoteID, "total": total})
	writeJSON(w, http.StatusOK, map[string]any{"status": "accepted", "net_amount": total, "dp_amount": dp})
}

func (s *Server) handleLinkMessageToOrder(w http.ResponseWriter, r *http.Request) {
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		MessageID uuid.UUID `json:"message_id"`
		Relation  string    `json:"relation_type"`
	}
	if err := readJSON(r, &req); err != nil || req.MessageID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	if req.Relation == "" {
		req.Relation = "context"
	}
	_, _ = s.pool.Exec(r.Context(), `
		INSERT INTO order_messages (order_id, message_id, relation_type) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING
	`, orderID, req.MessageID, req.Relation)
	writeJSON(w, http.StatusOK, map[string]any{"status": "linked"})
}
