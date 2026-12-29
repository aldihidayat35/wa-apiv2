import { useCallback, useEffect, useRef, useState } from 'react';
import {
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Loader2,
  Maximize2,
  Minimize2,
  Pencil,
  Send,
  Sparkles,
  Trash2,
  XCircle,
} from 'lucide-react';
import { apiFetch } from '../../lib/api';
import { cn, formatRupiah, formatTimeID } from '../../lib/utils';
import { useToast } from '../../context/ToastContext';

interface ProposedAction {
  type: 'record_revision' | 'record_order';
  order_id?: string;
  order_code?: string;
  title?: string;
  revision_summary?: string;
  deadline_note?: string;
  attached_filename?: string;
  service_id?: string;
  service_name?: string;
  notes?: string;
  price_total?: number;
  dp_amount?: number;
  payment_status?: 'unpaid' | 'dp_paid' | 'paid_full';
}

interface CopilotMessage {
  id: string;
  brand_id: string;
  conversation_id: string;
  role: 'user' | 'assistant';
  content: string;
  proposed_action?: ProposedAction;
  action_status: 'none' | 'pending' | 'applied' | 'dismissed';
  applied_ref_type?: string;
  applied_ref_id?: string;
  model_id?: string;
  tokens_in?: number;
  tokens_out?: number;
  cost_idr?: number;
  created_at: string;
}

interface AdminCopilotPanelProps {
  sourceMode: 'live' | 'sim';
  deviceId?: string;
  chatJID?: string;
  conversationId?: string;
  services: Array<{ id: string; name: string; base_price: number }>;
  orders: Array<{ id: string; order_code: string; title: string }>;
  onDataMutated: () => void;
}

type DockMode = 'collapsed' | 'normal' | 'expanded';

const QUICK_PROMPTS = [
  {
    label: 'Analisis Revisi',
    prompt: 'Tolong analisis chat ini dan lihat apa saja poin yang direvisi klien.',
  },
  {
    label: 'Analisis Order',
    prompt: 'Tolong analisis detail pesanan/order klien ini lengkap dengan layanan, instruksi, harga, dan deadline.',
  },
  {
    label: 'Ringkas Chat',
    prompt: 'Ringkas inti percakapan dan status terakhir klien ini secara singkat.',
  },
];

export function AdminCopilotPanel({
  sourceMode,
  deviceId,
  chatJID,
  conversationId,
  services,
  orders,
  onDataMutated,
}: AdminCopilotPanelProps) {
  const { toast } = useToast();
  const [dockMode, setDockMode] = useState<DockMode>('normal');
  const [messages, setMessages] = useState<CopilotMessage[]>([]);
  const [loading, setLoading] = useState(false);
  const [asking, setAsking] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [question, setQuestion] = useState('');
  const [actingId, setActingId] = useState<string | null>(null);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [draftAction, setDraftAction] = useState<ProposedAction | null>(null);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  const buildQuery = useCallback(() => {
    const p = new URLSearchParams();
    if (sourceMode === 'sim' && conversationId) {
      p.set('conversation_id', conversationId);
    } else if (sourceMode === 'live' && chatJID) {
      p.set('jid', chatJID);
      if (deviceId) p.set('device_id', deviceId);
    }
    return p.toString();
  }, [sourceMode, conversationId, chatJID, deviceId]);

  const loadMessages = useCallback(async () => {
    const q = buildQuery();
    if (!q) {
      setMessages([]);
      return;
    }
    setLoading(true);
    try {
      const res = await apiFetch<{ conversation_id: string; messages: CopilotMessage[] }>(
        `/api/v1/inbox/admin-copilot/messages?${q}`,
      );
      setMessages(res.messages || []);
    } catch {
      setMessages([]);
    } finally {
      setLoading(false);
    }
  }, [buildQuery]);

  useEffect(() => {
    setEditingId(null);
    setDraftAction(null);
    setQuestion('');
    void loadMessages();
  }, [loadMessages]);

  useEffect(() => {
    if (dockMode === 'collapsed') return;
    const el = scrollRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [messages, asking, dockMode]);

  const handleAsk = async (rawPrompt?: string) => {
    const q = (rawPrompt ?? question).trim();
    if (!q || asking) return;
    if (dockMode === 'collapsed') setDockMode('normal');
    setAsking(true);
    if (rawPrompt === undefined) setQuestion('');
    try {
      const payload: Record<string, string> = { question: q };
      if (sourceMode === 'sim' && conversationId) {
        payload.conversation_id = conversationId;
      } else if (sourceMode === 'live' && chatJID) {
        payload.jid = chatJID;
        if (deviceId) payload.device_id = deviceId;
      }
      const res = await apiFetch<{
        user_message: CopilotMessage;
        assistant_message: CopilotMessage;
        vision_images_read?: number;
      }>('/api/v1/inbox/admin-copilot/ask', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      setMessages((prev) => [...prev, res.user_message, res.assistant_message]);
      if (res.vision_images_read && res.vision_images_read > 0) {
        toast.success(`AI membaca ${res.vision_images_read} gambar terbaru sesuai permintaan Anda.`);
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal meminta analisis AI.');
      if (rawPrompt === undefined) setQuestion(q);
    } finally {
      setAsking(false);
      if (textareaRef.current) {
        textareaRef.current.style.height = 'auto';
      }
    }
  };

  const handleClear = async () => {
    const q = buildQuery();
    if (!q || clearing) return;
    setClearing(true);
    try {
      await apiFetch(`/api/v1/inbox/admin-copilot/messages?${q}`, { method: 'DELETE' });
      setMessages([]);
      setEditingId(null);
      setDraftAction(null);
      toast.success('Riwayat Asisten AI untuk chat ini dibersihkan.');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal membersihkan riwayat.');
    } finally {
      setClearing(false);
    }
  };

  const handleAction = async (
    msgId: string,
    decision: 'apply' | 'dismiss',
    override?: ProposedAction,
  ) => {
    if (actingId) return;
    setActingId(msgId);
    try {
      const res = await apiFetch<{
        status: string;
        ref_type?: string;
        order_code?: string;
        action?: ProposedAction;
      }>(`/api/v1/inbox/admin-copilot/messages/${msgId}/action`, {
        method: 'POST',
        body: JSON.stringify(override ? { decision, override } : { decision }),
      });
      setMessages((prev) =>
        prev.map((m) =>
          m.id === msgId
            ? {
                ...m,
                action_status: res.status === 'applied' ? 'applied' : 'dismissed',
                applied_ref_type: res.ref_type || m.applied_ref_type,
                proposed_action: res.action || m.proposed_action,
              }
            : m,
        ),
      );
      setEditingId(null);
      setDraftAction(null);
      if (decision === 'apply') {
        if (res.ref_type === 'revision') {
          toast.success('Revisi dicatat & langsung aktif (label ungu Revisi) tanpa kirim WA.');
        } else if (res.ref_type === 'order') {
          toast.success(`Order ${res.order_code || ''} berhasil dicatat tanpa kirim WA.`);
        }
        onDataMutated();
      } else {
        toast.success('Saran tidak dicatat.');
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal memproses tindakan.');
    } finally {
      setActingId(null);
    }
  };

  const startEdit = (msg: CopilotMessage) => {
    if (!msg.proposed_action) return;
    setEditingId(msg.id);
    setDraftAction({ ...msg.proposed_action });
  };

  const containerHeightClass =
    dockMode === 'collapsed'
      ? 'h-auto'
      : dockMode === 'expanded'
        ? 'h-[66%] min-h-[320px]'
        : 'h-[44%] min-h-[245px]';

  return (
    <div
      className={cn(
        'flex shrink-0 flex-col border-t-2 border-ink bg-paper-muted/60 transition-all duration-150',
        containerHeightClass,
      )}
    >
      {/* Header Dock */}
      <div className="flex shrink-0 items-center justify-between gap-2 border-b border-ink/20 bg-mint-soft px-3 py-2">
        <button
          type="button"
          onClick={() => setDockMode((m) => (m === 'collapsed' ? 'normal' : 'collapsed'))}
          className="flex min-w-0 items-center gap-1.5 text-left"
          title={dockMode === 'collapsed' ? 'Buka Asisten AI Admin' : 'Perkecil panel'}
        >
          <Sparkles className="h-3.5 w-3.5 shrink-0 text-ink" strokeWidth={2.6} />
          <span className="truncate text-xs font-black text-ink">Asisten AI Admin</span>
          {messages.length > 0 && dockMode === 'collapsed' && (
            <span className="rounded-full border border-ink bg-lemon px-1.5 py-0.5 text-[9px] font-black leading-none">
              {Math.ceil(messages.length / 2)}
            </span>
          )}
        </button>

        <div className="flex shrink-0 items-center gap-1">
          {messages.length > 0 && dockMode !== 'collapsed' && (
            <button
              type="button"
              disabled={clearing}
              onClick={() => void handleClear()}
              title="Bersihkan riwayat Asisten AI chat ini"
              className="rounded-[6px] border border-ink/30 bg-paper p-1 text-ink/70 hover:bg-danger-bg hover:text-danger disabled:opacity-50"
            >
              <Trash2 className="h-3 w-3" strokeWidth={2.4} />
            </button>
          )}
          {dockMode !== 'collapsed' && (
            <button
              type="button"
              onClick={() => setDockMode((m) => (m === 'expanded' ? 'normal' : 'expanded'))}
              title={dockMode === 'expanded' ? 'Ukuran normal' : 'Perbesar panel AI'}
              className="rounded-[6px] border border-ink/30 bg-paper p-1 text-ink/80 hover:bg-lemon"
            >
              {dockMode === 'expanded' ? (
                <Minimize2 className="h-3 w-3" strokeWidth={2.4} />
              ) : (
                <Maximize2 className="h-3 w-3" strokeWidth={2.4} />
              )}
            </button>
          )}
          <button
            type="button"
            onClick={() => setDockMode((m) => (m === 'collapsed' ? 'normal' : 'collapsed'))}
            title={dockMode === 'collapsed' ? 'Buka' : 'Perkecil'}
            className="rounded-[6px] border border-ink/30 bg-paper p-1 text-ink/80 hover:bg-lemon"
          >
            {dockMode === 'collapsed' ? (
              <ChevronUp className="h-3 w-3" strokeWidth={2.6} />
            ) : (
              <ChevronDown className="h-3 w-3" strokeWidth={2.6} />
            )}
          </button>
        </div>
      </div>

      {dockMode !== 'collapsed' && (
        <>
          {/* Quick Prompts */}
          <div
            data-no-swipe="true"
            className="no-scrollbar flex shrink-0 items-center gap-1.5 overflow-x-auto border-b border-ink/15 bg-paper px-3 py-1.5"
          >
            {QUICK_PROMPTS.map((qp) => (
              <button
                key={qp.label}
                type="button"
                disabled={asking}
                onClick={() => void handleAsk(qp.prompt)}
                className="shrink-0 rounded-full border border-ink bg-lemon-soft px-2.5 py-0.5 text-[10px] font-black text-ink transition hover:bg-lemon disabled:opacity-50"
              >
                {qp.label}
              </button>
            ))}
          </div>

          {/* Messages */}
          <div
            ref={scrollRef}
            className="no-scrollbar min-h-0 flex-1 space-y-2.5 overflow-y-auto px-3 py-2.5"
          >
            {loading && messages.length === 0 ? (
              <div className="flex items-center justify-center gap-1.5 py-6 text-[11px] font-bold text-ink/60">
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                Memuat riwayat…
              </div>
            ) : messages.length === 0 ? (
              <div className="rounded-[10px] border border-dashed border-ink/30 bg-paper/70 px-3 py-3 text-[11px] font-semibold leading-relaxed text-ink/70">
                Tanyakan apa saja tentang chat ini — misalnya{' '}
                <span className="font-black text-ink">“Apa saja yang direvisi?”</span>,{' '}
                <span className="font-black text-ink">“Ringkas chat ini”</span>, atau cek gambar/screenshot terbaru dengan menyebut kata <em>gambar</em>/<em>screenshot</em>.
              </div>
            ) : (
              messages.map((msg) => {
                const isUser = msg.role === 'user';
                const act = msg.proposed_action;
                const isEditing = editingId === msg.id && draftAction !== null;
                const isRev = act?.type === 'record_revision';

                return (
                  <div
                    key={msg.id}
                    className={cn('flex flex-col', isUser ? 'items-end' : 'items-start')}
                  >
                    <div
                      className={cn(
                        'max-w-[95%] rounded-[12px] border border-ink px-2.5 py-2 text-[11px] leading-relaxed shadow-[2px_2px_0px_#141414]',
                        isUser
                          ? 'bg-lemon-soft font-bold text-ink'
                          : 'bg-paper font-semibold text-ink',
                      )}
                    >
                      <div className="whitespace-pre-wrap break-words">{msg.content}</div>

                      {/* Proposed Action Card */}
                      {!isUser && act && (
                        <div
                          className={cn(
                            'mt-2 rounded-[10px] border-2 border-ink p-2 text-[11px]',
                            isRev ? 'bg-[#F5F3FF]' : 'bg-mint-soft/70',
                          )}
                        >
                          <div className="mb-1.5 flex items-center justify-between gap-1.5">
                            <span
                              className={cn(
                                'rounded-full border border-ink px-2 py-0.5 text-[9px] font-black uppercase tracking-wide',
                                isRev
                                  ? 'bg-[#DDD6FE] text-[#5B21B6]'
                                  : 'bg-mint text-ink',
                              )}
                            >
                              {isRev ? 'Saran Catat Revisi' : 'Saran Catat Order'}
                            </span>
                            {msg.action_status === 'applied' && (
                              <span className="inline-flex items-center gap-0.5 rounded-full border border-ink bg-success-bg px-1.5 py-0.5 text-[9px] font-black text-success">
                                <CheckCircle2 className="h-2.5 w-2.5" />
                                {isRev ? 'Revisi ACC' : 'Order Tercatat'}
                              </span>
                            )}
                            {msg.action_status === 'dismissed' && (
                              <span className="inline-flex items-center gap-0.5 rounded-full border border-ink/40 bg-paper px-1.5 py-0.5 text-[9px] font-black text-ink/60">
                                <XCircle className="h-2.5 w-2.5" />
                                Tidak Dicatat
                              </span>
                            )}
                          </div>

                          {isEditing && draftAction ? (
                            <div className="space-y-1.5">
                              <label className="block text-[9px] font-black uppercase text-ink/70">
                                Judul
                                <input
                                  value={draftAction.title || ''}
                                  onChange={(e) =>
                                    setDraftAction({ ...draftAction, title: e.target.value })
                                  }
                                  className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-2 text-[11px] font-bold"
                                />
                              </label>

                              {draftAction.type === 'record_revision' ? (
                                <>
                                  {orders.length > 0 && (
                                    <label className="block text-[9px] font-black uppercase text-ink/70">
                                      Kaitkan ke Order (opsional)
                                      <select
                                        value={draftAction.order_id || ''}
                                        onChange={(e) =>
                                          setDraftAction({
                                            ...draftAction,
                                            order_id: e.target.value,
                                          })
                                        }
                                        className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-1.5 text-[11px] font-bold"
                                      >
                                        <option value="">— Order Lama (Tanpa Order) —</option>
                                        {orders.map((o) => (
                                          <option key={o.id} value={o.id}>
                                            {o.order_code} · {o.title}
                                          </option>
                                        ))}
                                      </select>
                                    </label>
                                  )}
                                  <label className="block text-[9px] font-black uppercase text-ink/70">
                                    Poin Revisi (Siap Copy Worker)
                                    <textarea
                                      rows={3}
                                      value={draftAction.revision_summary || ''}
                                      onChange={(e) =>
                                        setDraftAction({
                                          ...draftAction,
                                          revision_summary: e.target.value,
                                        })
                                      }
                                      className="mt-0.5 w-full rounded-[6px] border border-ink bg-paper px-2 py-1 text-[11px] font-semibold"
                                    />
                                  </label>
                                </>
                              ) : (
                                <>
                                  {services.length > 0 && (
                                    <label className="block text-[9px] font-black uppercase text-ink/70">
                                      Layanan Katalog
                                      <select
                                        value={draftAction.service_id || ''}
                                        onChange={(e) => {
                                          const sid = e.target.value;
                                          const found = services.find((s) => s.id === sid);
                                          setDraftAction({
                                            ...draftAction,
                                            service_id: sid,
                                            service_name: found?.name || draftAction.service_name,
                                            price_total:
                                              found && !draftAction.price_total
                                                ? found.base_price
                                                : draftAction.price_total,
                                          });
                                        }}
                                        className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-1.5 text-[11px] font-bold"
                                      >
                                        <option value="">— Custom / Tanpa Katalog —</option>
                                        {services.map((s) => (
                                          <option key={s.id} value={s.id}>
                                            {s.name} ({formatRupiah(s.base_price)})
                                          </option>
                                        ))}
                                      </select>
                                    </label>
                                  )}
                                  <div className="grid grid-cols-2 gap-1.5">
                                    <label className="block text-[9px] font-black uppercase text-ink/70">
                                      Harga (Rp)
                                      <input
                                        type="number"
                                        min={0}
                                        value={draftAction.price_total ?? 0}
                                        onChange={(e) =>
                                          setDraftAction({
                                            ...draftAction,
                                            price_total: Math.max(0, Number(e.target.value) || 0),
                                          })
                                        }
                                        className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-2 text-[11px] font-bold"
                                      />
                                    </label>
                                    <label className="block text-[9px] font-black uppercase text-ink/70">
                                      DP (Rp)
                                      <input
                                        type="number"
                                        min={0}
                                        value={draftAction.dp_amount ?? 0}
                                        onChange={(e) =>
                                          setDraftAction({
                                            ...draftAction,
                                            dp_amount: Math.max(0, Number(e.target.value) || 0),
                                          })
                                        }
                                        className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-2 text-[11px] font-bold"
                                      />
                                    </label>
                                  </div>
                                  <label className="block text-[9px] font-black uppercase text-ink/70">
                                    Status Pembayaran
                                    <select
                                      value={draftAction.payment_status || 'unpaid'}
                                      onChange={(e) =>
                                        setDraftAction({
                                          ...draftAction,
                                          payment_status: e.target.value as
                                            | 'unpaid'
                                            | 'dp_paid'
                                            | 'paid_full',
                                        })
                                      }
                                      className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-1.5 text-[11px] font-bold"
                                    >
                                      <option value="unpaid">Belum Bayar</option>
                                      <option value="dp_paid">DP Sudah Masuk</option>
                                      <option value="paid_full">Sudah Lunas</option>
                                    </select>
                                  </label>
                                  <label className="block text-[9px] font-black uppercase text-ink/70">
                                    Catatan Tugas (Formal)
                                    <textarea
                                      rows={3}
                                      value={draftAction.notes || ''}
                                      onChange={(e) =>
                                        setDraftAction({ ...draftAction, notes: e.target.value })
                                      }
                                      className="mt-0.5 w-full rounded-[6px] border border-ink bg-paper px-2 py-1 text-[11px] font-semibold"
                                    />
                                  </label>
                                </>
                              )}

                              <label className="block text-[9px] font-black uppercase text-ink/70">
                                Deadline (opsional)
                                <input
                                  value={draftAction.deadline_note || ''}
                                  onChange={(e) =>
                                    setDraftAction({
                                      ...draftAction,
                                      deadline_note: e.target.value,
                                    })
                                  }
                                  className="mt-0.5 h-7 w-full rounded-[6px] border border-ink bg-paper px-2 text-[11px] font-bold"
                                />
                              </label>

                              <div className="flex flex-wrap gap-1.5 pt-1">
                                <button
                                  type="button"
                                  disabled={actingId === msg.id}
                                  onClick={() =>
                                    void handleAction(msg.id, 'apply', draftAction)
                                  }
                                  className={cn(
                                    'pop-btn px-2.5 py-1 text-[10px] font-black disabled:opacity-60',
                                    isRev ? 'bg-[#DDD6FE] text-[#4C1D95]' : 'bg-mint text-ink',
                                  )}
                                >
                                  {actingId === msg.id ? 'Menyimpan…' : 'Simpan & Catat'}
                                </button>
                                <button
                                  type="button"
                                  onClick={() => {
                                    setEditingId(null);
                                    setDraftAction(null);
                                  }}
                                  className="rounded-[8px] border border-ink bg-paper px-2 py-1 text-[10px] font-bold hover:bg-paper-muted"
                                >
                                  Batal Edit
                                </button>
                              </div>
                            </div>
                          ) : (
                            <div className="space-y-1">
                              <div className="font-black text-ink">
                                {act.title || (isRev ? 'Revisi Pesanan' : 'Pesanan Baru')}
                              </div>
                              {isRev ? (
                                <div className="whitespace-pre-wrap text-[10.5px] font-semibold text-ink/85">
                                  {act.revision_summary}
                                </div>
                              ) : (
                                <>
                                  {act.service_name && (
                                    <div className="text-[10px] font-bold text-ink/75">
                                      Layanan: {act.service_name}
                                    </div>
                                  )}
                                  <div className="flex flex-wrap gap-x-2.5 gap-y-0.5 text-[10px] font-black text-ink">
                                    <span>Total: {formatRupiah(act.price_total || 0)}</span>
                                    {(act.dp_amount || 0) > 0 && (
                                      <span>DP: {formatRupiah(act.dp_amount || 0)}</span>
                                    )}
                                    <span>
                                      {act.payment_status === 'paid_full'
                                        ? 'Lunas'
                                        : act.payment_status === 'dp_paid'
                                          ? 'DP Masuk'
                                          : 'Belum Bayar'}
                                    </span>
                                  </div>
                                  {act.notes && (
                                    <div className="whitespace-pre-wrap text-[10.5px] font-semibold text-ink/85">
                                      {act.notes}
                                    </div>
                                  )}
                                </>
                              )}
                              {act.deadline_note && (
                                <div className="text-[10px] font-bold text-ink/70">
                                  Deadline: {act.deadline_note}
                                </div>
                              )}
                              {msg.action_status === 'pending' && (
                                <div className="flex flex-wrap items-center gap-1.5 pt-1.5">
                                  <button
                                    type="button"
                                    disabled={actingId === msg.id}
                                    onClick={() => void handleAction(msg.id, 'apply')}
                                    className={cn(
                                      'pop-btn px-2.5 py-1 text-[10px] font-black disabled:opacity-60',
                                      isRev
                                        ? 'bg-[#DDD6FE] text-[#4C1D95]'
                                        : 'bg-mint text-ink',
                                    )}
                                  >
                                    {actingId === msg.id
                                      ? 'Mencatat…'
                                      : isRev
                                        ? 'Catat Revisi'
                                        : 'Catat Order'}
                                  </button>
                                  <button
                                    type="button"
                                    disabled={actingId === msg.id}
                                    onClick={() => startEdit(msg)}
                                    className="inline-flex items-center gap-1 rounded-[8px] border border-ink bg-paper px-2 py-1 text-[10px] font-bold text-ink hover:bg-lemon-soft disabled:opacity-50"
                                  >
                                    <Pencil className="h-2.5 w-2.5" strokeWidth={2.5} />
                                    Edit
                                  </button>
                                  <button
                                    type="button"
                                    disabled={actingId === msg.id}
                                    onClick={() => void handleAction(msg.id, 'dismiss')}
                                    className="rounded-[8px] border border-ink/40 bg-paper px-2 py-1 text-[10px] font-bold text-ink/75 hover:bg-danger-bg hover:text-danger disabled:opacity-50"
                                  >
                                    Tidak Catat
                                  </button>
                                </div>
                              )}
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                    <div className="mt-0.5 px-1 text-[9px] font-semibold text-ink/50">
                      {formatTimeID(msg.created_at)}
                      {!isUser && (msg.tokens_in || 0) + (msg.tokens_out || 0) > 0 && (
                        <span>
                          {' '}
                          · {((msg.tokens_in || 0) + (msg.tokens_out || 0)).toLocaleString('id-ID')} tok
                        </span>
                      )}
                    </div>
                  </div>
                );
              })
            )}

            {asking && (
              <div className="flex items-center gap-1.5 rounded-[10px] border border-ink/30 bg-paper px-2.5 py-2 text-[11px] font-bold text-ink/70">
                <Loader2 className="h-3.5 w-3.5 animate-spin text-ink" />
                Menganalisis chat &amp; lampiran…
              </div>
            )}
          </div>

          {/* Composer */}
          <div className="flex shrink-0 items-end gap-1.5 border-t border-ink/20 bg-paper p-2 pb-[calc(0.5rem+env(safe-area-inset-bottom))]">
            <textarea
              ref={textareaRef}
              rows={1}
              value={question}
              disabled={asking}
              placeholder="Tanya AI soal chat ini…"
              onChange={(e) => {
                setQuestion(e.target.value);
                e.target.style.height = 'auto';
                e.target.style.height = `${Math.min(e.target.scrollHeight, 84)}px`;
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey) {
                  e.preventDefault();
                  void handleAsk();
                }
              }}
              className="pop-focus max-h-[84px] min-h-[34px] flex-1 resize-none rounded-[10px] border-2 border-ink bg-paper px-2.5 py-1.5 text-xs font-semibold leading-snug"
            />
            <button
              type="button"
              disabled={!question.trim() || asking}
              onClick={() => void handleAsk()}
              aria-label="Kirim pertanyaan ke Asisten AI"
              className="pop-btn inline-flex h-[34px] w-[34px] shrink-0 items-center justify-center bg-mint text-ink disabled:opacity-50"
            >
              {asking ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" strokeWidth={2.5} />
              ) : (
                <Send className="h-3.5 w-3.5" strokeWidth={2.5} />
              )}
            </button>
          </div>
        </>
      )}
    </div>
  );
}
