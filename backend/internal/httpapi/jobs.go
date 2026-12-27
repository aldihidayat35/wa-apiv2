package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/ws"
)

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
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
			SELECT a.id, o.brand_id, b.name, b.color_token, a.order_id, o.order_code, o.title, a.executor_type, a.status,
			       a.worker_id, COALESCE(u.full_name, ''), a.worker_fee, a.category, a.required_skill,
			       a.deadline_at, a.public_summary, a.hold_reason, a.claimed_at
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			LEFT JOIN users u ON u.id = a.worker_id
			WHERE o.brand_id = $1
			ORDER BY a.updated_at DESC
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, a.order_id, o.order_code, o.title, a.executor_type, a.status,
			       a.worker_id, COALESCE(u.full_name, ''), a.worker_fee, a.category, a.required_skill,
			       a.deadline_at, a.public_summary, a.hold_reason, a.claimed_at
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			LEFT JOIN users u ON u.id = a.worker_id
			ORDER BY a.updated_at DESC
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID            uuid.UUID  `json:"id"`
		BrandID       uuid.UUID  `json:"brand_id"`
		BrandName     string     `json:"brand_name"`
		BrandColor    string     `json:"brand_color"`
		OrderID       uuid.UUID  `json:"order_id"`
		OrderCode     string     `json:"order_code"`
		OrderTitle    string     `json:"order_title"`
		ExecutorType  string     `json:"executor_type"`
		Status        string     `json:"status"`
		WorkerID      *uuid.UUID `json:"worker_id"`
		WorkerName    string     `json:"worker_name"`
		WorkerFee     int64      `json:"worker_fee"`
		Category      string     `json:"category"`
		RequiredSkill string     `json:"required_skill"`
		DeadlineAt    *time.Time `json:"deadline_at"`
		PublicSummary string     `json:"public_summary"`
		HoldReason    string     `json:"hold_reason"`
		ClaimedAt     *time.Time `json:"claimed_at"`
	}
	out := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.OrderID, &it.OrderCode, &it.OrderTitle, &it.ExecutorType, &it.Status, &it.WorkerID, &it.WorkerName, &it.WorkerFee, &it.Category, &it.RequiredSkill, &it.DeadlineAt, &it.PublicSummary, &it.HoldReason, &it.ClaimedAt); err == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleAssignOwner(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var aID uuid.UUID
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, public_summary)
		VALUES ($1,$2,'owner','in_progress',$3,0,'internal','owner','Dikerjakan langsung oleh owner')
		ON CONFLICT (order_id) DO UPDATE SET executor_type='owner', status='in_progress', worker_id=$3, worker_fee=0, updated_at=NOW()
		RETURNING id
	`, uuid.New(), orderID, actor.UserID).Scan(&aID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(r.Context(), actor, "job.assigned_owner", "assignment", aID.String(), map[string]any{"order_id": orderID})
	writeJSON(w, http.StatusOK, map[string]any{"assignment_id": aID, "executor_type": "owner", "status": "in_progress"})
}

func (s *Server) handlePublishJob(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		WorkerFee     int64      `json:"worker_fee"`
		Category      string     `json:"category"`
		RequiredSkill string     `json:"required_skill"`
		PublicSummary string     `json:"public_summary"`
		DeadlineAt    *time.Time `json:"deadline_at"`
	}
	if err := readJSON(r, &req); err != nil || req.WorkerFee <= 0 || strings.TrimSpace(req.RequiredSkill) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Fee nominal dan keahlian wajib diisi"})
		return
	}
	if req.Category == "" {
		req.Category = "umum"
	}
	skill := strings.ToLower(strings.TrimSpace(req.RequiredSkill))

	var orderBrandID uuid.UUID
	_ = s.pool.QueryRow(r.Context(), `SELECT brand_id FROM orders WHERE id=$1`, orderID).Scan(&orderBrandID)
	if orderBrandID == uuid.Nil {
		orderBrandID = s.ensureDefaultBrand(r.Context())
	}
	var aID uuid.UUID
	err = s.pool.QueryRow(r.Context(), `
		INSERT INTO assignments (id, brand_id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, deadline_at, public_summary)
		VALUES ($1,$2,$3,'worker','open',NULL,$4,$5,$6,$7,$8)
		ON CONFLICT (order_id) DO UPDATE SET
			brand_id=$2, executor_type='worker', status='open', worker_id=NULL, worker_fee=$4,
			category=$5, required_skill=$6, deadline_at=COALESCE($7, assignments.deadline_at),
			public_summary=$8, updated_at=NOW()
		RETURNING id
	`, uuid.New(), orderBrandID, orderID, req.WorkerFee, req.Category, skill, req.DeadlineAt, req.PublicSummary).Scan(&aID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	// Notify ONLY eligible workers who have BOTH the required skill AND access to this brand!
	rows, err := s.pool.Query(r.Context(), `
		SELECT DISTINCT u.id
		FROM users u
		JOIN worker_skills ws ON ws.user_id=u.id
		JOIN user_brand_assignments uba ON uba.user_id=u.id AND uba.brand_id=$2
		WHERE u.role='worker' AND u.is_active=TRUE AND ws.skill_code=$1
	`, skill, orderBrandID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var wid uuid.UUID
			if err := rows.Scan(&wid); err == nil {
				_, _ = s.pool.Exec(r.Context(), `
					INSERT INTO notifications (id, user_id, brand_id, title, body, category, object_type, object_id)
					VALUES ($1,$2,$3,'Tugas Baru Tersedia',$4,'job','assignment',$5)
				`, uuid.New(), wid, orderBrandID, req.PublicSummary, aID.String())
				s.hub.SendToUser(wid, ws.Event{Type: "job.published", Payload: map[string]any{"assignment_id": aID, "brand_id": orderBrandID, "skill": skill, "fee": req.WorkerFee}})
			}
		}
	}
	s.audit(r.Context(), actor, "job.published", "assignment", aID.String(), map[string]any{"fee": req.WorkerFee, "skill": skill})
	writeJSON(w, http.StatusOK, map[string]any{"assignment_id": aID, "status": "open", "required_skill": skill, "worker_fee": req.WorkerFee})
}

// handleClaimJob implements atomic first-claim-wins with skill verification (U04 / JOB-02).
func (s *Server) handleClaimJob(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	if p.Role != "worker" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "workers_only", "message": "Hanya worker yang dapat mengklaim tugas dari bursa"})
		return
	}
	jobID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}

	ctx := r.Context()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(ctx)

	// Re-check required skill AND brand assignment inside transaction
	var reqSkill, curStatus string
	var jobBrandID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT a.required_skill, a.status, o.brand_id FROM assignments a JOIN orders o ON o.id=a.order_id WHERE a.id=$1`, jobID).Scan(&reqSkill, &curStatus, &jobBrandID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if !s.userHasBrandAccess(ctx, p, jobBrandID, false) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "brand_forbidden", "message": "Anda tidak ditugaskan pada brand ini"})
		return
	}
	var hasSkill bool
	_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM worker_skills WHERE user_id=$1 AND skill_code=$2)`, p.UserID, reqSkill).Scan(&hasSkill)
	if !hasSkill {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "skill_required", "message": "Keahlian Anda tidak memenuhi syarat untuk tugas ini"})
		return
	}

	// Atomic claim UPDATE — exactly one winner across concurrent requests!
	var fee int64
	var orderID uuid.UUID
	err = tx.QueryRow(ctx, `
		UPDATE assignments
		SET status='claimed', worker_id=$2, claimed_at=NOW(), updated_at=NOW()
		WHERE id=$1 AND status='open'
		RETURNING worker_fee, order_id
	`, jobID, p.UserID).Scan(&fee, &orderID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "already_claimed", "message": "Tugas sudah diambil oleh worker lain"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}

	claimID := uuid.New()
	_, err = tx.Exec(ctx, `
		INSERT INTO claims (id, assignment_id, worker_id, fee_snapshot, status, claimed_at)
		VALUES ($1,$2,$3,$4,'active',NOW())
	`, claimID, jobID, p.UserID, fee)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "already_claimed", "message": "Tugas sudah diambil"})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "claim_conflict"})
		return
	}

	s.hub.BroadcastToRoles(ws.Event{Type: "job.claimed", Payload: map[string]any{"assignment_id": jobID, "status": "claimed"}}, "owner", "worker")
	s.audit(ctx, p, "job.claimed", "assignment", jobID.String(), map[string]any{"claim_id": claimID, "fee": fee})
	writeJSON(w, http.StatusOK, map[string]any{
		"assignment_id": jobID,
		"order_id":      orderID,
		"claim_id":      claimID,
		"fee_snapshot":  fee,
		"status":        "claimed",
	})
}

func (s *Server) handleGetJobDetail(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	jobID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var orderID, jobBrandID uuid.UUID
	var brandName, orderCode, status, cat, skill, pubSummary, holdReason string
	var workerID *uuid.UUID
	var fee int64
	var deadline *time.Time
	err = s.pool.QueryRow(r.Context(), `
		SELECT a.order_id, o.brand_id, b.name, o.order_code, a.status, a.worker_id, a.worker_fee, a.category, a.required_skill, a.public_summary, a.hold_reason, a.deadline_at
		FROM assignments a JOIN orders o ON o.id=a.order_id JOIN brands b ON b.id=o.brand_id WHERE a.id=$1
	`, jobID).Scan(&orderID, &jobBrandID, &brandName, &orderCode, &status, &workerID, &fee, &cat, &skill, &pubSummary, &holdReason, &deadline)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	isAssigned := workerID != nil && *workerID == p.UserID
	if p.Role == "worker" {
		if !s.userHasBrandAccess(r.Context(), p, jobBrandID, false) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "brand_forbidden", "message": "Akses ke brand ini telah dicabut atau tidak diizinkan"})
			return
		}
		if status != "open" && !isAssigned {
			// V10 / U16: old or unrelated workers are strictly denied
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden", "message": "Akses tugas ini telah dicabut atau bukan milik Anda"})
			return
		}
		if status == "open" {
			// Verify skill on open job view
			var hasSkill bool
			_ = s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM worker_skills WHERE user_id=$1 AND skill_code=$2)`, p.UserID, skill).Scan(&hasSkill)
			if !hasSkill {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
				return
			}
			// Open job shows NO customer PII or private brief
			writeJSON(w, http.StatusOK, map[string]any{
				"id": jobID, "order_code": orderCode, "status": status, "worker_fee": fee,
				"category": cat, "required_skill": skill, "public_summary": pubSummary, "deadline_at": deadline,
			})
			return
		}
	}

	var bVer int
	var bDeliv, bSpecs, bWorker string
	_ = s.pool.QueryRow(r.Context(), `SELECT version, deliverables, specs, worker_visible_summary FROM order_briefs WHERE order_id=$1 ORDER BY version DESC LIMIT 1`, orderID).
		Scan(&bVer, &bDeliv, &bSpecs, &bWorker)

	// Assets visible to assigned worker (or all for owner)
	type assetRow struct {
		ID        uuid.UUID `json:"id"`
		Kind      string    `json:"kind"`
		Filename  string    `json:"filename"`
		MimeType  string    `json:"mime_type"`
		SizeBytes int64     `json:"size_bytes"`
		CreatedAt time.Time `json:"created_at"`
	}
	assets := make([]assetRow, 0)
	if ar, aerr := s.pool.Query(r.Context(), `
		SELECT id, kind, filename, mime_type, size_bytes, created_at
		FROM assets
		WHERE order_id=$1 AND ($3='owner' OR is_worker_visible=TRUE OR owner_user_id=$2)
		ORDER BY created_at DESC
	`, orderID, p.UserID, p.Role); aerr == nil {
		defer ar.Close()
		for ar.Next() {
			var a assetRow
			if ar.Scan(&a.ID, &a.Kind, &a.Filename, &a.MimeType, &a.SizeBytes, &a.CreatedAt) == nil {
				assets = append(assets, a)
			}
		}
	}

	// Submissions & owner review notes
	type subFileRow struct {
		ID        uuid.UUID `json:"id"`
		AssetID   uuid.UUID `json:"asset_id"`
		Filename  string    `json:"filename"`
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
		ID           uuid.UUID      `json:"id"`
		Version      int            `json:"version"`
		BriefVersion int            `json:"brief_version"`
		Status       string         `json:"status"`
		Notes        string         `json:"notes"`
		SubmittedAt  time.Time      `json:"submitted_at"`
		Files        []subFileRow   `json:"files"`
		Reviews      []subReviewRow `json:"reviews"`
	}
	submissions := make([]subRow, 0)
	if sr, serr := s.pool.Query(r.Context(), `
		SELECT id, version, brief_version, status, notes, submitted_at
		FROM submissions WHERE order_id=$1 ORDER BY version DESC
	`, orderID); serr == nil {
		for sr.Next() {
			var sub subRow
			sub.Files = make([]subFileRow, 0)
			sub.Reviews = make([]subReviewRow, 0)
			if sr.Scan(&sub.ID, &sub.Version, &sub.BriefVersion, &sub.Status, &sub.Notes, &sub.SubmittedAt) == nil {
				submissions = append(submissions, sub)
			}
		}
		sr.Close()
		for idx := range submissions {
			if fr, ferr := s.pool.Query(r.Context(), `
				SELECT sf.id, sf.asset_id, a.filename, sf.sort_order, sf.caption, sf.send_as
				FROM submission_files sf JOIN assets a ON a.id=sf.asset_id
				WHERE sf.submission_id=$1 ORDER BY sf.sort_order ASC
			`, submissions[idx].ID); ferr == nil {
				for fr.Next() {
					var f subFileRow
					if fr.Scan(&f.ID, &f.AssetID, &f.Filename, &f.SortOrder, &f.Caption, &f.SendAs) == nil {
						submissions[idx].Files = append(submissions[idx].Files, f)
					}
				}
				fr.Close()
			}
			if rr, rerr := s.pool.Query(r.Context(), `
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

	writeJSON(w, http.StatusOK, map[string]any{
		"id": jobID, "order_id": orderID, "order_code": orderCode, "status": status,
		"worker_id": workerID, "worker_fee": fee, "category": cat, "required_skill": skill,
		"public_summary": pubSummary, "hold_reason": holdReason, "deadline_at": deadline,
		"brief":       map[string]any{"version": bVer, "deliverables": bDeliv, "specs": bSpecs, "worker_visible_summary": bWorker},
		"assets":      assets,
		"submissions": submissions,
	})
}

func (s *Server) handleUpdateJobProgress(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	jobID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Status string `json:"status"` // in_progress | pending_hold
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	var workerID *uuid.UUID
	var curStatus string
	err = s.pool.QueryRow(r.Context(), `SELECT worker_id, status FROM assignments WHERE id=$1`, jobID).Scan(&workerID, &curStatus)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	if p.Role == "worker" && (workerID == nil || *workerID != p.UserID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	if req.Status != "in_progress" && req.Status != "pending_hold" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_status"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `
		UPDATE assignments SET status=$2, hold_reason=$3, hold_prev_status=CASE WHEN $2='pending_hold' THEN status ELSE hold_prev_status END, updated_at=NOW()
		WHERE id=$1
	`, jobID, req.Status, req.Reason)
	writeJSON(w, http.StatusOK, map[string]any{"id": jobID, "status": req.Status})
}

func (s *Server) handleReassignJob(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	jobID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		NewWorkerID *uuid.UUID `json:"new_worker_id"`
		Reason      string     `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Reason) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "reason_required", "message": "Alasan pengalihan wajib diisi"})
		return
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	var oldWorker *uuid.UUID
	var fee int64
	if err := tx.QueryRow(r.Context(), `SELECT worker_id, worker_fee FROM assignments WHERE id=$1 FOR UPDATE`, jobID).Scan(&oldWorker, &fee); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}

	// Mark old active claim reassigned immediately (revokes old worker's access!)
	_, _ = tx.Exec(r.Context(), `
		UPDATE claims SET status='reassigned', reason=$2, ended_at=NOW()
		WHERE assignment_id=$1 AND status='active'
	`, jobID, req.Reason)

	newStatus := "open"
	if req.NewWorkerID != nil {
		newStatus = "claimed"
		_, _ = tx.Exec(r.Context(), `
			INSERT INTO claims (id, assignment_id, worker_id, fee_snapshot, status, claimed_at)
			VALUES ($1,$2,$3,$4,'active',NOW())
		`, uuid.New(), jobID, *req.NewWorkerID, fee)
	}
	_, _ = tx.Exec(r.Context(), `
		UPDATE assignments SET status=$2, worker_id=$3, updated_at=NOW() WHERE id=$1
	`, jobID, newStatus, req.NewWorkerID)

	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}

	if oldWorker != nil {
		s.hub.SendToUser(*oldWorker, ws.Event{Type: "job.revoked", Payload: map[string]any{"assignment_id": jobID, "reason": req.Reason}})
	}
	if req.NewWorkerID != nil {
		s.hub.SendToUser(*req.NewWorkerID, ws.Event{Type: "job.assigned", Payload: map[string]any{"assignment_id": jobID}})
	}
	s.audit(r.Context(), actor, "job.reassigned", "assignment", jobID.String(), map[string]any{"old_worker": oldWorker, "new_worker": req.NewWorkerID, "reason": req.Reason})
	writeJSON(w, http.StatusOK, map[string]any{"assignment_id": jobID, "status": newStatus, "new_worker_id": req.NewWorkerID})
}
