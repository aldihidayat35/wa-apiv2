package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestUnknownInfoEscalationSkillAndFastPath(t *testing.T) {
	type sentWA struct {
		Phone   string `json:"phone"`
		Message string `json:"message"`
	}
	var mu sync.Mutex
	var sent []sentWA
	llmCalls := 0

	devID := "dev-unk-" + uuid.NewString()[:6]
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/send/message" {
			var m sentWA
			_ = json.NewDecoder(r.Body).Decode(&m)
			mu.Lock()
			sent = append(sent, m)
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("UNK-GW-%d", idx)},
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
		_, _ = w.Write([]byte(`{"error":"not_found"}`))
	}))
	defer mockGowa.Close()

	// Mock SumoPod LLM returning needs_escalation=true, escalation_reason="unknown_info" with a verbose draft
	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		llmCalls++
		mu.Unlock()
		content := `{"intent":"unknown_info","candidate_order_codes":[],"missing_info":["data_lama"],"draft_reply":"Waduh kak saya kurang yakin soal file minggu lalu, mungkin belum masuk di sistem kami yang baru","needs_owner_price":false,"clarification_needed":false,"needs_escalation":true,"escalation_reason":"unknown_info","escalation_question":"Klien menanyakan file email minggu lalu yang belum ada di sistem."}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-unk-test",
			"model": "glm-5.3-flash",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 50, "completion_tokens": 30},
		})
	}))
	defer mockLLM.Close()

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

	// Snapshot mutable app_settings
	snapKeys := []string{"global_settings", "ai_mode", "ai_base_url", "ai_api_key", "ai_model", "ai_global_enabled"}
	prevVals := make(map[string][]byte)
	for _, k := range snapKeys {
		var v []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&v) == nil {
			prevVals[k] = v
		}
	}

	ownerPhone := "6281299998888"
	ownerJID := ownerPhone + "@s.whatsapp.net"
	gBytes, _ := json.Marshal(map[string]any{
		"owner_wa_number":        ownerPhone,
		"default_dp_percent":     25,
		"default_working_hours":  "Sen-Sab 08:00-21:00 WIB",
		"escalation_triggers":    []string{"complaint", "refund", "payment_dispute", "out_of_policy", "fallback_owner"},
		"escalation_max_retries": 0,
	})
	upsertSet := func(k string, v any) {
		b, _ := json.Marshal(v)
		_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, b)
	}
	_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings',$1,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, gBytes)
	upsertSet("ai_mode", "live")
	upsertSet("ai_base_url", mockLLM.URL)
	upsertSet("ai_api_key", "sk-test-unknown")
	upsertSet("ai_model", "glm-5.3-flash")
	upsertSet("ai_global_enabled", true)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		PublicURL:         "https://yukajakin.web.id",
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        time.Hour,
		SimulationMode:    true,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      devID,
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "live",
		AIBaseURL:         mockLLM.URL,
		AIAPIKey:          "sk-test-unknown",
		AIModel:           "glm-5.3-flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", devID, "+62 895-0000-3333")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	brandID := srv.ensureDefaultBrand(ctx)
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT (device_id) DO UPDATE SET brand_id=EXCLUDED.brand_id`, devID, brandID)

	custNoOrderJID := fmt.Sprintf("628511%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custWithOrderJID := fmt.Sprintf("628522%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custNoOrderID, convNoOrderID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custNoOrderJID, "Klien Lama Sesi Baru")
	if err != nil {
		t.Fatalf("seed custNoOrder: %v", err)
	}
	custWithOrderID, convWithOrderID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custWithOrderJID, "Klien Order Aktif")
	if err != nil {
		t.Fatalf("seed custWithOrder: %v", err)
	}
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id = ANY($1::uuid[])`, []uuid.UUID{convNoOrderID, convWithOrderID})

	activeOrdID := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, client_order_number, customer_id, title, status, payment_status,
			total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage)
		VALUES ($1,$2,$3,$4,1,$5,'Makalah Ekonomi','active','dp_paid',50000,0,50000,30,15000,15000,35000,'DIPROSES')
	`, activeOrdID, brandID, convWithOrderID, "ORD-UNK-"+uuid.NewString()[:5], custWithOrderID)
	if err != nil {
		t.Fatalf("seed active order: %v", err)
	}

	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM ai_escalations WHERE conversation_id = ANY($1::uuid[])`, []uuid.UUID{convNoOrderID, convWithOrderID})
		_, _ = pool.Exec(c, `DELETE FROM orders WHERE id = $1`, activeOrdID)
		_, _ = pool.Exec(c, `DELETE FROM customers WHERE id = ANY($1::uuid[])`, []uuid.UUID{custNoOrderID, custWithOrderID})
		_, _ = pool.Exec(c, `DELETE FROM brand_devices WHERE device_id = $1`, devID)
		for _, k := range snapKeys {
			if prev, ok := prevVals[k]; ok {
				_, _ = pool.Exec(c, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, prev)
			} else {
				_, _ = pool.Exec(c, `DELETE FROM app_settings WHERE key=$1`, k)
			}
		}
	})

	waitForOwnerCount := func(want int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			cnt := 0
			for _, m := range sent {
				if m.Phone == ownerJID {
					cnt++
				}
			}
			mu.Unlock()
			if cnt >= want {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %d owner WA escalations", want)
	}

	// 1. Verify Skill "Eskalasi Jawaban Tidak Diketahui" exists in ai_skills (migration 0015)
	var skillMode string
	var skillActive bool
	if err := pool.QueryRow(ctx, `
		SELECT activation_mode, is_active FROM ai_skills
		WHERE agent_id = $1 AND LOWER(name) = LOWER('Eskalasi Jawaban Tidak Diketahui')
		LIMIT 1
	`, defaultAIAgentID).Scan(&skillMode, &skillActive); err != nil || skillMode != "always" || !skillActive {
		t.Fatalf("expected active 'always' skill 'Eskalasi Jawaban Tidak Diketahui', got mode=%q active=%v err=%v", skillMode, skillActive, err)
	}

	// 2. 0-token fast-path: client with 0 orders asks progress -> holding reply + Owner WA + stays AUTO + 0 LLM calls
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convNoOrderID.String(),
		ConvID:           convNoOrderID,
		DeviceID:         devID,
		ChatJID:          custNoOrderJID,
		CombinedBody:     "Kak gimana progres makalah saya kemarin?",
		LastGatewayMsgID: "M-UNK-1",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "M-UNK-1", Body: "Kak gimana progres makalah saya kemarin?"}},
	})
	if err != nil {
		t.Fatalf("fast-path batch failed: %v", err)
	}
	waitForOwnerCount(1)

	mu.Lock()
	if llmCalls != 0 {
		t.Fatalf("expected 0 LLM calls on untracked progress fast-path, got %d", llmCalls)
	}
	var clientReplies, ownerAlerts []sentWA
	for _, m := range sent {
		if m.Phone == custNoOrderJID {
			clientReplies = append(clientReplies, m)
		} else if m.Phone == ownerJID {
			ownerAlerts = append(ownerAlerts, m)
		}
	}
	mu.Unlock()

	if len(clientReplies) != 1 || clientReplies[0].Message != "Baik, kami cek dulu ya Kak" {
		t.Fatalf("expected exact holding reply to client, got %+v", clientReplies)
	}
	if len(ownerAlerts) != 1 ||
		!strings.Contains(ownerAlerts[0].Message, "Klien Lama Sesi Baru") ||
		!strings.Contains(ownerAlerts[0].Message, "Kak gimana progres makalah saya kemarin?") ||
		!strings.Contains(ownerAlerts[0].Message, "https://yukajakin.web.id/inbox?jid=") {
		t.Fatalf("unexpected owner escalation WA text: %+v", ownerAlerts)
	}
	var modeAfter string
	_ = pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id=$1`, convNoOrderID).Scan(&modeAfter)
	if modeAfter != "auto" {
		t.Fatalf("chat ai_mode must remain 'auto' after escalation, got %q", modeAfter)
	}

	// 3. Existing client WITH active order asking progress -> still answered via normal status snapshot (no owner alert!)
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convWithOrderID.String(),
		ConvID:           convWithOrderID,
		DeviceID:         devID,
		ChatJID:          custWithOrderJID,
		CombinedBody:     "Kak tugas saya sudah selesai belum?",
		LastGatewayMsgID: "M-ACT-1",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "M-ACT-1", Body: "Kak tugas saya sudah selesai belum?"}},
	})
	if err != nil {
		t.Fatalf("active order status batch failed: %v", err)
	}
	mu.Lock()
	var activeClientReply string
	ownerCntAfterActive := 0
	for _, m := range sent {
		if m.Phone == custWithOrderJID {
			activeClientReply = m.Message
		}
		if m.Phone == ownerJID {
			ownerCntAfterActive++
		}
	}
	mu.Unlock()
	if activeClientReply == "" || activeClientReply == "Baik, kami cek dulu ya Kak" {
		t.Fatalf("client with active order must receive real status reply, got %q", activeClientReply)
	}
	if ownerCntAfterActive != 1 {
		t.Fatalf("active order status check must not trigger owner escalation, got %d", ownerCntAfterActive)
	}

	// 4. LLM unknown_info escalation + consecutive second unknown question (no cooldown!)
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convNoOrderID.String(),
		ConvID:           convNoOrderID,
		DeviceID:         devID,
		ChatJID:          custNoOrderJID,
		CombinedBody:     "Kak file email minggu lalu sudah masuk belum?",
		LastGatewayMsgID: "M-UNK-2",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "M-UNK-2", Body: "Kak file email minggu lalu sudah masuk belum?"}},
	})
	if err != nil {
		t.Fatalf("LLM unknown_info batch failed: %v", err)
	}
	waitForOwnerCount(2)

	mu.Lock()
	if llmCalls < 1 {
		t.Fatalf("expected LLM call for non-progress unknown question, got %d", llmCalls)
	}
	var lastClientMsg, lastOwnerMsg string
	for _, m := range sent {
		if m.Phone == custNoOrderJID {
			lastClientMsg = m.Message
		}
		if m.Phone == ownerJID {
			lastOwnerMsg = m.Message
		}
	}
	mu.Unlock()
	if lastClientMsg != "Baik, kami cek dulu ya Kak" {
		t.Fatalf("LLM verbose guess MUST be replaced with exact holding reply, got %q", lastClientMsg)
	}
	if !strings.Contains(lastOwnerMsg, "Kak file email minggu lalu sudah masuk belum?") {
		t.Fatalf("second consecutive unknown question MUST forward to owner without cooldown, got %q", lastOwnerMsg)
	}
}
