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
