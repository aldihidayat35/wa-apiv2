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

func TestCancelOrderSendsWhatsAppNoticeAndRBAC(t *testing.T) {
	type sentMsg struct {
		Phone   string `json:"phone"`
		Message string `json:"message"`
	}
	var mu sync.Mutex
	var sent []sentMsg

	devID := "test-cancel-dev-" + uuid.NewString()[:6]
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/send/message" {
			var m sentMsg
			_ = json.NewDecoder(r.Body).Decode(&m)
			mu.Lock()
			sent = append(sent, m)
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("CANCEL-GW-%d", idx)},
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

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(func() { pool.Close() })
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
		GowaDeviceID:      devID,
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", devID, "+62 895-0000-2222")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	brandID := srv.ensureDefaultBrand(ctx)
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1, $2) ON CONFLICT (device_id) DO UPDATE SET brand_id = EXCLUDED.brand_id`, devID, brandID)

	custJID := fmt.Sprintf("628777%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custID, convID, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custJID, "Klien Batal")
	if err != nil {
		t.Fatalf("seed customer: %v", err)
	}

	ord1ID := uuid.New()
	ord1Code := "ORD-TEST-CANCEL-1-" + uuid.NewString()[:5]
	ord2ID := uuid.New()
	ord2Code := "ORD-TEST-CANCEL-2-" + uuid.NewString()[:5]
	ord3ID := uuid.New()
	ord3Code := "ORD-TEST-CANCEL-3-" + uuid.NewString()[:5]
	invID := uuid.New()
	schedID := uuid.New()

	csWorkerEmail := "csw-" + uuid.NewString()[:6] + "@ping.local"
	nonCSWorkerEmail := "nocsw-" + uuid.NewString()[:6] + "@ping.local"
	csWorkerID := uuid.New()
	nonCSWorkerID := uuid.New()
	pwHash, _ := auth.HashPassword(seed.DevPassword)

	t.Cleanup(func() {
		c := context.Background()
		_, _ = pool.Exec(c, `DELETE FROM schedules WHERE id = $1`, schedID)
		_, _ = pool.Exec(c, `DELETE FROM invoices WHERE id = $1`, invID)
		_, _ = pool.Exec(c, `DELETE FROM order_change_history WHERE order_id = ANY($1::uuid[])`, []uuid.UUID{ord1ID, ord2ID, ord3ID})
		_, _ = pool.Exec(c, `DELETE FROM orders WHERE id = ANY($1::uuid[])`, []uuid.UUID{ord1ID, ord2ID, ord3ID})
		_, _ = pool.Exec(c, `DELETE FROM customers WHERE id = $1`, custID)
		_, _ = pool.Exec(c, `DELETE FROM audit_events WHERE actor_id = ANY($1::uuid[])`, []uuid.UUID{csWorkerID, nonCSWorkerID})
		_, _ = pool.Exec(c, `DELETE FROM users WHERE id = ANY($1::uuid[])`, []uuid.UUID{csWorkerID, nonCSWorkerID})
		_, _ = pool.Exec(c, `DELETE FROM brand_devices WHERE device_id = $1`, devID)
	})

	insertOrder := func(oid uuid.UUID, code, title string, clientNum int) {
		t.Helper()
		_, err := pool.Exec(ctx, `
			INSERT INTO orders (id, brand_id, conversation_id, order_code, client_order_number, customer_id, title, topic, status, payment_status,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'awaiting_initial_payment','unpaid',
				50000,0,50000,30,15000,0,50000,'MENUNGGU_BAYAR_DP')
		`, oid, brandID, convID, code, clientNum, custID, title, title)
		if err != nil {
			t.Fatalf("insert order %s: %v", code, err)
		}
	}
	insertOrder(ord1ID, ord1Code, "Makalah Filsafat", 1)
	insertOrder(ord2ID, ord2Code, "PPT Ekonomi", 2)
	insertOrder(ord3ID, ord3Code, "Artikel Hukum", 3)

	_, err = pool.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,'dp',15000,'IDR','pending','simulator','',NOW()+interval '1 day')
	`, invID, brandID, ord1ID, "INV-CAN-"+uuid.NewString()[:5])
	if err != nil {
		t.Fatalf("insert invoice: %v", err)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO schedules (id, customer_id, order_id, schedule_type, run_at, status)
		VALUES ($1,$2,$3,'payment_reminder',NOW()+interval '2 hours','scheduled')
	`, schedID, custID, ord1ID)
	if err != nil {
		t.Fatalf("insert schedule: %v", err)
	}

	_, err = pool.Exec(ctx, `INSERT INTO users (id, email, full_name, role, password_hash, is_active) VALUES ($1,$2,'CS Worker','worker',$3,TRUE)`, csWorkerID, csWorkerEmail, pwHash)
	if err != nil {
		t.Fatalf("insert cs worker: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO users (id, email, full_name, role, password_hash, is_active) VALUES ($1,$2,'Non-CS Worker','worker',$3,TRUE)`, nonCSWorkerID, nonCSWorkerEmail, pwHash)
	if err != nil {
		t.Fatalf("insert non-cs worker: %v", err)
	}
	_, _ = pool.Exec(ctx, `INSERT INTO user_brand_assignments (user_id, brand_id, can_cs) VALUES ($1,$2,TRUE)`, csWorkerID, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO user_brand_assignments (user_id, brand_id, can_cs) VALUES ($1,$2,FALSE)`, nonCSWorkerID, brandID)

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)
	csCookie := loginAs(t, ts, csWorkerEmail, seed.DevPassword)
	nonCSCookie := loginAs(t, ts, nonCSWorkerEmail, seed.DevPassword)

	// 1. Owner cancels ord1 (notify_customer omitted -> defaults to true)
	resp1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ord1ID.String()+"/cancel", ownerCookie, map[string]any{
		"reason":    "Atas permintaan klien",
		"device_id": devID,
	})
	var body1 struct {
		Status           string `json:"status"`
		Notified         bool   `json:"notified"`
		GatewayMessageID string `json:"gateway_message_id"`
	}
	_ = json.NewDecoder(resp1.Body).Decode(&body1)
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK || body1.Status != "cancelled" || !body1.Notified || body1.GatewayMessageID == "" {
		t.Fatalf("unexpected cancel response: %d %+v", resp1.StatusCode, body1)
	}

	mu.Lock()
	if len(sent) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 WA message sent, got %d", len(sent))
	}
	msg1 := sent[0]
	mu.Unlock()
	if msg1.Phone != custJID {
		t.Fatalf("expected WA phone %s, got %s", custJID, msg1.Phone)
	}
	if !strings.Contains(strings.ToLower(msg1.Message), "dibatalkan") ||
		!strings.Contains(msg1.Message, "Orderan 01") ||
		!strings.Contains(msg1.Message, "Atas permintaan klien") {
		t.Fatalf("unexpected cancel WA text: %q", msg1.Message)
	}
	if strings.Contains(msg1.Message, ord1Code) {
		t.Fatalf("internal order code leaked into client WA message: %q", msg1.Message)
	}

	var ordSt, invSt, schedSt string
	_ = pool.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1`, ord1ID).Scan(&ordSt)
	_ = pool.QueryRow(ctx, `SELECT status FROM invoices WHERE id=$1`, invID).Scan(&invSt)
	_ = pool.QueryRow(ctx, `SELECT status FROM schedules WHERE id=$1`, schedID).Scan(&schedSt)
	if ordSt != "cancelled" || invSt != "cancelled" || schedSt != "cancelled" {
		t.Fatalf("expected order/invoice/schedule cancelled, got order=%s inv=%s sched=%s", ordSt, invSt, schedSt)
	}
	var histCount, outMsgCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM order_change_history WHERE order_id=$1 AND action_type='cancel'`, ord1ID).Scan(&histCount)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM messages WHERE conversation_id=$1 AND gateway_message_id=$2 AND origin='owner_ui'`, convID, body1.GatewayMessageID).Scan(&outMsgCount)
	if histCount != 1 || outMsgCount != 1 {
		t.Fatalf("expected history=1 and outbound msg=1, got hist=%d msg=%d", histCount, outMsgCount)
	}

	// 2. Cancelling already-cancelled order returns 409
	dupResp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ord1ID.String()+"/cancel", ownerCookie, map[string]any{"reason": "ulang"})
	dupResp.Body.Close()
	if dupResp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for already cancelled order, got %d", dupResp.StatusCode)
	}

	// 3. Non-CS worker gets 403; CS-authorized worker can cancel ord2
	forbResp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ord2ID.String()+"/cancel", nonCSCookie, map[string]any{"reason": "uji"})
	forbResp.Body.Close()
	if forbResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-CS worker, got %d", forbResp.StatusCode)
	}
	csResp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ord2ID.String()+"/cancel", csCookie, map[string]any{
		"reason":    "Dibatalkan oleh CS",
		"device_id": devID,
	})
	var csBody struct {
		Status   string `json:"status"`
		Notified bool   `json:"notified"`
	}
	_ = json.NewDecoder(csResp.Body).Decode(&csBody)
	csResp.Body.Close()
	if csResp.StatusCode != http.StatusOK || csBody.Status != "cancelled" || !csBody.Notified {
		t.Fatalf("expected CS worker cancel 200 notified=true, got %d %+v", csResp.StatusCode, csBody)
	}

	// 4. Cancel ord3 with notify_customer=false sends NO WA message
	mu.Lock()
	sentBefore := len(sent)
	mu.Unlock()
	noNotifyResp := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ord3ID.String()+"/cancel", ownerCookie, map[string]any{
		"reason":          "Internal cleanup",
		"notify_customer": false,
	})
	var noNotifyBody struct {
		Status   string `json:"status"`
		Notified bool   `json:"notified"`
	}
	_ = json.NewDecoder(noNotifyResp.Body).Decode(&noNotifyBody)
	noNotifyResp.Body.Close()
	if noNotifyResp.StatusCode != http.StatusOK || noNotifyBody.Status != "cancelled" || noNotifyBody.Notified {
		t.Fatalf("expected notify_customer=false to return notified=false, got %d %+v", noNotifyResp.StatusCode, noNotifyBody)
	}
	mu.Lock()
	sentAfter := len(sent)
	mu.Unlock()
	if sentAfter != sentBefore {
		t.Fatalf("expected no WA message sent when notify_customer=false, got %d extra", sentAfter-sentBefore)
	}
}
