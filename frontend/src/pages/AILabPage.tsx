import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  CheckCircle2,
  Eye,
  FileText,
  GraduationCap,
  Radio,
  RefreshCw,
  RotateCcw,
  ShieldAlert,
  Sparkles,
  UserCheck,
  Wand2,
  Workflow,
  X,
} from 'lucide-react';
import { AILabZoneMeta, AIZoneFlowchart, SimImageGateReport } from '../components/mint/AIZoneFlowchart';
import { SimChatComposer, SimDraftFile } from '../components/mint/SimChatComposer';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch } from '../lib/api';
import { cn } from '../lib/utils';

interface AIAgentItem {
  id: string;
  brand_id: string;
  name: string;
  is_active: boolean;
}

interface SimAttachmentSummary {
  filename: string;
  mime_type: string;
  size_bytes: number;
  is_image: boolean;
  detected_kind: string;
  status: string;
  inferred_role: string;
  role_reason: string;
  image_gate_action?: string;
  excerpt_preview?: string;
  thumbnail_data_url?: string;
}

interface AILabTurn {
  id: string;
  role: 'user' | 'assistant' | 'owner_sim' | 'system';
  content: string;
  user_prompt?: string;
  zone_before?: string;
  zone_after?: string;
  zone_reason?: string;
  attachments?: SimAttachmentSummary[];
  qris_image_url?: string;
  qris_amount?: number;
  qris_invoice_code?: string;
  form_image_url?: string;
  template_code?: string;
  image_gate?: SimImageGateReport | null;
  owner_preview?: string;
  meta?: {
    intent: string;
    model_id: string;
    latency_ms: number;
    tokens_in: number;
    tokens_out: number;
    cost_idr: number;
    matched_skills?: Array<{ id: string; name: string }>;
    matched_knowledge?: Array<{ id: string; title: string }>;
    matched_memories?: Array<{ id: string; key: string }>;
  };
  timestamp: string;
}

interface AILabPendingOwnerAction {
  type: 'reply_price' | 'acc_payment' | 'reply_escalation';
  title: string;
  preview_message: string;
  order_code?: string;
  expected_amount?: number;
  reason?: string;
}

interface AILabState {
  order_code: string;
  service_code?: string;
  service_name?: string;
  is_fixed_price: boolean;
  form_data?: Record<string, string>;
  missing_fields?: string[];
  summary_text?: string;
  net_amount: number;
  dp_amount: number;
  min_dp_amount: number;
  dp_percent: number;
  payment_status: string;
  last_invoice_code?: string;
  last_qris_amount?: number;
  last_image_gate?: SimImageGateReport | null;
  visited_zones: string[];
  pending_owner_action?: AILabPendingOwnerAction | null;
  turns: AILabTurn[];
}

interface LiveConversationSummary {
  conversation_id: string;
  customer_name: string;
  customer_phone: string;
  wa_jid: string;
  ai_mode: string;
  last_preview: string;
  order_code: string;
  order_title: string;
  current_zone: string;
  zone_reason: string;
}

interface LiveTrace {
  conversation_id: string;
  customer_name: string;
  customer_phone: string;
  wa_jid: string;
  ai_mode: string;
  current_zone: string;
  visited_zones: string[];
  zone_reason: string;
  active_order?: {
    order_code: string;
    title: string;
    agent_stage: string;
    status: string;
    net_amount: number;
    dp_amount: number;
    summary_text: string;
    missing_fields?: string[];
    form_data?: Record<string, unknown>;
  } | null;
  recent_attachments: Array<{
    filename: string;
    media_type: string;
    status: string;
    inferred_role: string;
    role_reason: string;
    received_at: string;
  }>;
  recent_messages: Array<{
    id: string;
    direction: string;
    origin: string;
    content_type: string;
    body: string;
    sent_at: string;
  }>;
  recent_ai_runs: Array<{
    id: string;
    model_id: string;
    intent: string;
    status: string;
    created_at: string;
  }>;
}

function formatIDR(val: number): string {
  return `Rp${Number(val || 0).toLocaleString('id-ID')}`;
}

export function AILabPage() {
  const { activeBrandId, activeBrand } = useBrand();
  const { toast } = useToast();

  const [sourceMode, setSourceMode] = useState<'simulator' | 'live'>('simulator');
  const [zones, setZones] = useState<AILabZoneMeta[]>([]);
  const [agents, setAgents] = useState<AIAgentItem[]>([]);
  const [selectedAgentId, setSelectedAgentId] = useState('');

  // Simulator state
  const [sessionId, setSessionId] = useState('');
  const [simMode, setSimMode] = useState<'sandbox_full' | 'llm_only'>('sandbox_full');
  const [currentZone, setCurrentZone] = useState('SAPAAN_AWAL');
  const [selectedZone, setSelectedZone] = useState('SAPAAN_AWAL');
  const [labState, setLabState] = useState<AILabState | null>(null);
  const [composerText, setComposerText] = useState('');
  const [composerFiles, setComposerFiles] = useState<SimDraftFile[]>([]);
  const [sending, setSending] = useState(false);
  const [ownerInput, setOwnerInput] = useState('');
  const [ownerBusy, setOwnerBusy] = useState(false);
  const [loadingSession, setLoadingSession] = useState(false);

  // Correction modal
  const [corrOpen, setCorrOpen] = useState(false);
  const [corrUser, setCorrUser] = useState('');
  const [corrReply, setCorrReply] = useState('');
  const [corrNotes, setCorrNotes] = useState('Koreksi dari AI Lab');
  const [corrSaving, setCorrSaving] = useState(false);

  // Live WA Read-Only tracker state
  const [liveConvs, setLiveConvs] = useState<LiveConversationSummary[]>([]);
  const [selectedLiveConvId, setSelectedLiveConvId] = useState('');
  const [liveTrace, setLiveTrace] = useState<LiveTrace | null>(null);
  const [loadingLive, setLoadingLive] = useState(false);

  const chatEndRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    void (async () => {
      try {
        const z = await apiFetch<{ zones: AILabZoneMeta[] }>('/api/v1/ai/lab/zones');
        setZones(z.zones || []);
      } catch (err) {
        toast.error(err instanceof Error ? err.message : 'Gagal memuat daftar zona AI.');
      }
    })();
  }, [toast]);

  const loadAgents = useCallback(async () => {
    try {
      const qs = activeBrandId && activeBrandId !== 'all' ? `?brand_id=${encodeURIComponent(activeBrandId)}` : '';
      const res = await apiFetch<{ agents?: AIAgentItem[]; items?: AIAgentItem[] }>(`/api/v1/ai/agents${qs}`);
      const list = res.agents || res.items || [];
      setAgents(list);
      if (list.length > 0 && !list.some((a) => a.id === selectedAgentId)) {
        const active = list.find((a) => a.is_active) || list[0];
        setSelectedAgentId(active.id);
      }
    } catch {
      setAgents([]);
    }
  }, [activeBrandId, selectedAgentId]);

  useEffect(() => {
    void loadAgents();
  }, [loadAgents]);

  const createNewSession = useCallback(async (agentId: string, mode: 'sandbox_full' | 'llm_only') => {
    if (!agentId) return;
    setLoadingSession(true);
    try {
      const res = await apiFetch<{ id: string; current_zone: string; state: AILabState }>('/api/v1/ai/lab/sessions', {
        method: 'POST',
        body: JSON.stringify({ agent_id: agentId, mode, customer_name: 'Klien Latihan' }),
      });
      setSessionId(res.id);
      setCurrentZone(res.current_zone || 'SAPAAN_AWAL');
      setSelectedZone(res.current_zone || 'SAPAAN_AWAL');
      setLabState(res.state);
      setOwnerInput('');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal membuat sesi AI Lab.');
    } finally {
      setLoadingSession(false);
    }
  }, [toast]);

  useEffect(() => {
    if (sourceMode === 'simulator' && selectedAgentId) {
      void createNewSession(selectedAgentId, simMode);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedAgentId, sourceMode]);

  useEffect(() => {
    chatEndRef.current?.scrollIntoView({ behavior: 'smooth' });
  }, [labState?.turns?.length]);

  const handleResetSession = async () => {
    if (!sessionId) {
      if (selectedAgentId) await createNewSession(selectedAgentId, simMode);
      return;
    }
    try {
      const res = await apiFetch<{ current_zone: string; state: AILabState }>(`/api/v1/ai/lab/sessions/${sessionId}/reset`, {
        method: 'POST',
      });
      setCurrentZone(res.current_zone);
      setSelectedZone(res.current_zone);
      setLabState(res.state);
      setOwnerInput('');
      composerFiles.forEach((f) => f.previewUrl && URL.revokeObjectURL(f.previewUrl));
      setComposerFiles([]);
      setComposerText('');
      toast.success('Sesi AI Lab direset ke Sapaan Awal.');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal mereset sesi.');
    }
  };

  const handleSendMessage = async () => {
    if (!sessionId || sending || (!composerText.trim() && composerFiles.length === 0)) return;
    setSending(true);
    try {
      const fd = new FormData();
      fd.append('message_text', composerText);
      fd.append('mode', simMode);
      for (const f of composerFiles) {
        fd.append('files', f.file);
      }
      const resp = await fetch(`/api/v1/ai/lab/sessions/${sessionId}/message`, {
        method: 'POST',
        credentials: 'include',
        body: fd,
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok || !data.ok) {
        throw new Error(data.message || data.error || 'Gagal memproses pesan simulasi.');
      }
      setCurrentZone(data.current_zone);
      setSelectedZone(data.current_zone);
      setLabState(data.state);
      setComposerText('');
      composerFiles.forEach((f) => f.previewUrl && URL.revokeObjectURL(f.previewUrl));
      setComposerFiles([]);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal mengirim pesan simulasi.');
    } finally {
      setSending(false);
    }
  };

  const handleOwnerAction = async (action: 'reply_price' | 'acc_payment' | 'reply_escalation' | 'mark_done', text?: string) => {
    if (!sessionId || ownerBusy) return;
    setOwnerBusy(true);
    try {
      const res = await apiFetch<{ current_zone: string; state: AILabState }>(`/api/v1/ai/lab/sessions/${sessionId}/owner-action`, {
        method: 'POST',
        body: JSON.stringify({ action, text: text ?? ownerInput }),
      });
      setCurrentZone(res.current_zone);
      setSelectedZone(res.current_zone);
      setLabState(res.state);
      setOwnerInput('');
      toast.success('Aksi Owner disimulasikan.');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menjalankan aksi Owner.');
    } finally {
      setOwnerBusy(false);
    }
  };

  const handleSaveCorrection = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedAgentId || !corrUser.trim() || !corrReply.trim()) return;
    setCorrSaving(true);
    try {
      await apiFetch(`/api/v1/ai/agents/${selectedAgentId}/examples`, {
        method: 'POST',
        body: JSON.stringify({
          user_message: corrUser.trim(),
          ideal_reply: corrReply.trim(),
          notes: corrNotes.trim() || 'Koreksi dari AI Lab',
          source: 'simulator',
        }),
      });
      setCorrOpen(false);
      toast.success('Koreksi tersimpan ke Hasil Pelatihan AI!');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menyimpan koreksi.');
    } finally {
      setCorrSaving(false);
    }
  };

  const loadLiveConvs = useCallback(async () => {
    setLoadingLive(true);
    try {
      const qs = activeBrandId && activeBrandId !== 'all' ? `?brand_id=${encodeURIComponent(activeBrandId)}` : '';
      const res = await apiFetch<{ conversations: LiveConversationSummary[] }>(`/api/v1/ai/lab/live-conversations${qs}`);
      const list = res.conversations || [];
      setLiveConvs(list);
      if (list.length > 0 && !list.some((c) => c.conversation_id === selectedLiveConvId)) {
        setSelectedLiveConvId(list[0].conversation_id);
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal memuat daftar chat WA.');
    } finally {
      setLoadingLive(false);
    }
  }, [activeBrandId, selectedLiveConvId, toast]);

  const loadLiveTrace = useCallback(async (convId: string) => {
    if (!convId) return;
    setLoadingLive(true);
    try {
      const res = await apiFetch<LiveTrace>(`/api/v1/ai/lab/live-conversations/${convId}/trace`);
      setLiveTrace(res);
      setSelectedZone(res.current_zone);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal memuat jejak zona chat WA.');
    } finally {
      setLoadingLive(false);
    }
  }, [toast]);

  useEffect(() => {
    if (sourceMode === 'live') {
      void loadLiveConvs();
    }
  }, [sourceMode, loadLiveConvs]);

  useEffect(() => {
    if (sourceMode === 'live' && selectedLiveConvId) {
      void loadLiveTrace(selectedLiveConvId);
    }
  }, [sourceMode, selectedLiveConvId, loadLiveTrace]);

  const displayZone = sourceMode === 'live' ? (liveTrace?.current_zone || 'SAPAAN_AWAL') : currentZone;
  const displayVisited = sourceMode === 'live' ? (liveTrace?.visited_zones || ['SAPAAN_AWAL']) : (labState?.visited_zones || ['SAPAAN_AWAL']);
  const lastTurnReason = useMemo(() => {
    if (sourceMode === 'live') return liveTrace?.zone_reason || '';
    const turns = labState?.turns || [];
    for (let i = turns.length - 1; i >= 0; i--) {
      if (turns[i].zone_reason) return turns[i].zone_reason || '';
    }
    return '';
  }, [sourceMode, liveTrace, labState]);

  const applyPreset = (text: string) => {
    setComposerText(text);
  };

  return (
    <div className="space-y-4">
      {/* Header Bar */}
      <div className="pop-card flex flex-wrap items-center justify-between gap-3 bg-mint p-4">
        <div>
          <div className="flex flex-wrap items-center gap-2">
            <Workflow className="h-5 w-5" strokeWidth={2.6} />
            <h1 className="text-lg font-black">AI Lab &amp; Visual Zone Tracker</h1>
            {activeBrand?.name && (
              <span className="rounded-full border-2 border-ink bg-lemon px-2.5 py-0.5 text-[10px] font-black">
                {activeBrand.name}
              </span>
            )}
          </div>
          <p className="mt-0.5 text-xs font-bold text-ink/80">
            Pantau posisi zona AI secara visual (Flow Chart), uji pesan list + multi-file/gambar + Smart Image Gate dalam sandbox aman (0 WA nyata terkirim).
          </p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <div className="inline-flex overflow-hidden rounded-[10px] border-2 border-ink bg-paper">
            <button
              type="button"
              onClick={() => setSourceMode('simulator')}
              className={cn('px-3 py-1.5 text-xs font-black transition-colors', sourceMode === 'simulator' ? 'bg-lemon text-ink' : 'hover:bg-paper-muted')}
            >
              <Wand2 className="mr-1 inline h-3.5 w-3.5" /> Simulator Latihan
            </button>
            <button
              type="button"
              onClick={() => setSourceMode('live')}
              className={cn('border-l-2 border-ink px-3 py-1.5 text-xs font-black transition-colors', sourceMode === 'live' ? 'bg-lilac-soft text-ink' : 'hover:bg-paper-muted')}
            >
              <Radio className="mr-1 inline h-3.5 w-3.5" /> Pantau Chat WA Nyata
            </button>
          </div>
          <Link to="/ai-training" className="pop-btn inline-flex items-center gap-1 bg-paper px-3 py-1.5 text-xs">
            <GraduationCap className="h-3.5 w-3.5" /> Pelatihan AI
          </Link>
        </div>
      </div>

      {/* Controls Strip */}
      {sourceMode === 'simulator' ? (
        <div className="pop-card flex flex-wrap items-center justify-between gap-3 p-3">
          <div className="flex flex-wrap items-center gap-2.5">
            <label className="flex items-center gap-1.5 text-[11px] font-black">
              Agent:
              <select
                value={selectedAgentId}
                onChange={(e) => setSelectedAgentId(e.target.value)}
                className="pop-focus h-8 rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold"
              >
                {agents.map((a) => (
                  <option key={a.id} value={a.id}>{a.name}</option>
                ))}
              </select>
            </label>

            <div className="inline-flex overflow-hidden rounded-[8px] border-2 border-ink bg-paper text-[11px] font-black">
              <button
                type="button"
                onClick={() => setSimMode('sandbox_full')}
                className={cn('px-2.5 py-1', simMode === 'sandbox_full' ? 'bg-mint' : 'hover:bg-paper-muted')}
              >
                Sandbox Alur Penuh
              </button>
              <button
                type="button"
                onClick={() => setSimMode('llm_only')}
                className={cn('border-l-2 border-ink px-2.5 py-1', simMode === 'llm_only' ? 'bg-lemon' : 'hover:bg-paper-muted')}
              >
                Chat Bebas (LLM Only)
              </button>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-1.5">
            <button type="button" onClick={() => applyPreset('Halo kak, saya mau order makalah dong')} className="rounded-full border border-ink bg-paper-muted px-2.5 py-1 text-[10px] font-bold hover:bg-lemon-soft">
              Preset: Order Makalah
            </button>
            <button type="button" onClick={() => applyPreset('Kak mau order video editing dong')} className="rounded-full border border-ink bg-paper-muted px-2.5 py-1 text-[10px] font-bold hover:bg-lemon-soft">
              Preset: Harga Fleksibel
            </button>
            <button type="button" onClick={() => applyPreset('Saya mau DP setengahnya saja langsung 40k')} className="rounded-full border border-ink bg-paper-muted px-2.5 py-1 text-[10px] font-bold hover:bg-lemon-soft">
              Preset: DP Naik 40k
            </button>
            <button type="button" onClick={() => applyPreset('Saya mau bayar lunas aja langsung kak')} className="rounded-full border border-ink bg-paper-muted px-2.5 py-1 text-[10px] font-bold hover:bg-lemon-soft">
              Preset: Lunas Awal
            </button>
            <button type="button" onClick={handleResetSession} disabled={loadingSession} className="pop-btn inline-flex items-center gap-1 bg-paper px-2.5 py-1 text-[11px]">
              <RotateCcw className="h-3 w-3" /> Reset Sesi
            </button>
          </div>
        </div>
      ) : (
        <div className="pop-card flex flex-wrap items-center justify-between gap-2 p-3">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-[11px] font-black uppercase text-ink/70">Pilih Chat Pelanggan (Read-Only):</span>
            <select
              value={selectedLiveConvId}
              onChange={(e) => setSelectedLiveConvId(e.target.value)}
              className="pop-focus h-8 min-w-[260px] rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
            >
              {liveConvs.map((c) => (
                <option key={c.conversation_id} value={c.conversation_id}>
                  {c.customer_name || c.customer_phone} {c.order_code ? `· ${c.order_code}` : ''} — [{c.current_zone}]
                </option>
              ))}
            </select>
          </div>
          <button
            type="button"
            onClick={() => {
              void loadLiveConvs();
              if (selectedLiveConvId) void loadLiveTrace(selectedLiveConvId);
            }}
            disabled={loadingLive}
            className="pop-btn inline-flex items-center gap-1 bg-mint px-3 py-1 text-xs"
          >
            <RefreshCw className={cn('h-3.5 w-3.5', loadingLive && 'animate-spin')} /> Refresh Data Live
          </button>
        </div>
      )}

      {/* Interactive Flowchart Card */}
      <div className="pop-card p-4">
        <AIZoneFlowchart
          zones={zones}
          currentZone={displayZone}
          visitedZones={displayVisited}
          selectedZone={selectedZone}
          onSelectZone={setSelectedZone}
          lastImageGate={sourceMode === 'simulator' ? labState?.last_image_gate : null}
          zoneReason={lastTurnReason}
        />
      </div>

      {/* Main Split Workspace */}
      {sourceMode === 'simulator' ? (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
          {/* Chat Area */}
          <div className="pop-card flex flex-col p-4 lg:col-span-8">
            <div className="mb-2 flex items-center justify-between border-b-2 border-ink/15 pb-2">
              <div className="text-sm font-black">
                Ruang Uji Coba — {labState?.order_code || 'Menyiapkan…'}
              </div>
              <span className="rounded-full border border-ink bg-paper-muted px-2 py-0.5 text-[10px] font-black">
                {simMode === 'sandbox_full' ? 'Isolasi Penuh (0 WA Nyata)' : 'Mode Chat Bebas'}
              </span>
            </div>

            <div className="mb-3 h-[380px] space-y-3 overflow-y-auto rounded-[12px] border-2 border-ink bg-paper-muted p-3">
              {(!labState || labState.turns.length === 0) ? (
                <div className="flex h-full flex-col items-center justify-center gap-2 text-center text-xs font-bold text-ink/55">
                  <Sparkles className="h-6 w-6" />
                  <div>Mulai percakapan di bawah atau klik salah satu Preset untuk melihat bola zona bergerak!</div>
                </div>
              ) : (
                labState.turns.map((t) => (
                  <div
                    key={t.id}
                    className={cn(
                      'flex flex-col',
                      t.role === 'user' ? 'items-end' : t.role === 'owner_sim' ? 'items-center' : 'items-start'
                    )}
                  >
                    {t.role === 'owner_sim' ? (
                      <div className="rounded-full border-2 border-ink bg-lilac-soft px-3 py-1 text-[10px] font-black">
                        <UserCheck className="mr-1 inline h-3 w-3" /> {t.content}
                      </div>
                    ) : (
                      <div
                        className={cn(
                          'max-w-[88%] rounded-[12px] border-2 border-ink px-3 py-2 text-xs font-semibold shadow-pop-sm',
                          t.role === 'user' ? 'bg-lemon' : 'bg-mint-soft'
                        )}
                      >
                        {t.attachments && t.attachments.length > 0 && (
                          <div className="mb-2 flex flex-wrap gap-1.5">
                            {t.attachments.map((att, i) => (
                              <div key={i} className="flex items-center gap-1.5 rounded-lg border border-ink bg-paper px-2 py-1 text-[10px] font-bold">
                                {att.thumbnail_data_url ? (
                                  <img src={att.thumbnail_data_url} alt={att.filename} className="h-7 w-7 rounded border border-ink object-cover" />
                                ) : (
                                  <FileText className="h-3.5 w-3.5" />
                                )}
                                <div className="max-w-[140px]">
                                  <div className="truncate">{att.filename}</div>
                                  <div className="text-[8px] font-black uppercase text-ink/60">{att.inferred_role}</div>
                                </div>
                              </div>
                            ))}
                          </div>
                        )}
                        {t.form_image_url && (
                          <div className="mb-2 overflow-hidden rounded-[10px] border-2 border-ink bg-paper p-1.5 text-center">
                            <img src={t.form_image_url} alt={`Template ${t.template_code || 'Form Order'}`} className="mx-auto max-h-56 w-full rounded object-cover" />
                            {t.template_code && (
                              <div className="mt-1 inline-block rounded border border-ink bg-lemon px-1.5 py-0.5 text-[9px] font-black uppercase">
                                Template: {t.template_code}
                              </div>
                            )}
                          </div>
                        )}
                        {t.content && <div className="whitespace-pre-wrap">{t.content}</div>}

                        {t.qris_image_url && (
                          <div className="mt-2 overflow-hidden rounded-[10px] border-2 border-ink bg-paper p-2 text-center">
                            <img src={t.qris_image_url} alt="Preview QRIS Sandbox" className="mx-auto max-h-60 rounded border border-ink/20" />
                            <div className="mt-1 text-[10px] font-black">
                              QRIS Preview Sandbox · {t.qris_invoice_code} · {formatIDR(t.qris_amount || 0)}
                            </div>
                          </div>
                        )}
                      </div>
                    )}

                    {/* Assistant Trace Metadata */}
                    {t.role === 'assistant' && (
                      <div className="mt-1 max-w-[92%] space-y-1 rounded-[8px] border border-ink/25 bg-paper px-2.5 py-1.5 text-[10px] font-bold">
                        <div className="flex flex-wrap items-center gap-1.5">
                          {t.zone_after && (
                            <span className="rounded border border-ink bg-mint px-1.5 py-0.5 text-[9px] font-black">
                              {t.zone_before && t.zone_before !== t.zone_after ? `${t.zone_before} → ${t.zone_after}` : t.zone_after}
                            </span>
                          )}
                          {t.image_gate && t.image_gate.action !== 'none' && (
                            <span className={cn('rounded border border-ink px-1.5 py-0.5 text-[9px] font-black', t.image_gate.tokens_saved ? 'bg-lemon' : 'bg-lilac-soft')}>
                              <Eye className="mr-0.5 inline h-2.5 w-2.5" /> {t.image_gate.summary}
                            </span>
                          )}
                          {t.meta && (
                            <span className="text-ink/60">
                              {t.meta.intent} · {t.meta.model_id} · {t.meta.latency_ms}ms · {(t.meta.tokens_in || 0) + (t.meta.tokens_out || 0)} tok
                            </span>
                          )}
                        </div>
                        {t.meta && (
                          <div className="flex flex-wrap gap-1">
                            {(t.meta.matched_skills || []).map((sk) => (
                              <span key={sk.id} className="rounded bg-mint/60 px-1.5 py-0.5 text-[9px] font-black">Skill: {sk.name}</span>
                            ))}
                            {(t.meta.matched_knowledge || []).map((kb) => (
                              <span key={kb.id} className="rounded bg-lilac-soft px-1.5 py-0.5 text-[9px] font-black">KB: {kb.title}</span>
                            ))}
                          </div>
                        )}
                        <button
                          type="button"
                          onClick={() => {
                            setCorrUser(t.user_prompt || '');
                            setCorrReply(t.content);
                            setCorrNotes(`Koreksi zona ${t.zone_after || ''} dari AI Lab`);
                            setCorrOpen(true);
                          }}
                          className="inline-flex items-center gap-1 rounded border border-ink bg-lemon px-2 py-0.5 text-[9px] font-black hover:bg-lemon-soft"
                        >
                          <CheckCircle2 className="h-2.5 w-2.5" /> Koreksi → Simpan ke Hasil Pelatihan
                        </button>
                      </div>
                    )}
                  </div>
                ))
              )}
              <div ref={chatEndRef} />
            </div>

            <SimChatComposer
              value={composerText}
              onChange={setComposerText}
              files={composerFiles}
              onFilesChange={setComposerFiles}
              onSubmit={() => void handleSendMessage()}
              sending={sending}
              disabled={!sessionId || loadingSession}
            />
          </div>

          {/* Right Panel: Owner Action Simulator + Session State */}
          <div className="space-y-4 lg:col-span-4">
            {/* Pending Owner Action Card */}
            {labState?.pending_owner_action && (
              <div className="pop-card border-ink bg-lilac-soft p-4">
                <div className="flex items-center gap-1.5 text-sm font-black">
                  <ShieldAlert className="h-4 w-4" /> {labState.pending_owner_action.title}
                </div>
                <pre className="mt-2 max-h-56 overflow-y-auto whitespace-pre-wrap rounded-[10px] border-2 border-ink bg-paper p-2.5 text-[10px] font-semibold">
                  {labState.pending_owner_action.preview_message}
                </pre>

                {labState.pending_owner_action.type === 'acc_payment' ? (
                  <button
                    type="button"
                    disabled={ownerBusy}
                    onClick={() => void handleOwnerAction('acc_payment', 'ACC')}
                    className="pop-btn mt-2.5 w-full bg-mint py-2 text-xs"
                  >
                    {ownerBusy ? 'Memproses…' : '✅ Simulasi Owner Reply ACC'}
                  </button>
                ) : labState.pending_owner_action.type === 'reply_price' ? (
                  <div className="mt-2.5 space-y-2">
                    <input
                      value={ownerInput}
                      onChange={(e) => setOwnerInput(e.target.value)}
                      placeholder="Contoh: 150k dp 50k  |  150k lunas  |  200k"
                      className="pop-focus h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
                    />
                    <div className="flex gap-1.5">
                      <button type="button" onClick={() => void handleOwnerAction('reply_price', '150k dp 50k')} disabled={ownerBusy} className="pop-btn flex-1 bg-lemon py-1.5 text-[10px]">
                        150k dp 50k
                      </button>
                      <button type="button" onClick={() => void handleOwnerAction('reply_price', ownerInput)} disabled={ownerBusy || !ownerInput.trim()} className="pop-btn flex-1 bg-mint py-1.5 text-[10px]">
                        Kirim Harga
                      </button>
                    </div>
                  </div>
                ) : (
                  <div className="mt-2.5 space-y-2">
                    <textarea
                      value={ownerInput}
                      onChange={(e) => setOwnerInput(e.target.value)}
                      rows={2}
                      placeholder="Tulis balasan arahan Owner…"
                      className="pop-focus w-full rounded-[8px] border-2 border-ink bg-paper p-2 text-xs font-bold"
                    />
                    <button
                      type="button"
                      disabled={ownerBusy || !ownerInput.trim()}
                      onClick={() => void handleOwnerAction('reply_escalation', ownerInput)}
                      className="pop-btn w-full bg-mint py-1.5 text-xs"
                    >
                      Kirim Arahan Owner
                    </button>
                  </div>
                )}
              </div>
            )}

            {/* Quick action when in DIPROSES */}
            {currentZone === 'DIPROSES' && (
              <div className="pop-card bg-lemon-soft p-4">
                <div className="text-xs font-black">Simulasi Progres Pesanan</div>
                <p className="mt-0.5 text-[10px] font-semibold text-ink/75">
                  Lanjutkan ke zona <strong>Selesai / Pelunasan &amp; Revisi</strong> untuk menguji penagihan sisa &amp; revisi.
                </p>
                <button
                  type="button"
                  disabled={ownerBusy}
                  onClick={() => void handleOwnerAction('mark_done')}
                  className="pop-btn mt-2 w-full bg-mint py-1.5 text-xs"
                >
                  🎉 Tandai Tugas Selesai (Kirim Preview)
                </button>
              </div>
            )}

            {/* Live Sandbox State Summary */}
            <div className="pop-card p-4">
              <h3 className="text-sm font-black">Data State Sesi Sandbox</h3>
              <div className="mt-2 space-y-1.5 text-xs">
                <div className="flex justify-between gap-2"><span className="font-bold text-ink/60">Layanan:</span><span className="text-right font-black">{labState?.service_name || '-'}</span></div>
                <div className="flex justify-between gap-2"><span className="font-bold text-ink/60">Tipe Harga:</span><span className="font-black">{labState?.service_name ? (labState.is_fixed_price ? 'Harga Pas' : 'Fleksibel (Tanya Owner)') : '-'}</span></div>
                <div className="flex justify-between gap-2"><span className="font-bold text-ink/60">Total Harga:</span><span className="font-black">{labState?.net_amount ? formatIDR(labState.net_amount) : '-'}</span></div>
                <div className="flex justify-between gap-2"><span className="font-bold text-ink/60">DP / Lunas Awal:</span><span className="font-black">{labState?.dp_amount ? `${formatIDR(labState.dp_amount)} (${labState.dp_percent}%)` : '-'}</span></div>
                <div className="flex justify-between gap-2"><span className="font-bold text-ink/60">Status Bayar:</span><span className="rounded border border-ink bg-paper-muted px-1.5 text-[10px] font-black uppercase">{labState?.payment_status || 'unpaid'}</span></div>
              </div>

              {labState?.form_data && Object.keys(labState.form_data).length > 0 && (
                <div className="mt-3 border-t-2 border-ink/10 pt-2">
                  <div className="text-[10px] font-black uppercase text-ink/55">Data Form Terisi</div>
                  <div className="mt-1 space-y-1 text-[11px]">
                    {Object.entries(labState.form_data).map(([k, v]) => (
                      <div key={k} className="rounded bg-paper-muted px-2 py-1">
                        <span className="font-black">{k}:</span> <span className="font-semibold">{v}</span>
                      </div>
                    ))}
                  </div>
                </div>
              )}

              {labState?.missing_fields && labState.missing_fields.length > 0 && (
                <div className="mt-3 border-t-2 border-ink/10 pt-2">
                  <div className="text-[10px] font-black uppercase text-danger">Field Wajib Kurang</div>
                  <div className="mt-1 flex flex-wrap gap-1">
                    {labState.missing_fields.map((m) => (
                      <span key={m} className="rounded border border-ink bg-danger-bg px-1.5 py-0.5 text-[10px] font-black text-danger">{m}</span>
                    ))}
                  </div>
                </div>
              )}
            </div>
          </div>
        </div>
      ) : (
        /* Live WA Read-Only Mode */
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
          <div className="pop-card p-4 lg:col-span-8">
            <h3 className="mb-2 border-b-2 border-ink/15 pb-2 text-sm font-black">
              Riwayat Chat WA Nyata (Read-Only) — {liveTrace?.customer_name || '-'}
            </h3>
            <div className="h-[380px] space-y-2 overflow-y-auto rounded-[12px] border-2 border-ink bg-paper-muted p-3">
              {(liveTrace?.recent_messages || []).map((m) => (
                <div key={m.id} className={cn('flex flex-col', m.direction === 'inbound' ? 'items-start' : 'items-end')}>
                  <div className={cn('max-w-[85%] rounded-[12px] border-2 border-ink px-3 py-2 text-xs font-semibold', m.direction === 'inbound' ? 'bg-paper' : 'bg-mint-soft')}>
                    <div className="whitespace-pre-wrap">{m.body || `[${m.content_type}]`}</div>
                    <div className="mt-1 text-[9px] font-black uppercase text-ink/50">{m.direction} · {m.origin || m.content_type}</div>
                  </div>
                </div>
              ))}
              {(!liveTrace || liveTrace.recent_messages.length === 0) && (
                <div className="py-16 text-center text-xs font-bold text-ink/50">Pilih percakapan untuk memantau zona &amp; riwayat.</div>
              )}
            </div>
          </div>
          <div className="space-y-4 lg:col-span-4">
            <div className="pop-card p-4">
              <h3 className="text-sm font-black">Order Aktif &amp; Status Zona</h3>
              {liveTrace?.active_order ? (
                <div className="mt-2 space-y-1.5 text-xs">
                  <div><span className="font-bold text-ink/60">Kode:</span> <span className="font-black">{liveTrace.active_order.order_code}</span></div>
                  <div><span className="font-bold text-ink/60">Judul:</span> <span className="font-black">{liveTrace.active_order.title}</span></div>
                  <div><span className="font-bold text-ink/60">Stage DB:</span> <span className="rounded bg-lemon px-1.5 py-0.5 text-[10px] font-black">{liveTrace.active_order.agent_stage || liveTrace.active_order.status}</span></div>
                  <div><span className="font-bold text-ink/60">Total / DP:</span> <span className="font-black">{formatIDR(liveTrace.active_order.net_amount)} / {formatIDR(liveTrace.active_order.dp_amount)}</span></div>
                </div>
              ) : (
                <div className="mt-2 text-xs font-bold text-ink/55">Belum ada pesanan aktif di percakapan ini.</div>
              )}
            </div>

            <div className="pop-card p-4">
              <h3 className="text-sm font-black">Lampiran &amp; Smart Image Gate</h3>
              <div className="mt-2 space-y-1.5 text-[11px]">
                {(liveTrace?.recent_attachments || []).map((a, idx) => (
                  <div key={idx} className="rounded-[8px] border border-ink/25 bg-paper-muted px-2.5 py-1.5">
                    <div className="truncate font-black">{a.filename || a.media_type}</div>
                    <div className="text-[10px] font-bold text-ink/70">{a.inferred_role || a.status} {a.role_reason ? `· ${a.role_reason}` : ''}</div>
                  </div>
                ))}
                {(!liveTrace || liveTrace.recent_attachments.length === 0) && (
                  <div className="text-xs font-bold text-ink/55">Tidak ada lampiran terbaru.</div>
                )}
              </div>
            </div>
          </div>
        </div>
      )}

      {/* Save Correction Modal */}
      {corrOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/40 p-4">
          <div className="pop-card w-full max-w-lg bg-paper p-5">
            <div className="mb-3 flex items-center justify-between">
              <h3 className="text-sm font-black">Koreksi → Simpan ke Hasil Pelatihan</h3>
              <button type="button" onClick={() => setCorrOpen(false)} className="rounded-full border border-ink p-1 hover:bg-paper-muted">
                <X className="h-4 w-4" />
              </button>
            </div>
            <form onSubmit={handleSaveCorrection} className="space-y-3 text-xs">
              <label className="block font-black">
                Pesan Pelanggan
                <textarea value={corrUser} onChange={(e) => setCorrUser(e.target.value)} rows={3} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink p-2 font-semibold" />
              </label>
              <label className="block font-black">
                Jawaban Ideal
                <textarea value={corrReply} onChange={(e) => setCorrReply(e.target.value)} rows={4} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink p-2 font-semibold" />
              </label>
              <label className="block font-black">
                Catatan
                <input value={corrNotes} onChange={(e) => setCorrNotes(e.target.value)} className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink px-2.5 font-semibold" />
              </label>
              <div className="flex justify-end gap-2">
                <button type="button" onClick={() => setCorrOpen(false)} className="pop-btn bg-paper px-3 py-1.5 text-xs">Batal</button>
                <button type="submit" disabled={corrSaving} className="pop-btn bg-mint px-4 py-1.5 text-xs">{corrSaving ? 'Menyimpan…' : 'Simpan Q&A'}</button>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
