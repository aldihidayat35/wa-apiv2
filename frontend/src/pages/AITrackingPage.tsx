import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  AlertTriangle,
  BarChart3,
  Bot,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Clock,
  ExternalLink,
  Eye,
  FileText,
  Loader2,
  MessageSquare,
  MinusCircle,
  Pause,
  Play,
  RefreshCw,
  Search,
  Sparkles,
  Terminal,
  Trash2,
  X,
  XCircle,
} from 'lucide-react';
import { useAuth, type AITraceLiveEvent, type AITraceStepEvent } from '../context/AuthContext';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatRupiah } from '../lib/utils';
import { PageHeader } from '../components/mint/PageHeader';
import { PopSelect } from '../components/mint/PopSelect';

interface AITraceSummary {
  active_running: number;
  total_today: number;
  completed_today: number;
  failed_today: number;
  escalated_today: number;
  avg_duration_ms: number;
}

interface AITraceListResponse {
  summary: AITraceSummary;
  items: AITraceLiveEvent[];
  total_items: number;
  limit: number;
  offset: number;
}

const STATUS_CHIPS: Array<{ key: string; label: string }> = [
  { key: 'all', label: 'Semua' },
  { key: 'running', label: 'Berjalan' },
  { key: 'completed', label: 'Sukses' },
  { key: 'failed', label: 'Gagal' },
  { key: 'escalated', label: 'Eskalasi' },
  { key: 'silent', label: 'Senyap' },
  { key: 'cancelled', label: 'Dibatalkan' },
];

const KIND_OPTIONS = [
  { value: 'all', label: 'Semua Jenis Proses' },
  { value: 'chat_reply', label: 'Balas Chat AI' },
  { value: 'stage1_order', label: 'Alur Order (Stage 1)' },
  { value: 'vision_image', label: 'Vision · Gambar' },
  { value: 'vision_payment', label: 'Vision · Bukti Bayar' },
  { value: 'file_extract', label: 'Ekstrak Dokumen/File' },
  { value: 'admin_copilot', label: 'Copilot Admin' },
];

const KIND_META: Record<string, { label: string; badge: string }> = {
  chat_reply: { label: 'Balas Chat', badge: 'bg-mint-soft' },
  stage1_order: { label: 'Order Stage', badge: 'bg-lemon-soft' },
  vision_image: { label: 'Vision Gambar', badge: 'bg-lilac-soft' },
  vision_payment: { label: 'Vision Bayar', badge: 'bg-lemon' },
  file_extract: { label: 'Ekstrak File', badge: 'bg-sky-100' },
  admin_copilot: { label: 'Copilot Admin', badge: 'bg-peach' },
};

const STATUS_META: Record<string, { label: string; badge: string; dot: string }> = {
  running: { label: 'BERJALAN', badge: 'bg-lemon text-ink', dot: 'bg-amber-500 animate-pulse' },
  completed: { label: 'SUKSES', badge: 'bg-mint text-ink', dot: 'bg-[#16A34A]' },
  failed: { label: 'GAGAL', badge: 'bg-danger text-white', dot: 'bg-danger' },
  escalated: { label: 'ESKALASI', badge: 'bg-peach text-ink', dot: 'bg-orange-500' },
  silent: { label: 'SENYAP', badge: 'bg-lilac-soft text-ink', dot: 'bg-purple-600' },
  cancelled: { label: 'BATAL', badge: 'bg-paper-muted text-ink/70', dot: 'bg-ink/40' },
};

const PHASE_LABEL: Record<string, string> = {
  debounce: 'DEBOUNCE',
  attachment: 'FILE',
  vision: 'VISION',
  history: 'HISTORY',
  retrieval: 'RAG/KB',
  stage_engine: 'STAGE',
  thinking: 'THINKING',
  guardrail: 'GUARD',
  qris: 'QRIS',
  delivery: 'KIRIM WA',
  owner_alert: 'OWNER',
  error: 'ERROR',
};

function formatDuration(ms: number): string {
  const safe = Math.max(0, Math.round(ms || 0));
  if (safe < 1000) return `${safe}ms`;
  if (safe < 60000) return `${(safe / 1000).toFixed(1)}s`;
  const mins = Math.floor(safe / 60000);
  const secs = Math.round((safe % 60000) / 1000);
  return `${mins}m ${secs}s`;
}

function formatClockWIB(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleTimeString('id-ID', {
    timeZone: 'Asia/Jakarta',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

function formatDateWIB(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return d.toLocaleDateString('id-ID', {
    timeZone: 'Asia/Jakarta',
    day: '2-digit',
    month: 'short',
  });
}

function KindIcon({ kind }: { kind: string }) {
  switch (kind) {
    case 'vision_image':
    case 'vision_payment':
      return <Eye className="h-3.5 w-3.5 shrink-0" strokeWidth={2.4} />;
    case 'file_extract':
      return <FileText className="h-3.5 w-3.5 shrink-0" strokeWidth={2.4} />;
    case 'admin_copilot':
      return <Bot className="h-3.5 w-3.5 shrink-0" strokeWidth={2.4} />;
    case 'stage1_order':
      return <Sparkles className="h-3.5 w-3.5 shrink-0" strokeWidth={2.4} />;
    default:
      return <MessageSquare className="h-3.5 w-3.5 shrink-0" strokeWidth={2.4} />;
  }
}

function StepStatusIcon({ status }: { status: AITraceStepEvent['status'] }) {
  if (status === 'running') return <Loader2 className="h-4 w-4 shrink-0 animate-spin text-amber-600" strokeWidth={2.5} />;
  if (status === 'done') return <CheckCircle2 className="h-4 w-4 shrink-0 text-[#16A34A]" strokeWidth={2.5} />;
  if (status === 'failed') return <XCircle className="h-4 w-4 shrink-0 text-danger" strokeWidth={2.5} />;
  return <MinusCircle className="h-4 w-4 shrink-0 text-ink/45" strokeWidth={2.3} />;
}

export function AITrackingPage() {
  const { activeBrandId } = useBrand();
  const { wsConnected, subscribeAITrace } = useAuth();
  const { toast } = useToast();

  const [statusFilter, setStatusFilter] = useState('all');
  const [kindFilter, setKindFilter] = useState('all');
  const [searchInput, setSearchInput] = useState('');
  const [search, setSearch] = useState('');
  const [paused, setPaused] = useState(false);

  const [items, setItems] = useState<AITraceLiveEvent[]>([]);
  const [summary, setSummary] = useState<AITraceSummary>({
    active_running: 0,
    total_today: 0,
    completed_today: 0,
    failed_today: 0,
    escalated_today: 0,
    avg_duration_ms: 0,
  });
  const [loading, setLoading] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [nowTick, setNowTick] = useState(() => Date.now());

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const qs = new URLSearchParams();
      if (activeBrandId && activeBrandId !== 'all') qs.set('brand_id', activeBrandId);
      if (statusFilter !== 'all') qs.set('status', statusFilter);
      if (kindFilter !== 'all') qs.set('kind', kindFilter);
      if (search.trim()) qs.set('q', search.trim());
      qs.set('limit', '80');
      const res = await apiFetch<AITraceListResponse>(`/api/v1/ai/traces?${qs.toString()}`);
      setItems(res.items || []);
      if (res.summary) setSummary(res.summary);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat log tracking AI.');
    } finally {
      setLoading(false);
    }
  }, [activeBrandId, statusFilter, kindFilter, search, toast]);

  useEffect(() => {
    void load();
  }, [load]);

  // Live WebSocket subscription for zero-latency CLI-style streaming
  useEffect(() => {
    if (paused) return;
    return subscribeAITrace((evt) => {
      if (activeBrandId && activeBrandId !== 'all' && evt.brand_id && evt.brand_id !== activeBrandId) {
        return;
      }
      if (statusFilter !== 'all' && evt.status !== statusFilter) {
        // Still remove it if it previously matched and transitioned out of filter
        setItems((prev) => prev.filter((it) => it.id !== evt.id));
        return;
      }
      if (kindFilter !== 'all' && evt.kind !== kindFilter) return;
      if (search.trim()) {
        const q = search.trim().toLowerCase();
        const hay = `${evt.title} ${evt.customer_name || ''} ${evt.customer_phone || ''} ${evt.intent || ''} ${evt.error_reason || ''} ${evt.input_preview || ''}`.toLowerCase();
        if (!hay.includes(q)) return;
      }

      setItems((prev) => {
        const idx = prev.findIndex((it) => it.id === evt.id);
        let prevStatus: string | undefined;
        let next: AITraceLiveEvent[];
        if (idx >= 0) {
          prevStatus = prev[idx].status;
          next = [...prev];
          next[idx] = evt;
        } else {
          next = [evt, ...prev].slice(0, 120);
        }
        next.sort((a, b) => {
          if (a.status === 'running' && b.status !== 'running') return -1;
          if (b.status === 'running' && a.status !== 'running') return 1;
          return new Date(b.started_at).getTime() - new Date(a.started_at).getTime();
        });

        if (prevStatus !== evt.status) {
          setSummary((s) => {
            let active = s.active_running;
            let total = s.total_today;
            let done = s.completed_today;
            let failed = s.failed_today;
            let esc = s.escalated_today;
            if (!prevStatus) total += 1;
            if (!prevStatus && evt.status === 'running') active += 1;
            if (prevStatus === 'running' && evt.status !== 'running') active = Math.max(0, active - 1);
            if (prevStatus !== 'completed' && prevStatus !== 'silent' && (evt.status === 'completed' || evt.status === 'silent')) done += 1;
            if (prevStatus !== 'failed' && evt.status === 'failed') failed += 1;
            if (prevStatus !== 'escalated' && evt.status === 'escalated') esc += 1;
            return { ...s, active_running: active, total_today: total, completed_today: done, failed_today: failed, escalated_today: esc };
          });
        }
        return next;
      });

      // Auto-expand running or failed traces immediately so reasoning/errors are instantly visible
      if (evt.status === 'running' || evt.status === 'failed') {
        setExpanded((prev) => (prev[evt.id] !== undefined ? prev : { ...prev, [evt.id]: true }));
      }
    });
  }, [paused, activeBrandId, statusFilter, kindFilter, search, subscribeAITrace]);

  // 250ms live ticking stopwatch while any trace is running
  const hasRunning = useMemo(() => items.some((it) => it.status === 'running'), [items]);
  useEffect(() => {
    if (!hasRunning || paused) return;
    const t = window.setInterval(() => setNowTick(Date.now()), 250);
    return () => window.clearInterval(t);
  }, [hasRunning, paused]);

  const handleClear = async () => {
    setClearing(true);
    try {
      const res = await apiFetch<{ deleted_count: number }>('/api/v1/ai/traces', { method: 'DELETE' });
      toast.success(`Membersihkan ${res.deleted_count} log selesai.`);
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal membersihkan log tracking.');
    } finally {
      setClearing(false);
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5 pb-14">
      {/* Header */}
      <div className="pop-card space-y-3 bg-mint-soft p-4 sm:p-5">
        <PageHeader
          icon={<Terminal className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
          iconTone="paper"
          title="Tracking AI Real-Time"
          subtitle="Pantau langsung proses AI masuk, thinking/reasoning, analisis gambar, hingga pengiriman & alasan gagal."
          backLink={{ to: '/automation', label: 'Kembali ke AI & Otomasi' }}
          actions={
            <>
              <span
                className={cn(
                  'inline-flex items-center gap-1.5 rounded-full border-2 border-ink px-2.5 py-1.5 text-[11px] font-black shadow-pop-sm',
                  paused ? 'bg-lemon-soft text-ink' : wsConnected ? 'bg-mint text-ink' : 'bg-paper text-ink/70'
                )}
              >
                <span className={cn('h-2 w-2 rounded-full border border-ink', paused ? 'bg-amber-500' : wsConnected ? 'bg-[#16A34A] animate-pulse' : 'bg-danger')} />
                {paused ? 'PAUSED' : wsConnected ? 'LIVE' : 'Menyambung…'}
              </span>
              <button
                type="button"
                onClick={() => setPaused((p) => !p)}
                className="pop-btn inline-flex items-center gap-1.5 bg-paper px-3 py-2 text-xs font-black"
              >
                {paused ? <Play className="h-3.5 w-3.5" /> : <Pause className="h-3.5 w-3.5" />}
                {paused ? 'Lanjutkan' : 'Jeda'}
              </button>
              <Link
                to="/ai-usage"
                className="pop-btn inline-flex items-center gap-1.5 bg-lilac px-3 py-2 text-xs font-black"
              >
                <BarChart3 className="h-3.5 w-3.5" />
                Laporan Usage AI
              </Link>
              <button
                type="button"
                disabled={loading}
                onClick={() => void load()}
                className="pop-btn inline-flex items-center gap-1.5 bg-paper px-3 py-2 text-xs font-black"
              >
                <RefreshCw className={cn('h-3.5 w-3.5', loading && 'animate-spin')} />
                Muat Ulang
              </button>
              <button
                type="button"
                disabled={clearing}
                onClick={() => void handleClear()}
                className="pop-btn inline-flex items-center gap-1.5 bg-danger/90 px-3 py-2 text-xs font-black text-white hover:bg-danger"
              >
                <Trash2 className="h-3.5 w-3.5" />
                Bersihkan
              </button>
            </>
          }
        />
      </div>

      {/* 4 KPI Cards */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <button
          type="button"
          onClick={() => setStatusFilter('running')}
          className={cn(
            'pop-card p-3.5 text-left transition-colors sm:p-4',
            statusFilter === 'running' ? 'bg-lemon ring-2 ring-ink' : 'bg-lemon-soft/80 hover:bg-lemon-soft'
          )}
        >
          <div className="flex items-center justify-between text-[11px] font-black uppercase text-ink/65">
            <span>Sedang Berjalan</span>
            {summary.active_running > 0 && <Loader2 className="h-4 w-4 animate-spin text-amber-700" />}
          </div>
          <div className="mt-1 text-2xl font-black text-ink">{summary.active_running}</div>
          <div className="mt-0.5 text-[11px] font-bold text-ink/65">Total hari ini: {summary.total_today}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('completed')}
          className={cn(
            'pop-card p-3.5 text-left transition-colors sm:p-4',
            statusFilter === 'completed' ? 'bg-mint ring-2 ring-ink' : 'bg-mint-soft/75 hover:bg-mint-soft'
          )}
        >
          <div className="text-[11px] font-black uppercase text-ink/65">Sukses Hari Ini</div>
          <div className="mt-1 text-2xl font-black text-ink">{summary.completed_today}</div>
          <div className="mt-0.5 text-[11px] font-bold text-ink/65">Eskalasi: {summary.escalated_today}</div>
        </button>

        <button
          type="button"
          onClick={() => setStatusFilter('failed')}
          className={cn(
            'pop-card p-3.5 text-left transition-colors sm:p-4',
            statusFilter === 'failed' ? 'bg-danger text-white ring-2 ring-ink' : 'bg-paper hover:bg-peach/50'
          )}
        >
          <div className={cn('text-[11px] font-black uppercase', statusFilter === 'failed' ? 'text-white/85' : 'text-ink/65')}>
            Gagal / Error
          </div>
          <div className={cn('mt-1 text-2xl font-black', statusFilter === 'failed' ? 'text-white' : summary.failed_today > 0 ? 'text-danger' : 'text-ink')}>
            {summary.failed_today}
          </div>
          <div className={cn('mt-0.5 text-[11px] font-bold', statusFilter === 'failed' ? 'text-white/85' : 'text-ink/60')}>
            Klik untuk lihat alasan error
          </div>
        </button>

        <div className="pop-card bg-lilac-soft/80 p-3.5 sm:p-4">
          <div className="text-[11px] font-black uppercase text-ink/65">Rata-rata Durasi</div>
          <div className="mt-1 text-2xl font-black text-ink">{formatDuration(summary.avg_duration_ms)}</div>
          <div className="mt-0.5 text-[11px] font-bold text-ink/65">Update real-time via WS</div>
        </div>
      </div>

      {/* Filters */}
      <div className="pop-card space-y-3 bg-paper p-3.5 sm:p-4">
        <div className="no-scrollbar flex flex-wrap items-center gap-1.5">
          {STATUS_CHIPS.map((c) => (
            <button
              key={c.key}
              type="button"
              onClick={() => setStatusFilter(c.key)}
              className={cn(
                'rounded-full border-2 border-ink px-2.5 py-1 text-xs font-black transition-colors',
                statusFilter === c.key ? 'bg-lemon text-ink shadow-pop-sm' : 'bg-paper text-ink/75 hover:bg-lemon-soft'
              )}
            >
              {c.label}
            </button>
          ))}
        </div>
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_220px]">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setSearch(searchInput);
            }}
            className="flex gap-1.5"
          >
            <div className="relative flex-1">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" />
              <input
                type="text"
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                placeholder="Cari klien, judul proses, intent, atau pesan error…"
                className="pop-input w-full py-2 pl-9 pr-8 text-xs font-semibold"
              />
              {searchInput && (
                <button
                  type="button"
                  onClick={() => {
                    setSearchInput('');
                    setSearch('');
                  }}
                  className="absolute right-2.5 top-1/2 -translate-y-1/2 text-ink/50 hover:text-ink"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
            <button type="submit" className="pop-btn bg-mint px-3 py-2 text-xs font-black">
              Cari
            </button>
          </form>
          <PopSelect value={kindFilter} onChange={setKindFilter} options={KIND_OPTIONS} />
        </div>
      </div>

      {/* Live Feed */}
      <div className="space-y-3">
        {loading && items.length === 0 ? (
          <div className="pop-card py-12 text-center text-sm font-black text-ink/60">Memuat stream tracking AI…</div>
        ) : items.length === 0 ? (
          <div className="pop-card border-dashed py-12 text-center">
            <Terminal className="mx-auto mb-2 h-9 w-9 text-ink/35" />
            <div className="text-sm font-black text-ink/75">Belum ada proses AI yang tercatat</div>
            <div className="mt-1 text-xs font-semibold text-ink/55">
              Begitu ada pesan WA masuk, analisis gambar, ekstrak file, atau Copilot Admin, langkah-langkahnya akan muncul di sini secara langsung.
            </div>
          </div>
        ) : (
          items.map((tr) => {
            const st = STATUS_META[tr.status] || STATUS_META.completed;
            const km = KIND_META[tr.kind] || { label: tr.kind, badge: 'bg-paper-muted' };
            const isOpen = expanded[tr.id] ?? (tr.status === 'running' || tr.status === 'failed');
            const liveDur =
              tr.status === 'running'
                ? Math.max(0, nowTick - new Date(tr.started_at).getTime())
                : tr.duration_ms;

            const hasReasoningBlock =
              Boolean(tr.reasoning_text?.trim()) ||
              Boolean(
                tr.analysis &&
                  (tr.analysis.client_goal ||
                    tr.analysis.topic_order_state ||
                    tr.analysis.decision ||
                    tr.analysis.verified_facts?.length ||
                    tr.analysis.assumptions_blocked?.length)
              );

            return (
              <div
                key={tr.id}
                className={cn(
                  'pop-card overflow-hidden transition-all',
                  tr.status === 'running' && 'ring-2 ring-ink',
                  tr.status === 'failed' && 'border-danger'
                )}
              >
                {/* Card Header */}
                <button
                  type="button"
                  onClick={() => setExpanded((prev) => ({ ...prev, [tr.id]: !isOpen }))}
                  className={cn(
                    'flex w-full flex-col gap-2 px-4 py-3 text-left transition-colors sm:flex-row sm:items-center sm:justify-between',
                    tr.status === 'running'
                      ? 'bg-lemon-soft/80'
                      : tr.status === 'failed'
                        ? 'bg-red-50'
                        : 'bg-paper hover:bg-paper-muted/50'
                  )}
                >
                  <div className="min-w-0 flex-1 space-y-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className={cn('inline-flex items-center gap-1 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', st.badge)}>
                        <span className={cn('h-1.5 w-1.5 rounded-full', st.dot)} />
                        {st.label}
                      </span>
                      <span className={cn('inline-flex items-center gap-1 rounded-full border border-ink/60 px-2 py-0.5 text-[10px] font-black', km.badge)}>
                        <KindIcon kind={tr.kind} />
                        {km.label}
                      </span>
                      {tr.brand_name && (
                        <span className="rounded-full border border-ink/40 bg-paper px-2 py-0.5 text-[10px] font-bold text-ink/75">
                          {tr.brand_name}
                        </span>
                      )}
                      {tr.intent && (
                        <span className="rounded border border-ink/30 bg-paper-muted px-1.5 py-0.5 font-mono text-[10px] font-bold text-ink/80">
                          {tr.intent}
                        </span>
                      )}
                    </div>
                    <div className="truncate text-sm font-black text-ink">{tr.title}</div>
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] font-bold text-ink/60">
                      <span>
                        {formatDateWIB(tr.started_at)} {formatClockWIB(tr.started_at)} WIB
                      </span>
                      {tr.customer_name && <span>· {tr.customer_name}</span>}
                      {tr.customer_phone && <span>({tr.customer_phone})</span>}
                      {tr.model_id && <span className="font-mono text-[10px]">· {tr.model_id}</span>}
                    </div>
                  </div>

                  <div className="flex items-center justify-between gap-2 sm:shrink-0 sm:justify-end">
                    <div className="flex items-center gap-2 font-mono text-xs font-black text-ink">
                      <span className="inline-flex items-center gap-1 rounded-[8px] border border-ink/40 bg-paper px-2 py-0.5">
                        <Clock className="h-3 w-3" />
                        {formatDuration(liveDur)}
                      </span>
                      {(tr.tokens_in > 0 || tr.tokens_out > 0) && (
                        <span className="hidden rounded-[8px] border border-ink/30 bg-paper-muted px-2 py-0.5 text-[10px] sm:inline">
                          {tr.tokens_in}→{tr.tokens_out} tok · {formatRupiah(tr.cost_idr)}
                        </span>
                      )}
                    </div>
                    {isOpen ? <ChevronUp className="h-4 w-4 shrink-0" /> : <ChevronDown className="h-4 w-4 shrink-0" />}
                  </div>
                </button>

                {/* Error Banner (always visible when failed) */}
                {tr.status === 'failed' && tr.error_reason && (
                  <div className="flex items-start gap-2 border-t-2 border-danger/30 bg-red-100/90 px-4 py-2 text-xs font-bold text-red-900">
                    <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-danger" />
                    <span className="break-words font-mono">{tr.error_reason}</span>
                  </div>
                )}

                {/* Expanded CLI Detail */}
                {isOpen && (
                  <div className="space-y-3 border-t-2 border-ink bg-paper p-3.5 sm:p-4">
                    {/* Input / Output Preview */}
                    {(tr.input_preview || tr.output_preview) && (
                      <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                        <div className="rounded-[10px] border-2 border-ink/30 bg-paper-muted p-2.5">
                          <div className="mb-1 text-[10px] font-black uppercase text-ink/55">Input / Pesan Masuk</div>
                          <div className="whitespace-pre-wrap break-words text-xs font-semibold text-ink/90">
                            {tr.input_preview || '—'}
                          </div>
                        </div>
                        <div className="rounded-[10px] border-2 border-ink/30 bg-mint-soft/50 p-2.5">
                          <div className="mb-1 text-[10px] font-black uppercase text-ink/55">Output / Hasil AI</div>
                          <div className="whitespace-pre-wrap break-words text-xs font-semibold text-ink/90">
                            {tr.output_preview || (tr.status === 'running' ? 'Sedang menyusun…' : tr.status === 'silent' ? '(Senyap — diteruskan ke Owner WA)' : tr.status === 'escalated' ? '(Dieskalasi ke Owner WA)' : '—')}
                          </div>
                        </div>
                      </div>
                    )}

                    {/* CLI Step Timeline */}
                    <div className="rounded-[12px] border-2 border-ink bg-paper-muted/70 p-3">
                      <div className="mb-2 flex items-center justify-between text-[10px] font-black uppercase tracking-wider text-ink/65">
                        <span>Alur Eksekusi ({tr.steps?.length || 0} langkah)</span>
                        {tr.wa_jid && (
                          <Link
                            to={`/inbox?jid=${encodeURIComponent(tr.wa_jid)}${tr.device_id ? `&device=${encodeURIComponent(tr.device_id)}` : ''}`}
                            className="inline-flex items-center gap-1 rounded-full border border-ink bg-paper px-2 py-0.5 text-[10px] font-black text-ink hover:bg-lemon-soft"
                          >
                            Buka Chat
                            <ExternalLink className="h-2.5 w-2.5" />
                          </Link>
                        )}
                      </div>
                      {tr.steps && tr.steps.length > 0 ? (
                        <div className="space-y-1.5 font-mono text-xs">
                          {tr.steps.map((step) => {
                            const sDur =
                              step.status === 'running'
                                ? Math.max(0, nowTick - new Date(step.started_at).getTime())
                                : step.duration_ms;
                            return (
                              <div
                                key={step.key}
                                className={cn(
                                  'flex items-start gap-2 rounded-[8px] border px-2.5 py-1.5',
                                  step.status === 'failed'
                                    ? 'border-danger/60 bg-red-50 text-red-900'
                                    : step.status === 'running'
                                      ? 'border-ink bg-lemon-soft text-ink'
                                      : 'border-ink/20 bg-paper text-ink/90'
                                )}
                              >
                                <StepStatusIcon status={step.status} />
                                <div className="min-w-0 flex-1">
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    <span className="rounded border border-ink/40 bg-paper-muted px-1 py-0 text-[9px] font-black">
                                      {PHASE_LABEL[step.phase] || step.phase.toUpperCase()}
                                    </span>
                                    <span className="font-sans text-xs font-black">{step.label}</span>
                                  </div>
                                  {step.detail && (
                                    <div className="mt-0.5 whitespace-pre-wrap break-words text-[11px] font-semibold text-ink/75">
                                      {step.detail}
                                    </div>
                                  )}
                                </div>
                                <span className="shrink-0 text-[10px] font-bold text-ink/60">
                                  {formatDuration(sDur)}
                                </span>
                              </div>
                            );
                          })}
                        </div>
                      ) : (
                        <div className="text-xs font-semibold text-ink/55">Belum ada langkah detail tercatat.</div>
                      )}
                    </div>

                    {/* Dark CLI Thinking & Reasoning Console */}
                    {hasReasoningBlock && (
                      <div className="overflow-hidden rounded-[12px] border-2 border-ink bg-[#15181C] text-[#E6EDF3]">
                        <div className="flex items-center justify-between border-b border-white/10 bg-[#1F242B] px-3 py-1.5 font-mono text-[10px] font-bold uppercase tracking-wider text-mint">
                          <span>$ ai --thinking --reasoning</span>
                          <span>{tr.model_id || 'llm'}</span>
                        </div>
                        <div className="space-y-2.5 p-3 font-mono text-[11px] leading-relaxed">
                          {tr.analysis && (
                            <div className="space-y-1">
                              {tr.analysis.client_goal && (
                                <div>
                                  <span className="text-amber-300">tujuan_klien:</span> {tr.analysis.client_goal}
                                </div>
                              )}
                              {tr.analysis.topic_order_state && (
                                <div>
                                  <span className="text-amber-300">status_order:</span> {tr.analysis.topic_order_state}
                                </div>
                              )}
                              {tr.analysis.verified_facts && tr.analysis.verified_facts.length > 0 && (
                                <div>
                                  <span className="text-emerald-300">fakta_terverifikasi:</span>{' '}
                                  {tr.analysis.verified_facts.join(' | ')}
                                </div>
                              )}
                              {tr.analysis.assumptions_blocked && tr.analysis.assumptions_blocked.length > 0 && (
                                <div>
                                  <span className="text-rose-300">asumsi_diblokir:</span>{' '}
                                  {tr.analysis.assumptions_blocked.join(' | ')}
                                </div>
                              )}
                              {tr.analysis.decision && (
                                <div>
                                  <span className="text-sky-300">keputusan:</span> {tr.analysis.decision}
                                </div>
                              )}
                            </div>
                          )}
                          {tr.reasoning_text && (
                            <div className="border-t border-white/10 pt-2 whitespace-pre-wrap break-words text-[#C9D1D9]">
                              {tr.reasoning_text}
                            </div>
                          )}
                        </div>
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}
