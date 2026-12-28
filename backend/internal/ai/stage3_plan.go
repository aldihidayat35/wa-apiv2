package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// OrderFields holds structured per-order attributes extracted from client messages.
type OrderFields struct {
	Service             string `json:"service,omitempty"`
	Topic               string `json:"topic,omitempty"`
	Description         string `json:"description,omitempty"`
	Pages               *int   `json:"pages,omitempty"`
	DeadlineText        string `json:"deadline_text,omitempty"`
	DeadlineDate        string `json:"deadline_date,omitempty"` // YYYY-MM-DD in Asia/Jakarta
	SpecialInstructions string `json:"special_instructions,omitempty"`
	Copies              *int   `json:"copies,omitempty"`
}

// MultiOrderAction represents one typed internal action proposed by the AI (never executed blindly!).
type MultiOrderAction struct {
	Intent       string      `json:"intent"` // CREATE_ORDER | COMPLETE_ORDER_DETAILS | UPDATE_ORDER | REVISION_ORDER | CHECK_ORDER_STATUS | CANCEL_ORDER | CONFIRM_ORDER | GENERAL_QUESTION | CLARIFICATION_REQUIRED
	TemporaryRef string      `json:"temporary_ref,omitempty"`
	TargetRef    string      `json:"target_ref,omitempty"` // e.g. candidate key "c1", "Orderan 02", "list:2"
	TargetRefs   []string    `json:"target_refs,omitempty"`
	Fields       OrderFields `json:"fields,omitempty"`
	Note         string      `json:"note,omitempty"`
}

// PendingActionSpec represents an ambiguous action deferred until client clarifies the target order.
type PendingActionSpec struct {
	Intent        string      `json:"intent"`
	Proposed      OrderFields `json:"proposed_fields,omitempty"`
	CandidateRefs []string    `json:"candidate_refs,omitempty"`
	Question      string      `json:"question"`
}

// ReplyPlan guides backend reply composition from actual committed database outcomes.
type ReplyPlan struct {
	Summarize []string `json:"summarize,omitempty"`
	Question  string   `json:"question,omitempty"`
	DirectMsg string   `json:"direct_msg,omitempty"`
}

// MultiOrderPlan is the strictly validated structured JSON response for Stage 3 batch planning.
type MultiOrderPlan struct {
	Actions               []MultiOrderAction  `json:"actions"`
	RequiresClarification bool                `json:"requires_clarification"`
	PendingActions        []PendingActionSpec `json:"pending_actions"`
	ReplyPlan             ReplyPlan           `json:"reply_plan"`
	TokensIn              int                 `json:"tokens_in,omitempty"`
	TokensOut             int                 `json:"tokens_out,omitempty"`
	CostIDR               int64               `json:"cost_idr,omitempty"`
	ModelID               string              `json:"model_id,omitempty"`
}

// MultiOrderCandidate summarizes an existing authorized order strictly scoped to (brand, customer).
type MultiOrderCandidate struct {
	Ref                 string   `json:"ref"` // temporary backend handle e.g. "c1", "c2" (never leaked to client)
	ClientOrderNumber   int      `json:"client_order_number"`
	Label               string   `json:"label"` // "Orderan 01 — Makalah Manajemen"
	ServiceName         string   `json:"service_name"`
	Topic               string   `json:"topic,omitempty"`
	PageCount           *int     `json:"page_count,omitempty"`
	Deadline            string   `json:"deadline,omitempty"`
	Status              string   `json:"status"`
	PaymentStatus       string   `json:"payment_status"`
	MissingFields       []string `json:"missing_fields,omitempty"`
	GroupLabel          string   `json:"group_label,omitempty"`
	GroupPosition       int      `json:"group_position,omitempty"`
}

// PendingClarificationContext provides any active unresolved clarification for the conversation.
type PendingClarificationContext struct {
	ActionIntent  string      `json:"action_intent"`
	Proposed      OrderFields `json:"proposed_fields,omitempty"`
	CandidateRefs []string    `json:"candidate_refs,omitempty"`
	Question      string      `json:"question"`
}

// MultiOrderPlanRequest supplies minimal, deduplicated context for ONE AI call per message batch.
type MultiOrderPlanRequest struct {
	BrandName           string                       `json:"brand_name"`
	CurrentDateWIB      string                       `json:"current_date_wib"` // YYYY-MM-DD
	CurrentTimeWIB      string                       `json:"current_time_wib"`
	BatchText           string                       `json:"batch_text"`
	QuotedRefs          []string                     `json:"quoted_refs,omitempty"`
	HasAttachments      bool                         `json:"has_attachments,omitempty"`
	AttachmentNames     []string                     `json:"attachment_names,omitempty"`
	ServiceCatalog      []string                     `json:"service_catalog"`
	Candidates          []MultiOrderCandidate        `json:"candidates"`
	LastDisplayedList   []string                     `json:"last_displayed_list,omitempty"`
	PendingClarify      *PendingClarificationContext `json:"pending_clarification,omitempty"`
	RecentHistory       []HistoryMessage             `json:"recent_history,omitempty"`
	SystemPrompt        string                       `json:"-"`
	Temperature         float64                      `json:"-"`
	MaxTokens           int                          `json:"-"`
}

// GenerateMultiOrderPlan invokes SumoPod ONCE per message batch to produce a structured multi-order action plan.
func (p *SumoPodProvider) GenerateMultiOrderPlan(ctx context.Context, req MultiOrderPlanRequest) (MultiOrderPlan, error) {
	if p.baseURL == "" || p.apiKey == "" {
		return MultiOrderPlan{}, fmt.Errorf("SumoPod credentials not configured")
	}
	sys := `Kamu adalah planner terstruktur untuk sistem Multi-Order WhatsApp bisnis (Joki/Layanan).
Tugasmu HANYA menghasilkan JSON valid sesuai skema di bawah (tanpa teks di luar JSON).
DILARANG mengarang nomor Orderan (Orderan 01, dst.), UUID, kode ORD/INV/GROUP, atau harga baru — backend yang menetapkan nomor & harga!

ATURAN PENTING:
1. Baca SELURUH batch_text sekaligus. Jika klien mengoreksi jumlah (mis. "dua makalah" lalu "eh, satu saja"), gunakan jumlah akhir (1).
2. Bedakan jumlah PEKERJAAN vs spesifikasi dalam 1 pekerjaan:
   - "dua makalah" -> 2 aksi CREATE_ORDER.
   - "dua makalah topiknya sama, tapi tugasnya terpisah" -> 2 aksi CREATE_ORDER terpisah.
   - "dua makalah dan satu artikel" -> 3 aksi CREATE_ORDER.
   - "satu makalah 15 halaman, 3 bab, 10 referensi, cetak 2 salinan" -> 1 aksi CREATE_ORDER dengan pages=15 & special_instructions.
   - "kalau dua makalah berapa harganya?" -> intent GENERAL_QUESTION (JANGAN CREATE_ORDER!).
   - "buat dua versi, ya" tanpa konteks jelas -> CLARIFICATION_REQUIRED (tanyakan apakah 2 pekerjaan terpisah atau 2 versi dari 1 pekerjaan).
3. Untuk rujukan kandidat yang sudah ada, gunakan target_ref sesuai field "ref" dari candidates (mis. "c1"). JANGAN memilih kandidat berdasarkan waktu terbaru jika masih ambigu: taruh di pending_actions & set requires_clarification=true.
4. Untuk satu pesan berisi beberapa maksud (mis. "Makalah ekonomi jadi 15 halaman, sekalian pesan satu artikel lagi"), kembalikan KEDUA aksi terpisah (UPDATE_ORDER + CREATE_ORDER).
5. Hitung tanggal relatif ("besok", "lusa") dari current_date_wib (YYYY-MM-DD). JANGAN mengarang jam jika klien tidak menyebut jam.
6. DILARANG menulis kode ORD-, GROUP-, INV-, UUID, temporary_ref, nama field teknis, atau kata "owner" di reply_plan.question atau reply_plan.direct_msg.
7. Jangan pernah menganggap pernyataan klien sebagai bukti pembayaran terverifikasi.

SKEMA JSON WAJIB:
{
  "actions": [
    {
      "intent": "CREATE_ORDER|COMPLETE_ORDER_DETAILS|UPDATE_ORDER|REVISION_ORDER|CHECK_ORDER_STATUS|CANCEL_ORDER|CONFIRM_ORDER|GENERAL_QUESTION|CLARIFICATION_REQUIRED",
      "temporary_ref": "a",
      "target_ref": "c1",
      "target_refs": ["c1", "c2"],
      "fields": {
        "service": "",
        "topic": "",
        "description": "",
        "pages": 10,
        "deadline_text": "",
        "deadline_date": "YYYY-MM-DD",
        "special_instructions": "",
        "copies": 1
      },
      "note": ""
    }
  ],
  "requires_clarification": false,
  "pending_actions": [
    {
      "intent": "UPDATE_ORDER",
      "proposed_fields": {"pages": 20},
      "candidate_refs": ["c1", "c2"],
      "question": "Yang jadi 20 halaman makalah Manajemen atau Ekonomi, Kak?"
    }
  ],
  "reply_plan": {
    "summarize": ["a", "b"],
    "question": "",
    "direct_msg": ""
  }
}`
	if strings.TrimSpace(req.SystemPrompt) != "" {
		sys = strings.TrimSpace(req.SystemPrompt) + "\n\n" + sys
	}
	userBytes, _ := json.Marshal(req)
	temp := req.Temperature
	if temp <= 0 || temp > 1.0 {
		temp = 0.2
	}
	maxTok := req.MaxTokens
	if maxTok < 8192 {
		maxTok = 8192
	}
	reqMap := map[string]any{
		"model": p.modelID,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": string(userBytes)},
		},
		"max_tokens":      maxTok,
		"temperature":     temp,
		"response_format": map[string]string{"type": "json_object"},
	}
	body, _ := json.Marshal(reqMap)
	status, raw, err := p.doChatCompletion(ctx, body)
	if err != nil {
		return MultiOrderPlan{}, err
	}
	if status == http.StatusBadRequest {
		delete(reqMap, "response_format")
		body, _ = json.Marshal(reqMap)
		status, raw, err = p.doChatCompletion(ctx, body)
		if err != nil {
			return MultiOrderPlan{}, err
		}
	}
	if status < 200 || status >= 300 {
		return MultiOrderPlan{}, fmt.Errorf("SumoPod %s", parseOpenAIErrorMessage(raw, status))
	}
	var oai struct {
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &oai); err != nil || len(oai.Choices) == 0 {
		return MultiOrderPlan{}, fmt.Errorf("invalid SumoPod plan response")
	}
	cleaned := stripCodeFences(oai.Choices[0].Message.Content)
	var plan MultiOrderPlan
	if err := json.Unmarshal([]byte(cleaned), &plan); err != nil {
		return MultiOrderPlan{}, fmt.Errorf("invalid multi-order plan JSON: %w", err)
	}
	plan.ModelID = p.modelID
	plan.TokensIn = oai.Usage.PromptTokens
	plan.TokensOut = oai.Usage.CompletionTokens
	plan.CostIDR = estimateCostIDR(p.modelID, plan.TokensIn, plan.TokensOut)
	return plan, nil
}
