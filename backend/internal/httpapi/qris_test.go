package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	_ "image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/qris"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

const testGoPayQRISFile = `C:\Users\USER\.gemini\antigravity\brain\1fa40ce9-14b4-4b21-acc2-4ab5dff881ac\.user_uploaded\media_1798382334705_a2df37ce.jpg`

func TestQRISSettingsRenderChatSendAndInvoiceWA(t *testing.T) {
	imgBytes, err := os.ReadFile(testGoPayQRISFile)
	if err != nil {
		t.Skipf("real GoPay QRIS image not found: %v", err)
	}

	var sentImages int
	var lastDecodedPayload string
	var lastCaption string
	var lastDeviceID string

	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/send/image":
			lastDeviceID = r.Header.Get("X-Device-Id")
			if err := r.ParseMultipartForm(10 << 20); err == nil {
				lastCaption = r.FormValue("caption")
				if f, hdr, err := r.FormFile("image"); err == nil {
					defer f.Close()
					data, _ := io.ReadAll(f)
					partCT := strings.ToLower(hdr.Header.Get("Content-Type"))
					fnLower := strings.ToLower(hdr.Filename)
					if partCT != "image/png" || !strings.HasSuffix(fnLower, ".png") || len(data) < 8 || string(data[:4]) != "\x89PNG" {
						w.WriteHeader(http.StatusBadRequest)
						_, _ = w.Write([]byte(`{"code":"VALIDATION_ERROR","message":"your image is not allowed. please use jpg/jpeg/png"}`))
						return
					}
					if txt, derr := qris.DecodeImage(data); derr == nil {
						lastDecodedPayload = txt
						sentImages++
					} else {
						t.Logf("mockGowa DecodeImage error (len=%d): %v", len(data), derr)
					}
				}
			}
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"MOCK-QRIS-IMG"}}`))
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

	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key = 'payment_qris'`)
	})

	cfg := &config.Config{
		AppEnv:          "test",
		Port:            8080,
		Timezone:        "Asia/Jakarta",
		Location:        mustLoc("Asia/Jakarta"),
		SessionSecret:   "test-secret-key-at-least-32-bytes-long",
		SessionTTL:      time.Hour,
		UploadDir:       filepath.Join(t.TempDir(), "uploads"),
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

	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	if err != nil || loginRes.StatusCode != 200 {
		t.Fatalf("owner login failed: err=%v", err)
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

	// 1. Upload GoPay QRIS image and enable
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("enabled", "true")
	_ = mw.WriteField("provider_label", "GoPay Merchant QRIS")
	p, _ := mw.CreateFormFile("image", "qris-gopay.jpg")
	_, _ = p.Write(imgBytes)
	_ = mw.Close()

	ures := doReq(http.MethodPut, "/api/v1/settings/qris", mw.FormDataContentType(), &buf)
	if ures.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(ures.Body)
		t.Fatalf("update qris failed %d: %s", ures.StatusCode, string(b))
	}
	var saved map[string]any
	_ = json.NewDecoder(ures.Body).Decode(&saved)
	ures.Body.Close()
	if saved["configured"] != true || saved["enabled"] != true || saved["has_template_image"] != true || !strings.Contains(saved["nmid"].(string), "ID1025410902270") {
		t.Fatalf("unexpected qris settings response: %+v", saved)
	}

	// 2. Render preview PNG for Rp75.000 & re-decode to verify tag 54 == "75000" and template height > 845
	rres := doReq(http.MethodGet, "/api/v1/qris/image?amount=75000&label=TEST-75K", "", nil)
	if rres.StatusCode != 200 || rres.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("render qris image failed: status=%d ct=%s", rres.StatusCode, rres.Header.Get("Content-Type"))
	}
	pngData, _ := io.ReadAll(rres.Body)
	rres.Body.Close()
	if cfgImg, _, cerr := image.DecodeConfig(bytes.NewReader(pngData)); cerr != nil || cfgImg.Height <= 845 {
		t.Fatalf("expected official GoPay standee PNG height > 845, got err=%v cfg=%+v", cerr, cfgImg)
	}
	decoded, err := qris.DecodeImage(pngData)
	if err != nil {
		t.Fatalf("re-decode rendered preview PNG failed: %v", err)
	}
	entries, _ := qris.ParseTLV(decoded)
	foundAmt := ""
	for _, e := range entries {
		if e.Tag == "54" {
			foundAmt = e.Value
		}
	}
	if foundAmt != "75000" {
		t.Fatalf("expected rendered QR tag 54=75000, got %q", foundAmt)
	}

	// 3. Send dynamic QRIS in chat via /send-qris
	sres := doReq(http.MethodPost, "/api/v1/gowa/chats/628111000222@s.whatsapp.net/send-qris", "application/json", strings.NewReader(`{"device_id":"ad","amount":125000,"label":"DP-ORDER"}`))
	if sres.StatusCode != 200 {
		b, _ := io.ReadAll(sres.Body)
		t.Fatalf("send-qris failed %d: %s", sres.StatusCode, string(b))
	}
	sres.Body.Close()
	if sentImages != 1 || lastDeviceID != "ad" || !strings.Contains(lastDecodedPayload, "5406125000") || !strings.Contains(lastCaption, "Rp125.000") {
		t.Fatalf("unexpected mock GOWA send-qris: count=%d dev=%q payload=%q caption=%q", sentImages, lastDeviceID, lastDecodedPayload, lastCaption)
	}

	// 4. Send invoice WA automatically sends dynamic QRIS PNG with invoice amount
	var invID, orderID uuid.UUID
	var invAmount int64
	if qerr := pool.QueryRow(ctx, `SELECT id, order_id, amount FROM invoices LIMIT 1`).Scan(&invID, &orderID, &invAmount); qerr == nil {
		wres := doReq(http.MethodPost, "/api/v1/orders/"+orderID.String()+"/invoices/"+invID.String()+"/send-wa", "application/json", strings.NewReader(`{"device_id":"wajoki2"}`))
		if wres.StatusCode != 200 {
			b, _ := io.ReadAll(wres.Body)
			t.Fatalf("send invoice wa failed %d: %s", wres.StatusCode, string(b))
		}
		var wr map[string]any
		_ = json.NewDecoder(wres.Body).Decode(&wr)
		wres.Body.Close()
		if wr["with_qris"] != true || sentImages != 2 || lastDeviceID != "wajoki2" {
			t.Fatalf("expected invoice WA to send QRIS image to wajoki2, got resp=%+v sentImages=%d dev=%q", wr, sentImages, lastDeviceID)
		}
	}
}
