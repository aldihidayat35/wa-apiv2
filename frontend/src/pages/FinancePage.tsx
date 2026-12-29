import { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Wallet } from 'lucide-react';
import { apiFetch } from '../lib/api';
import { formatDateTimeID, formatRupiah } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PageHeader } from '../components/mint/PageHeader';

interface ReconRow {
  id: string;
  order_id: string;
  order_code: string;
  invoice_code: string;
  expected_amount: number;
  received_amount: number;
  provider_tx_ref: string;
  status: string;
  paid_at: string;
}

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

interface Summary {
  order_value_total: number;
  cash_received_total: number;
  remaining_receivables: number;
  refunds_total: number;
  worker_fees_approved: number;
  commissions_available: number;
  commissions_paid_out: number;
  direct_net_total: number;
  by_brand?: BrandFin[];
}

export function FinancePage() {
  const navigate = useNavigate();
  const { timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const reqSeq = useRef(0);
  const [items, setItems] = useState<ReconRow[]>([]);
  const [summary, setSummary] = useState<Summary | null>(null);

  const load = useCallback(async () => {
    const seq = ++reqSeq.current;
    setSummary(null);
    setItems([]);
    const bq = brandQueryParam('?');
    const [rec, rep] = await Promise.all([
      apiFetch<{ items: ReconRow[] }>(`/api/v1/finance/reconciliation${bq}`),
      apiFetch<Summary>(`/api/v1/finance/summary${bq}`),
    ]);
    if (seq === reqSeq.current) {
      setItems(rec.items || []);
      setSummary(rep);
    }
  }, [brandQueryParam]);

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  const resolve = async (row: ReconRow) => {
    await apiFetch(`/api/v1/finance/reconciliation/${row.id}/resolve`, {
      method: 'POST',
      body: JSON.stringify({ allocate_amount: row.received_amount, notes: 'Rekonsiliasi disetujui owner' }),
    });
    toast.success(`Transaksi ${row.provider_tx_ref} berhasil direkonsiliasi.`);
    await load();
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <PageHeader
        icon={<Wallet className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="mint"
        title="Keuangan & Rekonsiliasi"
        subtitle="Pantau pendapatan, kas masuk, piutang, dan beban per brand."
      />

      {summary && (
        <div className="grid grid-cols-2 gap-3 lg:grid-cols-3">
          {[
            { lbl: 'Nilai Order', val: summary.order_value_total, bg: 'bg-paper' },
            { lbl: 'Kas Masuk', val: summary.cash_received_total, bg: 'bg-success-bg text-success' },
            { lbl: 'Sisa Piutang', val: summary.remaining_receivables, bg: 'bg-lemon-soft' },
            { lbl: 'Refund', val: summary.refunds_total, bg: 'bg-danger-bg text-danger' },
            { lbl: 'Fee Worker (Disetujui)', val: summary.worker_fees_approved, bg: 'bg-lilac-soft' },
            { lbl: 'Komisi Afiliasi (Tersedia + Cair)', val: summary.commissions_available + summary.commissions_paid_out, bg: 'bg-mint-soft' },
          ].map((k) => (
            <div key={k.lbl} className={`pop-card p-4 ${k.bg}`}>
              <div className="text-[11px] font-black uppercase text-ink/70">{k.lbl}</div>
              <div className="mt-1 text-xl font-black">{formatRupiah(k.val)}</div>
            </div>
          ))}
        </div>
      )}

      {summary?.by_brand && summary.by_brand.length > 0 && (
        <div className="pop-card overflow-x-auto p-5">
          <h2 className="mb-3 text-lg font-black">Perbandingan Keuangan Per Brand</h2>
          <table className="w-full min-w-[640px] text-left text-sm">
            <thead>
              <tr className="border-b-2 border-ink text-xs font-black uppercase">
                <th className="py-2 pr-3">Brand</th>
                <th className="py-2 pr-3 text-right">Order</th>
                <th className="py-2 pr-3 text-right">Kas Masuk</th>
                <th className="py-2 pr-3 text-right">Fee Worker</th>
                <th className="py-2 pr-3 text-right">Komisi</th>
                <th className="py-2 text-right">Laba Langsung</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-warm-line font-bold">
              {summary.by_brand.map((b) => (
                <tr key={b.brand_id}>
                  <td className="py-2.5 pr-3"><BrandBadge name={b.name} color={b.color_token} /></td>
                  <td className="py-2.5 pr-3 text-right">{b.orders_count}</td>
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

      <div className="pop-card overflow-x-auto p-5">
        <h2 className="mb-3 flex items-center gap-2 text-lg font-black"><Wallet className="h-5 w-5" /> Antrean Rekonsiliasi ({items.length})</h2>
        {items.length === 0 ? (
          <div className="rounded-[12px] border-2 border-dashed border-ink/40 py-8 text-center text-sm font-bold text-ink/60">
            Semua transaksi terverifikasi cocok. Tidak ada selisih pembayaran saat ini.
          </div>
        ) : (
          <table className="w-full min-w-[680px] text-left text-sm">
            <thead>
              <tr className="border-b-2 border-ink text-xs font-black uppercase">
                <th className="py-2 pr-3">Order / Invoice</th>
                <th className="py-2 pr-3">Ref Transaksi</th>
                <th className="py-2 pr-3 text-right">Tagihan</th>
                <th className="py-2 pr-3 text-right">Diterima</th>
                <th className="py-2 pr-3">Status</th>
                <th className="py-2 text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-warm-line font-bold">
              {items.map((r) => (
                <tr key={r.id}>
                  <td className="py-2.5 pr-3">
                    <button type="button" onClick={() => navigate(`/orders/${r.order_id}`)} className="font-black underline hover:text-success">{r.order_code}</button>
                    <div className="text-[11px] text-ink/65">{r.invoice_code} · {formatDateTimeID(r.paid_at, timezone)}</div>
                  </td>
                  <td className="py-2.5 pr-3 text-xs">{r.provider_tx_ref}</td>
                  <td className="py-2.5 pr-3 text-right">{formatRupiah(r.expected_amount)}</td>
                  <td className="py-2.5 pr-3 text-right font-black">{formatRupiah(r.received_amount)}</td>
                  <td className="py-2.5 pr-3"><span className="rounded-full border border-ink bg-danger-bg px-2 py-0.5 text-[10px] font-black uppercase text-danger">{r.status}</span></td>
                  <td className="py-2.5 text-right">
                    <button type="button" onClick={() => void resolve(r)} className="pop-btn bg-lemon px-3 py-1 text-xs">Alokasikan</button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>
    </div>
  );
}
export default FinancePage;
