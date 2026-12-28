package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/ai"
)

func TestAILabSandboxFullLifecycleAndSmartImageGateAndLiveTrace(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()
	brandID := uuid.MustParse("00000000-0000-4000-8000-000000000101")

	// Apply migration 0028 twice to verify idempotency.
	migSQL, err := os.ReadFile(filepath.Join("..", "..", "migrations", "0028_ai_lab_sessions.sql"))
	if err != nil {
		t.Fatalf("read migration 0028: %v", err)
	}
	for run := 1; run <= 2; run++ {
		if _, err := pool.Exec(ctx, string(migSQL)); err != nil {
			t.Fatalf("exec migration 0028 run %d: %v", run, err)
		}
	}

	// Ensure agent & QRIS settings.
	var prevQRIS []byte
	hadQRIS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='payment_qris'`).Scan(&prevQRIS) == nil
	qCfg, _ := json.Marshal(map[string]any{
		"enabled":        true,
		"provider_label": "Test QRIS",
		"static_payload": testValidStaticQRISPayload(),
	})
	_, _ = pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ('payment_qris', $1::jsonb, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, string(qCfg))

	var agentID uuid.UUID
	createdAgent := false
	if err := pool.QueryRow(ctx, `SELECT id FROM ai_agents WHERE brand_id=$1 AND is_active=TRUE ORDER BY created_at ASC LIMIT 1`, brandID).Scan(&agentID); err != nil {
		agentID = uuid.New()
		_, _ = pool.Exec(ctx, `INSERT INTO ai_agents (id, brand_id, name, personality, is_active) VALUES ($1,$2,'Test Lab Agent','Base',TRUE)`, agentID, brandID)
		createdAgent = true
	}

	// Seed real template MAKALAH with banner image file on disk to verify template hydration & image preview.
	tplDir := srv.templateMediaDir()
	_ = os.MkdirAll(tplDir, 0o755)
	tplMediaKey := "test-makalah-banner.png"
	tplMediaPath := filepath.Join(tplDir, tplMediaKey)
	_ = os.WriteFile(tplMediaPath, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d}, 0o600)
	tplID := uuid.New()
	createdTpl := false
	if pool.QueryRow(ctx, `SELECT id FROM templates WHERE brand_id=$1 AND UPPER(code)='MAKALAH' LIMIT 1`, brandID).Scan(&tplID) != nil {
		_, _ = pool.Exec(ctx, `
			INSERT INTO templates (id, brand_id, code, title, category, body, media_storage_key, media_filename, is_active)
			VALUES ($1,$2,'MAKALAH','Makalah','form','FORMAT ORDER MAKALAH
1. Judul Makalah:
2. Mata Kuliah:
3. Deadline:',$3,'makalah-banner.png',TRUE)
		`, tplID, brandID, tplMediaKey)
		createdTpl = true
	}

	var createdSvcs []uuid.UUID
	ensureSvc := func(code, name, cat string, price int64, fixed bool) {
		var id uuid.UUID
		if pool.QueryRow(ctx, `SELECT id FROM services WHERE brand_id=$1 AND UPPER(code)=UPPER($2) LIMIT 1`, brandID, code).Scan(&id) == nil {
			return
		}
		id = uuid.New()
		fcJSON := `{"required_fields":[{"key":"judul","label":"Judul","aliases":["judul","topik"],"required":true},{"key":"deadline","label":"Deadline","aliases":["deadline"],"required":true}]}`
		if code == "TKT-MAKALAH" {
			fcJSON = `{"template_code":"MAKALAH","required_fields":[{"key":"judul","label":"Judul","aliases":["judul","topik"],"required":true},{"key":"deadline","label":"Deadline","aliases":["deadline"],"required":true}]}`
		}
		_, err := pool.Exec(ctx, `
			INSERT INTO services (id, brand_id, code, name, category, skill_required, unit, base_price, duration_days, revision_limit, is_fixed_price, is_active, form_config)
			VALUES ($1,$2,$3,$4,$5,'test','paket',$6,2,1,$7,TRUE,$8::jsonb)
		`, id, brandID, code, name, cat, price, fixed, fcJSON)
		if err != nil {
			t.Fatalf("ensure svc %s: %v", code, err)
		}
		createdSvcs = append(createdSvcs, id)
	}
	ensureSvc("TKT-MAKALAH", "Makalah", "Tugas & Karya Tulis", 80000, true)
	ensureSvc("VID-EDIT", "Video Editing", "Video Animasi & Editing", 50000, false)

	var createdSessIDs []uuid.UUID
	t.Cleanup(func() {
		for _, sid := range createdSessIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_lab_sessions WHERE id=$1`, sid)
		}
		for _, id := range createdSvcs {
			_, _ = pool.Exec(ctx, `DELETE FROM services WHERE id=$1`, id)
		}
		if createdTpl {
			_, _ = pool.Exec(ctx, `DELETE FROM templates WHERE id=$1`, tplID)
		}
		_ = os.Remove(tplMediaPath)
		if createdAgent {
			_, _ = pool.Exec(ctx, `DELETE FROM ai_agents WHERE id=$1`, agentID)
		}
		if hadQRIS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1::jsonb WHERE key='payment_qris'`, string(prevQRIS))
		} else {
			_, _ = pool.Exec(ctx, `DELETE FROM app_settings WHERE key='payment_qris'`)
		}
	})

	// Record production table counts BEFORE sandbox run (must stay IDENTICAL!).
	var ordBefore, custBefore, invBefore int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders`).Scan(&ordBefore)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM customers`).Scan(&custBefore)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM invoices`).Scan(&invBefore)

	// Helpers to call handlers directly.
	callJSON := func(h http.HandlerFunc, method, target string, body map[string]any, params map[string]string) (int, map[string]any) {
		b, _ := json.Marshal(body)
		req := httptest.NewRequest(method, target, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		if len(params) > 0 {
			rctx := chi.NewRouteContext()
			for k, v := range params {
				rctx.URLParams.Add(k, v)
			}
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	callMultipart := func(h http.HandlerFunc, target string, fields map[string]string, files []struct {
		Name, Content string
	}, params map[string]string) (int, map[string]any) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		for _, f := range files {
			part, _ := mw.CreateFormFile("files", f.Name)
			_, _ = part.Write([]byte(f.Content))
		}
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, target, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if len(params) > 0 {
			rctx := chi.NewRouteContext()
			for k, v := range params {
				rctx.URLParams.Add(k, v)
			}
			req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		}
		rec := httptest.NewRecorder()
		h(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// 1. Zones endpoint returns 10 zones.
	code, zRes := callJSON(srv.handleGetAILabZones, http.MethodGet, "/api/v1/ai/lab/zones", nil, nil)
	if code != http.StatusOK || len(zRes["zones"].([]any)) != 10 {
		t.Fatalf("expected 10 zones, got code=%d res=%+v", code, zRes)
	}

	// 2. Full Sandbox Lifecycle: Order Makalah -> Form list multiline -> Confirm -> DP 40k -> QRIS PNG -> Proof Vision -> Owner ACC -> DIPROSES!
	code, cRes := callJSON(srv.handleCreateAILabSession, http.MethodPost, "/api/v1/ai/lab/sessions", map[string]any{
		"agent_id": agentID.String(),
		"mode":     "sandbox_full",
	}, nil)
	if code != http.StatusCreated {
		t.Fatalf("create session failed: %d %+v", code, cRes)
	}
	sid := cRes["id"].(string)
	createdSessIDs = append(createdSessIDs, uuid.MustParse(sid))

	// Turn 1: Order makalah -> MENUNGGU_FORM with EXACT template MAKALAH body & banner image!
	code, m1 := callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{
		"message_text": "Halo kak, saya mau order makalah dong",
	}, map[string]string{"sessionId": sid})
	if code != http.StatusOK || m1["current_zone"] != ZoneMenungguForm {
		t.Fatalf("expected MENUNGGU_FORM, got %d %+v", code, m1["current_zone"])
	}
	if createdTpl {
		st1 := m1["state"].(map[string]any)
		turns1 := st1["turns"].([]any)
		a1 := turns1[len(turns1)-1].(map[string]any)
		if !strings.Contains(fmt.Sprint(a1["content"]), "FORMAT ORDER MAKALAH") || fmt.Sprint(a1["template_code"]) != "MAKALAH" || !strings.HasPrefix(fmt.Sprint(a1["form_image_url"]), "data:image/png;base64,") {
			t.Fatalf("expected real MAKALAH template body & image preview, got tpl=%v img=%v content=%q", a1["template_code"], a1["form_image_url"], a1["content"])
		}
	}

	// Turn 1b: Greeting/ping in MENUNGGU_FORM must NOT repeat missing-fields dump!
	code, m1b := callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{
		"message_text": "kak",
	}, map[string]string{"sessionId": sid})
	if code != http.StatusOK || m1b["current_zone"] != ZoneMenungguForm {
		t.Fatalf("expected stay in MENUNGGU_FORM on ping, got %d %+v", code, m1b["current_zone"])
	}
	st1b := m1b["state"].(map[string]any)
	turns1b := st1b["turns"].([]any)
	a1bMeta := turns1b[len(turns1b)-1].(map[string]any)["meta"].(map[string]any)
	if a1bMeta["intent"] == "form_missing" {
		t.Fatalf("expected conversational reply on 'kak' in MENUNGGU_FORM, not rigid form_missing")
	}

	// Turn 2: Submit multiline form -> GALI_KEBUTUHAN
	code, m2 := callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{
		"message_text": "1. Judul: Pengaruh AI di Kampus\n2. Deadline: Besok jam 7 malam",
	}, map[string]string{"sessionId": sid})
	if code != http.StatusOK || m2["current_zone"] != ZoneGaliKebutuhan {
		t.Fatalf("expected GALI_KEBUTUHAN, got %d %+v", code, m2["current_zone"])
	}

	// Turn 3: Confirm summary -> MENUNGGU_SETUJU_DP
	code, m3 := callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{
		"message_text": "Sudah jelas semua kak, lanjut",
	}, map[string]string{"sessionId": sid})
	if code != http.StatusOK || m3["current_zone"] != ZoneMenungguSetujuDP {
		t.Fatalf("expected MENUNGGU_SETUJU_DP, got %d %+v", code, m3["current_zone"])
	}

	// Turn 4: Request custom higher DP 40k -> MENUNGGU_BAYAR_DP + QRIS preview PNG!
	code, m4 := callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{
		"message_text": "Saya mau DP setengahnya saja langsung 40k",
	}, map[string]string{"sessionId": sid})
	if code != http.StatusOK || m4["current_zone"] != ZoneMenungguBayarDP {
		t.Fatalf("expected MENUNGGU_BAYAR_DP, got %d %+v", code, m4["current_zone"])
	}
	st4 := m4["state"].(map[string]any)
	turns4 := st4["turns"].([]any)
	lastT4 := turns4[len(turns4)-1].(map[string]any)
	if int64(lastT4["qris_amount"].(float64)) != 40000 || !strings.HasPrefix(fmt.Sprint(lastT4["qris_image_url"]), "data:image/png;base64,") {
		t.Fatalf("expected QRIS 40000 PNG data URL, got amt=%v url=%v", lastT4["qris_amount"], lastT4["qris_image_url"])
	}

	// Turn 5: Upload payment proof screenshot -> Vision analyzed -> MENUNGGU_VERIFIKASI_OWNER!
	proofCalls := 0
	srv.visionProofAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis {
		proofCalls++
		return ai.PaymentProofAnalysis{
			IsPaymentProof: true, Status: "berhasil", Amount: expectedAmt, Channel: "QRIS GoPay", Analyzed: true, Supported: true,
		}
	}
	code, m5 := callMultipart(srv.handleSendAILabMessage, "/x",
		map[string]string{"message_text": "Sudah tf 40k ya kak ini buktinya"},
		[]struct{ Name, Content string }{{"bukti.png", "fake-png-bytes"}},
		map[string]string{"sessionId": sid},
	)
	if code != http.StatusOK || m5["current_zone"] != ZoneMenungguVerifikasiOwner || proofCalls != 1 {
		t.Fatalf("expected MENUNGGU_VERIFIKASI_OWNER with proofCalls=1, got zone=%v calls=%d", m5["current_zone"], proofCalls)
	}

	// Turn 6: Simulate Owner Reply ACC -> DIPROSES!
	code, m6 := callJSON(srv.handleAILabOwnerAction, http.MethodPost, "/x", map[string]any{
		"action": "acc_payment", "text": "ACC",
	}, map[string]string{"sessionId": sid})
	if code != http.StatusOK || m6["current_zone"] != ZoneDiproses {
		t.Fatalf("expected DIPROSES after ACC, got %d %+v", code, m6["current_zone"])
	}

	// 3. Flexible Pricing in Sandbox (Video Editing -> MENUNGGU_HARGA_OWNER -> Owner reply_price -> MENUNGGU_SETUJU_DP).
	code, fRes := callJSON(srv.handleCreateAILabSession, http.MethodPost, "/api/v1/ai/lab/sessions", map[string]any{
		"agent_id": agentID.String(), "mode": "sandbox_full",
	}, nil)
	fsid := fRes["id"].(string)
	createdSessIDs = append(createdSessIDs, uuid.MustParse(fsid))
	callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{"message_text": "mau order video editing"}, map[string]string{"sessionId": fsid})
	callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{"message_text": "1. Judul: Video Profil\n2. Deadline: Lusa"}, map[string]string{"sessionId": fsid})
	_, fm3 := callJSON(srv.handleSendAILabMessage, http.MethodPost, "/x", map[string]any{"message_text": "Sudah jelas kak lanjut"}, map[string]string{"sessionId": fsid})
	if fm3["current_zone"] != ZoneMenungguHargaOwner {
		t.Fatalf("expected MENUNGGU_HARGA_OWNER for Video Editing, got %v", fm3["current_zone"])
	}
	_, fm4 := callJSON(srv.handleAILabOwnerAction, http.MethodPost, "/x", map[string]any{"action": "reply_price", "text": "150k dp 50k"}, map[string]string{"sessionId": fsid})
	if fm4["current_zone"] != ZoneMenungguSetujuDP {
		t.Fatalf("expected MENUNGGU_SETUJU_DP after Owner price, got %v", fm4["current_zone"])
	}

	// 4. Smart Image Gate on /ai/agents/{id}/simulate (6 images = 0 Vision calls; 2 soal = 2 calls; .txt extracted).
	visCalls := 0
	srv.visionImageAnalyzer = func(ctx context.Context, imgBytes []byte, mimeType, caption, contextHint string) ai.VisionImageResult {
		visCalls++
		return ai.VisionImageResult{Category: "task_question", Summary: "Soal UTS", ExtractedText: "1. Jelaskan inflasi", Analyzed: true, Supported: true}
	}
	sixFiles := make([]struct{ Name, Content string }, 6)
	for i := 0; i < 6; i++ {
		sixFiles[i] = struct{ Name, Content string }{fmt.Sprintf("dok-%d.jpg", i+1), "imgbytes"}
	}
	code, sim6 := callMultipart(srv.handleSimulateAIAgent, "/x",
		map[string]string{"message_text": "Ini foto buat laporan kak"},
		sixFiles,
		map[string]string{"id": agentID.String()},
	)
	if code != http.StatusOK || visCalls != 0 {
		t.Fatalf("expected 0 Vision calls on 6 bulk images in simulate, got code=%d calls=%d", code, visCalls)
	}
	ig6 := sim6["image_gate_report"].(map[string]any)
	if ig6["action"] != "skipped_bulk_docs" || ig6["tokens_saved"] != true {
		t.Fatalf("expected skipped_bulk_docs tokens_saved=true, got %+v", ig6)
	}

	// 2 task screenshots + 1 .txt file -> 2 Vision calls + .txt excerpt!
	code, sim2 := callMultipart(srv.handleSimulateAIAgent, "/x",
		map[string]string{"message_text": "Ini screenshot soal UTS dan catatan"},
		[]struct{ Name, Content string }{
			{"soal1.png", "img1"},
			{"soal2.png", "img2"},
			{"catatan.txt", "Kerjakan soal nomor 1 sampai 3 dengan referensi terbaru."},
		},
		map[string]string{"id": agentID.String()},
	)
	if code != http.StatusOK || visCalls != 2 {
		t.Fatalf("expected 2 Vision calls on 2 soal screenshots, got code=%d calls=%d", code, visCalls)
	}
	if len(sim2["attachments_summary"].([]any)) != 3 {
		t.Fatalf("expected 3 attachments summary, got %+v", sim2["attachments_summary"])
	}

	// 5. Verify ZERO production rows were touched by sandbox!
	var ordAfter, custAfter, invAfter int
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM orders`).Scan(&ordAfter)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM customers`).Scan(&custAfter)
	_ = pool.QueryRow(ctx, `SELECT COUNT(*) FROM invoices`).Scan(&invAfter)
	if ordAfter != ordBefore || custAfter != custBefore || invAfter != invBefore {
		t.Fatalf("sandbox leaked into production tables! orders %d->%d customers %d->%d invoices %d->%d",
			ordBefore, ordAfter, custBefore, custAfter, invBefore, invAfter)
	}

	// 6. Verify read-only live-conversations endpoint returns 200 OK.
	code, liveRes := callJSON(srv.handleListAILabLiveConversations, http.MethodGet, "/api/v1/ai/lab/live-conversations", nil, nil)
	if code != http.StatusOK || liveRes["ok"] != true {
		t.Fatalf("live-conversations failed: %d %+v", code, liveRes)
	}
}
