package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

type broadcastDTO struct {
	ID              uuid.UUID  `json:"id"`
	BrandID         uuid.UUID  `json:"brand_id"`
	BrandName       string     `json:"brand_name"`
	BrandColor      string     `json:"brand_color"`
	Name            string     `json:"name"`
	TemplateID      *uuid.UUID `json:"template_id"`
	SenderDeviceID  string     `json:"sender_device_id"`
	Body            string     `json:"body"`
	Status          string     `json:"status"`
	ScheduledAt     *time.Time `json:"scheduled_at"`
	StartedAt       *time.Time `json:"started_at"`
	CompletedAt     *time.Time `json:"completed_at"`
	TotalRecipients int        `json:"total_recipients"`
	SentCount       int        `json:"sent_count"`
	FailedCount     int        `json:"failed_count"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

func (s *Server) handleListBroadcasts(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, code, msg := s.resolveBrandFilter(r.Context(), r, p)
	if code != 0 {
		writeJSON(w, code, map[string]any{"error": "forbidden", "message": msg})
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
			SELECT bc.id, bc.brand_id, b.name, b.color_token, bc.name, bc.template_id,
			       bc.sender_device_id, bc.body, bc.status, bc.scheduled_at, bc.started_at,
			       bc.completed_at, bc.total_recipients, bc.sent_count, bc.failed_count,
			       bc.created_at, bc.updated_at
			FROM broadcasts bc
			JOIN brands b ON b.id = bc.brand_id
			WHERE bc.brand_id = $1
			ORDER BY bc.created_at DESC
			LIMIT 100
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT bc.id, bc.brand_id, b.name, b.color_token, bc.name, bc.template_id,
			       bc.sender_device_id, bc.body, bc.status, bc.scheduled_at, bc.started_at,
			       bc.completed_at, bc.total_recipients, bc.sent_count, bc.failed_count,
			       bc.created_at, bc.updated_at
			FROM broadcasts bc
			JOIN brands b ON b.id = bc.brand_id
			ORDER BY bc.created_at DESC
			LIMIT 100
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]broadcastDTO, 0)
	for rows.Next() {
		var it broadcastDTO
		if rows.Scan(
			&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.Name, &it.TemplateID,
			&it.SenderDeviceID, &it.Body, &it.Status, &it.ScheduledAt, &it.StartedAt,
			&it.CompletedAt, &it.TotalRecipients, &it.SentCount, &it.FailedCount,
			&it.CreatedAt, &it.UpdatedAt,
		) == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateBroadcast(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		BrandID        *uuid.UUID  `json:"brand_id"`
		Name           string      `json:"name"`
		TemplateID     *uuid.UUID  `json:"template_id"`
		SenderDeviceID string      `json:"sender_device_id"`
		Body           string      `json:"body"`
		CustomerIDs    []uuid.UUID `json:"customer_ids"`
		AllBrandCusts  bool        `json:"all_brand_customers"`
		ScheduledAt    *time.Time  `json:"scheduled_at"`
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
	name := strings.TrimSpace(req.Name)
	body := strings.TrimSpace(req.Body)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_name", "message": "Nama campaign broadcast wajib diisi"})
		return
	}

	// Validate template belongs strictly to target brand (if provided)
	if req.TemplateID != nil && *req.TemplateID != uuid.Nil {
		var tplBrand uuid.UUID
		var tplBody string
		err := s.pool.QueryRow(r.Context(), `SELECT brand_id, body FROM templates WHERE id = $1`, *req.TemplateID).Scan(&tplBrand, &tplBody)
		if err != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "template_not_found", "message": "Template tidak ditemukan"})
			return
		}
		if tplBrand != brandID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "template_brand_mismatch", "message": "Template ini bukan milik brand yang dipilih"})
			return
		}
		if body == "" {
			body = tplBody
		}
	}
	if body == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_body", "message": "Isi pesan broadcast wajib diisi"})
		return
	}

	// Validate sender device belongs to target brand and is NEVER owner internal WA number
	senderDev := strings.TrimSpace(req.SenderDeviceID)
	if senderDev != "" {
		if s.isOwnerWANumber(r.Context(), senderDev) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_sender", "message": "Nomor WA internal Owner tidak boleh dipakai sebagai pengirim broadcast"})
			return
		}
		var devBrand uuid.UUID
		if err := s.pool.QueryRow(r.Context(), `SELECT brand_id FROM brand_devices WHERE device_id = $1`, senderDev).Scan(&devBrand); err == nil && devBrand != brandID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "device_brand_mismatch", "message": "Nomor pengirim bukan milik brand ini"})
			return
		}
	} else {
		devs := s.listDeviceIDsForBrand(r.Context(), brandID)
		if len(devs) > 0 {
			senderDev = devs[0]
		}
	}

	// Resolve recipients strictly within target brand, excluding groups & internal owner WA number!
	ownerPhone := normalizeOwnerWAPhone(s.loadGlobalSettings(r.Context()).OwnerWANumber)
	isOwnerMatch := func(phoneOrJID string) bool {
		if ownerPhone == "" {
			return false
		}
		cand := normalizeOwnerWAPhone(strings.Split(strings.TrimSpace(phoneOrJID), "@")[0])
		return cand != "" && cand == ownerPhone
	}
	type rcpt struct {
		cid   uuid.UUID
		jid   string
		phone string
		name  string
	}
	recipients := make([]rcpt, 0)
	if req.AllBrandCusts || len(req.CustomerIDs) == 0 {
		rows, err := s.pool.Query(r.Context(), `
			SELECT id, wa_jid, phone, name FROM customers
			WHERE brand_id = $1 AND wa_jid NOT LIKE '%@g.us'
			ORDER BY name ASC
		`, brandID)
		if err == nil {
			for rows.Next() {
				var c rcpt
				if rows.Scan(&c.cid, &c.jid, &c.phone, &c.name) == nil {
					if !isOwnerMatch(c.phone) && !isOwnerMatch(c.jid) {
						recipients = append(recipients, c)
					}
				}
			}
			rows.Close()
		}
	} else {
		rows, err := s.pool.Query(r.Context(), `
			SELECT id, brand_id, wa_jid, phone, name FROM customers
			WHERE id = ANY($1)
		`, req.CustomerIDs)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
			return
		}
		for rows.Next() {
			var c rcpt
			var cBrand uuid.UUID
			if rows.Scan(&c.cid, &cBrand, &c.jid, &c.phone, &c.name) == nil {
				if cBrand != brandID {
					rows.Close()
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "recipient_brand_mismatch", "message": "Sebagian kontak penerima bukan milik brand ini"})
					return
				}
				if strings.HasSuffix(c.jid, "@g.us") {
					continue
				}
				if isOwnerMatch(c.phone) || isOwnerMatch(c.jid) {
					rows.Close()
					writeJSON(w, http.StatusBadRequest, map[string]any{"error": "owner_number_blocked", "message": "Nomor WA internal Owner tidak boleh masuk daftar penerima broadcast"})
					return
				}
				recipients = append(recipients, c)
			}
		}
		rows.Close()
	}

	status := "draft"
	var schedPtr *time.Time
	if req.ScheduledAt != nil && !req.ScheduledAt.IsZero() {
		status = "scheduled"
		u := req.ScheduledAt.UTC()
		schedPtr = &u
	}

	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	bcID := uuid.New()
	_, err = tx.Exec(r.Context(), `
		INSERT INTO broadcasts (id, brand_id, name, template_id, sender_device_id, body, status, scheduled_at, total_recipients, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, bcID, brandID, name, req.TemplateID, senderDev, body, status, schedPtr, len(recipients), actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	for _, rc := range recipients {
		_, _ = tx.Exec(r.Context(), `
			INSERT INTO broadcast_recipients (id, broadcast_id, brand_id, customer_id, wa_jid, phone, name, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'pending')
			ON CONFLICT (broadcast_id, wa_jid) DO NOTHING
		`, uuid.New(), bcID, brandID, rc.cid, rc.jid, rc.phone, rc.name)
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "broadcast.created", "broadcast", bcID.String(), map[string]any{"brand_id": brandID, "recipients": len(recipients), "status": status})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":               bcID,
		"brand_id":         brandID,
		"name":             name,
		"sender_device_id": senderDev,
		"status":           status,
		"total_recipients": len(recipients),
	})
}

func (s *Server) handleGetBroadcastDetail(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var it broadcastDTO
	err = s.pool.QueryRow(r.Context(), `
		SELECT bc.id, bc.brand_id, b.name, b.color_token, bc.name, bc.template_id,
		       bc.sender_device_id, bc.body, bc.status, bc.scheduled_at, bc.started_at,
		       bc.completed_at, bc.total_recipients, bc.sent_count, bc.failed_count,
		       bc.created_at, bc.updated_at
		FROM broadcasts bc
		JOIN brands b ON b.id = bc.brand_id
		WHERE bc.id = $1
	`, id).Scan(
		&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.Name, &it.TemplateID,
		&it.SenderDeviceID, &it.Body, &it.Status, &it.ScheduledAt, &it.StartedAt,
		&it.CompletedAt, &it.TotalRecipients, &it.SentCount, &it.FailedCount,
		&it.CreatedAt, &it.UpdatedAt,
	)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	type rItem struct {
		ID           uuid.UUID  `json:"id"`
		WAJID        string     `json:"wa_jid"`
		Phone        string     `json:"phone"`
		Name         string     `json:"name"`
		Status       string     `json:"status"`
		ErrorMessage string     `json:"error_message"`
		SentAt       *time.Time `json:"sent_at"`
	}
	rcpts := make([]rItem, 0)
	if rows, rerr := s.pool.Query(r.Context(), `
		SELECT id, wa_jid, phone, name, status, error_message, sent_at
		FROM broadcast_recipients WHERE broadcast_id = $1 ORDER BY created_at ASC
	`, id); rerr == nil {
		for rows.Next() {
			var rc rItem
			if rows.Scan(&rc.ID, &rc.WAJID, &rc.Phone, &rc.Name, &rc.Status, &rc.ErrorMessage, &rc.SentAt) == nil {
				rcpts = append(rcpts, rc)
			}
		}
		rows.Close()
	}
	writeJSON(w, http.StatusOK, map[string]any{"broadcast": it, "recipients": rcpts})
}

func (s *Server) executeBroadcast(ctx context.Context, bcID uuid.UUID) (sentCount, failedCount int, err error) {
	var brandID uuid.UUID
	var senderDev, body, status string
	err = s.pool.QueryRow(ctx, `
		SELECT brand_id, sender_device_id, body, status FROM broadcasts WHERE id = $1
	`, bcID).Scan(&brandID, &senderDev, &body, &status)
	if err != nil {
		return 0, 0, err
	}
	if status == "cancelled" || status == "completed" {
		return 0, 0, nil
	}
	_, _ = s.pool.Exec(ctx, `UPDATE broadcasts SET status='sending', started_at=COALESCE(started_at,NOW()), updated_at=NOW() WHERE id=$1`, bcID)

	rows, err := s.pool.Query(ctx, `
		SELECT id, wa_jid, phone, name FROM broadcast_recipients
		WHERE broadcast_id = $1 AND brand_id = $2 AND status = 'pending'
	`, bcID, brandID)
	if err != nil {
		return 0, 0, err
	}
	type rcpt struct {
		id    uuid.UUID
		jid   string
		phone string
		name  string
	}
	list := make([]rcpt, 0)
	for rows.Next() {
		var rc rcpt
		if rows.Scan(&rc.id, &rc.jid, &rc.phone, &rc.name) == nil {
			list = append(list, rc)
		}
	}
	rows.Close()

	for _, rc := range list {
		if s.isOwnerWANumber(ctx, rc.phone) || s.isOwnerWANumber(ctx, rc.jid) {
			_, _ = s.pool.Exec(ctx, `UPDATE broadcast_recipients SET status='skipped', error_message='Nomor WA Owner dikecualikan' WHERE id=$1`, rc.id)
			continue
		}
		personalized := strings.ReplaceAll(body, "{{name}}", rc.name)
		var gwMsgID string
		var sendErr error
		if live, ok := s.liveGOWA(); ok {
			dev := strings.TrimSpace(senderDev)
			if dev == "" {
				devs := s.listDeviceIDsForBrand(ctx, brandID)
				if len(devs) > 0 {
					dev = devs[0]
				} else {
					dev = s.cfg.GowaDeviceID
				}
			}
			code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, map[string]any{
				"phone":   rc.jid,
				"message": personalized,
			})
			if err != nil {
				sendErr = err
			} else if code < 200 || code >= 300 {
				sendErr = errString(string(raw))
			} else {
				var parsed struct {
					Results struct {
						MessageID string `json:"message_id"`
					} `json:"results"`
				}
				_ = json.Unmarshal(raw, &parsed)
				gwMsgID = parsed.Results.MessageID
			}
		} else {
			resp, err := s.gw.SendText(ctx, struct {
				To              string `json:"to"`
				Body            string `json:"body"`
				QuotedMessageID string `json:"quoted_message_id,omitempty"`
			}{To: rc.jid, Body: personalized})
			sendErr = err
			gwMsgID = resp.GatewayMessageID
		}

		if sendErr != nil {
			failedCount++
			_, _ = s.pool.Exec(ctx, `UPDATE broadcast_recipients SET status='failed', error_message=$2 WHERE id=$1`, rc.id, sendErr.Error())
		} else {
			sentCount++
			now := time.Now().UTC()
			_, _ = s.pool.Exec(ctx, `UPDATE broadcast_recipients SET status='sent', gateway_message_id=$2, sent_at=$3 WHERE id=$1`, rc.id, gwMsgID, now)
		}
	}

	finalStatus := "completed"
	if sentCount == 0 && failedCount > 0 {
		finalStatus = "failed"
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE broadcasts
		SET status=$2, sent_count=sent_count+$3, failed_count=failed_count+$4, completed_at=NOW(), updated_at=NOW()
		WHERE id=$1
	`, bcID, finalStatus, sentCount, failedCount)
	return sentCount, failedCount, nil
}

func (s *Server) handleSendBroadcast(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	sent, failed, err := s.executeBroadcast(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "sent": sent, "failed": failed})
}

func (s *Server) handleRunDueBroadcasts(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NowOverride *time.Time `json:"now_override"`
	}
	_ = readJSON(r, &req)
	now := time.Now().UTC()
	if s.cfg.SimulationMode && req.NowOverride != nil {
		now = req.NowOverride.UTC()
	}
	rows, err := s.pool.Query(r.Context(), `
		SELECT id FROM broadcasts WHERE status='scheduled' AND scheduled_at <= $1 ORDER BY scheduled_at ASC
	`, now)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	ids := make([]uuid.UUID, 0)
	for rows.Next() {
		var id uuid.UUID
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	totalSent, totalFailed := 0, 0
	for _, id := range ids {
		st, fl, _ := s.executeBroadcast(r.Context(), id)
		totalSent += st
		totalFailed += fl
	}
	writeJSON(w, http.StatusOK, map[string]any{"processed": len(ids), "sent": totalSent, "failed": totalFailed})
}

func (s *Server) handleCancelBroadcast(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE broadcasts SET status='cancelled', updated_at=NOW() WHERE id=$1 AND status IN ('draft','scheduled')`, id)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": "cancelled"})
}

func (s *Server) handleDeleteBroadcast(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM broadcasts WHERE id=$1`, id)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}
