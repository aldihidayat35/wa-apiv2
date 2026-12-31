package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

var appGuideAllTopics = []ai.AppGuideManualTopic{
	{
		ID:       "dashboard",
		Category: "Utama",
		Title:    "Dashboard",
		Route:    "/dashboard",
		Roles:    []string{"owner"},
		Keywords: []string{"dashboard", "beranda", "statistik", "grafik", "omzet", "pesan dibalas ai", "1 tahun"},
		Summary:  "Ringkasan performa bisnis 1 tahun penuh (progres bulanan), jumlah pesan dibalas AI, pesanan, omzet, dan perbandingan antar-brand.",
		Steps: []string{
			"Buka menu Dashboard dari sidebar kiri.",
			"Gunakan dropdown Pilih Brand di navbar atas (atau menu profil di mobile) untuk memfilter Semua Brand atau brand tertentu.",
			"Pantau grafik aktivitas pesan 1 tahun serta kartu statistik pesanan & pendapatan.",
		},
	},
	{
		ID:       "inbox",
		Category: "CRM",
		Title:    "Chat / Inbox WhatsApp",
		Route:    "/inbox",
		Roles:    []string{"owner", "worker"},
		Keywords: []string{"chat", "inbox", "wa", "whatsapp", "sesi", "auto", "manual", "copilot", "pin", "reset memori", "koreksi ai", "quote", "reply", "swipe", "mobile", "draft", "asisten ai admin"},
		Summary:  "Kelola seluruh percakapan WhatsApp dalam satu layar. Sesi WA terakhir otomatis tersimpan saat dibuka kembali, lengkap dengan kontrol Auto/Manual/Copilot, Quote/Reply, Pin, Reset Memori, Koreksi AI, dan Panel Kanan Manajemen Pesanan.",
		Steps: []string{
			"Di atas daftar chat, pilih sesi WA di sebelah kiri dan atur tombol Auto AI Sesi di sebelah kanan.",
			"Klik ikon kaca pembesar sejajar dengan header chat untuk memunculkan search bar & filter.",
			"Di header ruang chat: gunakan tombol Pin, Reset Memori (ikon otak), mute, serta dropdown mode Auto/Manual/Copilot per kontak.",
			"Di HP/mobile, tampilan berlapis: ketuk kontak untuk membuka chat, ketuk ikon tanda seru (!) untuk membuka Manajemen Pesanan, lalu geser ke kanan untuk kembali.",
			"Klik tombol 'Koreksi AI' di bawah balasan AI untuk mengajarkan jawaban yang lebih tepat langsung ke Pelatihan AI.",
			"Di bagian bawah Panel Kanan terdapat Asisten AI Admin untuk menanyakan ringkasan chat, analisis poin revisi, atau mencatat order/revisi dengan satu klik.",
		},
		Tips: []string{
			"Reset Memori membuat AI melupakan konteks obrolan lama agar tidak bentrok, tetapi AI tetap bisa menelusuri ulang riwayat bila diminta secara eksplisit.",
			"Draft pesanan yang belum dibayar otomatis dihapus/kedaluwarsa setelah 24 jam tidak aktif agar memori AI tetap bersih.",
			"Badge AUTO / MANUAL / COPILOT / GRUP tampil di bawah foto profil kontak, dan nomor HP tampil kecil di bawah nama klien.",
		},
	},
	{
		ID:       "manual_qris",
		Category: "Pembayaran",
		Title:    "Kirim QRIS Dinamis Manual (Web & HP)",
		Route:    "/inbox",
		Roles:    []string{"owner"},
		Keywords: []string{"qris", "dinamis", "manual", "pay", "#pay", "hp", "mobile", "barcode", "kirim qris", "nominal", "bayar"},
		Summary:  "Kirim gambar QRIS dinamis sesuai nominal khusus kapan saja, baik lewat tombol QRIS di web/mobile maupun langsung dari WhatsApp di HP menggunakan perintah #pay.",
		Steps: []string{
			"Lewat Web/Mobile CatChat: buka chat klien di /inbox, ketuk ikon QRIS di samping kolom ketik pesan, isi nominal & label opsional, lalu kirim.",
			"Lewat WhatsApp di HP sendiri: ketik #pay-10000 (atau #pay-25000 dp makalah) langsung ke chat klien. Sistem akan otomatis membaca perintah dan mengirimkan gambar QRIS dinamis dengan nominal tersebut.",
			"Pastikan QRIS statis sudah diisi dan aktif di menu Pengaturan (/settings) agar generate QRIS dinamis berhasil.",
		},
		Tips: []string{
			"Jika AI sudah mengarahkan klien untuk membayar/DP di balasan teks, sistem otomatis menempelkan gambar QRIS dinamis dalam 1 bubble bersama teksnya.",
		},
	},
	{
		ID:       "owner_wa_commands",
		Category: "Pembayaran",
		Title:    "Perintah WA Owner (ACC, Tolak, Harga Fleksibel & Telepon Pengingat)",
		Route:    "/actions",
		Roles:    []string{"owner"},
		Keywords: []string{"acc", "tolak", "verifikasi", "bukti bayar", "pelunasan", "dp", "revisi", "harga fleksibel", "telepon", "call", "10 menit", "prioritas", "deadline", "owner"},
		Summary:  "Owner dapat memverifikasi pembayaran, menyetujui/menolak revisi, dan menentukan harga fleksibel cukup dengan membalas (reply) pesan notifikasi dari sistem di WhatsApp pribadi Owner.",
		Steps: []string{
			"Verifikasi DP / Lunas / Pelunasan: reply pesan notifikasi bukti pembayaran (yang sudah disertai screenshot & hasil analisis Vision) dengan kata ACC.",
			"ACC Revisi: reply pesan draft revisi dengan ACC (label ungu 'Revisi' & catatan revisi otomatis aktif). Untuk menolak, reply dengan TOLAK <alasan> agar draft terhapus dan alasan dikirim sopan ke klien.",
			"Harga Fleksibel (Video Editing / Desain Grafis / 3D Modeling): reply pesan permintaan harga dengan contoh '150k dp 50k', '150k lunas', atau cukup '150k' (DP otomatis 20–30%).",
			"Telepon Pengingat Otomatis: bila pesan notifikasi Owner belum dibalas dalam 10 menit, aplikasi otomatis mencoba menelepon nomor WA Owner.",
		},
		Tips: []string{
			"Setelah DP/Pelunasan di-ACC, sistem otomatis mengirim rekap antrean pesanan berdasarkan prioritas deadline ke WA Owner.",
			"Pastikan Nomor WhatsApp Owner sudah benar di menu Pengaturan (/settings).",
		},
	},
	{
		ID:       "dnd_mode",
		Category: "Utama",
		Title:    "Masa Kerja / Mode DND & Telepon Bangun",
		Route:    "/dashboard",
		Roles:    []string{"owner"},
		Keywords: []string{"dnd", "masa kerja", "istirahat", "tidur", "jam kerja", "bangun", "telepon", "30 menit", "deadline"},
		Summary:  "Atur jadwal istirahat (mis. 01:00–06:00) agar AI tidak menyanggupi deadline di jam tersebut dan WA otomatis menelepon Owner 30 menit sebelum mode DND berakhir.",
		Steps: []string{
			"Klik foto profil Anda di kanan atas navbar.",
			"Pada bagian 'Masa Kerja / DND', pilih preset cepat (2 Jam, 4 Jam, 6 Jam, atau 01:00–06:00) atau atur jam Mulai & Sampai lalu klik 'Aktifkan DND'.",
			"Untuk mengakhiri lebih cepat, buka kembali dropdown profil lalu klik 'Matikan DND'.",
		},
		Tips: []string{
			"Jika klien tidak meminta deadline di rentang jam DND, AI tidak akan menyebutkan jam istirahat dan tetap mengikuti deadline klien.",
		},
	},
	{
		ID:       "catalog",
		Category: "Bisnis",
		Title:    "Katalog Layanan (Stok Kosong, Harga Fleksibel & SOP Cek)",
		Route:    "/catalog",
		Roles:    []string{"owner"},
		Keywords: []string{"katalog", "layanan", "produk", "harga", "stok", "kosong", "nonaktif", "aktif", "fleksibel", "turnitin", "cek ai", "gptzero", "ithenticate", "sinta", "ojs", "referensi", "filter"},
		Summary:  "Daftar resmi layanan & harga per brand yang langsung dipakai AI saat melayani klien, lengkap dengan toggle stok kosong/nonaktif dan penanda harga fleksibel.",
		Steps: []string{
			"Buka menu Katalog untuk menambah, mengedit harga, mengubah form, atau menghapus layanan.",
			"Untuk layanan yang sedang habis/tidak tersedia (mis. Cek iThenticate), nonaktifkan toggle status aktif dan isi alasannya. AI akan otomatis menjawab bahwa layanan tersebut sedang kosong sementara.",
			"Untuk layanan yang harganya tidak pasti (Video Editing, Desain Grafis, 3D Modeling), matikan opsi Harga Tetap agar AI wajib menanyakan harga fix & DP ke Owner sebelum deal.",
		},
		Tips: []string{
			"SOP Cek Turnitin & Cek AI (GPTZero): keduanya tanpa form pemesanan, langsung kirim QRIS + minta file secara fleksibel, serta mendukung reorder dan double order.",
			"Khusus Cek AI (GPTZero) TIDAK memiliki pengaturan filter (berbeda dengan Cek Turnitin yang bisa exclude daftar pustaka/kutipan).",
		},
	},
	{
		ID:       "orders",
		Category: "Bisnis",
		Title:    "Pesanan & Pelunasan (Upload / Paste Screenshot)",
		Route:    "/orders",
		Roles:    []string{"owner"},
		Keywords: []string{"pesanan", "order", "detail", "pelunasan", "qc", "selesai", "upload", "file hasil", "paste", "screenshot", "ctrl+v", "batalkan draft", "batal"},
		Summary:  "Kelola semua pesanan tercatat (pesanan baru masuk setelah DP/pembayaran di-ACC), lakukan QC, upload file hasil terkunci, dan kirim tagihan pelunasan disertai lampiran/paste gambar screenshot.",
		Steps: []string{
			"Buka menu Pesanan dan filter berdasarkan status (Semua, Butuh Harga, Aktif, Menunggu QC, Selesai).",
			"Klik 'Kelola Detail' pada pesanan untuk melihat brief, invoice, riwayat pembayaran, dan pengiriman file.",
			"Saat meminta pelunasan, Anda bisa melampirkan atau langsung menempel (paste / Ctrl+V) gambar screenshot bukti progres agar klien makin yakin.",
			"Begitu pelunasan di-ACC Owner lewat WA, file hasil terkunci otomatis terkirim ke klien.",
		},
	},
	{
		ID:       "ai_training",
		Category: "CRM",
		Title:    "Pelatihan AI (Agent, Skill, Knowledge Base & Q&A)",
		Route:    "/ai-training",
		Roles:    []string{"owner"},
		Keywords: []string{"pelatihan ai", "training", "agent", "skill", "knowledge", "kb", "memori", "qna", "q&a", "prompt", "export", "import", "simulasi"},
		Summary:  "Pusat pelatihan AI per brand untuk mengatur karakter/prompt, menambah Skill khusus, mengunggah dokumen Knowledge Base (PDF/DOCX/teks), mengelola memori klien, dan mengkurasi contoh Q&A.",
		Steps: []string{
			"Buka menu Pelatihan AI lalu pilih agent brand yang ingin dilatih.",
			"Atur tab Skill untuk instruksi kondisional berbasis kata kunci, Knowledge Base untuk SOP/FAQ/dokumen, dan Contoh Q&A untuk melatih gaya bahasa alami.",
			"Gunakan fitur Export/Import untuk membackup atau menyalin konfigurasi agent antar brand.",
		},
	},
	{
		ID:       "ai_lab",
		Category: "CRM",
		Title:    "AI Lab & Visual Zone Tracker",
		Route:    "/ai-lab",
		Roles:    []string{"owner"},
		Keywords: []string{"ai lab", "lab", "simulator", "zona", "flowchart", "tracker", "testing", "lampiran", "uji coba"},
		Summary:  "Sandbox terisolasi untuk mengetes perilaku AI (bisa lampirkan file/gambar dan ketik multi-baris) sambil melihat posisi AI di flowchart zona (Sapaan, Brainstorming, DP, Diproses).",
		Steps: []string{
			"Buka menu AI Lab & Tracker.",
			"Gunakan mode Simulator untuk menguji skenario chat tanpa mengirim pesan WhatsApp sungguhan ke klien.",
			"Perhatikan visual bulatan zona yang menyala agar jelas AI sedang berada di tahap mana.",
		},
	},
	{
		ID:       "automation",
		Category: "CRM",
		Title:    "AI & Otomasi",
		Route:    "/automation",
		Roles:    []string{"owner"},
		Keywords: []string{"otomasi", "automation", "konfigurasi ai", "model", "glm", "sumopod", "reasoning", "debounce", "global ai", "live", "simulator", "nonaktif"},
		Summary:  "Pengaturan inti mesin AI global: aktif/nonaktifkan AI, pilih mode Live atau Simulator, model AI, tingkat Reasoning Effort, Smart Debounce, serta tombol pintas ke Laporan Usage & Tracking AI.",
		Steps: []string{
			"Buka menu AI & Otomasi.",
			"Pastikan toggle AI Global aktif dan mode berada di 'Live' agar AI benar-benar membalas chat klien.",
			"Gunakan tombol 'Laporan Usage' dan 'Tracking AI' di area konfigurasi AI untuk memantau biaya token dan alur berpikir AI secara real-time.",
		},
	},
	{
		ID:       "ai_tracking",
		Category: "CRM",
		Title:    "Tracking AI Real-Time (CLI View)",
		Route:    "/ai-tracking",
		Roles:    []string{"owner"},
		Keywords: []string{"tracking ai", "trace", "real-time", "realtime", "thinking", "reasoning", "log", "gagal", "error", "cli", "kenapa tidak membalas"},
		Summary:  "Pantau setiap langkah kerja AI secara langsung ala CLI: Debounce, Ekstrak File, Vision, Thinking & Reasoning, pengiriman WA/QRIS, eskalasi, hingga alasan jika terjadi kegagalan.",
		Steps: []string{
			"Buka /ai-tracking (atau klik tombol Tracking AI di halaman AI & Otomasi).",
			"Klik salah satu baris trace untuk melihat langkah detail, hasil thinking/reasoning model, output akhir, atau pesan error bila gagal.",
		},
	},
	{
		ID:       "ai_usage",
		Category: "CRM",
		Title:    "Laporan Usage & Biaya AI",
		Route:    "/ai-usage",
		Roles:    []string{"owner"},
		Keywords: []string{"usage", "token", "biaya", "rupiah", "penggunaan", "csv", "export", "vision", "harga token", "kuota"},
		Summary:  "Rincian lengkap pemakaian token, estimasi biaya dalam Rupiah, dan kategori penggunaan (Balas Chat, Stage 1, Vision Bukti Bayar, Asisten AI Admin, AI Guide) dengan export CSV.",
		Steps: []string{
			"Buka /ai-usage (atau klik tombol Laporan Usage di halaman AI & Otomasi).",
			"Pilih rentang waktu (Hari Ini, 7 Hari, 30 Hari, Semua) dan filter berdasarkan kategori atau brand.",
			"Klik Export CSV untuk mengunduh laporan biaya.",
		},
	},
	{
		ID:       "storage",
		Category: "Konfigurasi",
		Title:    "Manajemen Storage",
		Route:    "/storage",
		Roles:    []string{"owner"},
		Keywords: []string{"storage", "penyimpanan", "media", "dokumen", "hapus massal", "bersihkan", "tenggat", "disk", "penuh", "retensi"},
		Summary:  "Lihat seluruh file media & dokumen yang tersimpan dikelompokkan berdasarkan sesi WA, dilengkapi fitur hapus massal dengan filter tanggal/umur (dry-run preview) dan opsi retensi otomatis.",
		Steps: []string{
			"Buka menu Manajemen Storage di kelompok Konfigurasi.",
			"Pilih sesi WA untuk melihat daftar file dan ukuran penyimpanannya.",
			"Gunakan fitur Hapus Massal dengan batas waktu/umur file; tinjau hasil simulasi (dry-run) sebelum mengonfirmasi penghapusan.",
		},
	},
	{
		ID:       "templates",
		Category: "CRM",
		Title:    "Template & Paket Form",
		Route:    "/templates",
		Roles:    []string{"owner"},
		Keywords: []string{"template", "form", "banner", "paket", "webp", "quick reply", "balas cepat", "import", "export"},
		Summary:  "Kelola paket template pesan cepat dan template formulir order (termasuk gambar banner) per brand dan per sesi WA.",
		Steps: []string{
			"Buka menu Template untuk membuat paket baru atau mengedit teks/media template.",
			"Hubungkan paket template ke sesi WA melalui halaman Integrasi API.",
		},
	},
	{
		ID:       "broadcast",
		Category: "CRM",
		Title:    "Broadcast WhatsApp",
		Route:    "/broadcast",
		Roles:    []string{"owner"},
		Keywords: []string{"broadcast", "massal", "kirim massal", "pengumuman", "jadwal", "promo"},
		Summary:  "Kirim pesan pengumuman atau promo terjadwal secara massal ke segmen pelanggan pilihan Anda.",
		Steps: []string{
			"Buka menu Broadcast dan buat kampanye baru.",
			"Pilih brand/sesi, target pelanggan, isi pesan, dan jadwal pengiriman.",
		},
	},
	{
		ID:       "customers",
		Category: "CRM",
		Title:    "Pelanggan",
		Route:    "/customers",
		Roles:    []string{"owner"},
		Keywords: []string{"pelanggan", "customer", "kontak", "catatan", "riwayat order"},
		Summary:  "Direktori pelanggan per brand lengkap dengan riwayat pesanan dan catatan internal admin.",
	},
	{
		ID:       "workers_affiliates",
		Category: "Bisnis",
		Title:    "Worker & Tim / Afiliasi",
		Route:    "/workers",
		Roles:    []string{"owner"},
		Keywords: []string{"worker", "tim", "pekerja", "can_cs", "akses", "afiliasi", "komisi", "withdraw", "pencairan", "referral"},
		Summary:  "Kelola akun Worker (keahlian, penugasan brand, izin Chat CS) di /workers serta program Afiliasi (link referral, aturan komisi, persetujuan pencairan) di /affiliates.",
	},
	{
		ID:       "affiliates_admin",
		Category: "Bisnis",
		Title:    "Afiliasi",
		Route:    "/affiliates",
		Roles:    []string{"owner"},
		Keywords: []string{"afiliasi", "komisi", "payout", "pencairan", "affiliate"},
		Summary:  "Atur mitra afiliasi, aturan komisi, dan proses pencairan saldo afiliasi.",
	},
	{
		ID:       "finance_reports",
		Category: "Bisnis",
		Title:    "Keuangan & Laporan",
		Route:    "/finance",
		Roles:    []string{"owner"},
		Keywords: []string{"keuangan", "finance", "rekonsiliasi", "refund", "laporan", "report", "omzet", "pembayaran"},
		Summary:  "Pantau rekonsiliasi pembayaran, proses refund di /finance, serta ringkasan pendapatan dan export laporan di /reports.",
	},
	{
		ID:       "reports",
		Category: "Bisnis",
		Title:    "Laporan",
		Route:    "/reports",
		Roles:    []string{"owner"},
		Keywords: []string{"laporan", "report", "export", "csv", "ringkasan", "pendapatan"},
		Summary:  "Ringkasan performa pesanan dan omzet per periode atau per brand, siap diekspor.",
	},
	{
		ID:       "brands",
		Category: "Konfigurasi",
		Title:    "Manajemen Brand",
		Route:    "/brands",
		Roles:    []string{"owner"},
		Keywords: []string{"brand", "multi-brand", "bisnis", "warna", "logo brand", "payment settings"},
		Summary:  "Kelola beberapa brand bisnis dalam satu dashboard beserta penugasan worker, device WA, dan pengaturan DP masing-masing brand.",
	},
	{
		ID:       "integrations",
		Category: "Konfigurasi",
		Title:    "Integrasi API & Sesi WA (GOWA)",
		Route:    "/integrations",
		Roles:    []string{"owner"},
		Keywords: []string{"integrasi", "gowa", "api", "qr login", "scan qr", "pairing", "device", "sesi", "webhook", "terputus", "reconnect", "sync"},
		Summary:  "Hubungkan dan pantau sesi WhatsApp (GOWA): buat sesi baru, scan QR / pairing code, reconnect, sinkronisasi webhook, dan pasangkan brand / AI Agent / paket template ke tiap sesi.",
		Steps: []string{
			"Buka menu Integrasi API untuk melihat status koneksi tiap sesi WA.",
			"Jika koneksi terputus, klik Reconnect atau login ulang via QR/pairing code.",
			"Pastikan Webhook tersinkronisasi dan Brand serta AI Agent sudah dipilih pada masing-masing sesi.",
		},
	},
	{
		ID:       "settings_pwa",
		Category: "Konfigurasi",
		Title:    "Pengaturan Global, Branding Dinamis & PWA",
		Route:    "/settings",
		Roles:    []string{"owner"},
		Keywords: []string{"pengaturan", "settings", "nama aplikasi", "logo", "favicon", "pwa", "install", "android", "ios", "safari", "pull reload", "qris statis", "nomor owner", "wa owner"},
		Summary:  "Atur nama & logo aplikasi dinamis (termasuk login, favicon, dan ikon PWA Android/iOS), payload QRIS statis untuk QRIS dinamis, serta nomor WhatsApp Owner.",
		Steps: []string{
			"Isi Nomor WhatsApp Owner dengan format 628... agar semua notifikasi verifikasi & telepon pengingat masuk ke HP Anda.",
			"Unggah/masukkan payload QRIS statis dan aktifkan toggle QRIS agar fitur QRIS dinamis aktif.",
			"Ubah Nama Aplikasi, Logo, dan Favicon sesuai identitas brand — perubahan langsung ikut di ikon instalasi PWA Android/iOS.",
		},
	},
	// Worker topics
	{
		ID:       "worker_jobs",
		Category: "Worker",
		Title:    "Bursa Tugas & Pekerjaan Saya",
		Route:    "/worker",
		Roles:    []string{"worker"},
		Keywords: []string{"bursa tugas", "pekerjaan saya", "upload hasil", "submit", "revisi", "deadline", "worker"},
		Summary:  "Ambil tugas yang tersedia di Bursa Tugas (/worker), pantau pengerjaan aktif di Pekerjaan Saya (/worker/my-jobs), lihat brief, dan unggah file hasil pengerjaan untuk diperiksa Owner (QC).",
		Steps: []string{
			"Buka Bursa Tugas untuk melihat pekerjaan yang sesuai keahlian Anda.",
			"Klik pekerjaan untuk membaca brief lengkap & catatan revisi, lalu unggah file hasil saat selesai.",
		},
	},
	// Affiliate topics
	{
		ID:       "affiliate_home",
		Category: "Afiliasi",
		Title:    "Dashboard Afiliasi & Pencairan",
		Route:    "/affiliate",
		Roles:    []string{"affiliate"},
		Keywords: []string{"afiliasi", "referral", "link", "komisi", "saldo", "rekening", "payout", "pencairan"},
		Summary:  "Pantau klik, pesanan dari link referral Anda, saldo komisi di /affiliate, serta kelola rekening tujuan dan ajukan pencairan di /affiliate/payout.",
	},
}

func appGuideTopicsForRole(role string) []ai.AppGuideManualTopic {
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "" {
		r = "owner"
	}
	out := make([]ai.AppGuideManualTopic, 0, len(appGuideAllTopics))
	for _, t := range appGuideAllTopics {
		allowed := false
		for _, tr := range t.Roles {
			if tr == r {
				allowed = true
				break
			}
		}
		if allowed {
			out = append(out, t)
		}
	}
	return out
}

func appGuideAllowedRoutesForRole(role string) map[string]string {
	r := strings.ToLower(strings.TrimSpace(role))
	out := make(map[string]string)
	for _, t := range appGuideTopicsForRole(r) {
		if t.Route != "" {
			out[t.Route] = t.Title
		}
	}
	switch r {
	case "owner":
		out["/orders"] = "Pesanan"
		out["/actions"] = "Perlu Tindakan"
		out["/workers"] = "Worker & Tim"
		out["/affiliates"] = "Afiliasi"
		out["/finance"] = "Keuangan"
		out["/reports"] = "Laporan"
	case "worker":
		out["/worker"] = "Bursa Tugas"
		out["/worker/my-jobs"] = "Pekerjaan Saya"
	case "affiliate":
		out["/affiliate"] = "Dashboard Afiliasi"
		out["/affiliate/payout"] = "Rekening Tujuan"
	}
	return out
}

func appGuidePageTitleForPath(path string) string {
	p := strings.ToLower(strings.TrimSpace(strings.Split(path, "?")[0]))
	switch {
	case strings.HasPrefix(p, "/inbox"):
		return "Chat / Inbox WhatsApp"
	case strings.HasPrefix(p, "/dashboard"):
		return "Dashboard"
	case strings.HasPrefix(p, "/catalog"):
		return "Katalog Layanan"
	case strings.HasPrefix(p, "/orders/"):
		return "Detail Pesanan"
	case strings.HasPrefix(p, "/orders"):
		return "Pesanan"
	case strings.HasPrefix(p, "/ai-training"):
		return "Pelatihan AI"
	case strings.HasPrefix(p, "/ai-lab"):
		return "AI Lab & Tracker"
	case strings.HasPrefix(p, "/ai-tracking"):
		return "Tracking AI Real-Time"
	case strings.HasPrefix(p, "/ai-usage"):
		return "Laporan Usage & Biaya AI"
	case strings.HasPrefix(p, "/automation"):
		return "AI & Otomasi"
	case strings.HasPrefix(p, "/storage"):
		return "Manajemen Storage"
	case strings.HasPrefix(p, "/templates"):
		return "Template"
	case strings.HasPrefix(p, "/broadcast"):
		return "Broadcast"
	case strings.HasPrefix(p, "/customers"):
		return "Pelanggan"
	case strings.HasPrefix(p, "/actions"):
		return "Perlu Tindakan"
	case strings.HasPrefix(p, "/workers"):
		return "Worker & Tim"
	case strings.HasPrefix(p, "/affiliates"):
		return "Afiliasi"
	case strings.HasPrefix(p, "/finance"):
		return "Keuangan"
	case strings.HasPrefix(p, "/reports"):
		return "Laporan"
	case strings.HasPrefix(p, "/brands"):
		return "Manajemen Brand"
	case strings.HasPrefix(p, "/integrations"):
		return "Integrasi API"
	case strings.HasPrefix(p, "/settings"):
		return "Pengaturan"
	case strings.HasPrefix(p, "/worker/my-jobs"):
		return "Pekerjaan Saya"
	case strings.HasPrefix(p, "/worker"):
		return "Bursa Tugas Worker"
	case strings.HasPrefix(p, "/affiliate/payout"):
		return "Rekening Tujuan Afiliasi"
	case strings.HasPrefix(p, "/affiliate"):
		return "Dashboard Afiliasi"
	default:
		return "Aplikasi"
	}
}

func appGuideQuickQuestionsForPath(role, currentPath string) []string {
	r := strings.ToLower(strings.TrimSpace(role))
	p := strings.ToLower(strings.TrimSpace(strings.Split(currentPath, "?")[0]))
	if r == "worker" {
		return []string{
			"Cara mengambil dan mengerjakan tugas di Bursa Tugas?",
			"Bagaimana cara mengunggah file hasil pekerjaan?",
			"Di mana saya bisa melihat catatan revisi?",
		}
	}
	if r == "affiliate" {
		return []string{
			"Cara menyalin link referral dan cek komisi?",
			"Bagaimana cara mengatur rekening dan ajukan pencairan?",
		}
	}
	switch {
	case strings.HasPrefix(p, "/inbox"):
		return []string{
			"Gimana cara kirim QRIS dinamis manual dari HP?",
			"Kenapa AI tidak membalas chat klien tertentu?",
			"Apa fungsi tombol Reset Memori dan Asisten AI Admin?",
			"Bagaimana cara ACC atau tolak revisi lewat WA?",
		}
	case strings.HasPrefix(p, "/catalog"):
		return []string{
			"Cara menonaktifkan layanan yang stoknya kosong?",
			"Apa bedanya harga tetap dan harga fleksibel?",
			"Bagaimana SOP Cek AI dibanding Cek Turnitin?",
		}
	case strings.HasPrefix(p, "/automation"), strings.HasPrefix(p, "/ai-tracking"), strings.HasPrefix(p, "/ai-usage"):
		return []string{
			"Kenapa AI tidak membalas chat otomatis?",
			"Di mana melihat biaya token dan alasan AI gagal?",
			"Apa fungsi AI Lab & Visual Zone Tracker?",
		}
	case strings.HasPrefix(p, "/orders"):
		return []string{
			"Bagaimana cara minta pelunasan sambil paste screenshot?",
			"Kapan pesanan baru tercatat ke daftar Pesanan?",
			"Cara kirim file hasil terkunci otomatis setelah lunas?",
		}
	case strings.HasPrefix(p, "/storage"):
		return []string{
			"Bagaimana cara hapus massal file lama dengan aman?",
			"Apakah file penting pesanan ikut terhapus?",
		}
	case strings.HasPrefix(p, "/settings"), strings.HasPrefix(p, "/integrations"):
		return []string{
			"Cara ubah nama aplikasi, logo, dan favicon PWA?",
			"Bagaimana cara setting QRIS statis dan nomor WA Owner?",
			"Apa yang harus dicek kalau sesi WA terputus?",
		}
	default:
		return []string{
			"Bagaimana cara kerja AI dan perintah ACC/TOLAK di WA?",
			"Di mana cara mengaktifkan mode DND (Masa Kerja)?",
			"Gimana cara kirim QRIS dinamis manual dari HP?",
			"Cara membersihkan file media di Manajemen Storage?",
		}
	}
}

func (s *Server) buildAppGuideLiveState(ctx context.Context, user *auth.Principal, currentPath, brandIDStr string) ai.AppGuideLiveState {
	gcfg := s.loadGlobalSettings(ctx)
	appName := strings.TrimSpace(s.loadAppBranding(ctx).AppName)
	if appName == "" {
		appName = "CatChat"
	}
	role := "owner"
	if user != nil {
		role = user.Role
	}
	st := ai.AppGuideLiveState{
		AppName:          appName,
		Role:             role,
		CurrentPath:      strings.TrimSpace(currentPath),
		CurrentPageTitle: appGuidePageTitleForPath(currentPath),
	}
	if role != "owner" || s.pool == nil {
		return st
	}

	eff := s.loadEffectiveAIConfig(ctx)
	st.AIGlobalEnabled = eff.GlobalEnabled
	st.AIMode = eff.Mode
	st.AIModel = eff.Model
	st.OwnerWAConfigured = normalizeOwnerWAPhone(gcfg.OwnerWANumber) != ""

	if _, isLive := s.liveGOWA(); isLive {
		st.GatewayConnected = true
	} else if s.gw != nil {
		st.GatewayConnected = s.gw.Status(ctx).Connected
	}

	var qrisRaw []byte
	if s.pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&qrisRaw) == nil && len(qrisRaw) > 0 {
		var qc struct {
			Enabled       bool   `json:"enabled"`
			StaticPayload string `json:"static_payload"`
		}
		if json.Unmarshal(qrisRaw, &qc) == nil {
			st.QRISEnabled = qc.Enabled && strings.TrimSpace(qc.StaticPayload) != ""
		}
	}

	dnd := s.buildOwnerDNDDTO(ctx)
	st.DNDActiveOrScheduled = dnd.Enabled && (dnd.ActiveNow || dnd.Scheduled)

	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM brands WHERE is_active = TRUE`).Scan(&st.ActiveBrandsCount)
	_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM brand_devices`).Scan(&st.ActiveDevicesCount)

	var brandFilter *uuid.UUID
	if bs := strings.TrimSpace(brandIDStr); bs != "" && bs != "all" {
		if bid, err := uuid.Parse(bs); err == nil {
			brandFilter = &bid
			name, _ := s.loadBrandNameAndColor(ctx, bid)
			st.ActiveBrandName = name
		}
	}
	if brandFilter != nil {
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM services WHERE brand_id=$1 AND is_active = TRUE`, *brandFilter).Scan(&st.ActiveServicesCount)
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM services WHERE brand_id=$1 AND is_active = FALSE`, *brandFilter).Scan(&st.InactiveServicesCount)
	} else {
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM services WHERE is_active = TRUE`).Scan(&st.ActiveServicesCount)
		_ = s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM services WHERE is_active = FALSE`).Scan(&st.InactiveServicesCount)
	}
	return st
}

func sanitizeAppGuideRoutes(routes []ai.AppGuideRouteSuggestion, role string) []ai.AppGuideRouteSuggestion {
	allowed := appGuideAllowedRoutesForRole(role)
	seen := make(map[string]bool)
	out := make([]ai.AppGuideRouteSuggestion, 0, 3)
	for _, r := range routes {
		p := strings.TrimSpace(strings.Split(r.Path, "?")[0])
		if p == "" || !strings.HasPrefix(p, "/") {
			continue
		}
		defaultLabel, ok := allowed[p]
		if !ok || seen[p] {
			continue
		}
		seen[p] = true
		lbl := strings.TrimSpace(r.Label)
		if lbl == "" {
			lbl = defaultLabel
		}
		out = append(out, ai.AppGuideRouteSuggestion{Path: p, Label: lbl})
		if len(out) >= 3 {
			break
		}
	}
	return out
}

func fallbackAppGuideAnswer(question string, topics []ai.AppGuideManualTopic, liveState ai.AppGuideLiveState) ai.AppGuideResponse {
	qNorm := normalizeTypoText(question)
	tokens := strings.Fields(qNorm)
	type scoredTopic struct {
		topic ai.AppGuideManualTopic
		score int
	}
	scored := make([]scoredTopic, 0, len(topics))
	for _, t := range topics {
		score := 0
		titleLow := strings.ToLower(t.Title)
		sumLow := strings.ToLower(t.Summary)
		for _, kw := range t.Keywords {
			kwLow := strings.ToLower(kw)
			if strings.Contains(qNorm, kwLow) {
				score += 4
			}
		}
		for _, tok := range tokens {
			if len(tok) < 3 {
				continue
			}
			if strings.Contains(titleLow, tok) {
				score += 3
			}
			if strings.Contains(sumLow, tok) {
				score += 1
			}
		}
		if t.Route != "" && strings.HasPrefix(strings.ToLower(liveState.CurrentPath), strings.ToLower(t.Route)) {
			score += 1
		}
		if score > 0 {
			scored = append(scored, scoredTopic{topic: t, score: score})
		}
	}
	sort.SliceStable(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})

	var b strings.Builder
	routes := make([]ai.AppGuideRouteSuggestion, 0, 3)
	if len(scored) == 0 {
		b.WriteString("Saya belum menemukan topik persis untuk pertanyaan itu di panduan cepat. Coba sebutkan nama fitur atau kendalanya (mis. QRIS, DND, Katalog, Pelatihan AI, Tracking AI, atau Manajemen Storage).")
		if liveState.Role == "owner" {
			routes = append(routes,
				ai.AppGuideRouteSuggestion{Path: "/inbox", Label: "Chat / Inbox"},
				ai.AppGuideRouteSuggestion{Path: "/automation", Label: "AI & Otomasi"},
				ai.AppGuideRouteSuggestion{Path: "/settings", Label: "Pengaturan"},
			)
		}
		return ai.AppGuideResponse{
			Answer:          b.String(),
			SuggestedRoutes: sanitizeAppGuideRoutes(routes, liveState.Role),
			FollowUpQuestions: appGuideQuickQuestionsForPath(liveState.Role, liveState.CurrentPath),
			ModelID:         "app-guide-fallback",
		}
	}

	top := scored[0].topic
	b.WriteString(fmt.Sprintf("**%s**\n%s", top.Title, top.Summary))
	if len(top.Steps) > 0 {
		b.WriteString("\n\nLangkah-langkah:\n")
		for i, st := range top.Steps {
			b.WriteString(fmt.Sprintf("%d. %s\n", i+1, st))
		}
	}
	if len(top.Tips) > 0 {
		b.WriteString("\nCatatan:\n")
		for _, tp := range top.Tips {
			b.WriteString("• " + tp + "\n")
		}
	}
	if liveState.Role == "owner" && (strings.Contains(qNorm, "tidak membalas") || strings.Contains(qNorm, "mati") || strings.Contains(qNorm, "qris") || strings.Contains(qNorm, "owner")) {
		b.WriteString("\nStatus cepat workspace saat ini:\n")
		b.WriteString(fmt.Sprintf("• AI Global: %s (%s)\n", boolLabelID(liveState.AIGlobalEnabled, "Aktif", "Nonaktif"), nonEmptyStr(liveState.AIMode, "-")))
		b.WriteString(fmt.Sprintf("• Gateway WA: %s\n", boolLabelID(liveState.GatewayConnected, "Terhubung", "Terputus")))
		b.WriteString(fmt.Sprintf("• QRIS Statis: %s\n", boolLabelID(liveState.QRISEnabled, "Aktif", "Belum diatur")))
		b.WriteString(fmt.Sprintf("• Nomor WA Owner: %s\n", boolLabelID(liveState.OwnerWAConfigured, "Sudah diisi", "Belum diisi")))
	}

	for i := 0; i < len(scored) && i < 3; i++ {
		if scored[i].topic.Route != "" {
			routes = append(routes, ai.AppGuideRouteSuggestion{
				Path:  scored[i].topic.Route,
				Label: scored[i].topic.Title,
			})
		}
	}
	return ai.AppGuideResponse{
		Answer:            strings.TrimSpace(b.String()),
		SuggestedRoutes:   sanitizeAppGuideRoutes(routes, liveState.Role),
		FollowUpQuestions: appGuideQuickQuestionsForPath(liveState.Role, top.Route),
		ModelID:           "app-guide-fallback",
	}
}

func boolLabelID(v bool, yes, no string) string {
	if v {
		return yes
	}
	return no
}

func (s *Server) handleGetAppGuideMeta(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	currentPath := strings.TrimSpace(r.URL.Query().Get("path"))
	brandIDStr := strings.TrimSpace(r.URL.Query().Get("brand_id"))
	topics := appGuideTopicsForRole(u.Role)
	liveState := s.buildAppGuideLiveState(r.Context(), u, currentPath, brandIDStr)
	writeJSON(w, http.StatusOK, map[string]any{
		"current_path":       liveState.CurrentPath,
		"current_page_title": liveState.CurrentPageTitle,
		"quick_questions":    appGuideQuickQuestionsForPath(u.Role, currentPath),
		"topics":             topics,
		"live_state":         liveState,
	})
}

func (s *Server) handleAskAppGuide(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	var body struct {
		Question    string                   `json:"question"`
		CurrentPath string                   `json:"current_path"`
		BrandID     string                   `json:"brand_id"`
		History     []ai.AppGuideHistoryTurn `json:"history"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format permintaan tidak valid."})
		return
	}
	question := strings.TrimSpace(body.Question)
	if question == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "empty_question", "message": "Silakan tulis pertanyaan terlebih dahulu."})
		return
	}
	if utf8.RuneCountInString(question) > 1500 {
		question = string([]rune(question)[:1500])
	}

	hist := make([]ai.AppGuideHistoryTurn, 0, 8)
	start := len(body.History) - 8
	if start < 0 {
		start = 0
	}
	for _, h := range body.History[start:] {
		role := strings.ToLower(strings.TrimSpace(h.Role))
		if role != "user" && role != "assistant" {
			continue
		}
		cnt := strings.TrimSpace(h.Content)
		if cnt == "" {
			continue
		}
		hist = append(hist, ai.AppGuideHistoryTurn{Role: role, Content: trimRunesMax(cnt, 700)})
	}

	topics := appGuideTopicsForRole(u.Role)
	liveState := s.buildAppGuideLiveState(r.Context(), u, body.CurrentPath, body.BrandID)

	eff := s.loadEffectiveAIConfig(r.Context())
	if strings.TrimSpace(eff.BaseURL) == "" || strings.TrimSpace(eff.APIKey) == "" || strings.TrimSpace(eff.Model) == "" {
		fb := fallbackAppGuideAnswer(question, topics, liveState)
		writeJSON(w, http.StatusOK, map[string]any{
			"answer":              fb.Answer,
			"suggested_routes":    fb.SuggestedRoutes,
			"follow_up_questions": fb.FollowUpQuestions,
			"source":              "manual_fallback",
			"model_id":            fb.ModelID,
			"tokens_in":           0,
			"tokens_out":          0,
			"cost_idr":            0,
		})
		return
	}

	started := time.Now()
	provider := ai.NewSumoPodProvider(eff.BaseURL, eff.APIKey, eff.Model)
	resp, err := provider.AnswerAppGuide(r.Context(), ai.AppGuideRequest{
		Question:        question,
		CurrentPath:     liveState.CurrentPath,
		LiveState:       liveState,
		ManualTopics:    topics,
		History:         hist,
		ReasoningEffort: eff.ReasoningEffort,
	})
	latencyMS := int(time.Since(started).Milliseconds())
	if err != nil {
		s.recordAIUsage(r.Context(), aiUsageRecord{
			ModelID:       eff.Model,
			PromptVersion: "app-guide-v1",
			UsagePurpose:  "app_guide",
			UsageDetail:   "AI Guide gagal: " + question,
			Intent:        "app_guide_error",
			LatencyMS:     latencyMS,
			Status:        "failed",
			ErrorMessage:  err.Error(),
		})
		fb := fallbackAppGuideAnswer(question, topics, liveState)
		writeJSON(w, http.StatusOK, map[string]any{
			"answer":              fb.Answer,
			"suggested_routes":    fb.SuggestedRoutes,
			"follow_up_questions": fb.FollowUpQuestions,
			"source":              "manual_fallback",
			"model_id":            fb.ModelID,
			"tokens_in":           0,
			"tokens_out":          0,
			"cost_idr":            0,
		})
		return
	}

	safeRoutes := sanitizeAppGuideRoutes(resp.SuggestedRoutes, u.Role)
	var brandUUID uuid.UUID
	if bs := strings.TrimSpace(body.BrandID); bs != "" && bs != "all" {
		brandUUID, _ = uuid.Parse(bs)
	}
	s.recordAIUsage(r.Context(), aiUsageRecord{
		BrandID:       brandUUID,
		ModelID:       resp.ModelID,
		PromptVersion: "app-guide-v1",
		UsagePurpose:  "app_guide",
		UsageDetail:   "Tanya AI Guide (" + liveState.CurrentPageTitle + "): " + question,
		Intent:        "app_guide",
		DraftReply:    resp.Answer,
		TokensIn:      resp.TokensIn,
		TokensOut:     resp.TokensOut,
		CostIDR:       resp.CostIDR,
		LatencyMS:     latencyMS,
		Status:        "sent",
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"answer":              resp.Answer,
		"suggested_routes":    safeRoutes,
		"follow_up_questions": resp.FollowUpQuestions,
		"source":              "ai_live",
		"model_id":            resp.ModelID,
		"tokens_in":           resp.TokensIn,
		"tokens_out":          resp.TokensOut,
		"cost_idr":            resp.CostIDR,
	})
}
