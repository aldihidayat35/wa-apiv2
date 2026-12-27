package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/seed"
)

func uploadSimAsset(t *testing.T, tsURL string, cookie *http.Cookie, orderID, name string) string {
	t.Helper()
	resp := authedReq(t, http.MethodPost, tsURL+"/api/v1/orders/"+orderID+"/assets", cookie, map[string]any{
		"filename":          name,
		"mime_type":         "text/plain",
		"content_base64":    base64.StdEncoding.EncodeToString([]byte("hasil sintetis " + name)),
		"kind":              "worker_result",
		"is_worker_visible": true,
	})
	var out struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload %s expected 201, got %d", name, resp.StatusCode)
	}
	return out.ID
}

func TestSubmissionsQCRevisionsDeliveryLock_U05_U06_U07_U09_U14(t *testing.T) {
	_, pool, gw, _, ts := setupTestServer(t)
	ctx := context.Background()
	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)
	affCookie := loginAs(t, ts, "afilia.a@ping.local", seed.DevPassword)

	// Create DP-paid order Rp500.000 (DP 150.000 paid via real payment+allocation, remaining 350.000)
	ordID := uuid.New()
	_, err := pool.Exec(ctx, `
		INSERT INTO orders (id, order_code, customer_id, service_id, title, status, payment_status, total_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount)
		VALUES ($1, $2, $3, $4, 'QC Gate Test', 'active', 'dp_paid', 500000, 500000, 30, 150000, 150000, 350000)
	`, ordID, "ORD-QC-"+strings.ToUpper(ordID.String()[:5]), seed.CustP01ID, seed.ServiceVideoID)
	if err != nil {
		t.Fatalf("insert qc order: %v", err)
	}
	dpPayID := uuid.New()
	_, _ = pool.Exec(ctx, `
		INSERT INTO payments (id, order_id, provider, provider_tx_ref, amount, currency, status)
		VALUES ($1, $2, 'simulator', $3, 150000, 'IDR', 'verified')
	`, dpPayID, ordID, "TX-DP-"+dpPayID.String()[:8])
	_, _ = pool.Exec(ctx, `
		INSERT INTO allocations (id, payment_id, order_id, allocated_amount)
		VALUES ($1, $2, $3, 150000)
	`, uuid.New(), dpPayID, ordID)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM deliveries WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM allocations WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM payments WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE id=$1`, ordID)
		gw.ResetFileOutcomes()
	})

	// Test 21-file rejection (DEL-02)
	tooMany := make([]map[string]any, 21)
	for i := range tooMany {
		tooMany[i] = map[string]any{"asset_id": uuid.NewString()}
	}
	r21 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/submissions", ownerCookie, map[string]any{"files": tooMany})
	r21.Body.Close()
	if r21.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for 21 files, got %d", r21.StatusCode)
	}

	// Upload v1 asset & submit -> owner requests revision (U06)
	a1 := uploadSimAsset(t, ts.URL, ownerCookie, ordID.String(), "draft-v1.txt")
	sub1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/submissions", ownerCookie, map[string]any{
		"notes": "Versi 1", "files": []map[string]any{{"asset_id": a1, "sort_order": 1}},
	})
	var s1 struct{ SubmissionID string `json:"submission_id"` }
	_ = json.NewDecoder(sub1.Body).Decode(&s1)
	sub1.Body.Close()

	// Affiliate cannot download order asset (U16)
	affDl := authedReq(t, http.MethodGet, ts.URL+"/api/v1/assets/"+a1+"/download", affCookie, nil)
	affDl.Body.Close()
	if affDl.StatusCode != http.StatusForbidden {
		t.Fatalf("affiliate download expected 403, got %d", affDl.StatusCode)
	}

	rev1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/reviews", ownerCookie, map[string]any{
		"submission_id": s1.SubmissionID, "decision": "revision_requested", "notes": "Perbaiki intro",
	})
	rev1.Body.Close()
	if rev1.StatusCode != 200 {
		t.Fatalf("revision review expected 200, got %d", rev1.StatusCode)
	}

	// Upload 3 final files for v2 & submit
	f1 := uploadSimAsset(t, ts.URL, ownerCookie, ordID.String(), "final-1.txt")
	f2 := uploadSimAsset(t, ts.URL, ownerCookie, ordID.String(), "final-2.txt")
	f3 := uploadSimAsset(t, ts.URL, ownerCookie, ordID.String(), "final-3.txt")
	sub2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/submissions", ownerCookie, map[string]any{
		"notes": "Versi 2 final",
		"files": []map[string]any{
			{"asset_id": f1, "sort_order": 1},
			{"asset_id": f2, "sort_order": 2},
			{"asset_id": f3, "sort_order": 3},
		},
	})
	var s2 struct{ SubmissionID string `json:"submission_id"` }
	_ = json.NewDecoder(sub2.Body).Decode(&s2)
	sub2.Body.Close()

	// Approve v2 BEFORE settlement (U07) -> settlement invoice created & deliveries LOCKED!
	apv := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/reviews", ownerCookie, map[string]any{
		"submission_id": s2.SubmissionID, "decision": "approved", "notes": "OK",
	})
	var apvRes map[string]any
	_ = json.NewDecoder(apv.Body).Decode(&apvRes)
	apv.Body.Close()
	if apvRes["delivery_locked"] != true || apvRes["settlement_invoice"] == "" {
		t.Fatalf("expected locked delivery + settlement invoice, got %v", apvRes)
	}
	setInv := apvRes["settlement_invoice"].(string)

	// Attempting manual deliver before paid_full must fail with 409 (U07)
	prem := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/deliver", ownerCookie, nil)
	prem.Body.Close()
	if prem.StatusCode != http.StatusConflict {
		t.Fatalf("deliver before settlement expected 409, got %d", prem.StatusCode)
	}

	// U14: Gateway offline when settlement is paid -> payment saved, delivery stays queued!
	gw.SetOnline(false, "U14 outage")
	paySet := authedReq(t, http.MethodPost, ts.URL+"/api/v1/simulator/payments/webhook", ownerCookie, map[string]any{
		"invoice_code": setInv, "amount": 350000, "currency": "IDR", "status": "paid",
	})
	var payRes map[string]any
	_ = json.NewDecoder(paySet.Body).Decode(&payRes)
	paySet.Body.Close()
	if payRes["payment_status"] != "paid_full" {
		t.Fatalf("expected paid_full despite offline gateway, got %v", payRes)
	}

	// Restore gateway & configure U09: file #2 fails definitively
	gw.SetOnline(true, "")
	gw.ResetFileOutcomes()
	gw.SetFileOutcome(2, "uncertain")

	del1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+ordID.String()+"/deliver", ownerCookie, nil)
	var d1Res map[string]any
	_ = json.NewDecoder(del1.Body).Decode(&d1Res)
	del1.Body.Close()
	if d1Res["sent_count"] != float64(2) || d1Res["uncertain_count"] != float64(1) || d1Res["order_closed"] != false {
		t.Fatalf("expected 2 sent, 1 uncertain, order NOT closed, got %v", d1Res)
	}

	// Reconcile the uncertain delivery as delivered -> order closes cleanly!
	var uncID string
	_ = pool.QueryRow(ctx, `SELECT id FROM deliveries WHERE order_id=$1 AND status='needs_reconciliation'`, ordID).Scan(&uncID)
	rec := authedReq(t, http.MethodPost, ts.URL+"/api/v1/deliveries/"+uncID+"/reconcile", ownerCookie, map[string]any{"action": "mark_sent"})
	var recRes map[string]any
	_ = json.NewDecoder(rec.Body).Decode(&recRes)
	rec.Body.Close()
	if recRes["order_closed"] != true {
		t.Fatalf("expected order closed after reconciling final file, got %v", recRes)
	}
}

func TestAffiliateFirstRepeatAndRefund_U11_V11(t *testing.T) {
	_, pool, _, _, ts := setupTestServer(t)
	ctx := context.Background()
	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	// Fresh customer attributed to Affiliate A
	custID := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, wa_jid, phone, name, referred_by_affiliate_id) VALUES ($1,$2,'+6289990001','P03 Test',$3)`,
		custID, fmt.Sprintf("628999%d@s.whatsapp.net", time.Now().UnixNano()), seed.AffiliateAAccID)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM wallet_entries WHERE order_id IN (SELECT id FROM orders WHERE customer_id=$1)`, custID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM commissions WHERE order_id IN (SELECT id FROM orders WHERE customer_id=$1)`, custID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM refunds WHERE order_id IN (SELECT id FROM orders WHERE customer_id=$1)`, custID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM allocations WHERE order_id IN (SELECT id FROM orders WHERE customer_id=$1)`, custID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM payments WHERE order_id IN (SELECT id FROM orders WHERE customer_id=$1)`, custID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE customer_id=$1`, custID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM customers WHERE id=$1`, custID)
	})

	// Create 3 orders of Rp1.000.000 each (expected: first=Rp50k, repeat1=Rp25k, repeat2=Rp25k => Rp100k!)
	makePaidOrder := func(title string) (string, string) {
		r := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders", ownerCookie, map[string]any{
			"customer_id": custID, "title": title, "custom_total": 1000000, "dp_percent": 30,
		})
		var o struct {
			ID      string `json:"id"`
			QuoteID string `json:"quote_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&o)
		r.Body.Close()
		authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/approve-price", ownerCookie, map[string]any{"scope": title, "subtotal": 1000000, "dp_percent": 30}).Body.Close()
		inv := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/invoices", ownerCookie, map[string]any{"invoice_type": "dp"})
		var iv struct{ InvoiceCode string `json:"invoice_code"` }
		_ = json.NewDecoder(inv.Body).Decode(&iv)
		inv.Body.Close()
		pay := authedReq(t, http.MethodPost, ts.URL+"/api/v1/simulator/payments/webhook", ownerCookie, map[string]any{
			"invoice_code": iv.InvoiceCode, "amount": 300000, "currency": "IDR", "status": "paid",
		})
		var pr struct{ PaymentID string `json:"payment_id"` }
		_ = json.NewDecoder(pay.Body).Decode(&pr)
		pay.Body.Close()
		return o.ID, pr.PaymentID
	}

	o1, _ := makePaidOrder("First Order")
	o2, _ := makePaidOrder("Repeat Order 1")
	o3, p3 := makePaidOrder("Repeat Order 2")

	var sum int64
	_ = pool.QueryRow(ctx, `SELECT COALESCE(SUM(computed_amount),0)::bigint FROM commissions WHERE order_id IN ($1,$2,$3)`, o1, o2, o3).Scan(&sum)
	if sum != 100000 {
		t.Fatalf("expected P03 commissions 50k+25k+25k=100000, got %d", sum)
	}

	// V11: Refund order 3 -> commission reversed once
	rf := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o3+"/refunds", ownerCookie, map[string]any{
		"payment_id": p3, "amount": 300000, "reason": "Uji refund V11",
	})
	rf.Body.Close()
	if rf.StatusCode != http.StatusCreated {
		t.Fatalf("refund expected 201, got %d", rf.StatusCode)
	}
	var c3Status string
	_ = pool.QueryRow(ctx, `SELECT status FROM commissions WHERE order_id=$1`, o3).Scan(&c3Status)
	if c3Status != "reversed" {
		t.Fatalf("expected commission status reversed after refund, got %s", c3Status)
	}
}

func TestConcurrentWithdrawalsAndDoubleClickSucceed_U12_U13_U16(t *testing.T) {
	_, pool, _, _, ts := setupTestServer(t)
	ctx := context.Background()
	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)
	affACookie := loginAs(t, ts, "afilia.a@ping.local", seed.DevPassword)

	// Give Affiliate A exact Rp100.000 available balance for isolated test
	seedEntry := uuid.New()
	_, _ = pool.Exec(ctx, `INSERT INTO wallet_entries (id, affiliate_id, bucket, delta_amount, entry_type, reason) VALUES ($1,$2,'available',100000,'test_credit','U12 test')`, seedEntry, seed.AffiliateAAccID)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM wallet_entries WHERE affiliate_id=$1 AND (id=$2 OR withdrawal_id IN (SELECT id FROM withdrawals WHERE idempotency_key LIKE 'U12-%'))`, seed.AffiliateAAccID, seedEntry)
		_, _ = pool.Exec(context.Background(), `DELETE FROM withdrawals WHERE idempotency_key LIKE 'U12-%'`)
	})

	// U12: Two parallel withdrawals of Rp70.000 each against Rp100.000 available -> exact 1 wins (201), 1 conflicts (409)!
	var wg sync.WaitGroup
	codes := make([]int, 2)
	wdIDs := make([]string, 2)
	sfx := time.Now().UnixNano()
	wg.Add(2)
	for i := 0; i < 2; i++ {
		i := i
		go func() {
			defer wg.Done()
			r := authedReq(t, http.MethodPost, ts.URL+"/api/v1/withdrawals", affACookie, map[string]any{
				"amount": 70000, "idempotency_key": fmt.Sprintf("U12-%d-%d", sfx, i),
			})
			codes[i] = r.StatusCode
			var body struct{ ID string `json:"id"` }
			_ = json.NewDecoder(r.Body).Decode(&body)
			wdIDs[i] = body.ID
			r.Body.Close()
		}()
	}
	wg.Wait()

	wins, conflicts := 0, 0
	var winID string
	for i, c := range codes {
		if c == http.StatusCreated {
			wins++
			winID = wdIDs[i]
		} else if c == http.StatusConflict {
			conflicts++
		}
	}
	if wins != 1 || conflicts != 1 {
		t.Fatalf("expected 1 win (201) + 1 conflict (409) for parallel withdrawals, got %v", codes)
	}

	// U13: Owner clicks succeed twice -> idempotent, exactly 1 paid_out entry of Rp70.000!
	s1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/withdrawals/"+winID+"/process", ownerCookie, map[string]any{"action": "succeed", "transfer_ref": "BCA-REF-001"})
	s1.Body.Close()
	s2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/withdrawals/"+winID+"/process", ownerCookie, map[string]any{"action": "succeed", "transfer_ref": "BCA-REF-001"})
	var s2Body map[string]any
	_ = json.NewDecoder(s2.Body).Decode(&s2Body)
	s2.Body.Close()
	if s1.StatusCode != 200 || s2.StatusCode != 200 || s2Body["idempotent"] != true {
		t.Fatalf("expected idempotent double succeed, got %d / %d %v", s1.StatusCode, s2.StatusCode, s2Body)
	}
	var paidOutCnt int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM wallet_entries WHERE withdrawal_id=$1 AND bucket='paid_out'`, winID).Scan(&paidOutCnt)
	if paidOutCnt != 1 {
		t.Fatalf("expected exactly 1 paid_out ledger entry, got %d", paidOutCnt)
	}
}

func TestSchedulesCancelOnPaidAndReportsTimezone_U15_V12(t *testing.T) {
	_, pool, _, _, ts := setupTestServer(t)
	ctx := context.Background()
	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	// Schedule payment reminder for OrderP02A (already paid_full)
	sch := authedReq(t, http.MethodPost, ts.URL+"/api/v1/schedules", ownerCookie, map[string]any{
		"order_id": seed.OrderP02AID, "schedule_type": "payment_reminder", "message": "Mohon lunasi",
		"run_at": time.Now().UTC().Add(-1 * time.Minute),
	})
	var sOut struct{ ID string `json:"id"` }
	_ = json.NewDecoder(sch.Body).Decode(&sOut)
	sch.Body.Close()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM schedules WHERE id=$1`, sOut.ID)
	})

	run := authedReq(t, http.MethodPost, ts.URL+"/api/v1/schedules/run-due", ownerCookie, map[string]any{})
	run.Body.Close()

	var st string
	_ = pool.QueryRow(ctx, `SELECT status FROM schedules WHERE id=$1`, sOut.ID).Scan(&st)
	if st != "cancelled" {
		t.Fatalf("U15 expected payment_reminder cancelled for paid_full order, got %s", st)
	}

	// V12: Reports summary returns timezone Asia/Jakarta & non-negative totals
	rep := authedReq(t, http.MethodGet, ts.URL+"/api/v1/reports/summary", ownerCookie, nil)
	var repOut map[string]any
	_ = json.NewDecoder(rep.Body).Decode(&repOut)
	rep.Body.Close()
	if rep.StatusCode != 200 || repOut["timezone"] != "Asia/Jakarta" {
		t.Fatalf("V12 report failed: %d %v", rep.StatusCode, repOut)
	}
}
