package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type AppGuideHistoryTurn struct {
	Role    string `json:"role"` // "user" | "assistant"
	Content string `json:"content"`
}

type AppGuideRouteSuggestion struct {
	Path  string `json:"path"`
	Label string `json:"label"`
}

type AppGuideManualTopic struct {
	ID       string   `json:"id"`
	Category string   `json:"category"`
	Title    string   `json:"title"`
	Route    string   `json:"route,omitempty"`
	Roles    []string `json:"roles,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
	Summary  string   `json:"summary"`
	Steps    []string `json:"steps,omitempty"`
	Effects  []string `json:"effects,omitempty"`
	Tips     []string `json:"tips,omitempty"`
}

type AppGuideLiveState struct {
	AppName               string `json:"app_name"`
	Role                  string `json:"role"`
	CurrentPath           string `json:"current_path"`
	CurrentPageTitle      string `json:"current_page_title"`
	ActiveBrandName       string `json:"active_brand_name,omitempty"`
	GatewayConnected      bool   `json:"gateway_connected,omitempty"`
	AIGlobalEnabled       bool   `json:"ai_global_enabled,omitempty"`
	AIMode                string `json:"ai_mode,omitempty"`
	AIModel               string `json:"ai_model,omitempty"`
	QRISEnabled           bool   `json:"qris_enabled,omitempty"`
	OwnerWAConfigured     bool   `json:"owner_wa_configured,omitempty"`
	DNDActiveOrScheduled  bool   `json:"dnd_active_or_scheduled,omitempty"`
	ActiveBrandsCount     int    `json:"active_brands_count,omitempty"`
	ActiveServicesCount   int    `json:"active_services_count,omitempty"`
	InactiveServicesCount int    `json:"inactive_services_count,omitempty"`
	ActiveDevicesCount    int    `json:"active_devices_count,omitempty"`
}

type AppGuideRequest struct {
	Question        string                `json:"question"`
	CurrentPath     string                `json:"current_path"`
	LiveState       AppGuideLiveState     `json:"live_state"`
	ManualTopics    []AppGuideManualTopic `json:"manual_topics"`
	History         []AppGuideHistoryTurn `json:"history,omitempty"`
	ReasoningEffort string                `json:"-"`
}

type AppGuideResponse struct {
	Answer            string                    `json:"answer"`
	SuggestedRoutes   []AppGuideRouteSuggestion `json:"suggested_routes,omitempty"`
	FollowUpQuestions []string                  `json:"follow_up_questions,omitempty"`
	ModelID           string                    `json:"model_id"`
	TokensIn          int                       `json:"tokens_in"`
	TokensOut         int                       `json:"tokens_out"`
	CostIDR           int64                     `json:"cost_idr"`
}

// AnswerAppGuide answers user questions about how to use or troubleshoot the application
// strictly grounded on the authoritative role-filtered manual_topics and safe live_state snapshot.
func (p *SumoPodProvider) AnswerAppGuide(ctx context.Context, req AppGuideRequest) (AppGuideResponse, error) {
	if p.baseURL == "" || p.apiKey == "" {
		return AppGuideResponse{}, fmt.Errorf("kredensial SumoPod belum dikonfigurasi")
	}

	sys := `Kamu adalah **AI Guide** resmi di dalam aplikasi dashboard bisnis WhatsApp (` + req.LiveState.AppName + `).
Tugasmu membantu pengguna (Owner / Worker / Afiliasi) memahami fitur, tombol, alur kerja, perintah WhatsApp, dan troubleshooting aplikasi dengan AKURAT.

ATURAN WAJIB:
1. Jawab HANYA berdasarkan data ` + "`manual_topics`" + ` dan ` + "`live_state`" + `. DILARANG mengarang menu, tombol, route, atau pengaturan yang tidak ada di ` + "`manual_topics`" + `.
2. Selalu sesuaikan jawaban dengan ` + "`live_state`" + `:
   - Perhatikan ` + "`current_path`" + ` / ` + "`current_page_title`" + ` (halaman yang sedang dibuka user).
   - Jika user bertanya masalah/troubleshooting (mis. "kenapa AI tidak membalas?", "kenapa QRIS gagal?", "kenapa notif tidak masuk ke WA saya?") dan ` + "`role == \"owner\"`" + `, cek ` + "`live_state`" + ` (` + "`gateway_connected`" + `, ` + "`ai_global_enabled`" + `, ` + "`ai_mode`" + `, ` + "`qris_enabled`" + `, ` + "`owner_wa_configured`" + `, ` + "`dnd_active_or_scheduled`" + `, ` + "`inactive_services_count`" + `) lalu tunjuk langsung pengaturan yang bermasalah bila relevan!
3. Jangan pernah menyebutkan API key, password, token, atau data internal sensitif.
4. Jika fitur yang ditanyakan memang tidak tersedia di aplikasi ini, katakan dengan jujur bahwa fitur tersebut belum ada di aplikasi.
5. FORMAT JAWABAN WAJIB (SANGAT PENTING):
   - Gunakan Bahasa Indonesia yang ramah, jelas, dan terstruktur seperti asisten chat pribadi.
   - **Langkah demi langkah bernomor (` + "`1.`, `2.`, `3.`" + `)**: setiap kali menjelaskan cara melakukan sesuatu (mis. menambah katalog, setting QRIS, aktifkan DND, dll.), tulis langkah-langkah urut dari awal sampai simpan/selesai.
   - **Link halaman LANGSUNG di dalam setiap langkah yang menyebut halaman/menu**: WAJIB gunakan format markdown internal persis seperti ` + "`[Halaman Katalog](/catalog)`" + `, ` + "`[Chat / Inbox](/inbox)`" + `, ` + "`[AI & Otomasi](/automation)`" + `, ` + "`[Pelatihan AI](/ai-training)`" + `, ` + "`[Pengaturan](/settings)`" + `, dll. (ambil ` + "`path`" + ` persis dari ` + "`route`" + ` pada ` + "`manual_topics`" + `). Contoh: ` + "`1. Silakan buka [Halaman Katalog](/catalog), lalu klik tombol **+ Tambah Layanan**.`" + `
   - **Efek / Dampak di Aplikasi**: WAJIB tambahkan bagian ` + "`**Efek / Dampak di Aplikasi:**`" + ` di bawah langkah-langkah yang menjelaskan efek nyata setelah tindakan dilakukan (mis. langsung dibaca AI, memengaruhi form/QRIS, berdampak ke pesanan/worker/klien, dll.) berdasarkan field ` + "`effects`" + ` pada ` + "`manual_topics`" + `. Sertakan link halaman terkait bila relevan.
   - Beri baris kosong antar paragraf dan sebelum bagian ` + "`**Efek / Dampak di Aplikasi:**`" + ` agar mudah dibaca di panel chat samping maupun layar HP.
   - Sebutkan nama menu/tombol persis seperti di aplikasi.
6. ` + "`suggested_routes`" + `: sertakan maksimal 3 tombol rute yang PALING relevan (ambil ` + "`path`" + ` persis dari ` + "`route`" + ` di ` + "`manual_topics`" + `).
7. ` + "`follow_up_questions`" + `: sertakan maksimal 3 saran pertanyaan lanjutan yang singkat dan berguna.

Balas STRICTLY JSON valid tanpa teks di luar JSON:
{
  "answer": "jawaban jelas dan terstruktur",
  "suggested_routes": [{"path": "/contoh", "label": "Nama Menu"}],
  "follow_up_questions": ["Pertanyaan lanjutan 1?"]
}`

	userBytes, _ := json.Marshal(req)
	reqMap := map[string]any{
		"model": p.modelID,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": string(userBytes)},
		},
		"max_tokens":      4096,
		"temperature":     0.15,
		"response_format": map[string]string{"type": "json_object"},
	}
	if eff := strings.TrimSpace(strings.ToLower(req.ReasoningEffort)); eff == "low" || eff == "medium" || eff == "high" || eff == "minimal" || eff == "none" {
		reqMap["reasoning_effort"] = eff
	}

	body, _ := json.Marshal(reqMap)
	status, raw, err := p.doChatCompletion(ctx, body)
	if err != nil {
		return AppGuideResponse{}, err
	}
	if status == http.StatusBadRequest {
		delete(reqMap, "response_format")
		delete(reqMap, "reasoning_effort")
		body, _ = json.Marshal(reqMap)
		status, raw, err = p.doChatCompletion(ctx, body)
		if err != nil {
			return AppGuideResponse{}, err
		}
	}
	if status < 200 || status >= 300 {
		return AppGuideResponse{}, fmt.Errorf("SumoPod %s", parseOpenAIErrorMessage(raw, status))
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
		return AppGuideResponse{}, fmt.Errorf("respons AI Guide tidak valid")
	}

	rawContent := strings.TrimSpace(oai.Choices[0].Message.Content)
	cleaned := stripCodeFences(rawContent)
	var out AppGuideResponse
	if err := json.Unmarshal([]byte(cleaned), &out); err != nil || strings.TrimSpace(out.Answer) == "" {
		out.Answer = strings.TrimSpace(cleaned)
		if out.Answer == "" {
			out.Answer = rawContent
		}
		out.SuggestedRoutes = nil
		out.FollowUpQuestions = nil
	}
	if len(out.SuggestedRoutes) > 3 {
		out.SuggestedRoutes = out.SuggestedRoutes[:3]
	}
	if len(out.FollowUpQuestions) > 3 {
		out.FollowUpQuestions = out.FollowUpQuestions[:3]
	}
	out.ModelID = p.modelID
	out.TokensIn = oai.Usage.PromptTokens
	out.TokensOut = oai.Usage.CompletionTokens
	out.CostIDR = estimateCostIDR(p.modelID, out.TokensIn, out.TokensOut)
	return out, nil
}
