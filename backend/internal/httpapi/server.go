package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/projekgowa/app/internal/ai"
	"github.com/projekgowa/app/internal/auth"
	"github.com/projekgowa/app/internal/config"
	"github.com/projekgowa/app/internal/gateway"
	"github.com/projekgowa/app/internal/ws"
)

type Server struct {
	cfg              *config.Config
	pool             *pgxpool.Pool
	authSvc          *auth.Service
	gw               gateway.WhatsAppGateway
	hub              *ws.Hub
	router           chi.Router
	mediaMu          sync.Mutex
	mediaInflight    map[string]*mediaFlight
	lastMediaPrune   atomic.Int64
	aiDebounceMu          sync.Mutex
	aiDebounceSlots       map[string]*debounceSlot
	aiDebounceTick        time.Duration
	aiAutoBatchHook       func(ctx context.Context, batch debouncedBatch) error
	historyLoaderOverride func(ctx context.Context, brandID, custID, convID uuid.UUID) ClientHistoryContext
	attachmentFetcher     func(ctx context.Context, deviceID, chatJID, gwMsgID, sourcePath string) ([]byte, error)
	attachmentWaitMax     time.Duration
	visionProofAnalyzer   func(ctx context.Context, imgBytes []byte, mimeType string, expectedAmt int64, caption string) ai.PaymentProofAnalysis
	visionImageAnalyzer   func(ctx context.Context, imgBytes []byte, mimeType, caption, contextHint string) ai.VisionImageResult
	fileAckMu             sync.Mutex
	fileAckLastSent       map[uuid.UUID]time.Time
	ownerCallMu           sync.Mutex
	ownerCallStartFn      func(ctx context.Context, deviceID, target string, testTone bool) (string, error)
	ownerCallHangupFn     func(ctx context.Context, deviceID, callID string) error
	ownerCallStatusFn     func(ctx context.Context, deviceID string) (gateway.CallStatusResponse, error)
	ownerCallHangupWait   time.Duration
	dndMu                 sync.Mutex
	dndNowFn              func() time.Time
	adminCopilotFn        func(ctx context.Context, req ai.AdminCopilotRequest) (ai.AdminCopilotResponse, error)
	aiTraceMu             sync.Mutex
	aiTraces              map[uuid.UUID]*aiLiveTraceRecord
	aiActiveConvTrace     map[uuid.UUID]uuid.UUID
}

func NewServer(cfg *config.Config, pool *pgxpool.Pool, authSvc *auth.Service, gw gateway.WhatsAppGateway, hub *ws.Hub) *Server {
	s := &Server{
		cfg:               cfg,
		pool:              pool,
		authSvc:           authSvc,
		gw:                gw,
		hub:               hub,
		mediaInflight:     make(map[string]*mediaFlight),
		aiDebounceSlots:   make(map[string]*debounceSlot),
		aiDebounceTick:    time.Second,
		aiTraces:          make(map[uuid.UUID]*aiLiveTraceRecord),
		aiActiveConvTrace: make(map[uuid.UUID]uuid.UUID),
	}
	s.router = s.buildRouter()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.router.ServeHTTP(w, r)
}

func (s *Server) buildRouter() chi.Router {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   []string{"http://localhost:5173", "http://127.0.0.1:5173", "http://localhost:8080", "http://127.0.0.1:8080"},
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	// Public health probes (distinguish app readiness vs gateway connection)
	r.Get("/healthz", s.handleHealthz)
	r.Get("/readyz", s.handleReadyz)

	// Dynamic PWA manifest, Service Worker, favicon & iOS touch icon
	r.Get("/manifest.webmanifest", s.handleWebManifest)
	r.Get("/sw.js", s.handleServiceWorker)
	r.Get("/favicon.ico", s.handleFavicon)
	r.Get("/apple-touch-icon.png", s.handleAppleTouchIcon)

	// External signed webhooks (GOWA & Payment Gateway)
	r.Post("/hooks/whatsapp", s.handleWhatsAppWebhook)
	r.Post("/hooks/payments", s.handlePaymentWebhook)

	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/system/health", s.handleSystemHealth)
		api.Get("/branding", s.handleGetBranding)
		api.Get("/branding/logo", s.handleGetBrandingLogo)
		api.Get("/branding/icon/{variant}", s.handleGetBrandingIcon)

		api.Route("/auth", func(ar chi.Router) {
			ar.Post("/login", s.handleLogin)
			ar.Post("/logout", s.handleLogout)
			ar.Post("/recover", s.handleRecover)
			ar.Post("/reset-password", s.handleResetPassword)
			ar.With(s.authSvc.RequireAuth).Get("/me", s.handleMe)
		})

		api.Group(func(pr chi.Router) {
			pr.Use(s.authSvc.RequireAuth)

			// Shared authenticated routes
			pr.Get("/notifications", s.handleListNotifications)
			pr.Post("/notifications/{id}/read", s.handleMarkNotificationRead)
			pr.Get("/brands", s.handleListBrands)
			pr.Get("/ai/guide/meta", s.handleGetAppGuideMeta)
			pr.Get("/ai/guide/messages", s.handleListAppGuideMessages)
			pr.Delete("/ai/guide/messages", s.handleClearAppGuideMessages)
			pr.Post("/ai/guide/ask", s.handleAskAppGuide)

			// Owner-only routes
			pr.Group(func(ow chi.Router) {
				ow.Use(auth.RequireRoles("owner"))
				ow.Get("/dashboard/summary", s.handleDashboardSummary)

				// Modul 01 & 15 & 16: Brands & Global Settings
				ow.Post("/brands", s.handleCreateBrand)
				ow.Put("/brands/{id}", s.handleUpdateBrand)
				ow.Get("/brands/{id}/assignments", s.handleListBrandAssignments)
				ow.Put("/brands/{id}/assignments", s.handleUpdateBrandAssignments)
				ow.Get("/settings/global", s.handleGetGlobalSettings)
				ow.Put("/settings/global", s.handleUpdateGlobalSettings)
				ow.Put("/settings/branding", s.handleUpdateBranding)
				ow.Get("/settings/owner-call/status", s.handleGetOwnerCallStatus)
				ow.Post("/settings/owner-call/test", s.handleTestOwnerCall)
				ow.Get("/settings/dnd", s.handleGetOwnerDND)
				ow.Put("/settings/dnd", s.handleUpdateOwnerDND)

				// Manajemen Storage (per-session media & document inventory, bulk delete by cutoff, retention)
				ow.Get("/storage/overview", s.handleGetStorageOverview)
				ow.Get("/storage/file", s.handleServeStorageFile)
				ow.Post("/storage/delete", s.handleDeleteStorageItems)
				ow.Post("/storage/bulk-delete", s.handleBulkDeleteStorage)
				ow.Get("/storage/retention", s.handleGetStorageRetention)
				ow.Put("/storage/retention", s.handleUpdateStorageRetention)

				// Modul 10: Broadcasts
				ow.Get("/broadcasts", s.handleListBroadcasts)
				ow.Post("/broadcasts", s.handleCreateBroadcast)
				ow.Post("/broadcasts/run-due", s.handleRunDueBroadcasts)
				ow.Get("/broadcasts/{id}", s.handleGetBroadcastDetail)
				ow.Post("/broadcasts/{id}/send", s.handleSendBroadcast)
				ow.Post("/broadcasts/{id}/cancel", s.handleCancelBroadcast)
				ow.Delete("/broadcasts/{id}", s.handleDeleteBroadcast)

				// Modul 11: Brand Automations (+ copy across brands)
				ow.Get("/automations", s.handleListAutomations)
				ow.Post("/automations", s.handleCreateAutomation)
				ow.Put("/automations/{id}", s.handleUpdateAutomation)
				ow.Delete("/automations/{id}", s.handleDeleteAutomation)
				ow.Post("/automations/{id}/copy", s.handleCopyAutomation)

				// Page 4 PRD: AI Escalations to Owner WhatsApp
				ow.Get("/ai/escalations", s.handleListEscalations)
				ow.Post("/ai/escalations/{id}/retry", s.handleRetryEscalation)
				ow.Post("/ai/escalations/{id}/resolve", s.handleResolveEscalation)

				ow.Get("/users", s.handleListUsers)
				ow.Post("/users", s.handleCreateUser)
				ow.Patch("/users/{id}", s.handleUpdateUser)
				ow.Put("/users/{id}/skills", s.handleUpdateUserSkills)
				ow.Put("/users/{id}/brands", s.handleUpdateUserBrands)
				ow.Get("/customers", s.handleListCustomers)
				ow.Get("/customers/{id}", s.handleGetCustomer)
				ow.Patch("/customers/{id}/notes", s.handleUpdateCustomerNotes)
				ow.Get("/audit-events", s.handleListAuditEvents)

				// F04 Templates (Brand-scoped with legacy package compatibility, WebP Media, Import/Export)
				ow.Get("/template-packages", s.handleListTemplatePackages)
				ow.Post("/template-packages", s.handleCreateTemplatePackage)
				ow.Put("/template-packages/{id}", s.handleUpdateTemplatePackage)
				ow.Delete("/template-packages/{id}", s.handleDeleteTemplatePackage)

				ow.Get("/templates", s.handleListTemplates)
				ow.Get("/templates/export", s.handleExportTemplates)
				ow.Post("/templates/import", s.handleImportTemplates)
				ow.Post("/templates", s.handleCreateTemplate)
				ow.Put("/templates/{id}", s.handleUpdateTemplate)
				ow.Patch("/templates/{id}/status", s.handlePatchTemplateStatus)
				ow.Delete("/templates/{id}", s.handleDeleteTemplate)
				ow.Get("/templates/{id}/media", s.handleGetTemplateMedia)

				// F05 Catalog & Multi-Order Quotes
				ow.Get("/services", s.handleListServices)
				ow.Post("/services", s.handleCreateService)
				ow.Put("/services/{id}", s.handleUpdateService)
				ow.Delete("/services/{id}", s.handleDeleteService)
				ow.Get("/services/{id}/price-versions", s.handleListPriceVersions)
				ow.Get("/orders", s.handleListOrders)
				ow.Post("/orders", s.handleCreateOrder)
				ow.Get("/orders/{id}", s.handleGetOrderDetail)
				ow.Delete("/orders/{id}/draft", s.handleDiscardOrderDraft)
				ow.Patch("/orders/{id}", s.handlePatchOrderDetails)
				ow.Post("/orders/{id}/approve-price", s.handleApproveOrderPrice)
				ow.Post("/orders/{id}/accept-quote", s.handleAcceptQuote)
				ow.Post("/orders/{id}/link-message", s.handleLinkMessageToOrder)

				// F06 AI, Knowledge Base & Order Brief
				ow.Post("/inbox/conversations/{id}/ai-draft", s.handleGenerateAIDraft)
				ow.Get("/inbox/admin-copilot/messages", s.handleListAdminCopilotMessages)
				ow.Delete("/inbox/admin-copilot/messages", s.handleClearAdminCopilotMessages)
				ow.Post("/inbox/admin-copilot/ask", s.handleAskAdminCopilot)
				ow.Post("/inbox/admin-copilot/messages/{id}/action", s.handleAdminCopilotAction)
				ow.Post("/ai-runs/{id}/approve", s.handleApproveAIDraft)
				ow.Post("/ai-runs/{id}/cancel", s.handleCancelAIDraft)
				ow.Get("/ai-runs", s.handleListAIRuns)
				ow.Get("/ai/usage", s.handleGetAIUsageReport)
				ow.Get("/ai/usage/export", s.handleExportAIUsageCSV)
				ow.Get("/ai/traces", s.handleListAITraces)
				ow.Get("/ai/traces/{id}", s.handleGetAITrace)
				ow.Delete("/ai/traces", s.handleClearAITraces)
				ow.Get("/ai/settings", s.handleGetAISettings)
				ow.Put("/ai/settings", s.handleUpdateAISettings)
				ow.Post("/ai/test-connection", s.handleTestAIConnection)
				ow.Post("/ai/test-reply", s.handleTestAIReply)
				ow.Get("/ai/models", s.handleListAIModels)
				ow.Post("/ai/models", s.handleCreateAIModel)
				ow.Post("/ai/models/test-draft", s.handleTestDraftAIModel)
				ow.Put("/ai/models/{id}", s.handleUpdateAIModel)
				ow.Post("/ai/models/{id}/default", s.handleSetDefaultAIModel)
				ow.Delete("/ai/models/{id}", s.handleDeleteAIModel)
				ow.Post("/ai/models/{id}/test", s.handleTestSavedAIModel)
				ow.Put("/ai/feature-models", s.handleUpdateFeatureModels)

				// Multi-Brand AI Agent Manager & Training Center
				ow.Get("/ai/agents", s.handleListAIAgents)
				ow.Post("/ai/agents", s.handleCreateAIAgent)
				ow.Put("/ai/agents/{id}", s.handleUpdateAIAgent)
				ow.Delete("/ai/agents/{id}", s.handleDeleteAIAgent)
				ow.Get("/ai/agents/{id}/export", s.handleExportAIAgent)
				ow.Post("/ai/agents/{id}/import", s.handleImportAIAgent)
				ow.Post("/ai/agents/{id}/simulate", s.handleSimulateAIAgent)

				// AI Lab & Visual Zone Tracker (isolated sandbox + read-only live WA tracker)
				ow.Get("/ai/lab/zones", s.handleGetAILabZones)
				ow.Post("/ai/lab/sessions", s.handleCreateAILabSession)
				ow.Get("/ai/lab/sessions/{sessionId}", s.handleGetAILabSession)
				ow.Post("/ai/lab/sessions/{sessionId}/message", s.handleSendAILabMessage)
				ow.Post("/ai/lab/sessions/{sessionId}/owner-action", s.handleAILabOwnerAction)
				ow.Post("/ai/lab/sessions/{sessionId}/reset", s.handleResetAILabSession)
				ow.Get("/ai/lab/live-conversations", s.handleListAILabLiveConversations)
				ow.Get("/ai/lab/live-conversations/{convId}/trace", s.handleGetAILabLiveTrace)

				ow.Get("/ai/agents/{id}/skills", s.handleListAgentSkills)
				ow.Post("/ai/agents/{id}/skills", s.handleCreateAgentSkill)
				ow.Put("/ai/agents/{id}/skills/{skill_id}", s.handleUpdateAgentSkill)
				ow.Patch("/ai/agents/{id}/skills/{skill_id}/status", s.handlePatchAgentSkillStatus)
				ow.Delete("/ai/agents/{id}/skills/{skill_id}", s.handleDeleteAgentSkill)

				ow.Get("/ai/agents/{id}/knowledge", s.handleListAgentKnowledge)
				ow.Post("/ai/agents/{id}/knowledge/upload", s.handleUploadAgentKnowledge)
				ow.Post("/ai/agents/{id}/knowledge", s.handleCreateAgentKnowledge)
				ow.Put("/ai/agents/{id}/knowledge/{item_id}", s.handleUpdateAgentKnowledge)
				ow.Delete("/ai/agents/{id}/knowledge/{item_id}", s.handleDeleteAgentKnowledge)

				ow.Get("/ai/agents/{id}/memories", s.handleListAgentMemories)
				ow.Post("/ai/agents/{id}/memories", s.handleUpsertAgentMemory)
				ow.Delete("/ai/agents/{id}/memories/{mem_id}", s.handleDeleteAgentMemory)

				ow.Get("/ai/agents/{id}/examples", s.handleListAgentExamples)
				ow.Post("/ai/agents/{id}/examples", s.handleCreateAgentExample)
				ow.Put("/ai/agents/{id}/examples/{ex_id}", s.handleUpdateAgentExample)
				ow.Delete("/ai/agents/{id}/examples/{ex_id}", s.handleDeleteAgentExample)
				ow.Get("/knowledge", s.handleListKnowledge)
				ow.Post("/knowledge", s.handleCreateKnowledge)
				ow.Post("/knowledge/{id}/publish", s.handlePublishKnowledge)
				ow.Post("/orders/{id}/brief", s.handleSaveOrderBrief)
				ow.Post("/orders/{id}/summarize-notes", s.handleSummarizeOrderNotes)

				// F07 Invoices, Reconciliation, Refunds & Dynamic QRIS
				ow.Get("/settings/qris", s.handleGetQRISSettings)
				ow.Put("/settings/qris", s.handleUpdateQRISSettings)
				ow.Get("/qris/image", s.handleRenderQRISImage)
				ow.Get("/orders/{id}/invoices/{invoice_id}/qris", s.handleGetInvoiceQRISImage)
				ow.Post("/orders/{id}/invoices", s.handleCreateInvoice)
				ow.Post("/orders/{id}/invoices/{invoice_id}/confirm-manual", s.handleConfirmManualPayment)
				ow.Post("/orders/{id}/invoices/{invoice_id}/send-wa", s.handleSendInvoiceWA)
				ow.Get("/finance/reconciliation", s.handleListReconciliation)
				ow.Post("/finance/reconciliation/{payment_id}/resolve", s.handleResolveReconciliation)
				ow.Post("/orders/{id}/refunds", s.handleCreateRefund)

				// F08 Owner Job Management
				ow.Get("/jobs", s.handleListJobs)
				ow.Post("/orders/{id}/assign-owner", s.handleAssignOwner)
				ow.Post("/orders/{id}/publish-job", s.handlePublishJob)
				ow.Post("/jobs/{id}/reassign", s.handleReassignJob)

				// F09 & F10 QC Reviews, Delivery & Revisions
				ow.Post("/orders/{id}/reviews", s.handleReviewSubmission)
				ow.Post("/orders/{id}/owner-complete", s.handleOwnerCompleteOrder)
				ow.Post("/orders/{id}/revisions", s.handleRequestOrderRevision)
				ow.Get("/orders/{id}/deliveries", s.handleListOrderDeliveries)
				ow.Post("/deliveries/{id}/reconcile", s.handleReconcileDelivery)

				// F11 & F12 Owner Affiliates & Withdrawal Processing
				ow.Get("/affiliates", s.handleListAffiliatesAdmin)
				ow.Post("/affiliates", s.handleCreateAffiliateAdmin)
				ow.Get("/affiliates/rules", s.handleGetCommissionRules)
				ow.Post("/affiliates/rules", s.handleCreateCommissionRule)
				ow.Post("/withdrawals/{id}/process", s.handleProcessWithdrawal)

				// F13 Actions, Schedules & Reports
				ow.Get("/actions", s.handleListActions)
				ow.Get("/schedules", s.handleListSchedules)
				ow.Post("/schedules", s.handleCreateSchedule)
				ow.Post("/schedules/run-due", s.handleRunDueSchedules)
				ow.Get("/reports/summary", s.handleReportsSummary)
				ow.Get("/reports/export", s.handleReportsExport)
				ow.Get("/finance/summary", s.handleReportsSummary)

				// Live GOWA Bridge (Owner-only device/session management)
				ow.Route("/gowa", func(gr chi.Router) {
					gr.Get("/devices", s.handleGowaListDevices)
					gr.Post("/devices", s.handleGowaCreateDevice)
					gr.Delete("/devices/{device_id}", s.handleGowaDeleteDevice)
					gr.Get("/devices/{device_id}/status", s.handleGowaDeviceStatus)
					gr.Get("/devices/{device_id}/login", s.handleGowaDeviceLoginQR)
					gr.Post("/devices/{device_id}/login/code", s.handleGowaDeviceLoginCode)
					gr.Post("/devices/{device_id}/reconnect", s.handleGowaDeviceReconnect)
					gr.Post("/devices/{device_id}/logout", s.handleGowaDeviceLogout)
					gr.Post("/devices/{device_id}/webhook/sync", s.handleGowaDeviceWebhookSync)
					gr.Put("/devices/{device_id}/template-package", s.handleAssignSessionTemplatePackage)
					gr.Put("/devices/{device_id}/ai-agent", s.handleAssignSessionAIAgent)
					gr.Post("/devices/{device_id}/auto-ai", s.handleGowaToggleSessionAutoAI)
					gr.Put("/devices/{device_id}/auto-ai", s.handleGowaToggleSessionAutoAI)
					gr.Put("/devices/{device_id}/brand", s.handleAssignDeviceBrand)

					gr.Post("/chats/{jid}/send-qris", s.handleGowaSendQRIS)
					gr.Post("/chats/{jid}/ensure-customer", s.handleGowaEnsureCustomer)
					gr.Post("/chats/{jid}/pin", s.handleGowaChatAction("pin"))
					gr.Post("/chats/{jid}/archive", s.handleGowaChatAction("archive"))
					gr.Post("/chats/{jid}/mute", s.handleGowaChatAction("mute"))
					gr.Post("/chats/{jid}/label", s.handleGowaChatAction("label"))

					gr.Post("/messages/{message_id}/edit", s.handleGowaMessageAction("update"))
					gr.Post("/messages/{message_id}/revoke", s.handleGowaMessageAction("revoke"))
					gr.Get("/labels", s.handleGowaListLabels)
					gr.Get("/contacts", s.handleGowaListContacts)
					gr.Get("/user/check", s.handleGowaUserCheck)
					gr.Post("/user/pushname", s.handleGowaUserProfileUpdate("/user/pushname"))
					gr.Post("/user/about", s.handleGowaUserProfileUpdate("/user/about"))
				})

				// Dev Simulators (refused when SIMULATION_MODE=false)
				ow.Post("/simulator/gateway/status", s.handleSimGatewayToggle)
				ow.Post("/simulator/whatsapp/inbound", s.handleSimWhatsAppInbound)
				ow.Post("/simulator/payments/webhook", s.handleSimPaymentWebhook)
			})

			// Shared CS Chat routes (Owner + Worker with can_cs=true on brand, verified strictly inside handlers!)
			pr.Group(func(cs chi.Router) {
				cs.Use(auth.RequireRoles("owner", "worker"))
				cs.Get("/inbox/conversations", s.handleListConversations)
				cs.Get("/inbox/conversations/{id}/messages", s.handleGetConversationMessages)
				cs.Post("/inbox/conversations/{id}/messages", s.handleSendConversationMessage)
				cs.Patch("/inbox/conversations/{id}", s.handleUpdateConversation)
				cs.Post("/orders/{id}/cancel", s.handleCancelOrder)

				cs.Get("/gowa/chats", s.handleGowaListChats)
				cs.Get("/gowa/chats/{jid}/messages", s.handleGowaGetChatMessages)
				cs.Post("/gowa/chats/{jid}/send", s.handleGowaSendText)
				cs.Post("/gowa/chats/{jid}/send-media", s.handleGowaSendMedia)
				cs.Post("/gowa/chats/{jid}/send-template", s.handleGowaSendTemplate)
				cs.Post("/gowa/chats/{jid}/memory-reset", s.handleGowaChatMemoryReset)
				cs.Post("/inbox/conversations/{id}/memory-reset", s.handleConvMemoryReset)
				cs.Post("/revisions/{id}/decide", s.handleDecideRevision)
				cs.Post("/revisions/{id}/complete", s.handleCompleteRevision)
				cs.Post("/gowa/messages/{message_id}/reaction", s.handleGowaMessageReaction)
				cs.Post("/gowa/messages/{message_id}/read", s.handleGowaMessageAction("read"))
				cs.Get("/gowa/messages/{message_id}/download", s.handleGowaMessageDownload)
				cs.Get("/gowa/messages/{message_id}/inline", s.handleGowaMessageInlineMedia)
				cs.Get("/gowa/media-proxy", s.handleGowaMediaProxy)
			})

			// Shared protected file/submission/delivery-gate endpoints (strict per-object RBAC inside handlers)
			pr.Post("/orders/{id}/assets", s.handleUploadOrderAsset)
			pr.Get("/assets/{asset_id}/download", s.handleDownloadAsset)
			pr.Post("/orders/{id}/submissions", s.handleCreateSubmission)
			pr.Post("/orders/{id}/deliver", s.handleTriggerDeliver)

			// Worker routes (Worker & Owner)
			pr.Group(func(wk chi.Router) {
				wk.Use(auth.RequireRoles("worker", "owner"))
				wk.Get("/worker/overview", s.handleWorkerOverview)
				wk.Get("/jobs/{id}", s.handleGetJobDetail)
				wk.Post("/jobs/{id}/claim", s.handleClaimJob)
				wk.Post("/jobs/{id}/progress", s.handleUpdateJobProgress)
			})

			// Affiliate routes (Affiliate & Owner)
			pr.Group(func(af chi.Router) {
				af.Use(auth.RequireRoles("affiliate", "owner"))
				af.Get("/affiliate/overview", s.handleAffiliateOverview)
				af.Get("/affiliate/payout-account", s.handleGetPayoutAccount)
				af.Put("/affiliate/payout-account", s.handleUpsertPayoutAccount)
				af.Get("/withdrawals", s.handleListWithdrawals)
				af.Post("/withdrawals", s.handleCreateWithdrawal)
			})
		})
	})

	// Authenticated role-scoped WebSocket
	r.With(s.authSvc.RequireAuth).Get("/ws", s.handleWS)

	// Serve React static SPA fallback
	s.mountSPA(r)
	return r
}

func (s *Server) mountSPA(r chi.Router) {
	staticDir := s.cfg.StaticDir
	if staticDir == "" {
		return
	}
	serveIndex := func(w http.ResponseWriter, req *http.Request) {
		indexPath := filepath.Join(staticDir, "index.html")
		raw, err := os.ReadFile(indexPath)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{
				"service": s.loadAppBranding(req.Context()).AppName,
				"status":  "backend_ready",
				"note":    "Frontend build belum tersedia di APP_STATIC_DIR",
			})
			return
		}
		rendered := s.renderDynamicIndexHTML(req.Context(), string(raw))
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		_, _ = w.Write([]byte(rendered))
	}

	r.Get("/", serveIndex)
	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/api/") || strings.HasPrefix(req.URL.Path, "/hooks/") {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found", "message": "Endpoint tidak ditemukan"})
			return
		}
		clean := filepath.Clean(strings.TrimPrefix(req.URL.Path, "/"))
		if clean == "." || clean == "index.html" {
			serveIndex(w, req)
			return
		}
		target := filepath.Join(staticDir, clean)
		if info, err := os.Stat(target); err == nil && !info.IsDir() {
			if strings.HasPrefix(req.URL.Path, "/assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.ServeFile(w, req, target)
			return
		}
		serveIndex(w, req)
	})
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	return dec.Decode(dst)
}

func (s *Server) audit(ctx context.Context, p *auth.Principal, action, objType, objID string, meta map[string]any) {
	var actorID *uuid.UUID
	role := "system"
	if p != nil {
		actorID = &p.UserID
		role = p.Role
	}
	b, _ := json.Marshal(meta)
	if len(b) == 0 {
		b = []byte(`{}`)
	}
	_, _ = s.pool.Exec(ctx, `
		INSERT INTO audit_events (id, actor_id, actor_role, action, object_type, object_id, metadata)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, uuid.New(), actorID, role, action, objType, objID, b)
}

// --- Health & System ---

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	dbOK := s.pool.Ping(ctx) == nil
	gwStatus := s.gw.Status(ctx)
	code := http.StatusOK
	if !dbOK {
		code = http.StatusServiceUnavailable
	}
	writeJSON(w, code, map[string]any{
		"app_ready":         dbOK,
		"database_ok":       dbOK,
		"gateway_connected": gwStatus.Connected,
		"gateway_state":     gwStatus.State,
		"gateway_mode":      gwStatus.Mode,
		"last_sync_at":      gwStatus.LastSyncAt,
	})
}

func (s *Server) handleSystemHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	dbOK := s.pool.Ping(ctx) == nil
	gwStatus := s.gw.Status(ctx)
	branding := s.loadAppBranding(ctx)
	writeJSON(w, http.StatusOK, map[string]any{
		"app_name":        branding.AppName,
		"workspace_name":  branding.WorkspaceName,
		"branding":        branding,
		"app_env":         s.cfg.AppEnv,
		"timezone":        s.cfg.Timezone,
		"simulation_mode": s.cfg.SimulationMode,
		"app_ready":       dbOK,
		"database_ok":     dbOK,
		"ai_mode":         s.cfg.AIMode,
		"ai_model":        s.cfg.AIModel,
		"payment_mode":    s.cfg.PaymentMode,
		"gateway":         gwStatus,
		"server_time":     time.Now().UTC(),
	})
}

// --- Auth ---

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json", "message": "Format permintaan tidak valid"})
		return
	}
	email := strings.TrimSpace(strings.ToLower(req.Email))
	if email == "" || req.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "missing_credentials", "message": "Email dan kata sandi wajib diisi"})
		return
	}

	var id uuid.UUID
	var hash, fullName, phone, role, avatar string
	var isActive bool
	err := s.pool.QueryRow(r.Context(), `
		SELECT id, password_hash, full_name, phone, role, is_active, avatar_seed
		FROM users WHERE lower(email) = $1 LIMIT 1
	`, email).Scan(&id, &hash, &fullName, &phone, &role, &isActive, &avatar)
	if err != nil || !auth.VerifyPassword(hash, req.Password) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_credentials", "message": "Email atau kata sandi tidak cocok"})
		return
	}
	if !isActive {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "account_disabled", "message": "Akun ini telah dinonaktifkan oleh owner"})
		return
	}

	rawToken, exp, err := s.authSvc.CreateSession(r.Context(), id, r.UserAgent())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "session_error", "message": "Gagal membuat sesi"})
		return
	}
	s.authSvc.SetSessionCookie(w, rawToken, exp)

	p := &auth.Principal{UserID: id, Email: email, FullName: fullName, Phone: phone, Role: role, AvatarSeed: avatar}
	s.audit(r.Context(), p, "auth.login", "user", id.String(), map[string]any{"email": email})
	writeJSON(w, http.StatusOK, map[string]any{
		"user":       p,
		"expires_at": exp,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, ok := s.authSvc.AuthenticateRequest(r.Context(), r)
	raw := auth.ExtractToken(r)
	_ = s.authSvc.RevokeToken(r.Context(), raw)
	if ok {
		s.hub.DisconnectUser(p.UserID)
		s.audit(r.Context(), p, "auth.logout", "user", p.UserID.String(), nil)
	}
	s.authSvc.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"status": "logged_out"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	gwStatus := s.gw.Status(r.Context())
	assigned, _, csBrands := s.loadUserAssignedBrands(r.Context(), p.UserID)
	branding := s.loadAppBranding(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"user":            p,
		"workspace_name":  branding.WorkspaceName,
		"app_name":        branding.AppName,
		"branding":        branding,
		"timezone":        s.cfg.Timezone,
		"simulation_mode": s.cfg.SimulationMode,
		"gateway":         gwStatus,
		"assigned_brands": assigned,
		"can_cs_brands":   csBrands,
	})
}

func (s *Server) handleRecover(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if err := readJSON(r, &req); err != nil || strings.TrimSpace(req.Email) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_email", "message": "Masukkan email yang valid"})
		return
	}
	email := strings.TrimSpace(strings.ToLower(req.Email))
	var userID uuid.UUID
	err := s.pool.QueryRow(r.Context(), `SELECT id FROM users WHERE lower(email) = $1 AND is_active = TRUE`, email).Scan(&userID)
	resp := map[string]any{
		"message": "Jika email terdaftar, instruksi pemulihan telah disiapkan.",
	}
	if err == nil {
		raw, hash, err := auth.GenerateToken(24)
		if err == nil {
			exp := time.Now().UTC().Add(30 * time.Minute)
			_, _ = s.pool.Exec(r.Context(), `
				INSERT INTO password_reset_tokens (id, user_id, token_hash, expires_at)
				VALUES ($1, $2, $3, $4)
			`, uuid.New(), userID, hash, exp)
			s.audit(r.Context(), nil, "auth.recover_requested", "user", userID.String(), map[string]any{"email": email})
			if s.cfg.SimulationMode {
				resp["dev_reset_token"] = raw
				resp["dev_note"] = "Token hanya ditampilkan pada mode simulasi lokal."
			}
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token       string `json:"token"`
		NewPassword string `json:"new_password"`
	}
	if err := readJSON(r, &req); err != nil || len(req.NewPassword) < 8 || strings.TrimSpace(req.Token) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Token wajib diisi dan kata sandi minimal 8 karakter"})
		return
	}
	hash := auth.HashToken(strings.TrimSpace(req.Token))
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())

	var tokenID, userID uuid.UUID
	err = tx.QueryRow(r.Context(), `
		SELECT id, user_id FROM password_reset_tokens
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > NOW()
		FOR UPDATE
	`, hash).Scan(&tokenID, &userID)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_token", "message": "Token pemulihan tidak valid atau sudah kedaluwarsa"})
		return
	}
	pwHash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "hash_error"})
		return
	}
	_, _ = tx.Exec(r.Context(), `UPDATE users SET password_hash = $2, updated_at = NOW() WHERE id = $1`, userID, pwHash)
	_, _ = tx.Exec(r.Context(), `UPDATE password_reset_tokens SET used_at = NOW() WHERE id = $1`, tokenID)
	_, _ = tx.Exec(r.Context(), `UPDATE sessions SET revoked_at = NOW() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.hub.DisconnectUser(userID)
	s.audit(r.Context(), nil, "auth.password_reset", "user", userID.String(), nil)
	writeJSON(w, http.StatusOK, map[string]any{"message": "Kata sandi berhasil diperbarui. Silakan masuk kembali."})
}

// --- Notifications ---

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, allowed, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	var rows pgx.Rows
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT n.id, n.brand_id, COALESCE(b.name,''), COALESCE(b.color_token,'mint'),
			       n.title, n.body, n.category, n.object_type, n.object_id, n.is_read, n.created_at
			FROM notifications n
			LEFT JOIN brands b ON b.id = n.brand_id
			WHERE n.user_id = $1 AND n.brand_id = $2
			ORDER BY n.created_at DESC LIMIT 50
		`, p.UserID, *brandFilter)
	} else if p.Role != "owner" {
		if len(allowed) == 0 {
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{}, "unread_count": 0})
			return
		}
		rows, err = s.pool.Query(r.Context(), `
			SELECT n.id, n.brand_id, COALESCE(b.name,''), COALESCE(b.color_token,'mint'),
			       n.title, n.body, n.category, n.object_type, n.object_id, n.is_read, n.created_at
			FROM notifications n
			LEFT JOIN brands b ON b.id = n.brand_id
			WHERE n.user_id = $1 AND (n.brand_id IS NULL OR n.brand_id = ANY($2))
			ORDER BY n.created_at DESC LIMIT 50
		`, p.UserID, allowed)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT n.id, n.brand_id, COALESCE(b.name,''), COALESCE(b.color_token,'mint'),
			       n.title, n.body, n.category, n.object_type, n.object_id, n.is_read, n.created_at
			FROM notifications n
			LEFT JOIN brands b ON b.id = n.brand_id
			WHERE n.user_id = $1
			ORDER BY n.created_at DESC LIMIT 50
		`, p.UserID)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	type item struct {
		ID         uuid.UUID  `json:"id"`
		BrandID    *uuid.UUID `json:"brand_id,omitempty"`
		BrandName  string     `json:"brand_name,omitempty"`
		BrandColor string     `json:"brand_color,omitempty"`
		Title      string     `json:"title"`
		Body       string     `json:"body"`
		Category   string     `json:"category"`
		ObjectType string     `json:"object_type"`
		ObjectID   string     `json:"object_id"`
		IsRead     bool       `json:"is_read"`
		CreatedAt  time.Time  `json:"created_at"`
	}
	list := make([]item, 0)
	unread := 0
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.Title, &it.Body, &it.Category, &it.ObjectType, &it.ObjectID, &it.IsRead, &it.CreatedAt); err == nil {
			if !it.IsRead {
				unread++
			}
			list = append(list, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": list, "unread_count": unread})
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	_, _ = s.pool.Exec(r.Context(), `UPDATE notifications SET is_read = TRUE WHERE id = $1 AND user_id = $2`, id, p.UserID)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
}

// --- Owner Dashboard ---

func pctDelta(curr, prev int64) *int {
	if prev == 0 {
		return nil
	}
	d := int(math.Round(float64(curr-prev) / float64(prev) * 100.0))
	return &d
}

func (s *Server) handleDashboardSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	period := r.URL.Query().Get("period")
	days := 0
	label := "1 Tahun Terakhir"
	switch period {
	case "1d":
		days = 1
		label = "Hari Ini"
	case "7d":
		days = 7
		label = "7 Hari Terakhir"
	case "30d":
		days = 30
		label = "30 Hari Terakhir"
	case "1y", "":
		period = "1y"
		label = "1 Tahun Terakhir"
	default:
		period = "1y"
		label = "1 Tahun Terakhir"
	}

	loc := s.cfg.Location
	nowLocal := time.Now().In(loc)
	var startLocal, endLocal, prevStartLocal time.Time
	if period == "1y" {
		monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)
		endLocal = monthStart.AddDate(0, 1, 0)
		startLocal = monthStart.AddDate(0, -11, 0)
		prevStartLocal = startLocal.AddDate(-1, 0, 0)
	} else {
		endLocal = time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day()+1, 0, 0, 0, 0, loc)
		startLocal = endLocal.AddDate(0, 0, -days)
		prevStartLocal = startLocal.AddDate(0, 0, -days)
	}

	ctx := r.Context()
	queryStats := func(from, to time.Time) (inb, outSent, aiReplied, contacts int64) {
		if brandFilter != nil {
			_ = s.pool.QueryRow(ctx, `
				SELECT
					COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'inbound')::bigint,
					COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'outbound')::bigint,
					COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'outbound' AND m.origin = 'ai')::bigint,
					COUNT(DISTINCT m.conversation_id)::bigint
				FROM messages m
				JOIN conversations cv ON cv.id = m.conversation_id
				WHERE cv.brand_id = $3 AND m.sent_at >= $1 AND m.sent_at < $2 AND m.gateway_message_id IS NOT NULL
			`, from.UTC(), to.UTC(), *brandFilter).Scan(&inb, &outSent, &aiReplied, &contacts)
		} else {
			_ = s.pool.QueryRow(ctx, `
				SELECT
					COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'inbound')::bigint,
					COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound')::bigint,
					COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound' AND origin = 'ai')::bigint,
					COUNT(DISTINCT conversation_id)::bigint
				FROM messages
				WHERE sent_at >= $1 AND sent_at < $2 AND gateway_message_id IS NOT NULL
			`, from.UTC(), to.UTC()).Scan(&inb, &outSent, &aiReplied, &contacts)
		}
		return
	}
	inb, outSent, aiReplied, contacts := queryStats(startLocal, endLocal)
	pInb, pOutSent, pAIReplied, pContacts := queryStats(prevStartLocal, startLocal)

	// Series (monthly for 1y, daily otherwise, in business timezone)
	type chartPoint struct {
		Label     string `json:"label"`
		Date      string `json:"date"`
		Inbound   int64  `json:"inbound"`
		Outbound  int64  `json:"outbound"`
		AIReplied int64  `json:"ai_replied"`
	}
	dayNames := []string{"Min", "Sen", "Sel", "Rab", "Kam", "Jum", "Sab"}
	monthNames := []string{"", "Jan", "Feb", "Mar", "Apr", "Mei", "Jun", "Jul", "Agu", "Sep", "Okt", "Nov", "Des"}
	var series []chartPoint
	if period == "1y" {
		series = make([]chartPoint, 0, 12)
		for i := 0; i < 12; i++ {
			mStart := startLocal.AddDate(0, i, 0)
			mEnd := mStart.AddDate(0, 1, 0)
			var mi, mo, mai int64
			if brandFilter != nil {
				_ = s.pool.QueryRow(ctx, `
					SELECT
						COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'inbound')::bigint,
						COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'outbound')::bigint,
						COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'outbound' AND m.origin = 'ai')::bigint
					FROM messages m
					JOIN conversations cv ON cv.id = m.conversation_id
					WHERE cv.brand_id = $3 AND m.sent_at >= $1 AND m.sent_at < $2 AND m.gateway_message_id IS NOT NULL
				`, mStart.UTC(), mEnd.UTC(), *brandFilter).Scan(&mi, &mo, &mai)
			} else {
				_ = s.pool.QueryRow(ctx, `
					SELECT
						COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'inbound')::bigint,
						COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound')::bigint,
						COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound' AND origin = 'ai')::bigint
					FROM messages
					WHERE sent_at >= $1 AND sent_at < $2 AND gateway_message_id IS NOT NULL
				`, mStart.UTC(), mEnd.UTC()).Scan(&mi, &mo, &mai)
			}
			series = append(series, chartPoint{
				Label:     monthNames[int(mStart.Month())],
				Date:      mStart.Format("2006-01"),
				Inbound:   mi,
				Outbound:  mo,
				AIReplied: mai,
			})
		}
	} else {
		series = make([]chartPoint, 0, days)
		for i := 0; i < days; i++ {
			dStart := startLocal.AddDate(0, 0, i)
			dEnd := dStart.AddDate(0, 0, 1)
			var di, do, dai int64
			if brandFilter != nil {
				_ = s.pool.QueryRow(ctx, `
					SELECT
						COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'inbound')::bigint,
						COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'outbound')::bigint,
						COUNT(DISTINCT m.gateway_message_id) FILTER (WHERE m.direction = 'outbound' AND m.origin = 'ai')::bigint
					FROM messages m
					JOIN conversations cv ON cv.id = m.conversation_id
					WHERE cv.brand_id = $3 AND m.sent_at >= $1 AND m.sent_at < $2 AND m.gateway_message_id IS NOT NULL
				`, dStart.UTC(), dEnd.UTC(), *brandFilter).Scan(&di, &do, &dai)
			} else {
				_ = s.pool.QueryRow(ctx, `
					SELECT
						COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'inbound')::bigint,
						COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound')::bigint,
						COUNT(DISTINCT gateway_message_id) FILTER (WHERE direction = 'outbound' AND origin = 'ai')::bigint
					FROM messages
					WHERE sent_at >= $1 AND sent_at < $2 AND gateway_message_id IS NOT NULL
				`, dStart.UTC(), dEnd.UTC()).Scan(&di, &do, &dai)
			}
			lbl := dayNames[dStart.Weekday()]
			if days > 7 {
				lbl = dStart.Format("02/01")
			}
			series = append(series, chartPoint{
				Label:     lbl,
				Date:      dStart.Format("2006-01-02"),
				Inbound:   di,
				Outbound:  do,
				AIReplied: dai,
			})
		}
	}

	// Brand comparison breakdown (used when viewing "Semua Brand")
	type brandStat struct {
		BrandID      uuid.UUID `json:"brand_id"`
		Name         string    `json:"name"`
		ColorToken   string    `json:"color_token"`
		Inbound      int64     `json:"inbound"`
		Outbound     int64     `json:"outbound"`
		OrdersCount  int64     `json:"orders_count"`
		RevenueTotal int64     `json:"revenue_total"`
		DeviceCount  int64     `json:"device_count"`
	}
	breakdown := make([]brandStat, 0)
	if brows, berr := s.pool.Query(ctx, `
		SELECT b.id, b.name, b.color_token,
			COALESCE((SELECT COUNT(DISTINCT m.gateway_message_id) FROM messages m JOIN conversations cv ON cv.id=m.conversation_id WHERE cv.brand_id=b.id AND m.direction='inbound' AND m.sent_at >= $1 AND m.sent_at < $2 AND m.gateway_message_id IS NOT NULL), 0)::bigint,
			COALESCE((SELECT COUNT(DISTINCT m.gateway_message_id) FROM messages m JOIN conversations cv ON cv.id=m.conversation_id WHERE cv.brand_id=b.id AND m.direction='outbound' AND m.sent_at >= $1 AND m.sent_at < $2 AND m.gateway_message_id IS NOT NULL), 0)::bigint,
			COALESCE((SELECT COUNT(*) FROM orders o WHERE o.brand_id=b.id AND o.created_at >= $1 AND o.created_at < $2 AND o.status <> 'cancelled'), 0)::bigint,
			COALESCE((SELECT SUM(a.allocated_amount) FROM allocations a WHERE a.brand_id=b.id AND a.created_at >= $1 AND a.created_at < $2), 0)::bigint,
			COALESCE((SELECT COUNT(*) FROM brand_devices bd WHERE bd.brand_id=b.id), 0)::bigint
		FROM brands b
		WHERE b.is_active = TRUE
		ORDER BY b.is_default DESC, b.name ASC
	`, startLocal.UTC(), endLocal.UTC()); berr == nil {
		for brows.Next() {
			var bs brandStat
			if brows.Scan(&bs.BrandID, &bs.Name, &bs.ColorToken, &bs.Inbound, &bs.Outbound, &bs.OrdersCount, &bs.RevenueTotal, &bs.DeviceCount) == nil {
				breakdown = append(breakdown, bs)
			}
		}
		brows.Close()
	}

	// Recent 4 chats (filtered strictly by brand if selected)
	type chatItem struct {
		ID                 uuid.UUID  `json:"id"`
		JID                string     `json:"jid,omitempty"`
		BrandID            *uuid.UUID `json:"brand_id,omitempty"`
		BrandName          string     `json:"brand_name,omitempty"`
		BrandColor         string     `json:"brand_color,omitempty"`
		DeviceID           string     `json:"device_id,omitempty"`
		CustomerID         uuid.UUID  `json:"customer_id"`
		CustomerName       string     `json:"customer_name"`
		CustomerPhone      string     `json:"customer_phone"`
		AvatarSeed         string     `json:"avatar_seed"`
		AIMode             string     `json:"ai_mode"`
		UnreadCount        int        `json:"unread_count"`
		LastMessageAt      *time.Time `json:"last_message_at"`
		LastMessagePreview string     `json:"last_message_preview"`
		IsGroup            bool       `json:"is_group,omitempty"`
	}
	chats := make([]chatItem, 0, 4)
	if live, ok := s.liveGOWA(); ok {
		devsToCheck := []string{s.cfg.GowaDeviceID}
		if brandFilter != nil {
			devsToCheck = s.listDeviceIDsForBrand(ctx, *brandFilter)
		}
		for _, dev := range devsToCheck {
			if len(chats) >= 4 || dev == "" {
				break
			}
			dbID, dbName := s.resolveBrandForDevice(ctx, dev)
			_, dbColor := s.loadBrandNameAndColor(ctx, dbID)
			if lc, lraw, lerr := live.ProxyJSON(ctx, http.MethodGet, "/chats?limit=10&offset=0", dev, nil); lerr == nil && lc == 200 {
				var parsed struct {
					Results struct {
						Data []struct {
							JID             string `json:"jid"`
							Name            string `json:"name"`
							LastMessageTime string `json:"last_message_time"`
						} `json:"data"`
					} `json:"results"`
				}
				_ = json.Unmarshal(lraw, &parsed)
				for _, c := range parsed.Results.Data {
					if c.JID == "" || c.JID == "status@broadcast" {
						continue
					}
					name := strings.TrimSpace(c.Name)
					if name == "" {
						name = strings.Split(c.JID, "@")[0]
					}
					isGrp := strings.HasSuffix(c.JID, "@g.us")
					preview := "Chat Personal · WhatsApp Live"
					if isGrp {
						preview = "Grup WhatsApp · AI Nonaktif"
					}
					var ts *time.Time
					if t, err := time.Parse(time.RFC3339, c.LastMessageTime); err == nil {
						ts = &t
					}
					bid := dbID
					chats = append(chats, chatItem{
						ID:                 uuid.NewSHA1(uuid.NameSpaceOID, []byte(dev+":"+c.JID)),
						JID:                c.JID,
						BrandID:            &bid,
						BrandName:          dbName,
						BrandColor:         dbColor,
						DeviceID:           dev,
						CustomerName:       name,
						CustomerPhone:      strings.Split(c.JID, "@")[0],
						AvatarSeed:         strings.ToLower(strings.Split(name, " ")[0]),
						AIMode:             "manual",
						LastMessageAt:      ts,
						LastMessagePreview: preview,
						IsGroup:            isGrp,
					})
					if len(chats) >= 4 {
						break
					}
				}
			}
		}
	}
	if len(chats) == 0 {
		var rows pgx.Rows
		var err error
		if brandFilter != nil {
			rows, err = s.pool.Query(ctx, `
				SELECT cv.id, cv.customer_id, cv.brand_id, b.name, b.color_token, cv.gateway_device_id,
				       c.name, c.phone, c.avatar_seed, cv.ai_mode,
				       cv.unread_count, cv.last_message_at, cv.last_message_preview
				FROM conversations cv
				JOIN customers c ON c.id = cv.customer_id
				JOIN brands b ON b.id = cv.brand_id
				WHERE cv.brand_id = $1
				ORDER BY cv.last_message_at DESC NULLS LAST LIMIT 4
			`, *brandFilter)
		} else {
			rows, err = s.pool.Query(ctx, `
				SELECT cv.id, cv.customer_id, cv.brand_id, b.name, b.color_token, cv.gateway_device_id,
				       c.name, c.phone, c.avatar_seed, cv.ai_mode,
				       cv.unread_count, cv.last_message_at, cv.last_message_preview
				FROM conversations cv
				JOIN customers c ON c.id = cv.customer_id
				JOIN brands b ON b.id = cv.brand_id
				ORDER BY cv.last_message_at DESC NULLS LAST LIMIT 4
			`)
		}
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var c chatItem
				if err := rows.Scan(&c.ID, &c.CustomerID, &c.BrandID, &c.BrandName, &c.BrandColor, &c.DeviceID, &c.CustomerName, &c.CustomerPhone, &c.AvatarSeed, &c.AIMode, &c.UnreadCount, &c.LastMessageAt, &c.LastMessagePreview); err == nil {
					chats = append(chats, c)
				}
			}
		}
	}

	// Pending actions (brand-scoped)
	var pPrices, pReviews, openJobs, pWithdrawals, failedDeliv, failedEsc int64
	if brandFilter != nil {
		_ = s.pool.QueryRow(ctx, `
			SELECT
				(SELECT COUNT(*)::bigint FROM orders WHERE brand_id=$1 AND needs_owner_price = TRUE AND status = 'draft'),
				(SELECT COUNT(*)::bigint FROM assignments WHERE brand_id=$1 AND status = 'awaiting_review'),
				(SELECT COUNT(*)::bigint FROM assignments WHERE brand_id=$1 AND status = 'open'),
				(SELECT COUNT(*)::bigint FROM withdrawals WHERE brand_id=$1 AND status IN ('requested', 'processing')),
				(SELECT COUNT(*)::bigint FROM deliveries d JOIN orders o ON o.id=d.order_id WHERE o.brand_id=$1 AND d.status IN ('failed', 'needs_reconciliation')),
				(SELECT COUNT(*)::bigint FROM ai_escalations WHERE brand_id=$1 AND status = 'failed')
		`, *brandFilter).Scan(&pPrices, &pReviews, &openJobs, &pWithdrawals, &failedDeliv, &failedEsc)
	} else {
		_ = s.pool.QueryRow(ctx, `
			SELECT
				(SELECT COUNT(*)::bigint FROM orders WHERE needs_owner_price = TRUE AND status = 'draft'),
				(SELECT COUNT(*)::bigint FROM assignments WHERE status = 'awaiting_review'),
				(SELECT COUNT(*)::bigint FROM assignments WHERE status = 'open'),
				(SELECT COUNT(*)::bigint FROM withdrawals WHERE status IN ('requested', 'processing')),
				(SELECT COUNT(*)::bigint FROM deliveries WHERE status IN ('failed', 'needs_reconciliation')),
				(SELECT COUNT(*)::bigint FROM ai_escalations WHERE status = 'failed')
		`).Scan(&pPrices, &pReviews, &openJobs, &pWithdrawals, &failedDeliv, &failedEsc)
	}

	totalPending := pPrices + pReviews + openJobs + pWithdrawals + failedDeliv + failedEsc

	// Priority items list
	type priorityItem struct {
		ID       string `json:"id"`
		Kind     string `json:"kind"`
		Title    string `json:"title"`
		Subtitle string `json:"subtitle"`
		Href     string `json:"href"`
		Severity string `json:"severity"`
	}
	priorities := make([]priorityItem, 0, 6)
	if failedEsc > 0 {
		priorities = append(priorities, priorityItem{ID: "escalations", Kind: "escalation", Title: "Eskalasi AI Gagal Terkirim", Subtitle: "Periksa nomor WA Owner di Pengaturan Global", Href: "/automation", Severity: "danger"})
	}
	if pPrices > 0 {
		priorities = append(priorities, priorityItem{ID: "prices", Kind: "price", Title: "Persetujuan Harga Khusus", Subtitle: "Ada permintaan di luar katalog standar", Href: "/orders", Severity: "lemon"})
	}
	if pReviews > 0 {
		priorities = append(priorities, priorityItem{ID: "reviews", Kind: "review", Title: "Hasil Menunggu Pemeriksaan", Subtitle: "Worker telah mengajukan hasil untuk QC", Href: "/workers", Severity: "lilac"})
	}
	if openJobs > 0 {
		priorities = append(priorities, priorityItem{ID: "jobs", Kind: "job", Title: "Tugas Belum Diklaim", Subtitle: "Masih terbuka di bursa worker", Href: "/workers", Severity: "mint"})
	}
	if pWithdrawals > 0 {
		priorities = append(priorities, priorityItem{ID: "withdrawals", Kind: "withdrawal", Title: "Pencairan Afiliasi Tertunda", Subtitle: "Menunggu transfer manual & bukti", Href: "/affiliates", Severity: "danger"})
	}
	if failedDeliv > 0 {
		priorities = append(priorities, priorityItem{ID: "deliveries", Kind: "delivery", Title: "Pengiriman Perlu Rekonsiliasi", Subtitle: "Periksa status file hasil sebelum ulang", Href: "/orders", Severity: "danger"})
	}

	var brandDevices []string
	if brandFilter != nil {
		brandDevices = s.listDeviceIDsForBrand(ctx, *brandFilter)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"brand_id":        brandFilter,
		"period":          period,
		"period_label":    label,
		"timezone":        s.cfg.Timezone,
		"brand_devices":   brandDevices,
		"brand_breakdown": breakdown,
		"stats": []map[string]any{
			{"key": "inbound", "label": "Pesan Masuk", "value": inb, "delta_pct": pctDelta(inb, pInb), "tooltip": "ID pesan unik yang diterima dari pelanggan pada periode ini."},
			{"key": "outbound", "label": "Pesan Terkirim", "value": outSent, "delta_pct": pctDelta(outSent, pOutSent), "tooltip": "ID pesan unik keluar yang diterima gateway WhatsApp."},
			{"key": "ai_replied", "label": "Pesan Dibalas AI", "value": aiReplied, "delta_pct": pctDelta(aiReplied, pAIReplied), "tooltip": "Pesan keluar yang dibalas otomatis oleh AI Agent pada periode ini."},
			{"key": "contacts", "label": "Kontak Aktif", "value": contacts, "delta_pct": pctDelta(contacts, pContacts), "tooltip": "Pelanggan unik yang berinteraksi dalam periode terpilih."},
		},
		"chart":          series,
		"recent_chats":   chats,
		"pending_total":  totalPending,
		"pending_counts": map[string]int64{"prices": pPrices, "reviews": pReviews, "open_jobs": openJobs, "withdrawals": pWithdrawals, "failed_deliveries": failedDeliv, "failed_escalations": failedEsc},
		"priority_items": priorities,
		"gateway":        s.gw.Status(ctx),
		"synced_at":      time.Now().UTC(),
	})
}

// --- Users & Skills (Owner only) ---

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `
		SELECT u.id, u.email, u.full_name, u.phone, u.role, u.is_active, u.avatar_seed, u.created_at,
		       COALESCE(array_agg(DISTINCT ws.skill_code) FILTER (WHERE ws.skill_code IS NOT NULL), '{}') AS skills
		FROM users u
		LEFT JOIN worker_skills ws ON ws.user_id = u.id
		GROUP BY u.id
		ORDER BY CASE u.role WHEN 'owner' THEN 0 WHEN 'worker' THEN 1 ELSE 2 END, u.full_name ASC
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	type brandChip struct {
		BrandID    uuid.UUID `json:"brand_id"`
		BrandName  string    `json:"brand_name"`
		ColorToken string    `json:"color_token"`
		CanCS      bool      `json:"can_cs"`
	}
	type userRow struct {
		ID         uuid.UUID   `json:"id"`
		Email      string      `json:"email"`
		FullName   string      `json:"full_name"`
		Phone      string      `json:"phone"`
		Role       string      `json:"role"`
		IsActive   bool        `json:"is_active"`
		AvatarSeed string      `json:"avatar_seed"`
		CreatedAt  time.Time   `json:"created_at"`
		Skills     []string    `json:"skills"`
		Brands     []brandChip `json:"brands"`
	}
	out := make([]userRow, 0)
	for rows.Next() {
		var u userRow
		if err := rows.Scan(&u.ID, &u.Email, &u.FullName, &u.Phone, &u.Role, &u.IsActive, &u.AvatarSeed, &u.CreatedAt, &u.Skills); err == nil {
			u.Brands = []brandChip{}
			out = append(out, u)
		}
	}
	rows.Close()
	if brows, berr := s.pool.Query(r.Context(), `
		SELECT uba.user_id, b.id, b.name, b.color_token, uba.can_cs
		FROM user_brand_assignments uba
		JOIN brands b ON b.id = uba.brand_id
		ORDER BY b.name ASC
	`); berr == nil {
		byUser := make(map[uuid.UUID][]brandChip)
		for brows.Next() {
			var uid uuid.UUID
			var bc brandChip
			if brows.Scan(&uid, &bc.BrandID, &bc.BrandName, &bc.ColorToken, &bc.CanCS) == nil {
				byUser[uid] = append(byUser[uid], bc)
			}
		}
		brows.Close()
		for i := range out {
			if list, ok := byUser[out[i].ID]; ok {
				out[i].Brands = list
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	var req struct {
		Email    string      `json:"email"`
		Password string      `json:"password"`
		FullName string      `json:"full_name"`
		Phone    string      `json:"phone"`
		Role     string      `json:"role"`
		BrandIDs []uuid.UUID `json:"brand_ids"`
		CanCS    bool        `json:"can_cs"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	req.Email = strings.TrimSpace(strings.ToLower(req.Email))
	req.FullName = strings.TrimSpace(req.FullName)
	req.Role = strings.TrimSpace(strings.ToLower(req.Role))
	if req.Email == "" || req.FullName == "" || len(req.Password) < 8 || (req.Role != "owner" && req.Role != "worker" && req.Role != "affiliate") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Data pengguna tidak lengkap atau role tidak valid (hanya owner, worker, affiliate)"})
		return
	}
	pwHash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "hash_error"})
		return
	}

	id := uuid.New()
	_, err = s.pool.Exec(r.Context(), `
		INSERT INTO users (id, email, password_hash, full_name, phone, role, is_active, avatar_seed)
		VALUES ($1, $2, $3, $4, $5, $6, TRUE, $7)
	`, id, req.Email, pwHash, req.FullName, req.Phone, req.Role, strings.Split(req.Email, "@")[0])
	if err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "email_exists", "message": "Email sudah terdaftar"})
		return
	}
	if req.Role == "affiliate" {
		_, _ = s.pool.Exec(r.Context(), `
			INSERT INTO affiliate_accounts (id, user_id, display_code, status)
			VALUES ($1, $2, $3, 'active')
		`, uuid.New(), id, "AF-"+strings.ToUpper(id.String()[:6]))
	}
	if req.Role != "owner" && len(req.BrandIDs) > 0 {
		canCS := req.CanCS && req.Role == "worker"
		for _, bid := range req.BrandIDs {
			_, _ = s.pool.Exec(r.Context(), `
				INSERT INTO user_brand_assignments (user_id, brand_id, can_cs, created_by)
				VALUES ($1,$2,$3,$4) ON CONFLICT (user_id, brand_id) DO UPDATE SET can_cs=EXCLUDED.can_cs
			`, id, bid, canCS, actor.UserID)
		}
	}
	s.audit(r.Context(), actor, "user.created", "user", id.String(), map[string]any{"role": req.Role})
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "email": req.Email, "full_name": req.FullName, "role": req.Role, "is_active": true})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		FullName *string `json:"full_name"`
		Phone    *string `json:"phone"`
		IsActive *bool   `json:"is_active"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	var fullName, phone, role string
	var isActive bool
	err = s.pool.QueryRow(r.Context(), `SELECT full_name, phone, role, is_active FROM users WHERE id = $1`, id).Scan(&fullName, &phone, &role, &isActive)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if req.FullName != nil && strings.TrimSpace(*req.FullName) != "" {
		fullName = strings.TrimSpace(*req.FullName)
	}
	if req.Phone != nil {
		phone = strings.TrimSpace(*req.Phone)
	}
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	if id == actor.UserID && !isActive {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "cannot_disable_self", "message": "Tidak dapat menonaktifkan akun yang sedang dipakai"})
		return
	}
	_, err = s.pool.Exec(r.Context(), `UPDATE users SET full_name=$2, phone=$3, is_active=$4, updated_at=NOW() WHERE id=$1`, id, fullName, phone, isActive)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if !isActive {
		_ = s.authSvc.RevokeAllForUser(r.Context(), id)
		s.hub.DisconnectUser(id)
	}
	s.audit(r.Context(), actor, "user.updated", "user", id.String(), map[string]any{"is_active": isActive})
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "full_name": fullName, "phone": phone, "role": role, "is_active": isActive})
}

func (s *Server) handleUpdateUserSkills(w http.ResponseWriter, r *http.Request) {
	actor, _ := auth.PrincipalFromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		Skills []string `json:"skills"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())
	_, _ = tx.Exec(r.Context(), `DELETE FROM worker_skills WHERE user_id = $1`, id)
	clean := make([]string, 0, len(req.Skills))
	for _, sk := range req.Skills {
		sk = strings.TrimSpace(strings.ToLower(sk))
		if sk == "" {
			continue
		}
		clean = append(clean, sk)
		_, _ = tx.Exec(r.Context(), `INSERT INTO worker_skills (user_id, skill_code, approved_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, id, sk, actor.UserID)
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), actor, "worker.skills_updated", "user", id.String(), map[string]any{"skills": clean})
	writeJSON(w, http.StatusOK, map[string]any{"user_id": id, "skills": clean})
}

// --- Customers & Orders (Owner only) ---

func (s *Server) handleListCustomers(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	var rows pgx.Rows
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT c.id, c.brand_id, b.name, b.color_token, c.phone, c.name, c.avatar_seed, c.latest_source,
			       c.internal_notes,
			       COUNT(o.id)::bigint AS total_orders,
			       COUNT(o.id) FILTER (WHERE o.status IN ('draft', 'awaiting_initial_payment', 'active'))::bigint AS active_orders,
			       c.updated_at
			FROM customers c
			JOIN brands b ON b.id = c.brand_id
			LEFT JOIN orders o ON o.customer_id = c.id AND o.brand_id = c.brand_id
			WHERE c.brand_id = $1 AND ($2 = '' OR LOWER(c.name) LIKE '%' || $2 || '%' OR LOWER(c.phone) LIKE '%' || $2 || '%')
			GROUP BY c.id, b.name, b.color_token
			ORDER BY c.updated_at DESC
		`, *brandFilter, q)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT c.id, c.brand_id, b.name, b.color_token, c.phone, c.name, c.avatar_seed, c.latest_source,
			       c.internal_notes,
			       COUNT(o.id)::bigint AS total_orders,
			       COUNT(o.id) FILTER (WHERE o.status IN ('draft', 'awaiting_initial_payment', 'active'))::bigint AS active_orders,
			       c.updated_at
			FROM customers c
			JOIN brands b ON b.id = c.brand_id
			LEFT JOIN orders o ON o.customer_id = c.id AND o.brand_id = c.brand_id
			WHERE ($1 = '' OR LOWER(c.name) LIKE '%' || $1 || '%' OR LOWER(c.phone) LIKE '%' || $1 || '%')
			GROUP BY c.id, b.name, b.color_token
			ORDER BY c.updated_at DESC
		`, q)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	type item struct {
		ID            uuid.UUID `json:"id"`
		BrandID       uuid.UUID `json:"brand_id"`
		BrandName     string    `json:"brand_name"`
		BrandColor    string    `json:"brand_color"`
		Phone         string    `json:"phone"`
		Name          string    `json:"name"`
		AvatarSeed    string    `json:"avatar_seed"`
		LatestSource  string    `json:"latest_source"`
		InternalNotes string    `json:"internal_notes"`
		TotalOrders   int64     `json:"total_orders"`
		ActiveOrders  int64     `json:"active_orders"`
		UpdatedAt     time.Time `json:"updated_at"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.Phone, &it.Name, &it.AvatarSeed, &it.LatestSource, &it.InternalNotes, &it.TotalOrders, &it.ActiveOrders, &it.UpdatedAt); err == nil {
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleGetCustomer(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var brandID uuid.UUID
	var brandName, brandColor, name, phone, source, notes string
	var affID *uuid.UUID
	err = s.pool.QueryRow(r.Context(), `
		SELECT c.brand_id, b.name, b.color_token, c.name, c.phone, c.latest_source, c.internal_notes, c.referred_by_affiliate_id
		FROM customers c JOIN brands b ON b.id = c.brand_id
		WHERE c.id = $1
	`, id).Scan(&brandID, &brandName, &brandColor, &name, &phone, &source, &notes, &affID)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	rows, _ := s.pool.Query(r.Context(), `
		SELECT id, order_code, title, status, payment_status, net_amount, paid_amount, remaining_amount, deadline_at
		FROM orders WHERE customer_id = $1 AND brand_id = $2 ORDER BY created_at DESC
	`, id, brandID)
	type orderRow struct {
		ID              uuid.UUID  `json:"id"`
		OrderCode       string     `json:"order_code"`
		Title           string     `json:"title"`
		Status          string     `json:"status"`
		PaymentStatus   string     `json:"payment_status"`
		NetAmount       int64      `json:"net_amount"`
		PaidAmount      int64      `json:"paid_amount"`
		RemainingAmount int64      `json:"remaining_amount"`
		DeadlineAt      *time.Time `json:"deadline_at"`
	}
	orders := make([]orderRow, 0)
	if rows != nil {
		defer rows.Close()
		for rows.Next() {
			var o orderRow
			if err := rows.Scan(&o.ID, &o.OrderCode, &o.Title, &o.Status, &o.PaymentStatus, &o.NetAmount, &o.PaidAmount, &o.RemainingAmount, &o.DeadlineAt); err == nil {
				orders = append(orders, o)
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": id, "brand_id": brandID, "brand_name": brandName, "brand_color": brandColor,
		"name": name, "phone": phone, "latest_source": source, "internal_notes": notes,
		"referred_by_affiliate_id": affID, "orders": orders,
	})
}

func (s *Server) handleUpdateCustomerNotes(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_id"})
		return
	}
	var req struct {
		InternalNotes string `json:"internal_notes"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	tag, err := s.pool.Exec(r.Context(), `UPDATE customers SET internal_notes=$2, updated_at=NOW() WHERE id=$1`, id, strings.TrimSpace(req.InternalNotes))
	if err != nil || tag.RowsAffected() == 0 {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not_found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "internal_notes": strings.TrimSpace(req.InternalNotes)})
}

func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, _, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	q := strings.TrimSpace(strings.ToLower(r.URL.Query().Get("q")))
	includeDrafts := r.URL.Query().Get("include_drafts") == "true"
	var rows pgx.Rows
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT o.id, o.brand_id, b.name, b.color_token, o.order_code, COALESCE(o.client_order_number, 0),
			       COALESCE(og.group_code, ''), COALESCE(o.topic, ''), o.page_count,
			       o.title, c.name, o.status, o.payment_status,
			       o.net_amount, o.paid_amount, o.remaining_amount, o.needs_owner_price, o.deadline_at,
			       COALESCE(a.status, 'pending_assignment') AS job_status
			FROM orders o
			JOIN brands b ON b.id = o.brand_id
			JOIN customers c ON c.id = o.customer_id
			LEFT JOIN assignments a ON a.order_id = o.id
			LEFT JOIN order_groups og ON og.id = o.group_id
			WHERE o.brand_id = $1 AND ($3 OR o.is_recorded = TRUE) AND ($2 = '' OR LOWER(o.order_code) LIKE '%' || $2 || '%' OR LOWER(o.title) LIKE '%' || $2 || '%' OR LOWER(c.name) LIKE '%' || $2 || '%')
			ORDER BY o.created_at DESC
		`, *brandFilter, q, includeDrafts)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT o.id, o.brand_id, b.name, b.color_token, o.order_code, COALESCE(o.client_order_number, 0),
			       COALESCE(og.group_code, ''), COALESCE(o.topic, ''), o.page_count,
			       o.title, c.name, o.status, o.payment_status,
			       o.net_amount, o.paid_amount, o.remaining_amount, o.needs_owner_price, o.deadline_at,
			       COALESCE(a.status, 'pending_assignment') AS job_status
			FROM orders o
			JOIN brands b ON b.id = o.brand_id
			JOIN customers c ON c.id = o.customer_id
			LEFT JOIN assignments a ON a.order_id = o.id
			LEFT JOIN order_groups og ON og.id = o.group_id
			WHERE ($2 OR o.is_recorded = TRUE) AND ($1 = '' OR LOWER(o.order_code) LIKE '%' || $1 || '%' OR LOWER(o.title) LIKE '%' || $1 || '%' OR LOWER(c.name) LIKE '%' || $1 || '%')
			ORDER BY o.created_at DESC
		`, q, includeDrafts)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()

	type item struct {
		ID                uuid.UUID  `json:"id"`
		BrandID           uuid.UUID  `json:"brand_id"`
		BrandName         string     `json:"brand_name"`
		BrandColor        string     `json:"brand_color"`
		OrderCode         string     `json:"order_code"`
		ClientOrderNumber int        `json:"client_order_number"`
		ClientOrderLabel  string     `json:"client_order_label"`
		GroupCode         string     `json:"group_code"`
		Topic             string     `json:"topic"`
		PageCount         *int       `json:"page_count"`
		Title             string     `json:"title"`
		CustomerName      string     `json:"customer_name"`
		Status            string     `json:"status"`
		PaymentStatus     string     `json:"payment_status"`
		NetAmount         int64      `json:"net_amount"`
		PaidAmount        int64      `json:"paid_amount"`
		RemainingAmount   int64      `json:"remaining_amount"`
		NeedsOwnerPrice   bool       `json:"needs_owner_price"`
		DeadlineAt        *time.Time `json:"deadline_at"`
		JobStatus         string     `json:"job_status"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.BrandID, &it.BrandName, &it.BrandColor, &it.OrderCode, &it.ClientOrderNumber, &it.GroupCode, &it.Topic, &it.PageCount, &it.Title, &it.CustomerName, &it.Status, &it.PaymentStatus, &it.NetAmount, &it.PaidAmount, &it.RemainingAmount, &it.NeedsOwnerPrice, &it.DeadlineAt, &it.JobStatus); err == nil {
			it.ClientOrderLabel = formatClientOrderNumber(it.ClientOrderNumber)
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleListAuditEvents(w http.ResponseWriter, r *http.Request) {
	rows, err := s.pool.Query(r.Context(), `
		SELECT id, actor_role, action, object_type, object_id, metadata, created_at
		FROM audit_events ORDER BY created_at DESC LIMIT 50
	`)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer rows.Close()
	type item struct {
		ID         uuid.UUID       `json:"id"`
		ActorRole  string          `json:"actor_role"`
		Action     string          `json:"action"`
		ObjectType string          `json:"object_type"`
		ObjectID   string          `json:"object_id"`
		Metadata   json.RawMessage `json:"metadata"`
		CreatedAt  time.Time       `json:"created_at"`
	}
	items := make([]item, 0)
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.ID, &it.ActorRole, &it.Action, &it.ObjectType, &it.ObjectID, &it.Metadata, &it.CreatedAt); err == nil {
			items = append(items, it)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// --- Worker Overview (no customer PII on open jobs!) ---

func (s *Server) handleWorkerOverview(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, allowed, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	if p.Role != "owner" && len(allowed) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"skills":           p.Skills,
			"open_jobs":        []any{},
			"my_jobs":          []any{},
			"has_brand_access": false,
		})
		return
	}

	type jobCard struct {
		ID            uuid.UUID  `json:"id"`
		BrandID       uuid.UUID  `json:"brand_id"`
		BrandName     string     `json:"brand_name"`
		BrandColor    string     `json:"brand_color"`
		OrderID       *uuid.UUID `json:"order_id,omitempty"`
		OrderCode     string     `json:"order_code"`
		Category      string     `json:"category"`
		RequiredSkill string     `json:"required_skill"`
		WorkerFee     int64      `json:"worker_fee"`
		Status        string     `json:"status"`
		DeadlineAt    *time.Time `json:"deadline_at"`
		PublicSummary string     `json:"public_summary"`
	}
	openJobs := make([]jobCard, 0)
	myJobs := make([]jobCard, 0)

	skills := p.Skills
	if skills == nil {
		skills = []string{}
	}
	var rows pgx.Rows
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, o.order_code, a.category, a.required_skill, a.worker_fee, a.status, a.deadline_at, a.public_summary
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			WHERE a.status = 'open' AND o.brand_id = $3
			  AND ($1 = 'owner' OR a.required_skill = ANY($2::text[]))
			ORDER BY a.deadline_at ASC NULLS LAST
		`, p.Role, skills, *brandFilter)
	} else if p.Role == "owner" {
		rows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, o.order_code, a.category, a.required_skill, a.worker_fee, a.status, a.deadline_at, a.public_summary
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			WHERE a.status = 'open'
			ORDER BY a.deadline_at ASC NULLS LAST
		`)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, o.order_code, a.category, a.required_skill, a.worker_fee, a.status, a.deadline_at, a.public_summary
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			WHERE a.status = 'open' AND o.brand_id = ANY($3)
			  AND a.required_skill = ANY($2::text[])
			ORDER BY a.deadline_at ASC NULLS LAST
		`, p.Role, skills, allowed)
	}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var j jobCard
			if err := rows.Scan(&j.ID, &j.BrandID, &j.BrandName, &j.BrandColor, &j.OrderCode, &j.Category, &j.RequiredSkill, &j.WorkerFee, &j.Status, &j.DeadlineAt, &j.PublicSummary); err == nil {
				openJobs = append(openJobs, j)
			}
		}
	}

	var myRows pgx.Rows
	if brandFilter != nil {
		myRows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, a.order_id, o.order_code, a.category, a.required_skill, a.worker_fee, a.status, a.deadline_at, a.public_summary
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			WHERE a.worker_id = $1 AND o.brand_id = $2
			ORDER BY a.updated_at DESC
		`, p.UserID, *brandFilter)
	} else if p.Role == "owner" {
		myRows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, a.order_id, o.order_code, a.category, a.required_skill, a.worker_fee, a.status, a.deadline_at, a.public_summary
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			WHERE a.worker_id = $1
			ORDER BY a.updated_at DESC
		`, p.UserID)
	} else {
		myRows, err = s.pool.Query(r.Context(), `
			SELECT a.id, o.brand_id, b.name, b.color_token, a.order_id, o.order_code, a.category, a.required_skill, a.worker_fee, a.status, a.deadline_at, a.public_summary
			FROM assignments a
			JOIN orders o ON o.id = a.order_id
			JOIN brands b ON b.id = o.brand_id
			WHERE a.worker_id = $1 AND o.brand_id = ANY($2)
			ORDER BY a.updated_at DESC
		`, p.UserID, allowed)
	}
	if err == nil {
		defer myRows.Close()
		for myRows.Next() {
			var j jobCard
			var oid uuid.UUID
			if err := myRows.Scan(&j.ID, &j.BrandID, &j.BrandName, &j.BrandColor, &oid, &j.OrderCode, &j.Category, &j.RequiredSkill, &j.WorkerFee, &j.Status, &j.DeadlineAt, &j.PublicSummary); err == nil {
				j.OrderID = &oid
				myJobs = append(myJobs, j)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"skills":           skills,
		"open_jobs":        openJobs,
		"my_jobs":          myJobs,
		"has_brand_access": true,
	})
}

// --- Affiliate Overview & Payout Account ---

func maskAccount(num string) string {
	num = strings.TrimSpace(num)
	if len(num) <= 4 {
		return "••••"
	}
	return strings.Repeat("•", len(num)-4) + num[len(num)-4:]
}

func (s *Server) resolveAffiliateID(ctx context.Context, p *auth.Principal) (uuid.UUID, bool) {
	var affID uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM affiliate_accounts WHERE user_id = $1`, p.UserID).Scan(&affID)
	if err == nil {
		return affID, true
	}
	if p.Role == "owner" {
		err = s.pool.QueryRow(ctx, `SELECT id FROM affiliate_accounts ORDER BY created_at ASC LIMIT 1`).Scan(&affID)
		return affID, err == nil
	}
	return uuid.Nil, false
}

func (s *Server) handleAffiliateOverview(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	brandFilter, allowed, st, msg := s.resolveBrandFilter(r.Context(), r, p)
	if st != 0 {
		writeJSON(w, st, map[string]any{"error": "forbidden", "message": msg})
		return
	}
	if p.Role != "owner" && len(allowed) == 0 {
		writeJSON(w, http.StatusOK, map[string]any{
			"display_code": "", "referral_code": "", "has_brand_access": false,
			"balances": map[string]int64{"pending": 0, "available": 0, "locked": 0, "paid_out": 0},
			"commissions": []any{},
		})
		return
	}
	affID, ok := s.resolveAffiliateID(r.Context(), p)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "affiliate_not_found"})
		return
	}
	var displayCode, refCode string
	_ = s.pool.QueryRow(r.Context(), `
		SELECT a.display_code, COALESCE((SELECT code FROM referral_codes rc WHERE rc.affiliate_id = a.id AND rc.is_active = TRUE AND ($2::uuid IS NULL OR rc.brand_id = $2) LIMIT 1), '')
		FROM affiliate_accounts a WHERE a.id = $1
	`, affID, brandFilter).Scan(&displayCode, &refCode)

	var pending, available, locked, paidOut int64
	if brandFilter != nil {
		_ = s.pool.QueryRow(r.Context(), `
			SELECT
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'pending'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'available'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'locked'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'paid_out'), 0)::bigint
			FROM wallet_entries WHERE affiliate_id = $1 AND brand_id = $2
		`, affID, *brandFilter).Scan(&pending, &available, &locked, &paidOut)
	} else if p.Role == "owner" {
		_ = s.pool.QueryRow(r.Context(), `
			SELECT
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'pending'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'available'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'locked'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'paid_out'), 0)::bigint
			FROM wallet_entries WHERE affiliate_id = $1
		`, affID).Scan(&pending, &available, &locked, &paidOut)
	} else {
		_ = s.pool.QueryRow(r.Context(), `
			SELECT
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'pending'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'available'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'locked'), 0)::bigint,
				COALESCE(SUM(delta_amount) FILTER (WHERE bucket = 'paid_out'), 0)::bigint
			FROM wallet_entries WHERE affiliate_id = $1 AND brand_id = ANY($2)
		`, affID, allowed).Scan(&pending, &available, &locked, &paidOut)
	}

	var minWd int64 = 50000
	var etaDays = 2
	_ = s.pool.QueryRow(r.Context(), `
		SELECT min_withdrawal, payout_eta_days FROM commission_rules WHERE is_active = TRUE ORDER BY version DESC LIMIT 1
	`).Scan(&minWd, &etaDays)

	var bankName, accNum, accHolder string
	hasBank := s.pool.QueryRow(r.Context(), `
		SELECT bank_name, account_number, account_holder FROM payout_accounts WHERE affiliate_id = $1 AND is_default = TRUE LIMIT 1
	`, affID).Scan(&bankName, &accNum, &accHolder) == nil

	type commItem struct {
		BrandName      string    `json:"brand_name"`
		BrandColor     string    `json:"brand_color"`
		OrderCode      string    `json:"order_code"`
		Classification string    `json:"classification"`
		BasisAmount    int64     `json:"basis_amount"`
		ComputedAmount int64     `json:"computed_amount"`
		Status         string    `json:"status"`
		CreatedAt      time.Time `json:"created_at"`
	}
	comms := make([]commItem, 0)
	var rows pgx.Rows
	var err error
	if brandFilter != nil {
		rows, err = s.pool.Query(r.Context(), `
			SELECT b.name, b.color_token, o.order_code, c.order_classification, c.basis_amount, c.computed_amount, c.status, c.created_at
			FROM commissions c JOIN orders o ON o.id = c.order_id JOIN brands b ON b.id = c.brand_id
			WHERE c.affiliate_id = $1 AND c.brand_id = $2
			ORDER BY c.created_at DESC LIMIT 25
		`, affID, *brandFilter)
	} else if p.Role == "owner" {
		rows, err = s.pool.Query(r.Context(), `
			SELECT b.name, b.color_token, o.order_code, c.order_classification, c.basis_amount, c.computed_amount, c.status, c.created_at
			FROM commissions c JOIN orders o ON o.id = c.order_id JOIN brands b ON b.id = c.brand_id
			WHERE c.affiliate_id = $1
			ORDER BY c.created_at DESC LIMIT 25
		`, affID)
	} else {
		rows, err = s.pool.Query(r.Context(), `
			SELECT b.name, b.color_token, o.order_code, c.order_classification, c.basis_amount, c.computed_amount, c.status, c.created_at
			FROM commissions c JOIN orders o ON o.id = c.order_id JOIN brands b ON b.id = c.brand_id
			WHERE c.affiliate_id = $1 AND c.brand_id = ANY($2)
			ORDER BY c.created_at DESC LIMIT 25
		`, affID, allowed)
	}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var it commItem
			if err := rows.Scan(&it.BrandName, &it.BrandColor, &it.OrderCode, &it.Classification, &it.BasisAmount, &it.ComputedAmount, &it.Status, &it.CreatedAt); err == nil {
				comms = append(comms, it)
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"display_code": refOr(displayCode),
		"referral_code": refOr(refCode),
		"has_brand_access": true,
		"balances": map[string]int64{
			"pending":   pending,
			"available": available,
			"locked":    locked,
			"paid_out":  paidOut,
		},
		"min_withdrawal":  minWd,
		"payout_eta_days": etaDays,
		"payout_account": map[string]any{
			"configured":            hasBank,
			"bank_name":             bankName,
			"account_number_masked": maskAccount(accNum),
			"account_holder":        accHolder,
		},
		"commissions": comms,
	})
}

func refOr(s string) string { return s }

func (s *Server) handleGetPayoutAccount(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	affID, ok := s.resolveAffiliateID(r.Context(), p)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "affiliate_not_found"})
		return
	}
	var bankName, accNum, accHolder string
	err := s.pool.QueryRow(r.Context(), `
		SELECT bank_name, account_number, account_holder
		FROM payout_accounts WHERE affiliate_id = $1 AND is_default = TRUE LIMIT 1
	`, affID).Scan(&bankName, &accNum, &accHolder)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"configured": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":            true,
		"bank_name":             bankName,
		"account_number_masked": maskAccount(accNum),
		"account_holder":        accHolder,
	})
}

func (s *Server) handleUpsertPayoutAccount(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	affID, ok := s.resolveAffiliateID(r.Context(), p)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	var req struct {
		BankName      string `json:"bank_name"`
		AccountNumber string `json:"account_number"`
		AccountHolder string `json:"account_holder"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	if strings.TrimSpace(req.BankName) == "" || len(strings.TrimSpace(req.AccountNumber)) < 6 || strings.TrimSpace(req.AccountHolder) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "Bank, nomor rekening, dan nama pemilik wajib diisi"})
		return
	}
	tx, err := s.pool.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	defer tx.Rollback(r.Context())
	_, _ = tx.Exec(r.Context(), `UPDATE payout_accounts SET is_default = FALSE WHERE affiliate_id = $1`, affID)
	_, err = tx.Exec(r.Context(), `
		INSERT INTO payout_accounts (id, affiliate_id, bank_name, account_number, account_holder, is_default)
		VALUES ($1, $2, $3, $4, $5, TRUE)
	`, uuid.New(), affID, strings.TrimSpace(req.BankName), strings.TrimSpace(req.AccountNumber), strings.TrimSpace(req.AccountHolder))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "db_error"})
		return
	}
	if err := tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "commit_error"})
		return
	}
	s.audit(r.Context(), p, "affiliate.payout_account_updated", "affiliate", affID.String(), map[string]any{"bank": req.BankName})
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":            true,
		"bank_name":             strings.TrimSpace(req.BankName),
		"account_number_masked": maskAccount(req.AccountNumber),
		"account_holder":        strings.TrimSpace(req.AccountHolder),
	})
}

// --- Simulator Gateway Toggle (dev only) ---

func (s *Server) handleSimGatewayToggle(w http.ResponseWriter, r *http.Request) {
	if !s.cfg.SimulationMode {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "simulation_disabled"})
		return
	}
	sim, ok := s.gw.(*gateway.SimulatorGateway)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "not_simulator"})
		return
	}
	var req struct {
		Online bool   `json:"online"`
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_json"})
		return
	}
	st := sim.SetOnline(req.Online, req.Reason)
	s.hub.BroadcastToRoles(ws.Event{Type: "gateway.status", Payload: st}, "owner")
	p, _ := auth.PrincipalFromContext(r.Context())
	s.audit(r.Context(), p, "simulator.gateway_toggled", "gateway", st.DeviceID, map[string]any{"connected": st.Connected})
	writeJSON(w, http.StatusOK, st)
}

// --- Role-scoped WebSocket ---

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	p, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: s.cfg.SimulationMode,
	})
	if err != nil {
		slog.Warn("ws accept failed", "err", err)
		return
	}
	s.hub.Register(r.Context(), p.UserID, p.Role, conn)
}
