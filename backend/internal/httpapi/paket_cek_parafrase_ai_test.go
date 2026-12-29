package httpapi

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPaketCekParafraseAICatalog(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	migPath := filepath.Join("..", "..", "migrations", "0031_paket_cek_parafrase_ai_catalog.sql")
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0031: %v", err)
	}
	// Run twice to verify 100% idempotency.
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0031 (run %d): %v", i+1, err)
		}
	}

	// Ensure companion single services exist on defaultBrandID for collision testing.
	ensureSvc := func(code, name string, price int64) {
		var tmp uuid.UUID
		if pool.QueryRow(ctx, `SELECT id FROM services WHERE UPPER(code)=UPPER($1) AND brand_id=$2 LIMIT 1`, code, defaultBrandID).Scan(&tmp) != nil {
			_, _ = pool.Exec(ctx, `
				INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
				VALUES ($1,$2,$3,$4,'Test','umum','dokumen',$5,1,0,TRUE,TRUE)
				ON CONFLICT DO NOTHING
			`, uuid.New(), defaultBrandID, code, name, price)
		}
	}
	ensureSvc("CEK-TURNITIN", "Cek Turnitin", 10000)
	ensureSvc("CEK-AI-GPTZERO", "Cek AI (GPTZero)", 12000)
	ensureSvc("PRF-20", "Parafrase Turnitin (Target < 20%)", 65000)

	cases := []struct {
		msg       string
		wantCode  string
		wantPrice int64
	}{
		{"paket cek turnitin dan cek ai kak", "CEK-PAKET-TA", 20000},
		{"cek turnitin sama cek ai", "CEK-PAKET-TA", 20000},
		{"cek turnitin aja kak", "CEK-TURNITIN", 10000},
		{"cek ai gptzero kak", "CEK-AI-GPTZERO", 12000},
		{"paket parafase turnitin dan menurunkan ai", "PRF-PAKET-TA", 125000},
		{"jasa parafase ai di bawah 20%", "PRF-AI-20", 75000},
		{"parafrase turnitin di bawah 20%", "PRF-20", 65000},
	}
	for _, tc := range cases {
		_, code, _, price, _, ok := srv.matchBrandServiceForMessage(ctx, defaultBrandID, tc.msg)
		if !ok || !strings.EqualFold(code, tc.wantCode) || price != tc.wantPrice {
			t.Errorf("matchBrandServiceForMessage(%q) = (code=%q price=%d ok=%v), want (code=%q price=%d ok=true)",
				tc.msg, code, price, ok, tc.wantCode, tc.wantPrice)
		}
	}

	if !isUpfrontFullPaymentService("CEK-PAKET-TA", "Paket Cek Turnitin + Cek AI") {
		t.Fatalf("expected CEK-PAKET-TA to be upfront full payment service")
	}

	// Verify KB & Q&A retrieval on active agent for defaultBrandID (if seeded).
	var agentID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE LIMIT 1`, defaultBrandID).Scan(&agentID); err == nil {
		ret := srv.retrieveAgentContext(ctx, agentID, "628123456789@s.whatsapp.net", "paket cek turnitin dan cek ai berapa?", nil)
		if len(ret.KnowledgeSnips) == 0 || len(ret.TrainingExamples) == 0 {
			t.Fatalf("expected KB & Q&A retrieved for new catalog items, got kb=%d qa=%d", len(ret.KnowledgeSnips), len(ret.TrainingExamples))
		}
	}
}
