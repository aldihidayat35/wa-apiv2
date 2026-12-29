package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/projekgowa/app/internal/gateway"
)

func testStaticEMVQRIS(merchant string) string {
	tlv := func(tag, val string) string {
		return fmt.Sprintf("%s%02d%s", tag, len(val), val)
	}
	base := tlv("00", "01") +
		tlv("01", "11") +
		tlv("51", tlv("00", "ID.CO.QRIS.WWW")+tlv("02", "ID1025410902270")+tlv("03", "UMI")) +
		tlv("52", "5999") +
		tlv("53", "360") +
		tlv("58", "ID") +
		tlv("59", merchant) +
		tlv("60", "JAKARTA") +
		tlv("61", "10110") +
		"6304"
	crc := uint16(0xFFFF)
	for i := 0; i < len(base); i++ {
		crc ^= uint16(base[i]) << 8
		for j := 0; j < 8; j++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return base + fmt.Sprintf("%04X", crc)
}

func TestParseMobilePayTrigger(t *testing.T) {
	valid := []struct {
		input string
		amt   int64
		label string
	}{
		{"#pay-10k", 10000, ""},
		{"#pay-50rb DP Makalah", 50000, "DP Makalah"},
		{"#pay 75.000 Pelunasan", 75000, "Pelunasan"},
		{"#qris-1.5jt", 1500000, ""},
		{"#qris rp25k", 25000, ""},
		{"#pay-2,5k", 2500, ""},
		{"#PAY-100000  Order Skripsi", 100000, "Order Skripsi"},
	}
	for _, tc := range valid {
		amt, lbl, ok := parseMobilePayTrigger(tc.input)
		if !ok || amt != tc.amt || lbl != tc.label {
			t.Errorf("parseMobilePayTrigger(%q) = (%d, %q, %v), want (%d, %q, true)", tc.input, amt, lbl, ok, tc.amt, tc.label)
		}
	}
	invalid := []string{
		"#pay-0",
		"#pay-abc",
		"halo kak",
		"bayar 50k",
		"tolong #pay-10k",
		"#pay-",
	}
	for _, s := range invalid {
		if amt, lbl, ok := parseMobilePayTrigger(s); ok {
			t.Errorf("parseMobilePayTrigger(%q) unexpectedly succeeded: (%d, %q)", s, amt, lbl)
		}
	}
}

func TestMobileQRISTriggerEndToEnd(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	var mu sync.Mutex
	var revokedPaths []string
	var sentImages int
	var lastCaption string
	var lastFilename string

	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/revoke") && r.Method == http.MethodPost:
			mu.Lock()
			revokedPaths = append(revokedPaths, r.URL.Path)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":"SUCCESS","message":"revoked"}`))
		case r.URL.Path == "/send/image" && r.Method == http.MethodPost:
			if err := r.ParseMultipartForm(10 << 20); err == nil {
				mu.Lock()
				sentImages++
				lastCaption = r.FormValue("caption")
				if fhs := r.MultipartForm.File["image"]; len(fhs) > 0 {
					lastFilename = fhs[0].Filename
					f, _ := fhs[0].Open()
					if f != nil {
						_, _ = io.ReadAll(f)
						_ = f.Close()
					}
				}
				mu.Unlock()
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"QRIS-MOB-OUT-1"}}`))
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[]}}`))
		}
	}))
	defer mockGowa.Close()

	prevGW := srv.gw
	prevMode := srv.cfg.GowaMode
	srv.gw = gateway.NewLiveGOWAGateway(mockGowa.URL, "", "dev-mob", "628111111111")
	srv.cfg.GowaMode = "live"
	defer func() {
		srv.gw = prevGW
		srv.cfg.GowaMode = prevMode
	}()

	cfg := qrisConfig{
		Enabled:        true,
		MerchantName:   "PING TEST",
		StaticPayload:  testStaticEMVQRIS("PING TEST"),
		DefaultCaption: "Silakan scan QRIS {{amount}} ({{label}}).",
	}
	cfgBytes, _ := json.Marshal(cfg)
	if _, err := pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, qrisSettingsKey, cfgBytes); err != nil {
		t.Fatalf("seed qris config: %v", err)
	}

	payload, _ := json.Marshal(map[string]any{
		"id":         "MOB-CMD-001",
		"chat_id":    "6287711223344@s.whatsapp.net",
		"from":       "6287711223344@s.whatsapp.net",
		"is_from_me": true,
		"body":       "#pay-50k DP Makalah",
	})

	res1, code1 := srv.processNativeGowaWebhook(ctx, "message", "dev-mob", payload)
	if code1 != http.StatusOK {
		t.Fatalf("first webhook failed: code=%d res=%+v", code1, res1)
	}
	// Duplicate webhook must NOT send a second QRIS.
	_, _ = srv.processNativeGowaWebhook(ctx, "message", "dev-mob", payload)

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		done := sentImages >= 1 && len(revokedPaths) >= 1
		mu.Unlock()
		if done {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if len(revokedPaths) != 1 || !strings.Contains(revokedPaths[0], "MOB-CMD-001") {
		t.Fatalf("expected command message revoked once, got %v", revokedPaths)
	}
	if sentImages != 1 {
		t.Fatalf("expected exactly 1 QRIS image sent, got %d", sentImages)
	}
	if !strings.Contains(lastCaption, "50.000") || !strings.Contains(lastCaption, "DP Makalah") {
		t.Fatalf("unexpected QRIS caption: %q", lastCaption)
	}
	if lastFilename != "QRIS-50000.png" {
		t.Fatalf("unexpected filename: %q", lastFilename)
	}
}
