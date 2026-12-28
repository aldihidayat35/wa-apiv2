package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestReferenceSearchCatalogAndAntiCollision(t *testing.T) {
	// Pure pricing helper checks
	priceCases := []struct {
		cnt       int
		wantTotal int64
		wantUnit  int64
	}{
		{0, 0, 0},
		{10, 20000, 2000},
		{19, 38000, 2000},
		{20, 30000, 1500},
		{25, 37500, 1500},
		{30, 45000, 1500},
	}
	for _, tc := range priceCases {
		tot, unit := computeReferenceSearchPrice(tc.cnt)
		if tot != tc.wantTotal || unit != tc.wantUnit {
			t.Fatalf("computeReferenceSearchPrice(%d) = (%d, %d), want (%d, %d)", tc.cnt, tot, unit, tc.wantTotal, tc.wantUnit)
		}
	}

	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, personality, is_active) VALUES ($1,$2,'Test Akademik Agent','Base',TRUE)`, agentID, brandID); err != nil {
			t.Fatalf("insert test agent: %v", err)
		}
		createdAgent = true
	}

	var createdSvcIDs []uuid.UUID
	ensureSvc := func(code, name, skill, unit string, price int64) {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id); err == nil {
			return
		}
		id = uuid.New()
		if _, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,$3,$4,'Tugas & Karya Tulis',$5,$6,$7,2,1,TRUE,TRUE)
		`, id, brandID, code, name, skill, unit, price); err != nil {
			t.Fatalf("insert service %s: %v", code, err)
		}
		createdSvcIDs = append(createdSvcIDs, id)
	}
	ensureSvc("TKT-JURNAL", "Jurnal", "artikel", "paket", 65000)
	ensureSvc("TKT-CJR", "Review Jurnal / CJR", "cjr", "jurnal", 35000)

	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM ai_training_examples WHERE agent_id=$1 AND source='sop_15_services' AND notes LIKE 'Katalog:%referensi%'`, agentID)
		_, _ = pool.Exec(ctx, `DELETE FROM ai_knowledge_items WHERE agent_id=$1 AND title='Katalog: Pencarian Referensi Jurnal & Skripsi'`, agentID)
		_, _ = pool.Exec(ctx, `DELETE FROM services WHERE brand_id=$1 AND UPPER(code) IN ('TKT-REF-S','TKT-REF-L')`, brandID)
		for _, id := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		}
	})

	// Run migration 0025 TWICE for idempotency.
	migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0025_referensi_jurnal_skripsi_catalog.sql"))
	if err != nil {
		t.Fatalf("read migration 0025: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0025 run %d: %v", run, err)
		}
	}

	// Verify both services exist with exact prices.
	for _, sc := range []struct {
		code  string
		price int64
	}{
		{"TKT-REF-S", 2000},
		{"TKT-REF-L", 1500},
	} {
		var p int64
		var unit string
		var active bool
		if err := pool.QueryRow(ctx, `SELECT base_price, unit, is_active FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2)`, brandID, sc.code).Scan(&p, &unit, &active); err != nil {
			t.Fatalf("missing service %s: %v", sc.code, err)
		}
		if p != sc.price || unit != "referensi" || !active {
			t.Fatalf("service %s got price=%d unit=%q active=%v", sc.code, p, unit, active)
		}
	}

	// Anti-collision matching tests.
	matchCases := []struct {
		msg       string
		wantCode  string
		wantPrice int64
	}{
		{"cari referensi jurnal 10 referensi", "TKT-REF-S", 2000},
		{"pencarian referensi skripsi 25 referensi", "TKT-REF-L", 1500},
		{"mau buat jurnal", "TKT-JURNAL", 65000},
		{"mau review jurnal", "TKT-CJR", 35000},
	}
	for _, tc := range matchCases {
		_, code, _, price, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, tc.msg)
		if !ok || !strings.EqualFold(code, tc.wantCode) || price != tc.wantPrice {
			t.Fatalf("matchBrandServiceForMessage(%q) = (ok=%v, %q, %d), want (%q, %d)", tc.msg, ok, code, price, tc.wantCode, tc.wantPrice)
		}
	}

	// Verify AI retrieval returns both KB & Q&A.
	ret := srv.retrieveAgentContext(ctx, agentID, "6281234567890@s.whatsapp.net", "cari 25 referensi jurnal buat skripsi", nil)
	foundKB, foundQA := false, false
	for _, kb := range ret.MatchedKnowledge {
		if kb.Title == "Katalog: Pencarian Referensi Jurnal & Skripsi" {
			foundKB = true
			break
		}
	}
	for _, ex := range ret.MatchedExamples {
		if strings.Contains(ex.IdealReply, "37.500") {
			foundQA = true
			break
		}
	}
	if !foundKB || !foundQA {
		t.Fatalf("retrieveAgentContext missed KB=%v or QA=%v; kb=%+v qa=%+v", foundKB, foundQA, ret.MatchedKnowledge, ret.MatchedExamples)
	}
}
