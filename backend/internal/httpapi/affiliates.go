package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/auth"
)

// maybeRecordPendingCommissionTx atomically determines first vs repeat order & records exactly 1 commission per order (AFF-02, AFF-03, U11, V11).
func (s *Server) maybeRecordPendingCommissionTx(ctx context.Context, tx pgx.Tx, orderID, customerID uuid.UUID) {
	var affID *uuid.UUID
	var orderBrandID uuid.UUID
	var totalAmt, netAmt int64
	if err := tx.QueryRow(ctx, `SELECT affiliate_id, brand_id, total_amount, net_amount FROM orders WHERE id=$1`, orderID).Scan(&affID, &orderBrandID, &totalAmt, &netAmt); err != nil || affID == nil {
		return
	}
	if orderBrandID == uuid.Nil {
		orderBrandID = defaultBrandID
	}

	// Lock customer row to serialize concurrent first-order decisions atomically!
	var firstPaidOrder *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT first_paid_order_id FROM customers WHERE id=$1 FOR UPDATE`, customerID).Scan(&firstPaidOrder); err != nil {
		return
	}

	classification := "repeat"
	var decisionSeq int64 = 2
	if firstPaidOrder == nil {
		classification = "first"
		decisionSeq = 1
		_, _ = tx.Exec(ctx, `UPDATE customers SET first_paid_order_id=$2, updated_at=NOW() WHERE id=$1`, customerID, orderID)
	} else if *firstPaidOrder == orderID {
		classification = "first"
		decisionSeq = 1
	}

	// Fetch active commission rule FOR THIS BRAND (fallback to default brand rule if none defined yet).
	var ruleID uuid.UUID
	var firstBps, repeatBps int
	var firstCap, repeatCap int64
	var basisMode string
	err := tx.QueryRow(ctx, `
		SELECT id, first_order_rate_bps, first_order_cap, repeat_order_rate_bps, repeat_order_cap, basis
		FROM commission_rules WHERE brand_id=$1 AND is_active=TRUE ORDER BY version DESC LIMIT 1
	`, orderBrandID).Scan(&ruleID, &firstBps, &firstCap, &repeatBps, &repeatCap, &basisMode)
	if err != nil {
		err = tx.QueryRow(ctx, `
			SELECT id, first_order_rate_bps, first_order_cap, repeat_order_rate_bps, repeat_order_cap, basis
			FROM commission_rules WHERE is_active=TRUE ORDER BY version DESC LIMIT 1
		`).Scan(&ruleID, &firstBps, &firstCap, &repeatBps, &repeatCap, &basisMode)
		if err != nil {
			return
		}
	}

	basis := netAmt
	if basisMode == "before_discount" {
		basis = totalAmt
	}
	rateBps := repeatBps
	capAmt := repeatCap
	if classification == "first" {
		rateBps = firstBps
		capAmt = firstCap
	}
	computed := (basis * int64(rateBps)) / 10000
	if capAmt > 0 && computed > capAmt {
		computed = capAmt
	}

	commID := uuid.New()
	tag, err := tx.Exec(ctx, `
		INSERT INTO commissions (id, brand_id, order_id, affiliate_id, rule_id, order_classification, basis_amount, rate_bps, cap_amount, computed_amount, status, decision_seq)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',$11)
		ON CONFLICT (order_id) DO NOTHING
	`, commID, orderBrandID, orderID, *affID, ruleID, classification, basis, rateBps, capAmt, computed, decisionSeq)
	if err != nil || tag.RowsAffected() == 0 {
		return
	}

	_, _ = tx.Exec(ctx, `
		INSERT INTO wallet_entries (id, brand_id, affiliate_id, order_id, commission_id, bucket, delta_amount, entry_type, reason)
		VALUES ($1,$2,$3,$4,$5,'pending',$6,'commission_pending',$7)
	`, uuid.New(), orderBrandID, *affID, orderID, commID, computed, fmt.Sprintf("Komisi %s tertunda saat DP/lunas terverifikasi", classification))
}

// releaseCommissionOnOrderClosedTx moves pending commission to available once order is paid_full & all files sent (AFF-04).
func (s *Server) releaseCommissionOnOrderClosedTx(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) {
	var commID, affID uuid.UUID
	var amt int64
	err := tx.QueryRow(ctx, `
		SELECT id, affiliate_id, computed_amount FROM commissions
		WHERE order_id=$1 AND status='pending' FOR UPDATE
	`, orderID).Scan(&commID, &affID, &amt)
	if err != nil {
		return
	}
	_, _ = tx.Exec(ctx, `UPDATE commissions SET status='available', updated_at=NOW() WHERE id=$1`, commID)
	_, _ = tx.Exec(ctx, `
		INSERT INTO wallet_entries (id, affiliate_id, order_id, commission_id, bucket, delta_amount, entry_type, reason)
		VALUES ($1,$2,$3,$4,'pending',$5,'commission_released','Pelepasan komisi ke saldo tersedia')
	`, uuid.New(), affID, orderID, commID, -amt)
	_, _ = tx.Exec(ctx, `
		INSERT INTO wallet_entries (id, affiliate_id, order_id, commission_id, bucket, delta_amount, entry_type, reason)
		VALUES ($1,$2,$3,$4,'available',$5,'commission_available','Pesanan lunas dan seluruh hasil terkirim')
	`, uuid.New(), affID, orderID, commID, amt)
}

func (s *Server) handleListAffiliatesAdmin(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT a.id, a.display_code, u.full_name, u.email, a.status,
		       COALESCE((SELECT code FROM referral_codes rc WHERE rc.affiliate_id=a.id AND rc.is_active=TRUE AND ($1::uuid IS NULL OR rc.brand_id=$1) LIMIT 1), '') AS ref_code,
		       COALESCE((SELECT SUM(delta_amount) FROM wallet_entries we WHERE we.affiliate_id=a.id AND we.bucket='pending' AND ($1::uuid IS NULL OR we.brand_id=$1)), 0)::bigint,
		       COALESCE((SELECT SUM(delta_amount) FROM wallet_entries we WHERE we.affiliate_id=a.id AND we.bucket='available' AND ($1::uuid IS NULL OR we.brand_id=$1)), 0)::bigint,
		       COALESCE((SELECT SUM(delta_amount) FROM wallet_entries we WHERE we.affiliate_id=a.id AND we.bucket='locked' AND ($1::uuid IS NULL OR we.brand_id=$1)), 0)::bigint,
		       COALESCE((SELECT SUM(delta_amount) FROM wallet_entries we WHERE we.affiliate_id=a.id AND we.bucket='paid_out' AND ($1::uuid IS NULL OR we.brand_id=$1)), 0)::bigint
		FROM affiliate_accounts a
		JOIN users u ON u.id = a.user_id
		ORDER BY a.created_at ASC
	`, brandFilter)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID           uuid.UUID `json:"id"`
		DisplayCode  string    `json:"display_code"`
		FullName     string    `json:"full_name"`
		Email        string    `json:"email"`
		Status       string    `json:"status"`
		ReferralCode string    `json:"referral_code"`
		Pending      int64     `json:"pending"`
		Available    int64     `json:"available"`
		Locked       int64     `json:"locked"`
		PaidOut      int64     `json:"paid_out"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.DisplayCode, &it.FullName, &it.Email, &it.Status, &it.ReferralCode, &it.Pending, &it.Available, &it.Locked, &it.PaidOut); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateAffiliateAdmin(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		FullName     string `json:"full_name"`
		Phone        string `json:"phone"`
		ReferralCode string `json:"referral_code"`
		DisplayCode  string `json:"display_code"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	email := strings.ToLower(strings.TrimSpace(req.Email))
	name := strings.TrimSpace(req.FullName)
	refCode := strings.ToUpper(strings.TrimSpace(req.ReferralCode))
	if email == "" || name == "" || len(req.Password) < 8 || refCode == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama, email, kata sandi (min 8 karakter), dan kode referral wajib diisi"})
		return
	}
	pwHash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "hash_error"})
		return
	}
	displayCode := strings.ToUpper(strings.TrimSpace(req.DisplayCode))
	if displayCode == "" {
		displayCode = "AF-" + strings.ToUpper(uuid.NewString()[:4])
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	userID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO users (id, email, password_hash, full_name, phone, role, is_active, avatar_seed)
		VALUES ($1,$2,$3,$4,$5,'affiliate',TRUE,$6)
	`, userID, email, pwHash, name, strings.TrimSpace(req.Phone), strings.ToLower(strings.Split(name, " ")[0]))
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "email_exists", "message": "Email sudah terdaftar"})
		return
	}
	affID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO affiliate_accounts (id, user_id, display_code, status)
		VALUES ($1,$2,$3,'active')
	`, affID, userID, displayCode)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "affiliate_exists", "message": "Kode afiliasi sudah digunakan"})
		return
	}
	rcID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO referral_codes (id, affiliate_id, code, is_active)
		VALUES ($1,$2,$3,TRUE)
	`, rcID, affID, refCode)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "referral_code_exists", "message": "Kode referral sudah digunakan"})
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "affiliate.created", "affiliate", affID.String(), map[string]any{"email": email, "referral_code": refCode})
	writeJSON(w, http.StatusCreated, map[string]any{"id": affID, "user_id": userID, "display_code": displayCode, "referral_code": refCode})
}

func (s *Server) handleGetCommissionRules(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	var rows pgx.Rows
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT cr.id, cr.brand_id, b.name, cr.version, cr.first_order_rate_bps, cr.first_order_cap, cr.repeat_order_rate_bps, cr.repeat_order_cap,
			       cr.basis, cr.min_withdrawal, cr.point_conversion_rate, cr.payout_eta_days, cr.is_active, cr.created_at
			FROM commission_rules cr JOIN brands b ON b.id=cr.brand_id WHERE cr.brand_id=$1 ORDER BY cr.version DESC LIMIT 20
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT cr.id, cr.brand_id, b.name, cr.version, cr.first_order_rate_bps, cr.first_order_cap, cr.repeat_order_rate_bps, cr.repeat_order_cap,
			       cr.basis, cr.min_withdrawal, cr.point_conversion_rate, cr.payout_eta_days, cr.is_active, cr.created_at
			FROM commission_rules cr JOIN brands b ON b.id=cr.brand_id ORDER BY b.name ASC, cr.version DESC LIMIT 40
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type rule struct {
		ID                  uuid.UUID `json:"id"`
		BrandID             uuid.UUID `json:"brand_id"`
		BrandName           string    `json:"brand_name"`
		Version             int       `json:"version"`
		FirstOrderRateBps   int       `json:"first_order_rate_bps"`
		FirstOrderCap       int64     `json:"first_order_cap"`
		RepeatOrderRateBps  int       `json:"repeat_order_rate_bps"`
		RepeatOrderCap      int64     `json:"repeat_order_cap"`
		Basis               string    `json:"basis"`
		MinWithdrawal       int64     `json:"min_withdrawal"`
		PointConversionRate int       `json:"point_conversion_rate"`
		PayoutETADays       int       `json:"payout_eta_days"`
		IsActive            bool      `json:"is_active"`
		CreatedAt           time.Time `json:"created_at"`
	}
	out := make([]rule, 0)
	for rows.Next() {
		var rr rule
		if err := rows.Scan(&rr.ID, &rr.BrandID, &rr.BrandName, &rr.Version, &rr.FirstOrderRateBps, &rr.FirstOrderCap, &rr.RepeatOrderRateBps, &rr.RepeatOrderCap, &rr.Basis, &rr.MinWithdrawal, &rr.PointConversionRate, &rr.PayoutETADays, &rr.IsActive, &rr.CreatedAt); err == nil {
			out = append(out, rr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateCommissionRule(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		BrandID             *uuid.UUID `json:"brand_id"`
		FirstOrderRateBps   int        `json:"first_order_rate_bps"`
		FirstOrderCap       int64      `json:"first_order_cap"`
		RepeatOrderRateBps  int        `json:"repeat_order_rate_bps"`
		RepeatOrderCap      int64      `json:"repeat_order_cap"`
		Basis               string     `json:"basis"`
		MinWithdrawal       int64      `json:"min_withdrawal"`
		PointConversionRate int        `json:"point_conversion_rate"`
		PayoutETADays       int        `json:"payout_eta_days"`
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
	if req.Basis != "before_discount" {
		req.Basis = "after_discount"
	}
	if req.PointConversionRate <= 0 {
		req.PointConversionRate = 1
	}
	if req.PayoutETADays <= 0 {
		req.PayoutETADays = 2
	}
	var nextVer int
	_ = s.pool.QueryRow(r.Context(), `SELECT COALESCE(MAX(version), 0) + 1 FROM commission_rules WHERE brand_id=$1`, brandID).Scan(&nextVer)
	_, _ = s.pool.Exec(r.Context(), `UPDATE commission_rules SET is_active=FALSE WHERE brand_id=$1 AND is_active=TRUE`, brandID)
	id := uuid.New()
	_, err := s.pool.Exec(r.Context(), `
		INSERT INTO commission_rules (id, brand_id, version, first_order_rate_bps, first_order_cap, repeat_order_rate_bps, repeat_order_cap, basis, min_withdrawal, point_conversion_rate, payout_eta_days, is_active, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,TRUE,$12)
	`, id, brandID, nextVer, req.FirstOrderRateBps, req.FirstOrderCap, req.RepeatOrderRateBps, req.RepeatOrderCap, req.Basis, req.MinWithdrawal, req.PointConversionRate, req.PayoutETADays, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(r.Context(), actor, "affiliate.rule_created", "commission_rule", id.String(), map[string]any{"brand_id": brandID, "version": nextVer})
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "brand_id": brandID, "version": nextVer})
}

func (s *Server) handleCreateWithdrawal(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	affID, ok := s.resolveAffiliateID(r.Context(), p)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	var req struct {
		Amount         int64  `json:"amount"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if req.IdempotencyKey == "" {
		req.IdempotencyKey = uuid.NewString()
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	// Idempotency check
	var exID uuid.UUID
	var exStatus string
	var exAmt int64
	if err := tx.QueryRow(ctx, `SELECT id, status, amount FROM withdrawals WHERE idempotency_key=$1 AND affiliate_id=$2`, req.IdempotencyKey, affID).Scan(&exID, &exStatus, &exAmt); err == nil {
		_ = tx.Commit(ctx)
		writeJSON(w, http.StatusOK, map[string]any{"id": exID, "status": exStatus, "amount": exAmt, "idempotent": true})
		return
	}

	// Serialize parallel withdrawal attempts for this affiliate (U12)!
	var lockID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM affiliate_accounts WHERE id=$1 FOR UPDATE`, affID).Scan(&lockID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	var minWd int64 = 50000
	var etaDays = 2
	_ = tx.QueryRow(ctx, `SELECT min_withdrawal, payout_eta_days FROM commission_rules WHERE is_active=TRUE ORDER BY version DESC LIMIT 1`).Scan(&minWd, &etaDays)
	if req.Amount < minWd {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "below_minimum", "message": fmt.Sprintf("Nominal minimal pencairan adalah Rp%d", minWd)})
		return
	}

	var avail int64
	_ = tx.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount), 0)::bigint FROM wallet_entries WHERE affiliate_id=$1 AND bucket='available'`, affID).Scan(&avail)
	if req.Amount > avail {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "insufficient_balance", "message": "Saldo tersedia tidak mencukupi untuk pengajuan ini", "available": avail})
		return
	}

	// Snapshot payout account at request time
	var bank, accNum, holder string
	if err := tx.QueryRow(ctx, `SELECT bank_name, account_number, account_holder FROM payout_accounts WHERE affiliate_id=$1 AND is_default=TRUE LIMIT 1`, affID).Scan(&bank, &accNum, &holder); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "payout_account_missing", "message": "Lengkapi rekening tujuan terlebih dahulu"})
		return
	}

	wdID := uuid.New()
	eta := time.Now().UTC().Add(time.Duration(etaDays) * 24 * time.Hour)
	_, err = tx.Exec(ctx, `
		INSERT INTO withdrawals (id, affiliate_id, idempotency_key, amount, status, estimated_complete_at, bank_name_snapshot, account_number_snapshot, account_holder_snapshot)
		VALUES ($1,$2,$3,$4,'requested',$5,$6,$7,$8)
	`, wdID, affID, req.IdempotencyKey, req.Amount, eta, bank, accNum, holder)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "duplicate_request"})
		return
	}

	// Atomically move amount from available -> locked
	_, _ = tx.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, withdrawal_id, bucket, delta_amount, entry_type, reason, created_by) VALUES ($1,$2,$3,'available',$4,'withdrawal_lock','Saldo ditahan untuk pengajuan pencairan',$5)`,
		uuid.New(), affID, wdID, -req.Amount, p.UserID)
	_, _ = tx.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, withdrawal_id, bucket, delta_amount, entry_type, reason, created_by) VALUES ($1,$2,$3,'locked',$4,'withdrawal_lock','Nominal terkunci menunggu transfer owner',$5)`,
		uuid.New(), affID, wdID, req.Amount, p.UserID)

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(ctx, p, "withdrawal.requested", "withdrawal", wdID.String(), map[string]any{"amount": req.Amount, "bank": bank})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":                    wdID,
		"amount":                req.Amount,
		"status":                "requested",
		"estimated_complete_at": eta,
		"bank_name":             bank,
		"account_number_masked": maskAccount(accNum),
		"account_holder":        holder,
	})
}

func (s *Server) handleListWithdrawals(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	var sql string
	var args []any
	if p.Role == "owner" {
		sql = `
			SELECT w.id, w.affiliate_id, u.full_name, w.amount, w.status, w.estimated_complete_at,
			       w.bank_name_snapshot, w.account_number_snapshot, w.account_holder_snapshot,
			       w.transfer_ref, w.rejection_reason, w.created_at, w.processed_at
			FROM withdrawals w
			JOIN affiliate_accounts a ON a.id = w.affiliate_id
			JOIN users u ON u.id = a.user_id
			ORDER BY w.created_at DESC LIMIT 100
		`
	} else {
		affID, ok := s.resolveAffiliateID(r.Context(), p)
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{}})
			return
		}
		sql = `
			SELECT w.id, w.affiliate_id, u.full_name, w.amount, w.status, w.estimated_complete_at,
			       w.bank_name_snapshot, w.account_number_snapshot, w.account_holder_snapshot,
			       w.transfer_ref, w.rejection_reason, w.created_at, w.processed_at
			FROM withdrawals w
			JOIN affiliate_accounts a ON a.id = w.affiliate_id
			JOIN users u ON u.id = a.user_id
			WHERE w.affiliate_id = $1
			ORDER BY w.created_at DESC LIMIT 50
		`
		args = []any{affID}
	}

	rows, err := s.pool.Query(r.Context(), sql, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID              uuid.UUID  `json:"id"`
		AffiliateID     uuid.UUID  `json:"affiliate_id"`
		AffiliateName   string     `json:"affiliate_name"`
		Amount          int64      `json:"amount"`
		Status          string     `json:"status"`
		EstimatedAt     time.Time  `json:"estimated_complete_at"`
		BankName        string     `json:"bank_name"`
		AccountMasked   string     `json:"account_number_masked"`
		AccountHolder   string     `json:"account_holder"`
		TransferRef     string     `json:"transfer_ref"`
		RejectionReason string     `json:"rejection_reason"`
		CreatedAt       time.Time  `json:"created_at"`
		ProcessedAt     *time.Time `json:"processed_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		var acc string
		if err := rows.Scan(&it.ID, &it.AffiliateID, &it.AffiliateName, &it.Amount, &it.Status, &it.EstimatedAt, &it.BankName, &acc, &it.AccountHolder, &it.TransferRef, &it.RejectionReason, &it.CreatedAt, &it.ProcessedAt); err == nil {
			it.AccountMasked = maskAccount(acc)
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleProcessWithdrawal(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	wdID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Action      string `json:"action"` // processing | succeed | reject
		TransferRef string `json:"transfer_ref"`
		Reason      string `json:"reason"`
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

	var affID uuid.UUID
	var amount int64
	var status string
	if err := tx.QueryRow(ctx, `SELECT affiliate_id, amount, status FROM withdrawals WHERE id=$1 FOR UPDATE`, wdID).Scan(&affID, &amount, &status); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	switch req.Action {
	case "processing":
		if status == "succeeded" || status == "rejected" {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already_final"})
			return
		}
		_, _ = tx.Exec(ctx, `UPDATE withdrawals SET status='processing', updated_at=NOW() WHERE id=$1`, wdID)
		_ = tx.Commit(ctx)
		writeJSON(w, http.StatusOK, map[string]any{"id": wdID, "status": "processing"})

	case "succeed":
		// U13: Double-click succeed MUST be idempotent (single debit, single ref)!
		if status == "succeeded" {
			_ = tx.Commit(ctx)
			writeJSON(w, http.StatusOK, map[string]any{"id": wdID, "status": "succeeded", "idempotent": true})
			return
		}
		if status == "rejected" {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already_rejected"})
			return
		}
		if strings.TrimSpace(req.TransferRef) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "transfer_ref_required", "message": "Referensi transfer wajib diisi"})
			return
		}
		_, _ = tx.Exec(ctx, `UPDATE withdrawals SET status='succeeded', transfer_ref=$2, processed_by=$3, processed_at=NOW(), updated_at=NOW() WHERE id=$1`, wdID, strings.TrimSpace(req.TransferRef), actor.UserID)
		_, _ = tx.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, withdrawal_id, bucket, delta_amount, entry_type, reason, created_by) VALUES ($1,$2,$3,'locked',$4,'withdrawal_paid','Transfer manual berhasil',$5)`,
			uuid.New(), affID, wdID, -amount, actor.UserID)
		_, _ = tx.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, withdrawal_id, bucket, delta_amount, entry_type, reason, created_by) VALUES ($1,$2,$3,'paid_out',$4,'withdrawal_paid','Pencairan selesai',$5)`,
			uuid.New(), affID, wdID, amount, actor.UserID)
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}
		s.audit(ctx, actor, "withdrawal.succeeded", "withdrawal", wdID.String(), map[string]any{"amount": amount, "transfer_ref": req.TransferRef})
		writeJSON(w, http.StatusOK, map[string]any{"id": wdID, "status": "succeeded", "transfer_ref": req.TransferRef})

	case "reject":
		if status == "rejected" {
			_ = tx.Commit(ctx)
			writeJSON(w, http.StatusOK, map[string]any{"id": wdID, "status": "rejected", "idempotent": true})
			return
		}
		if status == "succeeded" {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already_succeeded"})
			return
		}
		if strings.TrimSpace(req.Reason) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "reason_required"})
			return
		}
		_, _ = tx.Exec(ctx, `UPDATE withdrawals SET status='rejected', rejection_reason=$2, processed_by=$3, processed_at=NOW(), updated_at=NOW() WHERE id=$1`, wdID, strings.TrimSpace(req.Reason), actor.UserID)
		_, _ = tx.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, withdrawal_id, bucket, delta_amount, entry_type, reason, created_by) VALUES ($1,$2,$3,'locked',$4,'withdrawal_refund','Pencairan ditolak, saldo dikembalikan',$5)`,
			uuid.New(), affID, wdID, -amount, actor.UserID)
		_, _ = tx.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, withdrawal_id, bucket, delta_amount, entry_type, reason, created_by) VALUES ($1,$2,$3,'available',$4,'withdrawal_refund',$5,$6)`,
			uuid.New(), affID, wdID, amount, strings.TrimSpace(req.Reason), actor.UserID)
		if err := tx.Commit(ctx); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
			return
		}
		s.audit(ctx, actor, "withdrawal.rejected", "withdrawal", wdID.String(), map[string]any{"amount": amount, "reason": req.Reason})
		writeJSON(w, http.StatusOK, map[string]any{"id": wdID, "status": "rejected"})

	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_action"})
	}
}
