package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/migrate"
	"github.com/projekgowa/app/internal/seed"
	"github.com/projekgowa/app/internal/ws"
)

func makeMinimalDocx(t *testing.T, text string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatalf("create docx entry: %v", err)
	}
	xmlBody := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` + text + `</w:t></w:r></w:p></w:body></w:document>`
	_, _ = f.Write([]byte(xmlBody))
	_ = zw.Close()
	return buf.Bytes()
}

func TestMultiBrandAIAgentsIsolationUploadAndRouting(t *testing.T) {
	dbURL := "postgres://postgres@127.0.0.1:5432/gowa_biz_test?sslmode=disable"
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil || pool.Ping(ctx) != nil {
		t.Skip("postgres test db unavailable")
	}
	t.Cleanup(pool.Close)
	_, _ = migrate.Run(ctx, pool, "../../migrations")
	_ = seed.Run(ctx, pool)

	cfg := &config.Config{
		AppEnv:          "test",
		Port:            8080,
		Timezone:        "Asia/Jakarta",
		Location:        mustLoc("Asia/Jakarta"),
		SessionSecret:   "test-secret-key-at-least-32-bytes-long",
		SessionTTL:      time.Hour,
		UploadDir:       filepath.Join(t.TempDir(), "uploads"),
		MaxUploadMB:     25,
		SimulationMode:  true,
		GowaMode:        "simulator",
		AIMode:          "simulator",
		AIModel:         "glm-5.3-flash",
		AIGlobalEnabled: true,
	}
	authSvc := auth.NewService(pool, cfg.SessionTTL, false)
	gw := gateway.NewSimulatorGateway("sim-main", "+6281234567890")
	srv := NewServer(cfg, pool, authSvc, gw, ws.NewHub())
	ts := httptest.NewServer(srv)
	defer ts.Close()

	loginRes, err := http.Post(ts.URL+"/api/v1/auth/login", "application/json", strings.NewReader(`{"email":"vera@ping.local","password":"DemoPassword123!"}`))
	if err != nil || loginRes.StatusCode != 200 {
		t.Fatalf("owner login failed: err=%v", err)
	}
	cookies := loginRes.Cookies()
	loginRes.Body.Close()

	doReq := func(method, path, ct string, body io.Reader) *http.Response {
		req, _ := http.NewRequest(method, ts.URL+path, body)
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s failed: %v", method, path, err)
		}
		return res
	}

	// 1. Create Brand B: Undangan Digital
	res := doReq(http.MethodPost, "/api/v1/ai/agents", "application/json", strings.NewReader(`{"name":"Undangan Digital Test","brand_label":"Brand B","personality":"Admin undangan digital ceria"}`))
	if res.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("create brand B failed %d: %s", res.StatusCode, string(b))
	}
	var brandB aiAgentDTO
	_ = json.NewDecoder(res.Body).Decode(&brandB)
	res.Body.Close()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM ai_agents WHERE id=$1`, brandB.ID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM session_ai_agents WHERE device_id IN ('sess-test-b')`)
	})

	// 2. Add Skill, Knowledge, Memory & Example strictly to Brand B
	skRes := doReq(http.MethodPost, "/api/v1/ai/agents/"+brandB.ID.String()+"/skills", "application/json", strings.NewReader(`{
		"name":"Tema Adat Bugis",
		"category":"undangan",
		"activation_mode":"triggered",
		"priority":90,
		"trigger_keywords":["bugis","undangan","adat"],
		"instructions":"Jelaskan paket tema undangan digital adat Bugis."
	}`))
	if skRes.StatusCode != http.StatusCreated {
		t.Fatalf("create skill failed: %d", skRes.StatusCode)
	}
	skRes.Body.Close()

	// Upload DOCX to Brand B Knowledge Base
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("category", "pricelist")
	_ = mw.WriteField("tags", "undangan,tema,bugis")
	p, _ := mw.CreateFormFile("file", "katalog-undangan.docx")
	_, _ = p.Write(makeMinimalDocx(t, "Paket Undangan Digital Adat Bugis mulai Rp150.000 fitur RSVP dan amplop digital."))
	_ = mw.Close()
	upRes := doReq(http.MethodPost, "/api/v1/ai/agents/"+brandB.ID.String()+"/knowledge/upload", mw.FormDataContentType(), &buf)
	if upRes.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(upRes.Body)
		t.Fatalf("docx upload failed %d: %s", upRes.StatusCode, string(b))
	}
	upRes.Body.Close()

	// Upload CSV to Brand B
	var cbuf bytes.Buffer
	cmw := multipart.NewWriter(&cbuf)
	cp, _ := cmw.CreateFormFile("file", "faq-undangan.csv")
	_, _ = cp.Write([]byte("pertanyaan,jawaban\nrevisi tema,Gratis revisi minor 2 kali\n"))
	_ = cmw.Close()
	upCsv := doReq(http.MethodPost, "/api/v1/ai/agents/"+brandB.ID.String()+"/knowledge/upload", cmw.FormDataContentType(), &cbuf)
	if upCsv.StatusCode != http.StatusCreated {
		t.Fatalf("csv upload failed: %d", upCsv.StatusCode)
	}
	upCsv.Body.Close()

	// Memory safety check: forbidden key rejected, benign key accepted
	applied := srv.applyAutoMemories(ctx, brandB.ID, "628111999888@s.whatsapp.net", "Rina", []ai.MemoryUpdate{
		{Key: "status_pembayaran", Value: "lunas"},
		{Key: "minat_tema", Value: "Adat Bugis Lilac"},
	})
	if len(applied) != 1 || applied[0].Key != "minat_tema" {
		t.Fatalf("expected only benign memory 'minat_tema' to be saved, got %+v", applied)
	}

	// 3. Retrieval isolation check: Brand A (Akademik) MUST NOT see Brand B's skill/knowledge/memory!
	retA := srv.retrieveAgentContext(ctx, defaultAIAgentID, "628111999888@s.whatsapp.net", "mau tanya undangan adat bugis", nil)
	for _, sk := range retA.MatchedSkills {
		if strings.Contains(sk.Name, "Bugis") {
			t.Fatalf("Brand A leaked Brand B skill: %+v", sk)
		}
	}
	for _, kb := range retA.MatchedKnowledge {
		if strings.Contains(kb.Title, "katalog-undangan") {
			t.Fatalf("Brand A leaked Brand B knowledge: %+v", kb)
		}
	}
	if len(retA.MatchedMemories) != 0 {
		t.Fatalf("Brand A leaked Brand B customer memory: %+v", retA.MatchedMemories)
	}

	retB := srv.retrieveAgentContext(ctx, brandB.ID, "628111999888@s.whatsapp.net", "mau tanya undangan adat bugis", nil)
	if len(retB.MatchedSkills) == 0 || retB.MatchedSkills[0].Name != "Tema Adat Bugis" {
		t.Fatalf("expected Brand B to match skill 'Tema Adat Bugis', got %+v", retB.MatchedSkills)
	}
	if len(retB.MatchedKnowledge) == 0 || !strings.Contains(retB.MatchedKnowledge[0].Title, "katalog-undangan") {
		t.Fatalf("expected Brand B to match uploaded DOCX knowledge, got %+v", retB.MatchedKnowledge)
	}
	if len(retB.MatchedMemories) != 1 || retB.MatchedMemories[0].Value != "Adat Bugis Lilac" {
		t.Fatalf("expected Brand B memory 'Adat Bugis Lilac', got %+v", retB.MatchedMemories)
	}

	// 4. Session routing check
	ar := doReq(http.MethodPut, "/api/v1/gowa/devices/sess-test-b/ai-agent", "application/json", strings.NewReader(`{"agent_id":"`+brandB.ID.String()+`"}`))
	if ar.StatusCode != 200 {
		t.Fatalf("assign session agent failed: %d", ar.StatusCode)
	}
	ar.Body.Close()
	resolved, _ := srv.resolveAgentForDevice(ctx, "sess-test-b")
	if resolved.ID != brandB.ID {
		t.Fatalf("expected sess-test-b to resolve to Brand B, got %s", resolved.ID)
	}

	// 5. Simulate endpoint returns transparency metadata
	simRes := doReq(http.MethodPost, "/api/v1/ai/agents/"+brandB.ID.String()+"/simulate", "application/json", strings.NewReader(`{
		"customer_name":"Rina",
		"customer_wa_jid":"628111999888@s.whatsapp.net",
		"message_text":"Halo, ada undangan adat bugis?"
	}`))
	if simRes.StatusCode != 200 {
		b, _ := io.ReadAll(simRes.Body)
		t.Fatalf("simulate failed %d: %s", simRes.StatusCode, string(b))
	}
	var simOut map[string]any
	_ = json.NewDecoder(simRes.Body).Decode(&simOut)
	simRes.Body.Close()
	if simOut["ok"] != true || len(simOut["matched_skills"].([]any)) == 0 {
		t.Fatalf("unexpected simulate output: %+v", simOut)
	}

	// 6. Export & Import JSON backup on Brand B
	expRes := doReq(http.MethodGet, "/api/v1/ai/agents/"+brandB.ID.String()+"/export", "", nil)
	if expRes.StatusCode != 200 {
		t.Fatalf("export failed: %d", expRes.StatusCode)
	}
	expBytes, _ := io.ReadAll(expRes.Body)
	expRes.Body.Close()
	impRes := doReq(http.MethodPost, "/api/v1/ai/agents/"+brandB.ID.String()+"/import", "application/json", bytes.NewReader(expBytes))
	if impRes.StatusCode != 200 {
		b, _ := io.ReadAll(impRes.Body)
		t.Fatalf("import failed %d: %s", impRes.StatusCode, string(b))
	}
	impRes.Body.Close()
	_ = uuid.Nil
}
