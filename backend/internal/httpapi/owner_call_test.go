package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

func setupOwnerCallTestEnv(t *testing.T) (*Server, *pgxpool.Pool, uuid.UUID, uuid.UUID, uuid.UUID, string, func()) {
	t.Helper()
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

	var prevGlobal []byte
	hadGlobal := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGlobal) == nil

	ownerPhone := "6281200009999"
	gsBytes, _ := json.Marshal(map[string]any{
		"owner_wa_number":          ownerPhone,
		"default_dp_percent":       30,
		"default_working_hours":    "Sen-Sab 08:00-21:00 WIB",
		"escalation_max_retries":   1,
		"owner_call_enabled":       true,
		"owner_call_delay_minutes": 10,
		"owner_call_ring_seconds":  20,
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()
	`, gsBytes)

	brandID := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO brands (id, slug, name, tagline, color_token, is_default, is_active)
		VALUES ($1, $2, 'TestBrandCall', 'test', 'mint', FALSE, TRUE)
	`, brandID, "test-call-"+brandID.String()[:8])
	if err != nil {
		t.Fatalf("insert brand: %v", err)
	}

	custID := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO customers (id, brand_id, wa_jid, phone, name)
		VALUES ($1, $2, $3, $4, 'Klien Test Call')
	`, custID, brandID, "6289911112222@s.whatsapp.net", "6289911112222")
	if err != nil {
		t.Fatalf("insert customer: %v", err)
	}

	convID := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO conversations (id, brand_id, customer_id, gateway_device_id, ai_mode, chat_version)
		VALUES ($1, $2, $3, 'sim-call-dev', 'auto', 1)
	`, convID, brandID, custID)
	if err != nil {
		t.Fatalf("insert conv: %v", err)
	}

	authSvc := auth.NewService(pool, time.Hour, false)
	gw := gateway.NewSimulatorGateway("sim-call-dev", "+628111")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())
	srv.ownerCallHangupWait = 30 * time.Millisecond

	cleanup := func() {
		_, _ = pool.Exec(ctx, `DELETE FROM owner_call_reminders WHERE brand_id=$1 OR owner_phone=$2`, brandID, ownerPhone)
		_, _ = pool.Exec(ctx, `DELETE FROM revision_approval_requests WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_escalations WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE brand_id=$1)`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE brand_id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id=$1`, brandID)
		if hadGlobal {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, prevGlobal)
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='global_settings'`)
		}
		pool.Close()
	}
	return srv, pool, brandID, custID, convID, ownerPhone, cleanup
}

func TestOwnerCallWatchdog_CallsAfterTimeoutAndAutoHangsUp(t *testing.T) {
	srv, pool, brandID, custID, convID, ownerPhone, cleanup := setupOwnerCallTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	var mu sync.Mutex
	var startedCalls []string
	var hungupCalls []string
	srv.ownerCallStatusFn = func(_ context.Context, _ string) (gateway.CallStatusResponse, error) {
		return gateway.CallStatusResponse{VoIPReady: true, Active: false}, nil
	}
	srv.ownerCallStartFn = func(_ context.Context, _ string, target string, testTone bool) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if !testTone {
			t.Errorf("expected testTone=true")
		}
		startedCalls = append(startedCalls, target)
		return "CALL-BATCH-1", nil
	}
	srv.ownerCallHangupFn = func(_ context.Context, _ string, callID string) error {
		mu.Lock()
		defer mu.Unlock()
		hungupCalls = append(hungupCalls, callID)
		return nil
	}

	// Create order + invoice + pending dp_verification_requests
	orderID := uuid.New()
	invID := uuid.New()
	verID := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, customer_id, order_code, title, status, total_amount, dp_amount)
		VALUES ($1, $2, $3, $4, 'Makalah Test', 'active', 50000, 15000)
	`, orderID, brandID, custID, "ORD-"+orderID.String()[:6])
	if err != nil {
		t.Fatalf("insert order: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO invoices (id, order_id, invoice_code, invoice_type, amount, status)
		VALUES ($1, $2, $3, 'dp', 15000, 'pending')
	`, invID, orderID, "INV-"+invID.String()[:6])
	if err != nil {
		t.Fatalf("insert invoice: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO dp_verification_requests (id, brand_id, order_id, conversation_id, invoice_id, expected_amount, owner_phone_snapshot, status)
		VALUES ($1, $2, $3, $4, $5, 15000, $6, 'pending')
	`, verID, brandID, orderID, convID, invID, ownerPhone)
	if err != nil {
		t.Fatalf("insert dp_verification: %v", err)
	}

	// Also pending revision_approval_requests
	revID := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO revision_approval_requests (id, brand_id, order_id, conversation_id, revision_summary, owner_phone_snapshot, status)
		VALUES ($1, $2, $3, $4, 'Rapikan daftar pustaka', $5, 'pending')
	`, revID, brandID, orderID, convID, ownerPhone)
	if err != nil {
		t.Fatalf("insert revision_approval: %v", err)
	}

	srv.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType: "dp_verification", SourceID: &verID, BrandID: &brandID, ConversationID: &convID,
		OwnerPhone: ownerPhone, DeviceID: "sim-call-dev", NotifyGatewayMessageID: "GW-DP-1", Summary: "DP Rp15000",
	})
	srv.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType: "revision_approval", SourceID: &revID, BrandID: &brandID, ConversationID: &convID,
		OwnerPhone: ownerPhone, DeviceID: "sim-call-dev", NotifyGatewayMessageID: "GW-REV-1", Summary: "Revisi Makalah",
	})

	// Before due_at -> 0 calls
	if got := srv.processDueOwnerCallReminders(ctx); got != 0 {
		t.Fatalf("expected 0 calls before timeout, got %d", got)
	}

	// Backdate both reminders past 10 minutes
	_, err = pool.Exec(ctx, `UPDATE owner_call_reminders SET due_at = NOW() - INTERVAL '1 minute' WHERE owner_phone = $1`, ownerPhone)
	if err != nil {
		t.Fatalf("backdate reminders: %v", err)
	}

	if got := srv.processDueOwnerCallReminders(ctx); got != 1 {
		t.Fatalf("expected 1 batched call after timeout, got %d", got)
	}
	time.Sleep(120 * time.Millisecond)

	mu.Lock()
	if len(startedCalls) != 1 || startedCalls[0] != ownerPhone+"@s.whatsapp.net" {
		mu.Unlock()
		t.Fatalf("unexpected startedCalls: %v", startedCalls)
	}
	if len(hungupCalls) != 1 || hungupCalls[0] != "CALL-BATCH-1" {
		mu.Unlock()
		t.Fatalf("unexpected hungupCalls: %v", hungupCalls)
	}
	mu.Unlock()

	var calledCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM owner_call_reminders WHERE owner_phone=$1 AND status='called' AND call_id='CALL-BATCH-1'`, ownerPhone).Scan(&calledCount)
	if calledCount != 2 {
		t.Fatalf("expected both reminders marked called with CALL-BATCH-1, got %d", calledCount)
	}

	// Second tick must NOT call again
	if got := srv.processDueOwnerCallReminders(ctx); got != 0 {
		t.Fatalf("expected 0 additional calls on second tick, got %d", got)
	}
}

func TestOwnerCallWatchdog_SkipsWhenOwnerAnsweredBeforeTimeout(t *testing.T) {
	srv, pool, brandID, custID, convID, ownerPhone, cleanup := setupOwnerCallTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	calls := 0
	srv.ownerCallStartFn = func(_ context.Context, _, _ string, _ bool) (string, error) {
		calls++
		return "SHOULD-NOT-CALL", nil
	}

	orderID := uuid.New()
	invID := uuid.New()
	verID := uuid.New()
	escID := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO orders (id, brand_id, customer_id, order_code, title, status, total_amount, dp_amount) VALUES ($1,$2,$3,$4,'Test','active',30000,10000)`,
		orderID, brandID, custID, "ORD-"+orderID.String()[:6])
	if err != nil {
		t.Fatalf("insert order: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO invoices (id, order_id, invoice_code, invoice_type, amount, status) VALUES ($1,$2,$3,'dp',10000,'pending')`,
		invID, orderID, "INV-"+invID.String()[:6])
	if err != nil {
		t.Fatalf("insert invoice: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO dp_verification_requests (id, brand_id, order_id, conversation_id, invoice_id, expected_amount, owner_phone_snapshot, status) VALUES ($1,$2,$3,$4,$5,10000,$6,'pending')`,
		verID, brandID, orderID, convID, invID, ownerPhone)
	if err != nil {
		t.Fatalf("insert dp_verification: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO ai_escalations (id, brand_id, conversation_id, idempotency_key, summary, owner_phone_snapshot, status) VALUES ($1,$2,$3,$4,'Harga custom',$5,'sent')`,
		escID, brandID, convID, "esc-"+escID.String(), ownerPhone)
	if err != nil {
		t.Fatalf("insert ai_escalation: %v", err)
	}

	srv.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType: "dp_verification", SourceID: &verID, BrandID: &brandID, ConversationID: &convID,
		OwnerPhone: ownerPhone, Summary: "DP Rp10000",
	})
	srv.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType: "ai_escalation", SourceID: &escID, BrandID: &brandID, ConversationID: &convID,
		OwnerPhone: ownerPhone, Summary: "Harga custom",
	})

	// Simulate underlying records already resolved BEFORE watchdog tick
	_, _ = pool.Exec(ctx, `UPDATE dp_verification_requests SET status='verified', verified_at=NOW() WHERE id=$1`, verID)
	_, _ = pool.Exec(ctx, `UPDATE ai_escalations SET status='resolved', resolved_at=NOW() WHERE id=$1`, escID)
	_, _ = pool.Exec(ctx, `UPDATE owner_call_reminders SET due_at = NOW() - INTERVAL '2 minutes' WHERE owner_phone=$1`, ownerPhone)

	if got := srv.processDueOwnerCallReminders(ctx); got != 0 || calls != 0 {
		t.Fatalf("expected 0 calls when answered, got got=%d calls=%d", got, calls)
	}
	var ansCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM owner_call_reminders WHERE owner_phone=$1 AND status='answered'`, ownerPhone).Scan(&ansCount)
	if ansCount != 2 {
		t.Fatalf("expected 2 reminders marked answered, got %d", ansCount)
	}
}

func TestOwnerCallWatchdog_SkipsHoldAlertWhenManualReplySent(t *testing.T) {
	srv, pool, brandID, _, convID, ownerPhone, cleanup := setupOwnerCallTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	calls := 0
	srv.ownerCallStartFn = func(_ context.Context, _, _ string, _ bool) (string, error) {
		calls++
		return "NO-CALL", nil
	}

	srv.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType: "ai_hold_alert", BrandID: &brandID, ConversationID: &convID,
		OwnerPhone: ownerPhone, Summary: "AI tahan balasan",
	})
	// Simulate manual reply sent AFTER alert
	_, err := pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, body, created_at)
		VALUES ($1, $2, 'sim-call-dev', $3, 'outbound', 'owner_ui', 'Halo kak saya bantu ya', NOW() + INTERVAL '5 seconds')
	`, uuid.New(), convID, "MAN-"+uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("insert manual message: %v", err)
	}
	_, _ = pool.Exec(ctx, `UPDATE owner_call_reminders SET due_at = NOW() - INTERVAL '1 minute' WHERE owner_phone=$1`, ownerPhone)

	if got := srv.processDueOwnerCallReminders(ctx); got != 0 || calls != 0 {
		t.Fatalf("expected 0 calls after manual reply, got got=%d calls=%d", got, calls)
	}
	var st string
	_ = pool.QueryRow(ctx, `SELECT status FROM owner_call_reminders WHERE owner_phone=$1 LIMIT 1`, ownerPhone).Scan(&st)
	if st != "answered" {
		t.Fatalf("expected status=answered, got %q", st)
	}
}

func TestOwnerCallWatchdog_RespectsDisabledToggle(t *testing.T) {
	srv, pool, brandID, _, convID, ownerPhone, cleanup := setupOwnerCallTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	srv.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
		SourceType: "ai_hold_alert", BrandID: &brandID, ConversationID: &convID,
		OwnerPhone: ownerPhone, Summary: "AI tahan balasan",
	})
	offBytes, _ := json.Marshal(map[string]any{
		"owner_wa_number":          ownerPhone,
		"owner_call_enabled":       false,
		"owner_call_delay_minutes": 10,
		"owner_call_ring_seconds":  20,
	})
	_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='global_settings'`, offBytes)
	_, _ = pool.Exec(ctx, `UPDATE owner_call_reminders SET due_at = NOW() - INTERVAL '1 minute' WHERE owner_phone=$1`, ownerPhone)

	calls := 0
	srv.ownerCallStartFn = func(_ context.Context, _, _ string, _ bool) (string, error) {
		calls++
		return "NO-CALL", nil
	}
	if got := srv.processDueOwnerCallReminders(ctx); got != 0 || calls != 0 {
		t.Fatalf("expected 0 calls when disabled, got got=%d calls=%d", got, calls)
	}
	var st string
	_ = pool.QueryRow(ctx, `SELECT status FROM owner_call_reminders WHERE owner_phone=$1 LIMIT 1`, ownerPhone).Scan(&st)
	if st != "cancelled" {
		t.Fatalf("expected status=cancelled, got %q", st)
	}
}

func TestOwnerCallGlobalSettingsAndTestEndpoint(t *testing.T) {
	srv, pool, _, _, _, ownerPhone, cleanup := setupOwnerCallTestEnv(t)
	defer cleanup()
	ctx := context.Background()

	ownerUserID := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO users (id, email, full_name, password_hash, role, is_active)
		VALUES ($1, $2, 'Owner Test', 'x', 'owner', TRUE)
	`, ownerUserID, "owner-call-"+ownerUserID.String()[:8]+"@test.local")
	if err != nil {
		t.Fatalf("insert user: %v", err)
	}
	defer func() { _, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, ownerUserID) }()

	// Persist custom settings via PUT /api/v1/settings/global
	body, _ := json.Marshal(map[string]any{
		"owner_wa_number":          ownerPhone,
		"default_dp_percent":       30,
		"default_working_hours":    "Sen-Sab 08:00-21:00 WIB",
		"escalation_max_retries":   1,
		"owner_call_enabled":       true,
		"owner_call_delay_minutes": 15,
		"owner_call_ring_seconds":  30,
	})
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings/global", bytes.NewReader(body))
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: ownerUserID, Role: "owner"}))
	rec := httptest.NewRecorder()
	srv.handleUpdateGlobalSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT settings/global status=%d body=%s", rec.Code, rec.Body.String())
	}
	loaded := srv.loadGlobalSettings(ctx)
	if !loaded.isOwnerCallEnabled() || loaded.OwnerCallDelayMinutes != 15 || loaded.OwnerCallRingSeconds != 30 {
		t.Fatalf("unexpected loaded settings: %+v", loaded)
	}

	var mu sync.Mutex
	var started, hungup string
	srv.ownerCallStartFn = func(_ context.Context, _ string, target string, _ bool) (string, error) {
		mu.Lock()
		started = target
		mu.Unlock()
		return "TEST-CALL-99", nil
	}
	srv.ownerCallHangupFn = func(_ context.Context, _ string, callID string) error {
		mu.Lock()
		hungup = callID
		mu.Unlock()
		return nil
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/settings/owner-call/test", nil)
	req2 = req2.WithContext(auth.WithPrincipal(req2.Context(), &auth.Principal{UserID: ownerUserID, Role: "owner"}))
	rec2 := httptest.NewRecorder()
	srv.handleTestOwnerCall(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("POST owner-call/test status=%d body=%s", rec2.Code, rec2.Body.String())
	}
	time.Sleep(120 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if started != ownerPhone+"@s.whatsapp.net" || hungup != "TEST-CALL-99" {
		t.Fatalf("unexpected test call lifecycle started=%q hungup=%q", started, hungup)
	}
}
