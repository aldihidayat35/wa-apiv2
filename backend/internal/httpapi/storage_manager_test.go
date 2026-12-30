package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

func TestStorageManagerHelpers(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "sub", "file.pdf")
	if !isPathInsideDir(root, inside) {
		t.Fatalf("expected %s inside %s", inside, root)
	}
	if isPathInsideDir(root, root) {
		t.Fatalf("root itself must not be considered strictly inside root")
	}
	if isPathInsideDir(root, filepath.Join(root, "..", "evil.txt")) {
		t.Fatalf("parent traversal must be rejected")
	}

	if got := cleanGowaDisplayFilename("1798555819-a725b74f-d467-4573-a473-ac2af4445889-SKRIPSI_FITA.pdf"); got != "SKRIPSI_FITA.pdf" {
		t.Fatalf("unexpected cleaned filename: %q", got)
	}
	if got := classifyStorageCategory("", "image/jpeg", "photo.jfif"); got != "image" {
		t.Fatalf("expected image, got %q", got)
	}
	if got := classifyStorageCategory("sticker", "image/webp", "s.webp"); got != "sticker" {
		t.Fatalf("expected sticker, got %q", got)
	}
	if got := classifyStorageCategory("", "application/pdf", "doc.pdf"); got != "document" {
		t.Fatalf("expected document, got %q", got)
	}
	if got := classifyStorageCategory("video", "video/mp4", "clip.mp4"); got != "video" {
		t.Fatalf("expected video, got %q", got)
	}
	if got := classifyStorageCategory("audio", "audio/ogg", "vn.opus"); got != "audio" {
		t.Fatalf("expected audio, got %q", got)
	}
}

func TestStorageManagerEndToEnd(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	// Isolate disk directories for this test
	tmpBase := t.TempDir()
	uploadDir := filepath.Join(tmpBase, "data", "uploads")
	gowaStatics := filepath.Join(tmpBase, "gowa", "statics")
	mediaRoot := filepath.Join(gowaStatics, "media")
	cacheDir := filepath.Join(tmpBase, "data", "chat_media_cache")

	prevUpload := srv.cfg.UploadDir
	prevGowaStatics := srv.cfg.GowaStaticsDir
	srv.cfg.UploadDir = uploadDir
	srv.cfg.GowaStaticsDir = gowaStatics

	// Save previous retention policy
	var prevRetention []byte
	hadRetention := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, storageRetentionSettingsKey).Scan(&prevRetention) == nil

	// Create protected system directories & files (MUST NEVER be touched)
	brandingFile := filepath.Join(uploadDir, "branding", "logo.png")
	qrisFile := filepath.Join(tmpBase, "data", "qris_template", "qris.png")
	tmplFile := filepath.Join(tmpBase, "data", "template_media", "banner.webp")
	for _, p := range []string{brandingFile, qrisFile, tmplFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", p, err)
		}
		if err := os.WriteFile(p, bytes.Repeat([]byte("S"), 1024), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	if err := os.MkdirAll(mediaRoot, 0o700); err != nil {
		t.Fatalf("mkdir mediaRoot: %v", err)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatalf("mkdir cacheDir: %v", err)
	}

	brandID := srv.ensureDefaultBrand(ctx)
	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatalf("find owner user: %v", err)
	}
	principal := &auth.Principal{UserID: ownerID, Role: "owner", FullName: "Owner Storage", Email: "owner-storage@test.local"}

	devA := "stg-dev-a-" + uuid.NewString()[:4]
	devB := "stg-dev-b-" + uuid.NewString()[:4]
	phoneA := "628199" + fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)
	phoneB := "628188" + fmt.Sprintf("%06d", time.Now().UnixNano()%1000000)

	custA, custB := uuid.New(), uuid.New()
	convA, convB := uuid.New(), uuid.New()
	orderClosed, orderActive := uuid.New(), uuid.New()
	subID := uuid.New()
	attOldA, attNewB := uuid.New(), uuid.New()
	assetOldRef, assetActiveHold := uuid.New(), uuid.New()

	t.Cleanup(func() {
		srv.cfg.UploadDir = prevUpload
		srv.cfg.GowaStaticsDir = prevGowaStatics
		_, _ = pool.Exec(ctx, `DELETE FROM submission_files WHERE submission_id=$1`, subID)
		_, _ = pool.Exec(ctx, `DELETE FROM submissions WHERE id=$1`, subID)
		_, _ = pool.Exec(ctx, `DELETE FROM assets WHERE id IN ($1,$2)`, assetOldRef, assetActiveHold)
		_, _ = pool.Exec(ctx, `DELETE FROM chat_attachments WHERE id IN ($1,$2)`, attOldA, attNewB)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id IN ($1,$2)`, orderClosed, orderActive)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id IN ($1,$2)`, convA, convB)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id IN ($1,$2)`, custA, custB)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id IN ($1,$2)`, devA, devB)
		if hadRetention {
			_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2::jsonb,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, storageRetentionSettingsKey, string(prevRetention))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, storageRetentionSettingsKey)
		}
	})

	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$3),($2,$3) ON CONFLICT DO NOTHING`, devA, devB, brandID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed)
		VALUES ($1,$3,$4,$5,'Klien A','ka'), ($2,$3,$6,$7,'Klien B','kb')
	`, custA, custB, brandID, phoneA+"@s.whatsapp.net", phoneA, phoneB+"@s.whatsapp.net", phoneB); err != nil {
		t.Fatalf("insert customers: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version)
		VALUES ($1,$3,$4,$5,'auto',1), ($2,$3,$6,$7,'auto',1)
	`, convA, convB, brandID, devA, custA, devB, custB); err != nil {
		t.Fatalf("insert conversations: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, order_code, customer_id, conversation_id, title, status, payment_status, net_amount)
		VALUES
		  ($1,$3,$4,$5,$6,'Order Lama Closed','closed','paid_full',50000),
		  ($2,$3,$7,$8,$9,'Order Aktif Hold','active','dp_paid',75000)
	`, orderClosed, orderActive, brandID, "STG-OLD-"+uuid.NewString()[:4], custA, convA, "STG-ACT-"+uuid.NewString()[:4], custB, convB); err != nil {
		t.Fatalf("insert orders: %v", err)
	}

	// 1. Tracked old PDF for session A (45 days old)
	oldRelA := "1798000000-00000000-0000-0000-0000-000000000001-skripsi_lama.pdf"
	oldAbsA := filepath.Join(mediaRoot, oldRelA)
	if err := os.WriteFile(oldAbsA, bytes.Repeat([]byte("A"), 2048), 0o600); err != nil {
		t.Fatalf("write oldAbsA: %v", err)
	}
	oldTime := time.Now().UTC().AddDate(0, 0, -45)
	_, err := pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, size_bytes, source_path, processing_status, received_at)
		VALUES ($1,$2,$3,$4,$5,'gw-old-a','document','skripsi_lama.pdf','application/pdf',2048,$6,'complete',$7)
	`, attOldA, brandID, devA, convA, custA, "/statics/media/"+oldRelA, oldTime)
	if err != nil {
		t.Fatalf("insert attOldA: %v", err)
	}

	// 2. Tracked recent image for session B (2 days old)
	newRelB := "1798900000-00000000-0000-0000-0000-000000000002-foto_baru.jpg"
	newAbsB := filepath.Join(mediaRoot, newRelB)
	if err := os.WriteFile(newAbsB, bytes.Repeat([]byte("B"), 1500), 0o600); err != nil {
		t.Fatalf("write newAbsB: %v", err)
	}
	newTime := time.Now().UTC().AddDate(0, 0, -2)
	_, err = pool.Exec(ctx, `
		INSERT INTO chat_attachments (id, brand_id, device_id, conversation_id, customer_id, gateway_message_id, media_type, filename, mime_type, size_bytes, source_path, processing_status, received_at)
		VALUES ($1,$2,$3,$4,$5,'gw-new-b','image','foto_baru.jpg','image/jpeg',1500,$6,'complete',$7)
	`, attNewB, brandID, devB, convB, custB, "/statics/media/"+newRelB, newTime)
	if err != nil {
		t.Fatalf("insert attNewB: %v", err)
	}

	// 3. Untracked old GOWA file inside phoneA subdirectory (60 days old) -> should attribute to devA
	untrackedRel := filepath.Join(phoneA, "2026-10-01", "lama_video.mp4")
	untrackedAbs := filepath.Join(mediaRoot, untrackedRel)
	if err := os.MkdirAll(filepath.Dir(untrackedAbs), 0o700); err != nil {
		t.Fatalf("mkdir untracked: %v", err)
	}
	if err := os.WriteFile(untrackedAbs, bytes.Repeat([]byte("V"), 4096), 0o600); err != nil {
		t.Fatalf("write untracked: %v", err)
	}
	veryOld := time.Now().UTC().AddDate(0, 0, -60)
	_ = os.Chtimes(untrackedAbs, veryOld, veryOld)

	// 4. Orphan old media cache file (40 days old) -> unassigned
	cacheFile := filepath.Join(cacheDir, "orphancache12345.webp")
	if err := os.WriteFile(cacheFile, bytes.Repeat([]byte("C"), 512), 0o600); err != nil {
		t.Fatalf("write cacheFile: %v", err)
	}
	fortyDaysAgo := time.Now().UTC().AddDate(0, 0, -40)
	_ = os.Chtimes(cacheFile, fortyDaysAgo, fortyDaysAgo)

	// 5. FK-referenced order asset (closed order, 50 days old)
	assetOldKey := filepath.Join(orderClosed.String(), assetOldRef.String())
	assetOldAbs := filepath.Join(uploadDir, assetOldKey)
	if err := os.MkdirAll(filepath.Dir(assetOldAbs), 0o700); err != nil {
		t.Fatalf("mkdir assetOldAbs: %v", err)
	}
	if err := os.WriteFile(assetOldAbs, bytes.Repeat([]byte("O"), 3072), 0o600); err != nil {
		t.Fatalf("write assetOldAbs: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO assets (id, order_id, kind, filename, mime_type, size_bytes, sha256, storage_key, is_worker_visible, retention_hold, created_at)
		VALUES ($1,$2,'worker_result','hasil_lama.docx','application/vnd.openxmlformats-officedocument.wordprocessingml.document',3072,'abc',$3,TRUE,FALSE,$4)
	`, assetOldRef, orderClosed, filepath.ToSlash(assetOldKey), time.Now().UTC().AddDate(0, 0, -50))
	if err != nil {
		t.Fatalf("insert assetOldRef: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO submissions (id, order_id, version, status) VALUES ($1,$2,1,'approved')`, subID, orderClosed); err != nil {
		t.Fatalf("insert submission: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO submission_files (id, submission_id, asset_id, sort_order) VALUES ($1,$2,$3,1)`, uuid.New(), subID, assetOldRef); err != nil {
		t.Fatalf("insert submission_files: %v", err)
	}

	// 6. Active order asset with retention_hold=true (90 days old) -> MUST be skipped when skip_active_orders=true
	assetHoldKey := filepath.Join(orderActive.String(), assetActiveHold.String())
	assetHoldAbs := filepath.Join(uploadDir, assetHoldKey)
	if err := os.MkdirAll(filepath.Dir(assetHoldAbs), 0o700); err != nil {
		t.Fatalf("mkdir assetHoldAbs: %v", err)
	}
	if err := os.WriteFile(assetHoldAbs, bytes.Repeat([]byte("H"), 2560), 0o600); err != nil {
		t.Fatalf("write assetHoldAbs: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO assets (id, order_id, kind, filename, mime_type, size_bytes, sha256, storage_key, is_worker_visible, retention_hold, created_at)
		VALUES ($1,$2,'customer_input','brief_aktif.pdf','application/pdf',2560,'def',$3,TRUE,TRUE,$4)
	`, assetActiveHold, orderActive, filepath.ToSlash(assetHoldKey), time.Now().UTC().AddDate(0, 0, -90))
	if err != nil {
		t.Fatalf("insert assetActiveHold: %v", err)
	}

	callHandler := func(method, target string, body any, fn http.HandlerFunc) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, target, &buf)
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
		rec := httptest.NewRecorder()
		fn(rec, req)
		return rec
	}

	// --- Test 1: Overview grouping & deduplication ---
	ovRec := callHandler(http.MethodGet, "/api/v1/storage/overview?limit=100", nil, srv.handleGetStorageOverview)
	if ovRec.Code != http.StatusOK {
		t.Fatalf("overview expected 200, got %d: %s", ovRec.Code, ovRec.Body.String())
	}
	var ov struct {
		Summary  storageGlobalSummary    `json:"summary"`
		Sessions []storageSessionSummary `json:"sessions"`
		Items    []storageItemDTO        `json:"items"`
	}
	if err := json.Unmarshal(ovRec.Body.Bytes(), &ov); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if ov.Summary.SystemProtectedBytes != 3072 {
		t.Fatalf("expected 3072 protected bytes, got %d", ov.Summary.SystemProtectedBytes)
	}
	sessByID := map[string]storageSessionSummary{}
	for _, s := range ov.Sessions {
		sessByID[s.SessionID] = s
	}
	// devA should have: old tracked PDF (2048) + untracked video (4096) + closed order asset (3072) = 3 files (NO double-count of oldAbsA!)
	if got := sessByID[devA].TotalFiles; got != 3 {
		t.Fatalf("session A expected 3 files (deduped), got %d (%+v)", got, sessByID[devA])
	}
	// devB should have: new tracked JPG (1500) + active order asset (2560) = 2 files
	if got := sessByID[devB].TotalFiles; got != 2 {
		t.Fatalf("session B expected 2 files, got %d (%+v)", got, sessByID[devB])
	}
	if got := sessByID["unassigned"].TotalFiles; got != 1 {
		t.Fatalf("unassigned expected 1 orphan cache file, got %d", got)
	}

	// --- Test 2: Path traversal rejected ---
	badGowa := "gowa_file:" + base64.RawURLEncoding.EncodeToString([]byte("../../etc/passwd"))
	trFileRec := callHandler(http.MethodGet, "/api/v1/storage/file?id="+badGowa, nil, srv.handleServeStorageFile)
	if trFileRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal file serve, got %d: %s", trFileRec.Code, trFileRec.Body.String())
	}
	trDelRec := callHandler(http.MethodPost, "/api/v1/storage/delete", map[string]any{"ids": []string{badGowa, "media_cache:../secret"}}, srv.handleDeleteStorageItems)
	if trDelRec.Code != http.StatusOK {
		t.Fatalf("expected 200 with failed_count, got %d", trDelRec.Code)
	}
	var trDelRes struct {
		DeletedCount int `json:"deleted_count"`
		FailedCount  int `json:"failed_count"`
	}
	_ = json.Unmarshal(trDelRec.Body.Bytes(), &trDelRes)
	if trDelRes.DeletedCount != 0 || trDelRes.FailedCount != 2 {
		t.Fatalf("expected 0 deleted & 2 failed for traversal, got %+v", trDelRes)
	}

	// --- Test 3: Bulk delete requires cutoff ---
	noCutRec := callHandler(http.MethodPost, "/api/v1/storage/bulk-delete", map[string]any{"dry_run": true}, srv.handleBulkDeleteStorage)
	if noCutRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 without cutoff, got %d", noCutRec.Code)
	}

	// --- Test 4: Bulk delete dry_run (older_than_days=30) ---
	dryRec := callHandler(http.MethodPost, "/api/v1/storage/bulk-delete", map[string]any{
		"older_than_days":    30,
		"skip_active_orders": true,
		"dry_run":            true,
	}, srv.handleBulkDeleteStorage)
	if dryRec.Code != http.StatusOK {
		t.Fatalf("dry_run failed: %d %s", dryRec.Code, dryRec.Body.String())
	}
	var dryRes struct {
		MatchedCount           int `json:"matched_count"`
		SkippedProtectedCount  int `json:"skipped_protected_count"`
	}
	_ = json.Unmarshal(dryRec.Body.Bytes(), &dryRes)
	// Should match: attOldA, untrackedAbs, cacheFile, assetOldRef (4 files); skip assetActiveHold (1 file); ignore attNewB (2 days old)
	if dryRes.MatchedCount != 4 || dryRes.SkippedProtectedCount != 1 {
		t.Fatalf("dry_run expected matched=4 skipped=1, got %+v (body=%s)", dryRes, dryRec.Body.String())
	}

	// --- Test 5: Bulk delete execute via before_date (20 days ago) ---
	cutoffDate := time.Now().In(srv.businessLocation()).AddDate(0, 0, -20).Format("2006-01-02")
	execRec := callHandler(http.MethodPost, "/api/v1/storage/bulk-delete", map[string]any{
		"before_date":        cutoffDate,
		"skip_active_orders": true,
		"dry_run":            false,
	}, srv.handleBulkDeleteStorage)
	if execRec.Code != http.StatusOK {
		t.Fatalf("bulk delete exec failed: %d %s", execRec.Code, execRec.Body.String())
	}
	var execRes struct {
		DeletedCount          int   `json:"deleted_count"`
		FreedBytes            int64 `json:"freed_bytes"`
		SkippedProtectedCount int   `json:"skipped_protected_count"`
	}
	_ = json.Unmarshal(execRec.Body.Bytes(), &execRes)
	if execRes.DeletedCount != 4 || execRes.SkippedProtectedCount != 1 {
		t.Fatalf("bulk exec expected deleted=4 skipped=1, got %+v", execRes)
	}
	// Verify deleted files are gone, recent & protected files still exist, FK asset row preserved with size_bytes=0
	for _, gone := range []string{oldAbsA, untrackedAbs, cacheFile, assetOldAbs} {
		if _, err := os.Stat(gone); err == nil {
			t.Fatalf("expected file to be deleted: %s", gone)
		}
	}
	for _, keep := range []string{newAbsB, assetHoldAbs, brandingFile, qrisFile, tmplFile} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("expected file to remain intact: %s (%v)", keep, err)
		}
	}
	var preservedSize int64
	if err := pool.QueryRow(ctx, `SELECT size_bytes FROM assets WHERE id=$1`, assetOldRef).Scan(&preservedSize); err != nil {
		t.Fatalf("expected FK-referenced asset row preserved: %v", err)
	}
	if preservedSize != 0 {
		t.Fatalf("expected purged FK asset size_bytes=0, got %d", preservedSize)
	}

	// --- Test 6: Retention policy GET/PUT ---
	getRet := callHandler(http.MethodGet, "/api/v1/storage/retention", nil, srv.handleGetStorageRetention)
	if getRet.Code != http.StatusOK {
		t.Fatalf("get retention failed: %d", getRet.Code)
	}
	putRet := callHandler(http.MethodPut, "/api/v1/storage/retention", map[string]any{
		"enabled":            true,
		"max_age_days":       45,
		"skip_active_orders": true,
	}, srv.handleUpdateStorageRetention)
	if putRet.Code != http.StatusOK || !strings.Contains(putRet.Body.String(), `"max_age_days":45`) {
		t.Fatalf("put retention failed: %d %s", putRet.Code, putRet.Body.String())
	}
}
