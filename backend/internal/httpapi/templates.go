package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/ws"
)

const (
	templateMediaMaxBytes  = 10 * 1024 * 1024 // 10 MB per template image
	templateImportMaxBytes = 30 * 1024 * 1024 // 30 MB backup JSON import
)

var defaultTemplatePackageID = uuid.MustParse("00000000-0000-4000-8000-000000000001")

type templatePackageDTO struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Description   string    `json:"description"`
	IsDefault     bool      `json:"is_default"`
	IsActive      bool      `json:"is_active"`
	TemplateCount int       `json:"template_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type templateDTO struct {
	ID             uuid.UUID `json:"id"`
	BrandID        uuid.UUID `json:"brand_id"`
	BrandName      string    `json:"brand_name"`
	BrandColor     string    `json:"brand_color"`
	PackageID      uuid.UUID `json:"package_id"`
	PackageName    string    `json:"package_name"`
	Code           string    `json:"code"`
	Title          string    `json:"title"`
	Description    string    `json:"description"`
	Body           string    `json:"body"`
	TriggerKeyword string    `json:"trigger_keyword"`
	Category       string    `json:"category"`
	IsActive       bool      `json:"is_active"`
	HasMedia       bool      `json:"has_media"`
	MediaURL       string    `json:"media_url"`
	MediaFilename  string    `json:"media_filename"`
	MediaMimetype  string    `json:"media_mimetype"`
	MediaSizeBytes int64     `json:"media_size_bytes"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type flexBool struct {
	val bool
	set bool
}

func (f *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.TrimSpace(strings.ToLower(string(data)))
	if s == "" || s == "null" {
		return nil
	}
	f.set = true
	switch s {
	case "true", "1", `"1"`, `"true"`:
		f.val = true
		return nil
	case "false", "0", `"0"`, `"false"`:
		f.val = false
		return nil
	default:
		var n int
		if err := json.Unmarshal(data, &n); err == nil {
			f.val = n != 0
			return nil
		}
		return fmt.Errorf("invalid bool value: %s", s)
	}
}

func (s *Server) templateMediaDir() string {
	return filepath.Join(filepath.Dir(s.cfg.UploadDir), "template_media")
}

func safeTemplateMediaPath(dir, storageKey string) (string, bool) {
	key := strings.TrimSpace(storageKey)
	if key == "" || strings.Contains(key, "..") || strings.ContainsAny(key, `/\`) {
		return "", false
	}
	if filepath.Base(key) != key {
		return "", false
	}
	return filepath.Join(dir, key), true
}

func (s *Server) deleteTemplateMediaFile(storageKey string) {
	p, ok := safeTemplateMediaPath(s.templateMediaDir(), storageKey)
	if !ok {
		return
	}
	_ = os.Remove(p)
}

func isValidTemplateImage(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	if isWebPMagic(data) {
		return true
	}
	return isRasterImageMIME(http.DetectContentType(data))
}

func (s *Server) saveTemplateImage(ctx context.Context, raw []byte, origFilename string) (storageKey, cleanName, mimeType string, sizeBytes int64, err error) {
	if len(raw) == 0 {
		return "", "", "", 0, errors.New("file gambar kosong")
	}
	if len(raw) > templateMediaMaxBytes {
		return "", "", "", 0, fmt.Errorf("ukuran gambar melebihi batas %d MB", templateMediaMaxBytes/(1024*1024))
	}
	if !isValidTemplateImage(raw) {
		return "", "", "", 0, errors.New("hanya file gambar (PNG, JPG, WebP, GIF) yang diizinkan untuk template")
	}

	outBytes := raw
	outExt := detectImageExt(raw, ".bin")
	outMIME := strings.Split(http.DetectContentType(raw), ";")[0]
	if isWebPMagic(raw) {
		outExt = ".webp"
		outMIME = "image/webp"
	} else if converted, ok := convertImageToWebP(ctx, raw); ok && isWebPMagic(converted) {
		outBytes = converted
		outExt = ".webp"
		outMIME = "image/webp"
	}

	dir := s.templateMediaDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", "", "", 0, err
	}
	storageKey = uuid.NewString() + outExt
	dst, ok := safeTemplateMediaPath(dir, storageKey)
	if !ok {
		return "", "", "", 0, errors.New("invalid storage key")
	}
	if err := writeFileAtomic(dst, outBytes); err != nil {
		return "", "", "", 0, err
	}

	base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(origFilename, `\`, "/")))
	if base == "" || base == "." || base == "/" {
		base = "template" + outExt
	} else {
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		if stem == "" {
			stem = "template"
		}
		base = sanitizeDownloadFilename(stem+outExt, "template"+outExt)
	}

	return storageKey, base, outMIME, int64(len(outBytes)), nil
}

func normalizeTemplateCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

func defaultTriggerKeyword(code, existing string) string {
	t := strings.TrimSpace(existing)
	if t != "" {
		return t
	}
	c := strings.ToLower(strings.TrimSpace(code))
	if c == "" {
		return ""
	}
	return "#" + c
}

func parseBoolField(v string, fallback bool) bool {
	s := strings.TrimSpace(strings.ToLower(v))
	switch s {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func (s *Server) ensureDefaultPackage(ctx context.Context) (uuid.UUID, error) {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO template_packages (id, name, description, is_default, is_active)
		VALUES ($1, 'Umum / Default', 'Paket template bawaan untuk semua sesi WhatsApp.', TRUE, TRUE)
		ON CONFLICT (id) DO NOTHING
	`, defaultTemplatePackageID)
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = s.pool.QueryRow(ctx, `SELECT id FROM template_packages WHERE is_default = TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&id)
	if err != nil {
		return defaultTemplatePackageID, nil
	}
	return id, nil
}

func (s *Server) getOrCreatePackageByName(ctx context.Context, name string) (uuid.UUID, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return s.ensureDefaultPackage(ctx)
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM template_packages WHERE LOWER(name) = LOWER($1) LIMIT 1`, clean).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	id = uuid.New()
	_, err = s.pool.Exec(ctx, `
		INSERT INTO template_packages (id, name, description, is_default, is_active)
		VALUES ($1, $2, '', FALSE, TRUE)
		ON CONFLICT (name) DO UPDATE SET updated_at = template_packages.updated_at
	`, id, clean)
	if err != nil {
		return uuid.Nil, err
	}
	err = s.pool.QueryRow(ctx, `SELECT id FROM template_packages WHERE LOWER(name) = LOWER($1) LIMIT 1`, clean).Scan(&id)
	return id, err
}

func (s *Server) getAssignedPackageForDevice(ctx context.Context, deviceID string) (uuid.UUID, string, error) {
	dev := strings.TrimSpace(deviceID)
	if dev != "" {
		var pid uuid.UUID
		var pname string
		err := s.pool.QueryRow(ctx, `
			SELECT p.id, p.name
			FROM session_template_packages stp
			JOIN template_packages p ON p.id = stp.package_id
			WHERE stp.device_id = $1
			LIMIT 1
		`, dev).Scan(&pid, &pname)
		if err == nil {
			return pid, pname, nil
		}
	}
	defID, err := s.ensureDefaultPackage(ctx)
	if err != nil {
		return uuid.Nil, "", err
	}
	var pname string
	_ = s.pool.QueryRow(ctx, `SELECT name FROM template_packages WHERE id = $1`, defID).Scan(&pname)
	if pname == "" {
		pname = "Umum / Default"
	}
	return defID, pname, nil
}

func (s *Server) getTemplateDTO(ctx context.Context, id uuid.UUID) (templateDTO, error) {
	var it templateDTO
	var mediaKey string
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.brand_id, COALESCE(b.name, 'Akademik'), COALESCE(b.color_token, 'mint'),
		       COALESCE(t.package_id, $2), COALESCE(p.name, 'Umum / Default'),
		       t.code, t.title, COALESCE(t.description, ''), t.body,
		       COALESCE(t.trigger_keyword, ''), COALESCE(t.category, 'umum'),
		       t.is_active, COALESCE(t.media_storage_key, ''), COALESCE(t.media_filename, ''),
		       COALESCE(t.media_mimetype, ''), COALESCE(t.media_size_bytes, 0),
		       t.created_at, t.updated_at
		FROM templates t
		LEFT JOIN brands b ON b.id = t.brand_id
		LEFT JOIN template_packages p ON p.id = t.package_id
		WHERE t.id = $1
	`, id, defaultTemplatePackageID).Scan(
		&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor,
		&it.PackageID, &it.PackageName,
		&it.Code, &it.Title, &it.Description, &it.Body,
		&it.TriggerKeyword, &it.Category,
		&it.IsActive, &mediaKey, &it.MediaFilename,
		&it.MediaMimetype, &it.MediaSizeBytes,
		&it.CreatedAt, &it.UpdatedAt,
	)
	if err != nil {
		return it, err
	}
	it.HasMedia = mediaKey != ""
	if it.HasMedia {
		it.MediaURL = fmt.Sprintf("/api/v1/templates/%s/media?v=%d", it.ID.String(), it.UpdatedAt.Unix())
	}
	it.TriggerKeyword = defaultTriggerKeyword(it.Code, it.TriggerKeyword)
	return it, nil
}

// --- Template Packages ---

func (s *Server) handleListTemplatePackages(w http.ResponseWriter, r *http.Request) {
	_, _ = s.ensureDefaultPackage(r.Context())
	rows, err := s.pool.Query(r.Context(), `
		SELECT p.id, p.name, p.description, p.is_default, p.is_active,
		       COUNT(t.id)::int AS template_count,
		       p.created_at, p.updated_at
		FROM template_packages p
		LEFT JOIN templates t ON t.package_id = p.id
		GROUP BY p.id
		ORDER BY p.is_default DESC, LOWER(p.name) ASC
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	defer rows.Close()

	out := make([]templatePackageDTO, 0)
	for rows.Next() {
		var p templatePackageDTO
		if rows.Scan(&p.ID, &p.Name, &p.Description, &p.IsDefault, &p.IsActive, &p.TemplateCount, &p.CreatedAt, &p.UpdatedAt) == nil {
			out = append(out, p)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateTemplatePackage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IsActive    *bool  `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama paket wajib diisi"})
		return
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	id := uuid.New()
	_, err := s.pool.Exec(r.Context(), `
		INSERT INTO template_packages (id, name, description, is_default, is_active)
		VALUES ($1, $2, $3, FALSE, $4)
	`, id, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), isActive)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "duplicate_package", "message": "Nama paket sudah digunakan"})
		return
	}
	var dto templatePackageDTO
	_ = s.pool.QueryRow(r.Context(), `
		SELECT id, name, description, is_default, is_active, 0, created_at, updated_at
		FROM template_packages WHERE id = $1
	`, id).Scan(&dto.ID, &dto.Name, &dto.Description, &dto.IsDefault, &dto.IsActive, &dto.TemplateCount, &dto.CreatedAt, &dto.UpdatedAt)
	writeJSON(w, http.StatusCreated, dto)
}

func (s *Server) handleUpdateTemplatePackage(w http.ResponseWriter, r *http.Request) {
	pid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		IsActive    *bool  `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Nama paket wajib diisi"})
		return
	}
	var existingActive bool
	err = s.pool.QueryRow(r.Context(), `SELECT is_active FROM template_packages WHERE id = $1`, pid).Scan(&existingActive)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Paket tidak ditemukan"})
		return
	}
	isActive := existingActive
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	_, err = s.pool.Exec(r.Context(), `
		UPDATE template_packages
		SET name = $2, description = $3, is_active = $4, updated_at = NOW()
		WHERE id = $1
	`, pid, strings.TrimSpace(req.Name), strings.TrimSpace(req.Description), isActive)
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "update_failed", "message": "Nama paket sudah digunakan"})
		return
	}
	var dto templatePackageDTO
	_ = s.pool.QueryRow(r.Context(), `
		SELECT p.id, p.name, p.description, p.is_default, p.is_active, COUNT(t.id)::int, p.created_at, p.updated_at
		FROM template_packages p
		LEFT JOIN templates t ON t.package_id = p.id
		WHERE p.id = $1
		GROUP BY p.id
	`, pid).Scan(&dto.ID, &dto.Name, &dto.Description, &dto.IsDefault, &dto.IsActive, &dto.TemplateCount, &dto.CreatedAt, &dto.UpdatedAt)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteTemplatePackage(w http.ResponseWriter, r *http.Request) {
	pid, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var isDefault bool
	err = s.pool.QueryRow(r.Context(), `SELECT is_default FROM template_packages WHERE id = $1`, pid).Scan(&isDefault)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Paket tidak ditemukan"})
		return
	}
	if isDefault {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot_delete_default", "message": "Paket bawaan (Umum / Default) tidak dapat dihapus"})
		return
	}
	defID, err := s.ensureDefaultPackage(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	_, _ = tx.Exec(r.Context(), `UPDATE templates SET package_id = $2, updated_at = NOW() WHERE package_id = $1`, pid, defID)
	_, _ = tx.Exec(r.Context(), `UPDATE session_template_packages SET package_id = $2, updated_at = NOW() WHERE package_id = $1`, pid, defID)
	if _, err := tx.Exec(r.Context(), `DELETE FROM template_packages WHERE id = $1`, pid); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "delete_failed"})
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "reassigned_to": defID})
}

func (s *Server) handleAssignSessionTemplatePackage(w http.ResponseWriter, r *http.Request) {
	deviceID, err := url.PathUnescape(chi.URLParam(r, "device_id"))
	if err != nil || strings.TrimSpace(deviceID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_device_id"})
		return
	}
	deviceID = strings.TrimSpace(deviceID)
	var req struct {
		PackageID string `json:"package_id"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	var pid uuid.UUID
	if strings.TrimSpace(req.PackageID) == "" {
		pid, err = s.ensureDefaultPackage(r.Context())
	} else {
		pid, err = uuid.Parse(strings.TrimSpace(req.PackageID))
	}
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_package_id"})
		return
	}
	var pname string
	if err := s.pool.QueryRow(r.Context(), `SELECT name FROM template_packages WHERE id = $1`, pid).Scan(&pname); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "package_not_found", "message": "Paket template tidak ditemukan"})
		return
	}
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO session_template_packages (device_id, package_id, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (device_id) DO UPDATE SET package_id = EXCLUDED.package_id, updated_at = NOW()
	`, deviceID, pid)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"device_id":             deviceID,
		"template_package_id":   pid,
		"template_package_name": pname,
	})
}

// --- Templates CRUD & Media ---

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	_, _ = s.ensureDefaultPackage(ctx)

	pkgFilter := strings.TrimSpace(r.URL.Query().Get("package_id"))
	brandFilterRaw := strings.TrimSpace(parseRequestedBrandID(r))
	deviceFilter := strings.TrimSpace(r.URL.Query().Get("device_id"))
	activeOnly := parseBoolField(r.URL.Query().Get("active_only"), false)
	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))

	args := make([]any, 0, 5)
	where := make([]string, 0, 5)

	if brandFilterRaw != "" && strings.ToLower(brandFilterRaw) != "all" {
		if bid, err := uuid.Parse(brandFilterRaw); err == nil {
			args = append(args, bid)
			where = append(where, fmt.Sprintf("t.brand_id = $%d", len(args)))
		}
	} else if pkgFilter != "" && pkgFilter != "all" {
		if pid, err := uuid.Parse(pkgFilter); err == nil {
			args = append(args, pid)
			where = append(where, fmt.Sprintf("t.package_id = $%d", len(args)))
		}
	} else if deviceFilter != "" {
		// Modul 03: Templates are strictly grouped by Brand mapped to this device.
		bid, _ := s.resolveBrandForDevice(ctx, deviceFilter)
		args = append(args, bid)
		where = append(where, fmt.Sprintf("t.brand_id = $%d", len(args)))
	}

	if activeOnly {
		where = append(where, "t.is_active = TRUE")
	}

	if q != "" {
		args = append(args, "%"+q+"%")
		idx := len(args)
		where = append(where, fmt.Sprintf("(LOWER(t.code) LIKE $%d OR LOWER(t.title) LIKE $%d OR LOWER(t.body) LIKE $%d OR LOWER(COALESCE(t.description,'')) LIKE $%d OR LOWER(COALESCE(t.trigger_keyword,'')) LIKE $%d)", idx, idx, idx, idx, idx))
	}

	sqlStr := `
		SELECT t.id, t.brand_id, COALESCE(b.name, 'Akademik'), COALESCE(b.color_token, 'mint'),
		       COALESCE(t.package_id, '00000000-0000-4000-8000-000000000001'::uuid),
		       COALESCE(p.name, 'Umum / Default'),
		       t.code, t.title, COALESCE(t.description, ''), t.body,
		       COALESCE(t.trigger_keyword, ''), COALESCE(t.category, 'umum'),
		       t.is_active, COALESCE(t.media_storage_key, ''), COALESCE(t.media_filename, ''),
		       COALESCE(t.media_mimetype, ''), COALESCE(t.media_size_bytes, 0),
		       t.created_at, t.updated_at
		FROM templates t
		LEFT JOIN brands b ON b.id = t.brand_id
		LEFT JOIN template_packages p ON p.id = t.package_id
	`
	if len(where) > 0 {
		sqlStr += " WHERE " + strings.Join(where, " AND ")
	}
	sqlStr += " ORDER BY LOWER(t.code) ASC"

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	defer rows.Close()

	out := make([]templateDTO, 0)
	for rows.Next() {
		var it templateDTO
		var mediaKey string
		if rows.Scan(
			&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor,
			&it.PackageID, &it.PackageName,
			&it.Code, &it.Title, &it.Description, &it.Body,
			&it.TriggerKeyword, &it.Category,
			&it.IsActive, &mediaKey, &it.MediaFilename,
			&it.MediaMimetype, &it.MediaSizeBytes,
			&it.CreatedAt, &it.UpdatedAt,
		) == nil {
			it.HasMedia = mediaKey != ""
			if it.HasMedia {
				it.MediaURL = fmt.Sprintf("/api/v1/templates/%s/media?v=%d", it.ID.String(), it.UpdatedAt.Unix())
			}
			it.TriggerKeyword = defaultTriggerKeyword(it.Code, it.TriggerKeyword)
			out = append(out, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

type templateFormInput struct {
	Code           string
	Title          string
	Description    string
	Body           string
	TriggerKeyword string
	Category       string
	PackageID      string
	BrandID        string
	IsActive       *bool
	RemoveMedia    bool
	ImageBytes     []byte
	ImageFilename  string
}

func (s *Server) parseTemplateInput(r *http.Request) (templateFormInput, error) {
	var in templateFormInput
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(templateMediaMaxBytes + (2 << 20)); err != nil {
			return in, errors.New("ukuran form atau gambar terlalu besar (maks 10 MB)")
		}
		in.Code = r.FormValue("code")
		in.Title = r.FormValue("title")
		in.Description = r.FormValue("description")
		in.Body = r.FormValue("body")
		if strings.TrimSpace(in.Body) == "" {
			in.Body = r.FormValue("content")
		}
		in.TriggerKeyword = r.FormValue("trigger_keyword")
		in.Category = r.FormValue("category")
		in.PackageID = r.FormValue("package_id")
		in.BrandID = r.FormValue("brand_id")
		if rawActive := strings.TrimSpace(r.FormValue("is_active")); rawActive != "" {
			b := parseBoolField(rawActive, true)
			in.IsActive = &b
		}
		in.RemoveMedia = parseBoolField(r.FormValue("remove_media"), false)

		if f, hdr, err := r.FormFile("image"); err == nil {
			defer f.Close()
			data, rerr := io.ReadAll(io.LimitReader(f, templateMediaMaxBytes+1))
			if rerr != nil {
				return in, errors.New("gagal membaca file gambar")
			}
			if len(data) > templateMediaMaxBytes {
				return in, errors.New("ukuran gambar melebihi 10 MB")
			}
			in.ImageBytes = data
			in.ImageFilename = hdr.Filename
		}
		return in, nil
	}

	var req struct {
		Code           string   `json:"code"`
		Title          string   `json:"title"`
		Description    string   `json:"description"`
		Body           string   `json:"body"`
		Content        string   `json:"content"`
		TriggerKeyword string   `json:"trigger_keyword"`
		Category       string   `json:"category"`
		PackageID      string   `json:"package_id"`
		BrandID        string   `json:"brand_id"`
		IsActive       flexBool `json:"is_active"`
		RemoveMedia    bool     `json:"remove_media"`
	}
	if err := readJSON(r, &req); err != nil {
		return in, errors.New("format JSON tidak valid")
	}
	in.Code = req.Code
	in.Title = req.Title
	in.Description = req.Description
	in.Body = req.Body
	if strings.TrimSpace(in.Body) == "" {
		in.Body = req.Content
	}
	in.TriggerKeyword = req.TriggerKeyword
	in.Category = req.Category
	in.PackageID = req.PackageID
	in.BrandID = req.BrandID
	if req.IsActive.set {
		v := req.IsActive.val
		in.IsActive = &v
	}
	in.RemoveMedia = req.RemoveMedia
	return in, nil
}

func (s *Server) resolvePackageID(ctx context.Context, rawID string) (uuid.UUID, error) {
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" {
		return s.ensureDefaultPackage(ctx)
	}
	pid, err := uuid.Parse(trimmed)
	if err != nil {
		return uuid.Nil, errors.New("package_id tidak valid")
	}
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM template_packages WHERE id=$1)`, pid).Scan(&exists); err != nil || !exists {
		return uuid.Nil, errors.New("paket template tidak ditemukan")
	}
	return pid, nil
}

func (s *Server) handleCreateTemplate(w http.ResponseWriter, r *http.Request) {
	in, err := s.parseTemplateInput(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": err.Error()})
		return
	}
	code := normalizeTemplateCode(in.Code)
	if code == "" || strings.TrimSpace(in.Body) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Kode dan isi pesan template wajib diisi"})
		return
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = code
	}
	pkgID, err := s.resolvePackageID(r.Context(), in.PackageID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_package", "message": err.Error()})
		return
	}
	var bodyBrandPtr *uuid.UUID
	if strings.TrimSpace(in.BrandID) != "" {
		if bid, berr := uuid.Parse(strings.TrimSpace(in.BrandID)); berr == nil {
			bodyBrandPtr = &bid
		}
	}
	brandID, st, msg := s.requireTargetBrand(r.Context(), r, bodyBrandPtr)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "brand_required", "message": msg})
		return
	}
	isActive := true
	if in.IsActive != nil {
		isActive = *in.IsActive
	}
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = "umum"
	}
	trigger := defaultTriggerKeyword(code, in.TriggerKeyword)

	var mediaKey, mediaName, mediaMIME string
	var mediaSize int64
	if len(in.ImageBytes) > 0 {
		mediaKey, mediaName, mediaMIME, mediaSize, err = s.saveTemplateImage(r.Context(), in.ImageBytes, in.ImageFilename)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_image", "message": err.Error()})
			return
		}
	}

	var existingID uuid.UUID
	var oldMediaKey string
	existsErr := s.pool.QueryRow(r.Context(), `SELECT id, COALESCE(media_storage_key,'') FROM templates WHERE brand_id = $1 AND UPPER(code) = $2 LIMIT 1`, brandID, code).Scan(&existingID, &oldMediaKey)

	var id uuid.UUID
	if existsErr == nil {
		id = existingID
		newKey, newName, newMIME, newSize := oldMediaKey, "", "", int64(0)
		_ = s.pool.QueryRow(r.Context(), `SELECT COALESCE(media_filename,''), COALESCE(media_mimetype,''), COALESCE(media_size_bytes,0) FROM templates WHERE id=$1`, id).Scan(&newName, &newMIME, &newSize)
		if mediaKey != "" {
			newKey, newName, newMIME, newSize = mediaKey, mediaName, mediaMIME, mediaSize
		} else if in.RemoveMedia {
			newKey, newName, newMIME, newSize = "", "", "", 0
		}
		_, err = s.pool.Exec(r.Context(), `
			UPDATE templates
			SET code=$2, title=$3, description=$4, body=$5, trigger_keyword=$6, category=$7,
			    package_id=$8, is_active=$9,
			    media_storage_key=$10, media_filename=$11, media_mimetype=$12, media_size_bytes=$13,
			    updated_at=NOW()
			WHERE id=$1
		`, id, code, title, strings.TrimSpace(in.Description), in.Body, trigger, category, pkgID, isActive, newKey, newName, newMIME, newSize)
		if err != nil {
			if mediaKey != "" {
				s.deleteTemplateMediaFile(mediaKey)
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
			return
		}
		if (mediaKey != "" || in.RemoveMedia) && oldMediaKey != "" && oldMediaKey != newKey {
			s.deleteTemplateMediaFile(oldMediaKey)
		}
	} else {
		id = uuid.New()
		_, err = s.pool.Exec(r.Context(), `
			INSERT INTO templates (id, brand_id, package_id, code, title, description, body, trigger_keyword, category, is_active, media_storage_key, media_filename, media_mimetype, media_size_bytes)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		`, id, brandID, pkgID, code, title, strings.TrimSpace(in.Description), in.Body, trigger, category, isActive, mediaKey, mediaName, mediaMIME, mediaSize)
		if err != nil {
			if mediaKey != "" {
				s.deleteTemplateMediaFile(mediaKey)
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
			return
		}
	}

	dto, err := s.getTemplateDTO(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "code": code, "status": "saved"})
		return
	}
	statusCode := http.StatusCreated
	if existsErr == nil {
		statusCode = http.StatusOK
	}
	writeJSON(w, statusCode, dto)
}

func (s *Server) handleUpdateTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var curCode, curTitle, curDesc, curBody, curTrig, curCat, curKey, curName, curMIME string
	var curPkgID uuid.UUID
	var curActive bool
	var curSize int64
	err = s.pool.QueryRow(r.Context(), `
		SELECT code, title, COALESCE(description,''), body, COALESCE(trigger_keyword,''), COALESCE(category,'umum'),
		       COALESCE(package_id, $2), is_active,
		       COALESCE(media_storage_key,''), COALESCE(media_filename,''), COALESCE(media_mimetype,''), COALESCE(media_size_bytes,0)
		FROM templates WHERE id = $1
	`, id, defaultTemplatePackageID).Scan(&curCode, &curTitle, &curDesc, &curBody, &curTrig, &curCat, &curPkgID, &curActive, &curKey, &curName, &curMIME, &curSize)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Template tidak ditemukan"})
		return
	}

	in, err := s.parseTemplateInput(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": err.Error()})
		return
	}

	code := curCode
	if strings.TrimSpace(in.Code) != "" {
		code = normalizeTemplateCode(in.Code)
	}
	// Check duplicate code against another row
	var conflictID uuid.UUID
	if cerr := s.pool.QueryRow(r.Context(), `SELECT id FROM templates WHERE UPPER(code) = $1 AND id <> $2 LIMIT 1`, code, id).Scan(&conflictID); cerr == nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "duplicate_code", "message": fmt.Sprintf("Kode template %q sudah digunakan", code)})
		return
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = code
	}
	body := in.Body
	if strings.TrimSpace(body) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Isi pesan template wajib diisi"})
		return
	}
	desc := strings.TrimSpace(in.Description)
	trigger := defaultTriggerKeyword(code, in.TriggerKeyword)
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = curCat
	}
	pkgID := curPkgID
	if strings.TrimSpace(in.PackageID) != "" {
		pkgID, err = s.resolvePackageID(r.Context(), in.PackageID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_package", "message": err.Error()})
			return
		}
	}
	isActive := curActive
	if in.IsActive != nil {
		isActive = *in.IsActive
	}

	newKey, newName, newMIME, newSize := curKey, curName, curMIME, curSize
	if len(in.ImageBytes) > 0 {
		newKey, newName, newMIME, newSize, err = s.saveTemplateImage(r.Context(), in.ImageBytes, in.ImageFilename)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_image", "message": err.Error()})
			return
		}
	} else if in.RemoveMedia {
		newKey, newName, newMIME, newSize = "", "", "", 0
	}

	_, err = s.pool.Exec(r.Context(), `
		UPDATE templates
		SET code=$2, title=$3, description=$4, body=$5, trigger_keyword=$6, category=$7,
		    package_id=$8, is_active=$9,
		    media_storage_key=$10, media_filename=$11, media_mimetype=$12, media_size_bytes=$13,
		    updated_at=NOW()
		WHERE id=$1
	`, id, code, title, desc, body, trigger, category, pkgID, isActive, newKey, newName, newMIME, newSize)
	if err != nil {
		if newKey != curKey && newKey != "" {
			s.deleteTemplateMediaFile(newKey)
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error", "message": err.Error()})
		return
	}
	if curKey != "" && curKey != newKey {
		s.deleteTemplateMediaFile(curKey)
	}

	dto, _ := s.getTemplateDTO(r.Context(), id)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handlePatchTemplateStatus(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		IsActive flexBool `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil || !req.IsActive.set {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Field is_active wajib diisi"})
		return
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE templates SET is_active = $2, updated_at = NOW() WHERE id = $1`, id, req.IsActive.val)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	dto, _ := s.getTemplateDTO(r.Context(), id)
	writeJSON(w, http.StatusOK, dto)
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var oldKey string
	err = s.pool.QueryRow(r.Context(), `DELETE FROM templates WHERE id = $1 RETURNING COALESCE(media_storage_key,'')`, id).Scan(&oldKey)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Template tidak ditemukan"})
		return
	}
	if oldKey != "" {
		s.deleteTemplateMediaFile(oldKey)
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "deleted", "id": id})
}

func (s *Server) handleGetTemplateMedia(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var key, filename, mimetype string
	err = s.pool.QueryRow(r.Context(), `
		SELECT COALESCE(media_storage_key,''), COALESCE(media_filename,''), COALESCE(media_mimetype,'')
		FROM templates WHERE id = $1
	`, id).Scan(&key, &filename, &mimetype)
	if err != nil || key == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "media_not_found"})
		return
	}
	p, ok := safeTemplateMediaPath(s.templateMediaDir(), key)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_media_path"})
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "media_file_missing"})
		return
	}
	if mimetype == "" {
		if isWebPMagic(data) {
			mimetype = "image/webp"
		} else {
			mimetype = http.DetectContentType(data)
		}
	}
	w.Header().Set("Content-Type", mimetype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	if parseBoolField(r.URL.Query().Get("download"), false) {
		dlName := sanitizeDownloadFilename(filename, "template.webp")
		w.Header().Set("Content-Disposition", formatContentDisposition("attachment", dlName))
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// --- Export & Import Backup JSON (v1.0 compatible) ---

type templateBackupItem struct {
	Code           string          `json:"code"`
	Title          string          `json:"title"`
	Description    string          `json:"description"`
	Content        string          `json:"content"`
	Body           string          `json:"body,omitempty"`
	TriggerKeyword string          `json:"trigger_keyword,omitempty"`
	Category       string          `json:"category,omitempty"`
	IsActive       flexBool        `json:"is_active"`
	PackageID      json.RawMessage `json:"package_id,omitempty"`
	PackageName    string          `json:"package_name,omitempty"`
	HasMedia       bool            `json:"has_media"`
	MediaFilename  string          `json:"media_filename,omitempty"`
	MediaMimetype  string          `json:"media_mimetype,omitempty"`
	MediaData      string          `json:"media_data,omitempty"`
}

func (s *Server) handleExportTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	pkgFilter := strings.TrimSpace(r.URL.Query().Get("package_id"))
	args := make([]any, 0, 1)
	sqlStr := `
		SELECT t.id, COALESCE(t.package_id, '00000000-0000-4000-8000-000000000001'::uuid),
		       COALESCE(p.name, 'Umum / Default'),
		       t.code, t.title, COALESCE(t.description,''), t.body,
		       COALESCE(t.trigger_keyword,''), COALESCE(t.category,'umum'),
		       t.is_active, COALESCE(t.media_storage_key,''),
		       COALESCE(t.media_filename,''), COALESCE(t.media_mimetype,'')
		FROM templates t
		LEFT JOIN template_packages p ON p.id = t.package_id
	`
	if pkgFilter != "" && pkgFilter != "all" {
		if pid, err := uuid.Parse(pkgFilter); err == nil {
			args = append(args, pid)
			sqlStr += " WHERE t.package_id = $1"
		}
	}
	sqlStr += " ORDER BY LOWER(COALESCE(p.name,'')), LOWER(t.code)"

	rows, err := s.pool.Query(ctx, sqlStr, args...)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	type expItem struct {
		Code           string `json:"code"`
		Title          string `json:"title"`
		Description    string `json:"description"`
		Content        string `json:"content"`
		TriggerKeyword string `json:"trigger_keyword"`
		Category       string `json:"category"`
		IsActive       int    `json:"is_active"`
		PackageID      string `json:"package_id"`
		PackageName    string `json:"package_name"`
		HasMedia       bool   `json:"has_media"`
		MediaFilename  string `json:"media_filename"`
		MediaMimetype  string `json:"media_mimetype"`
		MediaData      string `json:"media_data"`
	}
	items := make([]expItem, 0)
	dir := s.templateMediaDir()
	for rows.Next() {
		var id, pid uuid.UUID
		var pname, code, title, desc, body, trig, cat, key, fname, mime string
		var active bool
		if rows.Scan(&id, &pid, &pname, &code, &title, &desc, &body, &trig, &cat, &active, &key, &fname, &mime) != nil {
			continue
		}
		activeInt := 0
		if active {
			activeInt = 1
		}
		var b64 string
		hasMedia := false
		if key != "" {
			if p, ok := safeTemplateMediaPath(dir, key); ok {
				if raw, rerr := os.ReadFile(p); rerr == nil && len(raw) > 0 {
					b64 = base64.StdEncoding.EncodeToString(raw)
					hasMedia = true
					if mime == "" {
						if isWebPMagic(raw) {
							mime = "image/webp"
						} else {
							mime = http.DetectContentType(raw)
						}
					}
				}
			}
		}
		items = append(items, expItem{
			Code:           code,
			Title:          title,
			Description:    desc,
			Content:        body,
			TriggerKeyword: defaultTriggerKeyword(code, trig),
			Category:       cat,
			IsActive:       activeInt,
			PackageID:      pid.String(),
			PackageName:    pname,
			HasMedia:       hasMedia,
			MediaFilename:  fname,
			MediaMimetype:  mime,
			MediaData:      b64,
		})
	}

	dateStr := time.Now().In(s.cfg.Location).Format("2006-01-02")
	filename := fmt.Sprintf("chat-templates-backup-%s.json", dateStr)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", formatContentDisposition("attachment", filename))
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success":         true,
		"version":         "1.0",
		"app":             "Ping! WhatsApp Business",
		"exported_at":     time.Now().In(s.cfg.Location).Format(time.RFC3339),
		"total_templates": len(items),
		"templates":       items,
	})
}

func decodeBase64Media(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	if idx := strings.Index(s, ","); idx != -1 && strings.HasPrefix(strings.ToLower(s[:idx]), "data:") {
		s = s[idx+1:]
	}
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if b, err := base64.StdEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func (s *Server) handleImportTemplates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	defer r.Body.Close()

	var payloadBytes []byte
	ct := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(templateImportMaxBytes); err != nil {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large", "message": "Ukuran file backup melebihi 30 MB"})
			return
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_file", "message": "Pilih file backup JSON terlebih dahulu"})
			return
		}
		defer f.Close()
		payloadBytes, err = io.ReadAll(io.LimitReader(f, templateImportMaxBytes+1))
		if err != nil || len(payloadBytes) > templateImportMaxBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large", "message": "Ukuran file backup melebihi 30 MB"})
			return
		}
	} else {
		var err error
		payloadBytes, err = io.ReadAll(io.LimitReader(r.Body, templateImportMaxBytes+1))
		if err != nil || len(payloadBytes) > templateImportMaxBytes {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{"error": "file_too_large", "message": "Ukuran payload backup melebihi 30 MB"})
			return
		}
	}

	var env struct {
		Version   string               `json:"version"`
		Templates []templateBackupItem `json:"templates"`
	}
	if err := json.Unmarshal(payloadBytes, &env); err != nil || len(env.Templates) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_backup", "message": "Format JSON backup tidak valid atau daftar templates kosong"})
		return
	}

	createdCount, updatedCount, skippedCount := 0, 0, 0
	warnings := make([]string, 0)
	createdPackages := make([]string, 0)
	seenPkgs := make(map[string]uuid.UUID)

	// Preload existing packages
	if prows, perr := s.pool.Query(ctx, `SELECT id, name FROM template_packages`); perr == nil {
		for prows.Next() {
			var pid uuid.UUID
			var pname string
			if prows.Scan(&pid, &pname) == nil {
				seenPkgs[strings.ToLower(strings.TrimSpace(pname))] = pid
			}
		}
		prows.Close()
	}

	for _, item := range env.Templates {
		code := normalizeTemplateCode(item.Code)
		body := item.Content
		if strings.TrimSpace(body) == "" {
			body = item.Body
		}
		if code == "" || strings.TrimSpace(body) == "" {
			skippedCount++
			warnings = append(warnings, fmt.Sprintf("Template %q dilewati: kode atau isi pesan kosong", item.Code))
			continue
		}
		title := strings.TrimSpace(item.Title)
		if title == "" {
			title = code
		}
		isActive := true
		if item.IsActive.set {
			isActive = item.IsActive.val
		}
		cat := strings.TrimSpace(item.Category)
		if cat == "" {
			cat = "umum"
		}
		trigger := defaultTriggerKeyword(code, item.TriggerKeyword)

		pkgName := strings.TrimSpace(item.PackageName)
		var pkgID uuid.UUID
		if pkgName == "" {
			pkgID, _ = s.ensureDefaultPackage(ctx)
		} else if existing, ok := seenPkgs[strings.ToLower(pkgName)]; ok {
			pkgID = existing
		} else {
			newPID, err := s.getOrCreatePackageByName(ctx, pkgName)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("Paket %q gagal dibuat untuk %s: %v", pkgName, code, err))
				pkgID, _ = s.ensureDefaultPackage(ctx)
			} else {
				pkgID = newPID
				seenPkgs[strings.ToLower(pkgName)] = newPID
				createdPackages = append(createdPackages, pkgName)
			}
		}

		var mediaKey, mediaName, mediaMIME string
		var mediaSize int64
		if strings.TrimSpace(item.MediaData) != "" {
			raw, derr := decodeBase64Media(item.MediaData)
			if derr != nil || len(raw) == 0 {
				warnings = append(warnings, fmt.Sprintf("Gambar template %s gagal didekode, teks tetap diimpor", code))
			} else {
				k, n, m, sz, serr := s.saveTemplateImage(ctx, raw, item.MediaFilename)
				if serr != nil {
					warnings = append(warnings, fmt.Sprintf("Gambar template %s ditolak (%s), teks tetap diimpor", code, serr.Error()))
				} else {
					mediaKey, mediaName, mediaMIME, mediaSize = k, n, m, sz
				}
			}
		}

		var existingID uuid.UUID
		var oldKey, oldName, oldMIME string
		var oldSize int64
		err := s.pool.QueryRow(ctx, `
			SELECT id, COALESCE(media_storage_key,''), COALESCE(media_filename,''), COALESCE(media_mimetype,''), COALESCE(media_size_bytes,0)
			FROM templates WHERE UPPER(code) = $1 LIMIT 1
		`, code).Scan(&existingID, &oldKey, &oldName, &oldMIME, &oldSize)

		if err == nil {
			newKey, newName, newMIME, newSize := oldKey, oldName, oldMIME, oldSize
			if mediaKey != "" {
				newKey, newName, newMIME, newSize = mediaKey, mediaName, mediaMIME, mediaSize
			}
			_, uerr := s.pool.Exec(ctx, `
				UPDATE templates
				SET code=$2, title=$3, description=$4, body=$5, trigger_keyword=$6, category=$7,
				    package_id=$8, is_active=$9,
				    media_storage_key=$10, media_filename=$11, media_mimetype=$12, media_size_bytes=$13,
				    updated_at=NOW()
				WHERE id=$1
			`, existingID, code, title, strings.TrimSpace(item.Description), body, trigger, cat, pkgID, isActive, newKey, newName, newMIME, newSize)
			if uerr != nil {
				if mediaKey != "" {
					s.deleteTemplateMediaFile(mediaKey)
				}
				skippedCount++
				warnings = append(warnings, fmt.Sprintf("Template %s gagal diperbarui: %v", code, uerr))
				continue
			}
			if mediaKey != "" && oldKey != "" && oldKey != newKey {
				s.deleteTemplateMediaFile(oldKey)
			}
			updatedCount++
		} else {
			newID := uuid.New()
			_, ierr := s.pool.Exec(ctx, `
				INSERT INTO templates (id, package_id, code, title, description, body, trigger_keyword, category, is_active, media_storage_key, media_filename, media_mimetype, media_size_bytes)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
			`, newID, pkgID, code, title, strings.TrimSpace(item.Description), body, trigger, cat, isActive, mediaKey, mediaName, mediaMIME, mediaSize)
			if ierr != nil {
				if mediaKey != "" {
					s.deleteTemplateMediaFile(mediaKey)
				}
				skippedCount++
				warnings = append(warnings, fmt.Sprintf("Template %s gagal disimpan: %v", code, ierr))
				continue
			}
			createdCount++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":           "imported",
		"total_in_file":    len(env.Templates),
		"created":          createdCount,
		"updated":          updatedCount,
		"skipped":          skippedCount,
		"created_packages": createdPackages,
		"warnings":         warnings,
	})
}

// --- Send Template Directly in Live Chat ---

func (s *Server) handleGowaSendTemplate(w http.ResponseWriter, r *http.Request) {
	live, ok := s.liveGOWA()
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_live_mode"})
		return
	}
	jid, err := url.PathUnescape(chi.URLParam(r, "jid"))
	if err != nil || strings.TrimSpace(jid) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_jid"})
		return
	}
	var req struct {
		DeviceID       string `json:"device_id"`
		TemplateID     string `json:"template_id"`
		Caption        string `json:"caption"`
		ReplyMessageID string `json:"reply_message_id"`
		DisplayName    string `json:"display_name"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.TemplateID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "template_id wajib diisi"})
		return
	}
	tid, err := uuid.Parse(strings.TrimSpace(req.TemplateID))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_template_id"})
		return
	}

	var tplBrandID uuid.UUID
	var body, mediaKey, mediaFilename string
	err = s.pool.QueryRow(r.Context(), `
		SELECT brand_id, body, COALESCE(media_storage_key,''), COALESCE(media_filename,'')
		FROM templates WHERE id = $1
	`, tid).Scan(&tplBrandID, &body, &mediaKey, &mediaFilename)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "template_not_found", "message": "Template tidak ditemukan"})
		return
	}

	text := strings.TrimSpace(req.Caption)
	if text == "" {
		text = body
	}
	dev := strings.TrimSpace(req.DeviceID)
	if dev == "" {
		dev = s.cfg.GowaDeviceID
	}
	// Modul 03: Strictly block sending Brand A's template through Brand B's device!
	devBrandID, _ := s.resolveBrandForDevice(r.Context(), dev)
	if tplBrandID != uuid.Nil && devBrandID != tplBrandID {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "template_brand_mismatch", "message": "Template ini bukan milik brand sesi WhatsApp ini"})
		return
	}

	var code int
	var raw []byte
	var sentMediaType string
	if mediaKey != "" {
		p, ok := safeTemplateMediaPath(s.templateMediaDir(), mediaKey)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "invalid_media_path"})
			return
		}
		imgBytes, rerr := os.ReadFile(p)
		if rerr != nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "media_file_missing", "message": "File gambar template tidak ditemukan di server"})
			return
		}
		sendBytes, sendName, sendMIME, cerr := ensureGowaSendableImage(r.Context(), imgBytes, mediaFilename)
		if cerr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "image_convert_failed", "message": cerr.Error()})
			return
		}
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("phone", jid)
		if text != "" {
			_ = mw.WriteField("caption", text)
		}
		if repID := strings.TrimSpace(req.ReplyMessageID); repID != "" {
			_ = mw.WriteField("reply_message_id", repID)
		}
		part, err := createMultipartFileWithMIME(mw, "image", sendName, sendMIME)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "multipart_error"})
			return
		}
		if _, err := part.Write(sendBytes); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "copy_error"})
			return
		}
		_ = mw.Close()

		code, raw, err = live.ProxyMultipart(r.Context(), "/send/image", dev, mw.FormDataContentType(), &buf)
		sentMediaType = "image"
	} else {
		payload := map[string]any{"phone": jid, "message": text}
		if repID := strings.TrimSpace(req.ReplyMessageID); repID != "" {
			payload["reply_message_id"] = repID
		}
		code, raw, err = live.ProxyJSON(r.Context(), http.MethodPost, "/send/message", dev, payload)
	}

	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": "gowa_unreachable", "message": err.Error()})
		return
	}
	if code >= 200 && code < 300 {
		var parsed struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &parsed)
		if _, convID, cerr := s.ensureCustomerForJID(r.Context(), jid, req.DisplayName); cerr == nil && parsed.Results.MessageID != "" {
			ct := "text"
			if sentMediaType == "image" {
				ct = "image"
			}
			_, _ = s.pool.Exec(r.Context(), `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1,$2,$3,$4,'outbound','owner_ui',$5,$6,'sent',NOW())
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, uuid.New(), convID, dev, parsed.Results.MessageID, ct, text)
		}
		upsertChatLastMessage(r.Context(), s.pool, chatLastMsgRow{
			DeviceID:    dev,
			ChatJID:     jid,
			MessageID:   parsed.Results.MessageID,
			SenderName:  "Anda",
			IsFromMe:    true,
			MediaType:   sentMediaType,
			Filename:    mediaFilename,
			Content:     text,
			MessageTime: time.Now(),
		})
		s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
			"event": "message", "device_id": dev, "chat_jid": jid, "message_id": parsed.Results.MessageID,
		}}, "owner")
	}
	proxyWrite(w, code, raw)
}
