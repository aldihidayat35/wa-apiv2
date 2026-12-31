package httpapi

import (
	"regexp"
	"strings"
)

var typoWordTokenRe = regexp.MustCompile(`[a-zA-Z0-9]+`)

// typoExactAbbrev maps unambiguous Indonesian WhatsApp vowel-drop / shorthand / glued tokens
// to their canonical forms before fuzzy matching runs.
var typoExactAbbrev = map[string]string{
	// Joined compound words
	"cekai":           "cek ai",
	"cekturnitin":     "cek turnitin",
	"cektuerntin":     "cek turnitin",
	"cekithenticate":  "cek ithenticate",
	"cekplagiasi":     "cek plagiasi",
	"cekplagiat":      "cek plagiat",
	"cekplagiarisme":  "cek plagiarisme",
	"parafaseai":      "parafrase ai",
	"parafraseai":     "parafrase ai",
	"cekgptzero":      "cek gptzero",
	"deteksiai":       "deteksi ai",
	"bayarqris":       "bayar qris",
	"kirimqris":       "kirim qris",
	"mintaqris":       "minta qris",
	"sudahbayar":      "sudah bayar",
	"udahbayar":       "sudah bayar",
	"sudahpesan":      "sudah pesan",
	"maupesan":        "mau pesan",
	"mauorder":        "mau order",
	"maucek":          "mau cek",
	"maurevisi":       "mau revisi",
	"norek":           "no rek",

	// Unambiguous vowel-drop / WA shorthand
	"byr":      "bayar",
	"byar":     "bayar",
	"bayr":     "bayar",
	"krm":      "kirim",
	"kirm":     "kirim",
	"tlg":      "tolong",
	"tlng":     "tolong",
	"tlong":    "tolong",
	"bntu":     "bantu",
	"brp":      "berapa",
	"brapa":    "berapa",
	"sdh":      "sudah",
	"sdah":     "sudah",
	"udh":      "sudah",
	"udha":     "sudah",
	"sudha":    "sudah",
	"blm":      "belum",
	"blum":     "belum",
	"kmrn":     "kemarin",
	"kmren":    "kemarin",
	"kemaren":  "kemarin",
	"sblmnya":  "sebelumnya",
	"seblumnya": "sebelumnya",
	"skrg":     "sekarang",
	"bntr":     "sebentar",
	"sbntr":    "sebentar",
	"dgn":      "dengan",
	"tgs":      "tugas",
	"hlm":      "halaman",
	"bkti":     "bukti",
	"bukt":     "bukti",
	"trf":      "transfer",
	"trnsfr":   "transfer",
	"tfnya":    "transfernya",
	"hrga":     "harga",
	"hrg":      "harga",
	"harg":     "harga",
	"rvisi":    "revisi",
	"rvsi":     "revisi",
	"revsi":    "revisi",
	"revsii":   "revisi",
	"refisi":   "revisi",
	"ordr":     "order",
	"odrer":    "order",
	"psn":      "pesan",
	"pesn":     "pesan",
	"prgs":     "progres",
	"progess":  "progres",
	"progress": "progres",
	"slsai":    "selesai",
	"selsai":   "selesai",
	"slse":     "selesai",
	"gnti":     "ganti",
	"btl":      "batal",
	"batl":     "batal",
	"btaal":    "batal",
	"cancle":   "cancel",
	"cncl":     "cancel",
	"qrs":      "qris",
	"qrsi":     "qris",
	"qirs":     "qris",
	"qiris":    "qris",
	"qirss":    "qris",
	"qriss":    "qris",
	"qr":       "qris",
	"fiel":     "file",
	"fil":      "file",
	"flie":     "file",
	"doku":     "dokumen",
	"dokumn":   "dokumen",
	"dmkn":     "dokumen",
	"mklh":     "makalah",
	"maklah":   "makalah",
	"artkl":    "artikel",
	"artkel":   "artikel",
	"jrnl":     "jurnal",
	"jrunal":   "jurnal",
	"prpsl":    "proposal",
	"proposl":  "proposal",
	"skrpisi":  "skripsi",
	"skrp":     "skripsi",
	"skrpsi":   "skripsi",
	"refrnsi":  "referensi",
	"reperensi": "referensi",
	"prfrse":   "parafrase",
	"parafase": "parafrase",
	"parafarse": "parafrase",
	"paraprase": "parafrase",
	"gtpzero":  "gptzero",
	"gptzro":   "gptzero",
	"turnitni": "turnitin",
	"turnitn":  "turnitin",
	"tuerntin": "turnitin",
	"trunitin": "turnitin",
	"ithenticte": "ithenticate",
	"ithenticat": "ithenticate",
	"rekenig":  "rekening",
	"reknig":   "rekening",
	"rek":      "rekening",
	"dapus":    "daftar pustaka",
	"perbaiky": "perbaiki",
	"prbaiki":  "perbaiki",
	"lnsg":     "langsung",
	"lngsng":   "langsung",
	"lngsung":  "langsung",
	"sklian":   "sekalian",
	"jdinya":   "jadinya",
	"jdnya":    "jadinya",
	"minta":    "minta",
	"plagiatrisme": "plagiarisme",
	"plagiarime":   "plagiarisme",
	"plagiarims":   "plagiarisme",
	"plagiarism":   "plagiarisme",
	"barkode":      "barcode",
	"barcod":       "barcode",
	"barkod":       "barcode",
	"pmbayaran":    "pembayaran",
	"pembayarn":    "pembayaran",
	"terimaksih":   "terimakasih",
	"trmakasih":    "terimakasih",
	"mksih":        "makasih",
	"mksh":         "makasih",
	"dedline":      "deadline",
	"dedlain":      "deadline",
	"deadlin":      "deadline",
	"dpline":       "deadline",
}

// canonicalTypoVocab holds domain words for safe Damerau-Levenshtein matching.
// Short words (len <= 3) are NEVER fuzzy-matched to prevent false positives.
var canonicalTypoVocab = []string{
	// len 4–6 (max distance 1)
	"qris", "bayar", "lunas", "batal", "cancel", "jurnal", "revisi", "harga",
	"biaya", "tarif", "order", "pesan", "kirim", "sudah", "belum", "minta",
	"boleh", "ulang", "file", "ganti", "pindah", "daftar", "filter", "desain",
	"grafis", "bukti", "status", "selesai", "lanjut", "setuju", "tunggu",
	"diskon", "kurang", "mahal", "tolong", "bantu", "pengen", "ingin", "angka",
	"cukup", "tulis", "buat", "cekin", "kapan", "pesan", "cetak", "beres",
	"ceknya", "joki", "nego",

	// len >= 7 (max distance 2)
	"turnitin", "plagiarisme", "plagiasi", "plagiat", "parafrase", "ithenticate",
	"gptzero", "makalah", "artikel", "proposal", "presentasi", "skripsi",
	"referensi", "animasi", "editing", "modeling", "publikasi", "layouting",
	"humanize", "deteksi", "barcode", "rekening", "transfer", "pembayaran",
	"dokumen", "perbaiki", "perbaikan", "similarity", "terimakasih", "makasih",
	"sebentar", "deadline", "progres", "kemarin", "sebelumnya",
	"sekalian", "langsung", "jadinya", "pustaka", "exclude", "kutipan",
	"menurunkan", "turunkan", "turunin", "pencarian", "carikan", "konfirmasi",
	"pengecekan", "pengiriman", "verifikasi", "pelunasan", "dicancel", "dibatalkan",
	"ditransfer", "dibayar", "dikirim", "diubah", "diganti", "diperbaiki",
}

// canonicalExactSet allows O(1) skip when a token is already a valid canonical word.
var canonicalExactSet = func() map[string]bool {
	m := make(map[string]bool, len(canonicalTypoVocab))
	for _, w := range canonicalTypoVocab {
		m[w] = true
	}
	return m
}()

// nonTypoBlocklist protects common Indonesian words from EVER being rewritten by fuzzy matching
// (e.g. "bisa" != "biaya", "baca" != "batal", "baru" != "bantu", "kamar" != "kapan").
var nonTypoBlocklist = func() map[string]bool {
	words := []string{
		"bisa", "biasa", "bisakah", "saya", "kaya", "baru", "lama", "hari", "dari", "kami",
		"kamu", "kita", "anda", "lagi", "pagi", "siang", "sore", "malam", "kapan", "kalau",
		"kalo", "cuma", "sama", "buat", "bikin", "tapi", "atau", "juga", "untuk", "dalam",
		"pada", "akan", "tidak", "semua", "masih", "nanti", "lebih", "bagus", "cepat", "tanya",
		"mohon", "terima", "kasih", "halo", "hallo", "selain", "bukan", "tanpa", "punya", "sendiri",
		"sebelum", "sesudah", "setelah", "benar", "salah", "pakai", "pake", "make", "lewat", "sekarang",
		"maksud", "format", "judul", "topik", "materi", "contoh", "nomor", "waktu", "menit", "paket",
		"satuan", "hasil", "proses", "antrean", "mulai", "ubah", "tambah", "hapus", "coret", "detail",
		"catatan", "gambar", "foto", "video", "audio", "suara", "stiker", "nominal", "saldo", "metode",
		"manual", "otomatis", "admin", "owner", "klien", "teman", "dosen", "kampus", "kuliah", "ujian",
		"kuis", "baku", "kamar", "bayi", "baca", "tahu", "mau", "apa", "ada", "ini", "itu",
		"yang", "yg", "kak", "min", "ya", "iya", "oke", "ok", "siap", "baik", "deal", "gas",
		"done", "paid", "sent", "dlu", "dulu", "tf", "dp", "ai", "ppt", "ojs", "cjr", "cbr",
		"ref", "bab", "sinta", "scopus", "cek", "halaman", "kata", "soal", "mana", "siapa",
		"kenapa", "gimana", "berapa", "belas", "puluh", "ratus", "ribu", "juta", "persen", "kirim",
		"kira", "karya", "beda", "lain", "lainnya", "biasanya", "barang", "bawa", "bilang", "bukanlah",
		"cara", "cari", "cocok", "coba", "cukup", "data", "dapat", "deket", "dekat", "depan", "diatas",
		"dibawah", "dikasih", "disini", "disana", "dong", "doang", "duluan", "enak", "gampang", "gausah",
		"gratis", "info", "izin", "jadi", "jalan", "jam", "jelas", "jenis", "jumlah", "kabar",
		"kabari", "kali", "kanan", "kecil", "kejar", "kelas", "kelar", "keluar", "kerja", "ketik",
		"kiri", "komplain", "kosong", "kumpul", "kurir", "layar", "lepas", "lihat", "link", "list",
		"lokasi", "maaf", "main", "makan", "masuk", "memang", "minta", "misal", "model", "mudah",
		"mungkin", "mulanya", "nama", "nanya", "nggak", "ngga", "nih", "nilai", "nota", "orang",
		"padahal", "paham", "paling", "panjang", "pas", "pasti", "perlu", "pilih", "poin", "pokok",
		"porsi", "pulang", "rapi", "rata", "ready", "resmi", "rugi", "rumah", "sabar", "sampai",
		"sampe", "saran", "satu", "sebut", "segera", "selalu", "selamat", "semoga", "send", "serius",
		"sesuai", "setiap", "sewa", "sini", "sisa", "skor", "slot", "susah", "syarat", "tabel",
		"tadi", "tagih", "tahun", "tampak", "tanda", "target", "taruh", "tempat", "tepat", "terbit",
		"terus", "tetap", "tinggal", "tinggi", "total", "tulis", "tutup", "uang", "umum", "urut",
		"versi", "wajib", "warna", "yakin", "kagak", "kayak", "seperti", "gitu", "gini", "bgt",
		"banget", "aja", "saja", "nya", "sih", "deh", "lah", "kah", "tuh", "kok",
		"loh", "biar", "supaya", "agar", "karena", "karna", "jd", "tdi", "td",
	}
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}()

func containsDigit(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			return true
		}
	}
	return false
}

// collapseRepeatedRunes collapses 3+ identical consecutive runes to 1 (e.g. "cekkk" -> "cek", "qrisss" -> "qris")
// and normalizes trailing/double elongations on common WA tokens (e.g. "cekk" -> "cek", "iyaa" -> "iya").
func collapseRepeatedRunes(s string) string {
	rs := []rune(s)
	if len(rs) < 2 {
		return s
	}
	out := make([]rune, 0, len(rs))
	run := 1
	for i := 0; i < len(rs); i++ {
		if i > 0 && rs[i] == rs[i-1] {
			run++
			if run <= 2 {
				out = append(out, rs[i])
			}
		} else {
			run = 1
			out = append(out, rs[i])
		}
	}
	collapsed := string(out)
	// Also collapse any double letter down to single if the single version is in abbrev/canonical/blocklist
	// (e.g. "cekk" -> "cek", "iyaa" -> "iya", "kakk" -> "kak", "qriis" -> "qris", "revsii" -> "revsi").
	dedup := make([]rune, 0, len(out))
	for i := 0; i < len(out); i++ {
		if i > 0 && out[i] == out[i-1] {
			continue
		}
		dedup = append(dedup, out[i])
	}
	dedupStr := string(dedup)
	if dedupStr != collapsed {
		if _, ok := typoExactAbbrev[dedupStr]; ok {
			return dedupStr
		}
		if canonicalExactSet[dedupStr] || nonTypoBlocklist[dedupStr] {
			return dedupStr
		}
	}
	return collapsed
}

// damerauLevenshtein computes the optimal string alignment distance over runes
// (insert, delete, substitute, and adjacent transposition all cost 1).
func damerauLevenshtein(a, b string) int {
	ra := []rune(a)
	rb := []rune(b)
	la, lb := len(ra), len(rb)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	if la > 40 || lb > 40 {
		return 99
	}
	// Stack-friendly fixed flat slice for small WA words
	var d [42][42]int
	for i := 0; i <= la; i++ {
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}
	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			v := d[i-1][j] + 1
			if ins := d[i][j-1] + 1; ins < v {
				v = ins
			}
			if sub := d[i-1][j-1] + cost; sub < v {
				v = sub
			}
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				if tr := d[i-2][j-2] + 1; tr < v {
					v = tr
				}
			}
			d[i][j] = v
		}
	}
	return d[la][lb]
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func maxAllowedTypoDistance(canonLen int) int {
	if canonLen <= 3 {
		return 0
	}
	if canonLen <= 6 {
		return 1
	}
	return 2
}

func matchCanonicalToken(tok string) (string, bool) {
	if len(tok) <= 3 || containsDigit(tok) {
		return tok, false
	}
	if canonicalExactSet[tok] || nonTypoBlocklist[tok] {
		return tok, false
	}
	bestWord := ""
	bestDist := 99
	tLen := len(tok)

	for _, canon := range canonicalTypoVocab {
		cLen := len(canon)
		maxDist := maxAllowedTypoDistance(cLen)
		if maxDist == 0 {
			continue
		}
		if absInt(tLen-cLen) > maxDist {
			continue
		}
		// Prefix sanity guard against false positives (e.g. "bisa" vs "biaya", "baca" vs "batal")
		if maxDist == 1 {
			if tok[0] != canon[0] && !(tLen >= 2 && cLen >= 2 && tok[0] == canon[1] && tok[1] == canon[0]) {
				continue
			}
		} else {
			if tok[0] != canon[0] && !(tLen >= 2 && cLen >= 2 && (tok[0] == canon[1] || tok[1] == canon[0])) {
				continue
			}
		}
		dist := damerauLevenshtein(tok, canon)
		if dist <= maxDist && dist < bestDist {
			bestDist = dist
			bestWord = canon
			if bestDist == 1 && absInt(tLen-cLen) == 0 {
				break
			}
		}
	}
	if bestWord != "" {
		return bestWord, true
	}
	return tok, false
}

func normalizeSingleWord(raw string) string {
	tok := strings.ToLower(raw)
	if len(tok) <= 1 || containsDigit(tok) {
		return tok
	}
	if mapped, ok := typoExactAbbrev[tok]; ok {
		return mapped
	}
	if canonicalExactSet[tok] || nonTypoBlocklist[tok] {
		return tok
	}
	tok = collapseRepeatedRunes(tok)
	if mapped, ok := typoExactAbbrev[tok]; ok {
		return mapped
	}
	if canonicalExactSet[tok] || nonTypoBlocklist[tok] {
		return tok
	}
	// Handle Indonesian enclitic suffixes (-nya, -in, -an) on domain words (e.g. "turnitninya" -> "turnitinnya", "qrsinya" -> "qrisnya")
	for _, sfx := range []string{"nya", "in", "an"} {
		if len(tok) > len(sfx)+3 && strings.HasSuffix(tok, sfx) {
			stem := strings.TrimSuffix(tok, sfx)
			stem = collapseRepeatedRunes(stem)
			if mapped, ok := typoExactAbbrev[stem]; ok {
				return mapped + sfx
			}
			if canonicalExactSet[stem] || nonTypoBlocklist[stem] {
				return stem + sfx
			}
			if fixed, ok := matchCanonicalToken(stem); ok {
				return fixed + sfx
			}
		}
	}
	if fixed, ok := matchCanonicalToken(tok); ok {
		return fixed
	}
	return tok
}

// normalizeTypoText normalizes lowercased Indonesian WhatsApp chat text with elongation collapsing,
// unambiguous abbreviations, glued-word splitting, and safe Damerau-Levenshtein fuzzy matching.
// Preserves punctuation, spacing, and any tokens containing digits (prices, Sinta 5, Bab 4, 3D, etc.).
func normalizeTypoText(msg string) string {
	if strings.TrimSpace(msg) == "" {
		return ""
	}
	low := strings.ToLower(msg)
	return typoWordTokenRe.ReplaceAllStringFunc(low, normalizeSingleWord)
}
