package httpapi

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestJurnalCatalogMigrationAndMatching(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	// Ensure prerequisite brand, active AI agent, TKT-ARTIKEL, and TKT-CJR exist in test DB.
	var hasBrand bool
	_ = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM brands WHERE id=$1)`, brandID).Scan(&hasBrand)
	if !hasBrand {
		t.Fatalf("expected academic brand %s to exist in test DB", brandID)
	}

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, system_prompt, is_active) VALUES ($1,$2,'Test Akademik Agent','Test prompt',TRUE)`, agentID, brandID); err != nil {
			t.Fatalf("insert test agent: %v", err)
		}
		createdAgent = true
	}

	var createdSvcIDs []uuid.UUID
	ensureSvc := func(code, name, skill, unit string, price int64, desc string) uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id); err == nil {
			return id
		}
		id = uuid.New()
		if _, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, description)
			VALUES ($1,$2,$3,$4,'Tugas & Karya Tulis',$5,$6,$7,2,1,TRUE,TRUE,$8)
		`, id, brandID, code, name, skill, unit, price, desc); err != nil {
			t.Fatalf("insert service %s: %v", code, err)
		}
		createdSvcIDs = append(createdSvcIDs, id)
		return id
	}
	ensureSvc("TKT-ARTIKEL", "Artikel", "artikel", "paket", 65000, "Garansi plagiat di bawah 20%.")
	ensureSvc("TKT-CJR", "Review Jurnal / CJR", "cjr", "jurnal", 35000, "Review jurnal / CJR.")

	var hadJurnalSvc bool
	_ = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM services WHERE brand_id=$1 AND UPPER(code)='TKT-JURNAL')`, brandID).Scan(&hadJurnalSvc)
	var hadJurnalKB bool
	_ = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM ai_knowledge_items WHERE agent_id=$1 AND LOWER(title)=LOWER('Katalog: Pembuatan Jurnal Sama dengan Pembuatan Artikel'))`, agentID).Scan(&hadJurnalKB)

	t.Cleanup(func() {
		if !hadJurnalKB {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_knowledge_items WHERE agent_id=$1 AND LOWER(title)=LOWER('Katalog: Pembuatan Jurnal Sama dengan Pembuatan Artikel')`, agentID)
		}
		if !hadJurnalSvc {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE brand_id=$1 AND UPPER(code)='TKT-JURNAL'`, brandID)
		}
		for _, id := range createdSvcIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		}
	})

	// Read and run migration 0019 TWICE to verify idempotency.
	migPath := filepath.Join("..", "..", "migrations", "0019_jurnal_catalog_and_knowledge.sql")
	migSQL, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0019: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("execute migration 0019 run %d: %v", run, err)
		}
	}

	// Verify TKT-JURNAL row details.
	var name, unit, desc string
	var price int64
	var revLimit int
	var isActive bool
	var rawFC []byte
	if err := pool.QueryRow(ctx, `
		SELECT name, unit, base_price, revision_limit, is_active, COALESCE(description, ''), form_config
		FROM services
		WHERE brand_id=$1 AND UPPER(code)='TKT-JURNAL'
	`, brandID).Scan(&name, &unit, &price, &revLimit, &isActive, &desc, &rawFC); err != nil {
		t.Fatalf("query TKT-JURNAL: %v", err)
	}
	if name != "Jurnal" || unit != "paket" || price != 65000 || revLimit != 1 || !isActive {
		t.Fatalf("unexpected TKT-JURNAL row: name=%q unit=%q price=%d rev=%d active=%v", name, unit, price, revLimit, isActive)
	}
	var fc ServiceFormConfig
	if err := json.Unmarshal(rawFC, &fc); err != nil {
		t.Fatalf("unmarshal TKT-JURNAL form_config: %v", err)
	}
	if fc.TemplateCode != "ARTIKEL" || len(fc.RequiredFields) != 3 {
		t.Fatalf("unexpected TKT-JURNAL form_config: %+v", fc)
	}

	// Verify matchBrandServiceForMessage does NOT collide Review Jurnal/CJR with Jurnal.
	matchCases := []struct {
		msg       string
		wantCode  string
		wantPrice int64
	}{
		{"Halo kak, mau pembuatan jurnal ilmiah", "TKT-JURNAL", 65000},
		{"Mau joki jurnal kak", "TKT-JURNAL", 65000},
		{"Mau review jurnal kak", "TKT-CJR", 35000},
		{"Mau joki cjr kak", "TKT-CJR", 35000},
		{"Mau joki artikel kak", "TKT-ARTIKEL", 65000},
	}
	for _, tc := range matchCases {
		_, code, _, gotPrice, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, tc.msg)
		if !ok || !strings.EqualFold(code, tc.wantCode) || gotPrice != tc.wantPrice {
			t.Fatalf("matchBrandServiceForMessage(%q) = (ok=%v, code=%q, price=%d), want (%q, %d)",
				tc.msg, ok, code, gotPrice, tc.wantCode, tc.wantPrice)
		}
	}

	// Verify Stage 3 catalog keyword matching & regex pair extraction.
	catalog := srv.loadStage3Catalog(ctx, brandID)
	s3Cases := []struct {
		msg       string
		wantQty   string
		wantKw    string
		wantCode  string
		wantTotal int64
	}{
		{"pesan 2 jurnal", "2", "jurnal", "TKT-JURNAL", 130000},
		{"pesan 2 review jurnal", "2", "review jurnal", "TKT-CJR", 70000},
	}
	for _, tc := range s3Cases {
		clean := stage3SpecCountRe.ReplaceAllString(stripNegatedServiceMentions(strings.ToLower(tc.msg)), " ")
		m := stage3CreateQtyPairRe.FindAllStringSubmatch(clean, -1)
		if len(m) != 1 || m[0][1] != tc.wantQty || m[0][2] != tc.wantKw {
			t.Fatalf("stage3CreateQtyPairRe(%q) = %v, want qty=%q kw=%q", tc.msg, m, tc.wantQty, tc.wantKw)
		}
		svc, ok := matchStage3CatalogByKeyword(catalog, m[0][2])
		if !ok || !strings.EqualFold(svc.Code, tc.wantCode) || svc.BasePrice*2 != tc.wantTotal {
			t.Fatalf("matchStage3CatalogByKeyword(%q) = (ok=%v, %+v), want code=%q total=%d",
				m[0][2], ok, svc, tc.wantCode, tc.wantTotal)
		}
	}

	// Verify spec count still strips "5 jurnal referensi" so it is not misread as 5 Jurnal orders.
	specClean := stage3SpecCountRe.ReplaceAllString("satu makalah 10 halaman 5 jurnal referensi", " ")
	if got := stage3CreateQtyPairRe.FindAllStringSubmatch(specClean, -1); len(got) != 1 || got[0][2] != "makalah" {
		t.Fatalf("expected only makalah after stripping '5 jurnal referensi', got %v (clean=%q)", got, specClean)
	}

	// Verify AI Knowledge retrieval returns the Jurnal = Artikel KB item.
	ret := srv.retrieveAgentContext(ctx, agentID, "6281234567890@s.whatsapp.net", "harga pembuatan jurnal berapa kak", nil)
	foundKB := false
	for _, kb := range ret.MatchedKnowledge {
		if kb.Title == "Katalog: Pembuatan Jurnal Sama dengan Pembuatan Artikel" {
			foundKB = true
			break
		}
	}
	if !foundKB {
		t.Fatalf("expected retrieveAgentContext to match Jurnal=Artikel KB, got %+v", ret.MatchedKnowledge)
	}
}
