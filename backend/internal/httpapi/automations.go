package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

type brandAutomationDTO struct {
	ID             uuid.UUID       `json:"id"`
	BrandID        uuid.UUID       `json:"brand_id"`
	BrandName      string          `json:"brand_name"`
	BrandColor     string          `json:"brand_color"`
	Kind           string          `json:"kind"`
	Name           string          `json:"name"`
	IsActive       bool            `json:"is_active"`
	TriggerConfig  json.RawMessage `json:"trigger_config"`
	TemplateID     *uuid.UUID      `json:"template_id"`
	SenderDeviceID string          `json:"sender_device_id"`
	MessageBody    string          `json:"message_body"`
	CopiedFromID   *uuid.UUID      `json:"copied_from_id"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

func validAutomationKind(k string) bool {
	switch k {
	case "greeting", "follow_up", "payment_reminder", "order_status":
		return true
	}
	return false
}

func (s *Server) handleListAutomations(w http.ResponseWriter, r *http.Request) {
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
			SELECT ba.id, ba.brand_id, b.name, b.color_token, ba.kind, ba.name, ba.is_active,
			       ba.trigger_config, ba.template_id, ba.sender_device_id, ba.message_body,
			       ba.copied_from_id, ba.created_at, ba.updated_at
			FROM brand_automations ba
			JOIN brands b ON b.id = ba.brand_id
			WHERE ba.brand_id = $1
			ORDER BY ba.kind ASC, ba.created_at DESC
		`, *brandFilter)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT ba.id, ba.brand_id, b.name, b.color_token, ba.kind, ba.name, ba.is_active,
			       ba.trigger_config, ba.template_id, ba.sender_device_id, ba.message_body,
			       ba.copied_from_id, ba.created_at, ba.updated_at
			FROM brand_automations ba
			JOIN brands b ON b.id = ba.brand_id
			ORDER BY b.name ASC, ba.kind ASC, ba.created_at DESC
		`)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	out := make([]brandAutomationDTO, 0)
	for rows.Next() {
		var it brandAutomationDTO
		if rows.Scan(
			&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.Kind, &it.Name, &it.IsActive,
			&it.TriggerConfig, &it.TemplateID, &it.SenderDeviceID, &it.MessageBody,
			&it.CopiedFromID, &it.CreatedAt, &it.UpdatedAt,
		) == nil {
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateAutomation(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		BrandID        *uuid.UUID      `json:"brand_id"`
		Kind           string          `json:"kind"`
		Name           string          `json:"name"`
		IsActive       *bool           `json:"is_active"`
		TriggerConfig  json.RawMessage `json:"trigger_config"`
		TemplateID     *uuid.UUID      `json:"template_id"`
		SenderDeviceID string          `json:"sender_device_id"`
		MessageBody    string          `json:"message_body"`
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
	if !validAutomationKind(req.Kind) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_kind", "message": "Jenis automasi tidak valid"})
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_name", "message": "Nama alur automasi wajib diisi"})
		return
	}
	if req.TemplateID != nil && *req.TemplateID != uuid.Nil {
		var tplBrand uuid.UUID
		if err := s.pool.QueryRow(r.Context(), `SELECT brand_id FROM templates WHERE id = $1`, *req.TemplateID).Scan(&tplBrand); err != nil || tplBrand != brandID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "template_brand_mismatch", "message": "Template harus berasal dari brand yang sama"})
			return
		}
	}
	senderDev := strings.TrimSpace(req.SenderDeviceID)
	if senderDev != "" {
		var devBrand uuid.UUID
		if err := s.pool.QueryRow(r.Context(), `SELECT brand_id FROM brand_devices WHERE device_id = $1`, senderDev).Scan(&devBrand); err == nil && devBrand != brandID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "device_brand_mismatch", "message": "Nomor pengirim harus berasal dari brand yang sama"})
			return
		}
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}
	trig := req.TriggerConfig
	if len(trig) == 0 || string(trig) == "null" {
		trig = json.RawMessage(`{}`)
	}

	id := uuid.New()
	_, err := s.pool.Exec(r.Context(), `
		INSERT INTO brand_automations (id, brand_id, kind, name, is_active, trigger_config, template_id, sender_device_id, message_body, created_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)
	`, id, brandID, req.Kind, name, active, trig, req.TemplateID, senderDev, strings.TrimSpace(req.MessageBody), actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(r.Context(), actor, "automation.created", "brand_automation", id.String(), map[string]any{"brand_id": brandID, "kind": req.Kind})
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "brand_id": brandID, "name": name, "kind": req.Kind})
}

func (s *Server) handleUpdateAutomation(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var brandID uuid.UUID
	if err := s.pool.QueryRow(r.Context(), `SELECT brand_id FROM brand_automations WHERE id = $1`, id).Scan(&brandID); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	var req struct {
		Name           *string         `json:"name"`
		Kind           *string         `json:"kind"`
		IsActive       *bool           `json:"is_active"`
		TriggerConfig  json.RawMessage `json:"trigger_config"`
		TemplateID     *uuid.UUID      `json:"template_id"`
		SenderDeviceID *string         `json:"sender_device_id"`
		MessageBody    *string         `json:"message_body"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if req.TemplateID != nil && *req.TemplateID != uuid.Nil {
		var tplBrand uuid.UUID
		if err := s.pool.QueryRow(r.Context(), `SELECT brand_id FROM templates WHERE id = $1`, *req.TemplateID).Scan(&tplBrand); err != nil || tplBrand != brandID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "template_brand_mismatch", "message": "Template harus berasal dari brand yang sama"})
			return
		}
	}
	if req.SenderDeviceID != nil && strings.TrimSpace(*req.SenderDeviceID) != "" {
		var devBrand uuid.UUID
		if err := s.pool.QueryRow(r.Context(), `SELECT brand_id FROM brand_devices WHERE device_id = $1`, strings.TrimSpace(*req.SenderDeviceID)).Scan(&devBrand); err == nil && devBrand != brandID {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "device_brand_mismatch", "message": "Nomor pengirim harus berasal dari brand yang sama"})
			return
		}
	}
	var curName, curKind, curDev, curBody string
	var curActive bool
	var curTrig []byte
	var curTpl *uuid.UUID
	_ = s.pool.QueryRow(r.Context(), `SELECT name, kind, is_active, trigger_config, template_id, sender_device_id, message_body FROM brand_automations WHERE id=$1`, id).
		Scan(&curName, &curKind, &curActive, &curTrig, &curTpl, &curDev, &curBody)
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		curName = strings.TrimSpace(*req.Name)
	}
	if req.Kind != nil && validAutomationKind(*req.Kind) {
		curKind = *req.Kind
	}
	if req.IsActive != nil {
		curActive = *req.IsActive
	}
	if len(req.TriggerConfig) > 0 && string(req.TriggerConfig) != "null" {
		curTrig = req.TriggerConfig
	}
	if req.TemplateID != nil {
		if *req.TemplateID == uuid.Nil {
			curTpl = nil
		} else {
			curTpl = req.TemplateID
		}
	}
	if req.SenderDeviceID != nil {
		curDev = strings.TrimSpace(*req.SenderDeviceID)
	}
	if req.MessageBody != nil {
		curBody = strings.TrimSpace(*req.MessageBody)
	}
	_, err = s.pool.Exec(r.Context(), `
		UPDATE brand_automations
		SET name=$2, kind=$3, is_active=$4, trigger_config=$5, template_id=$6, sender_device_id=$7, message_body=$8, updated_at=NOW()
		WHERE id=$1
	`, id, curName, curKind, curActive, curTrig, curTpl, curDev, curBody)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "brand_id": brandID, "name": curName, "is_active": curActive})
}

func (s *Server) handleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `DELETE FROM brand_automations WHERE id = $1`, id)
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted"})
}

// handleCopyAutomation clones a flow from Brand A into Brand B using ONLY Brand B's devices/templates (Modul 11).
func (s *Server) handleCopyAutomation(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	srcID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		TargetBrandID uuid.UUID `json:"target_brand_id"`
		Name          string    `json:"name"`
	}
	if err := readJSON(r, &req); err != nil || req.TargetBrandID == uuid.Nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_target_brand", "message": "Pilih brand tujuan salinan"})
		return
	}
	var exists bool
	if err := s.pool.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM brands WHERE id=$1)`, req.TargetBrandID).Scan(&exists); err != nil || !exists {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "brand_not_found"})
		return
	}

	var kind, srcName, body string
	var trig []byte
	err = s.pool.QueryRow(r.Context(), `SELECT kind, name, trigger_config, message_body FROM brand_automations WHERE id=$1`, srcID).
		Scan(&kind, &srcName, &trig, &body)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	newName := strings.TrimSpace(req.Name)
	if newName == "" {
		newName = srcName + " (Salinan)"
	}
	// Never carry over source brand's template_id or sender_device_id! Pick target brand's first device if any.
	targetDev := ""
	if devs := s.listDeviceIDsForBrand(r.Context(), req.TargetBrandID); len(devs) > 0 {
		targetDev = devs[0]
	}

	newID := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO brand_automations (id, brand_id, kind, name, is_active, trigger_config, template_id, sender_device_id, message_body, copied_from_id, created_by)
		VALUES ($1,$2,$3,$4,TRUE,$5,NULL,$6,$7,$8,$9)
	`, newID, req.TargetBrandID, kind, newName, trig, targetDev, body, srcID, actor.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	s.audit(r.Context(), actor, "automation.copied", "brand_automation", newID.String(), map[string]any{"copied_from": srcID, "target_brand_id": req.TargetBrandID})
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":               newID,
		"brand_id":         req.TargetBrandID,
		"name":             newName,
		"sender_device_id": targetDev,
		"template_id":      nil,
		"copied_from_id":   srcID,
	})
}
