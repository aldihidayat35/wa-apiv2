package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeSumoPodBaseURL(t *testing.T) {
	cases := []struct {
		in   string
		base string
		root string
	}{
		{"", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
		{"https://ai.sumopod.com", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
		{"https://ai.sumopod.com/v1/", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
		{"https://ai.sumopod.com/v1/chat/completions", "https://ai.sumopod.com/v1", "https://ai.sumopod.com"},
	}
	for _, tc := range cases {
		gotBase, gotRoot := normalizeSumoPodBaseURL(tc.in)
		if gotBase != tc.base || gotRoot != tc.root {
			t.Fatalf("normalizeSumoPodBaseURL(%q) = (%q, %q), want (%q, %q)", tc.in, gotBase, gotRoot, tc.base, tc.root)
		}
	}
}

func TestSumoPodTestConnectionAndFencedDraft(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer sk-valid-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"Invalid API key provided"}}`))
			return
		}
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat/completions":
			var req struct {
				Model    string `json:"model"`
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if len(req.Messages) == 2 {
				_, _ = w.Write([]byte(`{
					"model": "glm-5.3-flash",
					"choices": [{"message": {"content": "` + "```json\\n{\\\"intent\\\":\\\"general_inquiry\\\",\\\"draft_reply\\\":\\\"Halo kak!\\\"}\\n```" + `"}}],
					"usage": {"prompt_tokens": 120, "completion_tokens": 30}
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"model": "glm-5.3-flash",
				"choices": [{"message": {"content": "OK"}}],
				"usage": {"prompt_tokens": 15, "completion_tokens": 2}
			}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v2/user/info":
			_, _ = w.Write([]byte(`{"max_budget": 3.0, "spend": 0.25}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// 1. Valid key -> OK with balance
	p := NewSumoPodProvider(srv.URL, "sk-valid-key", "glm-5.3-flash")
	res := p.TestConnection(context.Background())
	if !res.OK || res.Reply != "OK" || res.ResolvedModel != "glm-5.3-flash" {
		t.Fatalf("unexpected TestConnection success result: %+v", res)
	}
	if res.BalanceUSD == nil || *res.BalanceUSD != 2.75 {
		t.Fatalf("expected BalanceUSD=2.75, got %+v", res.BalanceUSD)
	}

	// 2. Invalid key -> OK=false with 401 message
	bad := NewSumoPodProvider(srv.URL, "sk-wrong", "glm-5.3-flash")
	badRes := bad.TestConnection(context.Background())
	if badRes.OK || badRes.HTTPStatus != 401 || !strings.Contains(badRes.Error, "Invalid API key") {
		t.Fatalf("unexpected TestConnection error result: %+v", badRes)
	}

	// 3. GenerateDraft handles fenced JSON cleanly & forwards SystemPrompt + ServiceCatalog
	draft, err := p.GenerateDraft(context.Background(), Request{
		CustomerName:   "Aldi",
		MessageText:    "Halo",
		SystemPrompt:   "Sapa singkat ramah",
		ServiceCatalog: []string{"Makalah Akademik (Rp250.000)"},
	})
	if err != nil {
		t.Fatalf("GenerateDraft failed: %v", err)
	}
	if draft.DraftReply != "Halo kak!" || draft.TokensIn != 120 || draft.TokensOut != 30 {
		t.Fatalf("unexpected GenerateDraft output: %+v", draft)
	}
}

func TestSumoPodReasoningEffortAnalysisAnd400Fallback(t *testing.T) {
	var seenAttempts []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seenAttempts = append(seenAttempts, body)
		w.Header().Set("Content-Type", "application/json")
		if _, hasRE := body["reasoning_effort"]; hasRE && r.Header.Get("X-Reject-RE") == "1" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"unsupported parameter: reasoning_effort"}}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"model": "glm-5.3-flash",
			"choices": [{"message": {"content": "{\"analysis\":{\"client_goal\":\"tanya kompatibilitas tugas\",\"topic_order_state\":\"belum ada order aktif\",\"verified_facts\":[\"file UAS 4 esai terbaca\"],\"assumptions_blocked\":[\"jangan bilang diteruskan ke tim pengerja\"],\"decision\":\"jawab bisa dan tawarkan lanjut order\"},\"intent\":\"ask_capability\",\"draft_reply\":\"Bisa, Kak 😊 Mau lanjut dibuatkan ordernya?\"}"}}],
			"usage": {"prompt_tokens": 200, "completion_tokens": 80}
		}`))
	}))
	defer srv.Close()

	// 1. Default temperature=0.2, reasoning_effort="high", and structured analysis parsed before draft_reply
	p := NewSumoPodProvider(srv.URL, "sk-test", "glm-5.3-flash")
	out, err := p.GenerateDraft(context.Background(), Request{
		MessageText:     "Kalau tugas tadi disesuaikan dengan skripsi saya bisa?",
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatalf("GenerateDraft failed: %v", err)
	}
	if len(seenAttempts) != 1 {
		t.Fatalf("expected 1 HTTP attempt, got %d", len(seenAttempts))
	}
	if gotTemp, _ := seenAttempts[0]["temperature"].(float64); gotTemp != 0.2 {
		t.Fatalf("expected default temperature=0.2, got %v", seenAttempts[0]["temperature"])
	}
	if gotRE, _ := seenAttempts[0]["reasoning_effort"].(string); gotRE != "high" {
		t.Fatalf("expected reasoning_effort=high, got %v", seenAttempts[0]["reasoning_effort"])
	}
	if out.Analysis == nil || out.Analysis.TopicOrderState != "belum ada order aktif" || len(out.Analysis.VerifiedFacts) != 1 {
		t.Fatalf("expected parsed structured analysis, got %+v", out.Analysis)
	}

	// 2. HTTP 400 rejecting reasoning_effort gracefully retries without it
	seenAttempts = nil
	srvReject := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		seenAttempts = append(seenAttempts, body)
		w.Header().Set("Content-Type", "application/json")
		if _, hasRE := body["reasoning_effort"]; hasRE {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"reasoning_effort not supported"}}`))
			return
		}
		_, _ = w.Write([]byte(`{
			"model": "glm-5.3-flash",
			"choices": [{"message": {"content": "{\"intent\":\"greeting\",\"draft_reply\":\"Halo, Kak!\"}"}}],
			"usage": {"prompt_tokens": 90, "completion_tokens": 15}
		}`))
	}))
	defer srvReject.Close()

	p2 := NewSumoPodProvider(srvReject.URL, "sk-test", "glm-5.3-flash")
	out2, err := p2.GenerateDraft(context.Background(), Request{
		MessageText:     "Halo",
		ReasoningEffort: "high",
	})
	if err != nil {
		t.Fatalf("expected 400 fallback to succeed, got %v", err)
	}
	if len(seenAttempts) != 2 || out2.DraftReply != "Halo, Kak!" || out2.Analysis != nil {
		t.Fatalf("expected 2 attempts with backwards-compatible nil Analysis, got attempts=%d out=%+v", len(seenAttempts), out2)
	}
}
