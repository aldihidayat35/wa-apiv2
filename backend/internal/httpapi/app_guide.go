package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
)

var (
	appGuideTableOnce sync.Once
	appGuideMDLinkRe  = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)
)

func (s *Server) ensureAppGuideMessagesTable(ctx context.Context) {
	if s.pool == nil {
		return
	}
	appGuideTableOnce.Do(func() {
		_, _ = s.pool.Exec(ctx, `
			CREATE TABLE IF NOT EXISTS app_guide_messages (
				id UUID PRIMARY KEY,
				user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
				role TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
				content TEXT NOT NULL,
				source TEXT NOT NULL DEFAULT 'ai_live',
				suggested_routes JSONB NOT NULL DEFAULT '[]'::jsonb,
				follow_up_questions JSONB NOT NULL DEFAULT '[]'::jsonb,
				model_id TEXT NOT NULL DEFAULT '',
				tokens_in INT NOT NULL DEFAULT 0,
				tokens_out INT NOT NULL DEFAULT 0,
				cost_idr BIGINT NOT NULL DEFAULT 0,
				current_path TEXT NOT NULL DEFAULT '',
				created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
			);
			CREATE INDEX IF NOT EXISTS idx_app_guide_messages_user_created
				ON app_guide_messages (user_id, created_at ASC);
		`)
	})
}

type appGuideMessageDTO struct {
	ID                uuid.UUID                    `json:"id"`
	Role              string                       `json:"role"`
	Content           string                       `json:"content"`
	Source            string                       `json:"source,omitempty"`
	SuggestedRoutes   []ai.AppGuideRouteSuggestion `json:"suggested_routes,omitempty"`
	FollowUpQuestions []string                     `json:"follow_up_questions,omitempty"`
	ModelID           string                       `json:"model_id,omitempty"`
	TokensIn          int                          `json:"tokens_in,omitempty"`
	TokensOut         int                          `json:"tokens_out,omitempty"`
	CostIDR           int64                        `json:"cost_idr,omitempty"`
	CurrentPath       string                       `json:"current_path,omitempty"`
	CreatedAt         time.Time                    `json:"created_at"`
}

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
			"Silakan buka [Halaman Dashboard](/dashboard) dari sidebar kiri.",
			"Gunakan dropdown **Pilih Brand** di navbar atas (atau di dalam menu Profil pada mobile) untuk memfilter Semua Brand atau brand tertentu.",
			"Pantau grafik aktivitas pesan 1 tahun serta kartu statistik pesanan, omzet, dan pesan dibalas AI.",
		},
		Effects: []string{
			"Pergantian filter Brand akan langsung memperbarui grafik, metrik kartu, dan daftar chat terbaru sesuai brand yang dipilih.",
			"Data dashboard hanya bersifat baca (tidak mengubah chat atau pesanan).",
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
			"Silakan buka [Halaman Chat / Inbox](/inbox) dari sidebar.",
			"Di atas daftar chat, pilih **sesi WA** di sebelah kiri dan atur tombol **Auto AI Sesi** di sebelah kanan.",
			"Klik ikon kaca pembesar sejajar header chat untuk memunculkan search bar & filter.",
			"Di header ruang chat, gunakan tombol **Pin**, **Reset Memori** (ikon otak), mute, serta dropdown mode **Auto / Manual / Copilot** per kontak.",
			"Di HP/mobile, tampilan berlapis: ketuk kontak untuk membuka chat, ketuk ikon tanda seru (`!`) untuk membuka **Manajemen Pesanan**, lalu geser ke kanan untuk kembali.",
			"Gunakan tombol **Koreksi AI** di bawah balasan AI atau **Asisten AI Admin** di bawah Panel Kanan untuk menganalisis chat, merangkum revisi, atau mencatat order/revisi.",
		},
		Effects: []string{
			"Mengubah mode chat ke **Manual** langsung menghentikan balasan otomatis AI pada kontak tersebut sehingga admin dapat membalas penuh tanpa bentrok.",
			"Menekan **Reset Memori** membuat AI melupakan konteks obrolan sebelumnya (mencegah bentrok topik), namun AI tetap dapat membaca ulang riwayat bila diminta secara eksplisit.",
			"Mengirim **Koreksi AI** langsung menyimpan contoh Q&A perbaikan ke [Halaman Pelatihan AI](/ai-training) untuk ditiru AI di chat berikutnya.",
			"Draft pesanan yang belum dibayar otomatis dihapus setelah 24 jam tidak aktif agar tidak mengganggu pemahaman AI pada pesanan baru.",
		},
		Tips: []string{
			"Badge AUTO / MANUAL / COPILOT / GRUP tampil di bawah foto profil kontak, dan nomor HP tampil kecil di bawah nama klien.",
			"Pesan stiker tetap tampil di Inbox tetapi diabaikan sepenuhnya oleh AI.",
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
			"Pastikan QRIS statis sudah aktif di [Halaman Pengaturan](/settings).",
			"Lewat Web/Mobile: buka [Halaman Chat / Inbox](/inbox), pilih kontak klien, ketuk ikon **QRIS** di samping kolom ketik pesan, isi nominal & label opsional, lalu klik kirim.",
			"Lewat WhatsApp di HP sendiri: ketik `#pay-10000` (atau `#pay-25000 dp makalah`) langsung di chat klien.",
		},
		Effects: []string{
			"Sistem otomatis mengonversi QRIS statis menjadi gambar QRIS dinamis berisi nominal yang persis diminta.",
			"Gambar QRIS langsung terkirim ke WhatsApp klien dan tercatat di riwayat [Halaman Chat / Inbox](/inbox).",
			"Saat klien mengirim screenshot bukti bayar, Vision membaca nominal & statusnya lalu mengirim notifikasi verifikasi ke WA Owner.",
		},
		Tips: []string{
			"Saat AI otomatis mengarahkan klien untuk membayar/DP, sistem otomatis menempelkan gambar QRIS dinamis dalam 1 bubble bersama teksnya.",
		},
	},
	{
		ID:       "owner_wa_commands",
		Category: "Pembayaran",
		Title:    "Perintah WA Owner (ACC, Tolak, Harga Fleksibel & Telepon Pengingat)",
		Route:    "/actions",
		Roles:    []string{"owner"},
		Keywords: []string{"acc", "tolak", "verifikasi", "bukti bayar", "pelunasan", "dp", "revisi", "harga fleksibel", "telepon", "call", "10 menit", "prioritas", "deadline", "owner"},
		Summary:  "Owner dapat memverifikasi pembayaran, menyetujui/menolak revisi, dan menentukan harga fleksibel cukup dengan membalas (reply) pesan notifikasi sistem di WhatsApp pribadi Owner.",
		Steps: []string{
			"Pastikan Nomor WhatsApp Owner sudah terisi di [Halaman Pengaturan](/settings).",
			"Untuk verifikasi DP / Lunas / Pelunasan: **reply** pesan notifikasi bukti pembayaran (yang sudah disertai screenshot & hasil analisis Vision) dengan kata `ACC`.",
			"Untuk draft revisi: **reply** dengan `ACC` untuk menyetujui, atau `TOLAK <alasan>` untuk menolak beserta alasannya.",
			"Untuk harga fleksibel (Video Editing / Desain Grafis / 3D Modeling): **reply** dengan contoh `150k dp 50k`, `150k lunas`, atau cukup `150k` (DP otomatis 20–30%).",
			"Pantau daftar eskalasi dan tindakan tertunda kapan saja di [Halaman Perlu Tindakan](/actions).",
		},
		Effects: []string{
			"Balasan `ACC` pada pembayaran DP/Lunas langsung mencatat pesanan secara resmi ke [Halaman Pesanan](/orders), mengonfirmasi ke klien, dan mengirim daftar prioritas deadline ke WA Owner.",
			"Balasan `ACC` pada pelunasan langsung mengubah status lunas dan mengirim otomatis file hasil terkunci ke klien.",
			"Balasan `ACC` revisi memberi label ungu **Revisi** di [Halaman Chat / Inbox](/inbox); balasan `TOLAK <alasan>` menghapus draft revisi dan mengirim penolakan sopan ke klien.",
			"Jika notifikasi Owner belum dibalas dalam 10 menit, aplikasi otomatis mencoba menelepon nomor WA Owner.",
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
			"Klik foto **Profil** Anda di kanan atas navbar (bisa diakses dari [Halaman Dashboard](/dashboard) atau halaman mana pun).",
			"Pada bagian **Masa Kerja / DND**, pilih preset cepat (`2 Jam`, `4 Jam`, `6 Jam`, atau `01:00–06:00`), atau isi jam **Mulai** dan **Sampai**.",
			"Klik **Aktifkan DND**. Untuk mengakhiri lebih cepat, buka kembali dropdown Profil lalu klik **Matikan DND**.",
		},
		Effects: []string{
			"Jika klien meminta deadline di dalam rentang jam DND, AI otomatis menolak sopan dan menawarkan waktu paling cepat setelah jam DND selesai.",
			"Jika klien tidak meminta deadline di rentang jam DND, AI tetap mengikuti deadline klien tanpa menyebutkan jam istirahat.",
			"30 menit sebelum mode DND berakhir, sistem otomatis menelepon nomor WA Owner (yang diatur di [Halaman Pengaturan](/settings)).",
		},
	},
	{
		ID:       "catalog",
		Category: "Bisnis",
		Title:    "Katalog Layanan (Tambah, Edit, Stok Kosong & Harga Fleksibel)",
		Route:    "/catalog",
		Roles:    []string{"owner"},
		Keywords: []string{"katalog", "tambah katalog", "menambahkan katalog", "layanan", "produk", "tambah layanan", "harga", "stok", "kosong", "nonaktif", "aktif", "fleksibel", "turnitin", "cek ai", "gptzero", "ithenticate", "sinta", "ojs", "referensi", "filter"},
		Summary:  "Daftar resmi layanan & harga per brand yang langsung dipakai oleh AI Agent, form pemesanan, dan pencatatan order, lengkap dengan toggle stok kosong/nonaktif dan penanda harga fleksibel.",
		Steps: []string{
			"Silakan buka [Halaman Katalog](/catalog) dari sidebar kiri kelompok **Bisnis**.",
			"Pilih brand aktif di dropdown **Pilih Brand** navbar atas agar layanan masuk ke brand yang tepat.",
			"Klik tombol **+ Tambah Layanan** di bagian atas halaman.",
			"Isi detail layanan: **Kode Layanan** (unik), **Nama Layanan**, **Kategori**, **Satuan**, **Harga Dasar**, **Estimasi Durasi**, **Batas Revisi Gratis**, dan **Deskripsi**.",
			"Atur jenis harga: biarkan **Harga Tetap** aktif untuk harga pasti, atau matikan agar menjadi **Harga Fleksibel** (mulai dari) bila harga harus dicek ke Owner dulu.",
			"Pastikan status **Aktif** menyala jika layanan tersedia (atau matikan & isi **Alasan Kosong** jika stok sedang habis), lalu klik **Simpan**.",
		},
		Effects: []string{
			"Layanan baru langsung tampil di [Halaman Katalog](/catalog) dan **otomatis terbaca real-time oleh AI Agent** saat melayani klien di [Halaman Chat / Inbox](/inbox) (termasuk pencocokan harga dan typo).",
			"Menonaktifkan toggle **Aktif** (stok kosong) membuat AI otomatis menjawab bahwa layanan tersebut sedang kosong sementara beserta alasannya dan tidak menerima order baru untuk layanan itu.",
			"Mengaktifkan mode **Harga Fleksibel** membuat AI tidak langsung menentukan DP/deal dari harga dasar, melainkan menanyakan harga fix & DP ke WA Owner dulu sebelum tercatat di [Halaman Pesanan](/orders).",
			"Perubahan harga pada katalog berlaku untuk order baru berikutnya tanpa mengubah nominal order yang sudah tercatat sebelumnya.",
			"Anda juga bisa memantau seluruh konfigurasi AI terkait di [Halaman AI & Otomasi](/automation) dan menguji respons AI untuk layanan baru di [Halaman AI Lab & Tracker](/ai-lab).",
		},
		Tips: []string{
			"SOP Cek Turnitin & Cek AI (GPTZero): keduanya tanpa form pemesanan, langsung kirim QRIS + minta file secara fleksibel, dan mendukung reorder/double order.",
			"Khusus Cek AI (GPTZero) TIDAK memiliki filter (berbeda dengan Cek Turnitin yang bisa exclude daftar pustaka/kutipan).",
		},
	},
	{
		ID:       "orders",
		Category: "Bisnis",
		Title:    "Pesanan & Pelunasan (Upload / Paste Screenshot)",
		Route:    "/orders",
		Roles:    []string{"owner"},
		Keywords: []string{"pesanan", "order", "detail", "pelunasan", "qc", "selesai", "upload", "file hasil", "paste", "screenshot", "ctrl+v", "batalkan draft", "batal"},
		Summary:  "Kelola semua pesanan resmi (masuk setelah DP/pembayaran di-ACC), lakukan QC, upload file hasil terkunci, dan kirim tagihan pelunasan disertai lampiran/paste gambar screenshot.",
		Steps: []string{
			"Silakan buka [Halaman Pesanan](/orders) dari sidebar kelompok **Bisnis**.",
			"Filter pesanan berdasarkan status (`Semua`, `Butuh Harga`, `Aktif`, `Menunggu QC`, `Selesai`) atau cari kode/nama pelanggan.",
			"Klik **Kelola Detail** pada pesanan untuk membuka brief, invoice, riwayat pembayaran, dan upload file hasil terkunci.",
			"Saat meminta pelunasan, lampirkan atau **paste (Ctrl+V)** gambar screenshot bukti progres di kolom pelunasan sebelum mengirim ke WA klien.",
		},
		Effects: []string{
			"File hasil yang diunggah sebagai file terkunci tidak akan dikirim ke klien sampai tagihan pelunasan berstatus lunas (`ACC` Owner di WA atau konfirmasi manual).",
			"Begitu pelunasan di-ACC Owner lewat WA, sistem otomatis mengirim file hasil terkunci ke chat klien di [Halaman Chat / Inbox](/inbox) dan memperbarui status pesanan & laporan di [Halaman Keuangan](/finance).",
			"Menekan **Batalkan Draft** di panel kanan Inbox membatalkan verifikasi pending dan menghapus draft tanpa memengaruhi pesanan lain.",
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
			"Silakan buka [Halaman Pelatihan AI](/ai-training) dari sidebar kelompok **CRM**.",
			"Pilih **Agent** brand yang ingin dilatih.",
			"Gunakan tab **Skill** untuk aturan berbasis kata kunci, **Knowledge Base** untuk SOP/FAQ/upload dokumen, **Memori** untuk fakta klien, dan **Contoh Q&A** untuk gaya bahasa.",
			"Klik **Simpan** pada setiap item yang ditambahkan/diubah, atau gunakan **Export/Import** untuk menyalin konfigurasi antar brand.",
		},
		Effects: []string{
			"Perubahan pada Skill, Knowledge Base, dan Contoh Q&A langsung aktif digunakan AI pada balasan berikutnya di [Halaman Chat / Inbox](/inbox) untuk sesi WA yang memakai agent tersebut.",
			"Menambah SOP/FAQ di Knowledge Base membantu mencegah AI melakukan eskalasi `unknown_info` ke WA Owner untuk pertanyaan berulang.",
			"Anda bisa menguji efek perubahan pelatihan dengan aman di [Halaman AI Lab & Tracker](/ai-lab) tanpa mengirim WA ke klien asli.",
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
			"Silakan buka [Halaman AI Lab & Tracker](/ai-lab) dari sidebar kelompok **CRM**.",
			"Pilih tab **Simulator** untuk menguji percakapan baru (boleh melampirkan file/gambar contoh).",
			"Amati bulatan zona di flowchart untuk melihat di tahap mana AI sedang berada.",
		},
		Effects: []string{
			"Seluruh simulasi berjalan di sandbox terisolasi — **tidak mengirim pesan WhatsApp asli** dan **tidak membuat pesanan nyata** di [Halaman Pesanan](/orders).",
			"Membantu memastikan hasil pelatihan di [Halaman Pelatihan AI](/ai-training) dan layanan di [Halaman Katalog](/catalog) sudah sesuai sebelum dipakai ke klien asli.",
		},
	},
	{
		ID:       "ai_models",
		Category: "CRM",
		Title:    "Manajemen Multi-Model AI",
		Route:    "/ai-models",
		Roles:    []string{"owner"},
		Keywords: []string{"multi model", "model ai", "ganti model", "tambah model", "openai", "gemini", "openrouter", "groq", "deepseek", "pilih ai", "model vision", "model guide"},
		Summary:  "Simpan banyak model AI sekaligus (SumoPod maupun provider OpenAI-compatible lain seperti OpenAI, Gemini, OpenRouter, Groq, DeepSeek) dan tentukan model mana yang menangani setiap fitur AI secara terpisah.",
		Steps: []string{
			"Silakan buka [Halaman Manajemen Model AI](/ai-models) melalui sidebar kelompok **CRM** → **Model AI** (atau tombol **Model AI** di [Halaman AI & Otomasi](/automation)).",
			"Klik tombol **+ Tambah Model**, pilih provider preset (atau Custom Base URL), isi **Nama Tampilan** dan **Model ID** (kosongkan API Key/Base URL jika ingin memakai kredensial global SumoPod), lalu klik **Tes Koneksi Dulu** dan **Simpan Model**.",
			"Pada bagian **Pemetaan Model per Fitur**, pilih model yang diinginkan untuk masing-masing fitur (misalnya **Balas Chat Klien WA**, **AI Guide Aplikasi**, **Vision · Bukti Pembayaran**, **Asisten AI Admin**, dan lainnya). Perubahan tersimpan otomatis.",
		},
		Effects: []string{
			"Setiap fitur AI langsung memakai model yang dipilih pada permintaan berikutnya tanpa perlu restart server.",
			"Fitur **Vision** (bukti bayar & gambar soal) dapat diarahkan ke model multimodal terpisah yang mendukung gambar, sedangkan chat/AI Guide bisa memakai model yang lebih hemat atau lebih pintar.",
			"Jika sebuah model dihapus atau dinonaktifkan, fitur yang memakainya otomatis kembali memakai **Model Default**.",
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
			"Silakan buka [Halaman AI & Otomasi](/automation) dari sidebar kelompok **CRM**.",
			"Pastikan toggle **AI Global** dalam keadaan **Aktif** dan mode berada di **Live** agar AI membalas chat klien asli.",
			"Sesuaikan **Model AI**, **Reasoning Effort**, dan waktu **Smart Debounce** sesuai kebutuhan, lalu klik **Simpan**.",
			"Gunakan tombol **Laporan Usage** menuju [Halaman Laporan Usage](/ai-usage) atau **Tracking AI** menuju [Halaman Tracking AI](/ai-tracking).",
		},
		Effects: []string{
			"Mematikan **AI Global** menghentikan seluruh balasan otomatis AI di semua sesi WA (tanpa menghapus data chat atau katalog).",
			"Mengubah **Model AI** atau **Reasoning Effort** langsung memengaruhi kualitas analisis, kecepatan respon, dan estimasi biaya token yang tercatat di [Halaman Laporan Usage](/ai-usage).",
			"Smart Debounce menggabungkan pesan beruntun klien menjadi satu konteks agar AI tidak membalas terpotong-potong.",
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
			"Silakan buka [Halaman Tracking AI](/ai-tracking) (atau klik tombol **Tracking AI** di [Halaman AI & Otomasi](/automation)).",
			"Pilih salah satu baris trace percakapan untuk membuka detail langkah, hasil thinking/reasoning model, output akhir, atau alasan error bila gagal.",
		},
		Effects: []string{
			"Murni bersifat baca/pantau secara real-time (tidak memengaruhi proses pengiriman balasan WA).",
			"Sangat membantu mendiagnosis kenapa AI menahan balasan, mengeskalasi ke Owner, atau gagal mengirim QRIS.",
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
			"Silakan buka [Halaman Laporan Usage](/ai-usage) (atau klik tombol **Laporan Usage** di [Halaman AI & Otomasi](/automation)).",
			"Pilih rentang waktu (`Hari Ini`, `7 Hari`, `30 Hari`, `Semua`) dan filter berdasarkan kegunaan atau brand.",
			"Klik **Export CSV** bila ingin menyimpan rincian biaya.",
		},
		Effects: []string{
			"Hanya membaca data catatan `ai_runs` untuk pelaporan biaya token (termasuk pemakaian **AI Guide Aplikasi**).",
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
			"Silakan buka [Halaman Manajemen Storage](/storage) dari sidebar kelompok **Konfigurasi**.",
			"Pilih sesi WA untuk meninjau ukuran serta daftar file media dan dokumennya.",
			"Gunakan panel **Hapus Massal** dengan memilih batas tanggal/umur file, jalankan **Simulasi (Dry-Run)** terlebih dahulu, lalu konfirmasi hapus bila daftar sudah sesuai.",
		},
		Effects: []string{
			"Menghapus file lama membebaskan ruang disk VPS secara permanen untuk file yang dipilih.",
			"File sistem penting (logo/branding, QRIS, template aktif, serta file yang dilindungi pesanan) aman dan tidak ikut terhapus.",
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
			"Silakan buka [Halaman Template](/templates) dari sidebar kelompok **CRM**.",
			"Buat paket template atau tambahkan template pesan/form baru beserta gambar banner (otomatis dikonversi aman untuk WA).",
			"Pasangkan paket template ke sesi WA di [Halaman Integrasi API](/integrations).",
		},
		Effects: []string{
			"Template form yang dipasangkan langsung dikirim otomatis (beserta gambarnya) saat klien meminta form order di [Halaman Chat / Inbox](/inbox).",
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
			"Silakan buka [Halaman Broadcast](/broadcast) dari sidebar kelompok **CRM**.",
			"Buat kampanye baru, pilih brand/sesi, segmen penerima, isi pesan, dan jadwal kirim.",
			"Klik **Kirim** atau jadwalkan agar sistem mengirim sesuai waktu.",
		},
		Effects: []string{
			"Pesan terkirim secara bertahap ke pelanggan terpilih melalui sesi WA di [Halaman Integrasi API](/integrations) dan tercatat di [Halaman Chat / Inbox](/inbox).",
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
		Steps: []string{
			"Silakan buka [Halaman Pelanggan](/customers) dari sidebar kelompok **CRM**.",
			"Cari kontak pelanggan untuk melihat riwayat pesanan atau menambahkan catatan internal.",
		},
		Effects: []string{
			"Catatan internal hanya terlihat oleh admin/owner dan tidak pernah dikirim ke WhatsApp klien.",
		},
	},
	{
		ID:       "workers_affiliates",
		Category: "Bisnis",
		Title:    "Worker & Tim / Afiliasi",
		Route:    "/workers",
		Roles:    []string{"owner"},
		Keywords: []string{"worker", "tim", "pekerja", "can_cs", "akses", "afiliasi", "komisi", "withdraw", "pencairan", "referral"},
		Summary:  "Kelola akun Worker (keahlian, penugasan brand, izin Chat CS) dan program Afiliasi.",
		Steps: []string{
			"Silakan buka [Halaman Worker & Tim](/workers) untuk menambah worker, mengatur keahlian, penugasan brand, atau mengaktifkan izin Chat CS.",
			"Untuk program referral, aturan komisi, dan pencairan dana, buka [Halaman Afiliasi](/affiliates).",
		},
		Effects: []string{
			"Worker yang diberi penugasan brand & keahlian akan otomatis melihat tugas sesuai spesialisasinya di dashboard Worker.",
			"Jika izin **Chat CS** diaktifkan, worker dapat membantu membalas chat di [Halaman Chat / Inbox](/inbox) khusus brand yang ditugaskan.",
		},
	},
	{
		ID:       "affiliates_admin",
		Category: "Bisnis",
		Title:    "Afiliasi",
		Route:    "/affiliates",
		Roles:    []string{"owner"},
		Keywords: []string{"afiliasi", "komisi", "payout", "pencairan", "affiliate"},
		Summary:  "Atur mitra afiliasi, aturan komisi, dan proses pencairan saldo afiliasi.",
		Steps: []string{
			"Silakan buka [Halaman Afiliasi](/affiliates) dari sidebar kelompok **Bisnis**.",
			"Tambahkan akun afiliasi, atur aturan komisi, dan proses pengajuan penarikan dana.",
		},
		Effects: []string{
			"Perubahan aturan komisi berlaku untuk pesanan referral baru berikutnya, dan status pencairan langsung terlihat di dashboard mitra afiliasi.",
		},
	},
	{
		ID:       "finance_reports",
		Category: "Bisnis",
		Title:    "Keuangan & Laporan",
		Route:    "/finance",
		Roles:    []string{"owner"},
		Keywords: []string{"keuangan", "finance", "rekonsiliasi", "refund", "laporan", "report", "omzet", "pembayaran"},
		Summary:  "Pantau rekonsiliasi pembayaran dan proses refund, serta tinjau ringkasan omzet dan ekspor laporan.",
		Steps: []string{
			"Silakan buka [Halaman Keuangan](/finance) untuk mengecek rekonsiliasi pembayaran masuk dan memproses refund.",
			"Silakan buka [Halaman Laporan](/reports) untuk melihat ringkasan performa dan mengunduh laporan.",
		},
		Effects: []string{
			"Resolusi rekonsiliasi atau refund langsung memperbarui status pembayaran pesanan terkait di [Halaman Pesanan](/orders) serta angka ringkasan di [Halaman Dashboard](/dashboard).",
		},
	},
	{
		ID:       "reports",
		Category: "Bisnis",
		Title:    "Laporan",
		Route:    "/reports",
		Roles:    []string{"owner"},
		Keywords: []string{"laporan", "report", "export", "csv", "ringkasan", "pendapatan"},
		Summary:  "Ringkasan performa pesanan dan omzet per periode atau per brand, siap diekspor.",
		Steps: []string{
			"Silakan buka [Halaman Laporan](/reports), pilih rentang periode & brand, lalu klik **Export** bila perlu.",
		},
		Effects: []string{
			"Murni baca/ekspor data transaksi tanpa mengubah pesanan atau saldo.",
		},
	},
	{
		ID:       "brands",
		Category: "Konfigurasi",
		Title:    "Manajemen Brand",
		Route:    "/brands",
		Roles:    []string{"owner"},
		Keywords: []string{"brand", "multi-brand", "bisnis", "warna", "logo brand", "payment settings"},
		Summary:  "Kelola beberapa brand bisnis dalam satu dashboard beserta penugasan worker, device WA, dan pengaturan DP masing-masing brand.",
		Steps: []string{
			"Silakan buka [Halaman Manajemen Brand](/brands) dari sidebar kelompok **Konfigurasi**.",
			"Tambah atau edit brand, lalu atur warna penanda, penugasan user, dan aturan pembayaran brand tersebut.",
			"Hubungkan sesi WA ke brand melalui [Halaman Integrasi API](/integrations).",
		},
		Effects: []string{
			"Data chat, katalog layanan, pesanan, dan AI Agent terisolasi ketat per brand sehingga tidak saling bercampur.",
		},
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
			"Silakan buka [Halaman Integrasi API](/integrations) dari sidebar kelompok **Konfigurasi**.",
			"Klik tambah sesi atau **Reconnect** / login via QR atau pairing code bila sesi terputus.",
			"Klik **Sync Webhook**, lalu pilih **Brand**, **AI Agent**, dan **Paket Template** untuk masing-masing sesi.",
		},
		Effects: []string{
			"Webhook yang sinkron memastikan pesan masuk, gambar, file, stiker, dan reply dari WA langsung tampil di [Halaman Chat / Inbox](/inbox).",
			"Memilih AI Agent di sesi langsung menentukan otak/SOP yang dipakai AI saat membalas klien pada nomor WA tersebut.",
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
			"Silakan buka [Halaman Pengaturan](/settings) dari sidebar kelompok **Konfigurasi**.",
			"Isi **Nomor WhatsApp Owner** (format `628...`) dan simpan agar notifikasi verifikasi, eskalasi, & telepon pengingat masuk ke HP Anda.",
			"Masukkan/unggah payload **QRIS Statis** lalu aktifkan toggle QRIS.",
			"Ubah **Nama Aplikasi**, **Logo**, dan **Favicon** sesuai brand Anda, lalu simpan.",
		},
		Effects: []string{
			"Nama & logo baru langsung berlaku di navbar, halaman login, favicon browser, dan ikon instalasi PWA di Android/iOS.",
			"Mengaktifkan QRIS statis mengaktifkan fitur QRIS dinamis otomatis maupun manual (`#pay-NOMINAL`) di [Halaman Chat / Inbox](/inbox).",
			"Nomor WA Owner menjadi tujuan utama seluruh perintah verifikasi (`ACC`/`TOLAK`), penentuan harga fleksibel, dan telepon otomatis.",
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
		Summary:  "Ambil tugas yang tersedia di Bursa Tugas, pantau pengerjaan aktif di Pekerjaan Saya, lihat brief, dan unggah file hasil pengerjaan untuk diperiksa Owner (QC).",
		Steps: []string{
			"Silakan buka [Halaman Bursa Tugas](/worker) untuk melihat dan mengambil tugas yang tersedia.",
			"Buka [Halaman Pekerjaan Saya](/worker/my-jobs) untuk membaca brief, catatan revisi, dan mengunggah file hasil pekerjaan.",
		},
		Effects: []string{
			"File hasil yang Anda unggah akan masuk ke tahap pemeriksaan (QC) Owner dan otomatis terkirim ke klien setelah pelunasan terverifikasi.",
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
		Summary:  "Pantau klik, pesanan dari link referral Anda, saldo komisi, serta kelola rekening tujuan dan ajukan pencairan dana.",
		Steps: []string{
			"Silakan buka [Dashboard Afiliasi](/affiliate) untuk menyalin link referral dan memantau saldo komisi.",
			"Buka [Halaman Rekening Tujuan](/affiliate/payout) untuk mengisi rekening bank/e-wallet dan mengajukan pencairan.",
		},
		Effects: []string{
			"Pengajuan pencairan akan masuk ke daftar antrean Owner untuk diproses dan statusnya otomatis terbarui di halaman ini.",
		},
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

// sanitizeInlineMarkdownLinks keeps only valid role-allowed internal markdown links
// like [Halaman Katalog](/catalog) and strips unauthorized/external URLs down to plain text.
func sanitizeInlineMarkdownLinks(text, role string) string {
	allowed := appGuideAllowedRoutesForRole(role)
	return appGuideMDLinkRe.ReplaceAllStringFunc(text, func(match string) string {
		parts := appGuideMDLinkRe.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		label := strings.TrimSpace(parts[1])
		rawURL := strings.TrimSpace(parts[2])
		cleanPath := strings.TrimSpace(strings.Split(rawURL, "?")[0])
		if strings.HasPrefix(cleanPath, "/") && !strings.HasPrefix(cleanPath, "//") {
			if _, ok := allowed[cleanPath]; ok {
				return "[" + label + "](" + cleanPath + ")"
			}
		}
		return label
	})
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
			"Gimana cara kirim QRIS dinamis manual dari HP dan efeknya?",
			"Kenapa AI tidak membalas chat klien tertentu?",
			"Apa fungsi tombol Reset Memori dan efeknya ke AI?",
			"Bagaimana cara ACC atau tolak revisi lewat WA?",
		}
	case strings.HasPrefix(p, "/catalog"):
		return []string{
			"Bagaimana cara menambahkan katalog layanan dan apa efeknya?",
			"Cara menonaktifkan layanan yang stoknya kosong dan efeknya?",
			"Apa bedanya harga tetap dan harga fleksibel?",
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
			"Bagaimana cara hapus massal file lama dan apa efeknya?",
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
			"Bagaimana cara menambahkan katalog layanan dan apa efeknya?",
			"Gimana cara kirim QRIS dinamis manual dari HP?",
			"Di mana cara mengaktifkan mode DND (Masa Kerja) dan efeknya?",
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
	chatModel := s.resolveAIModelForFeature(ctx, "chat_reply", "")
	st.AIGlobalEnabled = eff.GlobalEnabled
	st.AIMode = eff.Mode
	st.AIModel = chatModel.ModelID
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
		b.WriteString("Saya belum menemukan topik persis untuk pertanyaan itu di panduan cepat. Coba sebutkan nama fitur atau kendalanya (mis. Katalog, QRIS, DND, Pelatihan AI, Tracking AI, atau Manajemen Storage).")
		if liveState.Role == "owner" {
			routes = append(routes,
				ai.AppGuideRouteSuggestion{Path: "/catalog", Label: "Katalog Layanan"},
				ai.AppGuideRouteSuggestion{Path: "/inbox", Label: "Chat / Inbox"},
				ai.AppGuideRouteSuggestion{Path: "/settings", Label: "Pengaturan"},
			)
		}
		return ai.AppGuideResponse{
			Answer:            b.String(),
			SuggestedRoutes:   sanitizeAppGuideRoutes(routes, liveState.Role),
			FollowUpQuestions: appGuideQuickQuestionsForPath(liveState.Role, liveState.CurrentPath),
			ModelID:           "app-guide-fallback",
		}
	}

	top := scored[0].topic
	b.WriteString(fmt.Sprintf("**%s**\n%s", top.Title, top.Summary))
	if len(top.Steps) > 0 {
		b.WriteString("\n\n**Langkah-langkah:**\n")
		for i, st := range top.Steps {
			b.WriteString(fmt.Sprintf("%d. %s\n", i+1, st))
		}
	} else if top.Route != "" {
		b.WriteString(fmt.Sprintf("\n\n**Langkah-langkah:**\n1. Silakan buka [Halaman %s](%s).\n", top.Title, top.Route))
	}
	if len(top.Effects) > 0 {
		b.WriteString("\n**Efek / Dampak di Aplikasi:**\n")
		for _, ef := range top.Effects {
			b.WriteString("• " + ef + "\n")
		}
	}
	if len(top.Tips) > 0 {
		b.WriteString("\n**Catatan:**\n")
		for _, tp := range top.Tips {
			b.WriteString("• " + tp + "\n")
		}
	}
	if liveState.Role == "owner" && (strings.Contains(qNorm, "tidak membalas") || strings.Contains(qNorm, "mati") || strings.Contains(qNorm, "qris") || strings.Contains(qNorm, "owner")) {
		b.WriteString("\n**Status cepat workspace saat ini:**\n")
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
	answer := sanitizeInlineMarkdownLinks(strings.TrimSpace(b.String()), liveState.Role)
	return ai.AppGuideResponse{
		Answer:            answer,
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

func (s *Server) listAppGuideMessagesForUser(ctx context.Context, userID uuid.UUID, limit int) ([]appGuideMessageDTO, error) {
	if s.pool == nil || userID == uuid.Nil {
		return []appGuideMessageDTO{}, nil
	}
	s.ensureAppGuideMessagesTable(ctx)
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, role, content, source, suggested_routes, follow_up_questions,
		       model_id, tokens_in, tokens_out, cost_idr, current_path, created_at
		FROM (
			SELECT id, role, content, source, suggested_routes, follow_up_questions,
			       model_id, tokens_in, tokens_out, cost_idr, current_path, created_at
			FROM app_guide_messages
			WHERE user_id = $1
			ORDER BY created_at DESC
			LIMIT $2
		) sub
		ORDER BY created_at ASC
	`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]appGuideMessageDTO, 0)
	for rows.Next() {
		var m appGuideMessageDTO
		var rawRoutes, rawFollow []byte
		if err := rows.Scan(
			&m.ID, &m.Role, &m.Content, &m.Source, &rawRoutes, &rawFollow,
			&m.ModelID, &m.TokensIn, &m.TokensOut, &m.CostIDR, &m.CurrentPath, &m.CreatedAt,
		); err != nil {
			continue
		}
		if len(rawRoutes) > 0 {
			_ = json.Unmarshal(rawRoutes, &m.SuggestedRoutes)
		}
		if len(rawFollow) > 0 {
			_ = json.Unmarshal(rawFollow, &m.FollowUpQuestions)
		}
		out = append(out, m)
	}
	return out, nil
}

func (s *Server) insertAppGuideMessage(ctx context.Context, userID uuid.UUID, m appGuideMessageDTO) (uuid.UUID, error) {
	if s.pool == nil || userID == uuid.Nil {
		return uuid.Nil, nil
	}
	s.ensureAppGuideMessagesTable(ctx)
	id := m.ID
	if id == uuid.Nil {
		id = uuid.New()
	}
	rb, _ := json.Marshal(m.SuggestedRoutes)
	if len(m.SuggestedRoutes) == 0 {
		rb = []byte("[]")
	}
	fb, _ := json.Marshal(m.FollowUpQuestions)
	if len(m.FollowUpQuestions) == 0 {
		fb = []byte("[]")
	}
	src := strings.TrimSpace(m.Source)
	if src == "" {
		src = "ai_live"
	}
	ts := m.CreatedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO app_guide_messages (
			id, user_id, role, content, source, suggested_routes, follow_up_questions,
			model_id, tokens_in, tokens_out, cost_idr, current_path, created_at
		) VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7::jsonb,$8,$9,$10,$11,$12,$13)
	`, id, userID, m.Role, m.Content, src, string(rb), string(fb),
		m.ModelID, m.TokensIn, m.TokensOut, m.CostIDR, m.CurrentPath, ts)
	return id, err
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

func (s *Server) handleListAppGuideMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	items, err := s.listAppGuideMessagesForUser(r.Context(), u.UserID, 100)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"items": []appGuideMessageDTO{}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleClearAppGuideMessages(w http.ResponseWriter, r *http.Request) {
	u, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "unauthorized"})
		return
	}
	s.ensureAppGuideMessagesTable(r.Context())
	_, err := s.pool.Exec(r.Context(), `DELETE FROM app_guide_messages WHERE user_id = $1`, u.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "cleared"})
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

	// Build conversation history from persistent DB messages first (fallback to client payload).
	hist := make([]ai.AppGuideHistoryTurn, 0, 8)
	if stored, err := s.listAppGuideMessagesForUser(r.Context(), u.UserID, 8); err == nil && len(stored) > 0 {
		for _, m := range stored {
			hist = append(hist, ai.AppGuideHistoryTurn{Role: m.Role, Content: trimRunesMax(m.Content, 700)})
		}
	} else {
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
	}

	topics := appGuideTopicsForRole(u.Role)
	liveState := s.buildAppGuideLiveState(r.Context(), u, body.CurrentPath, body.BrandID)

	now := time.Now().UTC()
	userMsgID, _ := s.insertAppGuideMessage(r.Context(), u.UserID, appGuideMessageDTO{
		Role:        "user",
		Content:     question,
		Source:      "user",
		CurrentPath: liveState.CurrentPath,
		CreatedAt:   now,
	})

	replyAndPersist := func(ans, src, modelID string, routes []ai.AppGuideRouteSuggestion, followUps []string, tokIn, tokOut int, cost int64) {
		safeAns := sanitizeInlineMarkdownLinks(ans, u.Role)
		safeRoutes := sanitizeAppGuideRoutes(routes, u.Role)
		asstMsgID, _ := s.insertAppGuideMessage(r.Context(), u.UserID, appGuideMessageDTO{
			Role:              "assistant",
			Content:           safeAns,
			Source:            src,
			SuggestedRoutes:   safeRoutes,
			FollowUpQuestions: followUps,
			ModelID:           modelID,
			TokensIn:          tokIn,
			TokensOut:         tokOut,
			CostIDR:           cost,
			CurrentPath:       liveState.CurrentPath,
			CreatedAt:         now.Add(1 * time.Millisecond),
		})
		writeJSON(w, http.StatusOK, map[string]any{
			"user_message_id":      userMsgID,
			"assistant_message_id": asstMsgID,
			"answer":               safeAns,
			"suggested_routes":     safeRoutes,
			"follow_up_questions":  followUps,
			"source":               src,
			"model_id":             modelID,
			"tokens_in":            tokIn,
			"tokens_out":           tokOut,
			"cost_idr":             cost,
		})
	}

	resolved := s.resolveAIModelForFeature(r.Context(), "app_guide", "")
	if !resolved.HasCredentials() {
		fb := fallbackAppGuideAnswer(question, topics, liveState)
		replyAndPersist(fb.Answer, "manual_fallback", fb.ModelID, fb.SuggestedRoutes, fb.FollowUpQuestions, 0, 0, 0)
		return
	}

	started := time.Now()
	provider := resolved.NewLiveProvider()
	resp, err := provider.AnswerAppGuide(r.Context(), ai.AppGuideRequest{
		Question:        question,
		CurrentPath:     liveState.CurrentPath,
		LiveState:       liveState,
		ManualTopics:    topics,
		History:         hist,
		ReasoningEffort: resolved.ReasoningEffort,
	})
	latencyMS := int(time.Since(started).Milliseconds())
	if err != nil {
		s.recordAIUsage(r.Context(), aiUsageRecord{
			ModelID:       resolved.ModelID,
			PromptVersion: "app-guide-v2",
			UsagePurpose:  "app_guide",
			UsageDetail:   "AI Guide gagal: " + question,
			Intent:        "app_guide_error",
			LatencyMS:     latencyMS,
			Status:        "failed",
			ErrorMessage:  err.Error(),
		})
		fb := fallbackAppGuideAnswer(question, topics, liveState)
		replyAndPersist(fb.Answer, "manual_fallback", fb.ModelID, fb.SuggestedRoutes, fb.FollowUpQuestions, 0, 0, 0)
		return
	}

	var brandUUID uuid.UUID
	if bs := strings.TrimSpace(body.BrandID); bs != "" && bs != "all" {
		brandUUID, _ = uuid.Parse(bs)
	}
	s.recordAIUsage(r.Context(), aiUsageRecord{
		BrandID:       brandUUID,
		ModelID:       resp.ModelID,
		PromptVersion: "app-guide-v2",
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

	replyAndPersist(resp.Answer, "ai_live", resp.ModelID, resp.SuggestedRoutes, resp.FollowUpQuestions, resp.TokensIn, resp.TokensOut, resp.CostIDR)
}
