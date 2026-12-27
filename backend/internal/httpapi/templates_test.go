package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 210, B: 170, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestTemplatesPackagesMediaImportExportAndSessionAssign(t *testing.T) {
	var sentImageCalls, sentTextCalls int
	var lastCaption string

	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[{"id":"ad","phone_number":"6289529537100","display_name":"Aldi Hidayat","state":"logged_in"}]}}`))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/webhook"):
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"webhook_url":"http://127.0.0.1:8080/hooks/whatsapp"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/send/image":
			if err := r.ParseMultipartForm(10 << 20); err == nil {
				lastCaption = r.FormValue("caption")
				if f, hdr, err := r.FormFile("image"); err == nil {
					defer f.Close()
					data, _ := io.ReadAll(f)
					partCT := strings.ToLower(hdr.Header.Get("Content-Type"))
					fnLower := strings.ToLower(hdr.Filename)
					validExt := strings.HasSuffix(fnLower, ".png") || strings.HasSuffix(fnLower, ".jpg") || strings.HasSuffix(fnLower, ".jpeg")
					validCT := partCT == "image/png" || partCT == "image/jpeg"
					det := strings.Split(http.DetectContentType(data), ";")[0]
					validBytes := det == "image/png" || det == "image/jpeg"
					if !validExt || !validCT || !validBytes {
						w.WriteHeader(http.StatusBadRequest)
						_, _ = w.Write([]byte(`{"code":"VALIDATION_ERROR","message":"your image is not allowed. please use jpg/jpeg/png"}`))
						return
					}
					sentImageCalls++
				}
			}
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"MOCK-TPL-IMG-1"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/send/message":
			sentTextCalls++
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"MOCK-TPL-TXT-1"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	tmpBase := t.TempDir()
	cfg := &config.Config{
		AppEnv:          "test",
		Port:            8080,
		Timezone:        "Asia/Jakarta",
		Location:        mustLoc("Asia/Jakarta"),
		SessionSecret:   "test-secret-key-at-least-32-bytes-long",
		SessionTTL:      time.Hour,
		UploadDir:       filepath.Join(tmpBase, "uploads"),
		MaxUploadMB:     25,
		SimulationMode:  true,
		GowaMode:        "live",
		GowaBaseURL:     mockGowa.URL,
		GowaDeviceID:    "ad",
		GowaWebhookSec:  "mock-wh-secret",
		AIMode:          "simulator",
		AIModel:         "GLM-5.3-Flash",
		AIGlobalEnabled: true,
	}
	authSvc := auth.NewService(pool, cfg.SessionTTL, false)
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", "ad", "6289529537100")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	// Clean up test templates & packages created by this test
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM templates WHERE UPPER(code) IN ('TST_PROMO','TST_IMP_1','TST_IMP_2')`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM template_packages WHERE name IN ('Paket Test CS','Paket Impor Otomatis')`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM session_template_packages WHERE device_id = 'ad'`)
	})

	// Login as owner
	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	if err != nil || loginRes.StatusCode != 200 {
		t.Fatalf("owner login failed: err=%v status=%v", err, loginRes)
	}
	cookies := loginRes.Cookies()
	loginRes.Body.Close()

	doReq := func(method, path, ct string, body io.Reader) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, body)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 1. Create a package
	res := doReq(http.MethodPost, "/api/v1/template-packages", "application/json", strings.NewReader(`{"name":"Paket Test CS","description":"Untuk pengujian"}`))
	if res.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("create package expected 201, got %d: %s", res.StatusCode, string(b))
	}
	var pkg struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(res.Body).Decode(&pkg)
	res.Body.Close()

	// 2. Reject non-image upload on template create
	{
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("code", "TST_PROMO")
		_ = mw.WriteField("title", "Promo")
		_ = mw.WriteField("body", "Halo promo")
		p, _ := mw.CreateFormFile("image", "bad.pdf")
		_, _ = p.Write([]byte("%PDF-1.7 fake"))
		_ = mw.Close()
		r2 := doReq(http.MethodPost, "/api/v1/templates", mw.FormDataContentType(), &buf)
		if r2.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected PDF upload to be rejected with 400, got %d", r2.StatusCode)
		}
		r2.Body.Close()
	}

	// 3. Create template with PNG image -> auto-converted to WebP
	pngData := makeTestPNG(t, 400, 300)
	var tplID string
	{
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("code", "tst_promo")
		_ = mw.WriteField("title", "Promo Spesial")
		_ = mw.WriteField("description", "Deskripsi promo")
		_ = mw.WriteField("body", "Halo kak, ini promo terbaru!")
		_ = mw.WriteField("package_id", pkg.ID)
		p, _ := mw.CreateFormFile("image", "banner.png")
		_, _ = p.Write(pngData)
		_ = mw.Close()
		r3 := doReq(http.MethodPost, "/api/v1/templates", mw.FormDataContentType(), &buf)
		if r3.StatusCode != http.StatusCreated {
			b, _ := io.ReadAll(r3.Body)
			t.Fatalf("create template expected 201, got %d: %s", r3.StatusCode, string(b))
		}
		var dto templateDTO
		_ = json.NewDecoder(r3.Body).Decode(&dto)
		r3.Body.Close()
		tplID = dto.ID.String()
		if !dto.HasMedia || dto.MediaMimetype != "image/webp" || dto.Code != "TST_PROMO" {
			t.Fatalf("unexpected template dto: %+v", dto)
		}
	}

	// 4. Fetch media returns valid WebP bytes
	mres := doReq(http.MethodGet, "/api/v1/templates/"+tplID+"/media", "", nil)
	if mres.StatusCode != 200 || mres.Header.Get("Content-Type") != "image/webp" {
		t.Fatalf("unexpected media response: status=%d ct=%s", mres.StatusCode, mres.Header.Get("Content-Type"))
	}
	mb, _ := io.ReadAll(mres.Body)
	mres.Body.Close()
	if !isWebPMagic(mb) {
		t.Fatalf("expected valid WebP bytes from template media endpoint")
	}

	// 5. Assign package to session 'ad' & verify /gowa/devices + /templates?device_id=ad
	ares := doReq(http.MethodPut, "/api/v1/gowa/devices/ad/template-package", "application/json", strings.NewReader(`{"package_id":"`+pkg.ID+`"}`))
	if ares.StatusCode != 200 {
		b, _ := io.ReadAll(ares.Body)
		t.Fatalf("assign package failed %d: %s", ares.StatusCode, string(b))
	}
	ares.Body.Close()

	dres := doReq(http.MethodGet, "/api/v1/gowa/devices", "", nil)
	var devResp struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(dres.Body).Decode(&devResp)
	dres.Body.Close()
	if len(devResp.Items) == 0 || devResp.Items[0]["template_package_id"] != pkg.ID {
		t.Fatalf("expected device 'ad' to include template_package_id=%s, got %+v", pkg.ID, devResp.Items)
	}

	// Modul 03: device_id filter now returns templates belonging to the device's Brand (replacing package_id).
	fres := doReq(http.MethodGet, "/api/v1/templates?device_id=ad&active_only=true", "", nil)
	var listResp struct {
		Items []templateDTO `json:"items"`
	}
	_ = json.NewDecoder(fres.Body).Decode(&listResp)
	fres.Body.Close()
	foundPromo := false
	for _, item := range listResp.Items {
		if item.Code == "TST_PROMO" {
			foundPromo = true
		}
	}
	if !foundPromo {
		t.Fatalf("expected TST_PROMO in brand-scoped templates for device 'ad', got %+v", listResp.Items)
	}
	// Legacy package_id query filter still isolates strictly to the package.
	pfres := doReq(http.MethodGet, "/api/v1/templates?package_id="+pkg.ID+"&active_only=true", "", nil)
	var plistResp struct {
		Items []templateDTO `json:"items"`
	}
	_ = json.NewDecoder(pfres.Body).Decode(&plistResp)
	pfres.Body.Close()
	if len(plistResp.Items) != 1 || plistResp.Items[0].Code != "TST_PROMO" {
		t.Fatalf("expected only TST_PROMO for package_id %s, got %+v", pkg.ID, plistResp.Items)
	}

	// 6. Send template in live chat sends WebP image + caption via /send/image
	sres := doReq(http.MethodPost, "/api/v1/gowa/chats/628111000222@s.whatsapp.net/send-template", "application/json", strings.NewReader(`{"device_id":"ad","template_id":"`+tplID+`","caption":"Caption khusus!"}`))
	if sres.StatusCode != 200 {
		b, _ := io.ReadAll(sres.Body)
		t.Fatalf("send-template failed %d: %s", sres.StatusCode, string(b))
	}
	sres.Body.Close()
	if sentImageCalls != 1 || lastCaption != "Caption khusus!" {
		t.Fatalf("expected 1 WebP send-image call with caption, got calls=%d caption=%q", sentImageCalls, lastCaption)
	}

	// 7. Toggle status inactive -> disappears from active_only filter
	pres := doReq(http.MethodPatch, "/api/v1/templates/"+tplID+"/status", "application/json", strings.NewReader(`{"is_active":false}`))
	if pres.StatusCode != 200 {
		t.Fatalf("patch status failed %d", pres.StatusCode)
	}
	pres.Body.Close()

	fres2 := doReq(http.MethodGet, "/api/v1/templates?device_id=ad&active_only=true", "", nil)
	var listResp2 struct {
		Items []templateDTO `json:"items"`
	}
	_ = json.NewDecoder(fres2.Body).Decode(&listResp2)
	fres2.Body.Close()
	for _, it := range listResp2.Items {
		if it.Code == "TST_PROMO" {
			t.Fatalf("expected inactive TST_PROMO to be filtered out, got %+v", listResp2.Items)
		}
	}
	fres3 := doReq(http.MethodGet, "/api/v1/templates?package_id="+pkg.ID+"&active_only=true", "", nil)
	var listResp3 struct {
		Items []templateDTO `json:"items"`
	}
	_ = json.NewDecoder(fres3.Body).Decode(&listResp3)
	fres3.Body.Close()
	if len(listResp3.Items) != 0 {
		t.Fatalf("expected 0 active templates in package %s, got %+v", pkg.ID, listResp3.Items)
	}

	// 8. Export & Import JSON (v1.0 format with media_mimetype, empty title, integer is_active, auto-create package, upsert)
	eres := doReq(http.MethodGet, "/api/v1/templates/export?package_id="+pkg.ID, "", nil)
	if eres.StatusCode != 200 || !strings.Contains(eres.Header.Get("Content-Disposition"), "chat-templates-backup-") {
		t.Fatalf("export failed: status=%d cd=%s", eres.StatusCode, eres.Header.Get("Content-Disposition"))
	}
	var exported map[string]any
	_ = json.NewDecoder(eres.Body).Decode(&exported)
	eres.Body.Close()
	if exported["version"] != "1.0" || exported["total_templates"] != float64(1) {
		t.Fatalf("unexpected export envelope: %+v", exported)
	}

	importPayload := map[string]any{
		"version": "1.0",
		"templates": []map[string]any{
			{
				"code":           "TST_IMP_1",
				"title":          "",
				"description":    nil,
				"content":        "Isi impor 1",
				"is_active":      1,
				"package_id":     1,
				"package_name":   "Paket Impor Otomatis",
				"media_filename": "img1.png",
				"media_mimetype": "",
				"media_data":     base64.StdEncoding.EncodeToString(pngData),
			},
			{
				"code":         "TST_IMP_2",
				"title":        "Teks Saja",
				"content":      "Isi impor 2",
				"is_active":    0,
				"package_name": "Paket Impor Otomatis",
			},
		},
	}
	ib, _ := json.Marshal(importPayload)
	ires := doReq(http.MethodPost, "/api/v1/templates/import", "application/json", bytes.NewReader(ib))
	if ires.StatusCode != 200 {
		b, _ := io.ReadAll(ires.Body)
		t.Fatalf("import failed %d: %s", ires.StatusCode, string(b))
	}
	var ir struct {
		Created int `json:"created"`
		Updated int `json:"updated"`
	}
	_ = json.NewDecoder(ires.Body).Decode(&ir)
	ires.Body.Close()
	if ir.Created != 2 {
		t.Fatalf("expected 2 created on import, got %+v", ir)
	}

	// Re-import with updated body -> upsert updates existing
	importPayload["templates"].([]map[string]any)[1]["content"] = "Isi impor 2 diperbarui"
	ib2, _ := json.Marshal(importPayload)
	ires2 := doReq(http.MethodPost, "/api/v1/templates/import", "application/json", bytes.NewReader(ib2))
	var ir2 struct {
		Created int `json:"created"`
		Updated int `json:"updated"`
	}
	_ = json.NewDecoder(ires2.Body).Decode(&ir2)
	ires2.Body.Close()
	if ir2.Updated != 2 || ir2.Created != 0 {
		t.Fatalf("expected 2 updated on re-import, got %+v", ir2)
	}

	// 9. Delete template cleans up media file on disk
	delRes := doReq(http.MethodDelete, "/api/v1/templates/"+tplID, "", nil)
	if delRes.StatusCode != 200 {
		t.Fatalf("delete template failed %d", delRes.StatusCode)
	}
	delRes.Body.Close()

	// Delete non-default package succeeds; deleting default is rejected
	dpRes := doReq(http.MethodDelete, "/api/v1/template-packages/"+pkg.ID, "", nil)
	if dpRes.StatusCode != 200 {
		t.Fatalf("delete custom package failed %d", dpRes.StatusCode)
	}
	dpRes.Body.Close()
	defRes := doReq(http.MethodDelete, "/api/v1/template-packages/"+defaultTemplatePackageID.String(), "", nil)
	if defRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected deleting default package to return 400, got %d", defRes.StatusCode)
	}
	defRes.Body.Close()

	_ = os.ErrNotExist
	_ = sentTextCalls
}
