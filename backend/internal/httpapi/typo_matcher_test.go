package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestTypoMatcherNormalizationAndAntiFalsePositive(t *testing.T) {
	normCases := []struct {
		in   string
		want string
	}{
		{"mau cekk turnitni kak", "mau cek turnitin kak"},
		{"bisa cek plagiatrisme?", "bisa cek plagiarisme?"},
		{"cek plagiarime dong", "cek plagiarisme dong"},
		{"mau parafarse maklah", "mau parafrase makalah"},
		{"cek gtpzero jrunal", "cek gptzero jurnal"},
		{"cekai artikel", "cek ai artikel"},
		{"cekturnitin skrpisi", "cek turnitin skripsi"},
		{"ada cek ithenticte kak?", "ada cek ithenticate kak?"},
		{"cari reperensi skrpisi", "cari referensi skripsi"},
		{"bikin artkel", "bikin artikel"},
		{"buat proposl", "buat proposal"},
		{"kirim qrsi kak", "kirim qris kak"},
		{"minta barkode", "minta barcode"},
		{"rekenig nya mana", "rekening nya mana"},
		{"tranfer kemana", "transfer kemana"},
		{"sudha bayr kak", "sudah bayar kak"},
		{"udh trf kak", "sudah transfer kak"},
		{"ini bkti byar", "ini bukti bayar"},
		{"mau revsi kak", "mau revisi kak"},
		{"ada revsii", "ada revisi"},
		{"tolong perbaiky", "tolong perbaiki"},
		{"sudha selsai kak?", "sudah selesai kak?"},
		{"gimana progessnya?", "gimana progresnya?"},
		{"kayak kemaren kak", "kayak kemarin kak"},
		{"seperti seblumnya", "seperti sebelumnya"},
		{"turnitninya brp?", "turnitinnya berapa?"},
		{"qrsinya mana", "qrisnya mana"},
		{"artkel tdi batl kak", "artikel tdi batal kak"},
		{"iyaaa okeee kakk", "iya oke kak"},
		{"dapus exclude", "daftar pustaka exclude"},
		{"dedline bntr lagi", "deadline sebentar lagi"},
		{"maklah cancle", "makalah cancel"},
	}
	for _, tc := range normCases {
		if got := normalizeTypoText(tc.in); got != tc.want {
			t.Errorf("normalizeTypoText(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// Anti-false-positive checks: normal Indonesian words & numeric/code tokens must remain untouched.
	safeWords := []string{
		"bisa", "biasa", "apa", "baru", "lagi", "hari", "baku", "kamar", "bayi",
		"baca", "rp10.000", "14 halaman", "sinta 5", "bab 4", "20%", "3d",
		"kalo bisa", "saya mau tanya", "nama dosen", "hari ini",
	}
	for _, w := range safeWords {
		if got := normalizeTypoText(w); got != w {
			t.Errorf("anti-false-positive violated: normalizeTypoText(%q) = %q, want unchanged", w, got)
		}
	}
}

func TestTypoTolerantDetectorsAndCatalogMatching(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	var created []uuid.UUID
	ensureSvc := func(code, name, cat, skill string, price int64, active bool) uuid.UUID {
		var id uuid.UUID
		if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id) == nil {
			if !active {
				_, _ = pool.Exec(ctx, `UPDATE services SET is_active=FALSE, inactive_reason='Stok kosong test' WHERE id=$1`, id)
			}
			return id
		}
		id = uuid.New()
		reason := ""
		if !active {
			reason = "Stok kosong test"
		}
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, inactive_reason)
			VALUES ($1,$2,$3,$4,$5,$6,'dokumen',$7,1,0,TRUE,$8,$9)
		`, id, brandID, code, name, cat, skill, price, active, reason)
		if err != nil {
			t.Fatalf("insert service %s: %v", code, err)
		}
		created = append(created, id)
		return id
	}

	var prevIthActive bool
	var prevIthReason string
	var hadIth bool
	if pool.QueryRow(ctx, `SELECT is_active, COALESCE(inactive_reason,'') FROM services WHERE brand_id=$1 AND UPPER(code)='CEK-ITHENTICATE' LIMIT 1`, brandID).Scan(&prevIthActive, &prevIthReason) == nil {
		hadIth = true
	}

	ensureSvc("CEK-TURNITIN", "Cek Turnitin", "Pengecekan Plagiasi & AI", "turnitin", 10000, true)
	ensureSvc("CEK-AI-GPTZERO", "Cek AI (GPTZero)", "Pengecekan Plagiasi & AI", "turnitin", 12000, true)
	ensureSvc("CEK-ITHENTICATE", "Cek iThenticate", "Pengecekan Plagiasi & AI", "turnitin", 25000, false)
	ensureSvc("PRF-20", "Parafrase Turnitin (<20%)", "Jasa Parafrase (Turnitin)", "parafrase", 65000, true)
	ensureSvc("TKT-MAKALAH", "Makalah", "Tugas & Karya Tulis", "makalah", 30000, true)
	ensureSvc("TKT-ARTIKEL", "Artikel", "Tugas & Karya Tulis", "artikel", 50000, true)
	ensureSvc("PROP-FULL-1X", "Proposal Full", "Pembuatan Proposal (Bab 1–3)", "proposal", 250000, true)
	ensureSvc("TKT-REF-S", "Pencarian Referensi (<20)", "Tugas & Karya Tulis", "referensi", 2000, true)

	t.Cleanup(func() {
		for _, id := range created {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
		if hadIth {
			_, _ = pool.Exec(ctx, `UPDATE services SET is_active=$2, inactive_reason=$3 WHERE brand_id=$1 AND UPPER(code)='CEK-ITHENTICATE'`, brandID, prevIthActive, prevIthReason)
		}
	})

	svcCases := []struct {
		msg  string
		want string
	}{
		{"mau cek turnitni kak", "CEK-TURNITIN"},
		{"bisa cek plagiarime?", "CEK-TURNITIN"},
		{"bisa cek plagiatrisme kak?", "CEK-TURNITIN"},
		{"mau parafarse maklah ini", "PRF-20"},
		{"cek gtpzero jrunal", "CEK-AI-GPTZERO"},
		{"cekai artikel ini", "CEK-AI-GPTZERO"},
		{"cari reperensi skrpisi", "TKT-REF-S"},
		{"mau bikin artkel", "TKT-ARTIKEL"},
		{"buat proposl", "PROP-FULL-1X"},
	}
	for _, tc := range svcCases {
		_, code, _, _, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, tc.msg)
		if !ok || !strings.EqualFold(code, tc.want) {
			t.Errorf("matchBrandServiceForMessage(%q) = ok:%v code:%q, want %q", tc.msg, ok, code, tc.want)
		}
	}

	// Inactive service typo match
	if name, _, _, _, ok := srv.matchInactiveBrandServiceForMessage(ctx, brandID, "ada cek ithenticte kak?"); !ok || !strings.Contains(strings.ToLower(name), "ithenticate") {
		t.Fatalf("expected inactive match for 'ada cek ithenticte kak?', got ok=%v name=%q", ok, name)
	}

	// Negated service with typos must NOT match Artikel
	if _, code, _, _, _, ok := srv.matchBrandServiceForMessage(ctx, brandID, "artkel tdi batl kak"); ok && code == "TKT-ARTIKEL" {
		t.Fatalf("expected negated typo 'artkel tdi batl kak' NOT to match TKT-ARTIKEL")
	}

	// Payment destination typos
	for _, m := range []string{"kirim qrsi kak", "minta barkode", "rekenig nya mana", "tranfer kemana"} {
		if !isPaymentDestinationRequest(m) {
			t.Errorf("expected isPaymentDestinationRequest(%q)=true", m)
		}
	}
	// Payment report typos
	for _, m := range []string{"sudha bayr kak", "udah tranfer", "ini bkti byar", "udh trf"} {
		if !isPaymentReportMessage(m, false) {
			t.Errorf("expected isPaymentReportMessage(%q)=true", m)
		}
	}
	// Revision request typos
	for _, m := range []string{"mau revsi kak", "ada revsii", "tolong perbaiky"} {
		if !isRevisionRequestIntent(m) {
			t.Errorf("expected isRevisionRequestIntent(%q)=true", m)
		}
	}
	// Upfront check order intent typos
	for _, m := range []string{"mau cekk turnitni", "cekin gtpzero kak"} {
		if !isUpfrontCheckOrderIntent(m) {
			t.Errorf("expected isUpfrontCheckOrderIntent(%q)=true", m)
		}
	}
	// Status inquiry typos
	for _, m := range []string{"sudha selsai kak?", "gimana progess tugas saya?"} {
		if !isOrderStatusInquiry(m) {
			t.Errorf("expected isOrderStatusInquiry(%q)=true", m)
		}
	}
	// Past order reference typos
	for _, m := range []string{"kayak kemaren kak", "sama seperti seblumnya"} {
		if !isPastOrderReference(m) {
			t.Errorf("expected isPastOrderReference(%q)=true", m)
		}
	}
}
