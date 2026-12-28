package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func setupStage3Client(t *testing.T, srv *Server, brandID uuid.UUID, devID, phone, name string) (uuid.UUID, uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	jid := phone + "@s.whatsapp.net"
	custID, convID := uuid.New(), uuid.New()
	_, _ = srv.pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, devID, brandID)
	if _, err := srv.pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'s3')`, custID, brandID, jid, phone, name); err != nil {
		t.Fatalf("insert customer: %v", err)
	}
	if _, err := srv.pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, devID, custID); err != nil {
		t.Fatalf("insert conv: %v", err)
	}
	t.Cleanup(func() {
		_, _ = srv.pool.Exec(ctx, `DELETE FROM ai_batch_action_plans WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM conversation_pending_clarifications WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM conversation_order_lists WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM order_change_history WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM ai_debounce_buffers WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM orders WHERE customer_id=$1`, custID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM order_groups WHERE customer_id=$1`, custID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM customer_order_counters WHERE customer_id=$1`, custID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = srv.pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
	})
	return custID, convID, jid
}

func seedStage3Catalog(t *testing.T, srv *Server, brandID uuid.UUID) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	var createdIDs []uuid.UUID
	var realMak, realArt uuid.UUID
	if err := srv.pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND code='TKT-MAKALAH'`, brandID).Scan(&realMak); err != nil {
		realMak = uuid.New()
		_, _ = srv.pool.Exec(ctx, `INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active) VALUES ($1,$2,'TKT-MAKALAH','Makalah','Tugas','makalah','paket',25000,2,1,TRUE,TRUE)`, realMak, brandID)
		createdIDs = append(createdIDs, realMak)
	}
	if err := srv.pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND code='TKT-ARTIKEL'`, brandID).Scan(&realArt); err != nil {
		realArt = uuid.New()
		_, _ = srv.pool.Exec(ctx, `INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active) VALUES ($1,$2,'TKT-ARTIKEL','Artikel','Tugas','artikel','paket',65000,2,1,TRUE,TRUE)`, realArt, brandID)
		createdIDs = append(createdIDs, realArt)
	}
	if len(createdIDs) > 0 {
		t.Cleanup(func() {
			for _, id := range createdIDs {
				_, _ = srv.pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
			}
		})
	}
	return realMak, realArt
}

func makeBatch(devID, jid string, convID uuid.UUID, msgID, body string, ts time.Time) debouncedBatch {
	return debouncedBatch{
		BatchID:          uuid.New(),
		BufferKey:        makeDebounceKey(devID, convID),
		DeviceID:         devID,
		ChatJID:          jid,
		ConvID:           convID,
		Messages:         []debouncedMessage{{ID: uuid.New(), GatewayMessageID: msgID, Body: body, ReceivedAt: ts}},
		CombinedBody:     body,
		LastGatewayMsgID: msgID,
		StartedAt:        ts,
	}
}

func TestStage3MultiOrderAcceptanceScenarios(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandA := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	makSvcID, _ := seedStage3Catalog(t, srv, brandA)

	// --- Scenario 1, 2, 3: 1 job, 2 makalah, 2 makalah + 1 artikel, same topic separate jobs, price question, 2 copies spec ---
	dev := "dev-s3a-" + uuid.NewString()[:4]
	custA, convA, jidA := setupStage3Client(t, srv, brandA, dev, "628910000001", "Klien A")
	now := time.Now().UTC()

	// Price question -> 0 drafts!
	var makPrice int64
	_ = pool.QueryRow(ctx, `SELECT base_price FROM services WHERE id=$1`, makSvcID).Scan(&makPrice)
	wantTwoMak := formatRupiahID(2 * makPrice)
	rPrice, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convA, custA, dev, jidA, "Klien A", makeBatch(dev, jidA, convA, "S3-P1", "Kalau dua makalah berapa harganya?", now), true)
	if err != nil || !rPrice.Handled || len(rPrice.CreatedOrders) != 0 || !strings.Contains(rPrice.ReplyText, wantTwoMak) {
		t.Fatalf("price question failed (want %s): res=%+v err=%v", wantTwoMak, rPrice, err)
	}

	// Single order with rich specs ("15 halaman, 3 bab, 10 referensi, cetak 2 salinan") -> 1 draft!
	r1, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convA, custA, dev, jidA, "Klien A", makeBatch(dev, jidA, convA, "S3-1J", "Satu makalah 15 halaman, 3 bab, 10 referensi, cetak 2 salinan.", now), true)
	if err != nil || !r1.Handled || len(r1.CreatedOrders) != 1 {
		t.Fatalf("single rich-spec order must create 1 draft, got %d err=%v", len(r1.CreatedOrders), err)
	}
	if r1.CreatedOrders[0].ClientOrderNumber != 1 || r1.CreatedOrders[0].PageCount == nil || *r1.CreatedOrders[0].PageCount != 15 {
		t.Fatalf("expected Orderan 01 with 15 pages, got %+v", r1.CreatedOrders[0])
	}

	// Two makalah with same topic, separate tasks -> 2 drafts (Orderan 02 & 03) in ONE group!
	r2, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convA, custA, dev, jidA, "Klien A", makeBatch(dev, jidA, convA, "S3-2S", "Pesan dua makalah topiknya sama, tapi tugasnya terpisah.", now), true)
	if err != nil || len(r2.CreatedOrders) != 2 || r2.CreatedOrders[0].ClientOrderNumber != 2 || r2.CreatedOrders[1].ClientOrderNumber != 3 {
		t.Fatalf("expected 2 separate drafts (02, 03), got %+v err=%v", r2.CreatedOrders, err)
	}
	if r2.CreatedOrders[0].GroupID == nil || *r2.CreatedOrders[0].GroupID != *r2.CreatedOrders[1].GroupID {
		t.Fatalf("expected both drafts grouped under the same group_id")
	}

	// Ambiguous "Buat dua versi, ya." -> CLARIFICATION_REQUIRED (0 drafts)
	rAmb, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convA, custA, dev, jidA, "Klien A", makeBatch(dev, jidA, convA, "S3-AMB", "Buat dua versi, ya.", now), true)
	if err != nil || !rAmb.Handled || rAmb.Intent != "stage3_clarification_required" || len(rAmb.CreatedOrders) != 0 {
		t.Fatalf("ambiguous 'dua versi' must ask clarification with 0 drafts, got %+v err=%v", rAmb, err)
	}

	// Self-correction inside same batch ("dua makalah\neh, satu saja") -> 1 draft!
	rCor, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convA, custA, dev, jidA, "Klien A", makeBatch(dev, jidA, convA, "S3-COR", "Saya pesan dua makalah\neh, satu saja", now), true)
	if err != nil || len(rCor.CreatedOrders) != 1 || rCor.CreatedOrders[0].ClientOrderNumber != 4 {
		t.Fatalf("quantity self-correction should create 1 draft (04), got %+v err=%v", rCor.CreatedOrders, err)
	}

	// --- Scenario 4, 5, 6, 9, 10: Fresh client: 2 makalah + 1 artikel -> incremental topics/pages/deadline -> multi-intent ---
	devB := "dev-s3b-" + uuid.NewString()[:4]
	custB, convB, jidB := setupStage3Client(t, srv, brandA, devB, "628910000002", "Klien B")

	// Start with 2 makalah + 1 artikel -> 3 drafts (Orderan 01, 02, 03)
	rb1, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-1", "Kak, saya mau pesan dua makalah dan satu artikel.", now), true)
	if err != nil || len(rb1.CreatedOrders) != 3 {
		t.Fatalf("expected 3 drafts (2 makalah + 1 artikel), got %+v err=%v", rb1.CreatedOrders, err)
	}
	if !strings.Contains(rb1.ReplyText, "Orderan 01") || !strings.Contains(rb1.ReplyText, "Orderan 02") || !strings.Contains(rb1.ReplyText, "Orderan 03") {
		t.Fatalf("expected Orderan 01..03 in reply, got %q", rb1.ReplyText)
	}
	if strings.Contains(rb1.ReplyText, "ORD-") || strings.Contains(rb1.ReplyText, "GRP-") || strings.Contains(rb1.ReplyText, "INV-") {
		t.Fatalf("internal ID leaked in reply: %q", rb1.ReplyText)
	}

	// Complete topics + shared deadline ("Besok semua")
	rb2, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-2", "Makalahnya manajemen dan ekonomi. Artikel kesehatan. Besok semua.", now), true)
	if err != nil || len(rb2.UpdatedOrders) != 3 {
		t.Fatalf("expected 3 drafts updated with topic+deadline, got %+v err=%v", rb2.UpdatedOrders, err)
	}

	// Complete pages ("Makalahnya masing-masing 10, artikel 5")
	rb3, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-3", "Makalahnya masing-masing 10, artikel 5.", now), true)
	if err != nil || len(rb3.UpdatedOrders) != 3 {
		t.Fatalf("expected 3 drafts updated with pages, got %+v err=%v", rb3.UpdatedOrders, err)
	}

	// Update only Ekonomi to 15 pages -> verify only Orderan 02 changed!
	rb4, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-4", "Yang ekonomi jadi 15 halaman.", now), true)
	if err != nil || len(rb4.UpdatedOrders) != 1 || rb4.UpdatedOrders[0].Topic != "Ekonomi" || *rb4.UpdatedOrders[0].PageCount != 15 {
		t.Fatalf("expected ONLY Ekonomi updated to 15 pages, got %+v err=%v", rb4.UpdatedOrders, err)
	}

	// Multi-intent: update Ekonomi + create 1 new artikel in ONE message!
	rb5, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-5", "Makalah ekonomi jadi 18 halaman ya, sekalian pesan satu artikel lagi.", now), true)
	if err != nil || len(rb5.UpdatedOrders) != 1 || len(rb5.CreatedOrders) != 1 || rb5.CreatedOrders[0].ClientOrderNumber != 4 {
		t.Fatalf("multi-intent failed: updated=%d created=%d err=%v", len(rb5.UpdatedOrders), len(rb5.CreatedOrders), err)
	}

	// --- Scenario 8: Ambiguous "Yang tadi jadi 20 halaman ya" -> pending clarification -> short reply "Ekonomi" ---
	rb6, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-6", "Yang tadi jadi 20 halaman ya.", now), true)
	if err != nil || rb6.Intent != "stage3_clarification_required" || len(rb6.UpdatedOrders) != 0 {
		t.Fatalf("ambiguous update must NOT modify DB before clarification: res=%+v err=%v", rb6, err)
	}
	rb7, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-7", "Ekonomi", now), true)
	if err != nil || len(rb7.UpdatedOrders) != 1 || rb7.UpdatedOrders[0].Topic != "Ekonomi" || *rb7.UpdatedOrders[0].PageCount != 20 {
		t.Fatalf("short reply 'Ekonomi' must resolve pending clarification to 20 pages: res=%+v err=%v", rb7, err)
	}

	// Verify pending clarification is cleared (cannot apply twice)
	var pendCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM conversation_pending_clarifications WHERE conversation_id=$1 AND status='pending'`, convB).Scan(&pendCnt)
	if pendCnt != 0 {
		t.Fatalf("expected 0 pending clarifications after resolution, got %d", pendCnt)
	}

	// --- Scenario 9: Cancel Orderan 04 (draft -> cancelled, number preserved) ---
	rb8, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convB, custB, devB, jidB, "Klien B", makeBatch(devB, jidB, convB, "S3B-8", "Batalkan Orderan 04", now), true)
	if err != nil || rb8.Intent != "stage3_order_cancel" {
		t.Fatalf("cancel Orderan 04 failed: res=%+v err=%v", rb8, err)
	}
	var c04Status string
	var c04Num int
	_ = pool.QueryRow(ctx, `SELECT status, client_order_number FROM orders WHERE customer_id=$1 AND client_order_number=4`, custB).Scan(&c04Status, &c04Num)
	if c04Status != "cancelled" || c04Num != 4 {
		t.Fatalf("expected cancelled Orderan 04 preserving number 4, got status=%s num=%d", c04Status, c04Num)
	}

	// --- Scenario 7: List [Orderan 05, Orderan 08] -> "yang kedua" targets Orderan 08 ---
	devC := "dev-s3c-" + uuid.NewString()[:4]
	custC, convC, jidC := setupStage3Client(t, srv, brandA, devC, "628910000003", "Klien C")
	ord05, ord08 := uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, service_id, title, topic, status, payment_status, net_amount, remaining_amount, client_order_number) VALUES ($1,$2,$3,$4,$5,$6,'Makalah A','Alpha','draft','unpaid',25000,25000,5)`, ord05, brandA, convC, "ORD-S3C-5-"+uuid.NewString()[:4], custC, makSvcID)
	_, _ = pool.Exec(ctx, `INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, service_id, title, topic, status, payment_status, net_amount, remaining_amount, client_order_number) VALUES ($1,$2,$3,$4,$5,$6,'Makalah B','Beta','draft','unpaid',25000,25000,8)`, ord08, brandA, convC, "ORD-S3C-8-"+uuid.NewString()[:4], custC, makSvcID)
	srv.recordDisplayedOrderList(ctx, brandA, convC, custC, "GW-LIST-1", []uuid.UUID{ord05, ord08})

	rc, err := srv.tryHandleStage3MultiOrderTurn(ctx, brandA, convC, custC, devC, jidC, "Klien C", makeBatch(devC, jidC, convC, "S3C-1", "Yang kedua jadi 14 halaman", now), true)
	if err != nil || len(rc.UpdatedOrders) != 1 || rc.UpdatedOrders[0].ClientOrderNumber != 8 || *rc.UpdatedOrders[0].PageCount != 14 {
		t.Fatalf("expected 'yang kedua' to target Orderan 08 (14 pages), got %+v err=%v", rc.UpdatedOrders, err)
	}

	// --- Scenario 13: Concurrent atomic numbering (zero collisions) ---
	devD := "dev-s3d-" + uuid.NewString()[:4]
	custD, _, _ := setupStage3Client(t, srv, brandA, devD, "628910000004", "Klien D")
	var wg sync.WaitGroup
	nums := make([]int, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			n, err := allocateClientOrderNumberPool(ctx, pool, brandA, custD)
			if err != nil {
				t.Errorf("concurrent alloc %d failed: %v", idx, err)
			}
			nums[idx] = n
		}(i)
	}
	wg.Wait()
	seen := map[int]bool{}
	for _, n := range nums {
		if n < 1 || n > 10 || seen[n] {
			t.Fatalf("collision or out-of-range concurrent numbers: %v", nums)
		}
		seen[n] = true
	}

	// --- Scenario 14: Isolation across clients (both start at Orderan 01) ---
	devE := "dev-s3e-" + uuid.NewString()[:4]
	custE, _, _ := setupStage3Client(t, srv, brandA, devE, "628910000005", "Klien E")
	nE, _ := allocateClientOrderNumberPool(ctx, pool, brandA, custE)
	if nE != 1 {
		t.Fatalf("new client must start at Orderan 01, got %d", nE)
	}

	// --- Scenario 17: Crossing 99 -> 100 ---
	if formatClientOrderNumber(1) != "Orderan 01" || formatClientOrderNumber(99) != "Orderan 99" || formatClientOrderNumber(100) != "Orderan 100" {
		t.Fatalf("unexpected Orderan formatting: 1=%q 99=%q 100=%q", formatClientOrderNumber(1), formatClientOrderNumber(99), formatClientOrderNumber(100))
	}

	// --- Scenario 18: Zero internal ID / error leaks ---
	leaked := "Halo Kak! Orderan 01 (ORD-2026-009-ABC) GROUP-123 INV-SET-999 uuid=123e4567-e89b-12d3-a456-426614174000 temporary_ref=a1 sudah siap."
	safe := formatClientSafeReply(ctx, srv, leaked, "Minji")
	for _, bad := range []string{"ORD-", "GROUP-", "INV-", "123e4567", "temporary_ref"} {
		if strings.Contains(safe, bad) {
			t.Fatalf("formatClientSafeReply leaked %q in %q", bad, safe)
		}
	}
	rawErr := formatClientSafeReply(ctx, srv, "pgx: ERROR: duplicate key SQLSTATE 23505", "Minji")
	if strings.Contains(strings.ToUpper(rawErr), "SQLSTATE") || strings.Contains(strings.ToLower(rawErr), "pgx") {
		t.Fatalf("formatClientSafeReply leaked raw SQL error: %q", rawErr)
	}

	// --- Scenario 16: Retry failed reply delivery without duplicating orders ---
	planRetryID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO ai_batch_action_plans (id, brand_id, conversation_id, customer_id, batch_key, plan_json, reply_text, reply_status, reply_attempts)
		VALUES ($1,$2,$3,$4,$5,'{}'::jsonb,'Pesan ulang tanpa duplikasi order','failed',1)
	`, planRetryID, brandA, convC, custC, "retry-key-"+planRetryID.String()[:6])
	if sent := srv.retryFailedBatchReplies(ctx); sent < 1 {
		t.Fatalf("expected retryFailedBatchReplies to deliver pending reply, got %d", sent)
	}
	var rStat string
	_ = pool.QueryRow(ctx, `SELECT reply_status FROM ai_batch_action_plans WHERE id=$1`, planRetryID).Scan(&rStat)
	if rStat != "sent" {
		t.Fatalf("expected reply_status=sent after retry, got %q", rStat)
	}

	// --- Scenario 19: Migration 0014 idempotency (run twice cleanly, existing numbers untouched) ---
	migPath := filepath.Join("..", "..", "migrations", "0014_multi_order_chat_stage3.sql")
	migSQL, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0014: %v", err)
	}
	var beforeNums []byte
	_ = pool.QueryRow(ctx, `SELECT json_agg(json_build_object('id',id,'n',client_order_number) ORDER BY id) FROM orders WHERE customer_id=$1`, custB).Scan(&beforeNums)
	if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
		t.Fatalf("migration 0014 re-run 1 failed: %v", err)
	}
	if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
		t.Fatalf("migration 0014 re-run 2 failed: %v", err)
	}
	var afterNums []byte
	_ = pool.QueryRow(ctx, `SELECT json_agg(json_build_object('id',id,'n',client_order_number) ORDER BY id) FROM orders WHERE customer_id=$1`, custB).Scan(&afterNums)
	if string(beforeNums) != string(afterNums) {
		t.Fatalf("migration 0014 changed existing numbers!\nbefore=%s\nafter=%s", beforeNums, afterNums)
	}
	_ = json.RawMessage(nil)
}

func TestStage3DebounceTiming0_3_6_9_12_To_22(t *testing.T) {
	srv, _, cleanup := setupSmartDebounceTestServer(t)
	defer cleanup()
	ctx := context.Background()
	brandA := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	seedStage3Catalog(t, srv, brandA)
	dev := "dev-s3t-" + uuid.NewString()[:4]
	cust, conv, jid := setupStage3Client(t, srv, brandA, dev, "628910000099", "Klien Timing")
	tick := srv.aiDebounceTick

	var mu sync.Mutex
	var calls int
	var firedAt time.Time
	srv.aiAutoBatchHook = func(rctx context.Context, b debouncedBatch) error {
		mu.Lock()
		calls++
		firedAt = time.Now()
		mu.Unlock()
		_, err := srv.tryHandleStage3MultiOrderTurn(rctx, brandA, conv, cust, dev, jid, "Klien Timing", b, true)
		return err
	}

	// Exact Section 11 timeline: 0, 3, 6, 9, 12 -> fires at ~22 (10 ticks after tick 12)
	srv.enqueueInboundDebounce(ctx, conv, dev, jid, "T-0", "Kak mau pesan makalah")
	time.Sleep(3 * tick)
	srv.enqueueInboundDebounce(ctx, conv, dev, jid, "T-3", "Dua ya")
	time.Sleep(3 * tick)
	srv.enqueueInboundDebounce(ctx, conv, dev, jid, "T-6", "Satu manajemen")
	time.Sleep(3 * tick)
	srv.enqueueInboundDebounce(ctx, conv, dev, jid, "T-9", "Satu lagi ekonomi")
	time.Sleep(3 * tick)
	lastMsgAt := time.Now()
	srv.enqueueInboundDebounce(ctx, conv, dev, jid, "T-12", "Besok semua")

	deadline := time.Now().Add(25 * tick)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := calls
		mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(5 * tick)

	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Fatalf("expected exactly 1 batch AI call, got %d", calls)
	}
	if firedAt.Sub(lastMsgAt) < 8*tick {
		t.Fatalf("fired too early after last message: elapsed=%v", firedAt.Sub(lastMsgAt))
	}
	var cnt int
	_ = srv.pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders WHERE customer_id=$1 AND deadline_at IS NOT NULL`, cust).Scan(&cnt)
	if cnt != 2 {
		t.Fatalf("expected 2 drafts created with shared deadline from combined batch, got %d", cnt)
	}
}
