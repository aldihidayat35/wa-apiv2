package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

func (s *Server) handleListActions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	type actionItem struct {
		ID         string     `json:"id"`
		BrandID    uuid.UUID  `json:"brand_id"`
		BrandName  string     `json:"brand_name"`
		BrandColor string     `json:"brand_color"`
		Kind       string     `json:"kind"`
		Title      string     `json:"title"`
		Subtitle   string     `json:"subtitle"`
		Href       string     `json:"href"`
		Severity   string     `json:"severity"`
		DueAt      *time.Time `json:"due_at,omitempty"`
	}
	items := make([]actionItem, 0)
	ctx := r.Context()
	matchesBrand := func(bid uuid.UUID) bool {
		return brandFilter == nil || *brandFilter == bid
	}

	// 0. Failed AI escalations to Owner WA (Page 4 PRD)
	if rows, err := s.pool.Query(ctx, `SELECT e.id, e.brand_id, b.name, b.color_token, e.summary, e.last_error FROM ai_escalations e JOIN brands b ON b.id=e.brand_id WHERE e.status='failed' ORDER BY e.created_at DESC`); err == nil {
		for rows.Next() {
			var id, bid uuid.UUID
			var bn, bc, sum, lerr string
			if rows.Scan(&id, &bid, &bn, &bc, &sum, &lerr) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "esc-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "escalation", Title: "Eskalasi AI Gagal: " + bn, Subtitle: lerr + " — " + sum, Href: "/automation", Severity: "danger"})
			}
		}
		rows.Close()
	}
	// 1. Custom price approvals
	if rows, err := s.pool.Query(ctx, `SELECT o.id, o.brand_id, b.name, b.color_token, o.order_code, o.title, o.deadline_at FROM orders o JOIN brands b ON b.id=o.brand_id WHERE o.needs_owner_price=TRUE AND o.status='draft'`); err == nil {
		for rows.Next() {
			var id, bid uuid.UUID
			var bn, bc, code, title string
			var due *time.Time
			if rows.Scan(&id, &bid, &bn, &bc, &code, &title, &due) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "price-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "price", Title: "Harga Khusus: " + code, Subtitle: title, Href: "/orders/" + id.String(), Severity: "lemon", DueAt: due})
			}
		}
		rows.Close()
	}
	// 2. QC reviews
	if rows, err := s.pool.Query(ctx, `SELECT a.id, o.id, o.brand_id, b.name, b.color_token, o.order_code, o.title, a.deadline_at FROM assignments a JOIN orders o ON o.id=a.order_id JOIN brands b ON b.id=o.brand_id WHERE a.status='awaiting_review'`); err == nil {
		for rows.Next() {
			var id, ordID, bid uuid.UUID
			var bn, bc, code, title string
			var due *time.Time
			if rows.Scan(&id, &ordID, &bid, &bn, &bc, &code, &title, &due) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "qc-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "review", Title: "Pemeriksaan Hasil: " + code, Subtitle: title, Href: "/orders/" + ordID.String(), Severity: "lilac", DueAt: due})
			}
		}
		rows.Close()
	}
	// 3. Open unclaimed jobs
	if rows, err := s.pool.Query(ctx, `SELECT a.id, o.brand_id, b.name, b.color_token, o.order_code, a.public_summary, a.deadline_at FROM assignments a JOIN orders o ON o.id=a.order_id JOIN brands b ON b.id=o.brand_id WHERE a.status='open'`); err == nil {
		for rows.Next() {
			var id, bid uuid.UUID
			var bn, bc, code, sum string
			var due *time.Time
			if rows.Scan(&id, &bid, &bn, &bc, &code, &sum, &due) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "job-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "job", Title: "Belum Diklaim: " + code, Subtitle: sum, Href: "/workers", Severity: "mint", DueAt: due})
			}
		}
		rows.Close()
	}
	// 4. Pending withdrawals
	if rows, err := s.pool.Query(ctx, `SELECT w.id, w.brand_id, b.name, b.color_token, u.full_name, w.amount, w.estimated_complete_at FROM withdrawals w JOIN brands b ON b.id=w.brand_id JOIN affiliate_accounts a ON a.id=w.affiliate_id JOIN users u ON u.id=a.user_id WHERE w.status IN ('requested','processing')`); err == nil {
		for rows.Next() {
			var id, bid uuid.UUID
			var bn, bc, name string
			var amt int64
			var due *time.Time
			if rows.Scan(&id, &bid, &bn, &bc, &name, &amt, &due) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "wd-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "withdrawal", Title: "Pencairan: " + name, Subtitle: "Menunggu transfer manual", Href: "/affiliates", Severity: "danger", DueAt: due})
			}
		}
		rows.Close()
	}
	// 5. Failed / reconciliation deliveries
	if rows, err := s.pool.Query(ctx, `SELECT d.id, o.id, o.brand_id, b.name, b.color_token, o.order_code, d.status FROM deliveries d JOIN orders o ON o.id=d.order_id JOIN brands b ON b.id=o.brand_id WHERE d.status IN ('failed','needs_reconciliation')`); err == nil {
		for rows.Next() {
			var id, ordID, bid uuid.UUID
			var bn, bc, code, st string
			if rows.Scan(&id, &ordID, &bid, &bn, &bc, &code, &st) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "del-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "delivery", Title: "Kirim File: " + code, Subtitle: "Status: " + st, Href: "/orders/" + ordID.String(), Severity: "danger"})
			}
		}
		rows.Close()
	}
	// 6. Payment reconciliation queue
	if rows, err := s.pool.Query(ctx, `SELECT p.id, o.brand_id, b.name, b.color_token, o.order_code, p.status FROM payments p JOIN orders o ON o.id=p.order_id JOIN brands b ON b.id=o.brand_id WHERE p.status IN ('underpaid','overpaid','needs_reconciliation')`); err == nil {
		for rows.Next() {
			var id, bid uuid.UUID
			var bn, bc, code, st string
			if rows.Scan(&id, &bid, &bn, &bc, &code, &st) == nil && matchesBrand(bid) {
				items = append(items, actionItem{ID: "pay-" + id.String(), BrandID: bid, BrandName: bn, BrandColor: bc, Kind: "payment", Title: "Rekonsiliasi: " + code, Subtitle: "Status: " + st, Href: "/finance", Severity: "danger"})
			}
		}
		rows.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items)})
}

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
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
			SELECT s.id, s.brand_id, b.name, s.order_id, s.schedule_type, s.payload, s.run_at, s.recurrence, s.timezone, s.status, s.cancel_reason, s.created_at
			FROM schedules s JOIN brands b ON b.id=s.brand_id WHERE s.brand_id=$1 ORDER BY s.run_at DESC LIMIT 100
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT s.id, s.brand_id, b.name, s.order_id, s.schedule_type, s.payload, s.run_at, s.recurrence, s.timezone, s.status, s.cancel_reason, s.created_at
			FROM schedules s JOIN brands b ON b.id=s.brand_id ORDER BY s.run_at DESC LIMIT 100
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID           uuid.UUID       `json:"id"`
		BrandID      uuid.UUID       `json:"brand_id"`
		BrandName    string          `json:"brand_name"`
		OrderID      *uuid.UUID      `json:"order_id"`
		ScheduleType string          `json:"schedule_type"`
		Payload      json.RawMessage `json:"payload"`
		RunAt        time.Time       `json:"run_at"`
		Recurrence   string          `json:"recurrence"`
		Timezone     string          `json:"timezone"`
		Status       string          `json:"status"`
		CancelReason string          `json:"cancel_reason"`
		CreatedAt    time.Time       `json:"created_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.OrderID, &it.ScheduleType, &it.Payload, &it.RunAt, &it.Recurrence, &it.Timezone, &it.Status, &it.CancelReason, &it.CreatedAt) == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		BrandID      *uuid.UUID `json:"brand_id"`
		CustomerID   *uuid.UUID `json:"customer_id"`
		OrderID      *uuid.UUID `json:"order_id"`
		ScheduleType string     `json:"schedule_type"` // payment_reminder | follow_up
		Message      string     `json:"message"`
		RunAt        time.Time  `json:"run_at"`
		Recurrence   string     `json:"recurrence"`
	}
	if err := readJSON(r, &req); err != nil || req.RunAt.IsZero() {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input"})
		return
	}
	brandID, st, msg := s.requireTargetBrand(r.Context(), r, req.BrandID)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "brand_required", "message": msg})
		return
	}
	if req.ScheduleType == "" {
		req.ScheduleType = "payment_reminder"
	}
	if req.Recurrence == "" {
		req.Recurrence = "once"
	}
	pl, _ := json.Marshal(map[string]any{"message": req.Message})
	id := uuid.New()
	_, err := s.pool.Exec(r.Context(), `
		INSERT INTO schedules (id, brand_id, customer_id, order_id, schedule_type, payload, run_at, recurrence, timezone, status, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'scheduled',$10)
	`, id, brandID, req.CustomerID, req.OrderID, req.ScheduleType, pl, req.RunAt.UTC(), req.Recurrence, s.cfg.Timezone, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "brand_id": brandID, "status": "scheduled"})
}

func (s *Server) handleRunDueSchedules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NowOverride *time.Time `json:"now_override"`
	}
	_ = readJSON(r, &req)
	now := time.Now().UTC()
	if s.cfg.SimulationMode && req.NowOverride != nil {
		now = req.NowOverride.UTC()
	}

	rows, err := s.pool.Query(r.Context(), `
		SELECT id, order_id, customer_id, schedule_type, payload, run_at
		FROM schedules WHERE status='scheduled' AND run_at <= $1
		ORDER BY run_at ASC
	`, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	type due struct {
		id     uuid.UUID
		ordID  *uuid.UUID
		custID *uuid.UUID
		sType  string
		pl     json.RawMessage
		runAt  time.Time
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.ordID, &d.custID, &d.sType, &d.pl, &d.runAt) == nil {
			list = append(list, d)
		}
	}
	rows.Close()

	sent, cancelled, missed := 0, 0, 0
	for _, d := range list {
		// U15: Always re-check latest order status & payment right before executing!
		if d.ordID != nil && d.sType == "payment_reminder" {
			var oStatus, pStatus string
			_ = s.pool.QueryRow(r.Context(), `SELECT status, payment_status FROM orders WHERE id=$1`, *d.ordID).Scan(&oStatus, &pStatus)
			if pStatus == "paid_full" || oStatus == "cancelled" || oStatus == "closed" {
				_, _ = s.pool.Exec(r.Context(), `UPDATE schedules SET status='cancelled', cancel_reason='Pesanan sudah lunas/selesai/batal', updated_at=NOW() WHERE id=$1`, d.id)
				cancelled++
				continue
			}
		}
		if d.custID != nil {
			var aiMode string
			_ = s.pool.QueryRow(r.Context(), `SELECT ai_mode FROM conversations WHERE customer_id=$1`, *d.custID).Scan(&aiMode)
			if aiMode == "manual" && d.sType == "follow_up" {
				_, _ = s.pool.Exec(r.Context(), `UPDATE schedules SET status='cancelled', cancel_reason='Percakapan diambil alih owner', updated_at=NOW() WHERE id=$1`, d.id)
				cancelled++
				continue
			}
		}
		if !s.gw.Status(r.Context()).Connected {
			if now.Sub(d.runAt) > 24*time.Hour {
				_, _ = s.pool.Exec(r.Context(), `UPDATE schedules SET status='missed', cancel_reason='Gateway offline melewati batas waktu', updated_at=NOW() WHERE id=$1`, d.id)
				missed++
			}
			continue
		}
		_, _ = s.pool.Exec(r.Context(), `UPDATE schedules SET status='sent', updated_at=NOW() WHERE id=$1`, d.id)
		sent++
	}
	writeJSON(w, http.StatusOK, map[string]any{"processed": len(list), "sent": sent, "cancelled": cancelled, "missed": missed})
}

func (s *Server) computeReportSummary(r *http.Request, brandFilter *uuid.UUID) map[string]any {
	loc := s.cfg.Location
	nowLocal := time.Now().In(loc)
	fromStr := r.URL.Query().Get("from")
	toStr := r.URL.Query().Get("to")

	fromDate := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
	toDate := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+1, 0, 0, 0, 0, loc)
	if t, err := time.ParseInLocation("2006-01-02", fromStr, loc); err == nil {
		fromDate = t
	}
	if t, err := time.ParseInLocation("2006-01-02", toStr, loc); err == nil {
		toDate = t.AddDate(0, 0, 1)
	}
	startUTC, endUTC := fromDate.UTC(), toDate.UTC()
	ctx := r.Context()

	var orderVal, cashIn, refunds, receivables, commPending, commAvail, commPaid, workerFees, aiTokens, aiCost int64
	var uniqueFirstPayers, repeatOrders, ordersCount, convCount int64

	if brandFilter != nil {
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint, COALESCE(SUM(net_amount),0)::bigint, COALESCE(SUM(remaining_amount),0)::bigint, COUNT(*) FILTER (WHERE is_repeat_order=TRUE)::bigint FROM orders WHERE brand_id=$3 AND is_recorded = TRUE AND created_at >= $1 AND created_at < $2 AND status <> 'cancelled'`, startUTC, endUTC, *brandFilter).Scan(&ordersCount, &orderVal, &receivables, &repeatOrders)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(allocated_amount),0)::bigint FROM allocations WHERE brand_id=$3 AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&cashIn)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM refunds WHERE brand_id=$3 AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&refunds)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount),0)::bigint FROM wallet_entries WHERE brand_id=$3 AND bucket='pending' AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&commPending)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount),0)::bigint FROM wallet_entries WHERE brand_id=$3 AND bucket='available' AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&commAvail)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount),0)::bigint FROM wallet_entries WHERE brand_id=$3 AND bucket='paid_out' AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&commPaid)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(worker_fee),0)::bigint FROM assignments WHERE brand_id=$3 AND status='approved' AND updated_at >= $1 AND updated_at < $2`, startUTC, endUTC, *brandFilter).Scan(&workerFees)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(tokens_in+tokens_out),0)::bigint, COALESCE(SUM(cost_idr),0)::bigint FROM ai_runs WHERE brand_id=$3 AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&aiTokens, &aiCost)
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(DISTINCT o.customer_id)::bigint FROM allocations a JOIN orders o ON o.id=a.order_id WHERE o.brand_id=$3 AND o.is_repeat_order=FALSE AND a.created_at >= $1 AND a.created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&uniqueFirstPayers)
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM conversations WHERE brand_id=$3 AND created_at >= $1 AND created_at < $2`, startUTC, endUTC, *brandFilter).Scan(&convCount)
	} else {
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint, COALESCE(SUM(net_amount),0)::bigint, COALESCE(SUM(remaining_amount),0)::bigint, COUNT(*) FILTER (WHERE is_repeat_order=TRUE)::bigint FROM orders WHERE is_recorded = TRUE AND created_at >= $1 AND created_at < $2 AND status <> 'cancelled'`, startUTC, endUTC).Scan(&ordersCount, &orderVal, &receivables, &repeatOrders)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(allocated_amount),0)::bigint FROM allocations WHERE created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&cashIn)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0)::bigint FROM refunds WHERE created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&refunds)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount),0)::bigint FROM wallet_entries WHERE bucket='pending' AND created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&commPending)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount),0)::bigint FROM wallet_entries WHERE bucket='available' AND created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&commAvail)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(delta_amount),0)::bigint FROM wallet_entries WHERE bucket='paid_out' AND created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&commPaid)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(worker_fee),0)::bigint FROM assignments WHERE status='approved' AND updated_at >= $1 AND updated_at < $2`, startUTC, endUTC).Scan(&workerFees)
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(SUM(tokens_in+tokens_out),0)::bigint, COALESCE(SUM(cost_idr),0)::bigint FROM ai_runs WHERE created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&aiTokens, &aiCost)
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(DISTINCT customer_id)::bigint FROM allocations a JOIN orders o ON o.id=a.order_id WHERE o.is_repeat_order=FALSE AND a.created_at >= $1 AND a.created_at < $2`, startUTC, endUTC).Scan(&uniqueFirstPayers)
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*)::bigint FROM conversations WHERE created_at >= $1 AND created_at < $2`, startUTC, endUTC).Scan(&convCount)
	}

	// Direct-cost net margin per Decision A1 (no overhead allocation).
	directNet := cashIn - refunds - workerFees - commPaid - commAvail

	type brandFin struct {
		BrandID     uuid.UUID `json:"brand_id"`
		Name        string    `json:"name"`
		ColorToken  string    `json:"color_token"`
		OrdersCount int64     `json:"orders_count"`
		OrderValue  int64     `json:"order_value"`
		CashIn      int64     `json:"cash_in"`
		Refunds     int64     `json:"refunds"`
		WorkerFees  int64     `json:"worker_fees"`
		Commissions int64     `json:"commissions"`
		DirectNet   int64     `json:"direct_net"`
	}
	byBrand := make([]brandFin, 0)
	if brows, berr := s.pool.Query(ctx, `
		SELECT b.id, b.name, b.color_token,
			COALESCE((SELECT COUNT(*) FROM orders o WHERE o.brand_id=b.id AND o.is_recorded = TRUE AND o.created_at >= $1 AND o.created_at < $2 AND o.status <> 'cancelled'),0)::bigint,
			COALESCE((SELECT SUM(o.net_amount) FROM orders o WHERE o.brand_id=b.id AND o.is_recorded = TRUE AND o.created_at >= $1 AND o.created_at < $2 AND o.status <> 'cancelled'),0)::bigint,
			COALESCE((SELECT SUM(a.allocated_amount) FROM allocations a WHERE a.brand_id=b.id AND a.created_at >= $1 AND a.created_at < $2),0)::bigint,
			COALESCE((SELECT SUM(r.amount) FROM refunds r WHERE r.brand_id=b.id AND r.created_at >= $1 AND r.created_at < $2),0)::bigint,
			COALESCE((SELECT SUM(asn.worker_fee) FROM assignments asn WHERE asn.brand_id=b.id AND asn.status='approved' AND asn.updated_at >= $1 AND asn.updated_at < $2),0)::bigint,
			COALESCE((SELECT SUM(c.computed_amount) FROM commissions c WHERE c.brand_id=b.id AND c.status <> 'reversed' AND c.created_at >= $1 AND c.created_at < $2),0)::bigint
		FROM brands b
		WHERE ($3::uuid IS NULL OR b.id = $3)
		ORDER BY b.is_default DESC, b.name ASC
	`, startUTC, endUTC, brandFilter); berr == nil {
		for brows.Next() {
			var bf brandFin
			if brows.Scan(&bf.BrandID, &bf.Name, &bf.ColorToken, &bf.OrdersCount, &bf.OrderValue, &bf.CashIn, &bf.Refunds, &bf.WorkerFees, &bf.Commissions) == nil {
				bf.DirectNet = bf.CashIn - bf.Refunds - bf.WorkerFees - bf.Commissions
				byBrand = append(byBrand, bf)
			}
		}
		brows.Close()
	}

	return map[string]any{
		"brand_id":              brandFilter,
		"cost_allocation_mode":  "direct_only",
		"timezone":              s.cfg.Timezone,
		"from":                  fromDate.Format("2006-01-02"),
		"to":                    toDate.AddDate(0, 0, -1).Format("2006-01-02"),
		"orders_count":          ordersCount,
		"conversations_count":   convCount,
		"order_value_total":     orderVal,
		"cash_received_total":   cashIn,
		"refunds_total":         refunds,
		"remaining_receivables": receivables,
		"commissions_pending":   commPending,
		"commissions_available": commAvail,
		"commissions_paid_out":  commPaid,
		"worker_fees_approved":  workerFees,
		"direct_net_total":      directNet,
		"ai_tokens_total":       aiTokens,
		"ai_cost_idr_total":     aiCost,
		"unique_first_payers":   uniqueFirstPayers,
		"repeat_orders_count":   repeatOrders,
		"by_brand":              byBrand,
	}
}

func (s *Server) handleReportsSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	writeJSON(w, http.StatusOK, s.computeReportSummary(r, brandFilter))
}

func (s *Server) handleReportsExport(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	loc := s.cfg.Location
	nowLocal := time.Now().In(loc)
	fromDate := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
	toDate := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+1, 0, 0, 0, 0, loc)
	if t, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("from"), loc); err == nil {
		fromDate = t
	}
	if t, err := time.ParseInLocation("2006-01-02", r.URL.Query().Get("to"), loc); err == nil {
		toDate = t.AddDate(0, 0, 1)
	}
	sum := s.computeReportSummary(r, brandFilter)
	var b strings.Builder
	b.WriteString("brand,order_code,title,status,payment_status,net_amount,paid_amount,remaining_amount,created_at\n")
	if rows, err := s.pool.Query(r.Context(), `
		SELECT b.name, o.order_code, o.title, o.status, o.payment_status, o.net_amount, o.paid_amount, o.remaining_amount, o.created_at
		FROM orders o JOIN brands b ON b.id = o.brand_id
		WHERE ($3::uuid IS NULL OR o.brand_id = $3)
		  AND o.created_at >= $1 AND o.created_at < $2
		ORDER BY o.created_at ASC
	`, fromDate.UTC(), toDate.UTC(), brandFilter); err == nil {
		for rows.Next() {
			var bn, code, title, ost, pst string
			var net, paid, rem int64
			var ca time.Time
			if rows.Scan(&bn, &code, &title, &ost, &pst, &net, &paid, &rem, &ca) == nil {
				esc := func(v string) string { return `"` + strings.ReplaceAll(v, `"`, `""`) + `"` }
				b.WriteString(esc(bn) + "," + esc(code) + "," + esc(title) + "," + ost + "," + pst + "," +
					intToStr(net) + "," + intToStr(paid) + "," + intToStr(rem) + "," + ca.In(loc).Format("2006-01-02 15:04") + "\n")
			}
		}
		rows.Close()
	}
	b.WriteString("\n# RINGKASAN\n")
	b.WriteString("from," + sum["from"].(string) + "\n")
	b.WriteString("to," + sum["to"].(string) + "\n")
	b.WriteString("cash_received_total," + intToStr(sum["cash_received_total"].(int64)) + "\n")
	b.WriteString("order_value_total," + intToStr(sum["order_value_total"].(int64)) + "\n")
	b.WriteString("worker_fees_approved," + intToStr(sum["worker_fees_approved"].(int64)) + "\n")

	filename := "laporan-ping-" + fromDate.Format("20060102") + "-" + toDate.AddDate(0, 0, -1).Format("20060102") + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func intToStr(v int64) string {
	return fmt.Sprintf("%d", v)
}
