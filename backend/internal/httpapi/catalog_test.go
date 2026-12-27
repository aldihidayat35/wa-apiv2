package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestCatalogServiceCRUDAndSafeDelete(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	loginReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginRec := httptest.NewRecorder()
	srv.ServeHTTP(loginRec, loginReq)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login failed %d: %s", loginRec.Code, loginRec.Body.String())
	}
	cookies := loginRec.Result().Cookies()

	doReq := func(method, path, body string) *httptest.ResponseRecorder {
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, r)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	var brandID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM brands WHERE is_default = TRUE LIMIT 1`).Scan(&brandID); err != nil {
		t.Fatalf("resolve default brand: %v", err)
	}

	// 1. Create service with custom capitalized category + description
	createPayload := fmt.Sprintf(`{
		"brand_id": %q,
		"code": "CAT-TEST-01",
		"name": "Layanan Uji Katalog",
		"category": "Tugas & Karya Tulis",
		"skill_required": "makalah",
		"unit": "jurnal",
		"base_price": 35000,
		"duration_days": 2,
		"revision_limit": 99,
		"is_fixed_price": false,
		"description": "Rp35.000/jurnal (jika banyak ada biaya khusus)."
	}`, brandID.String())
	rec := doReq(http.MethodPost, "/api/v1/services", createPayload)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create service status=%d body=%s", rec.Code, rec.Body.String())
	}
	var created struct {
		ID uuid.UUID `json:"id"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.ID == uuid.Nil {
		t.Fatal("expected created service ID")
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id = $1`, created.ID)
	})

	// 2. Verify GET /api/v1/services returns preserved category and description
	listRec := doReq(http.MethodGet, "/api/v1/services?brand_id="+brandID.String(), "")
	if listRec.Code != http.StatusOK {
		t.Fatalf("list services status=%d body=%s", listRec.Code, listRec.Body.String())
	}
	var listRes struct {
		Items []struct {
			ID          uuid.UUID `json:"id"`
			Code        string    `json:"code"`
			Category    string    `json:"category"`
			Unit        string    `json:"unit"`
			Description string    `json:"description"`
		} `json:"items"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &listRes); err != nil {
		t.Fatalf("decode services: %v", err)
	}
	found := false
	for _, it := range listRes.Items {
		if it.ID == created.ID {
			found = true
			if it.Category != "Tugas & Karya Tulis" {
				t.Fatalf("expected preserved category, got %q", it.Category)
			}
			if it.Description != "Rp35.000/jurnal (jika banyak ada biaya khusus)." {
				t.Fatalf("expected description preserved, got %q", it.Description)
			}
			break
		}
	}
	if !found {
		t.Fatalf("created service %s not found in list", created.ID)
	}

	// 3. Update category, unit, description, and price
	updRec := doReq(http.MethodPut, "/api/v1/services/"+created.ID.String(), `{
		"category": "Jasa Parafrase (Turnitin)",
		"unit": "dokumen",
		"description": "Updated deskripsi layanan.",
		"base_price": 65000
	}`)
	if updRec.Code != http.StatusOK {
		t.Fatalf("update service status=%d body=%s", updRec.Code, updRec.Body.String())
	}
	var dbCat, dbUnit, dbDesc string
	var dbPrice int64
	if err := pool.QueryRow(ctx, `SELECT category, unit, description, base_price FROM services WHERE id = $1`, created.ID).Scan(&dbCat, &dbUnit, &dbDesc, &dbPrice); err != nil {
		t.Fatalf("read updated service: %v", err)
	}
	if dbCat != "Jasa Parafrase (Turnitin)" || dbUnit != "dokumen" || dbDesc != "Updated deskripsi layanan." || dbPrice != 65000 {
		t.Fatalf("unexpected updated fields: cat=%q unit=%q desc=%q price=%d", dbCat, dbUnit, dbDesc, dbPrice)
	}

	// 4. Create order referencing service, then delete service safely (order stays with service_id = NULL)
	var custID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM customers LIMIT 1`).Scan(&custID); err != nil {
		t.Fatalf("pick customer: %v", err)
	}
	ordID := uuid.New()
	ordCode := "ORD-CAT-" + ordID.String()[:6]
	_, err := pool.Exec(ctx, `
		INSERT INTO orders (id, brand_id, order_code, customer_id, service_id, title, status, payment_status, total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount)
		VALUES ($1,$2,$3,$4,$5,'Order Uji Hapus Katalog','draft','unpaid',65000,0,65000,30,19500,0,65000)
	`, ordID, brandID, ordCode, custID, created.ID)
	if err != nil {
		t.Fatalf("insert test order: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id = $1`, ordID)
	})

	delRec := doReq(http.MethodDelete, "/api/v1/services/"+created.ID.String(), "")
	if delRec.Code != http.StatusOK {
		t.Fatalf("delete service status=%d body=%s", delRec.Code, delRec.Body.String())
	}
	var svcRef *uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT service_id FROM orders WHERE id = $1`, ordID).Scan(&svcRef); err != nil {
		t.Fatalf("order should still exist after service delete: %v", err)
	}
	if svcRef != nil {
		t.Fatalf("expected order.service_id to be NULL after deleting service, got %v", *svcRef)
	}
}
