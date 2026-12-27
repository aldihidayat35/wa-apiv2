package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/gateway"
)

func TestMultiBrandPRD17ModulesAndEscalations(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	// Helper to authenticate and make requests
	loginAs := func(email, password string) []*http.Cookie {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("login %s failed %d: %s", email, rec.Code, rec.Body.String())
		}
		return rec.Result().Cookies()
	}
	doReq := func(cookies []*http.Cookie, method, path string, body string, headers ...map[string]string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		for _, hm := range headers {
			for k, v := range hm {
				req.Header.Set(k, v)
			}
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	ownerCookies := loginAs("vera@ping.local", "DemoPassword123!")

	// --- Role Policy Check: 'manager' role MUST be rejected (400) ---
	mgrRec := doReq(ownerCookies, http.MethodPost, "/api/v1/users", `{"email":"mgr@test.local","password":"Password123!","full_name":"Mgr","role":"manager"}`)
	if mgrRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting manager role, got %d: %s", mgrRec.Code, mgrRec.Body.String())
	}

	// --- Modul 01 & 05: Create Brand A & Brand B + Brand B auto-appears in AI Agents ---
	mkBrand := func(name, color string) uuid.UUID {
		rec := doReq(ownerCookies, http.MethodPost, "/api/v1/brands", fmt.Sprintf(`{"name":%q,"color_token":%q}`, name, color))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create brand %s failed %d: %s", name, rec.Code, rec.Body.String())
		}
		var out struct{ ID uuid.UUID `json:"id"` }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.ID
	}
	brandA := mkBrand("Brand Uji A "+uuid.NewString()[:4], "mint")
	brandB := mkBrand("Brand Uji B "+uuid.NewString()[:4], "lilac")
	brandC := mkBrand("Brand Uji C Baru "+uuid.NewString()[:4], "lemon")
	t.Cleanup(func() {
		for _, bid := range []uuid.UUID{brandA, brandB, brandC} {
			_, _ = pool.Exec(context.Background(), `DELETE FROM ai_escalations WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM brand_automations WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM broadcasts WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM notifications WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM wallet_entries WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM commissions WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM assignments WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM conversations WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM customers WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM services WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM templates WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM commission_rules WHERE brand_id=$1`, bid)
			_, _ = pool.Exec(context.Background(), `DELETE FROM brands WHERE id=$1`, bid)
		}
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key='global_settings'`)
	})

	agRec := doReq(ownerCookies, http.MethodGet, "/api/v1/ai/agents", "")
	if agRec.Code != 200 || !strings.Contains(agRec.Body.String(), brandB.String()) {
		t.Fatalf("expected Brand B AI Agent to auto-appear in /ai/agents, got %d: %s", agRec.Code, agRec.Body.String())
	}

	// Rename Brand B keeps ID intact
	updRec := doReq(ownerCookies, http.MethodPut, "/api/v1/brands/"+brandB.String(), `{"name":"Brand Uji B Renamed"}`)
	if updRec.Code != 200 {
		t.Fatalf("rename brand B failed %d: %s", updRec.Code, updRec.Body.String())
	}

	// --- Modul 16: Create Worker A (only A) & Worker AB (A & B, then revoke A) ---
	createUser := func(email, role string, brandIDs []uuid.UUID, canCS bool) uuid.UUID {
		bJSON, _ := json.Marshal(brandIDs)
		rec := doReq(ownerCookies, http.MethodPost, "/api/v1/users", fmt.Sprintf(`{"email":%q,"password":"Password123!","full_name":%q,"role":%q,"brand_ids":%s,"can_cs":%v}`, email, email, role, string(bJSON), canCS))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create user %s failed %d: %s", email, rec.Code, rec.Body.String())
		}
		var out struct{ ID uuid.UUID `json:"id"` }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.ID
	}
	emailWA := "wa-" + uuid.NewString()[:6] + "@test.local"
	emailWAB := "wab-" + uuid.NewString()[:6] + "@test.local"
	workerAID := createUser(emailWA, "worker", []uuid.UUID{brandA}, false)
	workerABID := createUser(emailWAB, "worker", []uuid.UUID{brandA, brandB}, true)
	_, _ = pool.Exec(ctx, `INSERT INTO worker_skills (user_id, skill_code) VALUES ($1,'umum'),($2,'umum') ON CONFLICT DO NOTHING`, workerAID, workerABID)
	workerACookies := loginAs(emailWA, "Password123!")
	workerABCookies := loginAs(emailWAB, "Password123!")

	// --- Modul 04: Catalog isolation (same product code/name, independent price) ---
	mkSvc := func(bid uuid.UUID, price int64) uuid.UUID {
		rec := doReq(ownerCookies, http.MethodPost, "/api/v1/services", fmt.Sprintf(`{"brand_id":%q,"code":"PAKET1","name":"Paket Standar","category":"umum","skill_required":"umum","base_price":%d}`, bid, price))
		if rec.Code != http.StatusCreated {
			t.Fatalf("create service failed %d: %s", rec.Code, rec.Body.String())
		}
		var out struct{ ID uuid.UUID `json:"id"` }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.ID
	}
	svcA := mkSvc(brandA, 100000)
	svcB := mkSvc(brandB, 200000)
	_ = doReq(ownerCookies, http.MethodPut, "/api/v1/services/"+svcA.String(), `{"base_price":150000}`)
	var priceB int64
	_ = pool.QueryRow(ctx, `SELECT base_price FROM services WHERE id=$1`, svcB).Scan(&priceB)
	if priceB != 200000 {
		t.Fatalf("expected Brand B service price to remain 200000 after Brand A edit, got %d", priceB)
	}

	// --- Modul 14: Map Devices (Brand A has devA1 & devA2; Brand B has devB1) ---
	devA1, devA2, devB1 := "dev-a1-"+uuid.NewString()[:4], "dev-a2-"+uuid.NewString()[:4], "dev-b1-"+uuid.NewString()[:4]
	for _, m := range []struct{ dev string; bid uuid.UUID }{{devA1, brandA}, {devA2, brandA}, {devB1, brandB}} {
		rec := doReq(ownerCookies, http.MethodPut, "/api/v1/gowa/devices/"+m.dev+"/brand", fmt.Sprintf(`{"brand_id":%q}`, m.bid))
		if rec.Code != 200 {
			t.Fatalf("assign device %s failed %d: %s", m.dev, rec.Code, rec.Body.String())
		}
	}

	// --- Modul 03: Template isolation (Brand A template rejected on Brand B device!) ---
	origGW := srv.gw
	var mu sync.Mutex
	sentTexts := make([]string, 0)
	sentTo := make([]string, 0)
	sentDevs := make([]string, 0)
	var failFirstCount int
	mockGOWA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path == "/send/message" && r.Method == http.MethodPost {
			var p map[string]any
			_ = json.NewDecoder(r.Body).Decode(&p)
			if failFirstCount > 0 {
				failFirstCount--
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte(`{"error":"transient_error"}`))
				return
			}
			sentDevs = append(sentDevs, r.Header.Get("X-Device-Id"))
			sentTo = append(sentTo, fmt.Sprint(p["phone"]))
			sentTexts = append(sentTexts, fmt.Sprint(p["message"]))
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"results":{"message_id":"GOWA-MSG-` + uuid.NewString()[:6] + `"}}`))
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"results":{"data":[]}}`))
	}))
	defer mockGOWA.Close()
	srv.gw = gateway.NewLiveGOWAGateway(mockGOWA.URL, "", "", devA1)
	defer func() { srv.gw = origGW }()

	tplARec := doReq(ownerCookies, http.MethodPost, "/api/v1/templates", fmt.Sprintf(`{"brand_id":%q,"code":"PROMO_A","title":"Promo A","body":"Halo dari A"}`, brandA))
	if tplARec.Code != http.StatusCreated && tplARec.Code != http.StatusOK {
		t.Fatalf("create tpl A failed %d: %s", tplARec.Code, tplARec.Body.String())
	}
	var tplAOut struct{ ID uuid.UUID `json:"id"` }
	_ = json.Unmarshal(tplARec.Body.Bytes(), &tplAOut)

	crossSend := doReq(ownerCookies, http.MethodPost, "/api/v1/gowa/chats/628111@s.whatsapp.net/send-template", fmt.Sprintf(`{"device_id":%q,"template_id":%q}`, devB1, tplAOut.ID))
	if crossSend.Code != http.StatusForbidden {
		t.Fatalf("expected 403 sending Brand A template on Brand B device, got %d: %s", crossSend.Code, crossSend.Body.String())
	}

	// --- Modul 12: Same phone in Brand A & B -> separate customers & isolated internal notes ---
	sharedPhone := "6281234000999"
	sharedJID := sharedPhone + "@s.whatsapp.net"
	_, _, _ = srv.processWhatsAppEvent(ctx, waHookPayload{EventType: "message", GatewayAccount: devA2, GatewayMessageID: "M-A1-" + uuid.NewString()[:4], WAJID: sharedJID, Phone: sharedPhone, SenderName: "Pelanggan Bersama", Body: "Halo A2"})
	_, _, _ = srv.processWhatsAppEvent(ctx, waHookPayload{EventType: "message", GatewayAccount: devB1, GatewayMessageID: "M-B1-" + uuid.NewString()[:4], WAJID: sharedJID, Phone: sharedPhone, SenderName: "Pelanggan Bersama", Body: "Halo B1"})

	var custAID, custBID uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT id FROM customers WHERE brand_id=$1 AND wa_jid=$2`, brandA, sharedJID).Scan(&custAID)
	_ = pool.QueryRow(ctx, `SELECT id FROM customers WHERE brand_id=$1 AND wa_jid=$2`, brandB, sharedJID).Scan(&custBID)
	if custAID == uuid.Nil || custBID == uuid.Nil || custAID == custBID {
		t.Fatalf("expected distinct customer rows for same phone in Brand A & B, got A=%s B=%s", custAID, custBID)
	}
	_ = doReq(ownerCookies, http.MethodPatch, "/api/v1/customers/"+custAID.String()+"/notes", `{"internal_notes":"Rahasia Brand A"}`)
	custBGet := doReq(ownerCookies, http.MethodGet, "/api/v1/customers/"+custBID.String(), "")
	if strings.Contains(custBGet.Body.String(), "Rahasia Brand A") {
		t.Fatalf("Brand A internal note leaked into Brand B customer!")
	}

	// --- Modul 09: Reply to Brand A's 2nd device uses devA2! ---
	var convA2ID uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT id FROM conversations WHERE brand_id=$1 AND customer_id=$2`, brandA, custAID).Scan(&convA2ID)
	mu.Lock(); sentDevs = nil; sentTo = nil; sentTexts = nil; mu.Unlock()
	repRec := doReq(ownerCookies, http.MethodPost, "/api/v1/inbox/conversations/"+convA2ID.String()+"/messages", `{"body":"Balasan dari CS A2"}`)
	if repRec.Code != http.StatusCreated && repRec.Code != http.StatusOK {
		t.Fatalf("reply conv A2 failed %d: %s", repRec.Code, repRec.Body.String())
	}
	mu.Lock()
	if len(sentDevs) != 1 || sentDevs[0] != devA2 {
		mu.Unlock()
		t.Fatalf("expected reply to go out via receiving device %s, got %v", devA2, sentDevs)
	}
	mu.Unlock()

	// --- Modul 16: Revoke Brand A from Worker AB -> A rejected (403), B still works! ---
	revokeRec := doReq(ownerCookies, http.MethodPut, "/api/v1/users/"+workerABID.String()+"/brands", fmt.Sprintf(`{"brands":[{"brand_id":%q,"can_cs":true}]}`, brandB))
	if revokeRec.Code != 200 {
		t.Fatalf("revoke failed %d: %s", revokeRec.Code, revokeRec.Body.String())
	}
	staleA := doReq(workerABCookies, http.MethodGet, "/api/v1/inbox/conversations?brand_id="+brandA.String(), "")
	if staleA.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for revoked Brand A access, got %d", staleA.Code)
	}
	okB := doReq(workerABCookies, http.MethodGet, "/api/v1/inbox/conversations?brand_id="+brandB.String(), "")
	if okB.Code != 200 {
		t.Fatalf("expected 200 for retained Brand B access, got %d", okB.Code)
	}

	// --- Modul 06: Commission rates per brand (A=10% Rp10k, B=15% Rp15k on Rp100k each) ---
	_ = doReq(ownerCookies, http.MethodPost, "/api/v1/affiliates/rules", fmt.Sprintf(`{"brand_id":%q,"first_order_rate_bps":1000,"first_order_cap":0,"repeat_order_rate_bps":1000,"repeat_order_cap":0}`, brandA))
	_ = doReq(ownerCookies, http.MethodPost, "/api/v1/affiliates/rules", fmt.Sprintf(`{"brand_id":%q,"first_order_rate_bps":1500,"first_order_cap":0,"repeat_order_rate_bps":1500,"repeat_order_cap":0}`, brandB))
	var affID uuid.UUID
	_ = pool.QueryRow(ctx, `SELECT id FROM affiliate_accounts LIMIT 1`).Scan(&affID)
	ordAComm := uuid.New()
	ordBComm := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO orders (id, brand_id, order_code, customer_id, title, status, payment_status, total_amount, net_amount, paid_amount, remaining_amount, affiliate_id) VALUES ($1,$2,$3,$4,'Order A Comm','active','paid_full',100000,100000,100000,0,$5)`, ordAComm, brandA, "ORD-A-"+uuid.NewString()[:4], custAID, affID)
	_, _ = pool.Exec(ctx, `INSERT INTO orders (id, brand_id, order_code, customer_id, title, status, payment_status, total_amount, net_amount, paid_amount, remaining_amount, affiliate_id) VALUES ($1,$2,$3,$4,'Order B Comm','active','paid_full',100000,100000,100000,0,$5)`, ordBComm, brandB, "ORD-B-"+uuid.NewString()[:4], custBID, affID)
	tx, _ := pool.Begin(ctx)
	srv.maybeRecordPendingCommissionTx(ctx, tx, ordAComm, custAID)
	srv.maybeRecordPendingCommissionTx(ctx, tx, ordBComm, custBID)
	// Calling twice must NOT duplicate commission!
	srv.maybeRecordPendingCommissionTx(ctx, tx, ordAComm, custAID)
	_ = tx.Commit(ctx)
	var commA, commB int64
	_ = pool.QueryRow(ctx, `SELECT computed_amount FROM commissions WHERE order_id=$1`, ordAComm).Scan(&commA)
	_ = pool.QueryRow(ctx, `SELECT computed_amount FROM commissions WHERE order_id=$1`, ordBComm).Scan(&commB)
	if commA != 10000 || commB != 15000 {
		t.Fatalf("expected commissions A=10000 B=15000, got A=%d B=%d", commA, commB)
	}

	// --- Modul 08: Worker A denied on Order B / Job B ---
	jobBID := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO assignments (id, brand_id, order_id, executor_type, status, required_skill, worker_fee, public_summary) VALUES ($1,$2,$3,'worker','open','umum',50000,'Job B')`, jobBID, brandB, ordBComm)
	denyJobB := doReq(workerACookies, http.MethodGet, "/api/v1/jobs/"+jobBID.String(), "")
	if denyJobB.Code != http.StatusForbidden {
		t.Fatalf("expected 403 when Worker A opens Brand B job, got %d", denyJobB.Code)
	}

	// --- Modul 13: Export CSV scoped strictly to Brand A ---
	csvRec := doReq(ownerCookies, http.MethodGet, "/api/v1/reports/export?brand_id="+brandA.String(), "")
	if csvRec.Code != 200 || !strings.Contains(csvRec.Body.String(), "Order A Comm") || strings.Contains(csvRec.Body.String(), "Order B Comm") {
		t.Fatalf("CSV export leak or failure for Brand A: code=%d body=%s", csvRec.Code, csvRec.Body.String())
	}

	// --- Modul 10: Broadcast A excludes Brand B contacts AND owner WA number ---
	gSetRec := doReq(ownerCookies, http.MethodPut, "/api/v1/settings/global", `{"owner_wa_number":"08111111111","default_dp_percent":40,"escalation_max_retries":1}`)
	if gSetRec.Code != http.StatusOK {
		t.Fatalf("update global settings failed %d: %s", gSetRec.Code, gSetRec.Body.String())
	}
	ownerCustID := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name) VALUES ($1,$2,'628111111111@s.whatsapp.net','628111111111','Owner Internal')`, ownerCustID, brandA)
	bOnlyCustID := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name) VALUES ($1,$2,'628999777888@s.whatsapp.net','628999777888','Khusus B')`, bOnlyCustID, brandB)
	bcRec := doReq(ownerCookies, http.MethodPost, "/api/v1/broadcasts", fmt.Sprintf(`{"brand_id":%q,"name":"BC A","sender_device_id":%q,"body":"Promo khusus A","all_brand_customers":true}`, brandA, devA1))
	if bcRec.Code != http.StatusCreated {
		t.Fatalf("create broadcast A failed %d: %s", bcRec.Code, bcRec.Body.String())
	}
	var bcOut struct{ ID uuid.UUID `json:"id"` }
	_ = json.Unmarshal(bcRec.Body.Bytes(), &bcOut)
	bcDet := doReq(ownerCookies, http.MethodGet, "/api/v1/broadcasts/"+bcOut.ID.String(), "")
	if strings.Contains(bcDet.Body.String(), "628111111111") || strings.Contains(bcDet.Body.String(), "628999777888") {
		t.Fatalf("broadcast A leaked owner WA or Brand B customer: %s", bcDet.Body.String())
	}

	// --- Modul 11: Automation copy A -> B is independent ---
	auARec := doReq(ownerCookies, http.MethodPost, "/api/v1/automations", fmt.Sprintf(`{"brand_id":%q,"kind":"greeting","name":"Sapaan A","message_body":"Halo A"}`, brandA))
	var auAOut struct{ ID uuid.UUID `json:"id"` }
	_ = json.Unmarshal(auARec.Body.Bytes(), &auAOut)
	cpRec := doReq(ownerCookies, http.MethodPost, "/api/v1/automations/"+auAOut.ID.String()+"/copy", fmt.Sprintf(`{"target_brand_id":%q}`, brandB))
	if cpRec.Code != http.StatusCreated {
		t.Fatalf("copy automation failed %d: %s", cpRec.Code, cpRec.Body.String())
	}
	var cpOut struct{ ID uuid.UUID `json:"id"`; SenderDeviceID string `json:"sender_device_id"` }
	_ = json.Unmarshal(cpRec.Body.Bytes(), &cpOut)
	if cpOut.SenderDeviceID != devB1 {
		t.Fatalf("expected copied automation B to use Brand B device %s, got %q", devB1, cpOut.SenderDeviceID)
	}
	_ = doReq(ownerCookies, http.MethodPut, "/api/v1/automations/"+cpOut.ID.String(), `{"message_body":"Halo B Diubah"}`)
	var bodyA string
	_ = pool.QueryRow(ctx, `SELECT message_body FROM brand_automations WHERE id=$1`, auAOut.ID).Scan(&bodyA)
	if bodyA != "Halo A" {
		t.Fatalf("editing copied automation B altered source A! got %q", bodyA)
	}

	// --- Page 4 PRD: AI Escalation to Owner WA (empty warning, 1x retry success, idempotent no-dup) ---
	_ = doReq(ownerCookies, http.MethodPut, "/api/v1/settings/global", `{"owner_wa_number":"","default_dp_percent":40,"escalation_max_retries":1}`)
	escEmpty, _ := srv.triggerAIEscalation(ctx, escalationParams{BrandID: brandA, IdempotencyKey: "TEST-EMPTY-" + uuid.NewString(), ReasonCategory: "refund", Summary: "Minta refund"})
	if escEmpty.Status != "failed" {
		t.Fatalf("expected empty owner_wa_number escalation to fail safely, got %s", escEmpty.Status)
	}

	_ = doReq(ownerCookies, http.MethodPut, "/api/v1/settings/global", `{"owner_wa_number":"081299998888","default_dp_percent":40,"escalation_max_retries":1}`)
	mu.Lock(); sentDevs = nil; sentTo = nil; sentTexts = nil; failFirstCount = 1; mu.Unlock()
	escKey := "TEST-IDEMP-" + uuid.NewString()
	escOK, _ := srv.triggerAIEscalation(ctx, escalationParams{BrandID: brandA, DeviceID: devA1, IdempotencyKey: escKey, OrderCode: "ORD-A-1042", ReasonCategory: "refund", Summary: "Refund setelah batas waktu.", Question: "Bisa disetujui?"})
	if escOK.Status != "sent" || escOK.Attempts != 2 {
		t.Fatalf("expected escalation to retry once and succeed (attempts=2), got status=%s attempts=%d err=%s", escOK.Status, escOK.Attempts, escOK.LastError)
	}
	// Idempotency retry must NOT send a duplicate!
	_, _ = srv.triggerAIEscalation(ctx, escalationParams{BrandID: brandA, DeviceID: devA1, IdempotencyKey: escKey, ReasonCategory: "refund", Summary: "Refund setelah batas waktu."})
	mu.Lock()
	if len(sentTo) != 1 || sentTo[0] != "6281299998888@s.whatsapp.net" {
		mu.Unlock()
		t.Fatalf("expected exactly 1 escalation message to owner WA, got %v", sentTo)
	}
	mu.Unlock()

	// Ensure owner WA number is scrubbed from customer replies
	if got := sanitizeReplyNoOwnerNumber(ctx, srv, "Hubungi 081299998888 ya"); strings.Contains(got, "081299998888") {
		t.Fatalf("owner WA leaked in sanitized reply: %s", got)
	}

	// Ensure Brand C (new brand) has zero orders/revenue
	repC := doReq(ownerCookies, http.MethodGet, "/api/v1/reports/summary?brand_id="+brandC.String(), "")
	var repCData map[string]any
	_ = json.NewDecoder(bytes.NewReader(repC.Body.Bytes())).Decode(&repCData)
	if repCData["orders_count"].(float64) != 0 || repCData["cash_received_total"].(float64) != 0 {
		t.Fatalf("expected new Brand C to have zero activity, got %+v", repCData)
	}

	// Ensure AI Simulator detects refund escalation cleanly
	simOut, _ := ai.NewSimulatorProvider("glm-5.3-flash").GenerateDraft(ctx, ai.Request{CustomerName: "Budi", MessageText: "Saya minta refund pesanan ini"})
	if !simOut.NeedsEscalation || simOut.EscalationReason != "refund" {
		t.Fatalf("expected simulator to flag refund escalation, got %+v", simOut)
	}

	_ = time.Now()
}
