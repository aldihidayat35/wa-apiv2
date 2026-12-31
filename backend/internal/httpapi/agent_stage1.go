package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

const (
	StageSapaanAwal              = "SAPAAN_AWAL"
	StageMenungguForm            = "MENUNGGU_FORM"
	StageValidasiForm            = "VALIDASI_FORM"
	StageGaliKebutuhan           = "GALI_KEBUTUHAN"
	StageMenungguHargaOwner      = "MENUNGGU_HARGA_OWNER"
	StageMenungguSetujuDP        = "MENUNGGU_SETUJU_DP"
	StageMenungguBayarDP         = "MENUNGGU_BAYAR_DP"
	StageMenungguVerifikasiOwner = "MENUNGGU_VERIFIKASI_OWNER"
	StageDiproses                = "DIPROSES"
)

type ServiceFormField struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Aliases  []string `json:"aliases,omitempty"`
	Required bool     `json:"required"`
}

type ServiceFormConfig struct {
	TemplateCode    string             `json:"template_code,omitempty"`
	FormText        string             `json:"form_text,omitempty"`
	MediaStorageKey string             `json:"-"`
	MediaFilename   string             `json:"-"`
	RequiredFields  []ServiceFormField `json:"required_fields,omitempty"`
	OptionalFields  []string           `json:"optional_fields,omitempty"`
}

type StageOpenQuestion struct {
	Key      string `json:"key"`
	Topic    string `json:"topic"`
	Question string `json:"question"`
	Reason   string `json:"reason"` // vague_reference | conflict | missing_scope | clarification
}

type StageBriefNote struct {
	Text           string `json:"text"`
	SourceMsgID    string `json:"source_msg_id,omitempty"`
	AttachmentID   string `json:"attachment_id,omitempty"`
	AttachmentName string `json:"attachment_name,omitempty"`
	Scope          string `json:"scope,omitempty"`
	CreatedAt      string `json:"created_at"`
}

type BrandDPRule struct {
	MinPercent       int   `json:"dp_min_percent"`
	MaxPercent       int   `json:"dp_max_percent"`
	RoundingStrategy string `json:"dp_rounding_strategy"`
	RoundingStep     int64 `json:"dp_rounding_step"`
	RuleConfigured   *bool `json:"dp_rule_configured"`
}

type stageInboundAttachment struct {
	Filename         string
	MimeType         string
	SizeBytes        int64
	BodyBase64       string
	StorageKey       string
	AIContexts       []ai.AttachmentContext
	PaymentProof     *paymentProofAlertPayload
	BatchAttachments []chatAttachmentRow
}

type stageTurnResult struct {
	Handled      bool
	OrderID      uuid.UUID
	OrderCode    string
	Stage        string
	ReplyText    string
	Intent       string
	QRISSent     bool
	QRISAmount   int64
	QRISMsgID    string
	OwnerNotified bool
	OwnerMsgID   string
	NeedsEscalation bool
	EscalationReason string
	EscalationQuestion string
}

var (
	stageEmailRe    = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	stagePageNumRe  = regexp.MustCompile(`(?i)(\d+)\s*(halaman|hlm|hal|pages?|kata|words?|slide|menit)`)
	stageLineKVRe   = regexp.MustCompile(`^\s*(?:[-*•]|\d+[.)])?\s*([^:\n]{2,55}?)\s*:\s*(.*)$`)
	stageNatDeadlineLabeledRe = regexp.MustCompile(`(?i)\b(?:deadline|dead\s*line|dedlain|tenggat|batas\s*waktu|kumpul)\s*(?:nya|ny|ku)?\s*(?:hari|besok|lusa|minggu|senin|selasa|rabu|kamis|jumat|sabtu|malam|sore|pagi|siang|tgl|tanggal|jam|pukul|\d)[^,;\n]{0,40}`)
	stageNatDeadlinePhraseRe  = regexp.MustCompile(`(?i)\b(?:hari\s+ini|besok|lusa|malam\s+ini|sore\s+ini|pagi\s+ini|siang\s+ini|minggu\s+depan|akhir\s+bulan|(?:tgl|tanggal)\s*\d{1,2}(?:\s+[a-z]{3,9})?(?:\s+\d{2,4})?|\d{1,2}[/\-]\d{1,2}(?:[/\-]\d{2,4})?|\d{1,2}\s+(?:jan|feb|mar|apr|mei|may|jun|jul|agu|ags|aug|sep|okt|oct|nov|des|dec)[a-z]*(?:\s+\d{2,4})?|(?:senin|selasa|rabu|kamis|jum'?at|sabtu|minggu)(?:\s+(?:pagi|siang|sore|malam|depan|besok|ini))?(?:\s+(?:jam|pukul)\s*\d{1,2}(?:[:.]\d{2})?)?|(?:jam|pukul)\s*\d{1,2}(?:[:.]\d{2})?(?:\s*(?:wib|wita|wit|pagi|siang|sore|malam))?)\b`)
	stageNatDeadlineLeadRe    = regexp.MustCompile(`(?i)^\s*(?:deadline|dead\s*line|dedlain|tenggat|batas\s*waktu|kumpul)\s*(?:nya|ny|ku)?\s*(?:untuk|pada|di|sampai|sebelum|paling\s+lambat)?\s*`)
	stageNatPoliteTailRe      = regexp.MustCompile(`(?i)(?:[\s,;.\-]+(?:kak|kaka|min|admin|gan|sis|ya|yaa|yah|nih|dong|deh|saja|aja|banget|bgt|mksh|makasih|thanks))+\s*$`)
	stageNatPoliteLeadRe      = regexp.MustCompile(`(?i)^\s*(?:kak|kaka|min|admin|gan|sis|halo|hai|permisi|punten|assalamu'?alaikum|wa'?alaikumussalam)[\s,;.\-!]+`)
	stageNatNonDataRe         = regexp.MustCompile(`(?i)^\s*(?:(?:ok|oke|okay|okey|siap|sip|baik|boleh|iya|ya|yaa|yoi|gas|lanjut|deal|setuju|terima\s*kasih|makasih|thanks|tq|bentar|sebentar|tunggu|nanti|belum|blm|gak|nggak|ga|tidak|tdk|kak|min|admin|gimana|bagaimana|berapa|kapan|apa|mana|siapa|kenapa)[\s,.!]*)+$`)
	stageSpaceMulti     = regexp.MustCompile(`[ \t]{2,}`)
	stageBlankLineMulti = regexp.MustCompile(`\n{3,}`)
)

// canOfferDP enforces the strict Stage 1 application gate before any DP offer.
func canOfferDP(
	stage string,
	missingFields []string,
	openQuestions []StageOpenQuestion,
	summaryVersion int,
	clientConfirmedVersion *int,
	dpOfferedAt *time.Time,
) bool {
	return stage == StageGaliKebutuhan &&
		len(missingFields) == 0 &&
		len(openQuestions) == 0 &&
		summaryVersion > 0 &&
		clientConfirmedVersion != nil &&
		*clientConfirmedVersion == summaryVersion &&
		dpOfferedAt == nil
}

// selectDPAmountInRange picks a rounded DP amount strictly inside [20%, 30%] of total (or brand's configured sub-range within [20%, 30%]).
// serviceFixedDPAmount returns the fixed DP nominal and settlement phrasing for services
// that override the default 20–30% DP range (e.g. Publikasi Jurnal Sinta 5 & OJS).
func serviceFixedDPAmount(serviceCode, serviceName string) (dpAmt int64, settlementNote string, ok bool) {
	code := strings.ToUpper(strings.TrimSpace(serviceCode))
	name := strings.ToLower(strings.TrimSpace(serviceName))
	switch {
	case code == "PUB-SINTA5-FULL" || code == "PUB-SINTA5-ART" || strings.Contains(name, "sinta 5") || strings.Contains(name, "sinta5"):
		return 200000, "setelah LOA siap", true
	case code == "PUB-OJS" || code == "PUB-OJS-LAY" || (strings.Contains(name, "publikasi") && strings.Contains(name, "ojs")) || strings.Contains(name, "jurnal ojs"):
		return 50000, "setelah LOA terbit", true
	default:
		return 0, "", false
	}
}

func resolveDPForService(serviceCode, serviceName string, total int64, paymentSettings json.RawMessage) (amount int64, pct int, settlementNote string, needsOwnerDecision bool, reason string) {
	if fixedDP, note, ok := serviceFixedDPAmount(serviceCode, serviceName); ok && fixedDP > 0 {
		if total > 0 && fixedDP > total {
			fixedDP = total
		}
		if total > 0 {
			pct = int(math.Round(float64(fixedDP) * 100.0 / float64(total)))
			if pct < 1 {
				pct = 1
			} else if pct > 100 {
				pct = 100
			}
		} else {
			pct = 100
		}
		return fixedDP, pct, note, false, ""
	}
	amt, p, need, rsn := selectDPAmountInRange(total, paymentSettings)
	return amt, p, "setelah tugasnya selesai", need, rsn
}

// It never uses a hardcoded single percentage from examples.
func selectDPAmountInRange(total int64, paymentSettings json.RawMessage) (amount int64, pct int, needsOwnerDecision bool, reason string) {
	if total <= 0 {
		return 0, 0, true, "Total pesanan belum ditetapkan atau Rp0."
	}
	rule := BrandDPRule{
		MinPercent:       20,
		MaxPercent:       30,
		RoundingStrategy: "auto_round_in_range",
		RoundingStep:     0,
	}
	if len(paymentSettings) > 0 && string(paymentSettings) != "null" && string(paymentSettings) != "{}" {
		_ = json.Unmarshal(paymentSettings, &rule)
		if rule.RuleConfigured != nil && !*rule.RuleConfigured {
			return 0, 0, true, "Aturan pemilihan nominal DP belum dikonfigurasi untuk brand ini."
		}
	}
	if rule.MinPercent == 0 && rule.MaxPercent == 0 {
		rule.MinPercent = 20
		rule.MaxPercent = 30
	}
	if rule.MinPercent < 20 || rule.MaxPercent > 30 || rule.MinPercent > rule.MaxPercent {
		return 0, 0, true, fmt.Sprintf("Rentang DP (%d%%–%d%%) berada di luar batas Tahap 1 (20%%–30%%). Mohon konfirmasi owner.", rule.MinPercent, rule.MaxPercent)
	}

	minAmt := int64(math.Ceil(float64(total) * float64(rule.MinPercent) / 100.0))
	maxAmt := int64(math.Floor(float64(total) * float64(rule.MaxPercent) / 100.0))
	if minAmt < 1 {
		minAmt = 1
	}
	if maxAmt < minAmt {
		return 0, 0, true, "Rentang nominal DP terlalu kecil untuk menghasilkan nominal bulat. Mohon konfirmasi owner."
	}
	mid := float64(minAmt+maxAmt) / 2.0

	pickClosestMultiple := func(step int64) (int64, bool) {
		if step <= 0 {
			return 0, false
		}
		first := ((minAmt + step - 1) / step) * step
		if first > maxAmt {
			return 0, false
		}
		best := first
		bestDist := math.Abs(float64(first) - mid)
		for cand := first + step; cand <= maxAmt; cand += step {
			d := math.Abs(float64(cand) - mid)
			if d < bestDist || (d == bestDist && cand < best) {
				best = cand
				bestDist = d
			}
		}
		return best, true
	}

	if rule.RoundingStep > 0 {
		if val, ok := pickClosestMultiple(rule.RoundingStep); ok {
			p := int(math.Round(float64(val) * 100.0 / float64(total)))
			return val, p, false, ""
		}
	}

	// Auto choose the coarsest clean round step that lands inside [minAmt, maxAmt].
	for _, step := range []int64{100000, 50000, 25000, 10000, 5000, 1000, 500, 100} {
		if val, ok := pickClosestMultiple(step); ok {
			p := int(math.Round(float64(val) * 100.0 / float64(total)))
			return val, p, false, ""
		}
	}

	// Fallback exact integer midpoint (always strictly inside [minAmt, maxAmt]).
	val := int64(math.Round(mid))
	if val < minAmt {
		val = minAmt
	}
	if val > maxAmt {
		val = maxAmt
	}
	p := int(math.Round(float64(val) * 100.0 / float64(total)))
	return val, p, false, ""
}

// sanitizeNoProfileName strips GOWA profile names after "Kak" / "Kakak" so greetings always say just "Kak".
func sanitizeNoProfileName(reply, profileName string) string {
	out := strings.TrimSpace(reply)
	if out == "" {
		return out
	}
	full := strings.TrimSpace(profileName)
	if full == "" {
		return out
	}
	candidates := []string{full}
	if parts := strings.Fields(full); len(parts) > 0 && parts[0] != "" {
		candidates = append(candidates, parts[0])
	}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		if len([]rune(c)) < 2 {
			continue
		}
		escaped := regexp.QuoteMeta(c)
		re := regexp.MustCompile(`(?i)\b(kak(?:ak)?)\s+` + escaped + `\b`)
		out = re.ReplaceAllString(out, "$1")
		// Also strip plain leading/comma greeting if model wrote "Halo <name>,"
		reLead := regexp.MustCompile(`(?i)\b(halo|hai)\s+` + escaped + `\b`)
		out = reLead.ReplaceAllString(out, "$1 Kak")
	}
	out = strings.ReplaceAll(out, "\r\n", "\n")
	out = stageSpaceMulti.ReplaceAllString(out, " ")
	out = stageBlankLineMulti.ReplaceAllString(out, "\n\n")
	out = strings.ReplaceAll(out, "Kak ,", "Kak,")
	out = strings.ReplaceAll(out, "Kak .", "Kak.")
	out = strings.ReplaceAll(out, "Kak !", "Kak!")
	out = strings.ReplaceAll(out, "Kak ?", "Kak?")
	return strings.TrimSpace(out)
}

func normalizeFieldToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "&", " ")
	s = strings.ReplaceAll(s, "/", " ")
	s = strings.ReplaceAll(s, "-", " ")
	s = strings.ReplaceAll(s, "_", " ")
	return strings.Join(strings.Fields(s), " ")
}

func isNegativeOnlyAnswer(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	low = strings.Trim(low, ".!?, ")
	exact := map[string]bool{
		"tidak": true, "tidak ada": true, "nggak": true, "nggak ada": true,
		"ngga": true, "ngga ada": true, "gak": true, "gak ada": true,
		"ga": true, "ga ada": true, "enggak": true, "enggak ada": true,
		"belum": true, "belum ada": true, "tdk": true, "tdk ada": true,
		"no": true, "none": true, "kosong": true,
	}
	return exact[low]
}

func isSummaryClosureAnswer(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	low = strings.ReplaceAll(low, ",", " ")
	low = strings.Trim(low, ".!?, ")
	low = strings.Join(strings.Fields(low), " ")
	if isNegativeOnlyAnswer(low) {
		return true
	}
	phrases := []string{
		"cukup", "sudah cukup", "udah cukup", "oke cukup", "ok cukup",
		"itu aja", "itu saja", "nggak itu aja", "gak itu aja", "tidak itu aja",
		"ga ada tambahan", "gak ada tambahan", "nggak ada tambahan", "tidak ada tambahan",
		"sudah pas", "udah pas", "sudah lengkap", "udah lengkap", "sip cukup", "oke itu aja", "ok itu aja",
		"sudah sesuai", "udah sesuai", "sudah jelas", "udah jelas", "sudah jelas semua", "udah jelas semua",
	}
	for _, ph := range phrases {
		if low == ph || strings.HasPrefix(low, ph+" ") || strings.HasSuffix(low, " "+ph) {
			return true
		}
	}
	return false
}

func isAmbiguousAnswer(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	low = strings.Trim(low, ".! ")
	if low == "" || low == "?" || low == "hmm" || low == "hm" || low == "terserah" || low == "bebas" || low == "nanti" || low == "nanti dulu" || low == "gatau" || low == "gak tau" || low == "belum tahu" || low == "kurang tahu" || low == "apa ya" {
		return true
	}
	return false
}

func isOrderIntent(msg string) bool {
	low := normalizeTypoText(msg)
	for _, kw := range []string{"mau pesan", "mau order", "lanjut pesan", "lanjut order", "boleh pesan", "oke pesan", "ok pesan", "siap pesan", "oke, saya mau pesan", "saya mau pesan", "iya mau", "mau lanjut", "gas pesan", "lanjut isi form", "mau isi form", "kirim form"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// isUpfrontCheckOrderIntent detects clear intent to order/reorder a checking service (Cek Turnitin / AI / iThenticate)
// so Dynamic QRIS is sent immediately without waiting for file upload. Pure price inquiries return false.
func isUpfrontCheckOrderIntent(msg string) bool {
	if isOrderIntent(msg) || isPaymentDestinationRequest(msg) {
		return true
	}
	low := normalizeTypoText(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	hasCommit := false
	for _, kw := range []string{
		"mau cek", "ingin cek", "pengen cek", "pgn cek",
		"jadi cek", "jdinya cek", "jadinya cek",
		"order cek", "pesan cek", "cek lagi", "cek ulang", "di cek lagi", "dicek lagi",
		"cek in", "cekin", "tolong cek", "minta cek", "bantu cek",
		"cek file", "cek dokumen", "cek skripsi", "cek makalah", "cek artikel", "cek jurnal",
		"ini untuk cek", "langsung cek", "gas cek",
		"mau deteksi ai", "deteksi ai", "cek ai dong", "cek ai aja", "cek ai ya", "cek ai kak",
		"cek gptzero", "pakai gptzero", "pake gptzero", "mau gptzero", "order gptzero", "pesan gptzero", "langsung gptzero",
		"cek 2 file", "cek dua file", "double cek",
	} {
		if strings.Contains(low, kw) {
			hasCommit = true
			break
		}
	}
	if !hasCommit {
		return false
	}
	for _, pq := range []string{"berapa", "brp", "brapa", "harga", "tarif", "biaya", "pricelist", "daftar harga"} {
		if strings.Contains(low, pq) {
			strongCommit := strings.Contains(low, "mau cek") || strings.Contains(low, "jadi cek") ||
				strings.Contains(low, "jdinya cek") || strings.Contains(low, "jadinya cek") ||
				strings.Contains(low, "order") || strings.Contains(low, "pesan") ||
				strings.Contains(low, "cek lagi") || strings.Contains(low, "cek ulang") ||
				strings.Contains(low, "di cek lagi") || strings.Contains(low, "dicek lagi") ||
				strings.Contains(low, "mau deteksi ai") || strings.Contains(low, "cek ai aja") ||
				strings.Contains(low, "mau gptzero")
			if !strongCommit {
				return false
			}
		}
	}
	return true
}

var (
	qrisTypoRe    = regexp.MustCompile(`\bq(?:i+r+i*s+|r+i+s+s+|rs)(nya)?\b`)
	qrStandaloneRe = regexp.MustCompile(`\bqr(nya)?\b`)
)

func normalizeQRISSpelling(low string) string {
	s := qrisTypoRe.ReplaceAllString(normalizeTypoText(low), "qris$1")
	return qrStandaloneRe.ReplaceAllString(s, "qris$1")
}

func isExplicitQRISResendRequest(msg string) bool {
	low := normalizeQRISSpelling(strings.ToLower(strings.TrimSpace(msg)))
	if low == "" {
		return false
	}
	for _, kw := range []string{
		"kirim ulang qris", "kirim lagi qris", "minta qris lagi", "qris ulang", "qris lagi",
		"qrisnya hilang", "qris nya hilang", "qris tidak muncul", "qris nya tidak muncul",
		"qris ga muncul", "qris gak muncul", "minta ulang qris", "resend qris",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isPaymentDestinationRequest(msg string) bool {
	low := normalizeQRISSpelling(strings.ToLower(strings.TrimSpace(msg)))
	if low == "" {
		return false
	}
	for _, neg := range []string{
		"selain qris", "bukan qris", "tanpa qris",
		"gagal scan", "error qris", "qris error", "qris gagal",
		"ga bisa scan", "gak bisa scan", "tidak bisa scan",
	} {
		if strings.Contains(low, neg) {
			return false
		}
	}
	clean := strings.Trim(low, ".!?,😊🙏 ")
	if clean == "qris" {
		return true
	}
	for _, kw := range []string{
		"kirim ke mana", "kirim kemana",
		"bayar ke mana", "bayar kemana",
		"bayarnya ke mana", "bayarnya kemana",
		"transfer ke mana", "transfer kemana",
		"tf ke mana", "tf kemana",
		"no rek", "no rekening", "nomor rekening", "rekeningnya", "rekening nya", "minta rek", "minta rekening", "kirim rek", "kirim rekening",
		"ada qris", "punya qris",
		"minta qris", "kirim qris", "qris nya", "qrisnya", "mana qris", "scan qris",
		"pake qris", "pakai qris", "make qris", "bayar qris", "via qris", "lewat qris",
		"qris kak", "qris min", "qris dong", "qris aja", "qris ya", "mau qris", "boleh qris",
		"kirimkan qris", "barcode qris", "minta barcode", "kirim barcode", "kode qris",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func isDPApprovalAnswer(msg string) bool {
	low := normalizeTypoText(strings.TrimSpace(msg))
	for _, block := range []string{
		"tunggu", "nanti", "nego", "kurang", "mahal",
		"sebentar", "bentar", "bntr", "sabar", "otw",
		"lagi bayar", "lagi tf", "lagi transfer", "lagi buka",
	} {
		if strings.Contains(low, block) {
			return false
		}
	}
	isPayDest := isPaymentDestinationRequest(low)
	if !isPayDest {
		for _, thanks := range []string{"terima kasih", "terimakasih", "makasih", "makasi", "thanks", "trims", "tq", "thx", "mks", "mksh", "sama-sama"} {
			if strings.Contains(low, thanks) {
				return false
			}
		}
	}
	if strings.Contains(low, "?") && !isPayDest {
		return false
	}
	if isPayDest {
		return true
	}
	low = strings.ReplaceAll(low, ",", " ")
	low = strings.Trim(low, ".!?, ")
	low = strings.Join(strings.Fields(low), " ")
	for _, kw := range []string{"oke", "ok", "siap", "setuju", "deal", "boleh", "gas", "iya", "ya", "baik", "lanjut", "transfer sekarang", "kirim qris"} {
		if low == kw || strings.HasPrefix(low, kw+" ") || strings.Contains(low, "setuju") || strings.Contains(low, "kirim qris") || strings.Contains(low, "deal") {
			return true
		}
	}
	return false
}

func isPaymentReportMessage(msg string, hasAttachment bool) bool {
	low := normalizeTypoText(strings.TrimSpace(msg))
	clean := strings.Trim(low, ".!?,😊🙏 ")
	clean = strings.Join(strings.Fields(clean), " ")
	for _, kw := range []string{
		"sudah bayar", "udah bayar", "sudah dibayar", "udah dibayar", "sudah di bayar", "udah di bayar",
		"sudah transfer", "udah transfer", "sudah ditransfer", "udah ditransfer", "sudah di transfer", "udah di transfer",
		"sudah tf", "udah tf", "sudah ditf", "udah ditf", "sudah di tf", "udah di tf",
		"done bayar", "done tf", "telah bayar", "bukti bayar", "bukti transfer",
		"baru bayar", "baru transfer", "baru tf", "sdh bayar", "sdh tf", "sdh di tf", "sdh transfer",
		"sudah masuk", "udah masuk", "ini bukti", "nih bukti", "kirim bukti", "terbayar",
		"sudah dikirim", "udah dikirim",
	} {
		if strings.Contains(clean, kw) {
			return true
		}
	}
	// Short casual confirmations right after receiving QRIS (e.g. "done ya kak", "done", "sudah kak", "beres")
	if clean == "done" || clean == "sudah" || clean == "udah" || clean == "sdh" || clean == "beres" || clean == "paid" || clean == "sent" || clean == "sukses" || clean == "lunas" ||
		strings.HasPrefix(clean, "done ") || strings.HasPrefix(clean, "sudah kak") || strings.HasPrefix(clean, "udah kak") ||
		strings.HasPrefix(clean, "sudah ya") || strings.HasPrefix(clean, "udah ya") || strings.HasPrefix(clean, "sudah min") ||
		strings.HasPrefix(clean, "udah min") || strings.HasPrefix(clean, "beres ") || strings.HasPrefix(clean, "terkirim") {
		return true
	}
	if hasAttachment && (clean == "" || strings.Contains(clean, "bukti") || strings.Contains(clean, "bayar") || strings.Contains(clean, "tf") || strings.Contains(clean, "transfer") || strings.Contains(clean, "done") || strings.Contains(clean, "sudah") || strings.Contains(clean, "udah")) {
		return true
	}
	return false
}

var (
	negatedParenRe     = regexp.MustCompile(`(?i)\([^)]*(?:batal|cancel|gak\s+jadi|ga\s+jadi|nggak\s+jadi|tidak\s+jadi|enggak\s+jadi)[^)]*\)`)
	negatedAfterSvcRe  = regexp.MustCompile(`(?i)\b(?:yang\s+)?[a-z0-9/]{2,20}(?:\s+(?:yang|yg|tadi|tdi|kemarin|sebelumnya|itu|nya)){0,2}\s+(?:batal|cancel|di\s*cancel|dibatalkan|gak\s+jadi|ga\s+jadi|nggak\s+jadi|tidak\s+jadi|enggak\s+jadi)\b`)
	negatedBeforeSvcRe = regexp.MustCompile(`(?i)\b(?:bukan|batal|cancel|gak\s+jadi|ga\s+jadi|nggak\s+jadi|tidak\s+jadi|enggak\s+jadi)\s+(?:(?:order|pesan|joki|yang|yg)\s+)?[a-z0-9/]{2,20}\b`)
	summaryServiceRe   = regexp.MustCompile(`(?im)^\s*(?:\d+[.)]\s*|[•\-*]\s*)?layanan\s*:\s*([^\n—–-]+)`)
)

// stripNegatedServiceMentions removes negated or cancelled service phrases so messages like
// "Iya kak artikel tdi batal kak" never match "Artikel" as a newly chosen or switched service.
func stripNegatedServiceMentions(msg string) string {
	s := normalizeTypoText(msg)
	s = negatedParenRe.ReplaceAllString(s, " ")
	s = negatedAfterSvcRe.ReplaceAllString(s, " ")
	s = negatedBeforeSvcRe.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

// isNonOrderConfusionOrComplaint detects bewildered questions or corrections about an existing order
// (e.g. "Kok artikel kak?", "Kenapa jadi artikel?") so they never spawn phantom draft orders.
func isNonOrderConfusionOrComplaint(msg string) bool {
	l := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(msg)), " "))
	for _, pfx := range []string{"kak ", "min ", "admin "} {
		l = strings.TrimPrefix(l, pfx)
	}
	for _, kw := range []string{
		"kok ", "kenapa ", "knp ", "loh ", "lah ", "masa ", "bukan ", "salah ",
		"tadi kan ", "tdi kan ", "kan saya ", "kan aku ", "padahal ",
	} {
		if strings.HasPrefix(l, kw) {
			return true
		}
	}
	return false
}

// isUpfrontFullPaymentService returns true for checking services (Turnitin, iThenticate, GPTZero)
// that MUST be paid 100% upfront without DP per SOP Jasa 02–03.
func isUpfrontFullPaymentService(serviceCode, serviceName string) bool {
	code := strings.ToUpper(strings.TrimSpace(serviceCode))
	name := strings.ToLower(strings.TrimSpace(serviceName))
	if strings.Contains(name, "parafrase") || strings.HasPrefix(code, "PRF-") {
		return false
	}
	if strings.HasPrefix(code, "CEK-") {
		return true
	}
	if strings.HasPrefix(name, "cek ") || strings.Contains(name, "ithenticate") || strings.Contains(name, "gptzero") {
		return true
	}
	return false
}

// isCekAIOnlyService returns true ONLY for standalone Cek AI (GPTZero) checking service
// (excluding combo Turnitin+AI, Turnitin, iThenticate, and paraphrasing) because Cek AI has NO filters.
func isCekAIOnlyService(serviceCode, serviceName string) bool {
	code := strings.ToUpper(strings.TrimSpace(serviceCode))
	name := strings.ToLower(strings.TrimSpace(serviceName))
	if strings.Contains(name, "parafrase") || strings.HasPrefix(code, "PRF-") ||
		strings.Contains(name, "turnitin") || strings.EqualFold(code, "CEK-PAKET-TA") ||
		strings.Contains(name, "ithenticate") {
		return false
	}
	return strings.EqualFold(code, "CEK-AI-GPTZERO") || strings.HasPrefix(code, "CEK-AI") ||
		strings.Contains(name, "cek ai") || strings.Contains(name, "gptzero") || strings.Contains(name, "deteksi ai")
}

func countBatchDocs(att *stageInboundAttachment) int {
	if att == nil || att.PaymentProof != nil {
		return 0
	}
	n := 0
	for _, ba := range att.BatchAttachments {
		if ba.InferredRole == "payment_proof" {
			continue
		}
		if ba.MediaType == "document" || ba.DetectedKind == "pdf" || ba.DetectedKind == "docx" || ba.DetectedKind == "text" {
			n++
		}
	}
	return n
}

// computeVideoAnimationPrice calculates exact proportional pricing per second without 10s rounding.
// < 180s (< 3 min): Rp60.000/min. >= 180s (>= 3 min): Rp50.000/min for the entire duration.
func computeVideoAnimationPrice(seconds int) (price int64, ratePerMin int64) {
	if seconds <= 0 {
		return 0, 0
	}
	ratePerMin = 60000
	if seconds >= 180 {
		ratePerMin = 50000
	}
	price = int64(math.Round(float64(seconds) * float64(ratePerMin) / 60.0))
	return price, ratePerMin
}

// computeReferenceSearchPrice calculates total and per-reference rate for reference search service.
// < 20 refs: Rp2.000/ref. >= 20 refs: Rp1.500/ref.
func computeReferenceSearchPrice(count int) (total int64, perRef int64) {
	if count <= 0 {
		return 0, 0
	}
	perRef = 2000
	if count >= 20 {
		perRef = 1500
	}
	return int64(count) * perRef, perRef
}

var (
	parafrasePagesRe = regexp.MustCompile(`(?i)\b(\d{2,4})\s*(?:halaman|hlm|hal)\b`)
	refSearchCountRe = regexp.MustCompile(`(?i)\b(\d{1,4})\s*(?:referensi|ref|jurnal)\b`)
)

func isReferenceSearchPhrase(low string) bool {
	low = normalizeTypoText(low)
	for _, kw := range []string{
		"pencarian referensi",
		"cari referensi",
		"carikan referensi",
		"joki referensi",
		"referensi jurnal",
		"referensi skripsi",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func resolveReferenceSearchTargetCode(low string) string {
	maxCnt := 0
	for _, m := range refSearchCountRe.FindAllStringSubmatch(low, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && n > maxCnt {
			maxCnt = n
		}
	}
	if maxCnt >= 20 || strings.Contains(low, "di atas 20") || strings.Contains(low, "20 ke atas") || strings.Contains(low, "≥ 20") || strings.Contains(low, "≥20") || strings.Contains(low, ">= 20") || strings.Contains(low, ">=20") {
		return "TKT-REF-L"
	}
	return "TKT-REF-S"
}

var aiTermRe = regexp.MustCompile(`(?i)\b(?:cek\s+ai|ai|gpt\s*zero|gptzero|humanize|deteksi\s+ai)\b`)

func (s *Server) matchBrandServiceForMessage(ctx context.Context, brandID uuid.UUID, msg string) (uuid.UUID, string, string, int64, ServiceFormConfig, bool) {
	cleaned := stripNegatedServiceMentions(msg)
	if cleaned == "" {
		return uuid.Nil, "", "", 0, ServiceFormConfig{}, false
	}
	low := normalizeTypoText(cleaned)
	type svcCand struct {
		id    uuid.UUID
		code  string
		name  string
		skill string
		price int64
		rawFC json.RawMessage
		fc    ServiceFormConfig
	}
	resolveMatch := func(c svcCand) (uuid.UUID, string, string, int64, ServiceFormConfig, bool) {
		resolved := s.resolveServiceFormConfig(ctx, brandID, c.id, c.rawFC)
		return c.id, c.code, c.name, c.price, resolved, true
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, code, name, skill_required, base_price, form_config
		FROM services
		WHERE brand_id = $1 AND is_active = TRUE
		ORDER BY length(name) DESC, created_at ASC
	`, brandID)
	if err != nil {
		return uuid.Nil, "", "", 0, ServiceFormConfig{}, false
	}
	defer rows.Close()
	cands := make([]svcCand, 0)
	for rows.Next() {
		var c svcCand
		var rawFC []byte
		if rows.Scan(&c.id, &c.code, &c.name, &c.skill, &c.price, &rawFC) == nil {
			c.rawFC = append(json.RawMessage(nil), rawFC...)
			if len(rawFC) > 0 {
				_ = json.Unmarshal(rawFC, &c.fc)
			}
			cands = append(cands, c)
		}
	}

	// Guard: Sinta 1–4 / Scopus (non-Sinta 5, non-OJS) stay custom so Owner checks availability & price.
	isSinta5 := strings.Contains(low, "sinta 5") || strings.Contains(low, "sinta5")
	isLowerSintaOrScopus := strings.Contains(low, "sinta 1") || strings.Contains(low, "sinta1") ||
		strings.Contains(low, "sinta 2") || strings.Contains(low, "sinta2") ||
		strings.Contains(low, "sinta 3") || strings.Contains(low, "sinta3") ||
		strings.Contains(low, "sinta 4") || strings.Contains(low, "sinta4") ||
		strings.Contains(low, "scopus")
	if isLowerSintaOrScopus && !isSinta5 && !strings.Contains(low, "ojs") {
		return uuid.Nil, "", "", 0, ServiceFormConfig{}, false
	}

	// Publikasi Jurnal Sinta 5 & OJS (check BEFORE TKT-JURNAL so "publikasi jurnal" never collides with "buat jurnal").
	if isSinta5 {
		hasOwnArticle := strings.Contains(low, "artikel sudah ada") ||
			strings.Contains(low, "artikelnya sudah ada") ||
			strings.Contains(low, "sudah ada artikel") ||
			strings.Contains(low, "udah ada artikel") ||
			strings.Contains(low, "sudah punya artikel") ||
			strings.Contains(low, "udah punya artikel") ||
			strings.Contains(low, "naskah sudah ada") ||
			strings.Contains(low, "tinggal submit") ||
			strings.Contains(low, "tinggal publish") ||
			strings.Contains(low, "tinggal publikasi") ||
			strings.Contains(low, "cuma submit") ||
			strings.Contains(low, "hanya submit") ||
			strings.Contains(low, "sudah jadi artikel") ||
			strings.Contains(low, "file artikel")
		targetCode := "PUB-SINTA5-FULL"
		if hasOwnArticle {
			targetCode = "PUB-SINTA5-ART"
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, targetCode) {
				return resolveMatch(c)
			}
		}
	}
	if strings.Contains(low, "ojs") {
		wantsLayout := strings.Contains(low, "layout") ||
			strings.Contains(low, "lay out") ||
			strings.Contains(low, "tata letak") ||
			strings.Contains(low, "rapikan")
		targetCode := "PUB-OJS"
		if wantsLayout {
			targetCode = "PUB-OJS-LAY"
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, targetCode) {
				return resolveMatch(c)
			}
		}
	}

	// Reference search phrase check FIRST so "cari referensi jurnal" never collides with TKT-JURNAL or TKT-CJR.
	if isReferenceSearchPhrase(low) {
		targetCode := resolveReferenceSearchTargetCode(low)
		for _, c := range cands {
			if strings.EqualFold(c.code, targetCode) {
				return resolveMatch(c)
			}
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, "TKT-REF-S") || strings.EqualFold(c.code, "TKT-REF-L") {
				return resolveMatch(c)
			}
		}
	}

	// Compound phrase priority matches FIRST so "review jurnal" never collides with the shorter "Jurnal" service name
	// and "cek ai artikel/makalah/jurnal" always matches CEK-AI-GPTZERO (after hasParafraseTerm and combo CEK-PAKET-TA checks).
	compoundKeywordToCode := [][2]string{
		{"cek ithenticate", "CEK-ITHENTICATE"},
		{"ithenticate", "CEK-ITHENTICATE"},
		{"cek ai", "CEK-AI-GPTZERO"},
		{"deteksi ai", "CEK-AI-GPTZERO"},
		{"gptzero", "CEK-AI-GPTZERO"},
		{"gpt zero", "CEK-AI-GPTZERO"},
		{"cek turnitin", "CEK-TURNITIN"},
		{"cek plagiasi", "CEK-TURNITIN"},
		{"cek plagiat", "CEK-TURNITIN"},
		{"cek plagiar", "CEK-TURNITIN"},
		{"review jurnal", "TKT-CJR"},
		{"mereview jurnal", "TKT-CJR"},
		{"cjr", "TKT-CJR"},
		{"review buku", "TKT-CBR"},
		{"mereview buku", "TKT-CBR"},
		{"cbr", "TKT-CBR"},
		{"pembuatan jurnal", "TKT-JURNAL"},
		{"buat jurnal", "TKT-JURNAL"},
		{"bikin jurnal", "TKT-JURNAL"},
		{"jurnal ilmiah", "TKT-JURNAL"},
	}
	hasTurnitinTerm := strings.Contains(low, "turnitin") ||
		strings.Contains(low, "tuerntin") ||
		strings.Contains(low, "turnitn") ||
		strings.Contains(low, "trunitin") ||
		strings.Contains(low, "turnit") ||
		strings.Contains(low, "plagiasi") ||
		strings.Contains(low, "plagiat") ||
		strings.Contains(low, "plagiar")
	hasAITerm := aiTermRe.MatchString(low)
	hasParafraseTerm := strings.Contains(low, "parafrase") ||
		strings.Contains(low, "parafase") ||
		strings.Contains(low, "menurunkan ai") ||
		strings.Contains(low, "turunkan ai") ||
		strings.Contains(low, "turunin ai") ||
		strings.Contains(low, "humanize")

	// When client says they will paraphrase THEMSELVES before re-checking (e.g. "Apa bisa di cek lagi kah kak? Saya mau parafrase dlu"),
	// match the checking service (CEK-TURNITIN / CEK-PAKET-TA), NOT the paraphrasing service (PRF-20 Rp65.000).
	selfParaphraseRecheck := (strings.Contains(low, "saya mau parafrase") ||
		strings.Contains(low, "aku mau parafrase") ||
		strings.Contains(low, "mau parafrase dlu") ||
		strings.Contains(low, "mau parafrase dulu") ||
		strings.Contains(low, "parafrase sendiri") ||
		strings.Contains(low, "parafase sendiri") ||
		strings.Contains(low, "parafrase dlu") ||
		strings.Contains(low, "parafrase dulu")) &&
		(strings.Contains(low, "cek lagi") || strings.Contains(low, "di cek lagi") || strings.Contains(low, "dicek lagi") ||
			strings.Contains(low, "cek ulang") || strings.Contains(low, "di cek ulang") || strings.Contains(low, "dicek ulang") ||
			strings.Contains(low, "recheck"))
	if selfParaphraseRecheck {
		targetCode := "CEK-TURNITIN"
		if hasAITerm {
			targetCode = "CEK-PAKET-TA"
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, targetCode) {
				return resolveMatch(c)
			}
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, "CEK-TURNITIN") {
				return resolveMatch(c)
			}
		}
		hasParafraseTerm = false
		if !hasAITerm {
			hasTurnitinTerm = true
		}
	}

	if hasParafraseTerm {
		var targetCode string
		switch {
		case hasTurnitinTerm && hasAITerm:
			targetCode = "PRF-PAKET-TA"
		case hasAITerm:
			targetCode = "PRF-AI-20"
		default:
			pageCount := 0
			for _, m := range parafrasePagesRe.FindAllStringSubmatch(low, -1) {
				if n, err := strconv.Atoi(m[1]); err == nil && n > pageCount {
					pageCount = n
				}
			}
			is200Plus := pageCount >= 200 || strings.Contains(low, ">=200") || strings.Contains(low, "≥200") || strings.Contains(low, "di atas 200") || strings.Contains(low, "mulai 200")
			switch {
			case is200Plus && (strings.Contains(low, "10%") || strings.Contains(low, "10 persen") || strings.Contains(low, "di bawah 10")):
				targetCode = "PRF-200P-10"
			case is200Plus && (strings.Contains(low, "15%") || strings.Contains(low, "15 persen") || strings.Contains(low, "di bawah 15")):
				targetCode = "PRF-200P-15"
			case is200Plus:
				targetCode = "PRF-200P"
			case strings.Contains(low, "10%") || strings.Contains(low, "10 persen") || strings.Contains(low, "di bawah 10"):
				targetCode = "PRF-10"
			case strings.Contains(low, "15%") || strings.Contains(low, "15 persen") || strings.Contains(low, "di bawah 15"):
				targetCode = "PRF-15"
			default:
				targetCode = "PRF-20"
			}
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, targetCode) {
				return resolveMatch(c)
			}
		}
	}

	// Combo check package (Turnitin + Cek AI) takes priority over single CEK-TURNITIN / CEK-AI-GPTZERO.
	if !hasParafraseTerm && hasTurnitinTerm && hasAITerm {
		for _, c := range cands {
			if strings.EqualFold(c.code, "CEK-PAKET-TA") {
				return resolveMatch(c)
			}
		}
	}
	for _, pair := range compoundKeywordToCode {
		if !strings.Contains(low, pair[0]) {
			continue
		}
		for _, c := range cands {
			if strings.EqualFold(c.code, pair[1]) {
				return resolveMatch(c)
			}
		}
		if pair[1] == "TKT-JURNAL" {
			for _, c := range cands {
				if strings.EqualFold(c.code, "TKT-ARTIKEL") {
					return resolveMatch(c)
				}
			}
		}
		for _, c := range cands {
			if strings.Contains(strings.ToLower(c.name), pair[0]) {
				return resolveMatch(c)
			}
		}
	}

	// Generic name/code substring match next (handles brand-specific names like "Artikel Brand B")
	for _, c := range cands {
		if strings.Contains(low, strings.ToLower(c.name)) || (len(c.code) >= 3 && strings.Contains(low, strings.ToLower(c.code))) {
			return resolveMatch(c)
		}
	}

	// Priority keyword matches for common Akademik terms (by code first, then skill_required/name)
	keywordToCode := [][2]string{
		{"review jurnal", "TKT-CJR"},
		{"cjr", "TKT-CJR"},
		{"review buku", "TKT-CBR"},
		{"cbr", "TKT-CBR"},
		{"jurnal", "TKT-JURNAL"},
		{"artikel", "TKT-ARTIKEL"},
		{"makalah", "TKT-MAKALAH"},
		{"presentasi", "TKT-PPT"},
		{"ppt", "TKT-PPT"},
		{"gptzero", "CEK-AI-GPTZERO"},
		{"gpt zero", "CEK-AI-GPTZERO"},
		{"cek ai", "CEK-AI-GPTZERO"},
		{"deteksi ai", "CEK-AI-GPTZERO"},
		{"ithenticate", "CEK-ITHENTICATE"},
		{"ithenticat", "CEK-ITHENTICATE"},
		{"turnitin", "CEK-TURNITIN"},
		{"tuerntin", "CEK-TURNITIN"},
		{"turnitn", "CEK-TURNITIN"},
		{"trunitin", "CEK-TURNITIN"},
		{"turnit", "CEK-TURNITIN"},
		{"plagiasi", "CEK-TURNITIN"},
		{"plagiat", "CEK-TURNITIN"},
		{"plagiar", "CEK-TURNITIN"},
		{"parafrase", "PRF-20"},
		{"parafase", "PRF-20"},
		{"video animasi", "VID-ANIM-S"},
		{"animasi", "VID-ANIM-S"},
		{"video editing", "VID-EDIT"},
		{"editing video", "VID-EDIT"},
		{"desain grafis", "DES-GRAFIS"},
		{"3d modeling", "DES-3D"},
		{"bab 4", "SKR-BAB4"},
		{"proposal", "PROP-FULL-1X"},
	}
	for _, pair := range keywordToCode {
		if strings.Contains(low, pair[0]) {
			for _, c := range cands {
				if strings.EqualFold(c.code, pair[1]) {
					return resolveMatch(c)
				}
			}
			if pair[1] == "TKT-JURNAL" {
				for _, c := range cands {
					if strings.EqualFold(c.code, "TKT-ARTIKEL") {
						return resolveMatch(c)
					}
				}
			}
			for _, c := range cands {
				if strings.Contains(strings.ToLower(c.name), pair[0]) || strings.Contains(strings.ToLower(c.skill), strings.ReplaceAll(pair[0], " ", "_")) {
					return resolveMatch(c)
				}
			}
		}
	}
	return uuid.Nil, "", "", 0, ServiceFormConfig{}, false
}

// matchInactiveBrandServiceForMessage checks whether a client's message specifically mentions a service
// that is currently deactivated (out of stock), returning its reason and up to 3 active alternatives in the same category.
func (s *Server) matchInactiveBrandServiceForMessage(ctx context.Context, brandID uuid.UUID, msg string) (name, category, reason string, alternatives []string, matched bool) {
	cleaned := stripNegatedServiceMentions(msg)
	if cleaned == "" {
		return "", "", "", nil, false
	}
	low := normalizeTypoText(cleaned)
	type inactiveCand struct {
		id       uuid.UUID
		code     string
		name     string
		category string
		skill    string
		reason   string
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, code, name, category, skill_required, COALESCE(inactive_reason, '')
		FROM services
		WHERE brand_id = $1 AND is_active = FALSE
		ORDER BY length(name) DESC, created_at ASC
	`, brandID)
	if err != nil {
		return "", "", "", nil, false
	}
	defer rows.Close()
	cands := make([]inactiveCand, 0)
	for rows.Next() {
		var c inactiveCand
		if rows.Scan(&c.id, &c.code, &c.name, &c.category, &c.skill, &c.reason) == nil {
			cands = append(cands, c)
		}
	}
	if len(cands) == 0 {
		return "", "", "", nil, false
	}

	var picked *inactiveCand
	if isReferenceSearchPhrase(low) {
		targetCode := resolveReferenceSearchTargetCode(low)
		for i := range cands {
			if strings.EqualFold(cands[i].code, targetCode) {
				picked = &cands[i]
				break
			}
		}
	}
	keywordToCode := [][2]string{
		{"cek ithenticate", "CEK-ITHENTICATE"},
		{"ithenticate", "CEK-ITHENTICATE"},
		{"review jurnal", "TKT-CJR"},
		{"mereview jurnal", "TKT-CJR"},
		{"cjr", "TKT-CJR"},
		{"review buku", "TKT-CBR"},
		{"mereview buku", "TKT-CBR"},
		{"cbr", "TKT-CBR"},
		{"pembuatan jurnal", "TKT-JURNAL"},
		{"buat jurnal", "TKT-JURNAL"},
		{"bikin jurnal", "TKT-JURNAL"},
		{"jurnal ilmiah", "TKT-JURNAL"},
	}
	for _, pair := range keywordToCode {
		if picked != nil {
			break
		}
		if !strings.Contains(low, pair[0]) {
			continue
		}
		for i := range cands {
			if strings.EqualFold(cands[i].code, pair[1]) {
				picked = &cands[i]
				break
			}
		}
		if picked != nil {
			break
		}
	}
	if picked == nil {
		for i := range cands {
			if strings.Contains(low, strings.ToLower(cands[i].name)) || (len(cands[i].code) >= 3 && strings.Contains(low, strings.ToLower(cands[i].code))) {
				picked = &cands[i]
				break
			}
		}
	}
	if picked == nil {
		generalKwToCode := [][2]string{
			{"jurnal", "TKT-JURNAL"},
			{"artikel", "TKT-ARTIKEL"},
			{"makalah", "TKT-MAKALAH"},
			{"presentasi", "TKT-PPT"},
			{"ppt", "TKT-PPT"},
			{"gptzero", "CEK-AI-GPTZERO"},
			{"cek ai", "CEK-AI-GPTZERO"},
			{"turnitin", "CEK-TURNITIN"},
			{"parafrase", "PRF-20"},
		{"parafase", "PRF-20"},
			{"video animasi", "VID-ANIM-S"},
			{"animasi", "VID-ANIM-S"},
			{"video editing", "VID-EDIT"},
			{"editing video", "VID-EDIT"},
			{"desain grafis", "DES-GRAFIS"},
			{"3d modeling", "DES-3D"},
			{"bab 4", "SKR-BAB4"},
			{"proposal", "PROP-FULL-1X"},
		}
		for _, pair := range generalKwToCode {
			if !strings.Contains(low, pair[0]) {
				continue
			}
			for i := range cands {
				if strings.EqualFold(cands[i].code, pair[1]) || strings.Contains(strings.ToLower(cands[i].name), pair[0]) {
					picked = &cands[i]
					break
				}
			}
			if picked != nil {
				break
			}
		}
	}
	if picked == nil {
		return "", "", "", nil, false
	}

	altRows, aerr := s.pool.Query(ctx, `
		SELECT name, base_price, unit, is_fixed_price
		FROM services
		WHERE brand_id = $1 AND is_active = TRUE AND LOWER(category) = LOWER($2)
		ORDER BY base_price ASC, created_at ASC
		LIMIT 3
	`, brandID, picked.category)
	if aerr == nil {
		defer altRows.Close()
		for altRows.Next() {
			var aName, aUnit string
			var aPrice int64
			var aFixed bool
			if altRows.Scan(&aName, &aPrice, &aUnit, &aFixed) == nil {
				priceLabel := formatRupiahID(aPrice)
				if !aFixed {
					priceLabel = "mulai " + priceLabel
				}
				alternatives = append(alternatives, fmt.Sprintf("%s (%s)", aName, priceLabel))
			}
		}
	}
	return picked.name, picked.category, strings.TrimSpace(picked.reason), alternatives, true
}

func (s *Server) resolveServiceFormConfig(ctx context.Context, brandID, svcID uuid.UUID, rawFC json.RawMessage) ServiceFormConfig {
	var fc ServiceFormConfig
	if len(rawFC) > 0 && string(rawFC) != "null" && string(rawFC) != "{}" {
		_ = json.Unmarshal(rawFC, &fc)
	}
	if strings.TrimSpace(fc.TemplateCode) != "" {
		var body, mediaKey, mediaFile string
		if s.pool.QueryRow(ctx, `
			SELECT body, COALESCE(media_storage_key, ''), COALESCE(media_filename, '') FROM templates
			WHERE brand_id = $1 AND upper(code) = upper($2) AND is_active = TRUE
			LIMIT 1
		`, brandID, strings.TrimSpace(fc.TemplateCode)).Scan(&body, &mediaKey, &mediaFile) == nil {
			if strings.TrimSpace(fc.FormText) == "" {
				fc.FormText = strings.TrimSpace(body)
			}
			fc.MediaStorageKey = strings.TrimSpace(mediaKey)
			fc.MediaFilename = strings.TrimSpace(mediaFile)
		}
	}
	if len(fc.RequiredFields) == 0 {
		fc.RequiredFields = []ServiceFormField{
			{Key: "detail", Label: "Detail Kebutuhan", Aliases: []string{"detail", "deskripsi", "judul", "kebutuhan"}, Required: true},
		}
	}
	if strings.TrimSpace(fc.FormText) == "" {
		var sb strings.Builder
		sb.WriteString("FORMAT ORDER\n")
		for i, f := range fc.RequiredFields {
			sb.WriteString(fmt.Sprintf("%d. %s:\n", i+1, f.Label))
		}
		fc.FormText = strings.TrimSpace(sb.String())
	}
	_ = svcID
	return fc
}

func parseFormSubmission(msg string, existing map[string]string, fc ServiceFormConfig, hasAttachment bool, attFilename string) (merged map[string]string, parsedAny bool) {
	merged = make(map[string]string, len(existing)+4)
	for k, v := range existing {
		if strings.TrimSpace(v) != "" {
			merged[k] = strings.TrimSpace(v)
		}
	}

	matchFieldKey := func(rawLabel string) (string, bool) {
		norm := normalizeFieldToken(rawLabel)
		for _, f := range fc.RequiredFields {
			if norm == normalizeFieldToken(f.Key) || norm == normalizeFieldToken(f.Label) {
				return f.Key, true
			}
			for _, a := range f.Aliases {
				na := normalizeFieldToken(a)
				if norm == na || (len(na) >= 4 && strings.Contains(norm, na)) {
					return f.Key, true
				}
			}
		}
		return "", false
	}

	for _, line := range strings.Split(msg, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		m := stageLineKVRe.FindStringSubmatch(line)
		if len(m) == 3 {
			label := strings.TrimSpace(m[1])
			val := strings.TrimSpace(m[2])
			if val == "" || strings.HasPrefix(val, "(") && strings.HasSuffix(val, ")") {
				continue
			}
			// Handle combined "Nama Penulis & Email: Budi - budi@example.com"
			normLbl := normalizeFieldToken(label)
			if strings.Contains(normLbl, "penulis") && strings.Contains(normLbl, "email") {
				if em := stageEmailRe.FindString(val); em != "" {
					merged["email"] = em
					namePart := strings.Trim(strings.ReplaceAll(val, em, ""), " -–—,;/|()")
					if namePart != "" {
						merged["nama_penulis"] = namePart
					}
					parsedAny = true
					continue
				}
			}
			if key, ok := matchFieldKey(label); ok {
				merged[key] = val
				parsedAny = true
			}
		}
	}

	// Opportunistic inline extraction for natural follow-up answers (e.g., "nama penulisnya Budi, email budi@x.com")
	if em := stageEmailRe.FindString(msg); em != "" {
		for _, f := range fc.RequiredFields {
			if f.Key == "email" && merged["email"] == "" {
				merged["email"] = em
				parsedAny = true
			}
		}
	}
	if hasAttachment {
		for _, f := range fc.RequiredFields {
			if f.Key == "file_dokumen" && merged["file_dokumen"] == "" {
				if attFilename != "" {
					merged["file_dokumen"] = attFilename
				} else {
					merged["file_dokumen"] = "lampiran"
				}
				parsedAny = true
			}
		}
	}
	// Opportunistic natural free-text extraction when clients answer without "Label: Value" format
	// (e.g., "untuk tugas uas kak , deadline nya besok kak").
	trimmedMsg := strings.TrimSpace(msg)
	if trimmedMsg != "" && !strings.Contains(trimmedMsg, "?") && !isSimpleGreetingOrPing(trimmedMsg) && !stageNatNonDataRe.MatchString(trimmedMsg) {
		var deadlineFieldKey, detailFieldKey string
		for _, f := range fc.RequiredFields {
			if !f.Required || strings.TrimSpace(merged[f.Key]) != "" {
				continue
			}
			fk := normalizeFieldToken(f.Key)
			fl := normalizeFieldToken(f.Label)
			if deadlineFieldKey == "" && (fk == "deadline" || strings.Contains(fl, "deadline") || strings.Contains(fl, "tenggat")) {
				deadlineFieldKey = f.Key
				continue
			}
			if detailFieldKey == "" && (fk == "detail" || fk == "topik" || fk == "judul" || fk == "kebutuhan" ||
				strings.Contains(fl, "detail") || strings.Contains(fl, "kebutuhan") || strings.Contains(fl, "topik") || strings.Contains(fl, "judul") || strings.Contains(fl, "deskripsi")) {
				detailFieldKey = f.Key
				continue
			}
		}

		// Only run free-text heuristic if the message wasn't already parsed strictly as K:V lines.
		remaining := trimmedMsg
		hasLineKV := false
		for _, line := range strings.Split(trimmedMsg, "\n") {
			if stageLineKVRe.MatchString(strings.TrimSpace(line)) {
				hasLineKV = true
				break
			}
		}
		if !hasLineKV {
			if deadlineFieldKey != "" {
				if loc := stageNatDeadlineLabeledRe.FindStringIndex(remaining); loc != nil {
					raw := remaining[loc[0]:loc[1]]
					cleaned := strings.TrimSpace(stageNatDeadlineLeadRe.ReplaceAllString(raw, ""))
					cleaned = strings.TrimSpace(stageNatPoliteTailRe.ReplaceAllString(cleaned, ""))
					cleaned = strings.Trim(cleaned, " ,;.-–—")
					if cleaned != "" {
						merged[deadlineFieldKey] = cleaned
						parsedAny = true
						remaining = strings.TrimSpace(remaining[:loc[0]] + " " + remaining[loc[1]:])
					}
				} else if loc := stageNatDeadlinePhraseRe.FindStringIndex(remaining); loc != nil {
					raw := strings.TrimSpace(remaining[loc[0]:loc[1]])
					if raw != "" {
						merged[deadlineFieldKey] = raw
						parsedAny = true
						remaining = strings.TrimSpace(remaining[:loc[0]] + " " + remaining[loc[1]:])
					}
				}
			}

			if detailFieldKey != "" {
				cleaned := strings.TrimSpace(remaining)
				cleaned = stageNatPoliteLeadRe.ReplaceAllString(cleaned, "")
				cleaned = stageNatPoliteTailRe.ReplaceAllString(cleaned, "")
				cleaned = strings.Trim(cleaned, " ,;.-–—")
				// Avoid storing lone filler words or short non-meaningful tokens.
				cleaned = stageNatPoliteTailRe.ReplaceAllString(cleaned, "")
				cleaned = strings.Trim(cleaned, " ,;.-–—")
				if len(cleaned) >= 4 && !stageNatNonDataRe.MatchString(cleaned) && !isSimpleGreetingOrPing(cleaned) {
					merged[detailFieldKey] = cleaned
					parsedAny = true
				}
			}
		}
	}

	return merged, parsedAny
}

func validateRequiredFields(formData map[string]string, fc ServiceFormConfig) []string {
	missing := make([]string, 0)
	for _, f := range fc.RequiredFields {
		if !f.Required {
			continue
		}
		if strings.TrimSpace(formData[f.Key]) == "" {
			missing = append(missing, f.Label)
		}
	}
	return missing
}

func missingLabelsToKeys(missing []string, fc ServiceFormConfig) []string {
	out := make([]string, 0, len(missing))
	for _, lbl := range missing {
		found := ""
		for _, f := range fc.RequiredFields {
			if f.Label == lbl {
				found = f.Key
				break
			}
		}
		if found == "" {
			found = normalizeFieldToken(lbl)
		}
		out = append(out, found)
	}
	return out
}

func formatMissingFieldsPrompt(formData map[string]string, missing []string, fc ServiceFormConfig) string {
	present := make([]string, 0)
	for _, f := range fc.RequiredFields {
		if strings.TrimSpace(formData[f.Key]) != "" {
			present = append(present, f.Label)
		}
	}
	var sb strings.Builder
	if len(present) > 0 {
		sb.WriteString(strings.Join(present, ", "))
		sb.WriteString(" sudah ada, Kak. ")
	}
	if len(missing) == 1 {
		sb.WriteString("Boleh kirim ")
		sb.WriteString(strings.ToLower(missing[0]))
		sb.WriteString("nya juga, Kak?")
	} else if len(missing) == 2 {
		sb.WriteString("Boleh kirim ")
		sb.WriteString(strings.ToLower(missing[0]))
		sb.WriteString(" dan ")
		sb.WriteString(strings.ToLower(missing[1]))
		sb.WriteString("nya juga, Kak?")
	} else if len(missing) > 2 {
		last := strings.ToLower(missing[len(missing)-1])
		rest := make([]string, 0, len(missing)-1)
		for _, m := range missing[:len(missing)-1] {
			rest = append(rest, strings.ToLower(m))
		}
		sb.WriteString("Boleh lengkapi ")
		sb.WriteString(strings.Join(rest, ", "))
		sb.WriteString(", dan ")
		sb.WriteString(last)
		sb.WriteString("nya juga, Kak?")
	}
	return sb.String()
}

func detectCitationStyle(text string) string {
	low := strings.ToLower(text)
	switch {
	case strings.Contains(low, "ieee"):
		return "IEEE"
	case strings.Contains(low, "chicago"):
		return "Chicago"
	case strings.Contains(low, "mla"):
		return "MLA"
	case strings.Contains(low, "vancouver"):
		return "Vancouver"
	case strings.Contains(low, "harvard"):
		return "Harvard"
	case strings.Contains(low, "apa"):
		return "APA"
	default:
		return ""
	}
}

func detectLanguageChoice(text string) string {
	low := strings.ToLower(text)
	hasID := strings.Contains(low, "bahasa indonesia") || strings.Contains(low, "b. indonesia")
	hasEN := strings.Contains(low, "bahasa inggris") || strings.Contains(low, "b. inggris") || strings.Contains(low, "english")
	if hasID && !hasEN {
		return "Indonesia"
	}
	if hasEN && !hasID {
		return "Inggris"
	}
	return ""
}

func buildStageSummary(serviceName string, formData map[string]string, notes []StageBriefNote, fc ServiceFormConfig) string {
	var parts []string
	if strings.TrimSpace(serviceName) != "" {
		parts = append(parts, "Layanan: "+strings.TrimSpace(serviceName))
	}
	for _, f := range fc.RequiredFields {
		if v := strings.TrimSpace(formData[f.Key]); v != "" {
			parts = append(parts, fmt.Sprintf("%s: %s", f.Label, v))
		}
	}
	// Include any extra keys saved in formData
	known := make(map[string]bool)
	for _, f := range fc.RequiredFields {
		known[f.Key] = true
	}
	for k, v := range formData {
		if !known[k] && strings.TrimSpace(v) != "" {
			parts = append(parts, fmt.Sprintf("%s: %s", k, strings.TrimSpace(v)))
		}
	}
	for _, n := range notes {
		line := strings.TrimSpace(n.Text)
		if n.AttachmentName != "" && n.Scope != "" {
			line = fmt.Sprintf("Lampiran %s (%s)", n.AttachmentName, n.Scope)
		} else if n.AttachmentName != "" && line == "" {
			line = fmt.Sprintf("Lampiran %s", n.AttachmentName)
		}
		if line != "" {
			parts = append(parts, line)
		}
	}
	return strings.Join(parts, "\n")
}

func removeOpenQuestion(list []StageOpenQuestion, key string) []StageOpenQuestion {
	out := make([]StageOpenQuestion, 0, len(list))
	for _, q := range list {
		if q.Key != key {
			out = append(out, q)
		}
	}
	return out
}

func hasOpenQuestion(list []StageOpenQuestion, key string) bool {
	for _, q := range list {
		if q.Key == key {
			return true
		}
	}
	return false
}

func noteAlreadyCoversKey(notes []StageBriefNote, key string) bool {
	lowKey := strings.ToLower(key)
	for _, n := range notes {
		t := strings.ToLower(n.Text + " " + n.Scope)
		if lowKey == "contoh_dosen" && (strings.Contains(t, "daftar pustaka") || strings.Contains(t, "lampiran") || strings.Contains(t, "contoh dosen")) {
			return true
		}
		if lowKey == "panduan_dosen" && (strings.Contains(t, "panduan dosen") || strings.Contains(t, "tidak ada panduan")) {
			return true
		}
	}
	return false
}

func isSubstantiveNewRequirement(msg string) bool {
	if isNegativeOnlyAnswer(msg) || isSummaryClosureAnswer(msg) || isAmbiguousAnswer(msg) {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(msg))
	if len([]rune(low)) < 4 {
		return false
	}
	return true
}

func (s *Server) persistInboundAsset(ctx context.Context, orderID uuid.UUID, att *stageInboundAttachment, isWorkerVisible bool, kind string) (uuid.UUID, string, error) {
	if att == nil || strings.TrimSpace(att.Filename) == "" {
		return uuid.Nil, "", nil
	}
	if kind == "" {
		kind = "customer_input"
	}
	fname := filepath.Base(strings.TrimSpace(att.Filename))
	mime := strings.TrimSpace(att.MimeType)
	if mime == "" {
		mime = "application/octet-stream"
	}
	raw := []byte{}
	if strings.TrimSpace(att.BodyBase64) != "" {
		if decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(att.BodyBase64)); err == nil {
			raw = decoded
		}
	}
	if len(raw) == 0 && att.StorageKey == "" {
		raw = []byte("metadata-only:" + fname)
	}
	sum := sha256.Sum256(raw)
	shaHex := hex.EncodeToString(sum[:])
	size := att.SizeBytes
	if size <= 0 {
		size = int64(len(raw))
	}
	storageKey := strings.TrimSpace(att.StorageKey)
	if storageKey == "" {
		storageKey = fmt.Sprintf("stage1/%s/%s-%s", orderID.String(), uuid.NewString()[:8], fname)
		dst := filepath.Join(s.cfg.UploadDir, filepath.FromSlash(storageKey))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err == nil {
			_ = writeFileAtomic(dst, raw)
		}
	}
	assetID := uuid.New()
	_, err := s.pool.Exec(ctx, `
		INSERT INTO assets (id, order_id, kind, filename, mime_type, size_bytes, sha256, storage_key, is_worker_visible, retention_hold)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,FALSE)
	`, assetID, orderID, kind, fname, mime, size, shaHex, storageKey, isWorkerVisible)
	if err != nil {
		return uuid.Nil, "", err
	}
	return assetID, fname, nil
}

func (s *Server) syncOrderBriefTx(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, title string, formData map[string]string, notes []StageBriefNote, openQs []StageOpenQuestion, summary string, sourceMsgID string) error {
	var nextVer int
	_ = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version), 0) + 1 FROM order_briefs WHERE order_id = $1`, orderID).Scan(&nextVer)

	instList := make([]string, 0, len(notes))
	sourceRefs := make([]string, 0, len(notes)+1)
	if sourceMsgID != "" {
		sourceRefs = append(sourceRefs, sourceMsgID)
	}
	for _, n := range notes {
		label := strings.TrimSpace(n.Text)
		if n.AttachmentName != "" && n.Scope != "" {
			label = fmt.Sprintf("Lampiran %s: %s", n.AttachmentName, n.Scope)
		}
		if label != "" {
			instList = append(instList, label)
		}
		if n.SourceMsgID != "" {
			sourceRefs = append(sourceRefs, n.SourceMsgID)
		}
	}
	openQTexts := make([]string, 0, len(openQs))
	for _, q := range openQs {
		openQTexts = append(openQTexts, q.Question)
	}

	specBytes, _ := json.Marshal(formData)
	instBytes, _ := json.Marshal(instList)
	oqBytes, _ := json.Marshal(openQTexts)
	srcBytes, _ := json.Marshal(sourceRefs)

	_, err := tx.Exec(ctx, `
		INSERT INTO order_briefs (
			id, order_id, version, deliverables, specs, confirmed_instructions,
			open_questions, source_refs, owner_notes, worker_visible_summary
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'',$9)
	`, uuid.New(), orderID, nextVer, title, string(specBytes), instBytes, oqBytes, srcBytes, summary)
	if err != nil {
		return err
	}

	// Keep existing assignment's public_summary synced so assigned worker always sees the confirmed needs & constraints.
	_, _ = tx.Exec(ctx, `
		UPDATE assignments SET public_summary = $2, updated_at = NOW()
		WHERE order_id = $1
	`, orderID, summary)
	return nil
}

var (
	listItemLineRe       = regexp.MustCompile(`^\s*(?:[•\-\*]|\d+[.)])\s+`)
	listInlineIntroRe    = regexp.MustCompile(`([^\n:]{10,}:)[ \t]+((?:[•\-\*]|\d+[.)])\s+)`)
	listInlineCloseRe    = regexp.MustCompile(`(?i)\s+(Permintaan revisinya|Permintaan revisi|Mohon ditunggu|Kalau sudah sesuai|Kalau masih ada|Kalau ada tambahan|Kalau semuanya|Kalau sudah|Kalau sekalian|Kalau tidak ada|Kalau ada|Kalau nama|Sekalian konfirmasi|Ada yang mau|Ada tambahan|Tinggal beberapa|Boleh dilengkapi|Boleh kirim|Oh iya|Jika |Apakah |Nanti |Biar |Silakan |Begitu ada kabar|Begitu selesai|Terima kasih|Makasih|Alasan:)`)
	listInlinePunctEndRe = regexp.MustCompile(`([?!])[ \t]+([A-Z])`)
)

// formatListSpacing ensures outbound WhatsApp messages never glue a list onto the intro line
// or glue a closing sentence onto the last list item.
func formatListSpacing(text string) string {
	raw := strings.ReplaceAll(text, "\r\n", "\n")
	// Break intro sentence ending with ':' before the first inline list marker (skip timestamps like 07:00).
	raw = listInlineIntroRe.ReplaceAllStringFunc(raw, func(m string) string {
		idx := strings.IndexByte(m, ':')
		if idx <= 0 {
			return m
		}
		prev := m[idx-1]
		if prev >= '0' && prev <= '9' {
			return m
		}
		rest := strings.TrimLeft(m[idx+1:], " \t")
		return m[:idx+1] + "\n\n" + rest
	})
	lines := strings.Split(raw, "\n")
	expanded := make([]string, 0, len(lines)+4)
	for _, ln := range lines {
		if listItemLineRe.MatchString(ln) {
			if loc := listInlineCloseRe.FindStringIndex(ln); loc != nil && loc[0] > 4 {
				expanded = append(expanded, strings.TrimRight(ln[:loc[0]], " "), "", strings.TrimLeft(ln[loc[0]:], " "))
				continue
			}
			if loc := listInlinePunctEndRe.FindStringSubmatchIndex(ln); loc != nil && loc[0] > 4 {
				// Keep the punctuation mark (group 1) on the list line and move the next capitalized sentence down.
				splitAt := loc[3]
				expanded = append(expanded, strings.TrimRight(ln[:splitAt], " "), "", strings.TrimLeft(ln[loc[4]:], " "))
				continue
			}
		}
		expanded = append(expanded, ln)
	}
	out := make([]string, 0, len(expanded)+4)
	for i, ln := range expanded {
		trimmed := strings.TrimSpace(ln)
		if i > 0 && trimmed != "" && !listItemLineRe.MatchString(ln) {
			prev := strings.TrimSpace(out[len(out)-1])
			if prev != "" && listItemLineRe.MatchString(prev) {
				out = append(out, "")
			}
		}
		out = append(out, ln)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

var proseSentenceSplitRe = regexp.MustCompile(`([.!?😊🙏])\s+`)

// splitLongWAProse splits long non-list AI replies (> 300 chars) into 2 natural WhatsApp bubbles
// (3 only when > 520 chars) at paragraph or sentence boundaries so messages feel human and concise.
// Replies that contain bullet or numbered lists are always kept intact as a single bubble.
func splitLongWAProse(text string) []string {
	formatted := formatListSpacing(text)
	if formatted == "" {
		return nil
	}
	lines := strings.Split(formatted, "\n")
	for _, ln := range lines {
		if listItemLineRe.MatchString(ln) {
			return []string{formatted}
		}
	}
	runeLen := len([]rune(formatted))
	if runeLen <= 300 {
		return []string{formatted}
	}

	// 1. Prefer paragraph splits first.
	rawParas := strings.Split(formatted, "\n\n")
	chunks := make([]string, 0, len(rawParas))
	for _, p := range rawParas {
		if t := strings.TrimSpace(p); t != "" {
			chunks = append(chunks, t)
		}
	}
	// 2. If still a single long paragraph, split at sentence boundaries.
	if len(chunks) == 1 {
		marked := proseSentenceSplitRe.ReplaceAllString(chunks[0], "$1\x00")
		parts := strings.Split(marked, "\x00")
		sents := make([]string, 0, len(parts))
		for _, pt := range parts {
			if t := strings.TrimSpace(pt); t != "" {
				sents = append(sents, t)
			}
		}
		if len(sents) < 2 {
			return []string{formatted}
		}
		chunks = sents
	}
	if len(chunks) < 2 {
		return []string{formatted}
	}

	// Pack greedily into at most 2 balanced bubbles (3 only if > 520 runes).
	maxBubbles := 2
	if runeLen > 520 {
		maxBubbles = 3
	}
	target := runeLen / maxBubbles
	if target < 80 {
		target = 80
	}

	bubbles := make([]string, 0, maxBubbles)
	cur := chunks[0]
	for i := 1; i < len(chunks); i++ {
		next := chunks[i]
		if len(bubbles) < maxBubbles-1 && len([]rune(cur)) >= 60 && len([]rune(cur))+1+len([]rune(next)) > target+40 {
			bubbles = append(bubbles, strings.TrimSpace(cur))
			cur = next
		} else {
			cur = cur + " " + next
		}
	}
	cur = strings.TrimSpace(cur)
	if len(bubbles) > 0 && len([]rune(cur)) < 25 {
		bubbles[len(bubbles)-1] = bubbles[len(bubbles)-1] + " " + cur
	} else if cur != "" {
		bubbles = append(bubbles, cur)
	}
	if len(bubbles) == 0 {
		return []string{formatted}
	}
	return bubbles
}

func (s *Server) sendOutboundStageText(ctx context.Context, brandID uuid.UUID, convID uuid.UUID, deviceID, waJID, text, origin string, replyToGWMsgID ...string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	if origin == "" {
		origin = "ai"
	}
	replyGWID := ""
	if len(replyToGWMsgID) > 0 {
		replyGWID = strings.TrimSpace(replyToGWMsgID[0])
	}
	cleanText := formatListSpacing(text)
	if origin == "ai" {
		cleanText = formatClientSafeReply(ctx, s, text, "")
		if cleanText == "" {
			return "", nil
		}
	}
	bubbles := []string{cleanText}
	if origin == "ai" {
		if split := splitLongWAProse(cleanText); len(split) > 0 {
			bubbles = split
		}
	}

	if origin == "ai" && s.pool != nil && convID != uuid.Nil {
		// Pre-send takeover guard: if owner switched conversation to manual (e.g. replied from phone),
		// abort stale AI reply immediately instead of overwriting manual handling.
		var curMode string
		if qerr := s.pool.QueryRow(ctx, `SELECT ai_mode FROM conversations WHERE id = $1`, convID).Scan(&curMode); qerr == nil && curMode == "manual" {
			return "", context.Canceled
		}
	}

	dev := strings.TrimSpace(deviceID)
	live, isLiveGW := s.liveGOWA()
	if isLiveGW {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
	} else if dev == "" {
		dev = s.cfg.GowaDeviceID
	}

	var localQuotedID *uuid.UUID
	if replyGWID != "" && s.pool != nil && convID != uuid.Nil {
		var qid uuid.UUID
		if qerr := s.pool.QueryRow(ctx, `SELECT id FROM messages WHERE conversation_id=$1 AND gateway_message_id=$2 LIMIT 1`, convID, replyGWID).Scan(&qid); qerr == nil {
			localQuotedID = &qid
		}
	}

	var lastGWMsgID string
	for idx, bubble := range bubbles {
		if idx > 0 && isLiveGW {
			time.Sleep(800 * time.Millisecond)
		}
		var gwMsgID string
		if isLiveGW {
			payload := map[string]any{
				"phone":   waJID,
				"message": bubble,
			}
			if idx == 0 && replyGWID != "" {
				payload["reply_message_id"] = replyGWID
			}
			code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, payload)
			if err != nil {
				return lastGWMsgID, err
			}
			if code < 200 || code >= 300 {
				return lastGWMsgID, errString(string(raw))
			}
			var parsed struct {
				Results struct {
					MessageID string `json:"message_id"`
				} `json:"results"`
			}
			_ = json.Unmarshal(raw, &parsed)
			gwMsgID = parsed.Results.MessageID
		} else {
			simReq := gateway.SendTextRequest{To: waJID, Body: bubble}
			if idx == 0 && replyGWID != "" {
				simReq.QuotedMessageID = replyGWID
			}
			resp, err := s.gw.SendText(ctx, simReq)
			if err != nil {
				return lastGWMsgID, err
			}
			gwMsgID = resp.GatewayMessageID
		}
		lastGWMsgID = gwMsgID

		now := time.Now().UTC()
		msgID := uuid.New()
		var gwPtr *string
		if gwMsgID != "" {
			g := gwMsgID
			gwPtr = &g
		}
		var qPtr *uuid.UUID
		if idx == 0 {
			qPtr = localQuotedID
		}
		if convID != uuid.Nil {
			_, _ = s.pool.Exec(ctx, `
				INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, quoted_message_id, delivery_status, sent_at)
				VALUES ($1,$2,$3,$4,'outbound',$5,'text',$6,$7,'sent',$8)
				ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
			`, msgID, convID, dev, gwPtr, origin, bubble, qPtr, now)
			preview := bubble
			if len(preview) > 120 {
				preview = preview[:120] + "…"
			}
			_, _ = s.pool.Exec(ctx, `
				UPDATE conversations SET last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1
			`, convID, now, preview)
			upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
				DeviceID: dev, ChatJID: waJID, MessageID: gwMsgID, SenderName: "Anda",
				IsFromMe: true, Content: bubble, MessageTime: now,
			})
		}
		_ = brandID
		s.hub.BroadcastToRoles(ws.Event{Type: "inbox.message", Payload: map[string]any{
			"conversation_id": convID, "message_id": msgID, "origin": origin, "body": bubble,
		}}, "owner")
	}
	return lastGWMsgID, nil
}

// sendOutboundStageForm sends the exact service order form template directly (never rewritten by LLM!),
// attaching the template's banner image when configured in template_media/.
func (s *Server) sendOutboundStageForm(ctx context.Context, brandID, convID uuid.UUID, deviceID, waJID string, fc ServiceFormConfig, autoSend bool) (string, string, error) {
	if strings.TrimSpace(fc.TemplateCode) != "" && (strings.TrimSpace(fc.FormText) == "" || strings.TrimSpace(fc.MediaStorageKey) == "") {
		rawFC, _ := json.Marshal(fc)
		fc = s.resolveServiceFormConfig(ctx, brandID, uuid.Nil, rawFC)
	}
	caption := "Siap, Kak 😊 Silakan isi form pemesanan berikut ya:\n\n" + strings.TrimSpace(fc.FormText)
	if !autoSend {
		return "", caption, nil
	}
	if strings.TrimSpace(fc.MediaStorageKey) != "" {
		if live, ok := s.liveGOWA(); ok {
			mediaPath := filepath.Join(s.templateMediaDir(), filepath.Base(fc.MediaStorageKey))
			rawBytes, rerr := os.ReadFile(mediaPath)
			if rerr != nil || len(rawBytes) == 0 {
				slog.Warn("template form image missing or unreadable, falling back to text", "template_code", fc.TemplateCode, "path", mediaPath, "err", rerr)
			} else {
				fname := strings.TrimSpace(fc.MediaFilename)
				if fname == "" {
					fname = filepath.Base(fc.MediaStorageKey)
				}
				sendBytes, sendName, sendMIME, cerr := ensureGowaSendableImage(ctx, rawBytes, fname)
				if cerr != nil {
					slog.Warn("template form image conversion failed, falling back to text", "template_code", fc.TemplateCode, "filename", fname, "err", cerr)
				} else {
					var buf bytes.Buffer
					mw := multipart.NewWriter(&buf)
					_ = mw.WriteField("phone", waJID)
					_ = mw.WriteField("caption", caption)
					if part, perr := createMultipartFileWithMIME(mw, "image", sendName, sendMIME); perr == nil {
						if _, werr := part.Write(sendBytes); werr == nil {
							_ = mw.Close()
							dev := s.resolveLiveSendDevice(ctx, live, strings.TrimSpace(deviceID))
							code, raw, err := live.ProxyMultipart(ctx, "/send/image", dev, mw.FormDataContentType(), &buf)
							if err == nil && code >= 200 && code < 300 {
								var parsed struct {
									Results struct {
										MessageID string `json:"message_id"`
									} `json:"results"`
								}
								_ = json.Unmarshal(raw, &parsed)
								gwMsgID := parsed.Results.MessageID
								now := time.Now().UTC()
								msgID := uuid.New()
								var gwPtr *string
								if gwMsgID != "" {
									g := gwMsgID
									gwPtr = &g
								}
								if convID != uuid.Nil {
									_, _ = s.pool.Exec(ctx, `
										INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
										VALUES ($1,$2,$3,$4,'outbound','ai','image',$5,'sent',$6)
										ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
									`, msgID, convID, dev, gwPtr, caption, now)
									preview := caption
									if len([]rune(preview)) > 120 {
										preview = string([]rune(preview)[:120]) + "…"
									}
									_, _ = s.pool.Exec(ctx, `
										UPDATE conversations SET last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1
									`, convID, now, preview)
									upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
										DeviceID: dev, ChatJID: waJID, MessageID: gwMsgID, SenderName: "Anda",
										IsFromMe: true, Content: caption, MediaType: "image", Filename: sendName, MessageTime: now,
									})
								}
								s.hub.BroadcastToRoles(ws.Event{Type: "inbox.message", Payload: map[string]any{
									"conversation_id": convID, "message_id": msgID, "origin": "ai", "body": caption,
								}}, "owner")
								return gwMsgID, caption, nil
							}
							slog.Warn("template form image send failed, falling back to text", "template_code", fc.TemplateCode, "code", code, "err", err)
						}
					}
				}
			}
		}
	}
	gwID, err := s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, caption, "ai")
	return gwID, caption, err
}

// emitDPQRISWithCaptionOnce atomically locks the order, ensures an invoice for dpAmt exists,
// sends ONE single Dynamic QRIS image bubble with the provided caption, and stamps dp_qris_sent_at.
// When forceResend is false, returns alreadySent=true without emitting a duplicate QRIS if dp_qris_sent_at is already set.
func (s *Server) emitDPQRISWithCaptionOnce(
	ctx context.Context,
	brandID, convID, orderID uuid.UUID,
	orderCode, deviceID, waJID string,
	dpAmt int64,
	isFull bool,
	caption string,
	forceResend bool,
) (msgID string, invCode string, alreadySent bool, err error) {
	if s.pool == nil || orderID == uuid.Nil || dpAmt <= 0 {
		return "", "", false, fmt.Errorf("data order/nominal QRIS tidak valid")
	}
	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return "", "", false, terr
	}
	var lockedStage string
	var lockedQRISSentAt *time.Time
	var lockedNet int64
	if qerr := tx.QueryRow(ctx, `
		SELECT COALESCE(agent_stage,''), dp_qris_sent_at, COALESCE(net_amount, 0)
		FROM orders WHERE id = $1 FOR UPDATE
	`, orderID).Scan(&lockedStage, &lockedQRISSentAt, &lockedNet); qerr != nil {
		_ = tx.Rollback(ctx)
		return "", "", false, qerr
	}
	if lockedQRISSentAt != nil && !forceResend {
		_ = tx.Rollback(ctx)
		return "", "", true, nil
	}
	if isFull || (lockedNet > 0 && dpAmt >= lockedNet) {
		isFull = true
	}
	invType := "dp"
	invPrefix := "INV-DP"
	if isFull {
		invType = "full"
		invPrefix = "INV-FULL"
	}
	_, _ = tx.Exec(ctx, `
		UPDATE invoices SET status = 'cancelled', updated_at = NOW()
		WHERE order_id = $1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
		  AND (amount <> $2 OR invoice_type <> $3)
	`, orderID, dpAmt, invType)
	var invID uuid.UUID
	if ierr := tx.QueryRow(ctx, `
		SELECT id, invoice_code FROM invoices
		WHERE order_id = $1 AND invoice_type = $2 AND amount = $3 AND status IN ('created','pending')
		ORDER BY created_at DESC LIMIT 1
	`, orderID, invType, dpAmt).Scan(&invID, &invCode); ierr != nil {
		invID = uuid.New()
		invCode = fmt.Sprintf("%s-%s", invPrefix, strings.ToUpper(invID.String()[:6]))
		payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
		exp := time.Now().UTC().Add(24 * time.Hour)
		if _, perr := tx.Exec(ctx, `
			INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
			VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending','qris_manual_acc',$7,$8)
		`, invID, brandID, orderID, invCode, invType, dpAmt, payURL, exp); perr != nil {
			_ = tx.Rollback(ctx)
			return "", "", false, perr
		}
	}
	now := time.Now().UTC()
	prevStage := lockedStage
	if prevStage == "" {
		prevStage = StageMenungguSetujuDP
	}
	_, _ = tx.Exec(ctx, `
		UPDATE orders
		SET agent_stage = $2,
		    status = CASE WHEN status = 'draft' THEN 'awaiting_initial_payment' ELSE status END,
		    dp_amount = $3,
		    dp_offered_amount = $3,
		    dp_offered_at = COALESCE(dp_offered_at, $4),
		    dp_qris_sent_at = $4,
		    last_question_type = 'await_payment',
		    updated_at = $4
		WHERE id = $1
	`, orderID, StageMenungguBayarDP, dpAmt, now)
	if cerr := tx.Commit(ctx); cerr != nil {
		return "", "", false, cerr
	}
	finalCaption := strings.TrimSpace(caption)
	if finalCaption == "" {
		if isFull {
			finalCaption = fmt.Sprintf("Ini QRIS untuk pembayaran lunas %s ya Kak. Kalau sudah bayar, kabari kami ya.", formatRupiahID(dpAmt))
		} else {
			finalCaption = fmt.Sprintf("Ini QRIS untuk DP %s, Kak. Kalau sudah bayar, kabari kami, ya.", formatRupiahID(dpAmt))
		}
	}
	qrisMsgID, qerr := s.sendOutboundStageQRISWithCaption(ctx, convID, deviceID, waJID, orderID, orderCode, invCode, brandID, dpAmt, finalCaption)
	if qerr != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, dp_qris_sent_at=$3 WHERE id=$1`, orderID, prevStage, lockedQRISSentAt)
		return "", "", false, qerr
	}
	_, _ = s.pool.Exec(ctx, `UPDATE orders SET dp_qris_message_id=$2, updated_at=NOW() WHERE id=$1`, orderID, qrisMsgID)
	return qrisMsgID, invCode, false, nil
}

func (s *Server) sendOutboundStageQRIS(ctx context.Context, convID uuid.UUID, deviceID, waJID string, orderID uuid.UUID, orderCode, invCode string, brandID uuid.UUID, amount int64) (string, error) {
	caption := fmt.Sprintf("Ini QRIS untuk DP %s, Kak. Kalau sudah bayar, kabari kami, ya.", formatRupiahID(amount))
	if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(invCode)), "INV-FULL-") {
		caption = fmt.Sprintf("Ini QRIS untuk pembayaran lunas %s ya Kak. Kalau sudah bayar, kabari kami ya.", formatRupiahID(amount))
	}
	return s.sendOutboundStageQRISWithCaption(ctx, convID, deviceID, waJID, orderID, orderCode, invCode, brandID, amount, caption)
}

func (s *Server) sendOutboundStageQRISWithCaption(ctx context.Context, convID uuid.UUID, deviceID, waJID string, orderID uuid.UUID, orderCode, invCode string, brandID uuid.UUID, amount int64, caption string) (string, error) {
	label := fmt.Sprintf("%s • %s", invCode, orderCode)
	pngBytes, _, _, err := s.generateDynamicQRISCard(ctx, amount, label, brandID)
	if err != nil {
		return "", err
	}
	filename := fmt.Sprintf("QRIS-%s.png", invCode)
	dev := strings.TrimSpace(deviceID)
	var gwMsgID string

	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("phone", waJID)
		_ = mw.WriteField("caption", caption)
		part, perr := createMultipartFileWithMIME(mw, "image", filename, "image/png")
		if perr != nil {
			return "", perr
		}
		if _, perr := part.Write(pngBytes); perr != nil {
			return "", perr
		}
		_ = mw.Close()
		code, raw, gwErr := live.ProxyMultipart(ctx, "/send/image", dev, mw.FormDataContentType(), &buf)
		if gwErr != nil {
			return "", gwErr
		}
		if code < 200 || code >= 300 {
			return "", fmt.Errorf("GOWA HTTP %d: %s", code, string(raw))
		}
		var parsed struct {
			Results struct {
				MessageID string `json:"message_id"`
			} `json:"results"`
		}
		_ = json.Unmarshal(raw, &parsed)
		gwMsgID = parsed.Results.MessageID
	} else {
		if dev == "" {
			dev = s.cfg.GowaDeviceID
		}
		tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("ping-s1-%s-%d.png", invCode, time.Now().UnixNano()))
		if werr := os.WriteFile(tmpPath, pngBytes, 0o600); werr != nil {
			return "", werr
		}
		defer os.Remove(tmpPath)
		resp, gwErr := s.gw.SendFile(ctx, gateway.SendFileRequest{
			To: waJID, FilePath: tmpPath, Filename: filename, Caption: caption, SendAs: "media",
		})
		if gwErr != nil {
			return "", gwErr
		}
		gwMsgID = resp.GatewayMessageID
	}

	now := time.Now().UTC()
	var gwPtr *string
	if gwMsgID != "" {
		g := gwMsgID
		gwPtr = &g
	}
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO messages (id, conversation_id, gateway_account, gateway_message_id, direction, origin, content_type, body, delivery_status, sent_at)
		VALUES ($1,$2,$3,$4,'outbound','ai','image',$5,'sent',$6)
		ON CONFLICT (gateway_account, gateway_message_id) WHERE gateway_message_id IS NOT NULL DO NOTHING
	`, uuid.New(), convID, dev, gwPtr, caption, now)
	_, _ = s.pool.Exec(ctx, `
		UPDATE conversations SET last_message_at=$2, last_message_preview=$3, chat_version=chat_version+1, updated_at=NOW() WHERE id=$1
	`, convID, now, caption)
	upsertChatLastMessage(ctx, s.pool, chatLastMsgRow{
		DeviceID: dev, ChatJID: waJID, MessageID: gwMsgID, SenderName: "Anda",
		IsFromMe: true, MediaType: "image", Filename: filename, Content: caption, MessageTime: now,
	})
	_ = orderID
	s.hub.BroadcastToRoles(ws.Event{Type: "gowa.event", Payload: map[string]any{
		"event": "message", "device_id": dev, "chat_jid": waJID, "message_id": gwMsgID, "origin": "ai",
	}}, "owner")
	return gwMsgID, nil
}

// hasRecentDocumentForConv checks whether the current turn or the last 30 minutes in this conversation
// includes a non-payment document attachment (used for 1-shot QRIS on upfront CEK-* services).
func (s *Server) hasRecentDocumentForConv(ctx context.Context, brandID, convID uuid.UUID, att *stageInboundAttachment) bool {
	if att != nil && att.PaymentProof == nil {
		if len(att.AIContexts) > 0 {
			for _, ac := range att.AIContexts {
				if ac.Role != "payment_proof" && (ac.DetectedKind == "docx" || ac.DetectedKind == "pdf" || ac.DetectedKind == "text") {
					return true
				}
			}
		} else if strings.TrimSpace(att.Filename) != "" {
			return true
		}
	}
	if s.pool == nil || convID == uuid.Nil {
		return false
	}
	var exists bool
	resetAt := s.loadConversationMemoryResetAt(ctx, convID)
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM chat_attachments
			WHERE brand_id = $1 AND conversation_id = $2
			  AND (media_type = 'document' OR detected_kind IN ('docx','pdf','text'))
			  AND COALESCE(inferred_role, '') <> 'payment_proof'
			  AND received_at >= NOW() - interval '30 minutes'
			  AND ($3::timestamptz IS NULL OR received_at >= $3)
		)
	`, brandID, convID, resetAt).Scan(&exists)
	return exists
}

func isStaleUnpaidSwitchIntent(msg string) bool {
	if isExplicitServiceSwitch(msg) {
		return true
	}
	low := normalizeTypoText(strings.TrimSpace(msg))
	for _, kw := range []string{"yang baru", "yg baru", "order baru", "gak jadi", "ga jadi", "nggak jadi", "tidak jadi", "cek plagiat", "cek turnitin", "cek tuerntin", "cek ithenticate", "cek ai", "deteksi ai", "gptzero", "parafrase", "parafase", "paket cek"} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// issueUpfrontFullCheckQRIS atomically cancels stale unpaid invoices, syncs service_id & title when provided,
// issues an INV-FULL-* invoice, updates order stage to MENUNGGU_BAYAR_DP, and emits the real Dynamic QRIS image in one shot.
func (s *Server) issueUpfrontFullCheckQRIS(
	ctx context.Context,
	brandID, convID, orderID uuid.UUID,
	orderCode, svcName, deviceID, waJID string,
	amount int64,
	svcID ...*uuid.UUID,
) (res stageTurnResult, err error) {
	return s.issueUpfrontFullCheckQRISWithDoc(ctx, brandID, convID, orderID, orderCode, svcName, deviceID, waJID, amount, true, svcID...)
}

func (s *Server) issueUpfrontFullCheckQRISWithDoc(
	ctx context.Context,
	brandID, convID, orderID uuid.UUID,
	orderCode, svcName, deviceID, waJID string,
	amount int64,
	hasDoc bool,
	svcID ...*uuid.UUID,
) (res stageTurnResult, err error) {
	var resolvedSvcID *uuid.UUID
	if len(svcID) > 0 && svcID[0] != nil && *svcID[0] != uuid.Nil {
		sid := *svcID[0]
		resolvedSvcID = &sid
	}
	tx, terr := s.pool.Begin(ctx)
	if terr != nil {
		return res, terr
	}
	_, _ = tx.Exec(ctx, `
		UPDATE invoices SET status = 'cancelled', updated_at = NOW()
		WHERE order_id = $1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
	`, orderID)
	invID := uuid.New()
	invCode := fmt.Sprintf("INV-FULL-%s", strings.ToUpper(invID.String()[:6]))
	payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
	exp := time.Now().UTC().Add(24 * time.Hour)
	if _, perr := tx.Exec(ctx, `
		INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
		VALUES ($1,$2,$3,$4,'full',$5,'IDR','pending','qris_manual_acc',$6,$7)
	`, invID, brandID, orderID, invCode, amount, payURL, exp); perr != nil {
		_ = tx.Rollback(ctx)
		return res, perr
	}
	now := time.Now().UTC()
	_, _ = tx.Exec(ctx, `
		UPDATE orders
		SET service_id = COALESCE($5, service_id),
		    title = CASE WHEN $6 <> '' THEN $6 ELSE title END,
		    total_amount = $2, net_amount = $2, remaining_amount = $2,
		    dp_percent = 100, dp_amount = $2, dp_offered_amount = $2,
		    dp_offered_at = $3, dp_qris_sent_at = $3, agent_stage = $4,
		    last_question_type = 'await_payment', updated_at = NOW()
		WHERE id = $1
	`, orderID, amount, now, StageMenungguBayarDP, resolvedSvcID, strings.TrimSpace(svcName))
	if cerr := tx.Commit(ctx); cerr != nil {
		return res, cerr
	}
	caption := fmt.Sprintf("Siap Kak, ini QRIS untuk %s sebesar %s ya 😊 Silakan payment di sini, dan langsung kirim filenya juga ya Kak.", svcName, formatRupiahID(amount))
	if hasDoc {
		caption = fmt.Sprintf("Siap Kak, file-nya sudah kami terima untuk %s ya 😊 Untuk pembayarannya di awal ya Kak (%s), silakan payment di sini. Kalau sudah bayar kabari kami ya.", svcName, formatRupiahID(amount))
	}
	qrisMsgID, qerr := s.sendOutboundStageQRISWithCaption(ctx, convID, deviceID, waJID, orderID, orderCode, invCode, brandID, amount, caption)
	if qerr != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, dp_qris_sent_at=NULL WHERE id=$1`, orderID, StageMenungguSetujuDP)
		return res, qerr
	}
	_, _ = s.pool.Exec(ctx, `UPDATE orders SET dp_qris_message_id=$2 WHERE id=$1`, orderID, qrisMsgID)
	res.Handled = true
	res.OrderID = orderID
	res.OrderCode = orderCode
	res.Stage = StageMenungguBayarDP
	res.QRISSent = true
	res.QRISAmount = amount
	res.QRISMsgID = qrisMsgID
	res.ReplyText = caption
	res.Intent = "stage1_upfront_qris_sent"
	return res, nil
}

type ownerPaymentAlertParams struct {
	BrandID    uuid.UUID
	OrderID    uuid.UUID
	ConvID     uuid.UUID
	InvID      uuid.UUID
	OrderCode  string
	InvCode    string
	DeviceID   string
	Amount     int64
	PaymentRef string
	Proof      *paymentProofAlertPayload
}

func formatOwnerPaymentVerificationMessage(
	brandName, orderCode, payLabel, invCode, clientLabel string,
	expectedAmt int64,
	paymentRef string,
	proof *paymentProofAlertPayload,
) string {
	var b strings.Builder
	b.WriteString("💳 *VERIFIKASI PEMBAYARAN*\n\n")
	b.WriteString(fmt.Sprintf("• Brand: %s\n", strings.TrimSpace(brandName)))
	b.WriteString(fmt.Sprintf("• Pesanan: %s\n", strings.TrimSpace(orderCode)))
	b.WriteString(fmt.Sprintf("• Jenis: %s\n", strings.TrimSpace(payLabel)))
	b.WriteString(fmt.Sprintf("• Invoice: %s\n", strings.TrimSpace(invCode)))
	if strings.TrimSpace(clientLabel) != "" {
		b.WriteString(fmt.Sprintf("• Klien: %s\n", strings.TrimSpace(clientLabel)))
	}
	b.WriteString(fmt.Sprintf("• Tagihan: %s\n", formatRupiahID(expectedAmt)))

	b.WriteString("\n🔍 *Hasil Analisis Bukti Transfer*\n")
	if proof != nil && proof.Analysis != nil && proof.Analysis.Analyzed {
		a := proof.Analysis
		statusLabel := "⚠️ Tidak terbaca"
		switch strings.ToLower(strings.TrimSpace(a.Status)) {
		case "berhasil":
			statusLabel = "✅ Berhasil"
		case "pending":
			statusLabel = "⏳ Pending"
		case "gagal":
			statusLabel = "❌ Gagal"
		}
		b.WriteString(fmt.Sprintf("• Status: %s\n", statusLabel))

		if a.Amount > 0 {
			cmp := ""
			switch {
			case a.Amount == expectedAmt:
				cmp = " (✅ COCOK dengan tagihan)"
			case a.Amount > expectedAmt:
				cmp = fmt.Sprintf(" (⚠️ SELISIH LEBIH %s dari tagihan)", formatRupiahID(a.Amount-expectedAmt))
			default:
				cmp = fmt.Sprintf(" (⚠️ SELISIH KURANG %s dari tagihan)", formatRupiahID(expectedAmt-a.Amount))
			}
			b.WriteString(fmt.Sprintf("• Nominal: %s%s\n", formatRupiahID(a.Amount), cmp))
		} else {
			b.WriteString("• Nominal: Tidak terbaca (⚠️ cek manual di gambar)\n")
		}
		if strings.TrimSpace(a.Channel) != "" {
			b.WriteString(fmt.Sprintf("• Kanal: %s\n", strings.TrimSpace(a.Channel)))
		}
		if strings.TrimSpace(a.SenderName) != "" {
			b.WriteString(fmt.Sprintf("• Pengirim: %s\n", strings.TrimSpace(a.SenderName)))
		}
		if strings.TrimSpace(a.Timestamp) != "" {
			b.WriteString(fmt.Sprintf("• Waktu: %s\n", strings.TrimSpace(a.Timestamp)))
		}
		if strings.TrimSpace(a.ReferenceID) != "" {
			b.WriteString(fmt.Sprintf("• Ref: %s\n", strings.TrimSpace(a.ReferenceID)))
		}
		if strings.TrimSpace(a.Notes) != "" {
			b.WriteString(fmt.Sprintf("• Catatan: %s\n", strings.TrimSpace(a.Notes)))
		}
		if !a.IsPaymentProof {
			b.WriteString("⚠️ *Perhatian:* Gambar terdeteksi bukan bukti transfer standar — mohon cek manual.\n")
		}
	} else if proof != nil && len(proof.ImageBytes) > 0 {
		fb := "Analisis otomatis belum tersedia."
		if proof.Analysis != nil && strings.TrimSpace(proof.Analysis.FallbackNote) != "" {
			fb = strings.TrimSpace(proof.Analysis.FallbackNote)
		}
		b.WriteString(fmt.Sprintf("• ⚠️ %s\n", fb))
		if strings.TrimSpace(paymentRef) != "" {
			b.WriteString(fmt.Sprintf("• File: %s\n", strings.TrimSpace(paymentRef)))
		}
	} else {
		b.WriteString("• Klien mengabarkan sudah bayar tanpa melampirkan screenshot bukti.\n")
		if strings.TrimSpace(paymentRef) != "" {
			b.WriteString(fmt.Sprintf("• Ref: %s\n", strings.TrimSpace(paymentRef)))
		}
	}

	b.WriteString("\n👉 *Reply pesan ini dengan:*\n")
	b.WriteString("ACC — jika dana sudah masuk & sesuai")
	return b.String()
}

func (s *Server) sendOwnerPaymentVerificationAlert(ctx context.Context, p ownerPaymentAlertParams) (string, string, error) {
	brandName, _ := s.loadBrandNameAndColor(ctx, p.BrandID)
	var invType string
	_ = s.pool.QueryRow(ctx, `SELECT COALESCE(invoice_type, 'dp') FROM invoices WHERE id = $1`, p.InvID).Scan(&invType)
	payLabel := "DP"
	if invType == "settlement" || invType == "addon" || strings.HasPrefix(strings.ToUpper(p.InvCode), "INV-SET") || strings.HasPrefix(strings.ToUpper(p.InvCode), "INV-REV") {
		payLabel = "Pelunasan"
	} else if invType == "full" || strings.HasPrefix(strings.ToUpper(p.InvCode), "INV-FULL-") {
		payLabel = "Pembayaran Lunas (Awal)"
	}

	clientLabel := ""
	var cName, cPhone string
	if s.pool.QueryRow(ctx, `
		SELECT COALESCE(c.name, ''), COALESCE(c.phone, '')
		FROM orders o JOIN customers c ON c.id = o.customer_id
		WHERE o.id = $1
	`, p.OrderID).Scan(&cName, &cPhone) == nil {
		clientLabel = strings.TrimSpace(cName)
		cPhone = strings.TrimSpace(cPhone)
		if cPhone != "" && cPhone != clientLabel {
			if clientLabel != "" {
				clientLabel += " (" + cPhone + ")"
			} else {
				clientLabel = cPhone
			}
		}
	}

	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		errMsg := "Nomor WhatsApp Owner belum diatur di Pengaturan Global."
		s.notifyOwnersEscalation(ctx, p.BrandID, "Verifikasi "+payLabel+" Tertunda • "+brandName,
			fmt.Sprintf("%s • Pesanan %s • %s %s. %s", brandName, p.OrderCode, payLabel, formatRupiahID(p.Amount), errMsg), p.OrderID.String())
		return "", "", fmt.Errorf("%s", errMsg)
	}

	ownerMsg := formatOwnerPaymentVerificationMessage(brandName, p.OrderCode, payLabel, p.InvCode, clientLabel, p.Amount, p.PaymentRef, p.Proof)
	ownerJID := ownerPhone + "@s.whatsapp.net"
	dev := strings.TrimSpace(p.DeviceID)
	if dev == "" {
		if devs := s.listDeviceIDsForBrand(ctx, p.BrandID); len(devs) > 0 {
			dev = devs[0]
		}
	}

	hasImage := p.Proof != nil && len(p.Proof.ImageBytes) > 0
	filename := "bukti-bayar.jpg"
	mimeType := "image/jpeg"
	if hasImage {
		if fn := strings.TrimSpace(p.Proof.Filename); fn != "" {
			filename = fn
		}
		if mt := strings.TrimSpace(p.Proof.MimeType); strings.HasPrefix(strings.ToLower(mt), "image/") {
			mimeType = mt
		}
	}

	var gwMsgID string
	var sendErr error
	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
		if hasImage {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("phone", ownerJID)
			_ = mw.WriteField("caption", ownerMsg)
			if part, perr := createMultipartFileWithMIME(mw, "image", filename, mimeType); perr == nil {
				_, _ = part.Write(p.Proof.ImageBytes)
				_ = mw.Close()
				code, raw, err := live.ProxyMultipart(ctx, "/send/image", dev, mw.FormDataContentType(), &buf)
				if err == nil && code >= 200 && code < 300 {
					var parsed struct {
						Results struct {
							MessageID string `json:"message_id"`
						} `json:"results"`
					}
					_ = json.Unmarshal(raw, &parsed)
					gwMsgID = parsed.Results.MessageID
				} else {
					slog.Warn("owner proof image send failed, falling back to text", "code", code, "err", err)
				}
			}
		}
		if gwMsgID == "" {
			code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, map[string]any{
				"phone":   ownerJID,
				"message": ownerMsg,
			})
			if err != nil {
				sendErr = err
			} else if code < 200 || code >= 300 {
				sendErr = errString(string(raw))
			} else {
				var parsed struct {
					Results struct {
						MessageID string `json:"message_id"`
					} `json:"results"`
				}
				_ = json.Unmarshal(raw, &parsed)
				gwMsgID = parsed.Results.MessageID
			}
		}
	} else {
		if dev == "" {
			dev = s.cfg.GowaDeviceID
		}
		if hasImage {
			tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("ping-proof-%s-%d-%s", p.InvCode, time.Now().UnixNano(), filepath.Base(filename)))
			if werr := os.WriteFile(tmpPath, p.Proof.ImageBytes, 0o600); werr == nil {
				defer os.Remove(tmpPath)
				resp, err := s.gw.SendFile(ctx, gateway.SendFileRequest{
					To: ownerJID, FilePath: tmpPath, Filename: filename, Caption: ownerMsg, SendAs: "media",
				})
				if err == nil {
					gwMsgID = resp.GatewayMessageID
				} else {
					slog.Warn("sim owner proof image send failed, falling back to text", "err", err)
				}
			}
		}
		if gwMsgID == "" {
			resp, err := s.gw.SendText(ctx, gateway.SendTextRequest{To: ownerJID, Body: ownerMsg})
			if err != nil {
				sendErr = err
			} else {
				gwMsgID = resp.GatewayMessageID
			}
		}
	}

	if sendErr != nil {
		s.notifyOwnersEscalation(ctx, p.BrandID, "Gagal Kirim Notifikasi Verifikasi "+payLabel+" • "+brandName,
			fmt.Sprintf("Pesanan %s • %s %s: %s", p.OrderCode, payLabel, formatRupiahID(p.Amount), sendErr.Error()), p.OrderID.String())
		return dev, "", sendErr
	}
	_ = p.ConvID
	s.notifyOwnersEscalation(ctx, p.BrandID, "Menunggu Verifikasi "+payLabel+" • "+brandName,
		fmt.Sprintf("Pesanan %s • %s %s. Balas langsung pesan WA dengan ACC.", p.OrderCode, payLabel, formatRupiahID(p.Amount)), p.OrderID.String())
	return dev, gwMsgID, nil
}

func (s *Server) sendOwnerDPVerificationAlert(ctx context.Context, brandID, orderID, convID, invID uuid.UUID, orderCode, invCode, deviceID string, amount int64, paymentRef string) (string, string, error) {
	return s.sendOwnerPaymentVerificationAlert(ctx, ownerPaymentAlertParams{
		BrandID: brandID, OrderID: orderID, ConvID: convID, InvID: invID,
		OrderCode: orderCode, InvCode: invCode, DeviceID: deviceID,
		Amount: amount, PaymentRef: paymentRef,
	})
}

// sendOwnerUnmatchedPaymentProofAlert forwards a payment-proof screenshot + Vision summary
// directly to Owner WA when NO matching active draft/service can be determined confidently,
// avoiding bogus draft creation and keeping the client chat 100% silent.
func (s *Server) sendOwnerUnmatchedPaymentProofAlert(ctx context.Context, brandID, convID uuid.UUID, deviceID, custName, clientWAJID string, proof *paymentProofAlertPayload) (string, string, error) {
	brandName, _ := s.loadBrandNameAndColor(ctx, brandID)
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		return deviceID, "", errString("Nomor WA Owner belum diatur")
	}
	ownerJID := ownerPhone + "@s.whatsapp.net"
	clientPhone := strings.Split(strings.TrimSpace(clientWAJID), "@")[0]
	clientLabel := strings.TrimSpace(custName)
	if clientPhone != "" && clientPhone != clientLabel {
		if clientLabel != "" {
			clientLabel += " (" + clientPhone + ")"
		} else {
			clientLabel = clientPhone
		}
	}
	if clientLabel == "" {
		clientLabel = "Klien"
	}

	var sb strings.Builder
	sb.WriteString("💳 *Bukti Pembayaran Masuk (Belum Ada Order Cocok)*\n\n")
	if brandName != "" {
		sb.WriteString("• *Brand:* " + brandName + "\n")
	}
	sb.WriteString("• *Klien:* " + clientLabel + "\n")
	if proof != nil && proof.Analysis != nil && proof.Analysis.Analyzed {
		a := proof.Analysis
		if a.Amount > 0 {
			sb.WriteString("• *Nominal Terbaca:* " + formatRupiahID(a.Amount) + "\n")
		}
		if strings.TrimSpace(a.Status) != "" {
			sb.WriteString("• *Status:* " + strings.TrimSpace(a.Status) + "\n")
		}
		if strings.TrimSpace(a.Channel) != "" {
			sb.WriteString("• *Kanal:* " + strings.TrimSpace(a.Channel) + "\n")
		}
		if strings.TrimSpace(a.ReferenceID) != "" {
			sb.WriteString("• *Ref:* " + strings.TrimSpace(a.ReferenceID) + "\n")
		}
	}
	sb.WriteString("\n⚠️ Belum ditemukan order/draft aktif yang cocok di sistem. Mohon cek manual di chat klien — sistem tidak membuat draft otomatis dan tidak mengirim balasan apa pun ke klien.")
	ownerMsg := sb.String()

	hasImage := proof != nil && len(proof.ImageBytes) > 0
	filename := "bukti_pembayaran.jpg"
	mimeType := "image/jpeg"
	if hasImage {
		if fn := strings.TrimSpace(proof.Filename); fn != "" {
			filename = fn
		}
		if mt := strings.TrimSpace(proof.MimeType); strings.HasPrefix(strings.ToLower(mt), "image/") {
			mimeType = mt
		}
	}

	dev := strings.TrimSpace(deviceID)
	var gwMsgID string
	var sendErr error
	if live, ok := s.liveGOWA(); ok {
		dev = s.resolveLiveSendDevice(ctx, live, dev)
		if hasImage {
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("phone", ownerJID)
			_ = mw.WriteField("caption", ownerMsg)
			if part, perr := createMultipartFileWithMIME(mw, "image", filename, mimeType); perr == nil {
				_, _ = part.Write(proof.ImageBytes)
				_ = mw.Close()
				code, raw, err := live.ProxyMultipart(ctx, "/send/image", dev, mw.FormDataContentType(), &buf)
				if err == nil && code >= 200 && code < 300 {
					var parsed struct {
						Results struct {
							MessageID string `json:"message_id"`
						} `json:"results"`
					}
					_ = json.Unmarshal(raw, &parsed)
					gwMsgID = parsed.Results.MessageID
				}
			}
		}
		if gwMsgID == "" {
			code, raw, err := live.ProxyJSON(ctx, http.MethodPost, "/send/message", dev, map[string]any{
				"phone":   ownerJID,
				"message": ownerMsg,
			})
			if err != nil {
				sendErr = err
			} else if code < 200 || code >= 300 {
				sendErr = errString(string(raw))
			} else {
				var parsed struct {
					Results struct {
						MessageID string `json:"message_id"`
					} `json:"results"`
				}
				_ = json.Unmarshal(raw, &parsed)
				gwMsgID = parsed.Results.MessageID
			}
		}
	} else {
		if dev == "" {
			dev = s.cfg.GowaDeviceID
		}
		if hasImage {
			tmpPath := filepath.Join(os.TempDir(), fmt.Sprintf("ping-unmatched-proof-%d-%s", time.Now().UnixNano(), filepath.Base(filename)))
			if werr := os.WriteFile(tmpPath, proof.ImageBytes, 0o600); werr == nil {
				defer os.Remove(tmpPath)
				if resp, err := s.gw.SendFile(ctx, gateway.SendFileRequest{
					To: ownerJID, FilePath: tmpPath, Filename: filename, Caption: ownerMsg, SendAs: "media",
				}); err == nil {
					gwMsgID = resp.GatewayMessageID
				}
			}
		}
		if gwMsgID == "" {
			resp, err := s.gw.SendText(ctx, gateway.SendTextRequest{To: ownerJID, Body: ownerMsg})
			if err != nil {
				sendErr = err
			} else {
				gwMsgID = resp.GatewayMessageID
			}
		}
	}

	s.notifyOwnersEscalation(ctx, brandID, "Bukti Pembayaran Tanpa Order Cocok • "+brandName,
		fmt.Sprintf("Klien %s mengirim bukti pembayaran tanpa order/draft aktif yang cocok. Mohon cek manual.", clientLabel), convID.String())
	if sendErr != nil {
		return dev, "", sendErr
	}
	return dev, gwMsgID, nil
}

var (
	explicitQtyDigitRe = regexp.MustCompile(`(?i)\b(\d{1,2})\s*(?:file|dokumen|doc|pdf|lagi|kali|order|orderan|buah|pcs)\b`)
	explicitQtyCmdRe   = regexp.MustCompile(`(?i)\b(?:pesan|order|cek|kirim)\s+(\d{1,2})\b`)
	explicitQtyWordRe  = regexp.MustCompile(`(?i)\b(dua|tiga|empat|lima)\s*(?:file|dokumen|doc|pdf|lagi|kali|order|orderan)\b`)
)

func parseExplicitFileQuantity(msg string) int {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return 0
	}
	if m := explicitQtyDigitRe.FindStringSubmatch(low); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 2 && n <= 10 {
			return n
		}
	}
	if m := explicitQtyCmdRe.FindStringSubmatch(low); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 2 && n <= 10 {
			return n
		}
	}
	if m := explicitQtyWordRe.FindStringSubmatch(low); len(m) == 2 {
		switch m[1] {
		case "dua":
			return 2
		case "tiga":
			return 3
		case "empat":
			return 4
		case "lima":
			return 5
		}
	}
	return 0
}

func isAdditionalFileOrReorderCue(msg string) bool {
	low := normalizeTypoText(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	for _, kw := range []string{
		"mau yg ini juga", "mau yang ini juga", "yang ini juga", "yg ini juga",
		"sama ini", "sekalian ini", "sekalian cek", "tambah satu", "tambah 1",
		"satu lagi", "1 lagi", "cek ini juga", "cek lagi", "order lagi",
		"pesan lagi", "reorder", "re-order", "2 file", "dua file", "2 lagi",
		"dua lagi", "sekali langsung dua", "langsung dua", "langsung 2",
	} {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

func (s *Server) loadRecentClosedCheckService(ctx context.Context, brandID, custID uuid.UUID) (svcID uuid.UUID, svcCode, svcName string, basePrice int64, closedAt time.Time, ok bool) {
	if s.pool == nil || brandID == uuid.Nil || custID == uuid.Nil {
		return uuid.Nil, "", "", 0, time.Time{}, false
	}
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, COALESCE(s.code, ''), COALESCE(s.name, ''), s.base_price, o.updated_at
		FROM orders o
		JOIN services s ON s.id = o.service_id
		WHERE o.brand_id = $1 AND o.customer_id = $2
		  AND o.status = 'closed'
		  AND s.is_active = TRUE
		  AND s.base_price > 0
		  AND o.updated_at >= NOW() - interval '24 hours'
		ORDER BY o.updated_at DESC
		LIMIT 1
	`, brandID, custID).Scan(&svcID, &svcCode, &svcName, &basePrice, &closedAt)
	if err != nil {
		return uuid.Nil, "", "", 0, time.Time{}, false
	}
	return svcID, svcCode, svcName, basePrice, closedAt, true
}

func (s *Server) countUnlinkedDocsSince(ctx context.Context, brandID, convID uuid.UUID, since time.Time, att *stageInboundAttachment) int {
	seen := make(map[uuid.UUID]bool)
	curBatchDocs := 0
	if att != nil {
		for _, ba := range att.BatchAttachments {
			if ba.InferredRole == "payment_proof" {
				continue
			}
			if ba.MediaType == "document" || ba.DetectedKind == "pdf" || ba.DetectedKind == "docx" || ba.DetectedKind == "text" {
				if ba.ID != uuid.Nil {
					seen[ba.ID] = true
				} else {
					curBatchDocs++
				}
			}
		}
	}
	if s.pool != nil && convID != uuid.Nil {
		rows, err := s.pool.Query(ctx, `
			SELECT id FROM chat_attachments
			WHERE brand_id = $1 AND conversation_id = $2
			  AND linked_order_id IS NULL
			  AND (media_type = 'document' OR detected_kind IN ('pdf','docx','text'))
			  AND COALESCE(inferred_role, '') <> 'payment_proof'
			  AND received_at > $3
		`, brandID, convID, since)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id uuid.UUID
				if rows.Scan(&id) == nil && id != uuid.Nil {
					seen[id] = true
				}
			}
		}
	}
	return len(seen) + curBatchDocs
}

// tryHandleClientSettlementPaymentReport catches payment reports ("sudah tf", "done ya kak", etc.)
// when a client has an active order with a pending settlement/addon invoice, creates a
// dp_verification_requests row, and alerts the owner on WA so Reply ACC can verify & auto-deliver locked files.
func (s *Server) tryHandleClientSettlementPaymentReport(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, custName, text string,
	autoSend bool,
	proofOpt ...*paymentProofAlertPayload,
) (stageTurnResult, bool) {
	var res stageTurnResult
	if s.pool == nil || brandID == uuid.Nil || convID == uuid.Nil {
		return res, false
	}
	var proof *paymentProofAlertPayload
	if len(proofOpt) > 0 {
		proof = proofOpt[0]
	}
	hasAtt := proof != nil && len(proof.ImageBytes) > 0
	trimmed := strings.TrimSpace(text)
	if !hasValidPaymentProofPayload(proof) && !isPaymentReportMessage(trimmed, hasAtt) {
		return res, false
	}
	var orderID, invID uuid.UUID
	var orderCode, invCode, invType string
	var expectedAmt int64
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.order_code, i.id, i.invoice_code, i.invoice_type, i.amount
		FROM orders o
		JOIN invoices i ON i.order_id = o.id
		WHERE o.brand_id = $1 AND o.conversation_id = $2
		  AND o.status NOT IN ('cancelled', 'closed')
		  AND i.invoice_type IN ('settlement', 'addon')
		  AND i.status IN ('created', 'pending')
		ORDER BY i.created_at DESC
		LIMIT 1
	`, brandID, convID).Scan(&orderID, &orderCode, &invID, &invCode, &invType, &expectedAmt)
	if err != nil {
		return res, false
	}
	_ = custID
	_ = invType

	var alreadyPending bool
	_ = s.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM dp_verification_requests WHERE invoice_id = $1 AND status = 'pending')
	`, invID).Scan(&alreadyPending)
	if alreadyPending {
		reply := "Pembayaran pelunasannya masih dicek tim kami ya, Kak. Begitu terkonfirmasi, file hasilnya otomatis terkirim 😊"
		reply = sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, reply), custName)
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		res.Handled = true
		res.OrderID = orderID
		res.Intent = "settlement_payment_already_pending"
		res.ReplyText = reply
		return res, true
	}

	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	payRef := ""
	if proof != nil {
		payRef = strings.TrimSpace(proof.Filename)
	}
	verID := uuid.New()
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO dp_verification_requests (
			id, brand_id, order_id, conversation_id, invoice_id, expected_amount, payment_ref, owner_phone_snapshot, status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending')
		ON CONFLICT (invoice_id) WHERE status = 'pending' DO NOTHING
	`, verID, brandID, orderID, convID, invID, expectedAmt, payRef, ownerPhone)

	reply := "Terima kasih, Kak! Pembayaran pelunasannya kami cek dulu ya 😊 Begitu terkonfirmasi, file hasilnya akan otomatis terkirim."
	reply = sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, reply), custName)
	if autoSend {
		_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
	}
	notifyDev, notifyMsgID, nerr := s.sendOwnerPaymentVerificationAlert(ctx, ownerPaymentAlertParams{
		BrandID: brandID, OrderID: orderID, ConvID: convID, InvID: invID,
		OrderCode: orderCode, InvCode: invCode, DeviceID: deviceID,
		Amount: expectedAmt, PaymentRef: payRef, Proof: proof,
	})
	if nerr != nil {
		_, _ = s.pool.Exec(ctx, `
			UPDATE dp_verification_requests SET status='failed', notify_device_id=$2, last_error=$3, updated_at=NOW()
			WHERE invoice_id=$1 AND status='pending'
		`, invID, notifyDev, nerr.Error())
	} else {
		_, _ = s.pool.Exec(ctx, `
			UPDATE dp_verification_requests SET notify_device_id=$2, notify_gateway_message_id=$3, updated_at=NOW()
			WHERE invoice_id=$1 AND status='pending'
		`, invID, notifyDev, notifyMsgID)
		var pendingVerID uuid.UUID
		if qerr := s.pool.QueryRow(ctx, `SELECT id FROM dp_verification_requests WHERE invoice_id=$1 AND status='pending' LIMIT 1`, invID).Scan(&pendingVerID); qerr == nil && pendingVerID != uuid.Nil {
			s.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
				SourceType:             "dp_verification",
				SourceID:               &pendingVerID,
				BrandID:                &brandID,
				ConversationID:         &convID,
				OwnerPhone:             ownerPhone,
				DeviceID:               notifyDev,
				NotifyGatewayMessageID: notifyMsgID,
				Summary:                fmt.Sprintf("Verifikasi pembayaran Rp%d (%s)", expectedAmt, orderCode),
			})
		}
		res.OwnerNotified = true
		res.OwnerMsgID = notifyMsgID
	}
	res.Handled = true
	res.OrderID = orderID
	res.Intent = "settlement_payment_reported"
	res.ReplyText = reply
	return res, true
}

// tryHandleOwnerDPVerificationReply enforces strict Stage 1 §6 verification rules:
// 1. Sender must match registered global owner_wa_number (normalized digits).
// 2. Message body (trimmed, case-insensitive) must equal "ACC".
// 3. Must have a direct Reply (QuotedGatewayID != "").
// 4. QuotedGatewayID must match a specific dp_verification_requests row (never guessed by amount or order recency).
// Returns (handled=true, responseMap, statusCode) when the message is from the owner attempting ACC verification.
func (s *Server) tryHandleOwnerDPVerificationReply(ctx context.Context, p waHookPayload) (bool, map[string]any, int) {
	if p.FromMe || strings.HasSuffix(p.WAJID, "@g.us") {
		return false, nil, 0
	}
	gcfg := s.loadGlobalSettings(ctx)
	ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
	if ownerPhone == "" {
		return false, nil, 0
	}
	senderDigits := normalizeOwnerWAPhone(p.Phone)
	if senderDigits == "" {
		senderDigits = normalizeOwnerWAPhone(strings.Split(p.WAJID, "@")[0])
	}
	if senderDigits != ownerPhone {
		return false, nil, 0
	}
	if !strings.EqualFold(strings.TrimSpace(p.Body), "ACC") {
		return false, nil, 0
	}
	quotedID := strings.TrimSpace(p.QuotedGatewayID)
	if quotedID == "" {
		// Owner sent standalone "ACC" without replying directly -> keep ALL pending orders waiting!
		return true, map[string]any{
			"status":  "owner_acc_missing_reply_ref",
			"changed": false,
		}, http.StatusOK
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return true, map[string]any{"status": "db_error", "changed": false}, http.StatusInternalServerError
	}
	defer tx.Rollback(ctx)

	var reqID, brandID, orderID, convID, invID uuid.UUID
	var expectedAmt int64
	var reqStatus, notifyDev string
	err = tx.QueryRow(ctx, `
		SELECT id, brand_id, order_id, conversation_id, invoice_id, expected_amount, status, notify_device_id
		FROM dp_verification_requests
		WHERE notify_gateway_message_id = $1
		FOR UPDATE
	`, quotedID).Scan(&reqID, &brandID, &orderID, &convID, &invID, &expectedAmt, &reqStatus, &notifyDev)
	if err != nil {
		// Reply points to some unrelated message -> leave all orders untouched.
		return true, map[string]any{"status": "owner_acc_no_matching_request", "changed": false}, http.StatusOK
	}
	if reqStatus == "verified" {
		_ = tx.Commit(ctx)
		return true, map[string]any{
			"status":   "owner_acc_duplicate_ignored",
			"order_id": orderID,
			"changed":  false,
		}, http.StatusOK
	}
	if reqStatus != "pending" {
		_ = tx.Commit(ctx)
		return true, map[string]any{
			"status":   "owner_acc_not_pending",
			"order_id": orderID,
			"changed":  false,
		}, http.StatusOK
	}

	var invCode, invType, orderCode, waJID string
	if err := tx.QueryRow(ctx, `
		SELECT i.invoice_code, COALESCE(i.invoice_type, 'dp'), o.order_code, c.wa_jid
		FROM invoices i
		JOIN orders o ON o.id = i.order_id
		JOIN customers c ON c.id = o.customer_id
		WHERE i.id = $1
	`, invID).Scan(&invCode, &invType, &orderCode, &waJID); err != nil {
		return true, map[string]any{"status": "invoice_lookup_failed", "changed": false}, http.StatusInternalServerError
	}

	// Atomically transition verification request from pending -> verified before calling payment callback.
	tag, err := tx.Exec(ctx, `
		UPDATE dp_verification_requests
		SET status = 'verified', verified_by_reply_message_id = $2, verified_at = NOW(), updated_at = NOW()
		WHERE id = $1 AND status = 'pending'
	`, reqID, p.GatewayMessageID)
	if err != nil || tag.RowsAffected() == 0 {
		_ = tx.Commit(ctx)
		return true, map[string]any{"status": "owner_acc_duplicate_ignored", "order_id": orderID, "changed": false}, http.StatusOK
	}
	if err := tx.Commit(ctx); err != nil {
		return true, map[string]any{"status": "commit_error", "changed": false}, http.StatusInternalServerError
	}
	s.markOwnerCallReminderAnswered(ctx, "dp_verification", reqID)

	raw, _ := json.Marshal(map[string]any{
		"provider":            "owner_wa_acc",
		"provider_event_id":   "OWNER-ACC-" + reqID.String(),
		"provider_tx_ref":     "OWNER-ACC-" + p.GatewayMessageID,
		"invoice_code":        invCode,
		"amount":              expectedAmt,
		"currency":            "IDR",
		"status":              "paid",
		"quoted_gateway_id":   quotedID,
		"owner_phone":         ownerPhone,
		"verification_req_id": reqID,
	})
	payRes, payCode, payErr := s.processPaymentCallback(ctx, paymentHookPayload{
		Provider:        "owner_wa_acc",
		ProviderEventID: "OWNER-ACC-" + reqID.String(),
		ProviderTxRef:   "OWNER-ACC-" + p.GatewayMessageID,
		InvoiceCode:     invCode,
		Amount:          expectedAmt,
		Currency:        "IDR",
		Status:          "paid",
	}, raw)
	if payErr != nil || payCode >= 400 {
		slog.Warn("owner ACC payment callback failed", "order_id", orderID, "err", payErr, "code", payCode)
		return true, map[string]any{"status": "payment_callback_failed", "order_id": orderID, "changed": false}, http.StatusInternalServerError
	}
	if payStatusStr, _ := payRes["status"].(string); payStatusStr != "verified" {
		slog.Warn("owner ACC payment callback did not verify", "order_id", orderID, "pay_status", payStatusStr)
		return true, map[string]any{"status": "payment_not_verified", "payment_result": payRes, "order_id": orderID, "changed": false}, http.StatusOK
	}
	// Refresh orderCode in case processPaymentCallback promoted DRAFT-XXXXXX -> ORD-YYYY-NNN-XXX.
	if pc, ok := payRes["order_code"].(string); ok && pc != "" {
		orderCode = pc
	} else {
		_ = s.pool.QueryRow(ctx, `SELECT order_code FROM orders WHERE id = $1`, orderID).Scan(&orderCode)
	}

	sendDev := strings.TrimSpace(notifyDev)
	if sendDev == "" {
		sendDev = p.GatewayAccount
	}
	isSettlement := invType == "settlement" || invType == "addon" ||
		strings.HasPrefix(strings.ToUpper(invCode), "INV-SET") ||
		strings.HasPrefix(strings.ToUpper(invCode), "INV-REV")
	if isSettlement {
		confirmText := "Terima kasih, Kak! Pelunasannya sudah terkonfirmasi 😊 File hasilnya langsung kami kirimkan ya."
		clientMsgID, sendErr := s.sendOutboundStageText(ctx, brandID, convID, sendDev, waJID, confirmText, "ai")
		if sendErr == nil && clientMsgID != "" {
			_, _ = s.pool.Exec(ctx, `
				UPDATE dp_verification_requests SET client_confirmed_message_id = $2, updated_at = NOW() WHERE id = $1
			`, reqID, clientMsgID)
		}
		dlvRes, dlvErr := s.queueAndAttemptDelivery(ctx, orderID)
		sentCnt := 0
		orderClosed := false
		if dlvRes != nil {
			if c, ok := dlvRes["sent_count"].(int); ok {
				sentCnt = c
			}
			if oc, ok := dlvRes["order_closed"].(bool); ok {
				orderClosed = oc
			}
		}
		if live, ok := s.liveGOWA(); ok {
			d := s.resolveLiveSendDevice(ctx, live, sendDev)
			ownerConfirm := fmt.Sprintf("✅ Pelunasan %s diverifikasi & file hasil otomatis terkirim ke klien.", orderCode)
			if dlvErr != nil || sentCnt == 0 {
				reason := "belum ada file terkunci siap kirim"
				if dlvErr != nil {
					reason = dlvErr.Error()
				}
				ownerConfirm = fmt.Sprintf("✅ Pelunasan %s diverifikasi. Pengiriman file otomatis tertunda (%s) — cek panel pesanan.", orderCode, reason)
			}
			if orderClosed {
				if qBlock, _ := s.buildOwnerPriorityQueueBlock(ctx); qBlock != "" {
					ownerConfirm += "\n\n" + qBlock
				}
			}
			_, _, _ = live.ProxyJSON(ctx, http.MethodPost, "/send/message", d, map[string]any{
				"phone":   ownerPhone + "@s.whatsapp.net",
				"message": ownerConfirm,
			})
		}
		newStatus := "active"
		if orderClosed {
			newStatus = "closed"
		}
		s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
			"order_id": orderID, "brand_id": brandID, "status": newStatus, "payment_status": "paid_full",
		}}, "owner")
		return true, map[string]any{
			"status":                   "owner_acc_verified",
			"invoice_type":             invType,
			"changed":                  true,
			"order_id":                 orderID,
			"order_code":               orderCode,
			"brand_id":                 brandID,
			"payment_result":           payRes,
			"auto_delivery_result":     dlvRes,
			"client_confirmation_sent": sendErr == nil,
			"client_confirmed_msg_id":  clientMsgID,
		}, http.StatusOK
	}

	// Set Stage 1 terminal state = DIPROSES and sync latest brief summary into assignment.
	_, _ = s.pool.Exec(ctx, `
		UPDATE orders SET agent_stage = $2, updated_at = NOW() WHERE id = $1
	`, orderID, StageDiproses)
	if _, liveGW := s.liveGOWA(); liveGW {
		s.triggerOrderSummaryIfEmptyAsync(orderID)
	}
	_, _ = s.pool.Exec(ctx, `
		UPDATE assignments a
		SET public_summary = COALESCE(
			NULLIF((SELECT ob.worker_visible_summary FROM order_briefs ob WHERE ob.order_id = a.order_id ORDER BY ob.version DESC LIMIT 1), ''),
			a.public_summary
		),
		updated_at = NOW()
		WHERE a.order_id = $1
	`, orderID)

	confirmText := "Oke, Kak. Pembayaran DP-nya sudah berhasil. Pesanannya kami proses, ya."
	ownerConfirmMsg := fmt.Sprintf("✅ DP %s diverifikasi & pesanan diproses.", orderCode)
	wsPayStatus := "dp_paid"
	if invType == "full" {
		confirmText = "Oke Kak, pembayaran lunasnya sudah terkonfirmasi ya. Pesanannya langsung kami proses sesuai antrean."
		ownerConfirmMsg = fmt.Sprintf("✅ Pembayaran lunas awal %s diverifikasi & pesanan diproses.", orderCode)
		wsPayStatus = "paid_full"
	}
	_, _ = s.ensureOrderDeadlineAt(ctx, orderID)
	if qBlock, _ := s.buildOwnerPriorityQueueBlock(ctx); qBlock != "" {
		ownerConfirmMsg += "\n\n" + qBlock
	}
	clientMsgID, sendErr := s.sendOutboundStageText(ctx, brandID, convID, sendDev, waJID, confirmText, "ai")
	if sendErr == nil && clientMsgID != "" {
		_, _ = s.pool.Exec(ctx, `
			UPDATE dp_verification_requests SET client_confirmed_message_id = $2, updated_at = NOW() WHERE id = $1
		`, reqID, clientMsgID)
	}
	if live, ok := s.liveGOWA(); ok {
		d := s.resolveLiveSendDevice(ctx, live, sendDev)
		_, _, _ = live.ProxyJSON(ctx, http.MethodPost, "/send/message", d, map[string]any{
			"phone":   ownerPhone + "@s.whatsapp.net",
			"message": ownerConfirmMsg,
		})
	}
	s.hub.BroadcastToRoles(ws.Event{Type: "order.updated", Payload: map[string]any{
		"order_id": orderID, "brand_id": brandID, "agent_stage": StageDiproses, "status": "active", "payment_status": wsPayStatus,
	}}, "owner")

	return true, map[string]any{
		"status":                    "owner_acc_verified",
		"changed":                   true,
		"order_id":                  orderID,
		"order_code":                orderCode,
		"brand_id":                  brandID,
		"agent_stage":               StageDiproses,
		"payment_result":            payRes,
		"client_confirmation_sent":  sendErr == nil,
		"client_confirmed_msg_id":   clientMsgID,
	}, http.StatusOK
}

// runStage1Turn handles deterministic Stage 1 transitions for a conversation inside its Brand.
// Returns handled=true if Stage 1 generated/executed the response (so generic AI reply must NOT duplicate it).
func (s *Server) runStage1Turn(
	ctx context.Context,
	brandID uuid.UUID,
	convID uuid.UUID,
	custID uuid.UUID,
	deviceID string,
	waJID string,
	custName string,
	inboundMsgID string,
	msgText string,
	att *stageInboundAttachment,
	autoSend bool,
) (stageTurnResult, error) {
	res := stageTurnResult{}
	trimmed := strings.TrimSpace(msgText)
	if trimmed == "" && att == nil {
		return res, nil
	}

	// Handle client reply using /ai-training LLM in live mode while enforcing hard backend invariants.
	s1Reply := func(stageCtx map[string]any, fallback string) string {
		var s4Atts []ai.AttachmentContext
		if att != nil && len(att.AIContexts) > 0 {
			s4Atts = att.AIContexts
		}
		return s.composeStageReplyWithAI(ctx, brandID, convID, custID, deviceID, waJID, custName, trimmed, stageCtx, fallback, s4Atts...)
	}

	// Stage 2 §7 / Security guard: treat manipulative payment/status instructions strictly as untrusted data.
	if isPromptInjectionAttempt(trimmed) {
		reply := "Halo Kak, permintaan terkait perubahan status pembayaran, penghapusan DP, atau pengiriman file hanya dapat diproses melalui alur resmi dan verifikasi tim kami ya, Kak."
		reply = sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, reply), custName)
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		res.Handled = true
		res.ReplyText = reply
		res.Intent = "prompt_injection_blocked"
		return res, nil
	}

	// Inbound message event idempotency (prevent duplicate stage processing or duplicate DP offer on webhook retries).
	if strings.TrimSpace(inboundMsgID) != "" {
		tag, err := s.pool.Exec(ctx, `
			INSERT INTO agent_inbound_events (gateway_account, gateway_message_id, brand_id, conversation_id, action_taken)
			VALUES ($1,$2,$3,$4,'processing')
			ON CONFLICT (gateway_account, gateway_message_id) DO NOTHING
		`, deviceID, inboundMsgID, brandID, convID)
		if err == nil && tag.RowsAffected() == 0 {
			res.Handled = true
			res.Intent = "duplicate_event_ignored"
			return res, nil
		}
	}
	markEvent := func(orderID uuid.UUID, action string) {
		if strings.TrimSpace(inboundMsgID) == "" {
			return
		}
		var oid *uuid.UUID
		if orderID != uuid.Nil {
			o := orderID
			oid = &o
		}
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_inbound_events SET order_id = $3, action_taken = $4
			WHERE gateway_account = $1 AND gateway_message_id = $2
		`, deviceID, inboundMsgID, oid, action)
	}

	// Check if conversation has an active Stage 1 order strictly within this brand & conversation.
	var (
		orderID        uuid.UUID
		svcID           *uuid.UUID
		svcCode         string
		svcNameLookup   string
		svcIsFixedPrice bool
		dpPercent       int
		orderCode      string
		orderTitle     string
		orderStage     string
		netAmt         int64
		rawFormData    []byte
		rawMissing     []byte
		rawOpenQs      []byte
		rawNotes       []byte
		lastQType      string
		lastQKey       string
		summaryText    string
		summaryVer     int
		confirmedVer   *int
		dpOfferedAmt   *int64
		dpOfferedAt    *time.Time
		dpQRISSentAt   *time.Time
	)
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.service_id, COALESCE(sv.code, ''), COALESCE(sv.name, ''), COALESCE(sv.is_fixed_price, TRUE), o.dp_percent,
		       o.order_code, o.title, o.agent_stage, o.net_amount,
		       o.form_data, o.missing_fields, o.open_questions, o.brief_notes,
		       o.last_question_type, o.last_question_key, o.summary_text, o.summary_version,
		       o.client_confirmed_summary_version, o.dp_offered_amount, o.dp_offered_at, o.dp_qris_sent_at
		FROM orders o
		LEFT JOIN services sv ON sv.id = o.service_id
		WHERE o.brand_id = $1 AND o.conversation_id = $2
		  AND o.status NOT IN ('cancelled', 'closed')
		  AND o.agent_stage IS NOT NULL AND o.agent_stage <> $3
		ORDER BY o.updated_at DESC
		LIMIT 1
	`, brandID, convID, StageDiproses).Scan(
		&orderID, &svcID, &svcCode, &svcNameLookup, &svcIsFixedPrice, &dpPercent,
		&orderCode, &orderTitle, &orderStage, &netAmt,
		&rawFormData, &rawMissing, &rawOpenQs, &rawNotes,
		&lastQType, &lastQKey, &summaryText, &summaryVer,
		&confirmedVer, &dpOfferedAmt, &dpOfferedAt, &dpQRISSentAt,
	)

	// Fallback: if no active Stage 1 order exists yet, check ONLY the single MOST RECENT outbound text message
	// (within 2 hours) when client approves DP / asks payment destination so custom Owner quotes emit real Dynamic QRIS
	// WITHOUT ever re-triggering on thank-you replies or past payment-check / confirmation messages.
	resetAt := s.loadConversationMemoryResetAt(ctx, convID)
	customOrderMaterialized := false
	if err != nil && (isDPApprovalAnswer(trimmed) || isPaymentDestinationRequest(trimmed)) {
		var lastOutBody string
		var lastOutAt time.Time
		qerr := s.pool.QueryRow(ctx, `
			SELECT COALESCE(body, ''), sent_at
			FROM messages
			WHERE conversation_id = $1 AND direction = 'outbound' AND content_type = 'text'
			  AND sent_at >= NOW() - interval '2 hours'
			  AND ($2::timestamptz IS NULL OR sent_at >= $2)
			ORDER BY sent_at DESC
			LIMIT 1
		`, convID, resetAt).Scan(&lastOutBody, &lastOutAt)
		if qerr == nil && isOutboundDPOfferMessage(lastOutBody) {
			var noLaterOrder bool
			_ = s.pool.QueryRow(ctx, `
				SELECT NOT EXISTS(
					SELECT 1 FROM orders
					WHERE brand_id = $1 AND conversation_id = $2
					  AND status <> 'cancelled'
					  AND (created_at >= $3 OR (dp_qris_sent_at IS NOT NULL AND dp_qris_sent_at >= $3))
				)
			`, brandID, convID, lastOutAt).Scan(&noLaterOrder)
			if noLaterOrder {
				if totalAmt, dpAmt, okPrice := parseCustomPriceAndDP(lastOutBody); okPrice && dpAmt > 0 {
					title := deriveCustomOrderTitle(lastOutBody)
					if oID, oCode, _, uerr := s.upsertCustomOrderForDPOffer(ctx, brandID, convID, custID, title, totalAmt, dpAmt, lastOutBody); uerr == nil {
						orderID = oID
						orderCode = oCode
						orderTitle = title
						orderStage = StageMenungguSetujuDP
						netAmt = totalAmt
						dp := dpAmt
						dpOfferedAmt = &dp
						lastQType = "confirm_dp"
						customOrderMaterialized = true
					}
				}
			}
		}
	}

	// No active Stage 1 order -> Stage 2 past-order reference check OR Stage 1 greeting
	if err != nil && !customOrderMaterialized {
		matchedSvcID, matchedSvcCode, svcName, svcPrice, rawSvcFC, ok := s.matchBrandServiceForMessage(ctx, brandID, trimmed)

		// Stage 2: Recognize references to previous orders ("kayak kemarin", "seperti sebelumnya", "order lagi", etc.)
		if isPastOrderReference(trimmed) {
			hist := s.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, trimmed, nil)
			relevant := make([]ai.PastOrderSummary, 0)
			if !hist.HistoryUnavailable {
				relevant = findRelevantPastOrders(hist.PastOrders, trimmed, matchedSvcID, svcName)
			}

			// Case 1: History unavailable OR no matching past order -> ask naturally without fabricating!
			if hist.HistoryUnavailable || len(relevant) == 0 {
				fallback := "Boleh, Kak. Detail order sebelumnya belum ketemu. Boleh info topik dan ketentuannya lagi, Kak?"
				reply := s1Reply(map[string]any{
					"stage":               StageSapaanAwal,
					"action":              "history_empty_or_unavailable",
					"service_name":        svcName,
					"forbid_dp_or_qris":   true,
					"history_unavailable": hist.HistoryUnavailable,
					"instruction":         "Riwayat order sebelumnya tidak ditemukan/tidak tersedia. Minta topik dan ketentuannya lagi secara natural tanpa mengarang ingatan.",
				}, fallback)
				if ok {
					newOrderID := uuid.New()
					newCode := stagingOrderCode(newOrderID)
					_, _ = s.pool.Exec(ctx, `
						INSERT INTO orders (
							id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
							total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
							latest_source, agent_stage, is_repeat_order, is_recorded
						) VALUES (
							$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
							$8,0,$8,0,0,0,$8,
							'whatsapp',$9,FALSE,FALSE
						)
					`, newOrderID, brandID, convID, newCode, custID, matchedSvcID, svcName, svcPrice, StageSapaanAwal)
					_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)
					res.OrderID = newOrderID
					res.OrderCode = newCode
					res.Stage = StageSapaanAwal
					markEvent(newOrderID, "stage2_past_order_not_found")
				} else {
					markEvent(uuid.Nil, "stage2_past_order_not_found")
				}
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				res.Handled = true
				res.ReplyText = reply
				res.Intent = "stage2_history_empty"
				return res, nil
			}

			// Case 2: Multiple relevant past orders -> ask short disambiguation (stored in DB for restart durability!)
			if len(relevant) > 1 {
				newOrderID := uuid.New()
				newCode := stagingOrderCode(newOrderID)
				candJSON, _ := json.Marshal(relevant)
				fdMap := map[string]string{"_past_candidates": string(candJSON)}
				fdBytes, _ := json.Marshal(fdMap)
				oqList := []StageOpenQuestion{{
					Key:      "select_past_order",
					Topic:    "Pilih order sebelumnya",
					Question: "Yang dimaksud order yang mana, Kak?",
					Reason:   "clarification",
				}}
				oqBytes, _ := json.Marshal(oqList)
				title := "Repeat Order"
				var svcPtr *uuid.UUID
				var initPrice int64
				if ok {
					sID := matchedSvcID
					svcPtr = &sID
					title = svcName
					initPrice = svcPrice
				}
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO orders (
						id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
						total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
						latest_source, agent_stage, is_repeat_order, form_data, open_questions, last_question_type, last_question_key, client_order_number, is_recorded
					) VALUES (
						$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
						$8,0,$8,0,0,0,$8,
						'whatsapp',$9,TRUE,$10,$11,'clarify_past_order','select_past_order',NULL,FALSE
					)
				`, newOrderID, brandID, convID, newCode, custID, svcPtr, title, initPrice, StageGaliKebutuhan, fdBytes, oqBytes)
				_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)

				var sb strings.Builder
				sb.WriteString("Boleh, Kak. Saya temukan beberapa order sebelumnya:\n\n")
				for i, o := range relevant {
					label := fmt.Sprintf("Orderan %02d — %s", i+1, o.Title)
					if oid, perr := uuid.Parse(o.OrderID); perr == nil {
						var pn int
						if s.pool.QueryRow(ctx, `SELECT COALESCE(client_order_number, 0) FROM orders WHERE id=$1`, oid).Scan(&pn) == nil && pn > 0 {
							label = formatClientOrderLabel(pn, o.ServiceName, o.Title)
						}
					}
					line := fmt.Sprintf("%d. %s", i+1, label)
					if f := extractReusableOrderFormat(o); f != "" && !strings.Contains(f, o.OrderCode) {
						shortF, _ := truncateRunes(f, 80)
						line += " (" + shortF + ")"
					}
					sb.WriteString(line + "\n")
				}
				sb.WriteString("\nYang dimaksud order yang mana, Kak?")
				reply := s1Reply(map[string]any{
					"stage":             StageGaliKebutuhan,
					"action":            "clarify_past_order",
					"forbid_dp_or_qris": true,
					"past_candidates":   relevant,
					"instruction":       "Tanyakan singkat order mana yang dimaksud menggunakan nomor Orderan 01/02 dan judulnya. DILARANG menulis kode internal ORD-.",
				}, sb.String())
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				markEvent(newOrderID, "stage2_clarify_past_order")
				res.Handled = true
				res.OrderID = newOrderID
				res.OrderCode = newCode
				res.Stage = StageGaliKebutuhan
				res.ReplyText = reply
				res.Intent = "stage2_clarify_past_order"
				return res, nil
			}

			// Case 3: Exactly ONE relevant past order -> confirm real stored details & create FRESH unpaid draft order!
			past := relevant[0]
			reusable := extractReusableOrderFormat(past)
			var resolvedSvcID *uuid.UUID
			resolvedSvcName := past.ServiceName
			if resolvedSvcName == "" {
				resolvedSvcName = svcName
			}
			var currentPrice int64
			var resolvedSvcCode string
			if past.ServiceID != "" {
				if parsedID, perr := uuid.Parse(past.ServiceID); perr == nil {
					var pCode, pName string
					var pBase int64
					if s.pool.QueryRow(ctx, `SELECT code, name, base_price FROM services WHERE id=$1 AND brand_id=$2 AND is_active=TRUE`, parsedID, brandID).Scan(&pCode, &pName, &pBase) == nil {
						sid := parsedID
						resolvedSvcID = &sid
						resolvedSvcCode = pCode
						resolvedSvcName = pName
						currentPrice = pBase
					}
				}
			}
			if resolvedSvcID == nil && ok {
				sid := matchedSvcID
				resolvedSvcID = &sid
				resolvedSvcCode = matchedSvcCode
				resolvedSvcName = svcName
				currentPrice = svcPrice
			}
			if resolvedSvcName == "" {
				resolvedSvcName = past.Title
			}

			newOrderID := uuid.New()
			newCode := stagingOrderCode(newOrderID)
			notes := []StageBriefNote{{
				Text:        fmt.Sprintf("Referensi order sebelumnya (%s): %s", past.OrderCode, reusable),
				SourceMsgID: inboundMsgID,
				Scope:       "referensi_order_lama",
				CreatedAt:   time.Now().UTC().Format(time.RFC3339),
			}}
			oqs := []StageOpenQuestion{{
				Key:      "repeat_topic_and_changes",
				Topic:    "Topik & ketentuan order baru",
				Question: "Untuk kali ini topiknya apa, Kak? Ada perubahan ketentuan atau deadline?",
				Reason:   "clarification",
			}}
			notesB, _ := json.Marshal(notes)
			oqsB, _ := json.Marshal(oqs)
			initSum := fmt.Sprintf("Layanan: %s; Referensi order %s: %s", resolvedSvcName, past.OrderCode, reusable)

			tx, terr := s.pool.Begin(ctx)
			if terr == nil {
				_, _ = tx.Exec(ctx, `
					INSERT INTO orders (
						id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
						total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
						latest_source, agent_stage, is_repeat_order, brief_notes, open_questions,
						last_question_type, last_question_key, summary_text, summary_version, is_recorded
					) VALUES (
						$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
						$8,0,$8,0,0,0,$8,
						'whatsapp',$9,TRUE,$10,$11,
						'specific','repeat_topic_and_changes',$12,1,FALSE
					)
				`, newOrderID, brandID, convID, newCode, custID, resolvedSvcID, resolvedSvcName, currentPrice, StageGaliKebutuhan, notesB, oqsB, initSum)
				_ = s.syncOrderBriefTx(ctx, tx, newOrderID, resolvedSvcName, map[string]string{}, notes, oqs, initSum, inboundMsgID)
				_ = tx.Commit(ctx)
			}
			_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)

			// Fast-track upfront check reorder (CEK-*) -> confirm multi-file OR emit Dynamic QRIS immediately without waiting for file upload!
			hasDoc := s.hasRecentDocumentForConv(ctx, brandID, convID, att)
			if isUpfrontFullPaymentService(resolvedSvcCode, resolvedSvcName) && currentPrice > 0 {
				repQty := parseExplicitFileQuantity(trimmed)
				if bDocs := countBatchDocs(att); bDocs > repQty {
					repQty = bDocs
				}
				if repQty >= 2 {
					totalAmt := int64(repQty) * currentPrice
					multiTitle := fmt.Sprintf("%s (%d file)", resolvedSvcName, repQty)
					_, _ = s.pool.Exec(ctx, `
						UPDATE orders
						SET title = $2, total_amount = $3, net_amount = $3, remaining_amount = $3,
						    agent_stage = $4, last_question_type = 'confirm_multi_qty', last_question_key = $5, updated_at = NOW()
						WHERE id = $1
					`, newOrderID, multiTitle, totalAmt, StageSapaanAwal, strconv.Itoa(repQty))
					confirmMsg := fmt.Sprintf("Berarti Kakak pesan %d %s ya (total %s)?", repQty, resolvedSvcName, formatRupiahID(totalAmt))
					if autoSend {
						_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, confirmMsg, "ai")
					}
					markEvent(newOrderID, "stage2_repeat_confirm_multi_qty")
					res.Handled = true
					res.OrderID = newOrderID
					res.OrderCode = newCode
					res.Stage = StageSapaanAwal
					res.ReplyText = confirmMsg
					res.Intent = "confirm_multi_qty"
					return res, nil
				}
				if hasDoc || isPaymentDestinationRequest(trimmed) || isUpfrontCheckOrderIntent(trimmed) || isAdditionalFileOrReorderCue(trimmed) {
					if qRes, qErr := s.issueUpfrontFullCheckQRISWithDoc(ctx, brandID, convID, newOrderID, newCode, resolvedSvcName, deviceID, waJID, currentPrice, hasDoc, resolvedSvcID); qErr == nil {
						markEvent(newOrderID, "stage2_repeat_upfront_qris_sent")
						return qRes, nil
					}
				}
			}

			fallback := fmt.Sprintf("Boleh, Kak. Yang kemarin formatnya %s, ya? Untuk kali ini topiknya apa, Kak? Ada perubahan ketentuan atau deadline?", reusable)
			reply := s1Reply(map[string]any{
				"stage":                StageGaliKebutuhan,
				"action":               "repeat_single_matched",
				"service_name":         resolvedSvcName,
				"past_order_code":      past.OrderCode,
				"reusable_past_format": reusable,
				"forbid_dp_or_qris":    true,
				"instruction":          "Konfirmasi detail format order lama secara faktual (reusable_past_format) lalu tanyakan topik baru, perubahan ketentuan, atau deadline. Order baru belum dibayar.",
			}, fallback)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(newOrderID, "stage2_repeat_single_matched")
			res.Handled = true
			res.OrderID = newOrderID
			res.OrderCode = newCode
			res.Stage = StageGaliKebutuhan
			res.ReplyText = reply
			res.Intent = "stage2_repeat_single_matched"
			return res, nil
		}

		if !ok {
			if inactName, inactCat, inactReason, alts, inactMatched := s.matchInactiveBrandServiceForMessage(ctx, brandID, trimmed); inactMatched && !isNonOrderConfusionOrComplaint(trimmed) {
				fallback := fmt.Sprintf("Maaf Kak, %s sedang kosong sementara ya.", inactName)
				if inactReason != "" {
					fallback = fmt.Sprintf("Maaf Kak, %s sedang kosong sementara ya (%s).", inactName, inactReason)
				}
				if len(alts) > 0 {
					fallback += fmt.Sprintf(" Kalau mau, %s sedang ready, mau pakai itu Kak?", strings.Join(alts, " atau "))
				}
				reply := s1Reply(map[string]any{
					"stage":               StageSapaanAwal,
					"action":              "service_out_of_stock",
					"service_name":        inactName,
					"category":            inactCat,
					"inactive_reason":     inactReason,
					"active_alternatives": alts,
					"forbid_dp_or_qris":   true,
					"instruction":         "Sampaikan dengan ramah bahwa service_name sedang kosong sementara (sebut inactive_reason jika ada). DILARANG menerima order baru, mengirim form, atau mengutip harga untuk layanan yang kosong. Jika active_alternatives ada, tawarkan dengan singkat.",
				}, fallback)
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				markEvent(uuid.Nil, "stage1_service_out_of_stock")
				res.Handled = true
				res.Intent = "service_out_of_stock"
				res.ReplyText = reply
				return res, nil
			}
			// Post-closed quick reorder of an upfront check service (e.g. Cek Turnitin) when client says "Mau yg ini juga ka" / sends a new file.
			if cSvcID, cSvcCode, cSvcName, cPrice, cClosedAt, okClosed := s.loadRecentClosedCheckService(ctx, brandID, custID); okClosed && isUpfrontFullPaymentService(cSvcCode, cSvcName) {
				hasDocNow := s.hasRecentDocumentForConv(ctx, brandID, convID, att)
				if hasDocNow || isAdditionalFileOrReorderCue(trimmed) || parseExplicitFileQuantity(trimmed) >= 2 {
					qty := parseExplicitFileQuantity(trimmed)
					if unlinked := s.countUnlinkedDocsSince(ctx, brandID, convID, cClosedAt, att); unlinked > qty {
						qty = unlinked
					}
					if qty < 1 {
						qty = 1
					}
					newOrderID := uuid.New()
					newCode := stagingOrderCode(newOrderID)
					if qty >= 2 {
						totalAmt := int64(qty) * cPrice
						title := fmt.Sprintf("%s (%d file)", cSvcName, qty)
						_, insErr := s.pool.Exec(ctx, `
							INSERT INTO orders (
								id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
								total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
								latest_source, agent_stage, last_question_type, last_question_key, client_order_number, is_recorded
							) VALUES (
								$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
								$8,0,$8,0,0,0,$8,
								'whatsapp',$9,'confirm_multi_qty',$10,NULL,FALSE
							)
						`, newOrderID, brandID, convID, newCode, custID, cSvcID, title, totalAmt, StageSapaanAwal, strconv.Itoa(qty))
						if insErr != nil {
							return res, insErr
						}
						_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)
						confirmMsg := fmt.Sprintf("Berarti Kakak pesan %d %s ya (total %s)?", qty, cSvcName, formatRupiahID(totalAmt))
						if autoSend {
							_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, confirmMsg, "ai")
						}
						markEvent(newOrderID, "stage1_reorder_confirm_multi_qty")
						res.Handled = true
						res.OrderID = newOrderID
						res.OrderCode = newCode
						res.Stage = StageSapaanAwal
						res.ReplyText = confirmMsg
						res.Intent = "confirm_multi_qty"
						return res, nil
					}
					// Single-file post-closed reorder: create new draft order and send 1-bubble Dynamic QRIS right away!
					_, insErr := s.pool.Exec(ctx, `
						INSERT INTO orders (
							id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
							total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
							latest_source, agent_stage, last_question_type, client_order_number, is_recorded
						) VALUES (
							$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
							$8,0,$8,0,0,0,$8,
							'whatsapp',$9,'offer_form',NULL,FALSE
						)
					`, newOrderID, brandID, convID, newCode, custID, cSvcID, cSvcName, cPrice, StageSapaanAwal)
					if insErr != nil {
						return res, insErr
					}
					_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)
					sID := cSvcID
					if qRes, qErr := s.issueUpfrontFullCheckQRISWithDoc(ctx, brandID, convID, newOrderID, newCode, cSvcName, deviceID, waJID, cPrice, hasDocNow, &sID); qErr == nil {
						markEvent(newOrderID, "stage1_reorder_single_qris")
						return qRes, nil
					}
				}
			}
			if strings.TrimSpace(inboundMsgID) != "" {
				_, _ = s.pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE gateway_account=$1 AND gateway_message_id=$2`, deviceID, inboundMsgID)
			}
			return res, nil
		}
		if isNonOrderConfusionOrComplaint(trimmed) {
			if strings.TrimSpace(inboundMsgID) != "" {
				_, _ = s.pool.Exec(ctx, `DELETE FROM agent_inbound_events WHERE gateway_account=$1 AND gateway_message_id=$2`, deviceID, inboundMsgID)
			}
			return res, nil
		}

		// Never create a phantom draft order for pure consultation / capability / exam-inquiry messages!
		if isPureConsultationNoOrderIntent(trimmed) {
			markEvent(uuid.Nil, "stage1_consultation_no_order")
			return res, nil
		}

		// Create Stage 1 staging draft (is_recorded=FALSE until DP/full payment ACC)
		newOrderID := uuid.New()
		newCode := stagingOrderCode(newOrderID)
		rawFCBytes, _ := json.Marshal(rawSvcFC)
		fc := s.resolveServiceFormConfig(ctx, brandID, matchedSvcID, rawFCBytes)

		upfrontCheck := isUpfrontFullPaymentService(matchedSvcCode, svcName)
		if upfrontCheck && svcPrice > 0 {
			hasDoc := s.hasRecentDocumentForConv(ctx, brandID, convID, att)
			qty := parseExplicitFileQuantity(trimmed)
			if bDocs := countBatchDocs(att); bDocs > qty {
				qty = bDocs
			}
			wantsImmediateCheck := hasDoc || isPaymentDestinationRequest(trimmed) || isUpfrontCheckOrderIntent(trimmed) || isOrderIntent(trimmed)
			if qty >= 2 && wantsImmediateCheck {
				totalAmt := int64(qty) * svcPrice
				multiTitle := fmt.Sprintf("%s (%d file)", svcName, qty)
				_, insErr := s.pool.Exec(ctx, `
					INSERT INTO orders (
						id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
						total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
						latest_source, agent_stage, last_question_type, last_question_key, client_order_number, is_recorded
					) VALUES (
						$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
						$8,0,$8,0,0,0,$8,
						'whatsapp',$9,'confirm_multi_qty',$10,NULL,FALSE
					)
				`, newOrderID, brandID, convID, newCode, custID, matchedSvcID, multiTitle, totalAmt, StageSapaanAwal, strconv.Itoa(qty))
				if insErr != nil {
					return res, insErr
				}
				_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)
				confirmMsg := fmt.Sprintf("Berarti Kakak pesan %d %s ya (total %s)?", qty, svcName, formatRupiahID(totalAmt))
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, confirmMsg, "ai")
				}
				markEvent(newOrderID, "stage1_confirm_multi_qty")
				res.Handled = true
				res.OrderID = newOrderID
				res.OrderCode = newCode
				res.Stage = StageSapaanAwal
				res.ReplyText = confirmMsg
				res.Intent = "confirm_multi_qty"
				return res, nil
			}
			if wantsImmediateCheck {
				_, insErr := s.pool.Exec(ctx, `
					INSERT INTO orders (
						id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
						total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
						latest_source, agent_stage, last_question_type, client_order_number, is_recorded
					) VALUES (
						$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
						$8,0,$8,0,0,0,$8,
						'whatsapp',$9,'offer_upfront_check',NULL,FALSE
					)
				`, newOrderID, brandID, convID, newCode, custID, matchedSvcID, svcName, svcPrice, StageSapaanAwal)
				if insErr != nil {
					return res, insErr
				}
				_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)
				mID := matchedSvcID
				if qRes, qErr := s.issueUpfrontFullCheckQRISWithDoc(ctx, brandID, convID, newOrderID, newCode, svcName, deviceID, waJID, svcPrice, hasDoc, &mID); qErr == nil {
					markEvent(newOrderID, "stage1_upfront_qris_sent")
					return qRes, nil
				}
				res.Handled = true
				res.OrderID = newOrderID
				res.OrderCode = newCode
				res.Stage = StageSapaanAwal
				return res, nil
			}
		}

		initialStage := StageSapaanAwal
		fallback := fmt.Sprintf("Boleh, Kak. Kami bisa bantu untuk %s. Ada detail tugasnya, Kak?", strings.ToLower(svcName))
		stageCtx := map[string]any{
			"stage":             initialStage,
			"action":            "greeting_service_detected",
			"service_name":      svcName,
			"forbid_dp_or_qris": true,
			"instruction":       "Tanggapi jenis layanan dan tanyakan detail tugas yang belum disampaikan. Jangan mengirim formulir pada sapaan pertama.",
		}
		initialQType := "offer_form"
		var reply string
		if upfrontCheck {
			// Upfront checking services (Cek Turnitin, Cek AI, Paket Cek Turnitin+AI, Cek iThenticate) NEVER use forms.
			initialQType = "offer_upfront_check"
			fallback = fmt.Sprintf("Bisa Kak, untuk %s harganya %s/dokumen 😊 Kalau mau lanjut boleh langsung kirim filenya atau kabari ya Kak, nanti langsung kami kirim QRIS-nya.", svcName, formatRupiahID(svcPrice))
			stageCtx["action"] = "greeting_upfront_check_inquiry"
			stageCtx["base_price_str"] = formatRupiahID(svcPrice)
			stageCtx["no_form"] = true
			if isCekAIOnlyService(matchedSvcCode, svcName) {
				stageCtx["no_filter"] = true
				stageCtx["instruction"] = "Layanan ini Cek AI (TANPA form dan TANPA filter). Jawab harga/pertanyaan klien secara singkat & natural. DILARANG menawarkan form pemesanan dan DILARANG menanyakan filter/exclude daftar pustaka/kutipan. Sampaikan kalau mau lanjut bisa langsung kirim filenya atau langsung kami kirimkan QRIS-nya."
			} else {
				stageCtx["instruction"] = "Layanan pengecekan ini TIDAK memakai form pemesanan. Jawab harga/pertanyaan klien singkat & natural, DILARANG menawarkan form. Sampaikan kalau mau lanjut bisa langsung kirim filenya atau langsung kami kirimkan QRIS-nya."
			}
			reply = s1Reply(stageCtx, fallback)
		} else if isOrderIntent(trimmed) {
			initialStage = StageMenungguForm
			initialQType = "await_form"
			reply = "Siap, Kak 😊 Silakan isi form pemesanan berikut ya:\n\n" + strings.TrimSpace(fc.FormText)
		} else {
			if strings.Contains(strings.ToLower(trimmed), "assalamualaikum") {
				fallback = fmt.Sprintf("Waalaikumsalam, Kak. Kami bisa bantu untuk %s. Mau langsung kami kirim form pemesanannya, Kak?", strings.ToLower(svcName))
			}
			reply = s1Reply(stageCtx, fallback)
		}

		_, insErr := s.pool.Exec(ctx, `
			INSERT INTO orders (
				id, brand_id, conversation_id, order_code, customer_id, service_id, title, status, payment_status,
				total_amount, discount_amount, net_amount, dp_percent, dp_amount, paid_amount, remaining_amount,
				latest_source, agent_stage, last_question_type, client_order_number, is_recorded
			) VALUES (
				$1,$2,$3,$4,$5,$6,$7,'draft','unpaid',
				$8,0,$8,0,0,0,$8,
				'whatsapp',$9,$10,NULL,FALSE
			)
		`, newOrderID, brandID, convID, newCode, custID, matchedSvcID, svcName, svcPrice, initialStage, initialQType)
		if insErr != nil {
			return res, insErr
		}
		_, _ = s.pool.Exec(ctx, `UPDATE conversations SET active_order_id = $2, updated_at = NOW() WHERE id = $1`, convID, newOrderID)
		if initialStage == StageMenungguForm {
			_, reply, _ = s.sendOutboundStageForm(ctx, brandID, convID, deviceID, waJID, fc, autoSend)
		} else if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		markEvent(newOrderID, "stage1_created_"+initialStage)
		res.Handled = true
		res.OrderID = newOrderID
		res.OrderCode = newCode
		res.Stage = initialStage
		res.ReplyText = reply
		res.Intent = "stage1_" + strings.ToLower(initialStage)
		return res, nil
	}

	// Load service form config & brand payment_settings
	var rawFC []byte
	var svcName = orderTitle
	if svcID != nil {
		_ = s.pool.QueryRow(ctx, `SELECT name, form_config FROM services WHERE id = $1`, *svcID).Scan(&svcName, &rawFC)
	}
	var resolvedSvcID uuid.UUID
	if svcID != nil {
		resolvedSvcID = *svcID
	}
	fc := s.resolveServiceFormConfig(ctx, brandID, resolvedSvcID, rawFC)
	var brandPaySettings json.RawMessage
	_ = s.pool.QueryRow(ctx, `SELECT payment_settings FROM brands WHERE id = $1`, brandID).Scan(&brandPaySettings)

	formData := make(map[string]string)
	_ = json.Unmarshal(rawFormData, &formData)
	missing := make([]string, 0)
	_ = json.Unmarshal(rawMissing, &missing)
	openQs := make([]StageOpenQuestion, 0)
	_ = json.Unmarshal(rawOpenQs, &openQs)
	notes := make([]StageBriefNote, 0)
	_ = json.Unmarshal(rawNotes, &notes)

	res.Handled = true
	res.OrderID = orderID
	res.OrderCode = orderCode

	// Helper to update order inside transaction + sync brief
	saveState := func(nextStage, nextQType, nextQKey, nextSummary string, nextSumVer int, nextConfirmed *int, syncBrief bool) error {
		tx, terr := s.pool.Begin(ctx)
		if terr != nil {
			return terr
		}
		defer tx.Rollback(ctx)
		fdB, _ := json.Marshal(formData)
		msB, _ := json.Marshal(missing)
		oqB, _ := json.Marshal(openQs)
		ntB, _ := json.Marshal(notes)
		_, uerr := tx.Exec(ctx, `
			UPDATE orders
			SET agent_stage = $2, form_data = $3, missing_fields = $4, open_questions = $5, brief_notes = $6,
			    last_question_type = $7, last_question_key = $8, summary_text = $9, summary_version = $10,
			    client_confirmed_summary_version = $11, updated_at = NOW()
			WHERE id = $1
		`, orderID, nextStage, fdB, msB, oqB, ntB, nextQType, nextQKey, nextSummary, nextSumVer, nextConfirmed)
		if uerr != nil {
			return uerr
		}
		if syncBrief {
			if berr := s.syncOrderBriefTx(ctx, tx, orderID, svcName, formData, notes, openQs, nextSummary, inboundMsgID); berr != nil {
				return berr
			}
		}
		return tx.Commit(ctx)
	}

	// Store attachment (if present) linked strictly to this order
	var savedAssetID uuid.UUID
	var savedAssetName string
	if att != nil {
		kind := "customer_input"
		workerVisible := true
		if orderStage == StageMenungguBayarDP || orderStage == StageMenungguVerifikasiOwner {
			kind = "payment_proof"
			workerVisible = false
		}
		if aid, fname, aerr := s.persistInboundAsset(ctx, orderID, att, workerVisible, kind); aerr == nil {
			savedAssetID = aid
			savedAssetName = fname
		}
	}

	// Flexible Service Switching before payment is verified:
	// Also allows switching away from a stale unpaid MENUNGGU_SETUJU_DP / MENUNGGU_BAYAR_DP order
	// AND automatically syncs any unpaid generic "Tugas Custom" (service_id IS NULL) draft to a matched catalog service!
	canSwitchStage := orderStage == StageSapaanAwal || orderStage == StageMenungguForm || orderStage == StageValidasiForm ||
		orderStage == StageMenungguSetujuDP || orderStage == StageMenungguBayarDP
	isGenericCustomDraft := resolvedSvcID == uuid.Nil || strings.EqualFold(strings.TrimSpace(orderTitle), "Tugas Custom")
	wantsSwitch := isExplicitServiceSwitch(trimmed) || isGenericCustomDraft
	if !wantsSwitch && (orderStage == StageMenungguSetujuDP || orderStage == StageMenungguBayarDP) {
		wantsSwitch = isStaleUnpaidSwitchIntent(trimmed)
	}
	if canSwitchStage && wantsSwitch && !(att != nil && hasValidPaymentProofPayload(att.PaymentProof)) {
		var hasActiveVer bool
		var ordPaySt string
		_ = s.pool.QueryRow(ctx, `SELECT COALESCE(payment_status,'unpaid') FROM orders WHERE id=$1`, orderID).Scan(&ordPaySt)
		_ = s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dp_verification_requests WHERE order_id=$1 AND status IN ('pending','verified'))`, orderID).Scan(&hasActiveVer)
		if ordPaySt == "unpaid" && !hasActiveVer {
			if newSvcID, newSvcCode, newSvcName, newSvcPrice, newRawFC, matched := s.matchBrandServiceForMessage(ctx, brandID, trimmed); matched && newSvcID != resolvedSvcID {
				resolvedSvcID = newSvcID
				svcCode = newSvcCode
				svcName = newSvcName
				netAmt = newSvcPrice
				fc = newRawFC
				formData = map[string]string{}
				missing = []string{}
				openQs = []StageOpenQuestion{}
				notes = []StageBriefNote{}
				summaryText = ""
				summaryVer = 0
				confirmedVer = nil
				_, _ = s.pool.Exec(ctx, `
					UPDATE invoices SET status = 'cancelled', updated_at = NOW()
					WHERE order_id = $1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
				`, orderID)
				_, _ = s.pool.Exec(ctx, `
					UPDATE orders
					SET service_id = $2, title = $3, total_amount = $4, net_amount = $4, remaining_amount = $4,
					    dp_percent = 0, dp_amount = 0, dp_offered_at = NULL, dp_offered_amount = NULL,
					    dp_qris_sent_at = NULL, dp_qris_message_id = '',
					    agent_stage = $5, form_data = '{}'::jsonb, missing_fields = '[]'::jsonb, open_questions = '[]'::jsonb,
					    brief_notes = '[]'::jsonb, summary_text = '', summary_version = 0, client_confirmed_summary_version = NULL,
					    last_question_type = 'offer_form', last_question_key = '', updated_at = NOW()
					WHERE id = $1
				`, orderID, newSvcID, newSvcName, newSvcPrice, StageSapaanAwal)
				// Fast-track: switching to upfront check service (CEK-*) with document already sent OR explicit QRIS request OR clear check order intent -> emit Dynamic QRIS immediately!
				hasDoc := s.hasRecentDocumentForConv(ctx, brandID, convID, att)
				if isUpfrontFullPaymentService(newSvcCode, newSvcName) {
					if newSvcPrice > 0 && (hasDoc || isPaymentDestinationRequest(trimmed) || isUpfrontCheckOrderIntent(trimmed) || isOrderIntent(trimmed)) {
						nID := newSvcID
						if qRes, qErr := s.issueUpfrontFullCheckQRISWithDoc(ctx, brandID, convID, orderID, orderCode, newSvcName, deviceID, waJID, newSvcPrice, hasDoc, &nID); qErr == nil {
							markEvent(orderID, "stage1_service_switched_upfront_qris")
							return qRes, nil
						}
					}
					_, _ = s.pool.Exec(ctx, `UPDATE orders SET last_question_type = 'offer_upfront_check', updated_at = NOW() WHERE id = $1`, orderID)
					fallback := fmt.Sprintf("Siap, Kak! Kita ganti ke %s ya (%s/dokumen) 😊 Boleh langsung kirim filenya atau kabari ya Kak kalau mau langsung kami kirim QRIS-nya.", newSvcName, formatRupiahID(newSvcPrice))
					swCtx := map[string]any{
						"stage":             StageSapaanAwal,
						"action":            "service_switched_upfront_check",
						"service_name":      newSvcName,
						"base_price_str":    formatRupiahID(newSvcPrice),
						"no_form":           true,
						"forbid_dp_or_qris": true,
						"instruction":       "Klien mengganti layanan ke layanan pengecekan service_name (TANPA form). Sambut perubahan singkat, sebutkan harga, dan minta langsung kirim file atau kabari untuk langsung kirim QRIS.",
					}
					if isCekAIOnlyService(newSvcCode, newSvcName) {
						swCtx["no_filter"] = true
						swCtx["instruction"] = "Klien mengganti layanan ke Cek AI service_name (TANPA form dan TANPA filter). Sambut perubahan singkat, sebutkan harga, DILARANG menawarkan form atau menanyakan filter/exclude daftar pustaka/kutipan, dan minta kirim file atau kabari untuk langsung kirim QRIS."
					}
					reply := s1Reply(swCtx, fallback)
					if autoSend {
						_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
					}
					markEvent(orderID, "stage1_service_switched")
					res.Stage = StageSapaanAwal
					res.ReplyText = reply
					res.Intent = "stage1_service_switched"
					return res, nil
				}
				fallback := fmt.Sprintf("Siap, Kak! Kita ganti ke %s ya (mulai %s). Mau langsung aku kirim form ordernya atau mau diskusi detailnya dulu, Kak?", newSvcName, formatRupiahID(newSvcPrice))
				reply := s1Reply(map[string]any{
					"stage":             StageSapaanAwal,
					"action":            "service_switched",
					"service_name":      newSvcName,
					"base_price_str":    formatRupiahID(newSvcPrice),
					"forbid_dp_or_qris": true,
					"instruction":       "Klien mengganti layanan ke service_name. Sambut perubahan dengan luwes, sebutkan harga mulai layanan baru, dan tawarkan mau kirim form atau bahas detail dulu. Jangan membahas layanan lama lagi.",
				}, fallback)
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				markEvent(orderID, "stage1_service_switched")
				res.Stage = StageSapaanAwal
				res.ReplyText = reply
				res.Intent = "stage1_service_switched"
				return res, nil
			}
		}
	}

	// Multi-file / double-order confirmation for unpaid upfront-check drafts (e.g. "Sama ini" / "2 file ka" -> "Iya"):
	if (orderStage == StageSapaanAwal || orderStage == StageMenungguBayarDP) && isUpfrontFullPaymentService(svcCode, svcNameLookup) {
		unitPrice := int64(0)
		if resolvedSvcID != uuid.Nil {
			_ = s.pool.QueryRow(ctx, `SELECT base_price FROM services WHERE id = $1`, resolvedSvcID).Scan(&unitPrice)
		}
		if unitPrice <= 0 {
			unitPrice = netAmt
		}
		baseSvcName := strings.TrimSpace(svcNameLookup)
		if baseSvcName == "" {
			baseSvcName = strings.TrimSpace(orderTitle)
		}

		// Case 1: Client confirmed the pending multi-file count -> emit 1 single Dynamic QRIS bubble with total!
		if lastQType == "confirm_multi_qty" && (isShortAffirmative(trimmed) || isDPApprovalAnswer(trimmed)) && !strings.Contains(trimmed, "?") {
			qty := 2
			if parsedQ, perr := strconv.Atoi(strings.TrimSpace(lastQKey)); perr == nil && parsedQ >= 2 && parsedQ <= 10 {
				qty = parsedQ
			}
			totalAmt := unitPrice * int64(qty)
			newTitle := fmt.Sprintf("%s (%d file)", baseSvcName, qty)
			_, _ = s.pool.Exec(ctx, `
				UPDATE orders
				SET title = $2, total_amount = $3, net_amount = $3, remaining_amount = GREATEST($3 - paid_amount, 0),
				    last_question_type = 'await_payment', last_question_key = '', updated_at = NOW()
				WHERE id = $1
			`, orderID, newTitle, totalAmt)
			hasDocNow := s.hasRecentDocumentForConv(ctx, brandID, convID, att)
			caption := fmt.Sprintf("Siap Kak, total %d file %s jadi %s ya 😊 Untuk pembayarannya di awal, silakan payment lewat QRIS ini dan langsung kirim filenya juga ya Kak.", qty, baseSvcName, formatRupiahID(totalAmt))
			if hasDocNow {
				caption = fmt.Sprintf("Siap Kak, total %d file %s jadi %s ya 😊 Untuk pembayarannya di awal, silakan payment lewat QRIS ini biar langsung masuk antrean.", qty, baseSvcName, formatRupiahID(totalAmt))
			}
			if qid, _, _, qerr := s.emitDPQRISWithCaptionOnce(ctx, brandID, convID, orderID, orderCode, deviceID, waJID, totalAmt, true, caption, true); qerr == nil {
				markEvent(orderID, "stage1_multi_qty_qris_sent")
				res.Stage = StageMenungguBayarDP
				res.QRISSent = true
				res.QRISAmount = totalAmt
				res.QRISMsgID = qid
				res.ReplyText = caption
				res.Intent = "stage1_multi_qty_qris_sent"
				return res, nil
			}
		}

		// Case 2: Client adds another file or states >=2 files before paying -> ask confirmation WITHOUT QRIS first!
		if lastQType != "confirm_multi_qty" && unitPrice > 0 {
			hasNewDocInBatch := false
			if att != nil && att.PaymentProof == nil {
				for _, ba := range att.BatchAttachments {
					if ba.InferredRole != "payment_proof" && (ba.MediaType == "document" || ba.DetectedKind == "pdf" || ba.DetectedKind == "docx" || ba.DetectedKind == "text") {
						hasNewDocInBatch = true
						break
					}
				}
			}
			explicitQty := parseExplicitFileQuantity(trimmed)
			if explicitQty >= 2 || isAdditionalFileOrReorderCue(trimmed) || (hasNewDocInBatch && orderStage == StageMenungguBayarDP) {
				curQty := 1
				if netAmt >= unitPrice && netAmt%unitPrice == 0 {
					curQty = int(netAmt / unitPrice)
				}
				newQty := explicitQty
				if newQty < 2 {
					newQty = curQty + 1
				}
				if newQty > 10 {
					newQty = 10
				}
				estTotal := unitPrice * int64(newQty)
				_, _ = s.pool.Exec(ctx, `
					UPDATE orders
					SET agent_stage = $2, last_question_type = 'confirm_multi_qty', last_question_key = $3, updated_at = NOW()
					WHERE id = $1
				`, orderID, StageSapaanAwal, strconv.Itoa(newQty))
				confirmMsg := fmt.Sprintf("Berarti Kakak pesan %d %s ya (total %s)?", newQty, baseSvcName, formatRupiahID(estTotal))
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, confirmMsg, "ai")
				}
				markEvent(orderID, "stage1_confirm_multi_qty")
				res.Stage = StageSapaanAwal
				res.ReplyText = confirmMsg
				res.Intent = "confirm_multi_qty"
				return res, nil
			}
		}
	}

	// Live conversational DP sync: if the previous outbound AI message already offered DP
	// OR client explicitly asked for QRIS on a fixed-price non-upfront service,
	// validate a rounded 20–30% DP amount via backend rules and transition cleanly into StageMenungguSetujuDP so QRIS is sent immediately!
	if (orderStage == StageSapaanAwal || orderStage == StageMenungguForm || orderStage == StageValidasiForm || orderStage == StageGaliKebutuhan) &&
		(isDPApprovalAnswer(trimmed) || isShortAffirmative(trimmed)) &&
		(!strings.Contains(trimmed, "?") || isPaymentDestinationRequest(trimmed)) {
		var prevOutbound string
		_ = s.pool.QueryRow(ctx, `
			SELECT COALESCE(body, '') FROM messages
			WHERE conversation_id = $1 AND direction = 'outbound'
			  AND ($2::timestamptz IS NULL OR sent_at >= $2)
			ORDER BY sent_at DESC LIMIT 1
		`, convID, resetAt).Scan(&prevOutbound)
		prevLower := strings.ToLower(prevOutbound)
		prevOfferedDP := lastQType == "confirm_dp" || (strings.Contains(prevLower, "dp") && (strings.Contains(prevLower, "lanjut dp") || strings.Contains(prevLower, "mau dp") || strings.Contains(prevLower, "ok dp") || strings.Contains(prevLower, "rp")))
		explicitQRIS := isPaymentDestinationRequest(trimmed) && !isUpfrontFullPaymentService(svcCode, svcNameLookup)
		if (prevOfferedDP || explicitQRIS) && dpQRISSentAt == nil && svcIsFixedPrice && netAmt > 0 {
			// Guard against stale DB service/price: if the AI's preceding summary explicitly names
			// a different active catalog service, synchronize the order before calculating DP!
			if sm := summaryServiceRe.FindStringSubmatch(prevOutbound); len(sm) >= 2 {
				extractedSvc := strings.TrimSpace(sm[1])
				if sumSvcID, _, sumSvcName, sumSvcPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, extractedSvc); matched && sumSvcID != resolvedSvcID {
					resolvedSvcID = sumSvcID
					svcName = sumSvcName
					netAmt = sumSvcPrice
					_, _ = s.pool.Exec(ctx, `
						UPDATE orders
						SET service_id = $2, title = $3, total_amount = $4, net_amount = $4,
						    remaining_amount = GREATEST($4 - paid_amount, 0), updated_at = NOW()
						WHERE id = $1
					`, orderID, sumSvcID, sumSvcName, sumSvcPrice)
				}
			}
			dpAmt, dpPct, _, needsOwner, _ := resolveDPForService(svcCode, svcNameLookup, netAmt, brandPaySettings)
			if !needsOwner && dpAmt > 0 {
				if _, uerr := s.pool.Exec(ctx, `
					UPDATE orders
					SET agent_stage = $2, status = 'awaiting_initial_payment',
					    dp_percent = $3, dp_amount = $4, dp_offered_amount = $4,
					    dp_offered_at = COALESCE(dp_offered_at, NOW()),
					    last_question_type = 'confirm_dp', updated_at = NOW()
					WHERE id = $1
				`, orderID, StageMenungguSetujuDP, dpPct, dpAmt); uerr == nil {
					orderStage = StageMenungguSetujuDP
					dpOfferedAmt = &dpAmt
					lastQType = "confirm_dp"
				}
			}
		}
	}

	// --- STAGE MACHINE ---
	switch orderStage {
	case StageSapaanAwal:
		// Fast-track upfront check service (CEK-*) once client already sent their file OR explicitly asks for QRIS OR expresses check order intent -> emit Dynamic QRIS right away!
		hasDoc := s.hasRecentDocumentForConv(ctx, brandID, convID, att)
		isUpfrontCheck := isUpfrontFullPaymentService(svcCode, svcNameLookup)
		if isUpfrontCheck && netAmt > 0 && lastQType != "confirm_multi_qty" &&
			(hasDoc || isPaymentDestinationRequest(trimmed) || isUpfrontCheckOrderIntent(trimmed) || isOrderIntent(trimmed) ||
				(isShortAffirmative(trimmed) && (lastQType == "offer_upfront_check" || lastQType == "offer_form"))) {
			var sPtr *uuid.UUID
			if resolvedSvcID != uuid.Nil {
				sid := resolvedSvcID
				sPtr = &sid
			}
			if qRes, qErr := s.issueUpfrontFullCheckQRISWithDoc(ctx, brandID, convID, orderID, orderCode, svcName, deviceID, waJID, netAmt, hasDoc, sPtr); qErr == nil {
				markEvent(orderID, "stage1_upfront_qris_sent")
				return qRes, nil
			}
		}
		if isUpfrontCheck {
			// Follow-up question on upfront check service (e.g. "Cek AI ada filternya nggak?" or "Berapa lama?") -> answer cleanly WITHOUT form or Turnitin filter wording.
			fallback := fmt.Sprintf("Untuk %s harganya %s/dokumen ya Kak. Kalau mau lanjut boleh langsung kirim filenya atau kabari ya Kak, nanti langsung kami kirim QRIS-nya.", svcName, formatRupiahID(netAmt))
			infoCtx := map[string]any{
				"stage":             StageSapaanAwal,
				"action":            "answer_upfront_check_info",
				"service_name":      svcName,
				"base_price_str":    formatRupiahID(netAmt),
				"no_form":           true,
				"forbid_dp_or_qris": true,
				"instruction":       "Jawab pertanyaan klien terkait layanan pengecekan secara singkat & ramah. DILARANG menawarkan form pemesanan. Sampaikan kalau mau lanjut bisa langsung kirim file atau kabari untuk langsung dikirim QRIS-nya.",
			}
			if isCekAIOnlyService(svcCode, svcNameLookup) {
				fallback = fmt.Sprintf("Untuk %s tidak ada filter ya Kak, langsung dicek utuh dari filenya (Rp%s). Kalau mau lanjut boleh langsung kirim filenya atau kabari ya Kak, nanti langsung kami kirim QRIS-nya.", svcName, strings.TrimPrefix(formatRupiahID(netAmt), "Rp"))
				infoCtx["no_filter"] = true
				infoCtx["instruction"] = "Layanan ini Cek AI (TANPA form dan TANPA filter). Jawab pertanyaan klien secara singkat & ramah. Jika klien tanya filter/exclude dapus, jelaskan bahwa Cek AI tidak ada filternya jadi langsung dicek saja. DILARANG menawarkan form pemesanan dan DILARANG menanyakan filter."
			}
			reply := s1Reply(infoCtx, fallback)
			_ = saveState(StageSapaanAwal, "offer_upfront_check", "", summaryText, summaryVer, nil, false)
			if autoSend {
				if qid, qsent := s.emitQRISIfPaymentDirective(ctx, brandID, convID, custID, deviceID, waJID, reply); qsent {
					markEvent(orderID, "stage1_info_qris_sent")
					res.Stage = StageMenungguBayarDP
					res.QRISSent = true
					res.QRISMsgID = qid
					res.ReplyText = reply
					return res, nil
				}
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_info_reply")
			res.Stage = StageSapaanAwal
			res.ReplyText = reply
			return res, nil
		}
		// If client sent form content directly or explicitly wants to order
		merged, parsedAny := parseFormSubmission(trimmed, formData, fc, att != nil, savedAssetName)
		if parsedAny {
			formData = merged
			missing = validateRequiredFields(formData, fc)
			if len(missing) > 0 {
				fallback := formatMissingFieldsPrompt(formData, missing, fc)
				reply := s1Reply(map[string]any{
					"stage":             StageValidasiForm,
					"action":            "ask_missing_fields",
					"service_name":      svcName,
					"present_data":      formData,
					"missing_fields":    missing,
					"forbid_dp_or_qris": true,
					"instruction":       "Sebutkan data yang sudah ada secara singkat dan minta HANYA missing_fields secara natural & ramah. Jangan tawarkan DP.",
				}, fallback)
				_ = saveState(StageValidasiForm, "form_missing", strings.Join(missingLabelsToKeys(missing, fc), ","), summaryText, summaryVer, nil, false)
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
				markEvent(orderID, "stage1_form_missing")
				res.Stage = StageValidasiForm
				res.ReplyText = reply
				return res, nil
			}
			// Form complete immediately -> enter GALI_KEBUTUHAN (do NOT offer DP!)
			orderStage = StageGaliKebutuhan
			goto galiKebutuhan
		}
		prevOfferedForm := false
		if lastQType == "" && isShortAffirmative(trimmed) {
			var prevOut string
			_ = s.pool.QueryRow(ctx, `
				SELECT COALESCE(body, '') FROM messages
				WHERE conversation_id = $1 AND direction = 'outbound'
				  AND ($2::timestamptz IS NULL OR sent_at >= $2)
				ORDER BY sent_at DESC LIMIT 1
			`, convID, resetAt).Scan(&prevOut)
			if strings.Contains(strings.ToLower(prevOut), "form") {
				prevOfferedForm = true
			}
		}
		if isOrderIntent(trimmed) || (isShortAffirmative(trimmed) && (lastQType == "offer_form" || prevOfferedForm)) {
			_, caption, _ := s.sendOutboundStageForm(ctx, brandID, convID, deviceID, waJID, fc, autoSend)
			_ = saveState(StageMenungguForm, "await_form", "", summaryText, summaryVer, nil, false)
			markEvent(orderID, "stage1_form_sent")
			res.Stage = StageMenungguForm
			res.ReplyText = caption
			res.Intent = "stage1_form_sent"
			return res, nil
		}
		// Still asking questions -> answer briefly & ask if ready to fill form
		fallback := fmt.Sprintf("Boleh, Kak. Untuk %s, harganya mulai %s. Kalau cocok, mau lanjut isi formnya, Kak?", strings.ToLower(svcName), formatRupiahID(netAmt))
		reply := s1Reply(map[string]any{
			"stage":             StageSapaanAwal,
			"action":            "answer_info_offer_form",
			"service_name":      svcName,
			"base_price_str":    formatRupiahID(netAmt),
			"forbid_dp_or_qris": true,
			"instruction":       "Jawab pertanyaan klien secara luwes sesuai katalog, riwayat chat, & KB brand ini (jangan mengulang balasan sebelumnya). Kalau klien tampak minat, tawarkan apakah mau lanjut isi form.",
		}, fallback)
		_ = saveState(StageSapaanAwal, "offer_form", "", summaryText, summaryVer, nil, false)
		if autoSend {
			if qid, qsent := s.emitQRISIfPaymentDirective(ctx, brandID, convID, custID, deviceID, waJID, reply); qsent {
				markEvent(orderID, "stage1_info_qris_sent")
				res.Stage = StageMenungguBayarDP
				res.QRISSent = true
				res.QRISMsgID = qid
				res.ReplyText = reply
				return res, nil
			}
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		markEvent(orderID, "stage1_info_reply")
		res.Stage = StageSapaanAwal
		res.ReplyText = reply
		return res, nil

	case StageMenungguForm, StageValidasiForm:
		// If client sends just a greeting/ping ("Hallo kak", "Kak", "P"), reply warmly & flexibly instead of robotically dumping missing fields.
		if isSimpleGreetingOrPing(trimmed) {
			fallback := fmt.Sprintf("Halo, Kak! Ada yang mau ditanyakan dulu atau butuh bantuan untuk order %s-nya, Kak?", svcName)
			reply := s1Reply(map[string]any{
				"stage":             orderStage,
				"action":            "flexible_greeting_checkin",
				"service_name":      svcName,
				"present_data":      formData,
				"missing_fields":    missing,
				"forbid_dp_or_qris": true,
				"instruction":       "Klien hanya menyapa/memanggil ('halo kak', 'kak', dll.). Balas dengan sapaan hangat & santai, tanyakan ada yang bisa dibantu — jangan langsung menodong daftar field form yang kurang kecuali sangat halus.",
			}, fallback)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_greeting_checkin")
			res.Stage = orderStage
			res.ReplyText = reply
			res.Intent = "stage1_greeting_checkin"
			return res, nil
		}
		merged, _ := parseFormSubmission(trimmed, formData, fc, att != nil, savedAssetName)
		formData = merged
		missing = validateRequiredFields(formData, fc)
		if len(missing) > 0 {
			fallback := formatMissingFieldsPrompt(formData, missing, fc)
			reply := s1Reply(map[string]any{
				"stage":             StageValidasiForm,
				"action":            "ask_missing_fields",
				"service_name":      svcName,
				"present_data":      formData,
				"missing_fields":    missing,
				"forbid_dp_or_qris": true,
				"instruction":       "Tanggapi pesan klien secara natural sesuai riwayat chat. Sebutkan data yang sudah ada secara singkat dan minta HANYA missing_fields bila relevan. Jangan kaku dan jangan tawarkan DP.",
			}, fallback)
			_ = saveState(StageValidasiForm, "form_missing", strings.Join(missingLabelsToKeys(missing, fc), ","), summaryText, summaryVer, nil, false)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_form_missing")
			res.Stage = StageValidasiForm
			res.ReplyText = reply
			return res, nil
		}
		// All required fields complete -> MUST enter GALI_KEBUTUHAN (NEVER offer DP here!)
		orderStage = StageGaliKebutuhan
		goto galiKebutuhan

	case StageGaliKebutuhan:
		goto galiKebutuhan

	case StageMenungguHargaOwner:
		reply := "Sebentar ya Kak, biayanya masih kami cek ke tim dulu biar pas sesuai detail tugasnya."
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		markEvent(orderID, "stage1_waiting_owner_price")
		res.Stage = StageMenungguHargaOwner
		res.ReplyText = reply
		res.Intent = "stage1_waiting_owner_price"
		return res, nil

	case StageMenungguSetujuDP:
		fullUpfront := dpPercent == 100 || isUpfrontFullPaymentService(svcCode, svcNameLookup)
		minDP := int64(0)
		if dpOfferedAmt != nil && *dpOfferedAmt > 0 {
			minDP = *dpOfferedAmt
		}
		var payOv clientPaymentOverride
		if !fullUpfront && minDP > 0 {
			payOv = parseClientPaymentOverride(trimmed, netAmt, minDP)
		}
		if payOv.Kind == "dp_too_low" {
			fallback := fmt.Sprintf("Maaf Kak, untuk pesanan ini minimal DP-nya %s ya. Kalau mau DP lebih besar atau langsung lunas %s juga bisa banget 😊 Mau lanjut di nominal berapa, Kak?",
				formatRupiahID(minDP), formatRupiahID(netAmt))
			reply := s1Reply(map[string]any{
				"stage":               StageMenungguSetujuDP,
				"action":              "reject_dp_below_minimum",
				"min_dp_amount_str":   formatRupiahID(minDP),
				"full_amount_str":     formatRupiahID(netAmt),
				"requested_amount":    formatRupiahID(payOv.RequestedAmount),
				"instruction":         "Tolak dengan sopan nominal DP di bawah min_dp_amount_str. Sampaikan bahwa klien bisa DP lebih besar dari minimal atau langsung lunas sebesar full_amount_str.",
			}, fallback)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_dp_below_min_rejected")
			res.Stage = StageMenungguSetujuDP
			res.ReplyText = reply
			res.Intent = "dp_too_low"
			return res, nil
		}

		// If client adds a new requirement/change before agreeing to DP -> invalidate confirmation & go back to GALI_KEBUTUHAN!
		if payOv.Kind == "" && !isDPApprovalAnswer(trimmed) && isSubstantiveNewRequirement(trimmed) && !strings.Contains(trimmed, "?") {
			notes = append(notes, StageBriefNote{
				Text:           trimmed,
				SourceMsgID:    inboundMsgID,
				AttachmentID:   uuidOrEmpty(savedAssetID),
				AttachmentName: savedAssetName,
				Scope:          trimmed,
				CreatedAt:      time.Now().UTC().Format(time.RFC3339),
			})
			newVer := summaryVer + 1
			newSum := buildStageSummary(svcName, formData, notes, fc)
			fallback := fmt.Sprintf("Siap, Kak. Perubahan/tambahannya sudah kami catat ya. Jadi ringkasan terbaru: %s. Ada tambahan lain, Kak?", newSum)
			reply := s1Reply(map[string]any{
				"stage":             StageGaliKebutuhan,
				"action":            "requirement_changed_resummarize",
				"summary_text":      newSum,
				"forbid_dp_or_qris": true,
				"instruction":       "Konfirmasi perubahan/tambahan baru, rangkum summary_text terbaru, dan tanyakan apakah ada tambahan lain. Jangan tawarkan DP dulu.",
			}, fallback)
			// Reset DP offer metadata so updated brief must be re-confirmed before any new DP offer!
			_, _ = s.pool.Exec(ctx, `UPDATE orders SET dp_offered_at=NULL, dp_offered_amount=NULL, dp_offer_event_id='', status='draft' WHERE id=$1`, orderID)
			_ = saveState(StageGaliKebutuhan, "confirm_summary", "summary", newSum, newVer, nil, true)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_requirement_changed_reset_dp")
			res.Stage = StageGaliKebutuhan
			res.ReplyText = reply
			return res, nil
		}
		if payOv.Kind == "" && strings.Contains(trimmed, "?") && !isPaymentDestinationRequest(trimmed) {
			dpLabel := "sesuai nominal yang disepakati"
			if dpOfferedAmt != nil && *dpOfferedAmt > 0 {
				dpLabel = formatRupiahID(*dpOfferedAmt)
			}
			fallback := fmt.Sprintf("Benar, Kak. Untuk pesanan ini DP-nya %s, dan sisanya dibayar setelah tugasnya selesai. Kalau oke, kami kirimkan QRIS-nya ya, Kak?", dpLabel)
			instr := "Jawab pertanyaan klien terkait DP dengan exact_dp_amount_str dan jelaskan sisa dibayar setelah selesai. Jangan kirim QRIS dulu."
			if fullUpfront {
				fallback = fmt.Sprintf("Benar Kak, untuk layanan pengecekan pembayarannya di awal ya sebesar %s. Kalau oke, langsung kami kirim QRIS-nya ya Kak.", dpLabel)
				instr = "Jawab pertanyaan klien dengan ramah bahwa untuk jasa pengecekan pembayarannya di awal sebesar exact_dp_amount_str (jangan pakai frasa kaku 'wajib lunas di awal'). Jangan kirim QRIS dulu."
			}
			reply := s1Reply(map[string]any{
				"stage":               StageMenungguSetujuDP,
				"action":              "answer_dp_question",
				"exact_dp_amount_str": dpLabel,
				"instruction":         instr,
			}, fallback)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_dp_question")
			res.Stage = StageMenungguSetujuDP
			res.ReplyText = reply
			return res, nil
		}
		if payOv.Kind == "" && !isDPApprovalAnswer(trimmed) {
			reply := "Oke, Kak. Kalau nominal DP-nya sudah cocok, kabari kami ya biar langsung kami kirimkan QRIS-nya."
			if fullUpfront {
				reply = "Oke Kak, kalau nominal pelunasan awalnya sudah cocok, kabari kami ya biar langsung kami kirim QRIS-nya."
			}
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_dp_wait_approval")
			res.Stage = StageMenungguSetujuDP
			res.ReplyText = reply
			return res, nil
		}

		// Client APPROVED DP / full upfront (or requested custom higher DP / lunas) -> lock atomically, create/reuse invoice, send Dynamic QRIS once!
		tx, terr := s.pool.Begin(ctx)
		if terr != nil {
			return res, terr
		}
		var lockedStage string
		var lockedDPAmt *int64
		var lockedQRISSentAt *time.Time
		if qerr := tx.QueryRow(ctx, `
			SELECT agent_stage, dp_offered_amount, dp_qris_sent_at
			FROM orders WHERE id = $1 FOR UPDATE
		`, orderID).Scan(&lockedStage, &lockedDPAmt, &lockedQRISSentAt); qerr != nil {
			_ = tx.Rollback(ctx)
			return res, qerr
		}
		if lockedStage != StageMenungguSetujuDP || lockedDPAmt == nil || *lockedDPAmt <= 0 || lockedQRISSentAt != nil {
			_ = tx.Rollback(ctx)
			res.Stage = lockedStage
			markEvent(orderID, "stage1_qris_already_sent_or_invalid")
			return res, nil
		}
		dpAmt := *lockedDPAmt
		if payOv.Kind == "full" || payOv.Kind == "custom_dp" {
			dpAmt = payOv.RequestedAmount
			fullUpfront = (payOv.Kind == "full")
			_, _ = tx.Exec(ctx, `
				UPDATE orders SET dp_offered_amount=$2, dp_amount=$2, dp_percent=$3, updated_at=NOW() WHERE id=$1
			`, orderID, dpAmt, payOv.RequestedPercent)
		}
		invType := "dp"
		invPrefix := "INV-DP"
		if fullUpfront {
			invType = "full"
			invPrefix = "INV-FULL"
		}
		// Cancel older unpaid dp/full invoices whose nominal or type differs from the selected option.
		_, _ = tx.Exec(ctx, `
			UPDATE invoices SET status='cancelled', updated_at=NOW()
			WHERE order_id=$1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
			  AND (amount <> $2 OR invoice_type <> $3)
		`, orderID, dpAmt, invType)
		var invID uuid.UUID
		var invCode string
		if ierr := tx.QueryRow(ctx, `
			SELECT id, invoice_code FROM invoices
			WHERE order_id = $1 AND invoice_type = $2 AND amount = $3 AND status IN ('created','pending')
			LIMIT 1
		`, orderID, invType, dpAmt).Scan(&invID, &invCode); ierr != nil {
			invID = uuid.New()
			invCode = fmt.Sprintf("%s-%s", invPrefix, strings.ToUpper(invID.String()[:6]))
			payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
			exp := time.Now().UTC().Add(24 * time.Hour)
			if _, perr := tx.Exec(ctx, `
				INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
				VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending',$7,$8,$9)
			`, invID, brandID, orderID, invCode, invType, dpAmt, "qris_manual_acc", payURL, exp); perr != nil {
				_ = tx.Rollback(ctx)
				return res, perr
			}
		}
		// Mark QRIS sending atomically so duplicate events cannot emit 2 QRIS cards.
		now := time.Now().UTC()
		_, _ = tx.Exec(ctx, `
			UPDATE orders SET agent_stage = $2, dp_qris_sent_at = $3, updated_at = NOW() WHERE id = $1
		`, orderID, StageMenungguBayarDP, now)
		if cerr := tx.Commit(ctx); cerr != nil {
			return res, cerr
		}

		qrisMsgID, qerr := s.sendOutboundStageQRIS(ctx, convID, deviceID, waJID, orderID, orderCode, invCode, brandID, dpAmt)
		if qerr != nil {
			// Roll back stage so owner/retry can re-send cleanly
			_, _ = s.pool.Exec(ctx, `UPDATE orders SET agent_stage=$2, dp_qris_sent_at=NULL WHERE id=$1`, orderID, StageMenungguSetujuDP)
			return res, qerr
		}
		_, _ = s.pool.Exec(ctx, `UPDATE orders SET dp_qris_message_id=$2 WHERE id=$1`, orderID, qrisMsgID)
		markEvent(orderID, "stage1_qris_sent")
		res.Stage = StageMenungguBayarDP
		res.QRISSent = true
		res.QRISAmount = dpAmt
		res.QRISMsgID = qrisMsgID
		if fullUpfront {
			res.ReplyText = fmt.Sprintf("Ini QRIS untuk pembayaran lunas %s ya Kak. Kalau sudah bayar, kabari kami ya.", formatRupiahID(dpAmt))
		} else {
			res.ReplyText = fmt.Sprintf("Ini QRIS untuk DP %s, Kak. Kalau sudah bayar, kabari kami, ya.", formatRupiahID(dpAmt))
		}
		return res, nil

	case StageMenungguBayarDP:
		hasValidProof := att != nil && hasValidPaymentProofPayload(att.PaymentProof)
		if !hasValidProof && !isPaymentReportMessage(trimmed, att != nil) {
			// Allow client to upgrade from DP -> higher DP or full upfront even AFTER initial QRIS was sent (if still unpaid)!
			minDP := int64(0)
			if dpOfferedAmt != nil && *dpOfferedAmt > 0 {
				minDP = *dpOfferedAmt
			}
			if minDP > 0 {
				payOv := parseClientPaymentOverride(trimmed, netAmt, minDP)
				if payOv.Kind == "dp_too_low" {
					reply := fmt.Sprintf("Maaf Kak, untuk pesanan ini minimal DP-nya %s ya, jadi QRIS sebelumnya masih bisa dipakai 😊 Kalau mau DP lebih besar atau langsung lunas %s, kabari kami saja ya Kak.",
						formatRupiahID(minDP), formatRupiahID(netAmt))
					if autoSend {
						_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
					}
					markEvent(orderID, "stage1_dp_upgrade_below_min")
					res.Stage = StageMenungguBayarDP
					res.ReplyText = reply
					res.Intent = "dp_too_low"
					return res, nil
				}
				if (payOv.Kind == "full" || payOv.Kind == "custom_dp") && payOv.RequestedAmount != minDP {
					tx, terr := s.pool.Begin(ctx)
					if terr != nil {
						return res, terr
					}
					var lockedStage string
					var hasVerReq bool
					if qerr := tx.QueryRow(ctx, `SELECT agent_stage FROM orders WHERE id = $1 FOR UPDATE`, orderID).Scan(&lockedStage); qerr != nil {
						_ = tx.Rollback(ctx)
						return res, qerr
					}
					_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dp_verification_requests WHERE order_id=$1 AND status IN ('pending','verified'))`, orderID).Scan(&hasVerReq)
					if lockedStage == StageMenungguBayarDP && !hasVerReq {
						newAmt := payOv.RequestedAmount
						isFull := payOv.Kind == "full"
						invType := "dp"
						invPrefix := "INV-DP"
						if isFull {
							invType = "full"
							invPrefix = "INV-FULL"
						}
						_, _ = tx.Exec(ctx, `
							UPDATE invoices SET status='cancelled', updated_at=NOW()
							WHERE order_id=$1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
						`, orderID)
						invID := uuid.New()
						invCode := fmt.Sprintf("%s-%s", invPrefix, strings.ToUpper(invID.String()[:6]))
						payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
						exp := time.Now().UTC().Add(24 * time.Hour)
						if _, perr := tx.Exec(ctx, `
							INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
							VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending',$7,$8,$9)
						`, invID, brandID, orderID, invCode, invType, newAmt, "qris_manual_acc", payURL, exp); perr != nil {
							_ = tx.Rollback(ctx)
							return res, perr
						}
						now := time.Now().UTC()
						_, _ = tx.Exec(ctx, `
							UPDATE orders SET dp_offered_amount=$2, dp_amount=$2, dp_percent=$3, dp_qris_sent_at=$4, updated_at=NOW() WHERE id=$1
						`, orderID, newAmt, payOv.RequestedPercent, now)
						if cerr := tx.Commit(ctx); cerr != nil {
							return res, cerr
						}
						qrisMsgID, qerr := s.sendOutboundStageQRIS(ctx, convID, deviceID, waJID, orderID, orderCode, invCode, brandID, newAmt)
						if qerr != nil {
							return res, qerr
						}
						_, _ = s.pool.Exec(ctx, `UPDATE orders SET dp_qris_message_id=$2 WHERE id=$1`, orderID, qrisMsgID)
						markEvent(orderID, "stage1_qris_upgraded")
						res.Stage = StageMenungguBayarDP
						res.QRISSent = true
						res.QRISAmount = newAmt
						res.QRISMsgID = qrisMsgID
						if isFull {
							res.ReplyText = fmt.Sprintf("Siap Kak, ini QRIS baru untuk pembayaran lunas %s ya. Kalau sudah bayar, kabari kami ya.", formatRupiahID(newAmt))
						} else {
							res.ReplyText = fmt.Sprintf("Siap Kak, ini QRIS baru untuk DP %s ya. Kalau sudah bayar, kabari kami ya.", formatRupiahID(newAmt))
						}
						return res, nil
					}
					_ = tx.Rollback(ctx)
				}
			}

			// In MENUNGGU_BAYAR_DP, enforce 1x-only QRIS per order:
			// emit QRIS ONLY if dp_qris_sent_at IS NULL OR client explicitly asks to resend QRIS/QR.
			// Routine follow-ups ("oke", "siap", "kesini langsung kak?", "ada qr kak?") after QRIS was already sent
			// must NEVER send duplicate QRIS cards.
			if dpQRISSentAt == nil && (isPaymentDestinationRequest(trimmed) || isDPApprovalAnswer(trimmed)) || isExplicitQRISResendRequest(trimmed) {
				if resolvedSvcID == uuid.Nil || strings.EqualFold(strings.TrimSpace(orderTitle), "Tugas Custom") {
					if mRows, merr := s.pool.Query(ctx, `
						SELECT COALESCE(body, '') FROM messages
						WHERE conversation_id = $1 AND direction = 'inbound'
						  AND sent_at >= NOW() - interval '60 minutes'
						  AND ($2::timestamptz IS NULL OR sent_at >= $2)
						ORDER BY sent_at DESC LIMIT 5
					`, convID, resetAt); merr == nil {
						var recentBodies []string
						for mRows.Next() {
							var rb string
							if mRows.Scan(&rb) == nil && strings.TrimSpace(rb) != "" {
								recentBodies = append(recentBodies, rb)
							}
						}
						mRows.Close()
						for _, rb := range recentBodies {
							if rSvcID, rSvcCode, rSvcName, rSvcPrice, _, matched := s.matchBrandServiceForMessage(ctx, brandID, rb); matched && rSvcPrice > 0 {
								resolvedSvcID = rSvcID
								svcCode = rSvcCode
								svcName = rSvcName
								orderTitle = rSvcName
								netAmt = rSvcPrice
								_, _ = s.pool.Exec(ctx, `
									UPDATE orders
									SET service_id = $2, title = $3, total_amount = $4, net_amount = $4,
									    remaining_amount = GREATEST($4 - paid_amount, 0), updated_at = NOW()
									WHERE id = $1 AND is_recorded = FALSE AND payment_status = 'unpaid'
								`, orderID, rSvcID, rSvcName, rSvcPrice)
								if isUpfrontFullPaymentService(rSvcCode, rSvcName) {
									_, _ = s.pool.Exec(ctx, `
										UPDATE invoices SET invoice_type = 'full', amount = $2, updated_at = NOW()
										WHERE order_id = $1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
									`, orderID, rSvcPrice)
								}
								break
							}
						}
					}
				}
				var invCode string
				var invAmt int64
				qerr := s.pool.QueryRow(ctx, `
					SELECT invoice_code, amount FROM invoices
					WHERE order_id = $1 AND invoice_type IN ('dp','full') AND status IN ('created','pending')
					ORDER BY created_at DESC LIMIT 1
				`, orderID).Scan(&invCode, &invAmt)
				if qerr != nil || invAmt <= 0 {
					invAmt = netAmt
					if dpOfferedAmt != nil && *dpOfferedAmt > 0 {
						invAmt = *dpOfferedAmt
					}
					if invAmt > 0 {
						invType := "dp"
						invPrefix := "INV-DP"
						if invAmt >= netAmt && netAmt > 0 {
							invType = "full"
							invPrefix = "INV-FULL"
						}
						invID := uuid.New()
						invCode = fmt.Sprintf("%s-%s", invPrefix, strings.ToUpper(invID.String()[:6]))
						payURL := fmt.Sprintf("http://127.0.0.1:%d/pay-sim/%s", s.cfg.Port, invCode)
						exp := time.Now().UTC().Add(24 * time.Hour)
						_, _ = s.pool.Exec(ctx, `
							INSERT INTO invoices (id, brand_id, order_id, invoice_code, invoice_type, amount, currency, status, provider, payment_url, expires_at)
							VALUES ($1,$2,$3,$4,$5,$6,'IDR','pending','qris_manual_acc',$7,$8)
						`, invID, brandID, orderID, invCode, invType, invAmt, payURL, exp)
					}
				}
				if invCode != "" && invAmt > 0 {
					if qrisMsgID, qSendErr := s.sendOutboundStageQRIS(ctx, convID, deviceID, waJID, orderID, orderCode, invCode, brandID, invAmt); qSendErr == nil {
						_, _ = s.pool.Exec(ctx, `UPDATE orders SET dp_qris_sent_at=NOW(), dp_qris_message_id=$2, updated_at=NOW() WHERE id=$1`, orderID, qrisMsgID)
						markEvent(orderID, "stage1_qris_resent")
						res.Stage = StageMenungguBayarDP
						res.QRISSent = true
						res.QRISAmount = invAmt
						res.QRISMsgID = qrisMsgID
						if strings.HasPrefix(strings.ToUpper(invCode), "INV-FULL-") {
							res.ReplyText = fmt.Sprintf("Ini QRIS untuk pembayaran lunas %s ya Kak. Kalau sudah bayar, kabari kami ya.", formatRupiahID(invAmt))
						} else {
							res.ReplyText = fmt.Sprintf("Ini QRIS untuk DP %s, Kak. Kalau sudah bayar, kabari kami, ya.", formatRupiahID(invAmt))
						}
						res.Intent = "stage1_qris_resent"
						return res, nil
					}
				}
			}

			reply := s1Reply(map[string]any{
				"stage":       StageMenungguBayarDP,
				"action":      "waiting_for_payment",
				"instruction": "Balas secara ramah & fleksibel sesuai pesan klien (jangan kaku). Ingatkan dengan halus bahwa kami menunggu kabar/bukti transfer DP setelah pembayaran selesai. DILARANG mengonfirmasi pembayaran berhasil.",
			}, "Baik Kak, kami tunggu kabar pembayarannya ya. Kalau sudah bayar, kabari kami saja.")
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_waiting_payment")
			res.Stage = StageMenungguBayarDP
			res.ReplyText = reply
			return res, nil
		}

		// Client reported payment -> NEVER mark paid! Create pending owner verification request + notify owner WA with proof image & Vision data!
		var invID uuid.UUID
		var invCode string
		var expectedAmt int64
		if qerr := s.pool.QueryRow(ctx, `
			SELECT id, invoice_code, amount FROM invoices
			WHERE order_id = $1 AND invoice_type IN ('dp', 'full') AND status IN ('created','pending')
			ORDER BY created_at DESC LIMIT 1
		`, orderID).Scan(&invID, &invCode, &expectedAmt); qerr != nil {
			return res, fmt.Errorf("invoice DP tidak ditemukan untuk pesanan %s", orderCode)
		}

		var proof *paymentProofAlertPayload
		hasProofImg := false
		if att != nil {
			proof = att.PaymentProof
			hasProofImg = hasValidPaymentProofPayload(proof)
			for _, ba := range att.BatchAttachments {
				_, _ = s.pool.Exec(ctx, `UPDATE chat_attachments SET linked_order_id = $2, updated_at = NOW() WHERE id = $1 AND linked_order_id IS NULL`, ba.ID, orderID)
			}
		}
		gcfg := s.loadGlobalSettings(ctx)
		ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
		verID := uuid.New()
		_, _ = s.pool.Exec(ctx, `
			INSERT INTO dp_verification_requests (
				id, brand_id, order_id, conversation_id, invoice_id, expected_amount, payment_ref, owner_phone_snapshot, status
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending')
			ON CONFLICT (invoice_id) WHERE status = 'pending' DO NOTHING
		`, verID, brandID, orderID, convID, invID, expectedAmt, savedAssetName, ownerPhone)

		_, _ = s.pool.Exec(ctx, `
			UPDATE orders SET agent_stage=$2, payment_reported_at=NOW(), updated_at=NOW() WHERE id=$1
		`, orderID, StageMenungguVerifikasiOwner)

		// Send a single brief "kami cek dulu pembayarannya" ack for both screenshot proofs and text payment reports (deduped within 3m).
		// Never confirm payment success before Owner replies ACC.
		reply := ""
		if !s.hasRecentPaymentCheckAck(ctx, convID) {
			if hasProofImg {
				reply = paymentProofCheckAckMessage
			} else {
				reply = s1Reply(map[string]any{
					"stage":       StageMenungguVerifikasiOwner,
					"action":      "payment_reported_waiting_owner_acc",
					"instruction": "Balas singkat dan sopan bahwa pembayaran sedang dicek tim. DILARANG mengonfirmasi pembayaran berhasil.",
				}, "Terima kasih, Kak. Kami cek dulu pembayarannya, ya.")
			}
			if autoSend && strings.TrimSpace(reply) != "" {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
		}
		notifyDev, notifyMsgID, nerr := s.sendOwnerPaymentVerificationAlert(ctx, ownerPaymentAlertParams{
			BrandID: brandID, OrderID: orderID, ConvID: convID, InvID: invID,
			OrderCode: orderCode, InvCode: invCode, DeviceID: deviceID,
			Amount: expectedAmt, PaymentRef: savedAssetName, Proof: proof,
		})
		slog.Info("stage1.payment_verification_owner_notified",
			"conversation_id", convID, "order_id", orderID, "order_code", orderCode,
			"invoice_code", invCode, "amount", expectedAmt, "owner_msg_id", notifyMsgID,
			"has_proof_image", proof != nil && len(proof.ImageBytes) > 0, "err", nerr)
		if nerr != nil {
			_, _ = s.pool.Exec(ctx, `
				UPDATE dp_verification_requests SET status='failed', notify_device_id=$2, last_error=$3, updated_at=NOW()
				WHERE invoice_id=$1 AND status='pending'
			`, invID, notifyDev, nerr.Error())
		} else {
			_, _ = s.pool.Exec(ctx, `
				UPDATE dp_verification_requests SET notify_device_id=$2, notify_gateway_message_id=$3, updated_at=NOW()
				WHERE invoice_id=$1 AND status='pending'
			`, invID, notifyDev, notifyMsgID)
			var pendingVerID uuid.UUID
			if qerr := s.pool.QueryRow(ctx, `SELECT id FROM dp_verification_requests WHERE invoice_id=$1 AND status='pending' LIMIT 1`, invID).Scan(&pendingVerID); qerr == nil && pendingVerID != uuid.Nil {
				s.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
					SourceType:             "dp_verification",
					SourceID:               &pendingVerID,
					BrandID:                &brandID,
					ConversationID:         &convID,
					OwnerPhone:             ownerPhone,
					DeviceID:               notifyDev,
					NotifyGatewayMessageID: notifyMsgID,
					Summary:                fmt.Sprintf("Verifikasi DP Rp%d (%s)", expectedAmt, orderCode),
				})
			}
			res.OwnerNotified = true
			res.OwnerMsgID = notifyMsgID
		}
		markEvent(orderID, "stage1_payment_reported_owner_notified")
		res.Stage = StageMenungguVerifikasiOwner
		res.ReplyText = reply
		return res, nil

	case StageMenungguVerifikasiOwner:
		// Never confirm payment based on client messages (even if client types "ACC"!).
		// Recover automatically if dp_verification_requests has no pending/verified row (e.g. missed/failed prior notify).
		var hasPendingOrVerified bool
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(SELECT 1 FROM dp_verification_requests WHERE order_id = $1 AND status IN ('pending', 'verified'))
		`, orderID).Scan(&hasPendingOrVerified)
		if !hasPendingOrVerified {
			var invID uuid.UUID
			var invCode string
			var expectedAmt int64
			if qerr := s.pool.QueryRow(ctx, `
				SELECT id, invoice_code, amount FROM invoices
				WHERE order_id = $1 AND invoice_type IN ('dp', 'full') AND status IN ('created','pending')
				ORDER BY created_at DESC LIMIT 1
			`, orderID).Scan(&invID, &invCode, &expectedAmt); qerr == nil {
				var proof *paymentProofAlertPayload
				if att != nil {
					proof = att.PaymentProof
					for _, ba := range att.BatchAttachments {
						_, _ = s.pool.Exec(ctx, `UPDATE chat_attachments SET linked_order_id = $2, updated_at = NOW() WHERE id = $1 AND linked_order_id IS NULL`, ba.ID, orderID)
					}
				}
				gcfg := s.loadGlobalSettings(ctx)
				ownerPhone := normalizeOwnerWAPhone(gcfg.OwnerWANumber)
				verID := uuid.New()
				_, _ = s.pool.Exec(ctx, `
					INSERT INTO dp_verification_requests (
						id, brand_id, order_id, conversation_id, invoice_id, expected_amount, payment_ref, owner_phone_snapshot, status
					) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'pending')
					ON CONFLICT (invoice_id) WHERE status = 'pending' DO NOTHING
				`, verID, brandID, orderID, convID, invID, expectedAmt, savedAssetName, ownerPhone)
				notifyDev, notifyMsgID, nerr := s.sendOwnerPaymentVerificationAlert(ctx, ownerPaymentAlertParams{
					BrandID: brandID, OrderID: orderID, ConvID: convID, InvID: invID,
					OrderCode: orderCode, InvCode: invCode, DeviceID: deviceID,
					Amount: expectedAmt, PaymentRef: savedAssetName, Proof: proof,
				})
				slog.Info("stage1.payment_verification_owner_recovered",
					"conversation_id", convID, "order_id", orderID, "order_code", orderCode,
					"invoice_code", invCode, "amount", expectedAmt, "owner_msg_id", notifyMsgID,
					"has_proof_image", proof != nil && len(proof.ImageBytes) > 0, "err", nerr)
				if nerr != nil {
					_, _ = s.pool.Exec(ctx, `
						UPDATE dp_verification_requests SET status='failed', notify_device_id=$2, last_error=$3, updated_at=NOW()
						WHERE invoice_id=$1 AND status='pending'
					`, invID, notifyDev, nerr.Error())
				} else {
					_, _ = s.pool.Exec(ctx, `
						UPDATE dp_verification_requests SET notify_device_id=$2, notify_gateway_message_id=$3, updated_at=NOW()
						WHERE invoice_id=$1 AND status='pending'
					`, invID, notifyDev, notifyMsgID)
					var pendingVerID uuid.UUID
					if qerr := s.pool.QueryRow(ctx, `SELECT id FROM dp_verification_requests WHERE invoice_id=$1 AND status='pending' LIMIT 1`, invID).Scan(&pendingVerID); qerr == nil && pendingVerID != uuid.Nil {
						s.scheduleOwnerCallReminder(ctx, ownerCallReminderInput{
							SourceType:             "dp_verification",
							SourceID:               &pendingVerID,
							BrandID:                &brandID,
							ConversationID:         &convID,
							OwnerPhone:             ownerPhone,
							DeviceID:               notifyDev,
							NotifyGatewayMessageID: notifyMsgID,
							Summary:                fmt.Sprintf("Verifikasi DP Rp%d (%s)", expectedAmt, orderCode),
						})
					}
					res.OwnerNotified = true
					res.OwnerMsgID = notifyMsgID
				}
			}
		}
		if att != nil && hasValidPaymentProofPayload(att.PaymentProof) {
			reply := ""
			if !s.hasRecentPaymentCheckAck(ctx, convID) {
				reply = paymentProofCheckAckMessage
				if autoSend {
					_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
				}
			}
			markEvent(orderID, "stage1_payment_proof_owner_notified")
			res.Stage = StageMenungguVerifikasiOwner
			res.ReplyText = reply
			return res, nil
		}
		reply := s1Reply(map[string]any{
			"stage":       StageMenungguVerifikasiOwner,
			"action":      "still_checking_payment_with_owner",
			"instruction": "Balas singkat dan sopan bahwa pembayaran masih dalam pengecekan tim kami dan akan segera dikabari. DILARANG mengonfirmasi pembayaran berhasil/lunas.",
		}, "Terima kasih, Kak. Pembayaran masih dalam pengecekan tim kami ya, nanti segera kami kabari.")
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		markEvent(orderID, "stage1_still_awaiting_owner_acc")
		res.Stage = StageMenungguVerifikasiOwner
		res.ReplyText = reply
		return res, nil
	}

galiKebutuhan:
	// Stage GALI_KEBUTUHAN: contextual brainstorming before ANY DP offer!
	low := strings.ToLower(trimmed)
	changedReq := false

	// 1. Check if client is replying to a Stage 2 past-order disambiguation question
	skipConflictCheck := false
	if lastQType == "clarify_past_order" {
		var candidates []ai.PastOrderSummary
		if rawCand := strings.TrimSpace(formData["_past_candidates"]); rawCand != "" {
			_ = json.Unmarshal([]byte(rawCand), &candidates)
		}
		chosen, matched := matchPastOrderSelection(trimmed, candidates)
		if !matched || chosen == nil {
			reply := "Maaf Kak, biar tidak tertukar, boleh sebutkan nomor atau kode order sebelumnya yang dimaksud?"
			reply = sanitizeNoProfileName(reply, custName)
			_ = saveState(StageGaliKebutuhan, "clarify_past_order", "select_past_order", summaryText, summaryVer, nil, false)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage2_clarify_past_order_retry")
			res.Stage = StageGaliKebutuhan
			res.ReplyText = reply
			res.Intent = "stage2_clarify_past_order"
			return res, nil
		}

		delete(formData, "_past_candidates")
		reusable := extractReusableOrderFormat(*chosen)
		var chosenSvcName = chosen.ServiceName
		if chosenSvcName == "" {
			chosenSvcName = chosen.Title
		}
		// Resolve CURRENT catalog price (never copy old order's price or payment status!)
		if chosen.ServiceID != "" {
			if parsedID, perr := uuid.Parse(chosen.ServiceID); perr == nil {
				var pName string
				var pBase int64
				if s.pool.QueryRow(ctx, `SELECT name, base_price FROM services WHERE id=$1 AND brand_id=$2 AND is_active=TRUE`, parsedID, brandID).Scan(&pName, &pBase) == nil {
					chosenSvcName = pName
					svcName = pName
					netAmt = pBase
					_, _ = s.pool.Exec(ctx, `
						UPDATE orders SET service_id=$2, title=$3, total_amount=$4, net_amount=$4, remaining_amount=$4, paid_amount=0, payment_status='unpaid', status='draft'
						WHERE id=$1
					`, orderID, parsedID, pName, pBase)
				}
			}
		}
		chosenLabel := chosen.OrderCode
		if chosen.OrderID != "" {
			if cid, perr := uuid.Parse(chosen.OrderID); perr == nil {
				var pn int
				if s.pool.QueryRow(ctx, `SELECT COALESCE(client_order_number, 0) FROM orders WHERE id=$1`, cid).Scan(&pn) == nil && pn > 0 {
					chosenLabel = formatClientOrderLabel(pn, chosenSvcName, chosen.Title)
				}
			}
		}
		notes = append(notes, StageBriefNote{
			Text:        fmt.Sprintf("Referensi order sebelumnya (%s): %s", chosen.OrderCode, reusable),
			SourceMsgID: inboundMsgID,
			Scope:       "referensi_order_lama",
			CreatedAt:   time.Now().UTC().Format(time.RFC3339),
		})
		openQs = removeOpenQuestion(openQs, "select_past_order")
		openQs = append(openQs, StageOpenQuestion{
			Key:      "repeat_topic_and_changes",
			Topic:    "Topik & ketentuan order baru",
			Question: "Untuk kali ini topiknya apa, Kak? Ada perubahan ketentuan atau deadline?",
			Reason:   "clarification",
		})
		newSum := buildStageSummary(chosenSvcName, formData, notes, fc)
		newVer := summaryVer + 1
		_ = saveState(StageGaliKebutuhan, "specific", "repeat_topic_and_changes", newSum, newVer, nil, true)
		reply := fmt.Sprintf("Siap, Kak. Yang %s kemarin formatnya %s, ya? Untuk kali ini topiknya apa, Kak? Ada perubahan ketentuan atau deadline?", chosenLabel, reusable)
		reply = formatClientSafeReply(ctx, s, reply, custName)
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		markEvent(orderID, "stage2_past_order_selected")
		res.Stage = StageGaliKebutuhan
		res.ReplyText = reply
		res.Intent = "stage2_past_order_selected"
		return res, nil
	}

	// 1b. Check if client is replying to a specific open question or conflict clarification
	if lastQType == "specific" || lastQType == "clarify_conflict" {
		if isAmbiguousAnswer(trimmed) && att == nil {
			curQ := "Boleh diperjelas sedikit maksudnya, Kak, supaya pengerjaannya sesuai?"
			for _, q := range openQs {
				if q.Key == lastQKey {
					curQ = q.Question
					break
				}
			}
			reply := sanitizeNoProfileName(curQ, custName)
			_ = saveState(StageGaliKebutuhan, lastQType, lastQKey, summaryText, summaryVer, nil, false)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_clarify_ambiguous")
			res.Stage = StageGaliKebutuhan
			res.ReplyText = reply
			return res, nil
		}
		if lastQKey == "repeat_topic_and_changes" {
			// New constraints for a repeat order supersede old reference rules cleanly (never mutating the old order!).
			if merged, parsedAny := parseFormSubmission(trimmed, formData, fc, att != nil, savedAssetName); parsedAny {
				formData = merged
			}
			notes = mergeRepeatOrderChanges(notes, trimmed, inboundMsgID)
			openQs = removeOpenQuestion(openQs, "repeat_topic_and_changes")
			changedReq = true
			skipConflictCheck = true
		} else if isNegativeOnlyAnswer(trimmed) && att == nil {
			// Contextual "Tidak" resolves ONLY lastQKey — NEVER closes discovery or triggers DP!
			notes = append(notes, StageBriefNote{
				Text:        fmt.Sprintf("Tidak ada %s", strings.ReplaceAll(lastQKey, "_", " ")),
				SourceMsgID: inboundMsgID,
				CreatedAt:   time.Now().UTC().Format(time.RFC3339),
			})
			openQs = removeOpenQuestion(openQs, lastQKey)
			changedReq = true
		} else {
			scope := trimmed
			if strings.Contains(low, "daftar pustaka") {
				scope = "Hanya mengikuti format daftar pustaka"
			}
			noteText := trimmed
			if lastQKey == "contoh_dosen" && strings.Contains(low, "daftar pustaka") {
				noteText = "Contoh dosen hanya berlaku untuk format daftar pustaka"
			}
			notes = append(notes, StageBriefNote{
				Text:           noteText,
				SourceMsgID:    inboundMsgID,
				AttachmentID:   uuidOrEmpty(savedAssetID),
				AttachmentName: savedAssetName,
				Scope:          scope,
				CreatedAt:      time.Now().UTC().Format(time.RFC3339),
			})
			openQs = removeOpenQuestion(openQs, lastQKey)
			changedReq = true
		}
	} else if lastQType == "confirm_summary" {
		// Contextual closure: ONLY when client confirms current summary without adding new constraints/conflicts!
		if isSummaryClosureAnswer(trimmed) && att == nil && len(openQs) == 0 && len(missing) == 0 && summaryVer > 0 {
			cVer := summaryVer
			confirmedVer = &cVer
			// Atomically persist confirmation & run hard gate check inside FOR UPDATE transaction!
			if err := saveState(StageGaliKebutuhan, "confirm_summary", "summary", summaryText, summaryVer, confirmedVer, true); err != nil {
				return res, err
			}
			return s.attemptAtomicDPOffer(ctx, brandID, convID, orderID, orderCode, deviceID, waJID, custName, inboundMsgID, brandPaySettings, netAmt, autoSend)
		}
		if isAmbiguousAnswer(trimmed) && att == nil {
			reply := "Baik Kak, apakah sudah cukup sesuai ringkasan tadi atau masih ada tambahan lain, Kak?"
			_ = saveState(StageGaliKebutuhan, "confirm_summary", "summary", summaryText, summaryVer, nil, false)
			if autoSend {
				_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
			}
			markEvent(orderID, "stage1_summary_ambiguous")
			res.Stage = StageGaliKebutuhan
			res.ReplyText = reply
			return res, nil
		}
		// Client added a new constraint/requirement -> invalidate old confirmation & bump summary_version!
		if isSubstantiveNewRequirement(trimmed) || att != nil {
			notes = append(notes, StageBriefNote{
				Text:           trimmed,
				SourceMsgID:    inboundMsgID,
				AttachmentID:   uuidOrEmpty(savedAssetID),
				AttachmentName: savedAssetName,
				Scope:          trimmed,
				CreatedAt:      time.Now().UTC().Format(time.RFC3339),
			})
			confirmedVer = nil
			changedReq = true
		}
	} else if att != nil {
		// Attachment arrived during form completion / start of brainstorming
		notes = append(notes, StageBriefNote{
			Text:           trimmed,
			SourceMsgID:    inboundMsgID,
			AttachmentID:   uuidOrEmpty(savedAssetID),
			AttachmentName: savedAssetName,
			Scope:          trimmed,
			CreatedAt:      time.Now().UTC().Format(time.RFC3339),
		})
		changedReq = true
	}

	// 2. Detect vague references (e.g. "ikut contoh dosen") not yet clarified
	if (strings.Contains(low, "contoh dosen") || strings.Contains(low, "ikut dosen") || strings.Contains(low, "format dosen")) &&
		!strings.Contains(low, "daftar pustaka") &&
		!hasOpenQuestion(openQs, "contoh_dosen") &&
		!noteAlreadyCoversKey(notes, "contoh_dosen") {
		openQs = append(openQs, StageOpenQuestion{
			Key:      "contoh_dosen",
			Topic:    "Contoh/format dosen",
			Question: "Siap, Kak. Dari dosen ada contoh format atau panduan yang bisa dikirim, dan bagian mana saja yang wajib diikuti?",
			Reason:   "vague_reference",
		})
	} else if (strings.Contains(low, "panduan dosen") || strings.Contains(low, "ketentuan dosen") || strings.Contains(low, "aturan dosen")) &&
		!hasOpenQuestion(openQs, "panduan_dosen") &&
		!noteAlreadyCoversKey(notes, "panduan_dosen") {
		openQs = append(openQs, StageOpenQuestion{
			Key:      "panduan_dosen",
			Topic:    "Panduan dosen",
			Question: "Ada panduan atau ketentuan khusus dari dosen yang bisa dibagikan, Kak?",
			Reason:   "vague_reference",
		})
	}

	// 3. Detect conflicting instructions (citation style / language) without guessing!
	if !skipConflictCheck {
		if newStyle := detectCitationStyle(trimmed); newStyle != "" {
			existingStyle := detectCitationStyle(summaryText)
			if existingStyle == "" {
				for _, v := range formData {
					if es := detectCitationStyle(v); es != "" {
						existingStyle = es
						break
					}
				}
			}
			if existingStyle != "" && existingStyle != newStyle && !hasOpenQuestion(openQs, "conflict_sitasi") {
				openQs = append(openQs, StageOpenQuestion{
					Key:      "conflict_sitasi",
					Topic:    "Format sitasi",
					Question: fmt.Sprintf("Tadi tercatat sitasi %s, lalu sekarang disebut %s. Mana yang dipakai, Kak?", existingStyle, newStyle),
					Reason:   "conflict",
				})
			}
		}
		if newLang := detectLanguageChoice(trimmed); newLang != "" {
			existingLang := detectLanguageChoice(formData["bahasa"] + " " + formData["bahasa_penulisan"])
			if existingLang != "" && existingLang != newLang && !hasOpenQuestion(openQs, "conflict_bahasa") {
				openQs = append(openQs, StageOpenQuestion{
					Key:      "conflict_bahasa",
					Topic:    "Bahasa penulisan",
					Question: fmt.Sprintf("Tadi tercatat bahasa %s, lalu sekarang disebut %s. Mana yang berlaku, Kak?", existingLang, newLang),
					Reason:   "conflict",
				})
			}
		}
	}

	// Check if there is still an open question -> ask ONE relevant question per turn (NEVER offer DP!)
	if len(openQs) > 0 {
		nextQ := openQs[0]
		qType := "specific"
		if nextQ.Reason == "conflict" {
			qType = "clarify_conflict"
		}
		newSum := buildStageSummary(svcName, formData, notes, fc)
		newVer := summaryVer
		if changedReq || newSum != summaryText {
			newVer++
			confirmedVer = nil
		}
		_ = saveState(StageGaliKebutuhan, qType, nextQ.Key, newSum, newVer, nil, true)
		reply := s1Reply(map[string]any{
			"stage":             StageGaliKebutuhan,
			"action":            "ask_one_discovery_question",
			"service_name":      svcName,
			"open_question":     nextQ.Question,
			"question_reason":   nextQ.Reason,
			"forbid_dp_or_qris": true,
			"instruction":       "Ajukan SATU pertanyaan relevan sesuai open_question untuk menggali kebutuhan/mengklarifikasi konflik. Jangan tawarkan DP.",
		}, nextQ.Question)
		if autoSend {
			if qid, qsent := s.emitQRISIfPaymentDirective(ctx, brandID, convID, custID, deviceID, waJID, reply); qsent {
				markEvent(orderID, "stage1_gali_qris_sent")
				res.Stage = StageMenungguBayarDP
				res.QRISSent = true
				res.QRISMsgID = qid
				res.ReplyText = reply
				return res, nil
			}
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		markEvent(orderID, "stage1_ask_"+nextQ.Key)
		res.Stage = StageGaliKebutuhan
		res.ReplyText = reply
		return res, nil
	}

	// No open questions remain -> build/bump summary and ask client to confirm if anything else!
	newSum := buildStageSummary(svcName, formData, notes, fc)
	newVer := summaryVer
	if newVer == 0 || changedReq || newSum != summaryText {
		newVer++
	}
	// Reset confirmation whenever summary advances
	confirmedVer = nil
	_ = saveState(StageGaliKebutuhan, "confirm_summary", "summary", newSum, newVer, nil, true)

	fallback := fmt.Sprintf("Oke, Kak. Saya rangkum ya: %s. Ada ketentuan atau tambahan lain yang perlu kami ikuti?", newSum)
	if lastQKey == "contoh_dosen" && strings.Contains(strings.ToLower(newSum), "daftar pustaka") {
		fallback = "Oke, Kak. Berarti contoh tadi khusus buat daftar pustaka, ya. Ada ketentuan lain yang perlu kami ikuti?"
	}
	reply := s1Reply(map[string]any{
		"stage":             StageGaliKebutuhan,
		"action":            "summarize_and_ask_confirmation",
		"service_name":      svcName,
		"summary_text":      newSum,
		"forbid_dp_or_qris": true,
		"instruction":       "Rangkum kebutuhan sesuai summary_text (hanya fakta yang ada) dan tanyakan apakah masih ada tambahan. Jangan tawarkan DP dulu.",
	}, fallback)
	if autoSend {
		if qid, qsent := s.emitQRISIfPaymentDirective(ctx, brandID, convID, custID, deviceID, waJID, reply); qsent {
			markEvent(orderID, "stage1_summary_qris_sent")
			res.Stage = StageMenungguBayarDP
			res.QRISSent = true
			res.QRISMsgID = qid
			res.ReplyText = reply
			return res, nil
		}
		_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
	}
	markEvent(orderID, "stage1_summary_sent")
	res.Stage = StageGaliKebutuhan
	res.ReplyText = reply
	return res, nil
}

func (s *Server) attemptAtomicDPOffer(
	ctx context.Context,
	brandID, convID, orderID uuid.UUID,
	orderCode, deviceID, waJID, custName, eventID string,
	brandPaySettings json.RawMessage,
	netAmt int64,
	autoSend bool,
) (stageTurnResult, error) {
	res := stageTurnResult{Handled: true, OrderID: orderID, OrderCode: orderCode}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)

	var (
		stage        string
		rawMissing   []byte
		rawOpenQs    []byte
		sumVer       int
		confirmedVer *int
		dpOfferedAt  *time.Time
		totalAmt     int64
		oSvcID       *uuid.UUID
		svcCode      string
		svcName      string
		isFixedPrice bool
		summaryText  string
	)
	if err := tx.QueryRow(ctx, `
		SELECT o.agent_stage, o.missing_fields, o.open_questions, o.summary_version,
		       o.client_confirmed_summary_version, o.dp_offered_at, o.net_amount,
		       o.service_id, COALESCE(sv.code, ''), COALESCE(sv.name, ''), COALESCE(sv.is_fixed_price, TRUE),
		       COALESCE(o.summary_text, '')
		FROM orders o
		LEFT JOIN services sv ON sv.id = o.service_id
		WHERE o.id = $1 FOR UPDATE OF o
	`, orderID).Scan(&stage, &rawMissing, &rawOpenQs, &sumVer, &confirmedVer, &dpOfferedAt, &totalAmt, &oSvcID, &svcCode, &svcName, &isFixedPrice, &summaryText); err != nil {
		return res, err
	}
	missing := make([]string, 0)
	_ = json.Unmarshal(rawMissing, &missing)
	openQs := make([]StageOpenQuestion, 0)
	_ = json.Unmarshal(rawOpenQs, &openQs)

	// Hard application gate BEFORE calling DP offer logic!
	if !canOfferDP(stage, missing, openQs, sumVer, confirmedVer, dpOfferedAt) {
		res.Stage = stage
		return res, nil
	}

	// Flexible-price service (is_fixed_price = FALSE): NEVER offer DP from "mulai dari" base price!
	// Hold order in MENUNGGU_HARGA_OWNER, notify client briefly, and escalate to Owner WA for fixed price & DP.
	if oSvcID != nil && !isFixedPrice {
		_, err = tx.Exec(ctx, `
			UPDATE orders
			SET agent_stage = $2, status = 'draft', updated_at = NOW()
			WHERE id = $1 AND dp_offered_at IS NULL
		`, orderID, StageMenungguHargaOwner)
		if err != nil {
			return res, err
		}
		if err := tx.Commit(ctx); err != nil {
			return res, err
		}
		briefSummary := strings.TrimSpace(summaryText)
		if briefSummary == "" {
			briefSummary = fmt.Sprintf("Layanan: %s (Pesanan %s)", svcName, orderCode)
		}
		oID := orderID
		cID := convID
		_, _ = s.triggerAIEscalation(ctx, escalationParams{
			BrandID:        brandID,
			ConversationID: &cID,
			OrderID:        &oID,
			OrderCode:      orderCode,
			DeviceID:       deviceID,
			IdempotencyKey: fmt.Sprintf("flexprice:%s:%d", orderID, sumVer),
			ReasonCategory: "needs_owner_price",
			Summary:        fmt.Sprintf("Penentuan Harga Fleksibel • %s (%s)", svcName, orderCode),
			Question:       fmt.Sprintf("%s\n\nBerapa harga fix & DP untuk pesanan ini? Balas langsung pesan ini (mis: 150k dp 50k, 150k lunas, atau cukup 150k untuk DP otomatis 20–30%%).", briefSummary),
		})
		reply := "Siap Kak, detailnya sudah kami catat, sebentar kami cek biayanya ke tim ya."
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		if strings.TrimSpace(eventID) != "" {
			_, _ = s.pool.Exec(ctx, `
				UPDATE agent_inbound_events SET order_id = $3, action_taken = 'stage1_waiting_owner_price'
				WHERE gateway_account = $1 AND gateway_message_id = $2
			`, deviceID, eventID, orderID)
		}
		res.Stage = StageMenungguHargaOwner
		res.ReplyText = reply
		res.Intent = "stage1_waiting_owner_price"
		res.NeedsEscalation = true
		res.EscalationReason = "needs_owner_price"
		res.EscalationQuestion = briefSummary
		return res, nil
	}

	if totalAmt <= 0 {
		totalAmt = netAmt
	}
	fullUpfront := isUpfrontFullPaymentService(svcCode, svcName)
	var (
		dpAmt          int64
		dpPct          int
		settlementNote string
		needsDecision  bool
		reason         string
	)
	if fullUpfront {
		dpAmt = totalAmt
		dpPct = 100
		settlementNote = "di awal"
		needsDecision = false
	} else {
		dpAmt, dpPct, settlementNote, needsDecision, reason = resolveDPForService(svcCode, svcName, totalAmt, brandPaySettings)
	}
	if needsDecision {
		_ = tx.Rollback(ctx)
		s.notifyOwnersEscalation(ctx, brandID, "Keputusan Aturan DP Diperlukan",
			fmt.Sprintf("Pesanan %s: %s", orderCode, reason), orderID.String())
		reply := "Baik Kak, detailnya sudah lengkap. Sebentar ya, kami konfirmasi nominal DP-nya dulu ke tim kami."
		if autoSend {
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		}
		res.Stage = StageGaliKebutuhan
		res.ReplyText = reply
		res.NeedsEscalation = true
		res.EscalationReason = "out_of_policy"
		res.EscalationQuestion = reason
		return res, nil
	}

	now := time.Now().UTC()
	_, err = tx.Exec(ctx, `
		UPDATE orders
		SET agent_stage = $2, status = 'awaiting_initial_payment',
		    dp_offered_amount = $3, dp_amount = $3, dp_percent = $4,
		    dp_offered_at = $5, dp_offer_event_id = $6, updated_at = NOW()
		WHERE id = $1 AND dp_offered_at IS NULL
	`, orderID, StageMenungguSetujuDP, dpAmt, dpPct, now, eventID)
	if err != nil {
		return res, err
	}
	if err := tx.Commit(ctx); err != nil {
		return res, err
	}
	if _, liveGW := s.liveGOWA(); liveGW {
		s.triggerOrderSummaryIfEmptyAsync(orderID)
	}

	dpStr := formatRupiahID(dpAmt)
	fallback := fmt.Sprintf("Oke Kak, untuk pesanan ini DP-nya %s ya, sisanya dibayar %s. Ini QRIS-nya, kalau sudah bayar kabari kami ya 😊", dpStr, settlementNote)
	stageCtx := map[string]any{
		"stage":               StageMenungguBayarDP,
		"action":              "offer_dp_with_qris",
		"exact_dp_amount_str": dpStr,
		"settlement_note":     settlementNote,
		"instruction":         "Tulis 1-2 kalimat singkat & ramah sebagai caption gambar QRIS: sebutkan DP tepat sebesar exact_dp_amount_str, jelaskan sisa dibayar sesuai settlement_note, dan minta kabari setelah transfer. Jangan menulis 'mau lanjut?' karena gambar QRIS langsung dikirim bersama teks ini.",
	}
	if fullUpfront {
		fallback = fmt.Sprintf("Untuk pembayarannya di awal ya Kak sebesar %s. Ini QRIS-nya, kalau sudah bayar kabari kami ya 😊", dpStr)
		stageCtx["payment_mode"] = "full_upfront"
		stageCtx["instruction"] = "Tulis 1-2 kalimat singkat & ramah sebagai caption gambar QRIS: jelaskan pembayarannya di awal sebesar exact_dp_amount_str (jangan pakai frasa kaku 'wajib lunas di awal' atau 'tanpa DP'). Jangan menulis 'mau lanjut?' karena gambar QRIS langsung dikirim bersama teks ini."
	}
	reply := s.composeStageReplyWithAI(ctx, brandID, convID, uuid.Nil, deviceID, waJID, custName, "", stageCtx, fallback)
	if autoSend {
		qrisMsgID, _, alreadySent, qerr := s.emitDPQRISWithCaptionOnce(ctx, brandID, convID, orderID, orderCode, deviceID, waJID, dpAmt, fullUpfront, reply, false)
		if qerr != nil {
			slog.Warn("stage1.dp_qris_1bubble_fallback_text", "order_id", orderID, "err", qerr)
			_, _ = s.sendOutboundStageText(ctx, brandID, convID, deviceID, waJID, reply, "ai")
		} else if !alreadySent {
			res.Stage = StageMenungguBayarDP
			res.QRISSent = true
			res.QRISAmount = dpAmt
			res.QRISMsgID = qrisMsgID
			res.ReplyText = reply
			res.Intent = "stage1_dp_qris_sent"
			if strings.TrimSpace(eventID) != "" {
				_, _ = s.pool.Exec(ctx, `
					UPDATE agent_inbound_events SET order_id = $3, action_taken = 'stage1_dp_qris_sent'
					WHERE gateway_account = $1 AND gateway_message_id = $2
				`, deviceID, eventID, orderID)
			}
			return res, nil
		}
	}
	if strings.TrimSpace(eventID) != "" {
		_, _ = s.pool.Exec(ctx, `
			UPDATE agent_inbound_events SET order_id = $3, action_taken = 'stage1_dp_offered'
			WHERE gateway_account = $1 AND gateway_message_id = $2
		`, deviceID, eventID, orderID)
	}
	res.Stage = StageMenungguSetujuDP
	res.ReplyText = reply
	res.Intent = "stage1_dp_offered"
	return res, nil
}

func uuidOrEmpty(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

// composeStageReplyWithAI routes conversational phrasing to the Brand's live /ai-training LLM agent
// when AI mode is "live", while enforcing hard backend invariants (no profile name, no owner number,
// required form text included, exact DP amount preserved, and no premature QRIS hallucination).
// In simulator/test mode (non-live or missing API key), returns sanitized fallback directly.
func (s *Server) composeStageReplyWithAI(
	ctx context.Context,
	brandID, convID, custID uuid.UUID,
	deviceID, waJID, custName, userMsg string,
	stageCtx map[string]any,
	fallbackReply string,
	stage4Attachments ...ai.AttachmentContext,
) string {
	safeFallback := sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, fallbackReply), custName)
	eff := s.loadEffectiveAIConfig(ctx)
	if !eff.GlobalEnabled || eff.Mode != "live" {
		return safeFallback
	}

	// Resolve Brand AI Agent configured in /ai-training:
	// 1. Explicit device assignment in session_ai_agents
	// 2. Brand's own active agent (ai_agents.brand_id = brandID) — prevents cross-brand leakage!
	// 3. Fallback default agent only if neither exists
	var agent aiAgentDTO
	if dev := strings.TrimSpace(deviceID); dev != "" {
		var assignedID uuid.UUID
		if s.pool.QueryRow(ctx, `SELECT agent_id FROM session_ai_agents WHERE device_id = $1 LIMIT 1`, dev).Scan(&assignedID) == nil {
			if a, err := s.getAIAgentByID(ctx, assignedID); err == nil && a.IsActive {
				agent = a
			}
		}
	}
	if agent.ID == uuid.Nil && brandID != uuid.Nil {
		var bid uuid.UUID
		if s.pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id = $1 AND is_active = TRUE LIMIT 1`, brandID).Scan(&bid) == nil {
			if a, err := s.getAIAgentByID(ctx, bid); err == nil && a.IsActive {
				agent = a
			}
		}
	}
	if agent.ID == uuid.Nil {
		agent, _ = s.resolveAgentForDevice(ctx, deviceID)
	}

	histCtx := s.loadClientHistoryContextForMessage(ctx, brandID, custID, convID, userMsg, nil)
	recentHistory := make([]string, 0, 6)
	startIdx := len(histCtx.Messages) - 6
	if startIdx < 0 {
		startIdx = 0
	}
	for _, m := range histCtx.Messages[startIdx:] {
		recentHistory = append(recentHistory, fmt.Sprintf("[%s] %s: %s", m.Timestamp, m.Role, m.Body))
	}
	ret := s.retrieveAgentContextWithOptions(ctx, agent.ID, waJID, userMsg, recentHistory, histCtx.MemoryRecallActive)

	personality := strings.TrimSpace(agent.Personality)
	if personality == "" {
		personality = ai.DefaultGreetingSystemPrompt
	}
	if histCtx.MemoryRecallActive {
		personality += "\n\n[RECALL MEMORI AKTIF] Percakapan ini sebelumnya pernah di-reset memorinya, namun klien/admin secara eksplisit meminta menelusuri riwayat sebelumnya. Gunakan riwayat chat & order lama yang tersedia dengan akurat."
	}
	resolved := s.resolveAIModelForFeature(ctx, "chat_reply", agent.ModelOverride)
	if !resolved.IsLiveReady() {
		return safeFallback
	}
	model := resolved.ModelID
	provider := resolved.NewLiveProvider()

	brandDisplayName, _ := s.loadBrandNameAndColor(ctx, brandID)
	traceID := s.activeTraceForConv(convID)
	stageLabel, _ := stageCtx["stage"].(string)
	actionLabel, _ := stageCtx["action"].(string)
	if traceID != uuid.Nil {
		s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
			d.Kind = "stage1_order"
			d.ModelID = model
		})
		s.traceStepStart(ctx, traceID, "thinking", "thinking", "AI Thinking & Reasoning ("+model+")", strings.TrimSpace(stageLabel+" · "+actionLabel))
	}
	out, err := provider.GenerateDraft(ctx, ai.Request{
		BrandName:          brandDisplayName,
		CustomerName:       custName,
		OmitProfileName:    true,
		MessageText:        strings.TrimSpace(userMsg),
		Attachments:        stage4Attachments,
		SkillSnips:         ret.SkillSnips,
		KnowledgeSnips:     ret.KnowledgeSnips,
		CustomerMemories:   ret.CustomerMemories,
		TrainingExamples:   ret.TrainingExamples,
		ServiceCatalog:     s.loadAIServiceCatalog(ctx, brandID),
		RecentHistory:      recentHistory,
		HistoryMessages:    histCtx.Messages,
		PastOrders:         histCtx.PastOrders,
		HistoryUnavailable: histCtx.HistoryUnavailable,
		SystemPrompt:       personality,
		Temperature:        agent.Temperature,
		MaxTokens:          agent.MaxTokens,
		ReasoningEffort:    resolved.ReasoningEffort,
		StageContext:       stageCtx,
		WorkDNDContext:     s.buildWorkDNDContextForAI(ctx),
	})
	if err != nil || strings.TrimSpace(out.DraftReply) == "" {
		reason := "AI gagal menghasilkan balasan (kosong/timeout)."
		if err != nil {
			reason = err.Error()
		}
		if traceID != uuid.Nil {
			s.traceStepUpdate(ctx, traceID, "thinking", "failed", reason)
			s.finishAITrace(ctx, traceID, "failed", "", reason)
		}
		slog.Warn("stage LLM phrasing failed", "brand_id", brandID, "conv_id", convID, "err", reason)
		if _, liveGW := s.liveGOWA(); liveGW {
			s.escalateLiveAIIssueToOwner(ctx, brandID, convID, agent.ID, deviceID, waJID, custName, userMsg, out.ModelID, reason)
			return ""
		}
		return safeFallback
	}
	if traceID != uuid.Nil {
		s.traceStepUpdate(ctx, traceID, "thinking", "done", fmt.Sprintf("Intent: %s · %d→%d tok", out.Intent, out.TokensIn, out.TokensOut))
		s.traceSetMeta(ctx, traceID, func(d *aiLiveTraceDTO) {
			d.Intent = nonEmptyStr(out.Intent, actionLabel)
			d.ModelID = nonEmptyStr(out.ModelID, model)
			d.TokensIn += out.TokensIn
			d.TokensOut += out.TokensOut
			d.CostIDR += out.CostIDR
			d.ReasoningText = out.ReasoningContent
			d.Analysis = out.Analysis
			d.OutputPreview = truncateTraceText(out.DraftReply, 800)
		})
	}

	// Hard backend invariants — LLM phrasing may NEVER bypass these!
	reply := sanitizeNoProfileName(sanitizeReplyNoOwnerNumber(ctx, s, out.DraftReply), custName)
	if formText, _ := stageCtx["must_include_form_text"].(string); strings.TrimSpace(formText) != "" {
		firstLine := ""
		for _, ln := range strings.Split(formText, "\n") {
			if t := strings.TrimSpace(ln); t != "" {
				firstLine = t
				break
			}
		}
		if firstLine != "" && !strings.Contains(strings.ToLower(reply), strings.ToLower(firstLine)) {
			reply = strings.TrimSpace(reply) + "\n\n" + strings.TrimSpace(formText)
		}
	}
	if dpStr, _ := stageCtx["exact_dp_amount_str"].(string); strings.TrimSpace(dpStr) != "" && strings.HasPrefix(dpStr, "Rp") {
		if !strings.Contains(reply, dpStr) {
			if _, liveGW := s.liveGOWA(); liveGW {
				s.escalateLiveAIIssueToOwner(ctx, brandID, convID, agent.ID, deviceID, waJID, custName, userMsg, out.ModelID, "Guardrail: nominal DP pada balasan AI tidak sesuai ("+dpStr+")")
				return ""
			}
			return safeFallback
		}
	}
	if forbid, _ := stageCtx["forbid_dp_or_qris"].(bool); forbid {
		rl := strings.ToLower(reply)
		// Only hard-block premature claims that QRIS has been sent/is ready to scan.
		// Allow intelligent conversational DP offers when the AI has gathered & confirmed details,
		// and automatically sync the DB stage below so the client's next "boleh kak" sends real dynamic QRIS!
		if strings.Contains(rl, "scan qris") || strings.Contains(rl, "ini qris") || strings.Contains(rl, "berikut qris") || strings.Contains(rl, "kirim qris sekarang") {
			if _, liveGW := s.liveGOWA(); liveGW {
				s.escalateLiveAIIssueToOwner(ctx, brandID, convID, agent.ID, deviceID, waJID, custName, userMsg, out.ModelID, "Guardrail: AI mencoba mengklaim QRIS sebelum waktunya")
				return ""
			}
			return safeFallback
		}
	}

	// Keep DB stage synchronized when live LLM legitimately offers DP after confirming details
	if convID != uuid.Nil && (strings.Contains(strings.ToLower(out.Intent), "offer_dp") ||
		(strings.Contains(strings.ToLower(reply), "dp") && (strings.Contains(strings.ToLower(reply), "lanjut dp") || strings.Contains(strings.ToLower(reply), "mau dp")))) {
		var ordID uuid.UUID
		var ordNet int64
		var ordStage, ordSvcCode, ordTitle string
		var qrisAt *time.Time
		if qerr := s.pool.QueryRow(ctx, `
			SELECT o.id, o.net_amount, COALESCE(o.agent_stage,''), o.dp_qris_sent_at, COALESCE(s.code,''), COALESCE(o.title,'')
			FROM orders o
			LEFT JOIN services s ON s.id = o.service_id
			WHERE o.brand_id = $1 AND o.conversation_id = $2 AND o.agent_stage IS NOT NULL AND o.agent_stage <> $3
			ORDER BY o.updated_at DESC LIMIT 1
		`, brandID, convID, StageDiproses).Scan(&ordID, &ordNet, &ordStage, &qrisAt, &ordSvcCode, &ordTitle); qerr == nil && ordID != uuid.Nil && qrisAt == nil &&
			(ordStage == StageSapaanAwal || ordStage == StageMenungguForm || ordStage == StageValidasiForm || ordStage == StageGaliKebutuhan) {
			var bPay json.RawMessage
			_ = s.pool.QueryRow(ctx, `SELECT payment_settings FROM brands WHERE id = $1`, brandID).Scan(&bPay)
			if dpAmt, dpPct, _, needsOwner, _ := resolveDPForService(ordSvcCode, ordTitle, ordNet, bPay); !needsOwner && dpAmt > 0 {
				_, _ = s.pool.Exec(ctx, `
					UPDATE orders
					SET agent_stage = $2, status = 'awaiting_initial_payment',
					    dp_percent = $3, dp_amount = $4, dp_offered_amount = $4,
					    dp_offered_at = COALESCE(dp_offered_at, NOW()),
					    last_question_type = 'confirm_dp', updated_at = NOW()
					WHERE id = $1
				`, ordID, StageMenungguSetujuDP, dpPct, dpAmt)
				if _, liveGW := s.liveGOWA(); liveGW {
					s.triggerOrderSummaryIfEmptyAsync(ordID)
				}
			}
		}
	}

	// Record live LLM audit row for token/cost visibility
	var agentIDPtr *uuid.UUID
	if agent.ID != uuid.Nil {
		aid := agent.ID
		agentIDPtr = &aid
	}
	structBytes, _ := json.Marshal(out)
	intent := strings.TrimSpace(out.Intent)
	if intent == "" {
		if a, ok := stageCtx["action"].(string); ok {
			intent = a
		}
	}
	stageName, _ := stageCtx["stage"].(string)
	actionName, _ := stageCtx["action"].(string)
	usageDetail := strings.TrimSpace("Alur order Stage 1 · " + stageName)
	if actionName != "" {
		usageDetail += " (" + actionName + ")"
	}
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, prompt_version, intent, draft_reply, structured_out, tokens_in, tokens_out, cost_idr, status, usage_purpose, usage_detail)
		VALUES ($1,$2,$3,$4,1,$5,'ui-training-v1',$6,$7,$8,$9,$10,$11,'sent','stage1_reply',$12)
	`, uuid.New(), brandID, agentIDPtr, convID, out.ModelID, intent, reply, structBytes, out.TokensIn, out.TokensOut, out.CostIDR, usageDetail)
	return reply
}

// escalateLiveAIIssueToOwner suppresses any static/fallback reply to the client on real WhatsApp,
// records an escalated ai_runs audit row, and routes the internal alert through triggerAIEscalation
// so Owner WA replies (quoted or single-open fallback) are automatically polished and relayed to the client.
func (s *Server) escalateLiveAIIssueToOwner(
	ctx context.Context,
	brandID, convID, agentID uuid.UUID,
	deviceID, clientWAJID, clientName, userMsg, modelID, reason string,
) {
	var agentIDPtr *uuid.UUID
	if agentID != uuid.Nil {
		aid := agentID
		agentIDPtr = &aid
	}
	runID := uuid.New()
	var runPtr *uuid.UUID
	if _, rerr := s.pool.Exec(ctx, `
		INSERT INTO ai_runs (id, brand_id, agent_id, conversation_id, chat_version, model_id, prompt_version, intent, status, error_message)
		VALUES ($1,$2,$3,$4,1,$5,'ui-training-v1','escalated_owner','escalated_owner',$6)
	`, runID, brandID, agentIDPtr, convID, modelID, reason); rerr == nil {
		runPtr = &runID
	} else {
		slog.Warn("ai_runs audit insert failed on live AI hold", "brand_id", brandID, "conv_id", convID, "err", rerr)
	}

	clientPhone := strings.Split(strings.TrimSpace(clientWAJID), "@")[0]
	convPtr := convID
	_, err := s.triggerAIEscalation(ctx, escalationParams{
		BrandID:        brandID,
		ConversationID: &convPtr,
		AIRunID:        runPtr,
		DeviceID:       strings.TrimSpace(deviceID),
		CustomerName:   strings.TrimSpace(clientName),
		CustomerPhone:  clientPhone,
		CustomerWAJID:  strings.TrimSpace(clientWAJID),
		ClientMessage:  strings.TrimSpace(userMsg),
		IdempotencyKey: fmt.Sprintf("live-hold:%s:%s", convID.String(), runID.String()),
		ReasonCategory: "fallback_owner",
		Summary:        fmt.Sprintf("AI menahan balasan (%s). Mohon arahan untuk membalas klien.", reason),
		Question:       strings.TrimSpace(userMsg),
	})
	if err != nil {
		slog.Warn("failed to trigger escalation from live AI hold", "brand_id", brandID, "conv_id", convID, "err", err)
	}
}

func isSimpleGreetingOrPing(msg string) bool {
	s := strings.ToLower(strings.TrimSpace(msg))
	s = strings.Trim(s, ".,!?😊🙏")
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 28 {
		return false
	}
	exact := map[string]bool{
		"halo": true, "hallo": true, "hai": true, "hi": true, "hello": true,
		"halo kak": true, "hallo kak": true, "hai kak": true, "hi kak": true,
		"kak": true, "min": true, "admin": true, "p": true, "ping": true, "permisi": true,
		"pagi": true, "siang": true, "sore": true, "malam": true,
		"pagi kak": true, "siang kak": true, "sore kak": true, "malam kak": true,
		"selamat pagi": true, "selamat siang": true, "selamat sore": true, "selamat malam": true,
		"assalamualaikum": true, "assalamu'alaikum": true, "punten": true,
	}
	return exact[s]
}

func isShortAffirmative(msg string) bool {
	s := strings.ToLower(strings.TrimSpace(msg))
	s = strings.Trim(s, ".,!?😊🙏")
	s = strings.TrimSpace(s)
	exact := map[string]bool{
		"boleh": true, "boleh kak": true, "mau": true, "mau kak": true,
		"iya": true, "iya kak": true, "ya": true, "ya kak": true,
		"ok": true, "oke": true, "oke kak": true, "ok kak": true,
		"siap": true, "siap kak": true, "gas": true, "gas kak": true,
		"lanjut": true, "lanjut kak": true, "yuk": true, "cocok": true,
		"boleh banget": true, "mau dong": true, "kirim": true, "kirim kak": true,
		"baik": true, "baik kak": true, "baik min": true, "oke siap": true,
		"makasih": true, "makasih kak": true, "terima kasih": true, "terima kasih kak": true,
		"oke makasih": true, "ditunggu": true, "ditunggu kak": true, "saya tunggu": true,
		"saya tunggu ya": true, "baik saya tunggu": true, "baik kak saya tunggu": true,
	}
	return exact[s]
}

func isExplicitServiceSwitch(msg string) bool {
	l := normalizeTypoText(strings.TrimSpace(msg))
	for _, kw := range []string{"jadinya", "ganti ke", "ganti ", "pindah ke", "ubah ke", "gak jadi", "ga jadi", "nggak jadi", "batal ", "aja kak", "aja deh", "saja kak"} {
		if strings.Contains(l, kw) {
			return true
		}
	}
	return false
}
