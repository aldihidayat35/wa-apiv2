import { Fragment, useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  Activity,
  BarChart3,
  Coins,
  Download,
  Eye,
  RefreshCw,
  Search,
  Terminal,
  Zap,
} from 'lucide-react';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatRupiah } from '../lib/utils';
import { PopSelect } from '../components/mint/PopSelect';
import { PageHeader } from '../components/mint/PageHeader';

interface UsageSummary {
  total_calls: number;
  llm_calls: number;
  vision_calls: number;
  failed_calls: number;
  saved_fastpath_calls: number;
  total_tokens_in: number;
  total_tokens_out: number;
  total_tokens: number;
  total_cost_idr: number;
  avg_tokens_per_call: number;
  avg_cost_idr: number;
}

interface PurposeBreakdown {
  purpose: string;
  label: string;
  description: string;
  calls: number;
  tokens_in: number;
  tokens_out: number;
  total_tokens: number;
  cost_idr: number;
  share_pct: number;
}

interface ModelBreakdown {
  model_id: string;
  calls: number;
  tokens_in: number;
  tokens_out: number;
  total_tokens: number;
  cost_idr: number;
}

interface DayBreakdown {
  date: string;
  calls: number;
  vision_calls: number;
  tokens_in: number;
  tokens_out: number;
  total_tokens: number;
  cost_idr: number;
}

interface UsageItem {
  id: string;
  created_at: string;
  brand_id: string;
  brand_name: string;
  customer_name: string;
  customer_phone: string;
  wa_jid: string;
  model_id: string;
  usage_purpose: string;
  purpose_label: string;
  usage_detail: string;
  intent: string;
  tokens_in: number;
  tokens_out: number;
  total_tokens: number;
  cost_idr: number;
  latency_ms: number;
  status: string;
  error_message: string;
  draft_preview: string;
}

interface UsageResponse {
  range: string;
  from: string;
  to: string;
  summary: UsageSummary;
  by_purpose: PurposeBreakdown[];
  by_model: ModelBreakdown[];
  by_day: DayBreakdown[];
  items: UsageItem[];
  total_items: number;
  limit: number;
  offset: number;
}

const RANGE_OPTIONS: Array<{ key: 'today' | '7d' | '30d' | 'all'; label: string }> = [
  { key: 'today', label: 'Hari Ini' },
  { key: '7d', label: '7 Hari' },
  { key: '30d', label: '30 Hari' },
  { key: 'all', label: 'Semua' },
];

const PURPOSE_BADGE_CLASS: Record<string, string> = {
  vision_payment_proof: 'bg-lemon',
  vision_general_image: 'bg-lemon-soft',
  chat_auto_reply: 'bg-mint',
  chat_copilot_draft: 'bg-mint-soft',
  stage1_reply: 'bg-lilac',
  order_summary: 'bg-sky-200',
  escalation_reply: 'bg-peach',
  ai_lab_simulator: 'bg-paper-muted',
  manual_draft: 'bg-mint-soft',
  connection_test: 'bg-paper-muted',
  fastpath_0token: 'bg-success-bg text-success',
};

function formatNum(n: number) {
  return new Intl.NumberFormat('id-ID').format(n || 0);
}

function formatDateTimeWIB(iso: string) {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('id-ID', {
    timeZone: 'Asia/Jakarta',
    day: '2-digit',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function formatShortDay(ymd: string) {
  const parts = ymd.split('-');
  if (parts.length !== 3) return ymd;
  return `${parts[2]}/${parts[1]}`;
}

export function AIUsagePage() {
  const { activeBrandId } = useBrand();
  const { toast } = useToast();

  const [range, setRange] = useState<'today' | '7d' | '30d' | 'all'>('7d');
  const [purposeFilter, setPurposeFilter] = useState('');
  const [modelFilter, setModelFilter] = useState('');
  const [search, setSearch] = useState('');
  const [searchInput, setSearchInput] = useState('');
  const [includeZero, setIncludeZero] = useState(false);
  const [offset, setOffset] = useState(0);
  const limit = 30;

  const [data, setData] = useState<UsageResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [expandedId, setExpandedId] = useState('');

  const buildQueryString = useCallback(
    (forExport = false) => {
      const qs = new URLSearchParams();
      qs.set('range', range);
      if (activeBrandId && activeBrandId !== 'all') qs.set('brand_id', activeBrandId);
      if (purposeFilter) qs.set('purpose', purposeFilter);
      if (modelFilter) qs.set('model', modelFilter);
      if (search.trim()) qs.set('q', search.trim());
      if (includeZero) qs.set('include_zero', 'true');
      if (!forExport) {
        qs.set('limit', String(limit));
        qs.set('offset', String(offset));
      }
      return qs.toString();
    },
    [range, activeBrandId, purposeFilter, modelFilter, search, includeZero, offset]
  );

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<UsageResponse>(`/api/v1/ai/usage?${buildQueryString(false)}`);
      setData(res);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat laporan usage AI.');
    } finally {
      setLoading(false);
    }
  }, [buildQueryString, toast]);

  useEffect(() => {
    void load();
  }, [load]);

  const maxDayTokens = useMemo(() => {
    if (!data?.by_day?.length) return 1;
    return Math.max(1, ...data.by_day.map((d) => d.total_tokens || 0));
  }, [data]);

  const purposeSelectOptions = useMemo(() => {
    const opts = [{ value: '', label: 'Semua Kegunaan' }];
    (data?.by_purpose || []).forEach((p) => {
      opts.push({ value: p.purpose, label: `${p.label} (${p.calls})` });
    });
    if (purposeFilter && !opts.some((o) => o.value === purposeFilter)) {
      opts.push({ value: purposeFilter, label: purposeFilter });
    }
    return opts;
  }, [data, purposeFilter]);

  const modelSelectOptions = useMemo(() => {
    const opts = [{ value: '', label: 'Semua Model' }];
    (data?.by_model || []).forEach((m) => {
      opts.push({ value: m.model_id, label: `${m.model_id} (${m.calls})` });
    });
    if (modelFilter && !opts.some((o) => o.value === modelFilter)) {
      opts.push({ value: modelFilter, label: modelFilter });
    }
    return opts;
  }, [data, modelFilter]);

  const exportUrl = `/api/v1/ai/usage/export?${buildQueryString(true)}`;
  const summary = data?.summary;

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      {/* Header */}
      <div className="pop-card space-y-3 bg-lilac-soft p-4 sm:p-5">
        <PageHeader
          icon={<BarChart3 className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
          iconTone="paper"
          title="Laporan Usage & Biaya AI"
          subtitle="Pantau pemakaian token, biaya, dan rincian panggilan AI."
          backLink={{ to: '/automation', label: 'Kembali ke AI & Otomasi' }}
          actions={
            <Link
              to="/ai-tracking"
              className="pop-btn inline-flex items-center gap-1.5 bg-mint px-3 py-2 text-xs font-black"
            >
              <Terminal className="h-4 w-4" strokeWidth={2.4} />
              Tracking AI Live
            </Link>
          }
        />
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex w-full rounded-[10px] border-2 border-ink bg-paper p-0.5 sm:w-auto">
            {RANGE_OPTIONS.map((opt) => (
              <button
                key={opt.key}
                type="button"
                onClick={() => {
                  setOffset(0);
                  setRange(opt.key);
                }}
                className={cn(
                  'flex-1 rounded-[7px] px-2.5 py-1.5 text-center text-xs font-black transition-colors sm:flex-none sm:px-3',
                  range === opt.key ? 'bg-lemon text-ink shadow-pop-sm' : 'text-ink/70 hover:bg-lemon-soft'
                )}
              >
                {opt.label}
              </button>
            ))}
          </div>
          <div className="flex w-full flex-wrap gap-2 sm:w-auto">
            <button
              type="button"
              disabled={loading}
              onClick={() => void load()}
              className="pop-btn inline-flex h-9 flex-auto items-center justify-center gap-1.5 bg-paper px-3 text-xs disabled:opacity-60 sm:flex-none"
            >
              <RefreshCw className={cn('h-3.5 w-3.5', loading && 'animate-spin')} /> Muat Ulang
            </button>
            <a
              href={exportUrl}
              className="pop-btn inline-flex h-9 flex-auto items-center justify-center gap-1.5 bg-mint px-3 text-xs sm:flex-none"
            >
              <Download className="h-3.5 w-3.5" /> Export CSV
            </a>
          </div>
        </div>
      </div>

      {/* 4 KPI Summary Cards */}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <div className="pop-card bg-paper p-4">
          <div className="flex items-center justify-between">
            <span className="text-[11px] font-black uppercase text-ink/65">Total Token</span>
            <Activity className="h-4 w-4 text-ink/70" />
          </div>
          <div className="mt-1.5 text-2xl font-black">{formatNum(summary?.total_tokens || 0)}</div>
          <div className="mt-1 text-[11px] font-bold text-ink/70">
            In: {formatNum(summary?.total_tokens_in || 0)} · Out: {formatNum(summary?.total_tokens_out || 0)}
          </div>
        </div>

        <div className="pop-card bg-lemon-soft p-4">
          <div className="flex items-center justify-between">
            <span className="text-[11px] font-black uppercase text-ink/65">Estimasi Biaya</span>
            <Coins className="h-4 w-4 text-ink/70" />
          </div>
          <div className="mt-1.5 text-2xl font-black">{formatRupiah(summary?.total_cost_idr || 0)}</div>
          <div className="mt-1 text-[11px] font-bold text-ink/70">
            Rata-rata {formatRupiah(summary?.avg_cost_idr || 0)} / panggilan
          </div>
        </div>

        <div className="pop-card bg-lilac-soft p-4">
          <div className="flex items-center justify-between">
            <span className="text-[11px] font-black uppercase text-ink/65">Panggilan AI & Vision</span>
            <Eye className="h-4 w-4 text-ink/70" />
          </div>
          <div className="mt-1.5 text-2xl font-black">
            {formatNum((summary?.llm_calls || 0) + (summary?.vision_calls || 0))}
          </div>
          <div className="mt-1 text-[11px] font-bold text-ink/70">
            Chat: {formatNum(summary?.llm_calls || 0)} · Vision: {formatNum(summary?.vision_calls || 0)}
            {(summary?.failed_calls || 0) > 0 ? ` · Gagal: ${summary?.failed_calls}` : ''}
          </div>
        </div>

        <div className="pop-card bg-mint-soft p-4">
          <div className="flex items-center justify-between">
            <span className="text-[11px] font-black uppercase text-ink/65">Hemat Fast-Path</span>
            <Zap className="h-4 w-4 text-ink/70" />
          </div>
          <div className="mt-1.5 text-2xl font-black">{formatNum(summary?.saved_fastpath_calls || 0)}</div>
          <div className="mt-1 text-[11px] font-bold text-ink/70">
            Balasan instan tanpa memotong token
          </div>
        </div>
      </div>

      {/* 2-Column Analytics */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Left: Purpose Breakdown */}
        <section className="pop-card p-4 lg:col-span-7">
          <div className="flex items-center justify-between gap-2">
            <div>
              <h2 className="text-base font-black">Digunakan Untuk Apa</h2>
              <p className="text-[11px] font-bold text-ink/65">Klik salah satu kegunaan untuk memfilter tabel detail di bawah.</p>
            </div>
            {purposeFilter && (
              <button
                type="button"
                onClick={() => {
                  setOffset(0);
                  setPurposeFilter('');
                }}
                className="rounded-full border border-ink bg-lemon px-2.5 py-0.5 text-[10px] font-black"
              >
                Reset Filter
              </button>
            )}
          </div>

          <div className="mt-3 space-y-2.5">
            {!data?.by_purpose?.length ? (
              <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-6 text-center text-xs font-bold text-ink/60">
                Belum ada data pemakaian AI pada rentang waktu ini.
              </div>
            ) : (
              data.by_purpose.map((p) => {
                const active = purposeFilter === p.purpose;
                return (
                  <button
                    key={p.purpose}
                    type="button"
                    onClick={() => {
                      setOffset(0);
                      setPurposeFilter(active ? '' : p.purpose);
                    }}
                    className={cn(
                      'w-full rounded-[12px] border-2 border-ink p-3 text-left transition-all',
                      active ? 'bg-lemon-soft shadow-pop-sm' : 'bg-paper hover:bg-paper-muted'
                    )}
                  >
                    <div className="flex flex-wrap items-start justify-between gap-2">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', PURPOSE_BADGE_CLASS[p.purpose] || 'bg-paper-muted')}>
                            {p.label}
                          </span>
                          <span className="text-[11px] font-black text-ink/70">{formatNum(p.calls)}x panggilan</span>
                        </div>
                        <p className="mt-1 text-[11px] font-semibold text-ink/65">{p.description}</p>
                      </div>
                      <div className="text-right">
                        <div className="text-sm font-black">{formatRupiah(p.cost_idr)}</div>
                        <div className="text-[10px] font-bold text-ink/65">
                          {formatNum(p.total_tokens)} tok ({p.share_pct.toFixed(1)}%)
                        </div>
                      </div>
                    </div>
                    <div className="mt-2 h-2 w-full overflow-hidden rounded-full border border-ink bg-paper-muted">
                      <div
                        className="h-full bg-mint transition-all"
                        style={{ width: `${Math.min(100, Math.max(p.total_tokens > 0 ? 2 : 0, p.share_pct))}%` }}
                      />
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </section>

        {/* Right: Daily Trend & Model Breakdown */}
        <div className="space-y-4 lg:col-span-5">
          <section className="pop-card p-4">
            <h2 className="text-base font-black">Tren Harian Token</h2>
            <p className="text-[11px] font-bold text-ink/65">Akumulasi pemakaian token per hari (WIB).</p>
            {!data?.by_day?.length ? (
              <div className="mt-3 rounded-[10px] border-2 border-dashed border-ink/30 p-5 text-center text-xs font-bold text-ink/60">
                Belum ada grafik harian.
              </div>
            ) : (
              <div className="mt-4 flex h-36 items-end gap-1.5 overflow-x-auto pb-1">
                {data.by_day.map((d) => {
                  const pct = Math.max(6, Math.round((d.total_tokens / maxDayTokens) * 100));
                  return (
                    <div
                      key={d.date}
                      title={`${d.date}: ${formatNum(d.total_tokens)} tok · ${formatRupiah(d.cost_idr)} · ${d.calls} panggilan (Vision: ${d.vision_calls})`}
                      className="flex min-w-[28px] flex-1 flex-col items-center gap-1"
                    >
                      <span className="text-[9px] font-black text-ink/65">{formatRupiah(d.cost_idr).replace('Rp ', '')}</span>
                      <div className="flex h-24 w-full items-end">
                        <div
                          className="w-full rounded-t-[6px] border-2 border-ink bg-mint transition-all hover:bg-lemon"
                          style={{ height: `${pct}%` }}
                        />
                      </div>
                      <span className="text-[9px] font-black text-ink/70">{formatShortDay(d.date)}</span>
                    </div>
                  );
                })}
              </div>
            )}
          </section>

          <section className="pop-card p-4">
            <h2 className="text-base font-black">Breakdown Model</h2>
            <div className="mt-2.5 overflow-x-auto">
              <table className="w-full text-left text-xs">
                <thead>
                  <tr className="border-b-2 border-ink text-[10px] font-black uppercase text-ink/65">
                    <th className="py-1.5 pr-2">Model</th>
                    <th className="py-1.5 pr-2 text-right">Call</th>
                    <th className="py-1.5 pr-2 text-right">Token</th>
                    <th className="py-1.5 text-right">Biaya</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-ink/15 font-bold">
                  {!data?.by_model?.length ? (
                    <tr>
                      <td colSpan={4} className="py-4 text-center text-ink/60">Belum ada data model.</td>
                    </tr>
                  ) : (
                    data.by_model.map((m) => (
                      <tr key={m.model_id}>
                        <td className="py-2 pr-2 font-black">{m.model_id}</td>
                        <td className="py-2 pr-2 text-right">{formatNum(m.calls)}</td>
                        <td className="py-2 pr-2 text-right">{formatNum(m.total_tokens)}</td>
                        <td className="py-2 text-right font-black">{formatRupiah(m.cost_idr)}</td>
                      </tr>
                    ))
                  )}
                </tbody>
              </table>
            </div>
          </section>
        </div>
      </div>

      {/* Detailed Log Table */}
      <section className="pop-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 className="text-base font-black">Riwayat Detail Panggilan AI</h2>
            <p className="text-[11px] font-bold text-ink/65">
              Menampilkan {data?.items?.length || 0} dari {formatNum(data?.total_items || 0)} catatan. Klik baris untuk melihat preview output / error.
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <form
              onSubmit={(e) => {
                e.preventDefault();
                setOffset(0);
                setSearch(searchInput);
              }}
              className="flex items-center gap-1"
            >
              <div className="relative">
                <Search className="pointer-events-none absolute left-2.5 top-2 h-3.5 w-3.5 text-ink/50" />
                <input
                  value={searchInput}
                  onChange={(e) => setSearchInput(e.target.value)}
                  placeholder="Cari klien, detail, intent…"
                  className="pop-focus h-8 w-44 rounded-[8px] border-2 border-ink bg-paper pl-7 pr-2 text-xs font-bold"
                />
              </div>
              <button type="submit" className="pop-btn h-8 bg-paper px-2.5 text-[11px]">Cari</button>
            </form>
            <PopSelect
              ariaLabel="Filter kegunaan"
              value={purposeFilter}
              onChange={(v) => {
                setOffset(0);
                setPurposeFilter(v);
              }}
              size="sm"
              className="w-44"
              options={purposeSelectOptions}
            />
            <PopSelect
              ariaLabel="Filter model"
              value={modelFilter}
              onChange={(v) => {
                setOffset(0);
                setModelFilter(v);
              }}
              size="sm"
              className="w-40"
              options={modelSelectOptions}
            />
            <label className="flex cursor-pointer items-center gap-1.5 rounded-[8px] border-2 border-ink bg-paper px-2.5 py-1 text-[11px] font-bold">
              <input
                type="checkbox"
                checked={includeZero}
                onChange={(e) => {
                  setOffset(0);
                  setIncludeZero(e.target.checked);
                }}
                className="h-3.5 w-3.5 accent-mint"
              />
              <span>Tampilkan 0-token</span>
            </label>
          </div>
        </div>

        <div className="mt-3 overflow-x-auto">
          <table className="w-full text-left text-xs">
            <thead>
              <tr className="border-b-2 border-ink bg-paper-muted text-[10px] font-black uppercase text-ink/70">
                <th className="px-2.5 py-2">Waktu (WIB)</th>
                <th className="px-2.5 py-2">Digunakan Untuk</th>
                <th className="px-2.5 py-2">Klien / Brand</th>
                <th className="px-2.5 py-2">Model</th>
                <th className="px-2.5 py-2 text-right">Token (In / Out)</th>
                <th className="px-2.5 py-2 text-right">Biaya</th>
                <th className="px-2.5 py-2 text-center">Status</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-ink/15 font-bold">
              {!data?.items?.length ? (
                <tr>
                  <td colSpan={7} className="px-2.5 py-8 text-center text-ink/60">
                    Tidak ada catatan panggilan AI yang sesuai filter.
                  </td>
                </tr>
              ) : (
                data.items.map((it) => {
                  const isExp = expandedId === it.id;
                  return (
                    <Fragment key={it.id}>
                      <tr
                        onClick={() => setExpandedId(isExp ? '' : it.id)}
                        className="cursor-pointer transition-colors hover:bg-lemon-soft/40"
                      >
                        <td className="whitespace-nowrap px-2.5 py-2 text-[11px]">{formatDateTimeWIB(it.created_at)}</td>
                        <td className="max-w-[280px] px-2.5 py-2">
                          <span className={cn('inline-block rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', PURPOSE_BADGE_CLASS[it.usage_purpose] || 'bg-paper-muted')}>
                            {it.purpose_label}
                          </span>
                          <div className="mt-0.5 truncate text-[11px] text-ink/75">{it.usage_detail || it.intent || '—'}</div>
                        </td>
                        <td className="px-2.5 py-2 text-[11px]">
                          <div className="font-black">{it.customer_name || 'Sistem / Simulator'}</div>
                          <div className="text-[10px] text-ink/60">{it.customer_phone || it.brand_name || '—'}</div>
                        </td>
                        <td className="whitespace-nowrap px-2.5 py-2 text-[11px] font-black">{it.model_id}</td>
                        <td className="whitespace-nowrap px-2.5 py-2 text-right text-[11px]">
                          <div className="font-black">{formatNum(it.total_tokens)}</div>
                          <div className="text-[10px] text-ink/60">{formatNum(it.tokens_in)} / {formatNum(it.tokens_out)}</div>
                        </td>
                        <td className="whitespace-nowrap px-2.5 py-2 text-right font-black">{formatRupiah(it.cost_idr)}</td>
                        <td className="px-2.5 py-2 text-center">
                          <span
                            className={cn(
                              'rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                              it.status === 'failed'
                                ? 'bg-danger-bg text-danger'
                                : it.status === 'escalated_owner'
                                  ? 'bg-lemon'
                                  : 'bg-success-bg text-success'
                            )}
                          >
                            {it.status}
                          </span>
                        </td>
                      </tr>
                      {isExp && (
                        <tr key={`${it.id}-exp`} className="bg-paper-muted/70">
                          <td colSpan={7} className="px-4 py-3 text-xs">
                            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                              <div>
                                <span className="text-[10px] font-black uppercase text-ink/60">Intent:</span>{' '}
                                <span className="font-black">{it.intent || '—'}</span>
                              </div>
                              <div>
                                <span className="text-[10px] font-black uppercase text-ink/60">Latensi:</span>{' '}
                                <span className="font-black">{it.latency_ms > 0 ? `${it.latency_ms} ms` : '—'}</span>
                              </div>
                              <div>
                                <span className="text-[10px] font-black uppercase text-ink/60">Brand:</span>{' '}
                                <span className="font-black">{it.brand_name || '—'}</span>
                              </div>
                            </div>
                            {it.error_message && (
                              <div className="mt-2 rounded-[8px] border border-danger bg-danger-bg p-2 text-[11px] font-bold text-danger">
                                Error: {it.error_message}
                              </div>
                            )}
                            {it.draft_preview && (
                              <div className="mt-2 whitespace-pre-wrap rounded-[8px] border border-ink bg-paper p-2.5 text-[11px] font-semibold text-ink/85">
                                {it.draft_preview}
                              </div>
                            )}
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  );
                })
              )}
            </tbody>
          </table>
        </div>

        {/* Pagination */}
        {(data?.total_items || 0) > limit && (
          <div className="mt-3 flex items-center justify-between gap-2 text-xs font-bold">
            <span className="text-ink/65">
              Halaman {Math.floor(offset / limit) + 1} dari {Math.ceil((data?.total_items || 0) / limit)}
            </span>
            <div className="flex gap-1.5">
              <button
                type="button"
                disabled={offset <= 0}
                onClick={() => setOffset(Math.max(0, offset - limit))}
                className="pop-btn bg-paper px-3 py-1 text-[11px] disabled:opacity-40"
              >
                Sebelumnya
              </button>
              <button
                type="button"
                disabled={offset + limit >= (data?.total_items || 0)}
                onClick={() => setOffset(offset + limit)}
                className="pop-btn bg-paper px-3 py-1 text-[11px] disabled:opacity-40"
              >
                Berikutnya
              </button>
            </div>
          </div>
        )}
      </section>
    </div>
  );
}
