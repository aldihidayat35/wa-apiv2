package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/config"
)

func setupSmartDebounceTestServer(t *testing.T) (*Server, *config.Config, func()) {
	t.Helper()
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	// Snapshot existing Smart Debounce settings so tests leave DB clean.
	keys := []string{"ai_global_enabled", "ai_smart_debounce_enabled", "ai_debounce_seconds", "ai_incomplete_detect_enabled", "ai_incomplete_extra_seconds"}
	prevVals := map[string][]byte{}
	hadKey := map[string]bool{}
	for _, k := range keys {
		var raw []byte
		if pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key=$1`, k).Scan(&raw) == nil {
			prevVals[k] = raw
			hadKey[k] = true
		}
	}

	upsert := func(k string, v any) {
		b, _ := json.Marshal(v)
		_, _ = pool.Exec(ctx, `
			INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW())
			ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()
		`, k, b)
	}
	upsert("ai_global_enabled", true)
	upsert("ai_smart_debounce_enabled", true)
	upsert("ai_debounce_seconds", 10)
	upsert("ai_incomplete_detect_enabled", true)
	upsert("ai_incomplete_extra_seconds", 5)

	// Use 20ms per logical "second" so 10s = 200ms and 15s = 300ms deterministically.
	srv.aiDebounceTick = 20 * time.Millisecond

	cleanup := func() {
		srv.aiDebounceMu.Lock()
		for k, sl := range srv.aiDebounceSlots {
			if sl.timer != nil {
				sl.timer.Stop()
			}
			if sl.cancelRun != nil {
				sl.cancelRun()
			}
			delete(srv.aiDebounceSlots, k)
		}
		srv.aiDebounceMu.Unlock()

		for _, k := range keys {
			if hadKey[k] {
				_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ($1,$2,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, k, prevVals[k])
			} else {
				_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key=$1`, k)
			}
		}
	}
	return srv, srv.cfg, cleanup
}

func makeDebounceTestConv(t *testing.T, srv *Server, devID, phone, name string) (uuid.UUID, uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	brandA := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	jid := phone + "@s.whatsapp.net"
	custID, convID := uuid.New(), uuid.New()
	_, _ = srv.pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, devID, brandA)
	if _, err := srv.pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'sd')`, custID, brandA, jid, phone, name); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := srv.pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandA, devID, custID); err != nil {
		t.Fatalf("insert conv: %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.pool.Exec(ctx, `DELETE FROM ai_debounce_buffers WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
	})
	return custID, convID, jid
}

func TestSmartDebounceIncompleteDetector(t *testing.T) {
	mustIncomplete := []string{
		"Saya mau tanya tentang",
		"Kalau misalnya",
		"Jadi gini kak",
		"Untuk harga yang",
		"Saya ingin",
		"Tapi kalau",
		"Terus...",
		"Maksud saya",
		"Halo kak,",
		"Untuk paket ini:",
		"Terus",
	}
	for _, msg := range mustIncomplete {
		if ok, reason := isIncompleteClientMessage(msg); !ok {
			t.Fatalf("expected incomplete=true for %q, got false (reason=%q)", msg, reason)
		}
	}

	mustComplete := []string{
		"Halo kak",
		"Oke",
		"Oke kak",
		"Boleh kak",
		"Makasih",
		"Terima kasih kak",
		"Yang premium berapa ya?",
		"Mau joki artikel",
		"Sudah bayar kak",
		"Saya mau pesan makalah.",
		"Gak bisa kurang tuh kak?",
		"Tugasnya sudah selesai belum kak",
		"🙏",
		"Harga paket A",
	}
	for _, msg := range mustComplete {
		if ok, reason := isIncompleteClientMessage(msg); ok {
			t.Fatalf("expected incomplete=false for %q, got true (reason=%q)", msg, reason)
		}
	}
}

func TestSmartDebounceResetAndMergeScenario1(t *testing.T) {
	srv, _, cleanup := setupSmartDebounceTestServer(t)
	defer cleanup()
	ctx := context.Background()

	devID := "dev-sd1-" + uuid.NewString()[:5]
	_, convID, jid := makeDebounceTestConv(t, srv, devID, "628810000001", "Klien SD1")

	var mu sync.Mutex
	var batches []debouncedBatch
	var firedAt []time.Time
	srv.aiAutoBatchHook = func(_ context.Context, b debouncedBatch) error {
		mu.Lock()
		batches = append(batches, b)
		firedAt = append(firedAt, time.Now())
		mu.Unlock()
		return nil
	}

	// Simulate ticks 0, 3, 7, 12 -> fires at ~tick 22 (10 ticks after tick 12)
	tick := srv.aiDebounceTick
	srv.enqueueInboundDebounce(ctx, convID, devID, jid, "SD1-M1", "Halo kak")
	time.Sleep(3 * tick)
	srv.enqueueInboundDebounce(ctx, convID, devID, jid, "SD1-M2", "Saya mau tanya")
	time.Sleep(4 * tick)
	srv.enqueueInboundDebounce(ctx, convID, devID, jid, "SD1-M3", "Untuk harga paket")
	time.Sleep(5 * tick)
	lastSent := time.Now()
	srv.enqueueInboundDebounce(ctx, convID, devID, jid, "SD1-M4", "Yang premium berapa ya?")

	deadline := time.Now().Add(25 * tick)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(batches)
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(5 * tick) // ensure no second duplicate batch fires

	mu.Lock()
	defer mu.Unlock()
	if len(batches) != 1 {
		t.Fatalf("expected exactly 1 merged batch, got %d", len(batches))
	}
	want := "Halo kak\nSaya mau tanya\nUntuk harga paket\nYang premium berapa ya?"
	if batches[0].CombinedBody != want {
		t.Fatalf("merged body mismatch:\n got: %q\nwant: %q", batches[0].CombinedBody, want)
	}
	elapsed := firedAt[0].Sub(lastSent)
	if elapsed < 8*tick {
		t.Fatalf("fired too early after reset: elapsed=%v want>=%v", elapsed, 8*tick)
	}
}

func TestSmartDebounceIncompleteExtendsAndResetsDuringExtraWait(t *testing.T) {
	srv, _, cleanup := setupSmartDebounceTestServer(t)
	defer cleanup()
	ctx := context.Background()
	tick := srv.aiDebounceTick

	// Case A: "Kalau misalnya" waits 10 + 5 = 15 ticks
	devA := "dev-sd2a-" + uuid.NewString()[:4]
	_, convA, jidA := makeDebounceTestConv(t, srv, devA, "628810000002", "Klien SD2A")
	var mu sync.Mutex
	var gotA []time.Duration
	var startA time.Time
	srv.aiAutoBatchHook = func(_ context.Context, b debouncedBatch) error {
		mu.Lock()
		if b.ConvID == convA {
			gotA = append(gotA, time.Since(startA))
		}
		mu.Unlock()
		return nil
	}
	startA = time.Now()
	srv.enqueueInboundDebounce(ctx, convA, devA, jidA, "SD2A-1", "Kalau misalnya")

	time.Sleep(22 * tick)
	mu.Lock()
	if len(gotA) != 1 {
		mu.Unlock()
		t.Fatalf("expected 1 flush for incomplete message, got %d", len(gotA))
	}
	if gotA[0] < 13*tick {
		el := gotA[0]
		mu.Unlock()
		t.Fatalf("incomplete message should wait ~15 ticks (10+5), fired too early at %v", el)
	}
	mu.Unlock()

	// Case B: New message arrives at tick 12 (during the +5 extra wait) -> timer resets back to full 10 ticks!
	devB := "dev-sd2b-" + uuid.NewString()[:4]
	_, convB, jidB := makeDebounceTestConv(t, srv, devB, "628810000003", "Klien SD2B")
	var gotB []debouncedBatch
	var firedBAt time.Time
	srv.aiAutoBatchHook = func(_ context.Context, b debouncedBatch) error {
		mu.Lock()
		if b.ConvID == convB {
			gotB = append(gotB, b)
			firedBAt = time.Now()
		}
		mu.Unlock()
		return nil
	}
	srv.enqueueInboundDebounce(ctx, convB, devB, jidB, "SD2B-1", "Kalau misalnya")
	time.Sleep(12 * tick)
	secondSent := time.Now()
	srv.enqueueInboundDebounce(ctx, convB, devB, jidB, "SD2B-2", "saya mau order makalah?")
	time.Sleep(16 * tick)

	mu.Lock()
	defer mu.Unlock()
	if len(gotB) != 1 {
		t.Fatalf("expected 1 merged batch after reset during extra wait, got %d", len(gotB))
	}
	if gotB[0].CombinedBody != "Kalau misalnya\nsaya mau order makalah?" {
		t.Fatalf("unexpected merged body: %q", gotB[0].CombinedBody)
	}
	if firedBAt.Sub(secondSent) < 8*tick {
		t.Fatalf("timer did not reset back to full 10 ticks after message during extra wait: elapsed=%v", firedBAt.Sub(secondSent))
	}
}

func TestSmartDebounceConcurrentClientsAndDuplicateWebhook(t *testing.T) {
	srv, _, cleanup := setupSmartDebounceTestServer(t)
	defer cleanup()
	ctx := context.Background()
	tick := srv.aiDebounceTick

	dev1 := "dev-sdc1-" + uuid.NewString()[:4]
	dev2 := "dev-sdc2-" + uuid.NewString()[:4]
	_, c1, j1 := makeDebounceTestConv(t, srv, dev1, "628810000011", "Client 1")
	_, c2, j2 := makeDebounceTestConv(t, srv, dev1, "628810000012", "Client 2")
	_, c3, j3 := makeDebounceTestConv(t, srv, dev2, "628810000013", "Client 3")

	var mu sync.Mutex
	byKey := map[string][]debouncedBatch{}
	srv.aiAutoBatchHook = func(_ context.Context, b debouncedBatch) error {
		mu.Lock()
		byKey[b.BufferKey] = append(byKey[b.BufferKey], b)
		mu.Unlock()
		return nil
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		srv.enqueueInboundDebounce(ctx, c1, dev1, j1, "C1-1", "Pesan 1A")
		// Duplicate webhook must be ignored cleanly!
		if dup := srv.enqueueInboundDebounce(ctx, c1, dev1, j1, "C1-1", "Pesan 1A DUP"); dup {
			t.Errorf("duplicate gateway_message_id should be ignored")
		}
		time.Sleep(2 * tick)
		srv.enqueueInboundDebounce(ctx, c1, dev1, j1, "C1-2", "Pesan 1B")
	}()
	go func() {
		defer wg.Done()
		srv.enqueueInboundDebounce(ctx, c2, dev1, j2, "C2-1", "Pesan 2A")
		time.Sleep(3 * tick)
		srv.enqueueInboundDebounce(ctx, c2, dev1, j2, "C2-2", "Pesan 2B")
	}()
	go func() {
		defer wg.Done()
		srv.enqueueInboundDebounce(ctx, c3, dev2, j3, "C3-1", "Pesan 3A")
	}()
	wg.Wait()

	time.Sleep(18 * tick)

	mu.Lock()
	defer mu.Unlock()
	k1, k2, k3 := makeDebounceKey(dev1, c1), makeDebounceKey(dev1, c2), makeDebounceKey(dev2, c3)
	if len(byKey[k1]) != 1 || byKey[k1][0].CombinedBody != "Pesan 1A\nPesan 1B" {
		t.Fatalf("client 1 batch mismatch: %+v", byKey[k1])
	}
	if len(byKey[k2]) != 1 || byKey[k2][0].CombinedBody != "Pesan 2A\nPesan 2B" {
		t.Fatalf("client 2 batch mismatch: %+v", byKey[k2])
	}
	if len(byKey[k3]) != 1 || byKey[k3][0].CombinedBody != "Pesan 3A" {
		t.Fatalf("client 3 batch mismatch: %+v", byKey[k3])
	}
}

func TestSmartDebounceMidFlightCancelRemergeFailureAndRecovery(t *testing.T) {
	srv, _, cleanup := setupSmartDebounceTestServer(t)
	defer cleanup()
	ctx := context.Background()
	tick := srv.aiDebounceTick

	// 1. Mid-flight cancellation & re-merge when new message arrives while AI is processing
	devM := "dev-sdm-" + uuid.NewString()[:4]
	_, convM, jidM := makeDebounceTestConv(t, srv, devM, "628810000021", "Client Mid")
	var mu sync.Mutex
	calls := 0
	var finalBody string
	firstStarted := make(chan struct{}, 1)
	srv.aiAutoBatchHook = func(rctx context.Context, b debouncedBatch) error {
		mu.Lock()
		calls++
		c := calls
		mu.Unlock()
		if c == 1 {
			firstStarted <- struct{}{}
			select {
			case <-rctx.Done():
				return rctx.Err()
			case <-time.After(10 * tick):
				return nil
			}
		}
		mu.Lock()
		finalBody = b.CombinedBody
		mu.Unlock()
		return nil
	}
	srv.enqueueInboundDebounce(ctx, convM, devM, jidM, "MID-1", "Pesan pertama")
	select {
	case <-firstStarted:
	case <-time.After(20 * tick):
		t.Fatalf("first batch did not start")
	}
	srv.enqueueInboundDebounce(ctx, convM, devM, jidM, "MID-2", "Pesan susulan")
	time.Sleep(22 * tick)

	mu.Lock()
	if calls != 2 || finalBody != "Pesan pertama\nPesan susulan" {
		t.Fatalf("expected cancelled first call and re-merged second call, got calls=%d finalBody=%q", calls, finalBody)
	}
	mu.Unlock()

	// 2. API failure marks buffer rows as failed with last_error (no message lost)
	devF := "dev-sdf-" + uuid.NewString()[:4]
	_, convF, jidF := makeDebounceTestConv(t, srv, devF, "628810000022", "Client Fail")
	srv.aiAutoBatchHook = func(_ context.Context, _ debouncedBatch) error {
		return errors.New("sumopod timeout 504")
	}
	srv.enqueueInboundDebounce(ctx, convF, devF, jidF, "FAIL-1", "Halo min")
	time.Sleep(16 * tick)
	var fStat, fErr string
	if err := srv.pool.QueryRow(ctx, `SELECT status, last_error FROM ai_debounce_buffers WHERE device_id=$1 AND gateway_message_id='FAIL-1'`, devF).Scan(&fStat, &fErr); err != nil {
		t.Fatalf("query failed buffer row: %v", err)
	}
	if fStat != "failed" || !strings.Contains(fErr, "sumopod timeout") {
		t.Fatalf("expected failed status with error message, got status=%q err=%q", fStat, fErr)
	}

	// 3. Restart recovery restores interrupted 'processing' + 'pending' rows cleanly
	devR := "dev-sdr-" + uuid.NewString()[:4]
	_, convR, jidR := makeDebounceTestConv(t, srv, devR, "628810000023", "Client Rec")
	keyR := makeDebounceKey(devR, convR)
	_, _ = srv.pool.Exec(ctx, `
		INSERT INTO ai_debounce_buffers (id, buffer_key, device_id, conversation_id, chat_jid, gateway_message_id, body, received_at, status)
		VALUES
		  ($1,$2,$3,$4,$5,'REC-1','Pesan sebelum crash', NOW() - interval '30 seconds', 'processing'),
		  ($6,$2,$3,$4,$5,'REC-2','Pesan kedua sebelum crash', NOW() - interval '25 seconds', 'pending')
	`, uuid.New(), keyR, devR, convR, jidR, uuid.New())

	var recBody string
	srv.aiAutoBatchHook = func(_ context.Context, b debouncedBatch) error {
		mu.Lock()
		if b.ConvID == convR {
			recBody = b.CombinedBody
		}
		mu.Unlock()
		return nil
	}
	if n := srv.RecoverPendingDebounceBuffers(ctx); n < 1 {
		t.Fatalf("expected at least 1 recovered slot, got %d", n)
	}
	time.Sleep(10 * tick)
	mu.Lock()
	defer mu.Unlock()
	if recBody != "Pesan sebelum crash\nPesan kedua sebelum crash" {
		t.Fatalf("unexpected recovered merged body: %q", recBody)
	}
}

func TestSmartDebounceSettingsRoundtripAndOffImmediate(t *testing.T) {
	srv, _, cleanup := setupSmartDebounceTestServer(t)
	defer cleanup()
	ctx := context.Background()

	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	srv.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK || len(loginRec.Result().Cookies()) == 0 {
		t.Fatalf("owner login failed: %d %s", loginRec.Code, loginRec.Body.String())
	}
	cookie := loginRec.Result().Cookies()[0]

	putBody := `{"smart_debounce_enabled":false,"debounce_seconds":12,"incomplete_detect_enabled":false,"incomplete_extra_seconds":8}`
	putReq := httptest.NewRequest(http.MethodPut, "/api/v1/ai/settings", strings.NewReader(putBody))
	putReq.Header.Set("Content-Type", "application/json")
	putReq.AddCookie(cookie)
	putRec := httptest.NewRecorder()
	srv.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT ai/settings failed: %d %s", putRec.Code, putRec.Body.String())
	}
	var res map[string]any
	_ = json.Unmarshal(putRec.Body.Bytes(), &res)
	if res["smart_debounce_enabled"] != false || res["debounce_seconds"] != float64(12) || res["incomplete_detect_enabled"] != false || res["incomplete_extra_seconds"] != float64(8) {
		t.Fatalf("unexpected PUT settings response: %+v", res)
	}

	// With Smart Debounce OFF, batch flushes immediately (~0ms) instead of waiting 12 ticks!
	devOff := "dev-sdoff-" + uuid.NewString()[:4]
	_, convOff, jidOff := makeDebounceTestConv(t, srv, devOff, "628810000030", "Client Off")
	done := make(chan time.Duration, 1)
	started := time.Now()
	srv.aiAutoBatchHook = func(_ context.Context, b debouncedBatch) error {
		if b.ConvID == convOff {
			done <- time.Since(started)
		}
		return nil
	}
	srv.enqueueInboundDebounce(ctx, convOff, devOff, jidOff, "OFF-1", "Halo langsung balas")
	select {
	case elapsed := <-done:
		if elapsed > 6*srv.aiDebounceTick {
			t.Fatalf("Smart Debounce OFF should flush immediately, took %v", elapsed)
		}
	case <-time.After(10 * srv.aiDebounceTick):
		t.Fatalf("Smart Debounce OFF did not flush promptly")
	}

	// Ensure history context excludes current batch messages so AI never sees duplicates!
	devH := "dev-sdh-" + uuid.NewString()[:4]
	custH, convH, _ := makeDebounceTestConv(t, srv, devH, "628810000031", "Client Hist")
	brandA := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	_, _ = srv.pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
		VALUES
		  ($1,$2,$3,'H-OLD','inbound','customer','text','Pesan lama sebelum batch','delivered', NOW() - interval '2 minutes'),
		  ($4,$2,$3,'H-NEW','inbound','customer','text','Pesan baru dalam batch','delivered', NOW())
	`, uuid.New(), convH, devH, uuid.New())
	hc := srv.loadClientHistoryContextExcluding(ctx, brandA, custH, convH, map[string]bool{"H-NEW": true})
	if len(hc.Messages) != 1 || hc.Messages[0].Body != "Pesan lama sebelum batch" {
		t.Fatalf("expected only pre-batch message in history, got %+v", hc.Messages)
	}
}
