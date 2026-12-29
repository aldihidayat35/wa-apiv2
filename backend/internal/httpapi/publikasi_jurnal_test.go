package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPublikasiJurnalCatalogMatchingAndFixedDP(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	// 1. Apply migration 0039 TWICE to verify 100% idempotency
	migPath := filepath.Join("..", "..", "migrations", "0039_publikasi_jurnal_sinta5_ojs_catalog_and_skill.sql")
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0039: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0039 run %d failed: %v", i+1, err)
		}
	}

	var svcCount int
	_ = pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM services
		WHERE brand_id=$1 AND UPPER(code) IN ('PUB-OJS','PUB-OJS-LAY','PUB-SINTA5-FULL','PUB-SINTA5-ART') AND is_active=TRUE
	`, brandID).Scan(&svcCount)
	if svcCount != 4 {
		t.Fatalf("expected 4 active Publikasi Jurnal services, got %d", svcCount)
	}

	// Ensure TKT-JURNAL exists for collision check
	var createdJurnal bool
	var tktJurnalID uuid.UUID
	if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='TKT-JURNAL' LIMIT 1`, brandID).Scan(&tktJurnalID) != nil {
		tktJurnalID = uuid.New()
		_, _ = pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1,$2,'TKT-JURNAL','Jurnal','Tugas & Karya Tulis','jurnal','artikel',65000,2,1,TRUE,TRUE)
		`, tktJurnalID, brandID)
		createdJurnal = true
	}

	// 2. Service matching tests
	cases := []struct {
		msg       string
		wantMatch bool
		wantCode  string
		wantPrice int64
	}{
		{"mau publikasi jurnal ojs kak", true, "PUB-OJS", 125000},
		{"publikasi jurnal ojs sekalian layouting kak", true, "PUB-OJS-LAY", 150000},
		{"mau publikasi jurnal sinta 5 full service kak", true, "PUB-SINTA5-FULL", 550000},
		{"mau publish sinta 5, artikel sudah ada kak", true, "PUB-SINTA5-ART", 500000},
		{"mau publikasi sinta 3 kak", false, "", 0},
		{"mau buat jurnal ilmiah kak", true, "TKT-JURNAL", 65000},
	}
	for _, tc := range cases {
		_, code, _, price, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, tc.msg)
		if ok != tc.wantMatch || (tc.wantMatch && (!strings.EqualFold(code, tc.wantCode) || price != tc.wantPrice)) {
			t.Errorf("matchBrandServiceForMessage(%q) = (ok=%v, code=%q, price=%d), want (ok=%v, code=%q, price=%d)",
				tc.msg, ok, code, price, tc.wantMatch, tc.wantCode, tc.wantPrice)
		}
	}

	// 3. Fixed DP tests
	dpCases := []struct {
		code     string
		name     string
		total    int64
		wantDP   int64
		wantNote string
	}{
		{"PUB-SINTA5-FULL", "Publikasi Jurnal Sinta 5 (Full Service)", 550000, 200000, "setelah LOA siap"},
		{"PUB-SINTA5-ART", "Publikasi Jurnal Sinta 5 (Artikel Sudah Ada)", 500000, 200000, "setelah LOA siap"},
		{"PUB-OJS", "Publikasi Jurnal OJS", 125000, 50000, "setelah LOA terbit"},
		{"PUB-OJS-LAY", "Publikasi Jurnal OJS + Layouting", 150000, 50000, "setelah LOA terbit"},
	}
	for _, dc := range dpCases {
		dp, _, note, needOwner, _ := resolveDPForService(dc.code, dc.name, dc.total, nil)
		if needOwner || dp != dc.wantDP || note != dc.wantNote {
			t.Errorf("resolveDPForService(%s) = (dp=%d, note=%q, needOwner=%v), want (%d, %q, false)",
				dc.code, dp, note, needOwner, dc.wantDP, dc.wantNote)
		}
	}

	// 4. End-to-end Stage 1 galiKebutuhan DP offer for PUB-SINTA5-FULL emits 1-bubble Dynamic QRIS Rp200.000 mentioning LOA
	var prevQRIS []byte
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&prevQRIS) == nil
	qCfg, _ := json.Marshal(map[string]any{
		"enabled":        true,
		"provider_label": "Test QRIS",
		"static_payload": testValidStaticQRISPayload(),
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(qCfg))

	var sinta5SvcID uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)='PUB-SINTA5-FULL' LIMIT 1`, brandID).Scan(&sinta5SvcID); err != nil {
		t.Fatalf("load PUB-SINTA5-FULL: %v", err)
	}
	dev := "dev-pub-" + uuid.NewString()[:4]
	phone := fmt.Sprintf("62855%08d", time.Now().UnixNano()%100000000)
	waJID := phone + "@s.whatsapp.net"
	custID, convID, ordID := uuid.New(), uuid.New(), uuid.New()
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM invoices WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM order_briefs WHERE order_id=$1`, ordID)
		_, _ = pool.Exec(ctx, `DELETE FROM orders WHERE id=$1`, ordID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, dev)
		if createdJurnal {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, tktJurnalID)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2) ON CONFLICT DO NOTHING`, dev, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, wa_jid, phone, name, avatar_seed) VALUES ($1,$2,$3,$4,'Klien Sinta5','s5')`, custID, brandID, waJID, phone)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode, chat_version) VALUES ($1,$2,$3,$4,'auto',1)`, convID, brandID, dev, custID)
	_, _ = pool.Exec(ctx, `
		INSERT INTO orders (
			id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
			total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
			agent_stage, form_data, summary_text, summary_version, client_confirmed_summary_version,
			last_question_type, is_recorded
		) VALUES (
			$1,$2,$3,'DRAFT-S5TEST',$4,$5,'Publikasi Jurnal Sinta 5 (Full Service)','draft','unpaid',
			550000,0,550000,0,0,0,550000,
			'GALI_KEBUTUHAN','{"bidang_jurusan":"Pendidikan","topik_judul":"Literasi Digital"}'::jsonb,
			'Layanan: Publikasi Jurnal Sinta 5 (Full Service)',1,1,
			'confirm_summary',FALSE
		)
	`, ordID, brandID, convID, custID, sinta5SvcID)
	_, _ = pool.Exec(ctx, `UPDATE conversations SET active_order_id=$2 WHERE id=$1`, convID, ordID)

	res, err := srv.runStage1Turn(ctx, brandID, convID, custID, dev, waJID, "Klien Sinta5", "PUB-E2E-1", "sudah sesuai kak", nil, true)
	if err != nil || !res.QRISSent || res.QRISAmount != 200000 || res.Stage != StageMenungguBayarDP {
		t.Fatalf("expected 1-bubble Dynamic QRIS Rp200.000 for PUB-SINTA5-FULL, got res=%+v err=%v", res, err)
	}
	if !strings.Contains(strings.ToUpper(res.ReplyText), "LOA") {
		t.Fatalf("expected caption to mention LOA settlement, got %q", res.ReplyText)
	}
}
