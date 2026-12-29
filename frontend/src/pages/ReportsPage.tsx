import { useCallback, useEffect, useRef, useState } from 'react';
import { BarChart2, CalendarClock, Download } from 'lucide-react';
import { apiFetch } from '../lib/api';
import { formatDateTimeID, formatNumberID, formatRupiah } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PageHeader } from '../components/mint/PageHeader';

interface BrandFin {
  brand_id: string;
  name: string;
  color_token: string;
  orders_count: number;
  order_value: number;
  cash_in: number;
  refunds: number;
  worker_fees: number;
  commissions: number;
  direct_net: number;
}

interface ReportData {
  timezone: string;
  from: string;
  to: string;
  orders_count: number;
  conversations_count: number;
  order_value_total: number;
  cash_received_total: number;
  refunds_total: number;
  remaining_receivables: number;
  commissions_pending: number;
  commissions_available: number;
  commissions_paid_out: number;
  worker_fees_approved: number;
  direct_net_total: number;
  ai_tokens_total: number;
  ai_cost_idr_total: number;
  unique_first_payers: number;
  repeat_orders_count: number;
  by_brand: BrandFin[];
}

export function ReportsPage() {
  const { timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const reqSeq = useRef(0);

  const today = new Date();
  const firstOfMonth = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-01`;
  const todayStr = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;

  const [from, setFrom] = useState(firstOfMonth);
  const [to, setTo] = useState(todayStr);
  const [data, setData] = useState<ReportData | null>(null);
  const [schedules, setSchedules] = useState<Array<{ id: string; brand_name?: string; schedule_type: string; status: string; run_at: string; cancel_reason: string }>>([]);

  const load = useCallback(async () => {
    const seq = ++reqSeq.current;
    setData(null);
    setSchedules([]);
    try {
      const bq = brandQueryParam('&');
      const [rep, sch] = await Promise.all([
        apiFetch<ReportData>(`/api/v1/reports/summary?from=${from}&to=${to}${bq}`),
        apiFetch<{ items: typeof schedules }>(`/api/v1/schedules${brandQueryParam('?')}`),
      ]);
      if (seq === reqSeq.current) {
        setData(rep);
        setSchedules(sch.items || []);
      }
    } catch {
      if (seq === reqSeq.current) toast.error('Gagal memuat laporan');
    }
  }, [from, to, brandQueryParam, toast]);

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  const runDue = async () => {
    const res = await apiFetch<{ processed: number; sent: number; cancelled: number }>('/api/v1/schedules/run-due', { method: 'POST', body: '{}' });
    toast.info(`Jadwal diperiksa: ${res.processed} jatuh tempo · ${res.sent} terkirim · ${res.cancelled} dibatalkan otomatis.`);
    await load();
  };

  const handleExportCSV = () => {
    const url = `/api/v1/reports/export?from=${encodeURIComponent(from)}&to=${encodeURIComponent(to)}${brandQueryParam('&')}`;
    const a = document.createElement('a');
    a.href = url;
    a.download = `laporan-ping-${from}-${to}.csv`;
    document.body.appendChild(a);
    a.click();
    a.remove();
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <PageHeader
        icon={<BarChart2 className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lilac"
        title="Laporan Operasional & Keuangan"
        subtitle="Ringkasan performa pesanan dan arus kas per periode."
        actions={
          <div className="flex w-full flex-wrap items-end gap-2 sm:w-auto">
            <div className="flex-auto sm:flex-none">
              <label className="mb-1 block text-[10px] font-black uppercase">Dari</label>
              <input type="date" value={from} onChange={(e) => setFrom(e.target.value)} className="w-full rounded-xl border-2 border-ink bg-paper px-2.5 py-1.5 text-xs font-bold" />
            </div>
            <div className="flex-auto sm:flex-none">
              <label className="mb-1 block text-[10px] font-black uppercase">Sampai</label>
              <input type="date" value={to} onChange={(e) => setTo(e.target.value)} className="w-full rounded-xl border-2 border-ink bg-paper px-2.5 py-1.5 text-xs font-bold" />
            </div>
            <button type="button" onClick={handleExportCSV} className="pop-btn flex flex-auto items-center justify-center gap-1.5 bg-mint px-3.5 py-2 text-xs font-black sm:flex-none">
              <Download className="h-3.5 w-3.5" /> Ekspor CSV
            </button>
          </div>
        }
      />

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
        {[
          { label: 'Pesanan Aktif/Selesai', value: `${data?.orders_count || 0} order`, bg: 'bg-paper' },
          { label: 'Percakapan Baru', value: `${data?.conversations_count || 0} chat`, bg: 'bg-paper' },
          { label: 'Nilai Pesanan', value: formatRupiah(data?.order_value_total || 0), bg: 'bg-mint-soft' },
          { label: 'Uang Masuk Aktual', value: formatRupiah(data?.cash_received_total || 0), bg: 'bg-success-bg' },
          { label: 'Sisa Tagihan', value: formatRupiah(data?.remaining_receivables || 0), bg: 'bg-lemon-soft' },
          { label: 'Refund Tercatat', value: formatRupiah(data?.refunds_total || 0), bg: 'bg-danger-bg' },
          { label: 'Fee Worker + Komisi', value: formatRupiah((data?.worker_fees_approved || 0) + (data?.commissions_available || 0) + (data?.commissions_paid_out || 0)), bg: 'bg-lilac-soft' },
          { label: 'Biaya AI (Estimasi)', value: `${formatRupiah(data?.ai_cost_idr_total || 0)} (${formatNumberID(data?.ai_tokens_total || 0)} tok)`, bg: 'bg-paper' },
        ].map((c) => (
          <div key={c.label} className={`pop-card p-4 ${c.bg}`}>
            <div className="text-xs font-black uppercase text-ink/70">{c.label}</div>
            <div className="mt-1.5 text-xl font-black text-ink">{c.value}</div>
          </div>
        ))}
      </div>

      {data?.by_brand && data.by_brand.length > 0 && (
        <div className="pop-card overflow-x-auto p-5">
          <h2 className="mb-3 text-lg font-black">Rincian Langsung Per Brand</h2>
          <table className="w-full min-w-[680px] text-left text-sm">
            <thead>
              <tr className="border-b-2 border-ink text-xs font-black uppercase">
                <th className="py-2 pr-3">Brand</th>
                <th className="py-2 pr-3 text-right">Order</th>
                <th className="py-2 pr-3 text-right">Nilai Order</th>
                <th className="py-2 pr-3 text-right">Kas Masuk</th>
                <th className="py-2 pr-3 text-right">Fee Worker</th>
                <th className="py-2 pr-3 text-right">Komisi</th>
                <th className="py-2 text-right">Laba Langsung</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-warm-line font-bold">
              {data.by_brand.map((b) => (
                <tr key={b.brand_id}>
                  <td className="py-2.5 pr-3"><BrandBadge name={b.name} color={b.color_token} /></td>
                  <td className="py-2.5 pr-3 text-right">{b.orders_count}</td>
                  <td className="py-2.5 pr-3 text-right">{formatRupiah(b.order_value)}</td>
                  <td className="py-2.5 pr-3 text-right text-success">{formatRupiah(b.cash_in)}</td>
                  <td className="py-2.5 pr-3 text-right">{formatRupiah(b.worker_fees)}</td>
                  <td className="py-2.5 pr-3 text-right">{formatRupiah(b.commissions)}</td>
                  <td className="py-2.5 text-right font-black">{formatRupiah(b.direct_net)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <div className="pop-card p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-lg font-black"><CalendarClock className="h-5 w-5" /> Jadwal & Pengingat Otomatis ({schedules.length})</h2>
          <button type="button" onClick={() => void runDue()} className="pop-btn bg-lemon px-3 py-1.5 text-xs">Jalankan Jadwal Jatuh Tempo</button>
        </div>
        {schedules.length === 0 ? (
          <p className="py-5 text-center text-sm font-bold text-ink/60">Belum ada jadwal pengingat pada filter brand ini.</p>
        ) : (
          <div className="space-y-2">
            {schedules.map((s) => (
              <div key={s.id} className="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border-2 border-ink bg-paper-muted px-3 py-2 text-xs font-bold">
                <span>{s.brand_name ? `[${s.brand_name}] ` : ''}{s.schedule_type} · {formatDateTimeID(s.run_at, timezone)} WIB</span>
                <span className="rounded border border-ink bg-paper px-2 py-0.5 font-black uppercase">{s.status}</span>
                {s.cancel_reason && <span className="text-ink/70">({s.cancel_reason})</span>}
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
}
export default ReportsPage;
