package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func setupBrandingTestEnv(t *testing.T) (*Server, *pgxpool.Pool, uuid.UUID, func()) {
	t.Helper()
	cfg, err := config.Load("../../../.env.dev", "../../.env.dev", ".env.dev")
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	tmpDir := t.TempDir()
	cfg.UploadDir = tmpDir
	cfg.StaticDir = tmpDir
	_ = os.WriteFile(filepath.Join(tmpDir, "index.html"), []byte(`<!doctype html><html><head><title>Old</title><!-- BRANDING_HEAD_PLACEHOLDER --><script src="/assets/index-ABC123.js"></script></head><body></body></html>`), 0o644)

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("pg connect: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}

	var prev []byte
	hadPrev := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, brandingSettingsKey).Scan(&prev) == nil

	userID := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO users (id, email, full_name, password_hash, role, is_active) VALUES ($1,$2,'Owner Brand','x','owner',TRUE)`,
		userID, "brand-"+userID.String()[:8]+"@test.local")

	authSvc := auth.NewService(pool, time.Hour, false)
	srv := NewServer(cfg, pool, authSvc, gateway.NewSimulatorGateway("sim-br", "+628111"), ws.NewHub())

	cleanup := func() {
		if hadPrev {
			_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2::jsonb,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, brandingSettingsKey, prev)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, brandingSettingsKey)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID)
		pool.Close()
	}
	return srv, pool, userID, cleanup
}

func makeTransparentTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Paint a solid red square in center, leaving corners transparent
	for y := h / 4; y < (h*3)/4; y++ {
		for x := w / 4; x < (w*3)/4; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 220, G: 38, B: 38, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	return buf.Bytes()
}

func TestBrandingDefaultsManifestIconsAndSW(t *testing.T) {
	srv, pool, _, cleanup := setupBrandingTestEnv(t)
	defer cleanup()
	_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key=$1`, brandingSettingsKey)

	// Manifest
	mrec := httptest.NewRecorder()
	srv.handleWebManifest(mrec, httptest.NewRequest(http.MethodGet, "/manifest.webmanifest", nil))
	if mrec.Code != http.StatusOK {
		t.Fatalf("manifest status=%d", mrec.Code)
	}
	if !strings.Contains(mrec.Header().Get("Content-Type"), "application/manifest+json") {
		t.Fatalf("unexpected manifest content-type: %s", mrec.Header().Get("Content-Type"))
	}
	if !strings.Contains(mrec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("expected no-store on manifest, got: %s", mrec.Header().Get("Cache-Control"))
	}
	var man struct {
		Icons []map[string]string `json:"icons"`
	}
	if err := json.Unmarshal(mrec.Body.Bytes(), &man); err != nil || len(man.Icons) != 4 {
		t.Fatalf("expected 4 icons in manifest, err=%v len=%d", err, len(man.Icons))
	}

	// Service Worker
	srec := httptest.NewRecorder()
	srv.handleServiceWorker(srec, httptest.NewRequest(http.MethodGet, "/sw.js", nil))
	if srec.Code != http.StatusOK || !strings.Contains(srec.Header().Get("Cache-Control"), "no-store") || !strings.Contains(srec.Body.String(), "index-ABC123.js") {
		t.Fatalf("unexpected sw.js response code=%d cc=%s", srec.Code, srec.Header().Get("Cache-Control"))
	}

	// Favicon & icons
	for _, tc := range []struct {
		variant string
		wantDim int
	}{
		{"32", 32},
		{"180", 180},
		{"192", 192},
		{"maskable-512", 512},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/branding/icon/"+tc.variant, nil)
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("variant", tc.variant)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		rec := httptest.NewRecorder()
		srv.handleGetBrandingIcon(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("icon %s status=%d", tc.variant, rec.Code)
		}
		img, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
		if err != nil {
			t.Fatalf("decode icon %s: %v", tc.variant, err)
		}
		if img.Bounds().Dx() != tc.wantDim || img.Bounds().Dy() != tc.wantDim {
			t.Fatalf("icon %s expected %dx%d got %dx%d", tc.variant, tc.wantDim, tc.wantDim, img.Bounds().Dx(), img.Bounds().Dy())
		}
	}
}

func TestBrandingUploadLogoAndDynamicHTMLInjection(t *testing.T) {
	srv, _, userID, cleanup := setupBrandingTestEnv(t)
	defer cleanup()

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("app_name", "Jokiin Pro")
	_ = mw.WriteField("short_name", "JokiinPro")
	_ = mw.WriteField("workspace_name", "Studio Akademik")
	_ = mw.WriteField("theme_color", "#A7F3D0")
	_ = mw.WriteField("background_color", "#FFFBF2")
	part, _ := mw.CreateFormFile("logo", "logo.png")
	_, _ = part.Write(makeTransparentTestPNG(t, 256, 256))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/branding", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleUpdateBranding(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT branding status=%d body=%s", rec.Code, rec.Body.String())
	}

	var dto appBrandingDTO
	if err := json.Unmarshal(rec.Body.Bytes(), &dto); err != nil || !dto.HasLogo || dto.AppName != "Jokiin Pro" {
		t.Fatalf("unexpected dto: %+v err=%v", dto, err)
	}

	// Verify iOS 180x180 & maskable-512 have opaque corner pixels!
	for _, fn := range []string{"icon-180.png", "icon-maskable-512.png"} {
		data, err := os.ReadFile(filepath.Join(srv.brandingDir(), fn))
		if err != nil {
			t.Fatalf("missing %s: %v", fn, err)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("decode %s: %v", fn, err)
		}
		_, _, _, a := img.At(0, 0).RGBA()
		if a != 0xffff {
			t.Fatalf("expected opaque corner pixel on %s, got alpha=%d", fn, a)
		}
	}

	// Verify SSR index.html injection
	htmlOut := srv.renderDynamicIndexHTML(context.Background(), `<html><head><title>Ping!</title><!-- BRANDING_HEAD_PLACEHOLDER --></head></html>`)
	if !strings.Contains(htmlOut, "<title>Jokiin Pro · Studio Akademik</title>") {
		t.Fatalf("missing dynamic title in HTML: %s", htmlOut)
	}
	if !strings.Contains(htmlOut, `apple-touch-icon`) || !strings.Contains(htmlOut, `content="#FFFBF2"`) || !strings.Contains(htmlOut, `/manifest.webmanifest?v=`) {
		t.Fatalf("missing dynamic PWA head tags in HTML: %s", htmlOut)
	}

	// Remove logo reverts cleanly
	remReq := httptest.NewRequest(http.MethodPut, "/api/v1/settings/branding", strings.NewReader(`{"remove_logo":true}`))
	remReq.Header.Set("Content-Type", "application/json")
	remReq = remReq.WithContext(auth.WithPrincipal(remReq.Context(), &auth.Principal{UserID: userID, Role: "owner"}))
	remRec := httptest.NewRecorder()
	srv.handleUpdateBranding(remRec, remReq)
	if remRec.Code != http.StatusOK {
		t.Fatalf("remove logo status=%d body=%s", remRec.Code, remRec.Body.String())
	}
	var remDTO appBrandingDTO
	_ = json.Unmarshal(remRec.Body.Bytes(), &remDTO)
	if remDTO.HasLogo {
		t.Fatalf("expected has_logo=false after remove_logo, got %+v", remDTO)
	}
}
