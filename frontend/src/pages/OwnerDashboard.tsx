import { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Bot,
  Calendar,
  MessageSquare,
  RefreshCw,
  Send,
  Settings,
  Smartphone,
  Users,
} from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, type GatewayStatus } from '../lib/api';
import { cn, formatRupiah, formatTimeID } from '../lib/utils';
import { PaperPlaneBanner } from '../components/mint/PaperPlaneBanner';
import { StatCard } from '../components/mint/StatCard';
import { ActivityBarChart, type ChartPoint } from '../components/mint/ActivityBarChart';
import { CartoonAvatar } from '../components/mint/CartoonAvatar';
import { PopSelect } from '../components/mint/PopSelect';

interface BrandBreakdown {
  brand_id: string;
  name: string;
  color_token: string;
  inbound: number;
  outbound: number;
  orders_count: number;
  revenue_total: number;
  device_count: number;
}

interface DashboardData {
  period: string;
  period_label: string;
  timezone: string;
  brand_devices?: string[];
  brand_breakdown?: BrandBreakdown[];
  stats: Array<{ key: string; label: string; value: number; delta_pct: number | null; tooltip: string }>;
  chart: ChartPoint[];
  recent_chats: Array<{
    id: string;
    jid?: string;
    brand_name?: string;
    brand_color?: string;
    device_id?: string;
    customer_id: string;
    customer_name: string;
    customer_phone: string;
    avatar_seed: string;
    ai_mode: string;
    unread_count: number;
    last_message_at: string | null;
    last_message_preview: string;
    is_group?: boolean;
  }>;
  pending_total: number;
  priority_items: Array<{ id: string; kind: string; title: string; subtitle: string; href: string; severity: string }>;
  gateway: GatewayStatus;
  synced_at: string;
}

export function OwnerDashboard() {
  const { user, gateway: ctxGateway, setGateway } = useAuth();
  const { activeBrandId, activeBrand, isAllBrands, setBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const navigate = useNavigate();
  const reqSeq = useRef(0);
  const [period, setPeriod] = useState('1y');
  const [data, setData] = useState<DashboardData | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);

  const load = useCallback(async (p: string) => {
    const seq = ++reqSeq.current;
    setLoading(true);
    setLoadFailed(false);
    setData(null);
    try {
      const res = await apiFetch<DashboardData>(`/api/v1/dashboard/summary?period=${p}${brandQueryParam('&')}`);
      if (seq === reqSeq.current) {
        setData(res);
        setGateway(res.gateway);
      }
    } catch (e) {
      if (seq === reqSeq.current) {
        setLoadFailed(true);
        toast.error(e instanceof Error ? e.message : 'Gagal memuat ringkasan dashboard.');
      }
    } finally {
      if (seq === reqSeq.current) setLoading(false);
    }
  }, [setGateway, toast, brandQueryParam]);

  useEffect(() => {
    void load(period);
  }, [load, period, activeBrandId]);

  const activeGateway = ctxGateway ?? data?.gateway ?? null;
  const tz = data?.timezone || 'Asia/Jakarta';

  const statIcons = [
    <MessageSquare key="in" className="h-5 w-5" strokeWidth={2.4} />,
    <Send key="out" className="h-5 w-5" strokeWidth={2.4} />,
    <Bot key="ai" className="h-5 w-5" strokeWidth={2.4} />,
    <Users key="con" className="h-5 w-5" strokeWidth={2.4} />,
  ];
  const statTones: Array<'mint' | 'lemon' | 'lilac' | 'mint2'> = ['mint', 'lemon', 'lilac', 'mint2'];

  const buildSpark = (key: string) => {
    if (!data?.chart?.length) return [1, 2, 1.5, 3, 2.5];
    if (key === 'ai_replied') return data.chart.map((c) => c.ai_replied ?? 0);
    if (key === 'outbound') return data.chart.map((c) => c.outbound);
    return data.chart.map((c) => c.inbound);
  };

  return (
    <div className="mx-auto max-w-[1440px]">
      <PaperPlaneBanner
        name={user?.full_name || 'Vera'}
        pendingTotal={data?.pending_total || 0}
        gateway={activeGateway}
        timezone={tz}
      />

      {/* Section Heading + Period Filter */}
      <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-[20px] font-black tracking-tight text-ink sm:text-[22px]">Ringkasan Operasional</h2>
        <div className="flex items-center gap-2">
          <PopSelect
            id="period-filter"
            ariaLabel="Periode ringkasan"
            value={period}
            onChange={setPeriod}
            size="lg"
            align="right"
            className="w-[180px]"
            buttonClassName="rounded-[12px] text-[13px] shadow-pop-sm"
            prefixIcon={<Calendar className="h-4 w-4 shrink-0 text-ink" strokeWidth={2.4} />}
            options={[
              { value: '1d', label: 'Hari Ini' },
              { value: '7d', label: '7 Hari Terakhir' },
              { value: '30d', label: '30 Hari Terakhir' },
              { value: '1y', label: '1 Tahun Terakhir' },
            ]}
          />
          {loadFailed && (
            <button type="button" onClick={() => load(period)} className="pop-btn inline-flex h-10 items-center gap-1.5 bg-paper px-3 text-xs">
              <RefreshCw className="h-3.5 w-3.5" />
              Muat Ulang
            </button>
          )}
        </div>
      </div>

      {/* 4 KPI Stat Cards */}
      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 xl:grid-cols-4">
        {loading && !data
          ? [0, 1, 2, 3].map((i) => (
              <div key={i} className="pop-card h-[142px] animate-pulse bg-paper-muted p-4" />
            ))
          : (data?.stats || []).map((st, idx) => (
              <StatCard
                key={st.key}
                label={st.label}
                value={st.value}
                deltaPct={st.delta_pct}
                tooltip={st.tooltip}
                tone={statTones[idx] || 'mint'}
                icon={statIcons[idx]}
                sparkData={buildSpark(st.key)}
                onClick={() => navigate(st.key === 'contacts' ? '/customers' : '/inbox')}
              />
            ))}
      </div>

      {/* 59:41 Row: Activity Chart (Left) + Recent Chats (Right) */}
      <div className="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-12">
        <div className="lg:col-span-7">
          {loading && !data ? (
            <div className="pop-card h-[320px] animate-pulse bg-paper-muted" />
          ) : (
            <ActivityBarChart data={data?.chart || []} period={period} onPeriodChange={setPeriod} />
          )}
        </div>

        <div className="pop-card flex flex-col p-4 sm:p-5 lg:col-span-5">
          <div className="flex items-center justify-between gap-2 pb-3">
            <div className="flex items-center gap-2.5">
              <span className="flex h-8 w-8 items-center justify-center rounded-lg border-2 border-ink bg-paper-muted">
                <MessageSquare className="h-4 w-4" strokeWidth={2.5} />
              </span>
              <h2 className="text-[20px] font-black leading-tight text-ink">Chat Terbaru</h2>
            </div>
            <button
              type="button"
              onClick={() => navigate('/inbox')}
              className="pop-btn pop-focus bg-lemon px-3 py-1.5 text-[12px] font-extrabold text-ink"
            >
              Lihat Semua →
            </button>
          </div>

          <div className="flex-1 divide-y divide-warm-line">
            {loading && !data ? (
              [0, 1, 2, 3].map((i) => <div key={i} className="my-2 h-14 animate-pulse rounded-lg bg-paper-muted" />)
            ) : (data?.recent_chats || []).length === 0 ? (
              <div className="flex h-44 items-center justify-center text-sm font-bold text-ink/60">
                Belum ada percakapan masuk.
              </div>
            ) : (
              (data?.recent_chats || []).map((chat) => (
                <button
                  key={chat.id}
                  type="button"
                  onClick={() => navigate(chat.jid ? `/inbox?jid=${encodeURIComponent(chat.jid)}` : `/inbox?conv=${chat.id}`)}
                  className="pop-focus flex w-full items-center gap-3 rounded-lg px-1.5 py-3 text-left transition-colors hover:bg-mint-soft/40"
                >
                  <CartoonAvatar seed={chat.avatar_seed} name={chat.customer_name} size={44} />
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="flex min-w-0 items-center gap-1.5">
                        <span className="truncate text-[15px] font-black text-ink">{chat.customer_name}</span>
                        {isAllBrands && chat.brand_name && <BrandBadge name={chat.brand_name} color={chat.brand_color} />}
                      </span>
                      <span className="shrink-0 text-[12px] font-bold text-ink/65">
                        {formatTimeID(chat.last_message_at, tz)}
                      </span>
                    </div>
                    <div className="mt-0.5 flex items-center justify-between gap-2">
                      <span className="truncate text-[13px] font-semibold text-ink/75">{chat.last_message_preview}</span>
                      {chat.unread_count > 0 && (
                        <span className="flex h-5 min-w-[20px] shrink-0 items-center justify-center rounded-full border-2 border-ink bg-mint px-1 text-[11px] font-black text-ink">
                          {chat.unread_count > 99 ? '99+' : chat.unread_count}
                        </span>
                      )}
                    </div>
                  </div>
                </button>
              ))
            )}
          </div>
        </div>
      </div>

      {/* Perbandingan Per Brand (when in Semua Brand mode) */}
      {isAllBrands && data?.brand_breakdown && data.brand_breakdown.length > 0 && (
        <div className="mt-4">
          <div className="mb-2 flex items-center justify-between">
            <h2 className="text-[18px] font-black text-ink">Perbandingan Per Brand</h2>
            <button type="button" onClick={() => navigate('/brands')} className="pop-btn bg-paper px-3 py-1 text-xs font-black">
              Kelola Brand →
            </button>
          </div>
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {data.brand_breakdown.map((b) => (
              <button
                key={b.brand_id}
                type="button"
                onClick={() => setBrandId(b.brand_id)}
                className="pop-card pop-focus bg-paper p-4 text-left transition-transform hover:-translate-y-0.5"
              >
                <div className="flex items-center justify-between gap-2">
                  <BrandBadge name={b.name} color={b.color_token} className="text-xs px-2.5 py-1" />
                  <span className="text-[11px] font-bold text-ink/60">{b.device_count} Nomor WA</span>
                </div>
                <div className="mt-3 grid grid-cols-3 gap-2 text-xs">
                  <div>
                    <div className="text-[10px] font-bold text-ink/60">Masuk</div>
                    <div className="text-base font-black">{b.inbound}</div>
                  </div>
                  <div>
                    <div className="text-[10px] font-bold text-ink/60">Order</div>
                    <div className="text-base font-black">{b.orders_count}</div>
                  </div>
                  <div>
                    <div className="text-[10px] font-bold text-ink/60">Kas</div>
                    <div className="truncate text-sm font-black text-success">{formatRupiah(b.revenue_total)}</div>
                  </div>
                </div>
              </button>
            ))}
          </div>
        </div>
      )}

      {/* Zero-state onboarding hint for a brand with no activity yet */}
      {!isAllBrands && activeBrand && data && (data.stats[0]?.value || 0) === 0 && (data.recent_chats || []).length === 0 && (
        <div className="mt-4 pop-card bg-lemon-soft p-4">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div>
              <div className="text-sm font-black">Brand "{activeBrand.name}" belum memiliki aktivitas</div>
              <p className="text-xs font-semibold text-ink/75">
                Hubungkan nomor WhatsApp, atur katalog & template, lalu latih AI Agent brand ini.
              </p>
            </div>
            <div className="flex flex-wrap gap-2">
              <button type="button" onClick={() => navigate('/integrations')} className="pop-btn bg-paper px-3 py-1.5 text-xs font-black">Hubungkan WA</button>
              <button type="button" onClick={() => navigate('/ai-training')} className="pop-btn bg-mint px-3 py-1.5 text-xs font-black">Latih AI</button>
            </div>
          </div>
        </div>
      )}

      {/* Bottom Row: Business Number Connection + Priority Actions */}
      <div className="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-12">
        <div className="pop-card p-4 sm:p-5 lg:col-span-5">
          <div className="flex items-start justify-between gap-2">
            <div className="flex items-center gap-2.5">
              <span className="flex h-8 w-8 items-center justify-center rounded-lg border-2 border-ink bg-paper-muted">
                <Smartphone className="h-4 w-4" strokeWidth={2.5} />
              </span>
              <div>
                <h2 className="text-[18px] font-black leading-tight text-ink">Koneksi Perangkat</h2>
                <p className="text-[12px] font-semibold text-ink/70">Satu nomor bisnis terhubung ke GOWA.</p>
              </div>
            </div>
            <button
              type="button"
              onClick={() => navigate('/integrations')}
              aria-label="Atur koneksi perangkat"
              className="pop-btn pop-focus flex h-9 w-9 items-center justify-center bg-paper-muted"
            >
              <Settings className="h-4 w-4" strokeWidth={2.4} />
            </button>
          </div>

          <div className="mt-3.5 flex flex-wrap items-center justify-between gap-3 rounded-[12px] border-2 border-ink bg-paper-muted px-3.5 py-3">
            <div className="min-w-0">
              <div className="truncate text-[15px] font-black text-ink">{activeGateway?.device_label || 'CS Utama'}</div>
              <div className="text-[13px] font-bold text-ink/70">{activeGateway?.phone_number || 'Belum diatur'}</div>
              <div className="mt-0.5 text-[11px] font-bold text-ink/60">
                Sinkron: {formatTimeID(activeGateway?.last_sync_at, tz)} WIB · Mode: {activeGateway?.mode || 'simulator'}
              </div>
            </div>
            <span
              className={cn(
                'inline-flex shrink-0 items-center gap-1.5 rounded-full border-2 border-ink px-3 py-1 text-[12px] font-extrabold',
                activeGateway?.connected ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
              )}
            >
              <span className={cn('h-2 w-2 rounded-full', activeGateway?.connected ? 'bg-success' : 'bg-danger')} />
              {activeGateway?.connected ? 'Aktif' : 'Terputus'}
            </span>
          </div>
        </div>

        <div className="pop-card p-4 sm:p-5 lg:col-span-7">
          <div className="flex items-center justify-between gap-2">
            <div>
              <h2 className="text-[18px] font-black leading-tight text-ink">Perlu Tindakan Prioritas</h2>
              <p className="text-[12px] font-semibold text-ink/70">Keputusan harga, QC hasil, tugas terbuka, dan pencairan.</p>
            </div>
            <button
              type="button"
              onClick={() => navigate('/actions')}
              className="pop-btn pop-focus shrink-0 whitespace-nowrap bg-paper-muted px-3 py-1.5 text-[12px] font-extrabold"
            >
              Buka Antrean
            </button>
          </div>

          <div className="mt-3 grid grid-cols-1 gap-2.5 sm:grid-cols-2">
            {(data?.priority_items || []).length === 0 ? (
              <div className="col-span-full rounded-[12px] border-2 border-dashed border-ink/40 py-5 text-center text-sm font-bold text-ink/65">
                Tidak ada tindakan tertunda saat ini.
              </div>
            ) : (
              (data?.priority_items || []).map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => navigate(item.href)}
                  className={cn(
                    'pop-focus flex flex-col rounded-[12px] border-2 border-ink px-3.5 py-2.5 text-left shadow-pop-sm transition-transform hover:-translate-y-0.5',
                    item.severity === 'lemon'
                      ? 'bg-lemon-soft'
                      : item.severity === 'lilac'
                      ? 'bg-lilac-soft'
                      : item.severity === 'danger'
                      ? 'bg-danger-bg'
                      : 'bg-mint-soft/70'
                  )}
                >
                  <span className="text-[14px] font-black text-ink">{item.title}</span>
                  <span className="mt-0.5 text-[12px] font-bold text-ink/75">{item.subtitle}</span>
                </button>
              ))
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
