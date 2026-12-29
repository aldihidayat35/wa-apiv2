package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type AdminCopilotHistoryTurn struct {
	Role    string `json:"role"` // "user" | "assistant"
	Content string `json:"content"`
}

type AdminCopilotChatLine struct {
	Sender     string `json:"sender"` // "Klien" | "Admin"
	Time       string `json:"time,omitempty"`
	Body       string `json:"body"`
	Attachment string `json:"attachment,omitempty"`
}

type AdminCopilotDocument struct {
	Filename string `json:"filename"`
	Kind     string `json:"kind"`
	Excerpt  string `json:"excerpt"`
}

type AdminCopilotOrderSummary struct {
	OrderID       string `json:"order_id"`
	OrderCode     string `json:"order_code"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	PaymentStatus string `json:"payment_status"`
	NetAmount     int64  `json:"net_amount"`
	PaidAmount    int64  `json:"paid_amount"`
	IsRecorded    bool   `json:"is_recorded"`
	SummaryText   string `json:"summary_text,omitempty"`
}

type AdminCopilotRevisionSummary struct {
	RevisionID      string `json:"revision_id"`
	OrderID         string `json:"order_id,omitempty"`
	Title           string `json:"title"`
	Status          string `json:"status"`
	RevisionSummary string `json:"revision_summary"`
	DeadlineNote    string `json:"deadline_note,omitempty"`
}

type AdminCopilotServiceCatalog struct {
	ServiceID    string `json:"service_id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	BasePrice    int64  `json:"base_price"`
	IsFixedPrice bool   `json:"is_fixed_price"`
	FreeRevLimit int    `json:"free_rev_limit"`
	IsActive     bool   `json:"is_active"`
}

type AdminCopilotRequest struct {
	BrandName       string                        `json:"brand_name"`
	CustomerLabel   string                        `json:"customer_label"`
	Question        string                        `json:"question"`
	ChatMessages    []AdminCopilotChatLine        `json:"chat_messages"`
	Documents       []AdminCopilotDocument        `json:"documents,omitempty"`
	VisionNotes     []string                      `json:"vision_notes,omitempty"`
	ExistingOrders  []AdminCopilotOrderSummary    `json:"existing_orders,omitempty"`
	ExistingRevs    []AdminCopilotRevisionSummary `json:"existing_revisions,omitempty"`
	CatalogServices []AdminCopilotServiceCatalog  `json:"catalog_services,omitempty"`
	CopilotHistory  []AdminCopilotHistoryTurn     `json:"copilot_history,omitempty"`
	ReasoningEffort string                        `json:"-"`
}

type AdminCopilotProposedAction struct {
	Type             string `json:"type"` // "record_revision" | "record_order"
	OrderID          string `json:"order_id,omitempty"`
	OrderCode        string `json:"order_code,omitempty"`
	Title            string `json:"title,omitempty"`
	RevisionSummary  string `json:"revision_summary,omitempty"`
	DeadlineNote     string `json:"deadline_note,omitempty"`
	AttachedFilename string `json:"attached_filename,omitempty"`
	ServiceID        string `json:"service_id,omitempty"`
	ServiceName      string `json:"service_name,omitempty"`
	Notes            string `json:"notes,omitempty"`
	PriceTotal       int64  `json:"price_total,omitempty"`
	DPAmount         int64  `json:"dp_amount,omitempty"`
	PaymentStatus    string `json:"payment_status,omitempty"` // "unpaid" | "dp_paid" | "paid_full"
}

type AdminCopilotResponse struct {
	Answer         string                      `json:"answer"`
	ProposedAction *AdminCopilotProposedAction `json:"proposed_action,omitempty"`
	ModelID        string                      `json:"model_id"`
	TokensIn       int                         `json:"tokens_in"`
	TokensOut      int                         `json:"tokens_out"`
	CostIDR        int64                       `json:"cost_idr"`
}

func (p *SumoPodProvider) AnalyzeAdminCopilotQuery(ctx context.Context, req AdminCopilotRequest) (AdminCopilotResponse, error) {
	if p.baseURL == "" || p.apiKey == "" {
		return AdminCopilotResponse{}, fmt.Errorf("kredensial SumoPod belum dikonfigurasi")
	}
	sys := `Kamu adalah Asisten AI Internal khusus untuk Owner/Admin pada dashboard WhatsApp bisnis (bukan untuk dikirim langsung ke klien).
Tugasmu: membaca seluruh data chat_messages, documents, vision_notes, existing_orders, existing_revisions, catalog_services, dan copilot_history, lalu menjawab pertanyaan admin secara akurat, ringkas, dan rapi.

ATURAN WAJIB:
1. Jawab HANYA berdasarkan fakta yang tersedia di konteks. Jika suatu informasi tidak ada di chat/dokumen, katakan dengan jujur bahwa data tersebut belum ditemukan.
2. Format jawaban (` + "`answer`" + `) dalam Bahasa Indonesia yang rapi dan mudah discan:
   - Gunakan daftar bernomor (1., 2., 3.) bila merinci beberapa poin.
   - Selalu berikan baris kosong sebelum paragraf lanjutan setelah daftar.
   - Singkat, jelas, langsung ke inti.
3. Kapan mengisi ` + "`proposed_action`" + `:
   - Isi ` + "`proposed_action`" + ` HANYA jika memang relevan untuk dicatat sebagai revisi (` + "`\"record_revision\"`" + `) atau pesanan (` + "`\"record_order\"`" + `), misalnya saat admin menanyakan poin revisi/detail order atau saat ada permintaan revisi/order nyata di chat yang belum tercatat.
   - Untuk pertanyaan informasional umum (misal: "ringkas chat ini", "kapan deadline?", "sudah bayar berapa?", "apa yang dibahas?"), WAJIB isi ` + "`\"proposed_action\": null`" + `.
4. Jika ` + "`proposed_action.type == \"record_revision\"`" + `:
   - ` + "`order_id`" + `: isi UUID dari ` + "`existing_orders`" + ` jika cocok, atau ` + "`\"\"`" + ` (kosong) jika revisi untuk order lama yang belum tercatat di sistem.
   - ` + "`order_code`" + `: kode pesanan bila ada di ` + "`existing_orders`" + `.
   - ` + "`title`" + `: judul singkat pekerjaan yang direvisi (mis. "Revisi Artikel Bahasa Inggris").
   - ` + "`revision_summary`" + `: daftar bernomor formal & detail semua poin revisi yang siap di-copy ke worker. DILARANG mencantumkan nama klien, nomor WA, harga, atau kata "owner".
   - ` + "`deadline_note`" + `: tenggat revisi jika disebut di chat.
   - ` + "`attached_filename`" + `: nama file lampiran terkait jika ada di chat/documents.
5. Jika ` + "`proposed_action.type == \"record_order\"`" + `:
   - ` + "`service_id`" + ` & ` + "`service_name`" + `: cocokkan dengan ` + "`catalog_services`" + ` bila relevan (kosongkan ` + "`service_id`" + ` jika benar-benar tidak ada yang cocok).
   - ` + "`title`" + `: judul singkat dan jelas tugas/pesanan.
   - ` + "`notes`" + `: instruksi tugas formal & terstruktur untuk worker (bullet/list rapi). DILARANG mencantumkan nama klien, nomor WA, harga/DP, kata "owner", atau narasi obrolan tidak penting.
   - ` + "`price_total`" + `: angka rupiah penuh tanpa titik jika ada kesepakatan harga atau harga katalog pasti (0 jika belum diketahui).
   - ` + "`dp_amount`" + `: angka rupiah DP jika disebut di chat (0 jika belum diketahui).
   - ` + "`payment_status`" + `: salah satu dari "unpaid", "dp_paid", atau "paid_full" sesuai fakta di chat.
   - ` + "`deadline_note`" + `: tenggat waktu tugas jika disebut di chat.

Balas STRICTLY dalam JSON valid dengan struktur persis:
{
  "answer": "teks jawaban rapi untuk admin",
  "proposed_action": null
}
atau jika ada saran pencatatan:
{
  "answer": "teks jawaban rapi untuk admin",
  "proposed_action": {
    "type": "record_revision" | "record_order",
    "order_id": "",
    "order_code": "",
    "title": "",
    "revision_summary": "",
    "deadline_note": "",
    "attached_filename": "",
    "service_id": "",
    "service_name": "",
    "notes": "",
    "price_total": 0,
    "dp_amount": 0,
    "payment_status": "unpaid"
  }
}`

	userBytes, _ := json.Marshal(req)
	reqMap := map[string]any{
		"model": p.modelID,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": string(userBytes)},
		},
		"max_tokens":      6144,
		"temperature":     0.2,
		"response_format": map[string]string{"type": "json_object"},
	}
	if eff := strings.TrimSpace(strings.ToLower(req.ReasoningEffort)); eff == "low" || eff == "medium" || eff == "high" || eff == "minimal" || eff == "none" {
		reqMap["reasoning_effort"] = eff
	}

	body, _ := json.Marshal(reqMap)
	status, raw, err := p.doChatCompletion(ctx, body)
	if err != nil {
		return AdminCopilotResponse{}, err
	}
	if status == http.StatusBadRequest {
		delete(reqMap, "response_format")
		delete(reqMap, "reasoning_effort")
		body, _ = json.Marshal(reqMap)
		status, raw, err = p.doChatCompletion(ctx, body)
		if err != nil {
			return AdminCopilotResponse{}, err
		}
	}
	if status < 200 || status >= 300 {
		return AdminCopilotResponse{}, fmt.Errorf("SumoPod %s", parseOpenAIErrorMessage(raw, status))
	}

	var oai struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &oai); err != nil || len(oai.Choices) == 0 {
		return AdminCopilotResponse{}, fmt.Errorf("respons Asisten AI tidak valid")
	}

	rawContent := strings.TrimSpace(oai.Choices[0].Message.Content)
	cleaned := stripCodeFences(rawContent)
	var out AdminCopilotResponse
	if err := json.Unmarshal([]byte(cleaned), &out); err != nil || strings.TrimSpace(out.Answer) == "" {
		// Graceful fallback: return raw text without proposed action so admin still gets readable prose.
		out.Answer = strings.TrimSpace(cleaned)
		if out.Answer == "" {
			out.Answer = rawContent
		}
		out.ProposedAction = nil
	}
	if out.ProposedAction != nil {
		t := strings.TrimSpace(strings.ToLower(out.ProposedAction.Type))
		if t != "record_revision" && t != "record_order" {
			out.ProposedAction = nil
		} else {
			out.ProposedAction.Type = t
		}
	}
	out.ModelID = p.modelID
	out.TokensIn = oai.Usage.PromptTokens
	out.TokensOut = oai.Usage.CompletionTokens
	out.CostIDR = estimateCostIDR(p.modelID, out.TokensIn, out.TokensOut)
	return out, nil
}
