package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func TestEscalateLiveAIIssueToOwner_SupportsOwnerReplyRelay(t *testing.T) {
	cfg, err := config.Load("../../../.env.dev", "../../.env.dev", ".env.dev")
	if err != nil {
		t.Fatalf("config load: %v", err)
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Fatalf("pg connect: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Skipf("postgres unavailable: %v", err)
	}
	defer pool.Close()

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-fallback-relay",
			"model": "glm-5.3-flash",
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": `{"intent":"owner_escalation_reply","draft_reply":"Filenya terpisah ya Kak, nanti dapat 2 file: hasil cek plagiasi pakai Turnitin dan hasil cek AI pakai GPTZero 😊","needs_escalation":false}`,
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{"prompt_tokens": 40, "completion_tokens": 25},
		})
	}))
	defer mockLLM.Close()

	snapKeys := []string{"global_settings", "ai_mode", "ai_base_url", "ai_api_key", "ai_model", "ai_global_enabled"}
	prevVals := make(map[string][]byte)
	for _, k := range snapKeys {
		var v []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&v) == nil {
			prevVals[k] = v
		}
	}

	ownerPhone := "6281200007777"
	brandID := uuid.New()
	custID := uuid.New()
	convID := uuid.New()
	devID := "sim-fb-" + brandID.String()[:6]

	defer func() {
		_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE brand_id=$1 OR owner_phone=$2`, brandID, ownerPhone)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_escalations WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_runs WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id=$1`, brandID)
		for _, k := range snapKeys {
			if prev, ok := prevVals[k]; ok {
				_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2::jsonb,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, k, prev)
			} else {
				_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, k)
			}
		}
	}()

	upsert := func(k string, v any) {
		b, _ := json.Marshal(v)
		_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2::jsonb,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, b)
	}
	upsert("global_settings", map[string]any{
		"owner_wa_number":        ownerPhone,
		"escalation_max_retries": 0,
	})
	upsert("ai_mode", "live")
	upsert("ai_base_url", mockLLM.URL)
	upsert("ai_api_key", "sk-test-fb")
	upsert("ai_model", "glm-5.3-flash")
	upsert("ai_global_enabled", true)

	_, _ = pool.Exec(ctx, `INSERT INTO brands (id, slug, name, is_active) VALUES ($1,$2,'BrandFB',TRUE)`, brandID, "fb-"+brandID.String()[:8])
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name) VALUES ($1,$2,$3,$4,'Nita Test')`,
		custID, brandID, "6285511112782@s.whatsapp.net", "6285511112782")
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, customer_id, gateway_device_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`,
		convID, brandID, custID, devID)

	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gateway.NewSimulatorGateway(devID, "+628111"), ws.NewHub())

	// 1. Trigger live AI timeout escalation
	srv.escalateLiveAIIssueToOwner(
		ctx, brandID, convID, uuid.Nil, devID,
		"6285511112782@s.whatsapp.net", "Nita Test",
		"Kalo cek turnitin + ai itu nnti file nya jdi 1 atau terpisah kak hsl pengecekannya?",
		"glm-5.3-flash", "AI gagal menghasilkan balasan (kosong/timeout).",
	)

	// Verify real ai_escalations record exists with gateway_message_id & reason_category='fallback_owner'
	var escID uuid.UUID
	var escStatus, escCat, escGWID string
	if err := pool.QueryRow(ctx, `
		SELECT id, status, reason_category, gateway_message_id
		FROM ai_escalations WHERE conversation_id=$1 LIMIT 1
	`, convID).Scan(&escID, &escStatus, &escCat, &escGWID); err != nil {
		t.Fatalf("expected ai_escalations row created by escalateLiveAIIssueToOwner, err=%v", err)
	}
	if escStatus != "sent" || escCat != "fallback_owner" || escGWID == "" {
		t.Fatalf("unexpected escalation row: status=%s cat=%s gwid=%q", escStatus, escCat, escGWID)
	}

	// 2. Owner replies quoting that alert message
	handled, res, code := srv.tryHandleOwnerEscalationReply(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   devID,
		GatewayMessageID: "OWNER-REP-" + uuid.NewString()[:6],
		WAJID:            ownerPhone + "@s.whatsapp.net",
		Phone:            ownerPhone,
		Body:             "file ai dan turntin di pisah ,plagiasi pakai turntin cek ai pakai gptzero",
		QuotedGatewayID:  escGWID,
	})
	if !handled || code != http.StatusOK {
		t.Fatalf("expected owner reply relayed, handled=%v code=%d res=%+v", handled, code, res)
	}

	var resolvedStatus string
	_ = pool.QueryRow(ctx, `SELECT status FROM ai_escalations WHERE id=$1`, escID).Scan(&resolvedStatus)
	if resolvedStatus != "resolved" {
		t.Fatalf("expected escalation resolved after owner reply, got %s", resolvedStatus)
	}

	var outBody string
	if err := pool.QueryRow(ctx, `SELECT body FROM messages WHERE conversation_id=$1 AND direction='outbound' ORDER BY created_at DESC LIMIT 1`, convID).Scan(&outBody); err != nil {
		t.Fatalf("expected outbound message sent to client, err=%v", err)
	}
	if !strings.Contains(strings.ToLower(outBody), "gptzero") {
		t.Fatalf("expected polished reply mentioning gptzero, got %q", outBody)
	}
}
