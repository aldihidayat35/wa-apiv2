package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/projekgowa/app/internal/auth"
)

func TestStandaloneRevisionWorkflowOrderlessAndMandatoryReason(t *testing.T) {
	srv, pool, _, _, _ := setupTestServer(t)
	ctx := context.Background()

	migPath := filepath.Join("..", "..", "migrations", "0033_standalone_revision_drafts_and_labels.sql")
	sqlBytes, err := os.ReadFile(migPath)
	if err != nil {
		t.Fatalf("read migration 0033: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := pool.Exec(ctx, string(sqlBytes)); err != nil {
			t.Fatalf("apply migration 0033 run %d: %v", i+1, err)
		}
	}

	brandID := uuid.New()
	ownerID := uuid.New()
	custID := uuid.New()
	convID := uuid.New()
	devID := "dev-rev-" + uuid.NewString()[:6]
	custPhone := "6283832559" + uuid.NewString()[:3]
	custJID := custPhone + "@s.whatsapp.net"
	ownerPhone := "6281234569999"

	var prevGS []byte
	hadGS := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key='global_settings'`).Scan(&prevGS) == nil
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DELETE FROM revision_approval_requests WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM messages WHERE conversation_id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM conversations WHERE id=$1`, convID)
		_, _ = pool.Exec(ctx, `DELETE FROM customers WHERE id=$1`, custID)
		_, _ = pool.Exec(ctx, `DELETE FROM brand_devices WHERE device_id=$1`, devID)
		_, _ = pool.Exec(ctx, `DELETE FROM brands WHERE id=$1`, brandID)
		_, _ = pool.Exec(ctx, `DELETE FROM users WHERE id=$1`, ownerID)
		if hadGS {
			_, _ = pool.Exec(ctx, `UPDATE app_settings SET value=$1 WHERE key='global_settings'`, prevGS)
		}
	})

	gsBytes, _ := json.Marshal(map[string]any{"owner_wa_number": ownerPhone})
	_, _ = pool.Exec(ctx, `INSERT INTO app_settings (key, value, updated_at) VALUES ('global_settings',$1,NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`, gsBytes)
	_, _ = pool.Exec(ctx, `INSERT INTO users (id, email, full_name, role, password_hash) VALUES ($1,$2,'Owner Rev','owner','x')`, ownerID, "rev-"+uuid.NewString()[:6]+"@test.local")
	_, _ = pool.Exec(ctx, `INSERT INTO brands (id, slug, name, is_active) VALUES ($1,$2,'Brand Rev',TRUE)`, brandID, "br-"+uuid.NewString()[:6])
	_, _ = pool.Exec(ctx, `INSERT INTO brand_devices (device_id, brand_id) VALUES ($1,$2)`, devID, brandID)
	_, _ = pool.Exec(ctx, `INSERT INTO customers (id, brand_id, name, phone, wa_jid) VALUES ($1,$2,'Klien 9179',$3,$4)`, custID, brandID, custPhone, custJID)
	_, _ = pool.Exec(ctx, `INSERT INTO conversations (id, brand_id, gateway_device_id, customer_id, ai_mode) VALUES ($1,$2,$3,$4,'auto')`, convID, brandID, devID, custID)

	// 1. Orderless revision request creates pending draft with order_id=NULL & notifies owner.
	r1, ok := srv.tryHandleClientRevisionTurn(ctx, brandID, convID, custID, devID, custJID, "Klien 9179",
		"Berikut hasil cek artikelnya, revisi: istilah asing selain inggris perlu di italic-kan kak", true)
	if !ok || !r1.Handled || !r1.OwnerNotified || r1.OwnerMsgID == "" {
		t.Fatalf("expected orderless revision draft & owner alert, got ok=%v res=%+v", ok, r1)
	}
	revs := srv.loadConversationRevisions(ctx, convID)
	if len(revs) != 1 || revs[0].OrderID != nil || revs[0].Status != "pending" {
		t.Fatalf("expected 1 pending orderless draft, got %+v", revs)
	}
	// Purple badge must NOT be active while pending!
	var hasBadge bool
	_ = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM revision_approval_requests WHERE conversation_id=$1 AND status='approved')`, convID).Scan(&hasBadge)
	if hasBadge {
		t.Fatalf("purple Revisi badge must NOT show while pending")
	}

	// 2. Owner replies bare "TOLAK" WITHOUT reason -> held, draft remains pending!
	rejNoReason, _, _ := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devID, GatewayMessageID: "REV-NR-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "TOLAK", QuotedGatewayID: r1.OwnerMsgID,
	})
	if rejNoReason["status"] != "revision_reject_reason_required" {
		t.Fatalf("expected bare TOLAK to require reason, got %+v", rejNoReason)
	}
	if len(srv.loadConversationRevisions(ctx, convID)) != 1 {
		t.Fatalf("draft must remain pending after bare TOLAK without reason")
	}

	// 3. Owner replies "TOLAK-Revisi di luar kesepakatan awal" -> removed from Panel 3, preserved in DB!
	rejWithReason, _, _ := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devID, GatewayMessageID: "REV-WR-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "TOLAK-Revisi di luar kesepakatan awal", QuotedGatewayID: r1.OwnerMsgID,
	})
	if rejWithReason["status"] != "revision_rejected" || rejWithReason["reject_reason"] != "Revisi di luar kesepakatan awal" {
		t.Fatalf("expected TOLAK-<alasan> rejected, got %+v", rejWithReason)
	}
	if len(srv.loadConversationRevisions(ctx, convID)) != 0 {
		t.Fatalf("rejected revision draft must disappear from Manajemen Pesanan")
	}
	var savedReason string
	_ = pool.QueryRow(ctx, `SELECT reject_reason FROM revision_approval_requests WHERE id=$1`, revs[0].ID).Scan(&savedReason)
	if savedReason != "Revisi di luar kesepakatan awal" {
		t.Fatalf("expected reject_reason preserved in DB, got %q", savedReason)
	}

	// 4. New orderless revision -> Owner ACC -> purple badge ON -> complete -> purple badge OFF!
	r2, ok2 := srv.tryHandleClientRevisionTurn(ctx, brandID, convID, custID, devID, custJID, "Klien 9179",
		"Revisi: perbaiki daftar pustaka sesuai APA 7 kak", true)
	if !ok2 || r2.OwnerMsgID == "" {
		t.Fatalf("second orderless revision failed: %+v", r2)
	}
	accRes, _, _ := srv.processWhatsAppEvent(ctx, waHookPayload{
		EventType: "message", GatewayAccount: devID, GatewayMessageID: "REV-ACC-" + uuid.NewString()[:6],
		WAJID: ownerPhone + "@s.whatsapp.net", Phone: ownerPhone, Body: "ACC", QuotedGatewayID: r2.OwnerMsgID,
	})
	if accRes["status"] != "revision_acc_recorded" {
		t.Fatalf("expected orderless ACC recorded, got %+v", accRes)
	}
	revsACC := srv.loadConversationRevisions(ctx, convID)
	if len(revsACC) != 1 || revsACC[0].Status != "approved" {
		t.Fatalf("expected 1 approved revision, got %+v", revsACC)
	}
	_ = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM revision_approval_requests WHERE conversation_id=$1 AND status='approved')`, convID).Scan(&hasBadge)
	if !hasBadge {
		t.Fatalf("purple Revisi badge MUST be active when approved")
	}

	// Complete via HTTP handler
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("id", revsACC[0].ID.String())
	reqComp := httptest.NewRequest(http.MethodPost, "/api/v1/revisions/"+revsACC[0].ID.String()+"/complete", bytes.NewReader([]byte(`{}`)))
	reqComp = reqComp.WithContext(context.WithValue(auth.WithPrincipal(reqComp.Context(), &auth.Principal{UserID: ownerID, Role: "owner"}), chi.RouteCtxKey, rctx))
	recComp := httptest.NewRecorder()
	srv.handleCompleteRevision(recComp, reqComp)
	if recComp.Code != http.StatusOK {
		t.Fatalf("handleCompleteRevision failed: %d %s", recComp.Code, recComp.Body.String())
	}
	_ = pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM revision_approval_requests WHERE conversation_id=$1 AND status='approved')`, convID).Scan(&hasBadge)
	if hasBadge {
		t.Fatalf("purple Revisi badge MUST clear after completed")
	}

	// 5. Dashboard decide endpoint rejects bare reject with HTTP 400
	r3, _ := srv.tryHandleClientRevisionTurn(ctx, brandID, convID, custID, devID, custJID, "Klien 9179", "Revisi: tambah abstrak bahasa inggris", true)
	_ = r3
	revs3 := srv.loadConversationRevisions(ctx, convID)
	rctx2 := chi.NewRouteContext()
	rctx2.URLParams.Add("id", revs3[0].ID.String())
	reqDec := httptest.NewRequest(http.MethodPost, "/api/v1/revisions/"+revs3[0].ID.String()+"/decide", strings.NewReader(`{"decision":"reject","reason":""}`))
	reqDec = reqDec.WithContext(context.WithValue(auth.WithPrincipal(reqDec.Context(), &auth.Principal{UserID: ownerID, Role: "owner"}), chi.RouteCtxKey, rctx2))
	recDec := httptest.NewRecorder()
	srv.handleDecideRevision(recDec, reqDec)
	if recDec.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 when dashboard reject has empty reason, got %d %s", recDec.Code, recDec.Body.String())
	}
}
