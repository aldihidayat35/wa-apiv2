package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func TestPRDUIEndpointsAndLiveMultipartDelivery(t *testing.T) {
	var sentTextCount, sentMultipartFileCount int
	var lastMultipartContentType string
	var lastMultipartFilename string

	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[{"id":"ad","phone_number":"6289529537100","display_name":"Aldi Hidayat","state":"logged_in"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/send/message":
			sentTextCount++
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":"SUCCESS","results":{"message_id":"MOCK-TXT-%d"}}`, sentTextCount)))
		case r.Method == http.MethodPost && r.URL.Path == "/send/file":
			lastMultipartContentType = r.Header.Get("Content-Type")
			if err := r.ParseMultipartForm(10 << 20); err == nil {
				if _, hdr, err := r.FormFile("file"); err == nil {
					lastMultipartFilename = hdr.Filename
					sentMultipartFileCount++
				}
			}
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":"SUCCESS","results":{"message_id":"MOCK-FILE-%d"}}`, sentMultipartFileCount)))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not_found"}`))
		}
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        time.Hour,
		UploadDir:         t.TempDir(),
		MaxUploadMB:       25,
		SimulationMode:    true,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      "ad",
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		AIDebounceSec:     5,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", "ad", "+62 895-2953-7100")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)
	workerRaniCookie := loginAs(t, ts, "rani@ping.local", seed.DevPassword)
	workerSariCookie := loginAs(t, ts, "sari@ping.local", seed.DevPassword)

	// 1. Create catalog service + v1 price snapshot
	svcCode := fmt.Sprintf("TST-%d", time.Now().UnixNano()%100000)
	sr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/services", ownerCookie, map[string]any{
		"code":           svcCode,
		"name":           "Layanan Uji PRD",
		"category":       "umum",
		"skill_required": "makalah",
		"unit":           "paket",
		"base_price":     400000,
		"duration_days":  3,
		"revision_limit": 2,
		"is_fixed_price": true,
	})
	var sRes struct{ ID string `json:"id"` }
	_ = json.NewDecoder(sr.Body).Decode(&sRes)
	sr.Body.Close()
	if sr.StatusCode != http.StatusCreated || sRes.ID == "" {
		t.Fatalf("expected 201 creating service, got %d", sr.StatusCode)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM price_versions WHERE service_id=$1`, sRes.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM services WHERE id=$1`, sRes.ID)
	})

	// 2. Create order with discount (400k - 50k = 350k, DP 40% = 140k)
	ordReq := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders", ownerCookie, map[string]any{
		"customer_id":     seed.CustP01ID,
		"service_id":      sRes.ID,
		"title":           "Order Uji End-to-End",
		"scope":           "Scope lengkap",
		"discount_amount": 50000,
		"dp_percent":      40,
	})
	var oRes struct {
		ID        string `json:"id"`
		NetAmount int64  `json:"net_amount"`
		DPAmount  int64  `json:"dp_amount"`
	}
	_ = json.NewDecoder(ordReq.Body).Decode(&oRes)
	ordReq.Body.Close()
	if ordReq.StatusCode != http.StatusCreated || oRes.NetAmount != 350000 || oRes.DPAmount != 140000 {
		t.Fatalf("unexpected create order response: %d %+v", ordReq.StatusCode, oRes)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE id=$1`, oRes.ID)
	})

	// 3. Create DP invoice, send via WA, and confirm manual payment -> order becomes active
	ir := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/invoices", ownerCookie, map[string]any{"invoice_type": "dp"})
	var invRes struct {
		ID     string `json:"id"`
		Amount int64  `json:"amount"`
	}
	_ = json.NewDecoder(ir.Body).Decode(&invRes)
	ir.Body.Close()
	if ir.StatusCode != http.StatusCreated || invRes.Amount != 140000 {
		t.Fatalf("expected DP invoice 140000, got %d %+v", ir.StatusCode, invRes)
	}

	swr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/invoices/"+invRes.ID+"/send-wa", ownerCookie, map[string]any{"message": "Tagihan DP Uji"})
	swr.Body.Close()
	if swr.StatusCode != http.StatusOK || sentTextCount != 1 {
		t.Fatalf("expected send-wa 200 and sentTextCount=1, got %d count=%d", swr.StatusCode, sentTextCount)
	}

	cmr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/invoices/"+invRes.ID+"/confirm-manual", ownerCookie, map[string]any{
		"amount":       140000,
		"transfer_ref": fmt.Sprintf("MAN-DP-%d", time.Now().UnixNano()),
		"notes":        "Bukti BCA diterima",
	})
	var cmBody struct {
		OrderStatus   string `json:"order_status"`
		PaymentStatus string `json:"payment_status"`
		Remaining     int64  `json:"remaining_amount"`
	}
	_ = json.NewDecoder(cmr.Body).Decode(&cmBody)
	cmr.Body.Close()
	if cmr.StatusCode != http.StatusOK || cmBody.OrderStatus != "active" || cmBody.PaymentStatus != "dp_paid" || cmBody.Remaining != 210000 {
		t.Fatalf("unexpected DP confirm-manual result: %d %+v", cmr.StatusCode, cmBody)
	}

	// 4. Publish job -> Worker Rani claims -> sees assets/submissions; Worker Sari denied (403)
	pr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/publish-job", ownerCookie, map[string]any{
		"worker_fee":     120000,
		"category":       "umum",
		"required_skill": "makalah",
		"public_summary": "Ringkasan uji makalah",
	})
	var pRes struct{ AssignmentID string `json:"assignment_id"` }
	_ = json.NewDecoder(pr.Body).Decode(&pRes)
	pr.Body.Close()
	if pr.StatusCode != http.StatusOK {
		t.Fatalf("publish job failed: %d", pr.StatusCode)
	}

	clr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/jobs/"+pRes.AssignmentID+"/claim", workerRaniCookie, nil)
	clr.Body.Close()
	if clr.StatusCode != http.StatusOK {
		t.Fatalf("Rani claim failed: %d", clr.StatusCode)
	}

	// Worker Rani uploads result file & submits
	ar := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/assets", workerRaniCookie, map[string]any{
		"filename":       "hasil-final.pdf",
		"mime_type":      "application/pdf",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 mock")),
	})
	var aRes struct{ ID string `json:"id"` }
	_ = json.NewDecoder(ar.Body).Decode(&aRes)
	ar.Body.Close()
	if ar.StatusCode != http.StatusCreated {
		t.Fatalf("worker asset upload failed: %d", ar.StatusCode)
	}

	subr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/submissions", workerRaniCookie, map[string]any{
		"brief_version": 1,
		"notes":         "Sudah selesai",
		"files":         []map[string]any{{"asset_id": aRes.ID, "sort_order": 1, "caption": "Final PDF", "send_as": "document"}},
	})
	var subRes struct{ SubmissionID string `json:"submission_id"` }
	_ = json.NewDecoder(subr.Body).Decode(&subRes)
	subr.Body.Close()
	if subr.StatusCode != http.StatusCreated {
		t.Fatalf("submission failed: %d", subr.StatusCode)
	}

	// Rani gets job detail with assets + submissions; Sari is blocked (403)
	jrr := authedReq(t, http.MethodGet, ts.URL+"/api/v1/jobs/"+pRes.AssignmentID, workerRaniCookie, nil)
	var jBody struct {
		Assets      []any `json:"assets"`
		Submissions []any `json:"submissions"`
	}
	_ = json.NewDecoder(jrr.Body).Decode(&jBody)
	jrr.Body.Close()
	if jrr.StatusCode != http.StatusOK || len(jBody.Assets) != 1 || len(jBody.Submissions) != 1 {
		t.Fatalf("expected Rani job detail with 1 asset & 1 sub, got %d %+v", jrr.StatusCode, jBody)
	}
	jrs := authedReq(t, http.MethodGet, ts.URL+"/api/v1/jobs/"+pRes.AssignmentID, workerSariCookie, nil)
	jrs.Body.Close()
	if jrs.StatusCode != http.StatusForbidden {
		t.Fatalf("expected Sari forbidden 403, got %d", jrs.StatusCode)
	}

	// 5. Owner approves QC -> delivery LOCKED + settlement invoice generated
	rvr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/reviews", ownerCookie, map[string]any{
		"submission_id": subRes.SubmissionID,
		"decision":      "approved",
		"notes":         "Bagus!",
	})
	var rvBody struct {
		DeliveryLocked    bool   `json:"delivery_locked"`
		SettlementInvoice string `json:"settlement_invoice"`
	}
	_ = json.NewDecoder(rvr.Body).Decode(&rvBody)
	rvr.Body.Close()
	if rvr.StatusCode != http.StatusOK || !rvBody.DeliveryLocked || rvBody.SettlementInvoice == "" {
		t.Fatalf("expected delivery locked + settlement invoice, got %d %+v", rvr.StatusCode, rvBody)
	}

	// Fetch enriched order detail to get settlement invoice ID & verify arrays
	odr := authedReq(t, http.MethodGet, ts.URL+"/api/v1/orders/"+oRes.ID, ownerCookie, nil)
	var odBody struct {
		Order       map[string]any   `json:"order"`
		Invoices    []map[string]any `json:"invoices"`
		Assets      []any            `json:"assets"`
		Submissions []any            `json:"submissions"`
		Payments    []any            `json:"payments"`
	}
	_ = json.NewDecoder(odr.Body).Decode(&odBody)
	odr.Body.Close()
	if odr.StatusCode != http.StatusOK || odBody.Order["customer_wa_jid"] == "" || len(odBody.Assets) != 1 || len(odBody.Submissions) != 1 || len(odBody.Payments) != 1 {
		t.Fatalf("enriched order detail incomplete: %d %+v", odr.StatusCode, odBody)
	}
	var setInvID string
	for _, iv := range odBody.Invoices {
		if iv["invoice_code"] == rvBody.SettlementInvoice {
			setInvID = iv["id"].(string)
		}
	}
	if setInvID == "" {
		t.Fatalf("settlement invoice ID not found in order detail")
	}

	// 6. Owner confirms manual settlement payment -> auto-delivers via multipart /send/file!
	smr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+oRes.ID+"/invoices/"+setInvID+"/confirm-manual", ownerCookie, map[string]any{
		"amount":       210000,
		"transfer_ref": fmt.Sprintf("MAN-SET-%d", time.Now().UnixNano()),
	})
	var smBody struct {
		PaymentStatus string         `json:"payment_status"`
		Delivery      map[string]any `json:"delivery"`
	}
	rawSM, _ := io.ReadAll(smr.Body)
	smr.Body.Close()
	_ = json.Unmarshal(rawSM, &smBody)
	if smr.StatusCode != http.StatusOK || smBody.PaymentStatus != "paid_full" || sentMultipartFileCount != 1 {
		t.Fatalf("expected paid_full + multipart file sent=1, got %d body=%s sent=%d", smr.StatusCode, string(rawSM), sentMultipartFileCount)
	}
	if !strings.HasPrefix(lastMultipartContentType, "multipart/form-data") || lastMultipartFilename != "hasil-final.pdf" {
		t.Fatalf("expected real multipart upload hasil-final.pdf, got ct=%q fn=%q", lastMultipartContentType, lastMultipartFilename)
	}

	// 7. Dynamic AI settings store & mask API key (never leak raw key!)
	air := authedReq(t, http.MethodPut, ts.URL+"/api/v1/ai/settings", ownerCookie, map[string]any{
		"ai_mode":          "simulator",
		"ai_base_url":      "https://ai.sumopod.example/v1",
		"ai_api_key":       "sk-test-secret-123456789xyz",
		"ai_model":         "GLM-5.3-Flash",
		"debounce_seconds": 8,
	})
	rawAI, _ := io.ReadAll(air.Body)
	air.Body.Close()
	if air.StatusCode != http.StatusOK || strings.Contains(string(rawAI), "sk-test-secret-123456789xyz") || !strings.Contains(string(rawAI), `"ai_api_key_set":true`) {
		t.Fatalf("AI settings leaked secret or failed: %d %s", air.StatusCode, string(rawAI))
	}

	// 8. Admin create affiliate account + referral code
	affEmail := fmt.Sprintf("aff-%d@ping.local", time.Now().UnixNano())
	affCode := fmt.Sprintf("REF%d", time.Now().UnixNano()%1000000)
	afr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/affiliates", ownerCookie, map[string]any{
		"email":         affEmail,
		"password":      "DemoPassword123!",
		"full_name":     "Afiliasi Uji Baru",
		"phone":         "62811999888",
		"referral_code": affCode,
	})
	var afRes struct {
		ID     string `json:"id"`
		UserID string `json:"user_id"`
	}
	_ = json.NewDecoder(afr.Body).Decode(&afRes)
	afr.Body.Close()
	if afr.StatusCode != http.StatusCreated || afRes.ID == "" {
		t.Fatalf("create affiliate failed: %d", afr.StatusCode)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM referral_codes WHERE affiliate_id=$1`, afRes.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM affiliate_accounts WHERE id=$1`, afRes.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM users WHERE id=$1`, afRes.UserID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM app_settings WHERE key IN ('ai_mode','ai_base_url','ai_api_key','ai_model','ai_debounce_seconds')`)
	})

	_ = bytes.NewReader(nil)
}

func TestOwnerFastTrackOrderAndSelfComplete(t *testing.T) {
	var sentMultipartCount int
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[{"id":"ad","phone_number":"6289529537100","display_name":"Aldi Hidayat","state":"logged_in"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/send/file":
			sentMultipartCount++
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":"SUCCESS","results":{"message_id":"FT-FILE-%d"}}`, sentMultipartCount)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        time.Hour,
		UploadDir:         t.TempDir(),
		MaxUploadMB:       25,
		SimulationMode:    true,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      "ad",
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		AIDebounceSec:     5,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", "ad", "+62 895-2953-7100")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	// Case A: Owner creates order with DP already paid (1 click -> active, no draft/approve/accept ceremony!)
	cr1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders", ownerCookie, map[string]any{
		"customer_id":            seed.CustP01ID,
		"title":                  "Fast-Track DP Test",
		"custom_total":           300000,
		"dp_percent":             50,
		"auto_accept":            true,
		"auto_create_invoice":    true,
		"initial_payment_status": "dp_paid",
	})
	var o1 struct {
		ID              string `json:"id"`
		Status          string `json:"status"`
		PaymentStatus   string `json:"payment_status"`
		RemainingAmount int64  `json:"remaining_amount"`
		NeedsOwnerPrice bool   `json:"needs_owner_price"`
		InvoiceCode     string `json:"invoice_code"`
	}
	_ = json.NewDecoder(cr1.Body).Decode(&o1)
	cr1.Body.Close()
	if cr1.StatusCode != http.StatusCreated || o1.Status != "active" || o1.PaymentStatus != "dp_paid" || o1.RemainingAmount != 150000 || o1.NeedsOwnerPrice || o1.InvoiceCode == "" {
		t.Fatalf("fast-track DP order failed: %d %+v", cr1.StatusCode, o1)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM deliveries WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM allocations WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM payments WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM invoices WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM reviews WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM submission_files WHERE submission_id IN (SELECT id FROM submissions WHERE order_id=$1)`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM submissions WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM assignments WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM assets WHERE order_id=$1`, o1.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE id=$1`, o1.ID)
	})

	// Owner uploads file & clicks 1-step owner-complete -> MUST lock delivery & create settlement invoice!
	ar1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o1.ID+"/assets", ownerCookie, map[string]any{
		"filename":       "ft-dp.pdf",
		"mime_type":      "application/pdf",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 ft-dp")),
		"kind":           "worker_result",
	})
	var a1 struct{ ID string `json:"id"` }
	_ = json.NewDecoder(ar1.Body).Decode(&a1)
	ar1.Body.Close()

	oc1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o1.ID+"/owner-complete", ownerCookie, map[string]any{
		"notes": "Siap, menunggu pelunasan",
		"files": []map[string]any{{"asset_id": a1.ID, "sort_order": 1, "send_as": "document"}},
	})
	var oc1Res struct {
		DeliveryLocked      bool   `json:"delivery_locked"`
		SettlementInvoice   string `json:"settlement_invoice"`
		SettlementInvoiceID string `json:"settlement_invoice_id"`
	}
	_ = json.NewDecoder(oc1.Body).Decode(&oc1Res)
	oc1.Body.Close()
	if oc1.StatusCode != http.StatusOK || !oc1Res.DeliveryLocked || oc1Res.SettlementInvoice == "" || oc1Res.SettlementInvoiceID == "" || sentMultipartCount != 0 {
		t.Fatalf("owner-complete on DP order must lock delivery & create settlement invoice: %d %+v sent=%d", oc1.StatusCode, oc1Res, sentMultipartCount)
	}

	// Settle remaining invoice -> file immediately delivered & order closed!
	st1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o1.ID+"/invoices/"+oc1Res.SettlementInvoiceID+"/confirm-manual", ownerCookie, map[string]any{
		"amount": 150000,
	})
	var st1Res struct {
		PaymentStatus string         `json:"payment_status"`
		Delivery      map[string]any `json:"delivery"`
	}
	_ = json.NewDecoder(st1.Body).Decode(&st1Res)
	st1.Body.Close()
	if st1.StatusCode != http.StatusOK || st1Res.PaymentStatus != "paid_full" || sentMultipartCount != 1 {
		t.Fatalf("settlement did not trigger delivery: %d %+v sent=%d", st1.StatusCode, st1Res, sentMultipartCount)
	}

	// Case B: Owner creates order already PAID FULL -> owner-complete immediately sends file & closes order!
	cr2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders", ownerCookie, map[string]any{
		"customer_id":            seed.CustP01ID,
		"title":                  "Fast-Track Lunas Test",
		"custom_total":           200000,
		"dp_percent":             100,
		"auto_accept":            true,
		"auto_create_invoice":    true,
		"initial_payment_status": "paid_full",
	})
	var o2 struct {
		ID            string `json:"id"`
		Status        string `json:"status"`
		PaymentStatus string `json:"payment_status"`
	}
	_ = json.NewDecoder(cr2.Body).Decode(&o2)
	cr2.Body.Close()
	if cr2.StatusCode != http.StatusCreated || o2.Status != "active" || o2.PaymentStatus != "paid_full" {
		t.Fatalf("fast-track paid_full order failed: %d %+v", cr2.StatusCode, o2)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM deliveries WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM allocations WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM payments WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM invoices WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM reviews WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM submission_files WHERE submission_id IN (SELECT id FROM submissions WHERE order_id=$1)`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM submissions WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM assignments WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM assets WHERE order_id=$1`, o2.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE id=$1`, o2.ID)
	})

	ar2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o2.ID+"/assets", ownerCookie, map[string]any{
		"filename":       "ft-full.pdf",
		"mime_type":      "application/pdf",
		"content_base64": base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 ft-full")),
		"kind":           "worker_result",
	})
	var a2 struct{ ID string `json:"id"` }
	_ = json.NewDecoder(ar2.Body).Decode(&a2)
	ar2.Body.Close()

	oc2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o2.ID+"/owner-complete", ownerCookie, map[string]any{
		"notes": "Langsung selesai & kirim",
		"files": []map[string]any{{"asset_id": a2.ID, "sort_order": 1, "send_as": "document"}},
	})
	var oc2Res struct {
		DeliveryLocked bool           `json:"delivery_locked"`
		Delivery       map[string]any `json:"delivery"`
	}
	_ = json.NewDecoder(oc2.Body).Decode(&oc2Res)
	oc2.Body.Close()
	if oc2.StatusCode != http.StatusOK || oc2Res.DeliveryLocked || sentMultipartCount != 2 || oc2Res.Delivery["order_closed"] != true {
		t.Fatalf("owner-complete on paid_full order must auto-deliver & close: %d %+v sent=%d", oc2.StatusCode, oc2Res, sentMultipartCount)
	}
}

func TestPostCloseRevisionsFreeAndPaid(t *testing.T) {
	var sentMultipartCount int
	mockGowa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/devices":
			_, _ = w.Write([]byte(`{"code":"SUCCESS","results":{"data":[{"id":"ad","phone_number":"6289529537100","display_name":"Aldi Hidayat","state":"logged_in"}]}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/send/file":
			sentMultipartCount++
			_, _ = w.Write([]byte(fmt.Sprintf(`{"code":"SUCCESS","results":{"message_id":"REV-FILE-%d"}}`, sentMultipartCount)))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer mockGowa.Close()

	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:            "test",
		Port:              8080,
		Timezone:          "Asia/Jakarta",
		Location:          mustLoc("Asia/Jakarta"),
		SessionSecret:     "test-secret-key-at-least-32-bytes-long",
		SessionTTL:        time.Hour,
		UploadDir:         t.TempDir(),
		MaxUploadMB:       25,
		SimulationMode:    true,
		GowaMode:          "live",
		GowaBaseURL:       mockGowa.URL,
		GowaDeviceID:      "ad",
		GowaWebhookSec:    "mock-wh-secret",
		AIMode:            "simulator",
		AIModel:           "GLM-5.3-Flash",
		AIGlobalEnabled:   true,
		AIDebounceSec:     5,
		PaymentMode:       "simulator",
		PaymentProvider:   "simulator",
		PaymentWebhookSec: "mock-pay-sec",
	}
	gw := gateway.NewLiveGOWAGateway(mockGowa.URL, "", "ad", "+62 895-2953-7100")
	srv := NewServer(cfg, pool, auth.NewService(pool, time.Hour, false), gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	ownerCookie := loginAs(t, ts, "vera@ping.local", seed.DevPassword)

	// 1. Create & finish paid_full order -> closed (sent=1)
	cr := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders", ownerCookie, map[string]any{
		"customer_id":            seed.CustP01ID,
		"title":                  "Order Uji Revisi",
		"custom_total":           200000,
		"dp_percent":             100,
		"auto_accept":            true,
		"auto_create_invoice":    true,
		"initial_payment_status": "paid_full",
	})
	var o struct{ ID string `json:"id"` }
	_ = json.NewDecoder(cr.Body).Decode(&o)
	cr.Body.Close()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM deliveries WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM allocations WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM payments WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM invoices WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM reviews WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM submission_files WHERE submission_id IN (SELECT id FROM submissions WHERE order_id=$1)`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM submissions WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM assignments WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM assets WHERE order_id=$1`, o.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM orders WHERE id=$1`, o.ID)
	})

	uploadAsset := func(name string) string {
		ar := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/assets", ownerCookie, map[string]any{
			"filename":       name,
			"mime_type":      "application/pdf",
			"content_base64": base64.StdEncoding.EncodeToString([]byte("%PDF-1.4 " + name)),
			"kind":           "worker_result",
		})
		var a struct{ ID string `json:"id"` }
		_ = json.NewDecoder(ar.Body).Decode(&a)
		ar.Body.Close()
		return a.ID
	}

	a1 := uploadAsset("v1.pdf")
	oc1 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/owner-complete", ownerCookie, map[string]any{
		"notes": "Versi awal", "files": []map[string]any{{"asset_id": a1, "sort_order": 1, "send_as": "document"}},
	})
	oc1.Body.Close()
	if sentMultipartCount != 1 {
		t.Fatalf("expected 1 initial file sent, got %d", sentMultipartCount)
	}

	// 2. Subtest A: FREE revision (addon_fee = 0) reopens to active, keeps paid_full, auto-sends on owner-complete!
	rvFree := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/revisions", ownerCookie, map[string]any{
		"notes": "Ubah warna logo", "addon_fee": 0,
	})
	var rvFreeRes struct {
		OrderStatus string `json:"order_status"`
		AddonInv    string `json:"addon_invoice"`
	}
	_ = json.NewDecoder(rvFree.Body).Decode(&rvFreeRes)
	rvFree.Body.Close()
	if rvFree.StatusCode != 200 || rvFreeRes.OrderStatus != "active" || rvFreeRes.AddonInv != "" {
		t.Fatalf("free revision failed: %d %+v", rvFree.StatusCode, rvFreeRes)
	}

	od1 := authedReq(t, http.MethodGet, ts.URL+"/api/v1/orders/"+o.ID, ownerCookie, nil)
	var od1Body struct {
		Order      map[string]any `json:"order"`
		Assignment map[string]any `json:"assignment"`
	}
	_ = json.NewDecoder(od1.Body).Decode(&od1Body)
	od1.Body.Close()
	if od1Body.Order["status"] != "active" || od1Body.Order["payment_status"] != "paid_full" || od1Body.Assignment["hold_reason"] != "Ubah warna logo" {
		t.Fatalf("unexpected state after free revision: %+v", od1Body)
	}

	a2 := uploadAsset("v2-free.pdf")
	oc2 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/owner-complete", ownerCookie, map[string]any{
		"notes": "Revisi gratis selesai", "files": []map[string]any{{"asset_id": a2, "sort_order": 1, "send_as": "document"}},
	})
	var oc2Res struct {
		DeliveryLocked bool           `json:"delivery_locked"`
		Delivery       map[string]any `json:"delivery"`
	}
	_ = json.NewDecoder(oc2.Body).Decode(&oc2Res)
	oc2.Body.Close()
	if oc2.StatusCode != 200 || oc2Res.DeliveryLocked || sentMultipartCount != 2 || oc2Res.Delivery["order_closed"] != true {
		t.Fatalf("free revision must auto-deliver & close: %d %+v sent=%d", oc2.StatusCode, oc2Res, sentMultipartCount)
	}

	// 3. Subtest B: PAID revision (addon_fee = 75000) reopens to active, creates INV-ADD, locks until paid!
	rvPaid := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/revisions", ownerCookie, map[string]any{
		"notes": "Tambah 10 halaman baru", "addon_fee": 75000,
	})
	var rvPaidRes struct {
		OrderStatus string `json:"order_status"`
		AddonInv    string `json:"addon_invoice"`
		AddonInvID  string `json:"addon_invoice_id"`
	}
	_ = json.NewDecoder(rvPaid.Body).Decode(&rvPaidRes)
	rvPaid.Body.Close()
	if rvPaid.StatusCode != 200 || rvPaidRes.OrderStatus != "active" || rvPaidRes.AddonInv == "" || rvPaidRes.AddonInvID == "" {
		t.Fatalf("paid revision failed: %d %+v", rvPaid.StatusCode, rvPaidRes)
	}

	a3 := uploadAsset("v3-paid.pdf")
	oc3 := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/owner-complete", ownerCookie, map[string]any{
		"notes": "Revisi berbayar siap", "files": []map[string]any{{"asset_id": a3, "sort_order": 1, "send_as": "document"}},
	})
	var oc3Res struct {
		DeliveryLocked    bool   `json:"delivery_locked"`
		SettlementInvoice string `json:"settlement_invoice"`
	}
	_ = json.NewDecoder(oc3.Body).Decode(&oc3Res)
	oc3.Body.Close()
	if oc3.StatusCode != 200 || !oc3Res.DeliveryLocked || oc3Res.SettlementInvoice != rvPaidRes.AddonInv || sentMultipartCount != 2 {
		t.Fatalf("paid revision must lock & reuse addon invoice: %d %+v addon=%s sent=%d", oc3.StatusCode, oc3Res, rvPaidRes.AddonInv, sentMultipartCount)
	}

	// Confirm addon payment -> auto-delivers revised file & closes order!
	payAdd := authedReq(t, http.MethodPost, ts.URL+"/api/v1/orders/"+o.ID+"/invoices/"+rvPaidRes.AddonInvID+"/confirm-manual", ownerCookie, map[string]any{
		"amount": 75000,
	})
	var payAddRes struct {
		PaymentStatus string         `json:"payment_status"`
		Delivery      map[string]any `json:"delivery"`
	}
	_ = json.NewDecoder(payAdd.Body).Decode(&payAddRes)
	payAdd.Body.Close()
	if payAdd.StatusCode != 200 || payAddRes.PaymentStatus != "paid_full" || sentMultipartCount != 3 || payAddRes.Delivery["order_closed"] != true {
		t.Fatalf("paid revision settlement must auto-deliver & close: %d %+v sent=%d", payAdd.StatusCode, payAddRes, sentMultipartCount)
	}
}
