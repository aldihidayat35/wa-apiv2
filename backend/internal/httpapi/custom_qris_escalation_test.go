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

func TestParseCustomPriceAndDP(t *testing.T) {
	cases := []struct {
		name      string
		inputs    []string
		wantTotal int64
		wantDP    int64
		wantOK    bool
	}{
		{
			name:      "owner shorthand 100k dp 10k",
			inputs:    []string{"biaya nya 100k boleh dp 10k dulu sisa nya nanti waktu sudah selesai"},
			wantTotal: 100000,
			wantDP:    10000,
			wantOK:    true,
		},
		{
			name:      "polished rupiah format",
			inputs:    []string{"Untuk tugas UAS-nya biayanya Rp100.000 ya, Kak 😊 Boleh DP Rp10.000 dulu, sisanya baru dilunasi setelah tugasnya selesai."},
			wantTotal: 100000,
			wantDP:    10000,
			wantOK:    true,
		},
		{
			name:      "rb total with dp percent",
			inputs:    []string{"biaya 150rb, dp 30% dulu ya"},
			wantTotal: 150000,
			wantDP:    45000,
			wantOK:    true,
		},
		{
			name:      "full payment shorthand",
			inputs:    []string{"lunas 80k ya kak"},
			wantTotal: 80000,
			wantDP:    80000,
			wantOK:    true,
		},
		{
			name:   "no pricing mentioned",
			inputs: []string{"besok pagi insyaallah sudah selesai"},
			wantOK: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tot, dp, ok := parseCustomPriceAndDP(tc.inputs...)
			if ok != tc.wantOK || tot != tc.wantTotal || dp != tc.wantDP {
				t.Fatalf("got (total=%d, dp=%d, ok=%v), want (total=%d, dp=%d, ok=%v)", tot, dp, ok, tc.wantTotal, tc.wantDP, tc.wantOK)
			}
		})
	}

	if isDPApprovalAnswer("Baik kak terimakasih") || isDPApprovalAnswer("Oke makasih kak") {
		t.Fatalf("thank-you messages must NEVER be classified as DP approval")
	}
	if isOutboundDPOfferMessage("Terima kasih, Kak 😊 Pembayaran DP Rp10.000-nya kami cek dulu ya") {
		t.Fatalf("payment-check notice must NEVER be treated as a DP offer")
	}
	if isOutboundDPOfferMessage("Ini QRIS untuk DP Rp10.000, Kak.") {
		t.Fatalf("QRIS image caption must NEVER be treated as a DP offer")
	}
	if !isOutboundDPOfferMessage("Untuk tugas UAS-nya biayanya Rp100.000 ya, Kak. Boleh DP Rp10.000 dulu.") {
		t.Fatalf("actual custom price/DP offer must return true")
	}
}

func TestCustomOrderPricingAndQRISFlow(t *testing.T) {
	type sentMsg struct {
		Kind    string
		Phone   string
		Message string
		Caption string
		ReplyID string
	}
	var mu sync.Mutex
	var sent []sentMsg

	devID := "dev-cq-" + uuid.NewString()[:6]
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost && r.URL.Path == "/send/message" {
			var body struct {
				Phone          string `json:"phone"`
				Message        string `json:"message"`
				ReplyMessageID string `json:"reply_message_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sent = append(sent, sentMsg{Kind: "text", Phone: body.Phone, Message: body.Message, ReplyID: body.ReplyMessageID})
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("CQ-TXT-%d", idx)},
			})
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/send/image" {
			_ = r.ParseMultipartForm(10 << 20)
			mu.Lock()
			sent = append(sent, sentMsg{Kind: "image", Phone: r.FormValue("phone"), Caption: r.FormValue("caption")})
			idx := len(sent)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":    "SUCCESS",
				"results": map[string]any{"message_id": fmt.Sprintf("CQ-IMG-%d", idx)},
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

	mockLLM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		content := `{"intent":"owner_escalation_reply","candidate_order_codes":[],"missing_info":[],"draft_reply":"Untuk tugas UAS-nya biayanya Rp100.000 ya, Kak 😊 Boleh DP Rp10.000 dulu, sisanya baru dilunasi setelah tugasnya selesai.","needs_owner_price":false,"clarification_needed":false,"needs_escalation":false}`
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "chatcmpl-cq-test",
			"model": "glm-5.3-flash",
			"choices": []map[string]any{
				{"index": 0, "message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"},
			},
			"usage": map[string]any{"prompt_tokens": 60, "completion_tokens": 35},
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

	snapKeys := []string{"global_settings", "ai_mode", "ai_base_url", "ai_api_key", "ai_model", "ai_global_enabled"}
	prevVals := make(map[string][]byte)
	hadKey := make(map[string]bool)
	for _, k := range snapKeys {
		var v []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&v) == nil {
			prevVals[k] = v
			hadKey[k] = true
		}
	}
	ownerPhone := "6281277776666"
	ownerJID := ownerPhone + "@s.whatsapp.net"
	upsertSet := func(k string, v any) {
		b, _ := json.Marshal(v)
		_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, b)
	}
	upsertSet("global_settings", map[string]any{
		"owner_wa_number":        ownerPhone,
		"default_dp_percent":     25,
		"escalation_max_retries": 0,
	})
	upsertSet("ai_mode", "live")
	upsertSet("ai_base_url", mockLLM.URL)
	upsertSet("ai_api_key", "sk-test-cq")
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
		SimulationMode:    false,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      devID,
		AIMode:            "live",
		AIBaseURL:         mockLLM.URL,
		AIAPIKey:          "sk-test-cq",
		AIModel:           "glm-5.3-flash",
		AIGlobalEnabled:   true,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", devID, "+62 895-0000-5555")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	brandID := srv.ensureDefaultBrand(ctx)
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT (device_id) DO UPDATE SET brand_id=EXCLUDED.brand_id`, devID, brandID)

	// Ensure brand has a valid static QRIS config in app_settings for generateDynamicQRISCard.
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

	var convIDs []uuid.UUID
	var custIDs []uuid.UUID
	t.Cleanup(func() {
		c := context.Background()
		if hadQRIS {
			_, _ = pool.Exec(c, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, qKey, prevQRIS)
		} else {
			_, _ = pool.Exec(c, `DELETE FROM app_settings WHERE key=$1`, qKey)
		}
		if len(convIDs) > 0 {
			_, _ = pool.Exec(c, `DELETE FROM ai_escalations WHERE conversation_id = ANY($1::uuid[])`, convIDs)
			_, _ = pool.Exec(c, `DELETE FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id = ANY($1::uuid[]))`, convIDs)
			_, _ = pool.Exec(c, `DELETE FROM orders WHERE conversation_id = ANY($1::uuid[])`, convIDs)
			_, _ = pool.Exec(c, `DELETE FROM ai_runs WHERE conversation_id = ANY($1::uuid[])`, convIDs)
			_, _ = pool.Exec(c, `DELETE FROM messages WHERE conversation_id = ANY($1::uuid[])`, convIDs)
			_, _ = pool.Exec(c, `DELETE FROM agent_inbound_events WHERE gateway_account=$1`, devID)
			_, _ = pool.Exec(c, `DELETE FROM conversations WHERE id = ANY($1::uuid[])`, convIDs)
		}
		if len(custIDs) > 0 {
			_, _ = pool.Exec(c, `DELETE FROM customers WHERE id = ANY($1::uuid[])`, custIDs)
		}
		_, _ = pool.Exec(c, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
		for _, k := range snapKeys {
			if hadKey[k] {
				_, _ = pool.Exec(c, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, k, prevVals[k])
			} else {
				_, _ = pool.Exec(c, `DELETE FROM app_settings WHERE key=$1`, k)
			}
		}
	})

	// --- Case A: Owner non-quoted reply sets custom price/DP -> client asks "boleh kak,kirim ke mana kak" -> real Dynamic QRIS PNG sent ---
	custJIDA := fmt.Sprintf("628533%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custIDA, convIDA, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custJIDA, "Klien Custom A")
	if err != nil {
		t.Fatalf("seed client A: %v", err)
	}
	convIDs = append(convIDs, convIDA)
	custIDs = append(custIDs, custIDA)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id=$1`, convIDA)

	escID := uuid.New()
	_, err = pool.Exec(ctx, `
		INSERT INTO ai_escalations (id, brand_id, conversation_id, idempotency_key, reason_category, summary, question, owner_phone_snapshot, status, gateway_message_id)
		VALUES ($1,$2,$3,$4,'unknown_info','Perlu harga tugas custom','Pembayaran tugas UAS 4 soal esai',$5,'sent','ESC-CQ-1')
	`, escID, brandID, convIDA, "esc-cq-"+escID.String(), ownerPhone)
	if err != nil {
		t.Fatalf("seed escalation: %v", err)
	}

	// Owner sends plain non-quoted reply while only 1 client escalation is open.
	ownerRes, ownerCode, oerr := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType:        "message",
		GatewayAccount:   devID,
		GatewayMessageID: "OWN-CQ-1",
		WAJID:            ownerJID,
		Phone:            ownerPhone,
		FromMe:           false,
		ContentType:      "text",
		Body:             "biaya nya 100k boleh dp 10k dulu sisa nya nanti waktu sudah selesai",
	})
	if oerr != nil || ownerCode != http.StatusOK || ownerRes["status"] != "owner_escalation_replied" {
		t.Fatalf("expected non-quoted owner reply handled, got code=%d res=%v err=%v", ownerCode, ownerRes, oerr)
	}

	var stagedStage string
	var stagedNet, stagedDP int64
	if err := pool.QueryRow(ctx, `
		SELECT agent_stage, net_amount, dp_offered_amount
		FROM orders WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1
	`, convIDA).Scan(&stagedStage, &stagedNet, &stagedDP); err != nil {
		t.Fatalf("expected custom order staged, got err=%v", err)
	}
	if stagedStage != StageMenungguBayarDP || stagedNet != 100000 || stagedDP != 10000 {
		t.Fatalf("unexpected staged custom order: stage=%s net=%d dp=%d", stagedStage, stagedNet, stagedDP)
	}

	// Owner reply already emitted 1 Dynamic QRIS PNG bubble immediately!
	mu.Lock()
	var initialImgCount int
	var initialImgCaption string
	for _, m := range sent {
		if m.Kind == "image" && m.Phone == custJIDA {
			initialImgCount++
			initialImgCaption = m.Caption
		}
	}
	sent = nil
	mu.Unlock()
	if initialImgCount != 1 || !strings.Contains(initialImgCaption, "10.000") && !strings.Contains(strings.ToLower(initialImgCaption), "dp") {
		t.Fatalf("expected 1 Dynamic QRIS PNG emitted directly with Owner pricing reply, got count=%d caption=%q", initialImgCount, initialImgCaption)
	}

	// Routine follow-up after QRIS already sent MUST NOT emit a duplicate QRIS.
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convIDA.String(),
		ConvID:           convIDA,
		DeviceID:         devID,
		ChatJID:          custJIDA,
		CombinedBody:     "boleh kak,kirim ke mana kak",
		LastGatewayMsgID: "CLI-CQ-PAY-1",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "CLI-CQ-PAY-1", Body: "boleh kak,kirim ke mana kak"}},
	})
	if err != nil {
		t.Fatalf("client follow-up batch failed: %v", err)
	}

	mu.Lock()
	var dupImgCount int
	for _, m := range sent {
		if m.Kind == "image" && m.Phone == custJIDA {
			dupImgCount++
		}
	}
	sent = nil
	mu.Unlock()
	if dupImgCount != 0 {
		t.Fatalf("expected NO duplicate QRIS on routine follow-up after 1-bubble send, got %d", dupImgCount)
	}

	// Explicit resend request MUST re-emit QRIS PNG once!
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convIDA.String(),
		ConvID:           convIDA,
		DeviceID:         devID,
		ChatJID:          custJIDA,
		CombinedBody:     "kirim ulang qris nya kak",
		LastGatewayMsgID: "CLI-CQ-RESEND-1",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "CLI-CQ-RESEND-1", Body: "kirim ulang qris nya kak"}},
	})
	if err != nil {
		t.Fatalf("client resend batch failed: %v", err)
	}

	mu.Lock()
	var imgCount int
	var imgCaption string
	for _, m := range sent {
		if m.Kind == "image" && m.Phone == custJIDA {
			imgCount++
			imgCaption = m.Caption
		}
	}
	mu.Unlock()
	if imgCount != 1 || !strings.Contains(imgCaption, "Rp10.000") {
		t.Fatalf("expected 1 Dynamic QRIS PNG image for Rp10.000 sent to client, got count=%d caption=%q all=%+v", imgCount, imgCaption, sent)
	}
	var invAmt int64
	if err := pool.QueryRow(ctx, `SELECT amount FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1) AND invoice_type='dp' LIMIT 1`, convIDA).Scan(&invAmt); err != nil || invAmt != 10000 {
		t.Fatalf("expected DP invoice of 10000, got amt=%d err=%v", invAmt, err)
	}
	var nextStage string
	_ = pool.QueryRow(ctx, `SELECT agent_stage FROM orders WHERE conversation_id=$1 ORDER BY created_at DESC LIMIT 1`, convIDA).Scan(&nextStage)
	if nextStage != StageMenungguBayarDP {
		t.Fatalf("expected order stage MENUNGGU_BAYAR_DP, got %q", nextStage)
	}

	// --- Case B: Fallback when outbound quote exists in messages (no order row yet) + client says "kirim qris nya kak?" ---
	custJIDB := fmt.Sprintf("628544%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custIDB, convIDB, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custJIDB, "Klien Custom B")
	if err != nil {
		t.Fatalf("seed client B: %v", err)
	}
	convIDs = append(convIDs, convIDB)
	custIDs = append(custIDs, custIDB)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id=$1`, convIDB)
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
		VALUES ($1,$2,$3,'OUT-QUOTE-B','outbound','ai','text','Untuk tugas UAS-nya biayanya Rp100.000 ya, Kak. Boleh DP Rp10.000 dulu.','sent',NOW())
	`, uuid.New(), convIDB, devID)

	mu.Lock()
	sent = nil
	mu.Unlock()
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convIDB.String(),
		ConvID:           convIDB,
		DeviceID:         devID,
		ChatJID:          custJIDB,
		CombinedBody:     "kirim qris nya kak?",
		LastGatewayMsgID: "CLI-CQB-1",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "CLI-CQB-1", Body: "kirim qris nya kak?"}},
	})
	if err != nil {
		t.Fatalf("fallback history-quote QRIS batch failed: %v", err)
	}
	mu.Lock()
	imgCount = 0
	for _, m := range sent {
		if m.Kind == "image" && m.Phone == custJIDB {
			imgCount++
		}
	}
	mu.Unlock()
	if imgCount != 1 {
		t.Fatalf("expected 1 Dynamic QRIS PNG image from fallback history quote, got %d (%+v)", imgCount, sent)
	}

	// --- Case C: Regression (21:51-21:52 live incident): "Baik kak terimakasih" after DP confirmed MUST NOT send duplicate QRIS ---
	custJIDC := fmt.Sprintf("628555%d@s.whatsapp.net", time.Now().UnixNano()%100000000)
	custIDC, convIDC, _, err := srv.ensureCustomerForJIDWithDevice(ctx, devID, custJIDC, "Klien Custom C")
	if err != nil {
		t.Fatalf("seed client C: %v", err)
	}
	convIDs = append(convIDs, convIDC)
	custIDs = append(custIDs, custIDC)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET ai_mode='auto' WHERE id=$1`, convIDC)
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, client_order_number, customer_id, title, status, payment_status,
			total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, dp_qris_sent_at)
		VALUES ($1,$2,$3,$4,1,$5,'Tugas UAS','active','dp_paid',100000,0,100000,10,10000,10000,90000,'DIPROSES',NOW() - interval '1 minute')
	`, uuid.New(), brandID, convIDC, "ORD-CQC-"+uuid.NewString()[:4], custIDC)
	now := time.Now().UTC()
	for i, m := range []struct {
		ct, body string
	}{
		{"image", "Ini QRIS untuk DP Rp10.000, Kak. Kalau sudah bayar, kabari kami, ya."},
		{"text", "Terima kasih, Kak 😊 Pembayaran DP Rp10.000-nya kami cek dulu ya, begitu terkonfirmasi langsung kami kabari, Kak."},
		{"text", "Oke, Kak. Pembayaran DP-nya sudah berhasil. Pesanannya kami proses, ya."},
	} {
		_, _ = pool.Exec(ctx, `
			INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
			VALUES ($1,$2,$3,$4,'outbound','ai',$5,$6,'sent',$7)
		`, uuid.New(), convIDC, devID, fmt.Sprintf("OUT-C-%d", i), m.ct, m.body, now.Add(time.Duration(i-5)*time.Second))
	}

	mu.Lock()
	sent = nil
	mu.Unlock()
	err = srv.processDebouncedInboundBatch(ctx, debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        devID + ":" + convIDC.String(),
		ConvID:           convIDC,
		DeviceID:         devID,
		ChatJID:          custJIDC,
		CombinedBody:     "Baik kak terimakasih",
		LastGatewayMsgID: "CLI-CQC-THX",
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: "CLI-CQC-THX", Body: "Baik kak terimakasih"}},
	})
	if err != nil {
		t.Fatalf("thank-you batch failed: %v", err)
	}
	mu.Lock()
	var cImgCnt int
	var cTxt string
	for _, m := range sent {
		if m.Phone == custJIDC {
			if m.Kind == "image" {
				cImgCnt++
			} else {
				cTxt = m.Message
			}
		}
	}
	mu.Unlock()
	if cImgCnt != 0 {
		t.Fatalf("thank-you after DP confirmed MUST send 0 QRIS images, got %d (%+v)", cImgCnt, sent)
	}
	if !strings.Contains(strings.ToLower(cTxt), "sama-sama") {
		t.Fatalf("expected warm Sama-sama reply, got %q", cTxt)
	}
	var cOrdCnt, cInvCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE conversation_id=$1`, convIDC).Scan(&cOrdCnt)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM invoices WHERE order_id IN (SELECT id FROM orders WHERE conversation_id=$1)`, convIDC).Scan(&cInvCnt)
	if cOrdCnt != 1 || cInvCnt != 0 {
		t.Fatalf("thank-you must NOT create phantom orders or invoices, got orders=%d invoices=%d", cOrdCnt, cInvCnt)
	}
}
