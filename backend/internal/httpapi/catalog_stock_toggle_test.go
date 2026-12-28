package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCatalogStockToggleAndOutOfStockAI(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	srv.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed %d: %s", loginRec.Code, loginRec.Body.String())
	}
	cookies := loginRec.Result().Cookies()
	doAuthed := func(method, path string, bodyBytes []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, bytes.NewReader(bodyBytes))
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	// Run migration 0024 TWICE to verify idempotency.
	migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0024_service_inactive_reason.sql"))
	if err != nil {
		t.Fatalf("read migration 0024: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0024 run %d: %v", run, err)
		}
	}

	// Ensure CEK-ITHENTICATE and CEK-TURNITIN exist for this test.
	var createdSvcIDs []uuid.UUID
	ensureSvc := func(code, name, cat, skill, unit string, price int64) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id); err == nil {
			return id
		}
		id = uuid.New()
		if _, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, description)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,1,0,TRUE,TRUE,'Test service')
		`, id, brandID, code, name, cat, skill, unit, price); err != nil {
			t.Fatalf("insert service %s: %v", code, err)
		}
		createdSvcIDs = append(createdSvcIDs, id)
		return id
	}
	ithID := ensureSvc("CEK-ITHENTICATE", "Cek iThenticate", "Pengecekan Plagiasi & AI", "turnitin", "dokumen", 25000)
	_ = ensureSvc("CEK-TURNITIN", "Cek Turnitin", "Pengecekan Plagiasi & AI", "turnitin", "dokumen", 10000)

	var origActive bool
	var origReason string
	_ = pool.QueryRow(ctx, `SELECT is_active, COALESCE(inactive_reason,'') FROM services WHERE id=$1`, ithID).Scan(&origActive, &origReason)

	dev := "dev-stk-" + uuid.NewString()[:4]
	custPhone := "6287700009911"
	custJID := custPhone + "@s.whatsapp.net"
	custID, convID := uuid.New(), uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Klien Stok','st')`, custID, brandID, custJID, custPhone)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, dev, custID)

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		_, _ = pool.Exec(ctx, `UPDATE services SET is_active=$2, inactive_reason=$3 WHERE id=$1`, ithID, origActive, origReason)
		for _, id := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
	})

	// 1. Deactivate Cek iThenticate with reason via PUT /api/v1/services/{id}
	body, _ := json.Marshal(map[string]any{
		"is_active":       false,
		"inactive_reason": "slot habis sampai besok",
	})
	rw := doAuthed(http.MethodPut, "/api/v1/services/"+ithID.String(), body)
	if rw.Code != http.StatusOK {
		t.Fatalf("PUT deactivate service returned %d: %s", rw.Code, rw.Body.String())
	}

	// Verify GET /api/v1/services returns is_active=false and inactive_reason
	gRw := doAuthed(http.MethodGet, "/api/v1/services?brand_id="+brandID.String(), nil)
	if gRw.Code != http.StatusOK {
		t.Fatalf("GET services returned %d: %s", gRw.Code, gRw.Body.String())
	}
	var listResp struct {
		Items []struct {
			ID             string `json:"id"`
			IsActive       bool   `json:"is_active"`
			InactiveReason string `json:"inactive_reason"`
		} `json:"items"`
	}
	if err := json.Unmarshal(gRw.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal GET services: %v", err)
	}
	foundInList := false
	for _, it := range listResp.Items {
		if it.ID == ithID.String() {
			foundInList = true
			if it.IsActive || it.InactiveReason != "slot habis sampai besok" {
				t.Fatalf("expected inactive with reason, got %+v", it)
			}
		}
	}
	if !foundInList {
		t.Fatalf("Cek iThenticate not found in GET /api/v1/services")
	}

	// 2. Verify loadAIServiceCatalog explicitly flags STOK KOSONG / NONAKTIF + reason
	aiCatalog := srv.loadAIServiceCatalog(ctx, brandID)
	foundFlag := false
	for _, line := range aiCatalog {
		if strings.Contains(line, "Cek iThenticate") &&
			strings.Contains(line, "STOK KOSONG / NONAKTIF") &&
			strings.Contains(line, "slot habis sampai besok") {
			foundFlag = true
			break
		}
	}
	if !foundFlag {
		t.Fatalf("expected loadAIServiceCatalog to flag Cek iThenticate out of stock, got=%+v", aiCatalog)
	}

	// 3. Stage 1 client inquiry for inactive service -> 0 new orders created, reply mentions kosong + reason + Turnitin alternative
	rOut, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, custJID, "Klien Stok", "STK-1", "Kak apakah ada cek ithenticate?", nil, true)
	if err != nil || !rOut.Handled || rOut.Intent != "service_out_of_stock" {
		t.Fatalf("expected service_out_of_stock handled, got res=%+v err=%v", rOut, err)
	}
	lowReply := strings.ToLower(rOut.ReplyText)
	if !strings.Contains(lowReply, "kosong") || !strings.Contains(lowReply, "slot habis sampai besok") || !strings.Contains(lowReply, "turnitin") {
		t.Fatalf("expected reply to mention kosong + reason + Turnitin alternative, got %q", rOut.ReplyText)
	}
	var ordCount int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM orders WHERE conversation_id=$1`, convID).Scan(&ordCount)
	if ordCount != 0 {
		t.Fatalf("expected 0 new orders for out-of-stock service, got %d", ordCount)
	}

	// 4. Existing order created before deactivation MUST continue normally (not blocked!)
	existingOrd := uuid.New()
	existingCode := "ORD-STK-" + strings.ToUpper(existingOrd.String()[:4])
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (
			id, brand_id, customer_id, conversation_id, service_id, order_code, title,
			status, payment_status, total_amount, discount_amount, net_amount,
			dp_percent, dp_amount, paid_amount, remaining_amount,
			agent_stage, missing_fields, open_questions, summary_version, client_confirmed_summary_version
		) VALUES (
			$1,$2,$3,$4,$5,$6,'Cek iThenticate Lama',
			'draft','unpaid',25000,0,25000,
			100,25000,0,25000,
			'GALI_KEBUTUHAN','[]'::jsonb,'[]'::jsonb,1,1
		)
	`, existingOrd, brandID, custID, convID, ithID, existingCode); err != nil {
		t.Fatalf("insert existing order: %v", err)
	}
	rOld, err := srv.attemptAtomicDPOffer(ctx, brandID, convID, existingOrd, existingCode, dev, custJID, "Klien Stok", "STK-OLD", nil, 25000, true)
	if err != nil || rOld.Stage != StageMenungguSetujuDP {
		t.Fatalf("existing order should NOT be blocked when service deactivated; res=%+v err=%v", rOld, err)
	}

	// 5. Re-activate Cek iThenticate -> available for matching again!
	reBody, _ := json.Marshal(map[string]any{"is_active": true, "inactive_reason": ""})
	rRw := doAuthed(http.MethodPut, "/api/v1/services/"+ithID.String(), reBody)
	if rRw.Code != http.StatusOK {
		t.Fatalf("PUT reactivate service returned %d: %s", rRw.Code, rRw.Body.String())
	}
	if _, code, _, price, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, "mau cek ithenticate"); !ok || !strings.EqualFold(code, "CEK-ITHENTICATE") || price != 25000 {
		t.Fatalf("expected CEK-ITHENTICATE matchable after reactivation, got ok=%v code=%q price=%d", ok, code, price)
	}
}
