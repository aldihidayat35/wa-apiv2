package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func makeTinyPNG(c color.RGBA) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func TestSendInvoiceWAWithPreviewScreenshotsOrder(t *testing.T) {
	type sentImg struct {
		Phone    string
		Filename string
		Caption  string
	}
	var mu sync.Mutex
	var sent []sentImg

	devID := "dev-ss-" + uuid.NewString()[:6]
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/send/image" {
			_ = r.ParseMultipartForm(16 << 20)
			fhName := ""
			if r.MultipartForm != nil && len(r.MultipartForm.File["image"]) > 0 {
				fhName = r.MultipartForm.File["image"][0].Filename
			}
			mu.Lock()
			sent = append(sent, sentImg{
				Phone:    r.FormValue("phone"),
				Filename: fhName,
				Caption:  r.FormValue("caption"),
			})
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("SS-IMG-%d", idx)},
			})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/devices" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"data": []map[string]any{{"id": devID, "state": "logged_in"}}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(func() { pool.Close() })
	if _, err := migrate.Run(ctx, pool, "../../migrations"); err != nil {
		t.Fatalf("migrate failed: %v", err)
	}
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		PublicURL:         "https://yukajakin.web.id",
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-ss-0123456789abcdef0123456",
		SessionTTL:        time.Hour,
		SimulationMode:    false,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      devID,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	authSvc := auth.NewService(pool, time.Hour, false)
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", devID, "+62 895-0000-7777")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	brandID := srv.ensureDefaultBrand(ctx)
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT (device_id) DO UPDATE SET brand_id=EXCLUDED.brand_id`, devID, brandID)

	qKey := qrisKeyForBrand(brandID)
	var prevQRIS []byte
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, qKey).Scan(&prevQRIS) == nil
	qCfgBytes, _ := json.Marshal(map[string]any{
		"enabled":         true,
		"provider_label":  "Test QRIS",
		"static_payload":  testValidStaticQRISPayload(),
		"merchant_name":   "TEST MERCHANT",
		"merchant_city":   "JAKARTA",
		"nmid":            "ID1020000000001",
		"acquirer":        "COM.GO-JEK.WWW",
		"default_caption": "QRIS {{amount}}",
	})
	_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, qKey, qCfgBytes)

	cookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	custJID := fmt.Sprintf("628566%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custID, convID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custJID, "Klien SS Uji")
	if err != nil {
		t.Fatalf("seed client: %v", err)
	}
	ordID := uuid.New()
	ordCode := "ORD-SS-" + uuid.NewString()[:4]
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, client_order_number, customer_id, title, status, payment_status,
			total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage)
		VALUES ($1,$2,$3,$4,1,$5,'Makalah Uji SS','active','dp_paid',100000,0,100000,30,30000,30000,70000,'DIPROSES')
	`, ordID, brandID, convID, ordCode, custID)
	if err != nil {
		t.Fatalf("seed order: %v", err)
	}
	invID := uuid.New()
	invCode := "INV-SET-" + strings.ToUpper(invID.String()[:6])
	_, err = pool.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,'settlement',70000,'IDR','pending','qris_manual_acc','http://127.0.0.1/pay',NOW() + interval '24 hours')
	`, invID, brandID, ordID, invCode)
	if err != nil {
		t.Fatalf("seed invoice: %v", err)
	}

	t.Cleanup(func() {
		c := context.Background()
		if hadQRIS {
			_, _ = pool.Exec(c, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, qKey, prevQRIS)
		} else {
			_, _ = pool.Exec(c, `DELETE FROM app_settings WHERE key=$1`, qKey)
		}
		_, _ = pool.Exec(c, `DELETE FROM invoices WHERE id=$1`, invID)
		_, _ = pool.Exec(c, `DELETE FROM orders WHERE id=$1`, ordID)
		_, _ = pool.Exec(c, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(c, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(c, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(c, `DELETE FROM chat_last_messages WHERE device_id=$1 AND chat_jid=$2`, devID, custJID)
		_, _ = pool.Exec(c, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
	})

	// 1. Send 2 SS preview images + QRIS settlement -> MUST send SS#1 (caption) -> SS#2 ("") -> QRIS (settlement msg)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("send_qris", "true")
	_ = mw.WriteField("device_id", devID)
	_ = mw.WriteField("preview_caption", "Tugasnya sudah selesai ya Kak 😊 Ini cuplikan/SS hasilnya.")
	_ = mw.WriteField("message", "Silakan Kak payment sisanya sebesar Rp70.000 ya 😊")
	for i, col := range []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}} {
		part, _ := createMultipartFileWithMIME(mw, "preview_images", fmt.Sprintf("hasil-ss-%d.png", i+1), "image/png")
		_, _ = part.Write(makeTinyPNG(col))
	}
	_ = mw.Close()

	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/invoices/"+invID.String()+"/send-wa", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("send-wa multipart failed: %v", err)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d (%v)", resp.StatusCode, out)
	}
	if out["preview_count"] != float64(2) || out["with_qris"] != true {
		t.Fatalf("unexpected response payload: %+v", out)
	}

	mu.Lock()
	got := append([]sentImg(nil), sent...)
	mu.Unlock()
	if len(got) != 3 {
		t.Fatalf("expected 3 images sent (2 SS + 1 QRIS), got %d: %+v", len(got), got)
	}
	if got[0].Filename != "hasil-ss-1.png" || !strings.Contains(got[0].Caption, "cuplikan/SS") {
		t.Fatalf("SS #1 mismatch: %+v", got[0])
	}
	if got[1].Filename != "hasil-ss-2.png" || got[1].Caption != "" {
		t.Fatalf("SS #2 mismatch (should have empty caption): %+v", got[1])
	}
	if !strings.HasPrefix(got[2].Filename, "QRIS-INV-SET-") || !strings.Contains(got[2].Caption, "Rp70.000") {
		t.Fatalf("QRIS image #3 mismatch: %+v", got[2])
	}

	var storedImgs int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND origin='owner_ui' AND content_type='image'`, convID).Scan(&storedImgs)
	if storedImgs != 3 {
		t.Fatalf("expected 3 image messages persisted in DB, got %d", storedImgs)
	}

	// 2. >5 preview images MUST return HTTP 400
	var tooMany bytes.Buffer
	mw2 := multipart.NewWriter(&tooMany)
	for i := 0; i < 6; i++ {
		part, _ := createMultipartFileWithMIME(mw2, "preview_images", fmt.Sprintf("ss-%d.png", i+1), "image/png")
		_, _ = part.Write(makeTinyPNG(color.RGBA{0, 0, 255, 255}))
	}
	_ = mw2.Close()
	req2, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/invoices/"+invID.String()+"/send-wa", &tooMany)
	req2.Header.Set("Content-Type", mw2.FormDataContentType())
	req2.AddCookie(cookie)
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("too-many request failed: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for >5 preview images, got %d", resp2.StatusCode)
	}
}
