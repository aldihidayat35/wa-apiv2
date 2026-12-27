package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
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

func TestFormatChatListPreview(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 16, 0, 0, 0, time.UTC)
	t1 := t0.Add(5 * time.Minute)
	t2 := t0.Add(10 * time.Minute)

	outMsg := &chatLastMsgRow{
		IsFromMe:    true,
		Content:     "Halo kak,\nini invoice nya",
		MessageTime: t0,
	}
	p, isRx, _ := formatChatListPreview(false, outMsg, nil)
	if isRx || p != "Anda: Halo kak, ini invoice nya" {
		t.Fatalf("unexpected outbound preview: %q (isRx=%v)", p, isRx)
	}

	inMsg := &chatLastMsgRow{
		IsFromMe:    false,
		SenderName:  "Budi",
		Content:     "Siap terima kasih",
		MessageTime: t0,
	}
	pDM, _, _ := formatChatListPreview(false, inMsg, nil)
	if pDM != "Siap terima kasih" {
		t.Fatalf("unexpected DM inbound preview: %q", pDM)
	}
	pGrp, _, _ := formatChatListPreview(true, inMsg, nil)
	if pGrp != "Budi: Siap terima kasih" {
		t.Fatalf("unexpected group inbound preview: %q", pGrp)
	}

	pdfMsg := &chatLastMsgRow{
		IsFromMe:    true,
		MediaType:   "document",
		Filename:    "revisi-final.pdf",
		MessageTime: t0,
	}
	pPDF, _, _ := formatChatListPreview(false, pdfMsg, nil)
	if pPDF != "Anda: 📄 revisi-final.pdf" {
		t.Fatalf("unexpected PDF preview: %q", pPDF)
	}

	// Reaction AFTER last message -> show reaction preview
	rx := &chatReactionRow{
		IsFromMe:      true,
		Emoji:         "⏳",
		TargetPreview: "Stiker",
		ReactedAt:     t1,
	}
	pRx, isRx2, em := formatChatListPreview(false, outMsg, rx)
	if !isRx2 || em != "⏳" || pRx != `Anda bereaksi ⏳ pada: "Stiker"` {
		t.Fatalf("unexpected reaction preview: %q isRx=%v em=%q", pRx, isRx2, em)
	}

	// Newer message AFTER reaction -> hide reaction preview and show new message
	newerMsg := &chatLastMsgRow{
		IsFromMe:    false,
		Content:     "Sudah saya transfer ya",
		MessageTime: t2,
	}
	pNew, isRx3, _ := formatChatListPreview(false, newerMsg, rx)
	if isRx3 || pNew != "Sudah saya transfer ya" {
		t.Fatalf("expected newer message to supersede reaction, got %q (isRx=%v)", pNew, isRx3)
	}
}

func TestReactionsPersistenceAddChangeRemoveAndWebhook(t *testing.T) {
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/chats":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[
				{"jid":"628111222333@s.whatsapp.net","name":"Rina Customer","last_message_time":"2026-12-27T10:00:00Z","archived":false}
			],"pagination":{"total":1,"limit":40,"offset":0}}}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/messages"):
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[
				{"id":"MSG-RX-1","chat_jid":"628111222333@s.whatsapp.net","sender_display_name":"Rina","content":"Tolong proses ya","timestamp":"2026-12-27T10:00:00Z","is_from_me":false,"media_type":""}
			],"chat_info":{"jid":"628111222333@s.whatsapp.net","name":"Rina Customer"},"pagination":{"total":1}}}`))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reaction"):
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"message_id":"MSG-RX-1"}}`))
		default:
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{}}`))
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
		_, _ = pool.Exec(context.Background(), `DELETE FROM chat_message_reactions WHERE device_id = 'ad' AND message_id = 'MSG-RX-1'`)
		_, _ = pool.Exec(context.Background(), `DELETE FROM chat_last_messages WHERE device_id = 'ad' AND chat_jid = '628111222333@s.whatsapp.net'`)
	})
	_, _ = pool.Exec(ctx, `DELETE FROM chat_message_reactions WHERE device_id = 'ad' AND message_id = 'MSG-RX-1'`)
	_, _ = pool.Exec(ctx, `DELETE FROM chat_last_messages WHERE device_id = 'ad' AND chat_jid = '628111222333@s.whatsapp.net'`)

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

	// 1. Add reaction ⏳ via API
	resp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/messages/MSG-RX-1/reaction", ownerCookie, map[string]any{
		"device_id": "ad", "phone": "628111222333@s.whatsapp.net", "emoji": "⏳", "target_preview": "Tolong proses ya",
	})
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200 adding reaction, got %d", resp.StatusCode)
	}

	// Verify reaction appears in message list AND chat preview
	chatsResp := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats?device_id=ad", ownerCookie, nil)
	var chatsBody struct {
		Items []struct {
			LastMessagePreview string `json:"last_message_preview"`
			LastPreviewIsRx    bool   `json:"last_preview_is_reaction"`
		} `json:"items"`
	}
	_ = json.NewDecoder(chatsResp.Body).Decode(&chatsBody)
	chatsResp.Body.Close()
	if len(chatsBody.Items) != 1 || !chatsBody.Items[0].LastPreviewIsRx || !strings.Contains(chatsBody.Items[0].LastMessagePreview, "Anda bereaksi ⏳") {
		t.Fatalf("unexpected reaction chat preview: %+v", chatsBody.Items)
	}

	// 2. Change reaction to ❤️
	resp2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/messages/MSG-RX-1/reaction", ownerCookie, map[string]any{
		"device_id": "ad", "phone": "628111222333@s.whatsapp.net", "emoji": "❤️", "target_preview": "Tolong proses ya",
	})
	resp2.Body.Close()

	// 3. Client reaction webhook
	whPayload, _ := json.Marshal(map[string]any{
		"event":     "message.reaction",
		"device_id": "ad",
		"payload": map[string]any{
			"chat_id":             "628111222333@s.whatsapp.net",
			"reacted_message_id":  "MSG-RX-1",
			"reaction":            "👍",
			"sender_id":           "628111222333@s.whatsapp.net",
			"sender_display_name": "Rina",
			"is_from_me":          false,
		},
	})
	whReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/hooks/whatsapp", bytes.NewReader(whPayload))
	whReq.Header.Set("Content-Type", "application/json")
	whReq.Header.Set("X-Simulator-Internal", "true")
	whResp, err := http.DefaultClient.Do(whReq)
	if err != nil {
		t.Fatalf("webhook post failed: %v", err)
	}
	whResp.Body.Close()

	msgsResp := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats/628111222333%40s.whatsapp.net/messages?device_id=ad", ownerCookie, nil)
	var msgsBody struct {
		Messages []struct {
			ID        string `json:"id"`
			Reactions []struct {
				Emoji    string `json:"emoji"`
				IsFromMe bool   `json:"is_from_me"`
			} `json:"reactions"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(msgsResp.Body).Decode(&msgsBody)
	msgsResp.Body.Close()
	if len(msgsBody.Messages) != 1 || len(msgsBody.Messages[0].Reactions) != 2 {
		t.Fatalf("expected 2 reactions (owner ❤️ + client 👍), got %+v", msgsBody.Messages)
	}

	// 4. Remove owner reaction (emoji: "")
	resp3 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/messages/MSG-RX-1/reaction", ownerCookie, map[string]any{
		"device_id": "ad", "phone": "628111222333@s.whatsapp.net", "emoji": "",
	})
	resp3.Body.Close()

	msgsResp2 := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats/628111222333%40s.whatsapp.net/messages?device_id=ad", ownerCookie, nil)
	var msgsBody2 struct {
		Messages []struct {
			Reactions []struct {
				Emoji    string `json:"emoji"`
				IsFromMe bool   `json:"is_from_me"`
			} `json:"reactions"`
		} `json:"messages"`
	}
	_ = json.NewDecoder(msgsResp2.Body).Decode(&msgsBody2)
	msgsResp2.Body.Close()
	if len(msgsBody2.Messages[0].Reactions) != 1 || msgsBody2.Messages[0].Reactions[0].IsFromMe {
		t.Fatalf("expected only client 👍 after removing owner reaction, got %+v", msgsBody2.Messages[0].Reactions)
	}
}
