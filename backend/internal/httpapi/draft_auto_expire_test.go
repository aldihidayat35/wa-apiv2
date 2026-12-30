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

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

func TestDraftAutoExpireAndSoftResetRecall(t *testing.T) {
	srv, pool, baseGW, _, _ := setupTestServer(t)
	recGW := &recordingTestGateway{WhatsAppGateway: baseGW}
	srv.gw = recGW
	ctx := context.Background()
	brandID := srv.ensureDefaultBrand(ctx)

	var prevEnabled, prevHours []byte
	hadEnabled := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='ai_draft_auto_expire_enabled'`).Scan(&prevEnabled) == nil
	hadHours := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='ai_draft_auto_expire_hours'`).Scan(&prevHours) == nil

	var ownerID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM users WHERE role='owner' AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`).Scan(&ownerID); err != nil {
		t.Fatalf("find owner user: %v", err)
	}
	principal := &auth.Principal{UserID: ownerID, Role: "owner", FullName: "Owner Uji", Email: "owner-dae@test.local"}

	dev := "dev-dae-" + uuid.NewString()[:4]
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)

	var convIDs, custIDs, orderIDs []uuid.UUID
	newChat := func(name string) (uuid.UUID, uuid.UUID, string) {
		phone := fmt.Sprintf("62815%08d", time.Now().UnixNano()%100000000)
		jid := phone + "@s.whatsapp.net"
		cid, cvid := uuid.New(), uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,$5,'da')`, cid, brandID, jid, phone, name)
		_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, cvid, brandID, dev, cid)
		custIDs = append(custIDs, cid)
		convIDs = append(convIDs, cvid)
		return cid, cvid, jid
	}

	t.Cleanup(func() {
		srv.dndNowFn = nil
		for _, oid := range orderIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM dp_verification_requests WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id=$1`, oid)
			_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, oid)
		}
		for _, cvid := range convIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM conversation_pending_clarifications WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, cvid)
			_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, cvid)
		}
		for _, cid := range custIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, cid)
		}
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		if hadEnabled {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='ai_draft_auto_expire_enabled'`, string(prevEnabled))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='ai_draft_auto_expire_enabled'`)
		}
		if hadHours {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='ai_draft_auto_expire_hours'`, string(prevHours))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='ai_draft_auto_expire_hours'`)
		}
	})

	putSettings := func(body map[string]any) map[string]any {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPut, "/api/v1/ai/settings", bytes.NewReader(b))
		req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
		rec := httptest.NewRecorder()
		srv.handleUpdateAISettings(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("PUT /ai/settings status=%d body=%s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}

	// Ensure default ON · 24h via API
	resSet := putSettings(map[string]any{"draft_auto_expire_enabled": true, "draft_auto_expire_hours": 24})
	if resSet["draft_auto_expire_enabled"] != true || int(resSet["draft_auto_expire_hours"].(float64)) != 24 {
		t.Fatalf("unexpected settings response: %+v", resSet)
	}

	now := time.Now().UTC()
	srv.dndNowFn = func() time.Time { return now }

	// 1. Stale unrecorded draft (>24h inactive) + pending invoice + pending clarification + active recorded order
	c1, cv1, _ := newChat("Klien Stale Draft")
	staleDraftID := uuid.New()
	recentDraftID := uuid.New()
	verifyDraftID := uuid.New()
	activeOrdID := uuid.New()
	orderIDs = append(orderIDs, staleDraftID, recentDraftID, verifyDraftID, activeOrdID)

	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, updated_at, created_at)
		VALUES ($1,$2,$3,$4,$5,'Makalah Stale','draft','unpaid',25000,0,25000,30,10000,0,25000,'MENUNGGU_BAYAR_DP',FALSE,$6,$6)
	`, staleDraftID, brandID, cv1, "DRAFT-STALE-"+staleDraftID.String()[:4], c1, now.Add(-26*time.Hour)); err != nil {
		t.Fatalf("insert stale draft: %v", err)
	}
	_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, cv1, staleDraftID)

	invStaleID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,'dp',10000,'IDR','pending','qris_manual_acc','http://127.0.0.1/pay',NOW()+interval '24h')
	`, invStaleID, brandID, staleDraftID, "INV-STALE-"+uuid.NewString()[:4])

	clarID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO conversation_pending_clarifications (id, brand_id, conversation_id, customer_id, action_intent, question_text, status)
		VALUES ($1,$2,$3,$4,'new_order','Mau lanjut makalah?','pending')
	`, clarID, brandID, cv1, c1)

	// Pre-reset draft message inside cv1
	_, _ = pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, direction, origin, body, gateway_message_id, sent_at)
		VALUES ($1,$2,'inbound','customer','Kak mau order makalah tentang manajemen',$3,$4)
	`, uuid.New(), cv1, "DAE-OLD-1", now.Add(-26*time.Hour))

	// Active recorded order (>24h old) on same customer MUST survive & remain visible to AI!
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, recorded_at, updated_at, created_at)
		VALUES ($1,$2,$3,$4,$5,'PPT Aktif','active','dp_paid',35000,0,35000,30,10000,10000,25000,'DIPROSES',TRUE,$6,$6,$6)
	`, activeOrdID, brandID, cv1, "ORD-ACT-"+activeOrdID.String()[:4], c1, now.Add(-30*time.Hour)); err != nil {
		t.Fatalf("insert active order: %v", err)
	}

	// 2. Recent draft (<24h inactive) MUST NOT expire
	c2, cv2, _ := newChat("Klien Recent Draft")
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, updated_at, created_at)
		VALUES ($1,$2,$3,$4,$5,'Artikel Baru','draft','unpaid',65000,0,65000,30,20000,0,65000,'GALI_KEBUTUHAN',FALSE,$6,$6)
	`, recentDraftID, brandID, cv2, "DRAFT-REC-"+recentDraftID.String()[:4], c2, now.Add(-10*time.Hour)); err != nil {
		t.Fatalf("insert recent draft: %v", err)
	}

	// 3. Stale draft waiting Owner ACC MUST NOT expire
	c3, cv3, _ := newChat("Klien Verify Draft")
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, updated_at, created_at)
		VALUES ($1,$2,$3,$4,$5,'Cek Turnitin','draft','unpaid',10000,0,10000,100,10000,0,10000,'MENUNGGU_VERIFIKASI_OWNER',FALSE,$6,$6)
	`, verifyDraftID, brandID, cv3, "DRAFT-VER-"+verifyDraftID.String()[:4], c3, now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("insert verify draft: %v", err)
	}

	recGW.reset()
	// Run sweep scoped to our 3 conversations (avoid mutating unrelated fixture rows in local test DB)
	exp1 := srv.expireStaleOrderDrafts(ctx, &cv1)
	exp2 := srv.expireStaleOrderDrafts(ctx, &cv2)
	exp3 := srv.expireStaleOrderDrafts(ctx, &cv3)
	if exp1 != 1 || exp2 != 0 || exp3 != 0 {
		t.Fatalf("unexpected expiry counts: cv1=%d (want 1), cv2=%d (want 0), cv3=%d (want 0)", exp1, exp2, exp3)
	}

	// Verify silent (0 WA messages sent!)
	texts, files := recGW.snapshot()
	if len(texts) != 0 || len(files) != 0 {
		t.Fatalf("draft auto-expire MUST be silent, sent texts=%d files=%d", len(texts), len(files))
	}

	// Verify DB state of cv1
	var staleSt, invSt, clarSt string
	var resetAt *time.Time
	var activePtr *uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1`, staleDraftID).Scan(&staleSt)
	_ = pool.QueryRow(ctx, `SELECT status FROM invoices WHERE id=$1`, invStaleID).Scan(&invSt)
	_ = pool.QueryRow(ctx, `SELECT status FROM conversation_pending_clarifications WHERE id=$1`, clarID).Scan(&clarSt)
	_ = pool.QueryRow(ctx, `SELECT memory_reset_at, active_order_id FROM conversations WHERE id=$1`, cv1).Scan(&resetAt, &activePtr)
	if staleSt != "cancelled" || invSt != "cancelled" || clarSt != "cancelled" || resetAt == nil || activePtr != nil {
		t.Fatalf("unexpected stale cleanup: order=%s inv=%s clar=%s resetAt=%v activePtr=%v", staleSt, invSt, clarSt, resetAt, activePtr)
	}

	// Verify active recorded order survived
	var actSt string
	_ = pool.QueryRow(ctx, `SELECT status FROM orders WHERE id=$1`, activeOrdID).Scan(&actSt)
	if actSt != "active" {
		t.Fatalf("active recorded order must remain active, got %q", actSt)
	}

	// 4 & 5. Verify AI context isolation vs on-demand recall + active recorded order visibility
	normalHist := srv.loadClientHistoryContextForMessage(ctx, brandID, c1, cv1, "Halo kak mau buat PPT", nil)
	if normalHist.MemoryRecallActive {
		t.Fatalf("expected MemoryRecallActive=false for fresh message")
	}
	if len(normalHist.Messages) != 0 {
		t.Fatalf("expected 0 pre-reset draft messages on fresh turn, got %d", len(normalHist.Messages))
	}
	foundActiveOrd := false
	for _, po := range normalHist.PastOrders {
		if strings.HasPrefix(po.OrderCode, "ORD-ACT-") {
			foundActiveOrd = true
			break
		}
	}
	if !foundActiveOrd {
		t.Fatalf("expected active recorded order ORD-ACT-SAFE to stay visible to AI after soft-reset, got %+v", normalHist.PastOrders)
	}

	recallHist := srv.loadClientHistoryContextForMessage(ctx, brandID, c1, cv1, "Kak jadi lanjut yang kemarin ya, cek chat sebelumnya", nil)
	if !recallHist.MemoryRecallActive {
		t.Fatalf("expected MemoryRecallActive=true when client references previous chat/draft")
	}
	foundOldMsg := false
	for _, m := range recallHist.Messages {
		if strings.Contains(m.Body, "makalah tentang manajemen") {
			foundOldMsg = true
			break
		}
	}
	if !foundOldMsg {
		t.Fatalf("expected recall turn to include pre-reset draft message, got %+v", recallHist.Messages)
	}

	// 6. Toggle OFF skips expiry even for >24h draft
	putSettings(map[string]any{"draft_auto_expire_enabled": false, "draft_auto_expire_hours": 24})
	c4, cv4, _ := newChat("Klien Toggle Off")
	offDraftID := uuid.New()
	orderIDs = append(orderIDs, offDraftID)
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, conversation_id, order_code, customer_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount, agent_stage, is_recorded, updated_at, created_at)
		VALUES ($1,$2,$3,$4,$5,'Makalah Off','draft','unpaid',25000,0,25000,30,10000,0,25000,'GALI_KEBUTUHAN',FALSE,$6,$6)
	`, offDraftID, brandID, cv4, "DRAFT-OFF-"+offDraftID.String()[:4], c4, now.Add(-48*time.Hour)); err != nil {
		t.Fatalf("insert off draft: %v", err)
	}
	if exp4 := srv.expireStaleOrderDrafts(ctx, &cv4); exp4 != 0 {
		t.Fatalf("expected 0 expired when draft_auto_expire_enabled=false, got %d", exp4)
	}
}
