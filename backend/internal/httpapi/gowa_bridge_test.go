package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestGowaLiveBridgeMocked(t *testing.T) {
	var archivePayloads []map[string]any
	// Mock GOWA v10.9.0 HTTP server (zero real messages sent!)
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[{"id":"ad","phone_number":"6289529537100","display_name":"Aldi Hidayat","state":"logged_in","jid":"6289529537100@s.whatsapp.net"}]}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/devices/ad/webhook":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"webhook_url":"http://127.0.0.1:8080/hooks/whatsapp","webhook_events":"message"}}`))
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/webhook"):
			_, _ = w.Write([]byte(`{"code":"SUCCESS","message":"webhook updated"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/chats":
			if r.URL.Query().Get("archived") == "true" {
				_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[
					{"jid":"628999888777@s.whatsapp.net","name":"Chat Arsip","last_message_time":"2026-12-27T08:00:00+07:00","archived":true}
				],"pagination":{"total":1,"limit":40,"offset":0}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[
				{"jid":"status@broadcast","name":"Status","last_message_time":"2026-12-27T09:00:00+07:00","archived":false},
				{"jid":"628111222333@s.whatsapp.net","name":"Rina Customer","last_message_time":"2026-12-27T08:50:00+07:00","archived":false},
				{"jid":"120363999@g.us","name":"Grup Diskusi","last_message_time":"2026-12-27T08:40:00+07:00","archived":false},
				{"jid":"628999888777@s.whatsapp.net","name":"Chat Arsip","last_message_time":"2026-12-27T08:00:00+07:00","archived":true}
			],"pagination":{"total":4,"limit":40,"offset":0}}}`))
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/chat/") && strings.HasSuffix(r.URL.Path, "/archive"):
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			archivePayloads = append(archivePayloads, p)
			_, _ = w.Write([]byte(`{"code":"SUCCESS","message":"chat archive updated"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/devices/ad/login":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"qr_link":"http://127.0.0.1:3001/statics/images/qr.png","qr_duration":30}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/send/message":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"MOCK-MSG-001"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found"}`))
		}
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	defer pool.Close()
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        time.Hour,
		SimulationMode:    true,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      "ad",
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", "ad", "+62 895-2953-7100")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	// 1. Device list returns live device & webhook_synced=true
	dr := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/devices", ownerCookie, nil)
	var dBody struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(dr.Body).Decode(&dBody)
	dr.Body.Close()
	if dr.StatusCode != 200 || len(dBody.Items) != 1 || dBody.Items[0]["webhook_synced"] != true {
		t.Fatalf("expected 1 synced device, got %d %+v", dr.StatusCode, dBody)
	}

	// 2. Chat list strips status@broadcast & filters DM vs group
	cr := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats?type=all", ownerCookie, nil)
	var cBody struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(cr.Body).Decode(&cBody)
	cr.Body.Close()
	if len(cBody.Items) != 2 {
		t.Fatalf("expected 2 chats (status@broadcast stripped), got %+v", cBody.Items)
	}
	crDM := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats?type=dm", ownerCookie, nil)
	var dmBody struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(crDM.Body).Decode(&dmBody)
	crDM.Body.Close()
	if len(dmBody.Items) != 1 || dmBody.Items[0]["name"] != "Rina Customer" {
		t.Fatalf("expected 1 DM chat Rina Customer, got %+v", dmBody.Items)
	}

	// 2b. Archived filter returns ONLY archived chats
	crArch := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats?type=archived", ownerCookie, nil)
	var archBody struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(crArch.Body).Decode(&archBody)
	crArch.Body.Close()
	if len(archBody.Items) != 1 || archBody.Items[0]["name"] != "Chat Arsip" || archBody.Items[0]["archived"] != true {
		t.Fatalf("expected 1 archived chat Chat Arsip, got %+v", archBody.Items)
	}

	// 2c. Two-way archive & unarchive forward both true and false cleanly
	ar1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/chats/628111222333%40s.whatsapp.net/archive", ownerCookie, map[string]any{"device_id": "ad", "archived": true})
	ar1.Body.Close()
	ar2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/chats/628111222333%40s.whatsapp.net/archive", ownerCookie, map[string]any{"device_id": "ad", "archived": false})
	ar2.Body.Close()
	if ar1.StatusCode != 200 || ar2.StatusCode != 200 || len(archivePayloads) != 2 || archivePayloads[0]["archived"] != true || archivePayloads[1]["archived"] != false {
		t.Fatalf("expected archive true & false forwarded, got statuses %d/%d payloads %+v", ar1.StatusCode, ar2.StatusCode, archivePayloads)
	}

	// 3. QR proxy URL rewrite
	qr := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/devices/ad/login", ownerCookie, nil)
	var qrBody struct {
		Results struct {
			QRProxyURL string `json:"qr_proxy_url"`
		} `json:"results"`
	}
	_ = json.NewDecoder(qr.Body).Decode(&qrBody)
	qr.Body.Close()
	if !strings.HasPrefix(qrBody.Results.QRProxyURL, "/api/v1/gowa/media-proxy?path=") {
		t.Fatalf("expected rewritten qr_proxy_url, got %+v", qrBody)
	}

	// 4. Media proxy strictly blocks path traversal & external URLs
	badProxy := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/media-proxy?path=/statics/../../etc/passwd", ownerCookie, nil)
	badProxy.Body.Close()
	if badProxy.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for traversal, got %d", badProxy.StatusCode)
	}

	// 5. Native GOWA webhook defaults new DM to ai_mode='manual' & blocks AI on groups!
	testJID := fmt.Sprintf("628777%d@s.whatsapp.net", time.Now().UnixNano())
	grpJID := fmt.Sprintf("120363%d@g.us", time.Now().UnixNano())
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM customers WHERE wa_jid IN ($1,$2)`, testJID, grpJID)
	})

	whPayload, _ := json.Marshal(map[string]any{
		"event":     "message",
		"device_id": "ad",
		"payload": map[string]any{
			"id":                  fmt.Sprintf("NAT-%d", time.Now().UnixNano()),
			"chat_id":             testJID,
			"from":                testJID,
			"sender_display_name": "Live User",
			"is_from_me":          false,
			"body":                "Halo kak",
		},
	})
	whSig := computeHMACSHA256(cfg.GowaWebhookSec, whPayload)
	whReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/hooks/whatsapp", bytes.NewReader(whPayload))
	whReq.Header.Set("X-Hub-Signature-256", "sha256="+whSig)
	whResp, _ := http.DefaultClient.Do(whReq)
	whResp.Body.Close()
	if whResp.StatusCode != 200 {
		t.Fatalf("native webhook expected 200, got %d", whResp.StatusCode)
	}

	var mode string
	_ = pool.QueryRow(ctx, `SELECT cv.ai_mode FROM conversations cv JOIN customers c ON c.id=cv.customer_id WHERE c.wa_jid=$1`, testJID).Scan(&mode)
	if mode != "manual" {
		t.Fatalf("live GOWA chat MUST default to ai_mode=manual, got %q", mode)
	}

	// Group chat AI draft strictly rejected (409)
	ens := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/chats/"+grpJID+"/ensure-customer", ownerCookie, map[string]any{"name": "Grup Test"})
	var ensBody struct{ ConversationID string `json:"conversation_id"` }
	_ = json.NewDecoder(ens.Body).Decode(&ensBody)
	ens.Body.Close()

	grpAI := authedReq(t, http.MethodPost, ts.URL+"/api/v1/inbox/conversations/"+ensBody.ConversationID+"/ai-draft", ownerCookie, map[string]any{"force_copilot": true})
	grpAI.Body.Close()
	if grpAI.StatusCode != http.StatusConflict {
		t.Fatalf("AI draft on group chat MUST return 409, got %d", grpAI.StatusCode)
	}
}

func TestAttachQuotedMessagesFromGowaContextMetadata(t *testing.T) {
	var srv *Server
	msgs := []map[string]any{
		{
			"id":                  "M1",
			"sender_display_name": "Mutiara",
			"is_from_me":          false,
			"content":             "Ini tanpa dapus dan kutipan ya ka",
			"media_type":          "",
		},
		{
			"id":                  "M2",
			"sender_display_name": "Mutiara",
			"is_from_me":          false,
			"content":             "On dapus",
			"media_type":          "document",
			"filename":            "SKRIPSI.pdf",
		},
		{
			"id":                  "M3",
			"sender_display_name": "Jokiin35",
			"is_from_me":          true,
			"content":             "berarti 2 lagi ya kak?",
			"media_type":          "",
		},
		{
			"id":               "R1",
			"is_from_me":       true,
			"content":          "siap kak",
			"context_metadata": `{"replied_to_id":"M1","replied_to_sender":"201701009158342@lid"}`,
		},
		{
			"id":               "R2",
			"is_from_me":       true,
			"content":          "Kami cek dulu file nya ya Kak",
			"context_metadata": `{"replied_to_id":"M2","replied_to_sender":"6283190767928@s.whatsapp.net"}`,
		},
		{
			"id":               "R3",
			"is_from_me":       false,
			"content":          "Iya",
			"context_metadata": `{"replied_to_id":"M3","replied_to_sender":"229055219634198@lid"}`,
		},
		{
			"id":               "R4",
			"is_from_me":       false,
			"content":          "lama",
			"context_metadata": `{"replied_to_id":"OLD999","replied_to_sender":"201701009158342@lid"}`,
		},
	}

	srv.attachQuotedMessages(context.Background(), "dev-test", msgs, "Mutiara")

	q1, ok := msgs[3]["quoted_message"].(map[string]any)
	if !ok || q1["found"] != true || q1["id"] != "M1" || q1["sender_name"] != "Mutiara" || q1["content"] != "Ini tanpa dapus dan kutipan ya ka" {
		t.Fatalf("unexpected q1: %+v", msgs[3]["quoted_message"])
	}
	q2, ok := msgs[4]["quoted_message"].(map[string]any)
	if !ok || q2["found"] != true || q2["media_type"] != "document" || q2["filename"] != "SKRIPSI.pdf" {
		t.Fatalf("unexpected q2: %+v", msgs[4]["quoted_message"])
	}
	q3, ok := msgs[5]["quoted_message"].(map[string]any)
	if !ok || q3["found"] != true || q3["is_from_me"] != true || q3["sender_name"] != "Anda" {
		t.Fatalf("unexpected q3: %+v", msgs[5]["quoted_message"])
	}
	q4, ok := msgs[6]["quoted_message"].(map[string]any)
	if !ok || q4["found"] != false || q4["id"] != "OLD999" {
		t.Fatalf("unexpected q4: %+v", msgs[6]["quoted_message"])
	}
}
