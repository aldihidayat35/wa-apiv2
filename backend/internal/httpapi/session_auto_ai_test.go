package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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

func TestSessionAutoAIToggleExcludesGroups(t *testing.T) {
	devID := "test-auto-dev-" + uuid.NewString()[:6]
	dm1JID := fmt.Sprintf("628111%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	dm2JID := fmt.Sprintf("628222%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	dmNewJID := fmt.Sprintf("628333%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	dmAfterOffJID := fmt.Sprintf("628444%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	dmUnseededJID := fmt.Sprintf("628555%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	grp1JID := fmt.Sprintf("1203631%d@g.us", time.Now().UnixNano()%10000000)
	grpNewJID := fmt.Sprintf("1203632%d@g.us", time.Now().UnixNano()%10000000)
	grpUnseededJID := fmt.Sprintf("1203633%d@g.us", time.Now().UnixNano()%10000000)

	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "SUCCESS",
				"results": map[string]any{
					"data": []map[string]any{
						{"id": devID, "phone_number": "6289500001111", "display_name": "Test Session", "state": "logged_in", "jid": "6289500001111@s.whatsapp.net"},
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/devices/"+devID+"/webhook":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"webhook_url":"http://127.0.0.1:8080/hooks/whatsapp","webhook_events":"message"}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/chats":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": "SUCCESS",
				"results": map[string]any{
					"data": []map[string]any{
						{"jid": dmUnseededJID, "name": "Unseeded DM", "last_message_time": "2026-12-28T07:00:00+07:00", "archived": false},
						{"jid": grpUnseededJID, "name": "Unseeded Group", "last_message_time": "2026-12-28T06:55:00+07:00", "archived": false},
					},
					"pagination": map[string]any{"total": 2, "limit": 40, "offset": 0},
				},
			})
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

	var prevAutoAI []byte
	hadPrev := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, sessionAutoAISettingKey).Scan(&prevAutoAI) == nil
	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM customers WHERE wa_jid = ANY($1::text[])`, []string{
			dm1JID, dm2JID, dmNewJID, dmAfterOffJID, grp1JID, grpNewJID,
		})
		_, _ = pool.Exec(c, `DELETE FROM brand_devices WHERE device_id = $1`, devID)
		if hadPrev {
			_, _ = pool.Exec(c, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, NOW()) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()`, sessionAutoAISettingKey, prevAutoAI)
		} else {
			_, _ = pool.Exec(c, `DELETE FROM app_settings WHERE key = $1`, sessionAutoAISettingKey)
		}
	})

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
		GowaDeviceID:      devID,
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", devID, "+62 895-0000-1111")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	brandID := srv.ensureDefaultBrand(ctx)
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1, $2) ON CONFLICT (device_id) DO UPDATE SET brand_id = EXCLUDED.brand_id`, devID, brandID)

	// Seed 2 existing DMs and 1 existing group chat in manual mode
	_, dm1ConvID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, dm1JID, "DM Satu")
	if err != nil {
		t.Fatalf("seed dm1: %v", err)
	}
	_, dm2ConvID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, dm2JID, "DM Dua")
	if err != nil {
		t.Fatalf("seed dm2: %v", err)
	}
	_, grp1ConvID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, grp1JID, "Grup Satu")
	if err != nil {
		t.Fatalf("seed grp1: %v", err)
	}

	getMode := func(convID uuid.UUID) string {
		var m string
		_ = pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id = $1`, convID).Scan(&m)
		return m
	}
	if getMode(dm1ConvID) != "manual" || getMode(dm2ConvID) != "manual" || getMode(grp1ConvID) != "manual" {
		t.Fatalf("expected seeded conversations to start manual")
	}

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	// 1. Enable Session Auto-AI via 1-click endpoint
	onResp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/devices/"+devID+"/auto-ai", ownerCookie, map[string]any{"enabled": true})
	var onBody struct {
		AutoAIEnabled        bool  `json:"auto_ai_enabled"`
		UpdatedConversations int64 `json:"updated_conversations"`
		GroupChatsProtected  int64 `json:"group_chats_protected"`
	}
	_ = json.NewDecoder(onResp.Body).Decode(&onBody)
	onResp.Body.Close()
	if onResp.StatusCode != http.StatusOK || !onBody.AutoAIEnabled || onBody.UpdatedConversations < 2 || onBody.GroupChatsProtected < 1 {
		t.Fatalf("unexpected enable response: %d %+v", onResp.StatusCode, onBody)
	}
	if getMode(dm1ConvID) != "auto" || getMode(dm2ConvID) != "auto" {
		t.Fatalf("expected both DMs to become auto, got dm1=%s dm2=%s", getMode(dm1ConvID), getMode(dm2ConvID))
	}
	if getMode(grp1ConvID) != "manual" {
		t.Fatalf("group chat MUST stay manual, got %s", getMode(grp1ConvID))
	}

	// 2. GET /gowa/devices reports auto_ai_enabled=true
	devResp := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/devices", ownerCookie, nil)
	var devBody struct {
		Items []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(devResp.Body).Decode(&devBody)
	devResp.Body.Close()
	if devResp.StatusCode != 200 || len(devBody.Items) != 1 || devBody.Items[0]["auto_ai_enabled"] != true {
		t.Fatalf("expected auto_ai_enabled=true in device list, got %d %+v", devResp.StatusCode, devBody)
	}

	// 3. GET /gowa/chats overlays unseeded DM as auto and unseeded group as manual
	chatResp := authedReq(t, http.MethodGet, ts.URL+"/api/v1/gowa/chats?device_id="+devID+"&type=all", ownerCookie, nil)
	var chatBody struct {
		SessionAutoAIEnabled bool             `json:"session_auto_ai_enabled"`
		Items                []map[string]any `json:"items"`
	}
	_ = json.NewDecoder(chatResp.Body).Decode(&chatBody)
	chatResp.Body.Close()
	if chatResp.StatusCode != 200 || !chatBody.SessionAutoAIEnabled {
		t.Fatalf("expected session_auto_ai_enabled=true in chat list, got %d %+v", chatResp.StatusCode, chatBody)
	}
	for _, item := range chatBody.Items {
		if item["jid"] == dmUnseededJID && item["ai_mode"] != "auto" {
			t.Fatalf("expected unseeded DM to overlay ai_mode=auto, got %+v", item)
		}
		if item["jid"] == grpUnseededJID && item["ai_mode"] != "manual" {
			t.Fatalf("expected unseeded group to overlay ai_mode=manual, got %+v", item)
		}
	}

	// 4. Brand-new incoming DM starts as auto
	resDM, st, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   devID,
		GatewayMessageID: "AUTO-NEW-DM-" + uuid.NewString()[:6],
		WAJID:            dmNewJID,
		Phone:            "6283330001",
		SenderName:       "Klien Baru",
		FromMe:           false,
		ContentType:      "text",
		Body:             "Halo kak mau tanya",
		Source:           "whatsapp",
	})
	if err != nil || st != http.StatusOK {
		t.Fatalf("process new DM failed: %d %v", st, err)
	}
	dmNewConvID := resDM["conversation_id"].(uuid.UUID)
	if getMode(dmNewConvID) != "auto" {
		t.Fatalf("new DM while session Auto-AI ON must start auto, got %s", getMode(dmNewConvID))
	}

	// 5. Brand-new incoming group message starts as manual
	resGrp, st, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   devID,
		GatewayMessageID: "AUTO-NEW-GRP-" + uuid.NewString()[:6],
		WAJID:            grpNewJID,
		Phone:            "1203632",
		SenderName:       "Grup Baru",
		FromMe:           false,
		ContentType:      "text",
		Body:             "Pesan grup",
		Source:           "whatsapp",
	})
	if err != nil || st != http.StatusOK {
		t.Fatalf("process new group failed: %d %v", st, err)
	}
	grpNewConvID := resGrp["conversation_id"].(uuid.UUID)
	if getMode(grpNewConvID) != "manual" {
		t.Fatalf("new group while session Auto-AI ON MUST start manual, got %s", getMode(grpNewConvID))
	}

	// 6. Owner manual phone reply switches ONLY that single DM to manual; session stays ON
	_, st, err = srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   devID,
		GatewayMessageID: "OWNER-ECHO-" + uuid.NewString()[:6],
		WAJID:            dm1JID,
		Phone:            "6281110001",
		SenderName:       "Owner",
		FromMe:           true,
		ContentType:      "text",
		Body:             "Siap saya balas manual",
		Source:           "whatsapp",
	})
	if err != nil || st != http.StatusOK {
		t.Fatalf("owner takeover failed: %d %v", st, err)
	}
	if getMode(dm1ConvID) != "manual" {
		t.Fatalf("takeover DM must become manual, got %s", getMode(dm1ConvID))
	}
	if getMode(dm2ConvID) != "auto" || !srv.isSessionAutoAIEnabled(ctx, devID) {
		t.Fatalf("single takeover must not turn off other DMs or session Auto-AI")
	}

	// 7. PATCH conversation to auto on group chat strictly forbidden
	patchGrp := authedReq(t, http.MethodPatch, ts.URL+"/api/v1/inbox/conversations/"+grp1ConvID.String(), ownerCookie, map[string]any{"ai_mode": "auto"})
	patchGrp.Body.Close()
	if patchGrp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 group_ai_forbidden when enabling AI on group, got %d", patchGrp.StatusCode)
	}
	if getMode(grp1ConvID) != "manual" {
		t.Fatalf("group chat MUST remain manual after forbidden PATCH")
	}

	// 8. Disable Session Auto-AI -> all DMs revert to manual & new DM starts manual
	offResp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/gowa/devices/"+devID+"/auto-ai", ownerCookie, map[string]any{"enabled": false})
	var offBody struct {
		AutoAIEnabled bool `json:"auto_ai_enabled"`
	}
	_ = json.NewDecoder(offResp.Body).Decode(&offBody)
	offResp.Body.Close()
	if offResp.StatusCode != http.StatusOK || offBody.AutoAIEnabled {
		t.Fatalf("unexpected disable response: %d %+v", offResp.StatusCode, offBody)
	}
	if getMode(dm2ConvID) != "manual" || getMode(dmNewConvID) != "manual" {
		t.Fatalf("expected DMs to revert to manual after disable, got dm2=%s dmNew=%s", getMode(dm2ConvID), getMode(dmNewConvID))
	}
	resAfterOff, st, err := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   devID,
		GatewayMessageID: "AUTO-OFF-DM-" + uuid.NewString()[:6],
		WAJID:            dmAfterOffJID,
		Phone:            "6284440001",
		SenderName:       "Klien Setelah Off",
		FromMe:           false,
		ContentType:      "text",
		Body:             "Halo",
		Source:           "whatsapp",
	})
	if err != nil || st != http.StatusOK {
		t.Fatalf("process post-off DM failed: %d %v", st, err)
	}
	if getMode(resAfterOff["conversation_id"].(uuid.UUID)) != "manual" {
		t.Fatalf("new DM after session Auto-AI OFF must start manual")
	}
}
