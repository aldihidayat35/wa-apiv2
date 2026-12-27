package seed

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/auth"
)

// Deterministic UUIDs make seeding 100% idempotent across repeated runs.
var (
	OwnerVeraID      = uuid.MustParse("11111111-1111-4111-8111-111111111101")
	WorkerRaniID     = uuid.MustParse("11111111-1111-4111-8111-111111111102")
	WorkerDitoID     = uuid.MustParse("11111111-1111-4111-8111-111111111103")
	WorkerSariID     = uuid.MustParse("11111111-1111-4111-8111-111111111104")
	AffiliateAUserID = uuid.MustParse("11111111-1111-4111-8111-111111111105")
	AffiliateBUserID = uuid.MustParse("11111111-1111-4111-8111-111111111106")

	AffiliateAAccID = uuid.MustParse("22222222-2222-4222-8222-222222222201")
	AffiliateBAccID = uuid.MustParse("22222222-2222-4222-8222-222222222202")
	RefCodeAID      = uuid.MustParse("22222222-2222-4222-8222-222222222301")
	RefCodeBID      = uuid.MustParse("22222222-2222-4222-8222-222222222302")
	RuleV1ID        = uuid.MustParse("22222222-2222-4222-8222-222222222401")

	ServiceVideoID   = uuid.MustParse("33333333-3333-4333-8333-333333333301")
	ServiceMakalahID = uuid.MustParse("33333333-3333-4333-8333-333333333302")
	ServicePPTID     = uuid.MustParse("33333333-3333-4333-8333-333333333303")
	ServiceWebID     = uuid.MustParse("33333333-3333-4333-8333-333333333304")

	CustP01ID = uuid.MustParse("44444444-4444-4444-8444-444444444401")
	CustP02ID = uuid.MustParse("44444444-4444-4444-8444-444444444402")
	CustP03ID = uuid.MustParse("44444444-4444-4444-8444-444444444403")
	CustD04ID = uuid.MustParse("44444444-4444-4444-8444-444444444404")

	ConvP01ID = uuid.MustParse("55555555-5555-4555-8555-555555555501")
	ConvP02ID = uuid.MustParse("55555555-5555-4555-8555-555555555502")
	ConvP03ID = uuid.MustParse("55555555-5555-4555-8555-555555555503")
	ConvD04ID = uuid.MustParse("55555555-5555-4555-8555-555555555504")

	OrderP01ID  = uuid.MustParse("66666666-6666-4666-8666-666666666601")
	OrderP02AID = uuid.MustParse("66666666-6666-4666-8666-666666666602")
	OrderP02BID = uuid.MustParse("66666666-6666-4666-8666-666666666603")
	OrderP02CID = uuid.MustParse("66666666-6666-4666-8666-666666666604")
	OrderP03AID = uuid.MustParse("66666666-6666-4666-8666-666666666605")
)

const DevPassword = "DemoPassword123!"

// Run populates the idempotent PRD 12.2 synthetic dataset for local dev and automated testing.
func Run(ctx context.Context, pool *pgxpool.Pool) error {
	pwHash, err := auth.HashPassword(DevPassword)
	if err != nil {
		return fmt.Errorf("hash dev password: %w", err)
	}

	users := []struct {
		id     uuid.UUID
		email  string
		name   string
		phone  string
		role   string
		avatar string
	}{
		{OwnerVeraID, "vera@ping.local", "Vera", "+6281234567890", "owner", "vera"},
		{WorkerRaniID, "rani@ping.local", "Rani", "+6281200000101", "worker", "rani"},
		{WorkerDitoID, "dito@ping.local", "Dito", "+6281200000102", "worker", "dito"},
		{WorkerSariID, "sari@ping.local", "Sari", "+6281200000103", "worker", "sari"},
		{AffiliateAUserID, "afilia.a@ping.local", "Afiliasi A (Nadia)", "+6281200000201", "affiliate", "nadia"},
		{AffiliateBUserID, "afilia.b@ping.local", "Afiliasi B (Rama)", "+6281200000202", "affiliate", "rama"},
	}

	for _, u := range users {
		_, err := pool.Exec(ctx, `
			INSERT INTO users (id, email, password_hash, full_name, phone, role, is_active, avatar_seed)
			VALUES ($1, $2, $3, $4, $5, $6, TRUE, $7)
			ON CONFLICT (id) DO NOTHING
		`, u.id, u.email, pwHash, u.name, u.phone, u.role, u.avatar)
		if err != nil {
			return fmt.Errorf("seed user %s: %w", u.email, err)
		}
	}

	// Worker skills
	skills := []struct {
		userID uuid.UUID
		skill  string
	}{
		{WorkerRaniID, "makalah"},
		{WorkerRaniID, "ppt"},
		{WorkerDitoID, "makalah"},
		{WorkerDitoID, "ppt"},
		{WorkerSariID, "video_animasi"},
		{WorkerSariID, "editing_video"},
	}
	for _, s := range skills {
		if _, err := pool.Exec(ctx, `
			INSERT INTO worker_skills (user_id, skill_code, approved_by)
			VALUES ($1, $2, $3)
			ON CONFLICT (user_id, skill_code) DO NOTHING
		`, s.userID, s.skill, OwnerVeraID); err != nil {
			return fmt.Errorf("seed skill %s: %w", s.skill, err)
		}
	}

	// Affiliate accounts & referral codes
	if _, err := pool.Exec(ctx, `
		INSERT INTO affiliate_accounts (id, user_id, display_code, status) VALUES
			($1, $3, 'AF-A01', 'active'),
			($2, $4, 'AF-B01', 'active')
		ON CONFLICT (id) DO NOTHING
	`, AffiliateAAccID, AffiliateBAccID, AffiliateAUserID, AffiliateBUserID); err != nil {
		return fmt.Errorf("seed affiliates: %w", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO payout_accounts (id, affiliate_id, bank_name, account_number, account_holder, is_default) VALUES
			('22222222-2222-4222-8222-222222222501', $1, 'BCA', '1234567890', 'Nadia Putri', TRUE),
			('22222222-2222-4222-8222-222222222502', $2, 'Mandiri', '987654321000', 'Rama Wijaya', TRUE)
		ON CONFLICT (id) DO NOTHING
	`, AffiliateAAccID, AffiliateBAccID); err != nil {
		return fmt.Errorf("seed payout accounts: %w", err)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO referral_codes (id, affiliate_id, code, is_active) VALUES
			($1, $3, 'NADIA10', TRUE),
			($2, $4, 'RAMA10', TRUE)
		ON CONFLICT (id) DO NOTHING
	`, RefCodeAID, RefCodeBID, AffiliateAAccID, AffiliateBAccID); err != nil {
		return fmt.Errorf("seed referral codes: %w", err)
	}

	// Default brand assignments for seeded workers & affiliates
	defaultBrandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")
	for _, uid := range []uuid.UUID{WorkerRaniID, WorkerDitoID, WorkerSariID, AffiliateAUserID, AffiliateBUserID} {
		_, _ = pool.Exec(ctx, `
			INSERT INTO user_brand_assignments (user_id, brand_id, can_cs, created_by)
			VALUES ($1, $2, FALSE, $3)
			ON CONFLICT (user_id, brand_id) DO NOTHING
		`, uid, defaultBrandID, OwnerVeraID)
	}

	if _, err := pool.Exec(ctx, `
		INSERT INTO commission_rules (
			id, version, customer_discount_type, customer_discount_value,
			first_order_rate_bps, first_order_cap, repeat_order_rate_bps, repeat_order_cap,
			basis, min_withdrawal, point_conversion_rate, payout_eta_days, is_active, created_by
		) VALUES (
			$1, 1, 'fixed', 0,
			1000, 50000, 500, 25000,
			'after_discount', 50000, 1, 2, TRUE, $2
		)
		ON CONFLICT (id) DO NOTHING
	`, RuleV1ID, OwnerVeraID); err != nil {
		return fmt.Errorf("seed commission rules: %w", err)
	}

	// Catalog services
	services := []struct {
		id     uuid.UUID
		code   string
		name   string
		cat    string
		skill  string
		price  int64
		days   int
		rev    int
		fixed  bool
	}{
		{ServiceVideoID, "VID-ANIM", "Video Animasi Paket Standar", "video", "video_animasi", 500000, 3, 2, true},
		{ServiceMakalahID, "MKL-STD", "Pembuatan Makalah Akademik", "umum", "makalah", 250000, 2, 2, true},
		{ServicePPTID, "PPT-PRO", "Presentasi PowerPoint Profesional", "umum", "ppt", 150000, 2, 2, true},
		{ServiceWebID, "WEB-CUST", "Pemrograman Web / Khusus", "khusus", "pemrograman", 1000000, 7, 2, false},
	}
	for _, s := range services {
		if _, err := pool.Exec(ctx, `
			INSERT INTO services (id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active)
			VALUES ($1, $2, $3, $4, $5, 'paket', $6, $7, $8, $9, TRUE)
			ON CONFLICT (id) DO NOTHING
		`, s.id, s.code, s.name, s.cat, s.skill, s.price, s.days, s.rev, s.fixed); err != nil {
			return fmt.Errorf("seed service %s: %w", s.code, err)
		}
	}

	// Customers (PRD 12.2 + 1 friendly chat for Mint Pop 4-row preview)
	customers := []struct {
		id     uuid.UUID
		jid    string
		phone  string
		name   string
		avatar string
		source string
		affID  *uuid.UUID
	}{
		{CustP01ID, "6281234560001@s.whatsapp.net", "+62 812-3456-0001", "Budi Santoso", "budi", "instagram", nil},
		{CustP02ID, "6281234560002@s.whatsapp.net", "+62 812-3456-0002", "Siti Rahma", "siti", "instagram", nil},
		{CustP03ID, "6281234560003@s.whatsapp.net", "+62 812-3456-0003", "Andi Pratama", "andi", "referral", &AffiliateAAccID},
		{CustD04ID, "6281234560004@s.whatsapp.net", "+62 812-3456-0004", "Dewi Lestari", "dewi", "instagram", nil},
	}
	for _, c := range customers {
		if _, err := pool.Exec(ctx, `
			INSERT INTO customers (id, wa_jid, phone, name, avatar_seed, latest_source, referred_by_affiliate_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (id) DO NOTHING
		`, c.id, c.jid, c.phone, c.name, c.avatar, c.source, c.affID); err != nil {
			return fmt.Errorf("seed customer %s: %w", c.name, err)
		}
	}

	now := time.Now().UTC()
	convs := []struct {
		id      uuid.UUID
		custID  uuid.UUID
		preview string
		unread  int
		ago     time.Duration
	}{
		{ConvP01ID, CustP01ID, "Kak, bisa dibantu cek status pesanan saya?", 2, 12 * time.Minute},
		{ConvP02ID, CustP02ID, "Terima kasih, sudah saya terima. 🙏", 0, 46 * time.Minute},
		{ConvP03ID, CustP03ID, "Apakah kode referral masih bisa dipakai minggu ini?", 1, 83 * time.Minute},
		{ConvD04ID, CustD04ID, "Baik, saya tunggu update-nya ya.", 0, 117 * time.Minute},
	}
	for _, cv := range convs {
		ts := now.Add(-cv.ago)
		if _, err := pool.Exec(ctx, `
			INSERT INTO conversations (id, customer_id, ai_mode, unread_count, last_message_at, last_message_preview)
			VALUES ($1, $2, 'copilot', $3, $4, $5)
			ON CONFLICT (id) DO NOTHING
		`, cv.id, cv.custID, cv.unread, ts, cv.preview); err != nil {
			return fmt.Errorf("seed conversation: %w", err)
		}
	}

	// Orders (P01 direct video DP 30%, P02 three concurrent orders, P03 affiliate first order)
	orders := []struct {
		id        uuid.UUID
		code      string
		custID    uuid.UUID
		svcID     uuid.UUID
		title     string
		status    string
		payStatus string
		total     int64
		dpPct     int
		dpAmt     int64
		paid      int64
		rem       int64
		affID     *uuid.UUID
		needsPrc  bool
		dueDays   int
	}{
		{OrderP01ID, "ORD-2026-001", CustP01ID, ServiceVideoID, "Video Animasi Promo UMKM", "active", "dp_paid", 500000, 30, 150000, 150000, 350000, nil, false, 2},
		{OrderP02AID, "ORD-2026-002", CustP02ID, ServiceMakalahID, "Makalah Manajemen Operasional", "active", "paid_full", 250000, 100, 250000, 250000, 0, nil, false, 1},
		{OrderP02BID, "ORD-2026-003", CustP02ID, ServicePPTID, "Slide Presentasi Seminar", "active", "dp_paid", 150000, 30, 45000, 45000, 105000, nil, false, 3},
		{OrderP02CID, "ORD-2026-004", CustP02ID, ServiceWebID, "Landing Page Kustom (Butuh Harga)", "draft", "unpaid", 0, 30, 0, 0, 0, nil, true, 7},
		{OrderP03AID, "ORD-2026-005", CustP03ID, ServiceWebID, "Paket Sistem Reservasi Klinik", "active", "dp_paid", 1000000, 30, 300000, 300000, 700000, &AffiliateAAccID, false, 5},
	}
	for _, o := range orders {
		dl := now.Add(time.Duration(o.dueDays) * 24 * time.Hour)
		if _, err := pool.Exec(ctx, `
			INSERT INTO orders (
				id, order_code, customer_id, service_id, title, status, payment_status,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
				deadline_at, affiliate_id, needs_owner_price
			) VALUES (
				$1, $2, $3, $4, $5, $6, $7,
				$8, 0, $8, $9, $10, $11, $12,
				$13, $14, $15
			)
			ON CONFLICT (id) DO NOTHING
		`, o.id, o.code, o.custID, o.svcID, o.title, o.status, o.payStatus, o.total, o.dpPct, o.dpAmt, o.paid, o.rem, dl, o.affID, o.needsPrc); err != nil {
			return fmt.Errorf("seed order %s: %w", o.code, err)
		}
	}

	// Assignments for Worker & Owner review preview
	assignments := []struct {
		id       uuid.UUID
		orderID  uuid.UUID
		execType string
		status   string
		workerID *uuid.UUID
		fee      int64
		cat      string
		skill    string
		summary  string
		dueDays  int
	}{
		{uuid.MustParse("77777777-7777-4777-8777-777777777701"), OrderP01ID, "worker", "open", nil, 200000, "video", "video_animasi", "Video animasi 60 detik produk minuman herbal (brief terkonfirmasi).", 2},
		{uuid.MustParse("77777777-7777-4777-8777-777777777702"), OrderP02AID, "worker", "awaiting_review", &WorkerRaniID, 100000, "umum", "makalah", "Makalah 12 halaman daftar pustaka APA edisi 7.", 1},
		{uuid.MustParse("77777777-7777-4777-8777-777777777703"), OrderP02BID, "worker", "open", nil, 60000, "umum", "ppt", "15 slide presentasi bersih untuk seminar kewirausahaan.", 3},
	}
	for _, a := range assignments {
		dl := now.Add(time.Duration(a.dueDays) * 24 * time.Hour)
		if _, err := pool.Exec(ctx, `
			INSERT INTO assignments (id, order_id, executor_type, status, worker_id, worker_fee, category, required_skill, deadline_at, public_summary)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (id) DO NOTHING
		`, a.id, a.orderID, a.execType, a.status, a.workerID, a.fee, a.cat, a.skill, dl, a.summary); err != nil {
			return fmt.Errorf("seed assignment: %w", err)
		}
	}

	// Deterministic 7-day messages for realistic Mint Pop dashboard chart
	dailyPatterns := []struct {
		daysAgo  int
		inbound  int
		outbound int
	}{
		{6, 16, 15},
		{5, 18, 17},
		{4, 15, 14},
		{3, 20, 19},
		{2, 23, 21},
		{1, 19, 18},
		{0, 17, 16},
	}
	convIDs := []uuid.UUID{ConvP01ID, ConvP02ID, ConvP03ID, ConvD04ID}
	todayStart := time.Date(now.Year(), now.Month(), now.Day(), 9, 0, 0, 0, time.UTC)

	for _, dp := range dailyPatterns {
		dayBase := todayStart.AddDate(0, 0, -dp.daysAgo)
		for i := 0; i < dp.inbound; i++ {
			gwID := fmt.Sprintf("SEED-IN-D%d-%02d", dp.daysAgo, i)
			msgID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(gwID))
			cvID := convIDs[i%len(convIDs)]
			ts := dayBase.Add(time.Duration(i*15) * time.Minute)
			if _, err := pool.Exec(ctx, `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1, $2, 'sim-main', $3, 'inbound', 'customer', 'text', $4, 'delivered', $5)
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, msgID, cvID, gwID, fmt.Sprintf("Pesan simulasi pelanggan #%d", i+1), ts); err != nil {
				return fmt.Errorf("seed inbound msg: %w", err)
			}
		}
		for i := 0; i < dp.outbound; i++ {
			gwID := fmt.Sprintf("SEED-OUT-D%d-%02d", dp.daysAgo, i)
			msgID := uuid.NewSHA1(uuid.NameSpaceOID, []byte(gwID))
			cvID := convIDs[i%len(convIDs)]
			status := "delivered"
			if i == dp.outbound-1 {
				status = "sent"
			}
			ts := dayBase.Add(time.Duration(i*15+3) * time.Minute)
			if _, err := pool.Exec(ctx, `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
				VALUES ($1, $2, 'sim-main', $3, 'outbound', 'ai', 'text', $4, $5, $6)
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, msgID, cvID, gwID, fmt.Sprintf("Balasan simulasi sistem #%d", i+1), status, ts); err != nil {
				return fmt.Errorf("seed outbound msg: %w", err)
			}
		}
	}

	// Commission & wallet preview for Affiliate A (Rp50.000 pending from P03 first order)
	commID := uuid.MustParse("88888888-8888-4888-8888-888888888801")
	if _, err := pool.Exec(ctx, `
		INSERT INTO commissions (id, order_id, affiliate_id, rule_id, order_classification, basis_amount, rate_bps, cap_amount, computed_amount, status, decision_seq)
		VALUES ($1, $2, $3, $4, 'first', 1000000, 1000, 50000, 50000, 'pending', 1)
		ON CONFLICT (order_id) DO NOTHING
	`, commID, OrderP03AID, AffiliateAAccID, RuleV1ID); err != nil {
		return fmt.Errorf("seed commission: %w", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO wallet_entries (id, affiliate_id, order_id, commission_id, bucket, delta_amount, entry_type, reason, created_by)
		VALUES ('88888888-8888-4888-8888-888888888901', $1, $2, $3, 'pending', 50000, 'commission_pending', 'DP terverifikasi order pertama P03 (simulasi)', $4)
		ON CONFLICT (id) DO NOTHING
	`, AffiliateAAccID, OrderP03AID, commID, OwnerVeraID); err != nil {
		return fmt.Errorf("seed wallet entry: %w", err)
	}

	// Notifications
	notifs := []struct {
		id     uuid.UUID
		userID uuid.UUID
		title  string
		body   string
		cat    string
		objT   string
		objID  string
	}{
		{uuid.MustParse("99999999-9999-4999-8999-999999999901"), OwnerVeraID, "Persetujuan Harga Khusus", "Order ORD-2026-004 dari Siti Rahma menunggu penetapan harga.", "price", "order", OrderP02CID.String()},
		{uuid.MustParse("99999999-9999-4999-8999-999999999902"), OwnerVeraID, "Hasil Menunggu Pemeriksaan", "Rani mengajukan hasil untuk ORD-2026-002 (Makalah Manajemen Operasional).", "review", "order", OrderP02AID.String()},
		{uuid.MustParse("99999999-9999-4999-8999-999999999903"), OwnerVeraID, "Tugas Belum Diklaim", "ORD-2026-001 (Video Animasi) masih terbuka di bursa worker.", "job", "order", OrderP01ID.String()},
		{uuid.MustParse("99999999-9999-4999-8999-999999999904"), WorkerSariID, "Tugas Baru Tersedia", "Video Animasi Promo UMKM — fee Rp200.000.", "job", "order", OrderP01ID.String()},
		{uuid.MustParse("99999999-9999-4999-8999-999999999905"), AffiliateAUserID, "Komisi Tertunda Tercatat", "Rp50.000 dari order pertama referral Anda (ORD-2026-005).", "commission", "order", OrderP03AID.String()},
	}
	for _, n := range notifs {
		if _, err := pool.Exec(ctx, `
			INSERT INTO notifications (id, user_id, title, body, category, object_type, object_id, is_read)
			VALUES ($1, $2, $3, $4, $5, $6, $7, FALSE)
			ON CONFLICT (id) DO NOTHING
		`, n.id, n.userID, n.title, n.body, n.cat, n.objT, n.objID); err != nil {
			return fmt.Errorf("seed notification: %w", err)
		}
	}

	// Default templates (F04 / F05)
	templates := []struct {
		code    string
		title   string
		body    string
		trigger string
		cat     string
	}{
		{"salam", "Sapaan Pembuka", "Halo Kak! Terima kasih sudah menghubungi kami. Layanan apa yang sedang Kakak butuhkan?", "#salam", "umum"},
		{"tanya-paket", "Pertanyaan Kebutuhan", "Boleh informasikan jenis layanan, tenggat waktu, dan contoh/lampiran agar kami buatkan penawaran tepat ya Kak?", "#tanya", "sales"},
		{"payment", "Template Tautan Invoice", "Berikut rincian & tautan pembayaran resmi pesanan {{order_code}} sebesar {{amount}}: {{payment_url}}", "#payment", "pembayaran"},
		{"send", "Template Pengiriman Hasil", "Halo Kak, berikut file hasil final untuk pesanan {{order_code}} yang sudah disetujui dan lunas.", "#send", "pengiriman"},
	}
	for _, t := range templates {
		if _, err := pool.Exec(ctx, `
			INSERT INTO templates (id, code, title, body, trigger_keyword, category, is_active)
			VALUES ($1, $2, $3, $4, $5, $6, TRUE)
			ON CONFLICT (id) DO NOTHING
		`, uuid.NewSHA1(uuid.NameSpaceOID, []byte("TPL-"+t.code)), t.code, t.title, t.body, t.trigger, t.cat); err != nil {
			return fmt.Errorf("seed template %s: %w", t.code, err)
		}
	}

	return nil
}
