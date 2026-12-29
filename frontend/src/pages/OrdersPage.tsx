import React, { useCallback, useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ArrowRight, Plus, Search, ShoppingBag, X } from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatRupiah } from '../lib/utils';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';
import { PageHeader } from '../components/mint/PageHeader';

interface OrderItem {
  id: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  order_code: string;
  client_order_number?: number;
  client_order_label?: string;
  group_code?: string;
  topic?: string;
  page_count?: number | null;
  title: string;
  customer_name: string;
  status: string;
  payment_status: string;
  job_status: string;
  net_amount: number;
  paid_amount: number;
  remaining_amount: number;
  needs_owner_price: boolean;
}

interface ServiceItem {
  id: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  code: string;
  name: string;
  category: string;
  skill_required: string;
  unit: string;
  base_price: number;
  duration_days: number;
  revision_limit: number;
  is_fixed_price: boolean;
  is_active: boolean;
}

interface CustomerOpt {
  id: string;
  name: string;
  phone: string;
}

export function OrdersPage() {
  const navigate = useNavigate();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const [orders, setOrders] = useState<OrderItem[]>([]);
  const [services, setServices] = useState<ServiceItem[]>([]);
  const [customers, setCustomers] = useState<CustomerOpt[]>([]);
  const [search, setSearch] = useState('');
  const [filterChip, setFilterChip] = useState<'all' | 'needs_price' | 'active' | 'qc' | 'closed'>('all');

  // Create order modal (Owner Fast-Track)
  const [createOrderOpen, setCreateOrderOpen] = useState(false);
  const [newCustId, setNewCustId] = useState('');
  const [newSvcId, setNewSvcId] = useState('');
  const [newTitle, setNewTitle] = useState('');
  const [newScope, setNewScope] = useState('');
  const [newPrice, setNewPrice] = useState('250000');
  const [newDiscount, setNewDiscount] = useState('0');
  const [newDP, setNewDP] = useState('30');
  const [newInitPay, setNewInitPay] = useState<'unpaid' | 'dp_paid' | 'paid_full'>('unpaid');
  const [newInitRef, setNewInitRef] = useState('');
  const [newRef, setNewRef] = useState('');
  const [repeatFromId, setRepeatFromId] = useState('');

  const load = useCallback(async () => {
    const bq = brandQueryParam('?');
    const [oRes, sRes, cRes] = await Promise.all([
      apiFetch<{ items: OrderItem[] }>(`/api/v1/orders${bq}`),
      apiFetch<{ items: ServiceItem[] }>(`/api/v1/services${bq}`),
      apiFetch<{ items: CustomerOpt[] }>(`/api/v1/customers${bq}`),
    ]);
    const activeSvcs = (sRes.items || []).filter((s) => s.is_active);
    setOrders(oRes.items || []);
    setServices(activeSvcs);
    setCustomers(cRes.items || []);
    if (activeSvcs.length) {
      setNewSvcId(activeSvcs[0].id);
      setNewPrice(String(activeSvcs[0].base_price));
    }
    if (cRes.items?.length) setNewCustId(cRes.items[0].id);
  }, [brandQueryParam]);

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  const filteredOrders = orders.filter((o) => {
    const q = search.trim().toLowerCase();
    const matchesQ =
      !q ||
      o.order_code.toLowerCase().includes(q) ||
      o.title.toLowerCase().includes(q) ||
      o.customer_name.toLowerCase().includes(q);
    if (!matchesQ) return false;
    if (filterChip === 'needs_price') return o.needs_owner_price;
    if (filterChip === 'active') return o.status === 'active';
    if (filterChip === 'qc') return o.job_status === 'awaiting_review';
    if (filterChip === 'closed') return o.status === 'closed';
    return true;
  });

  const handleCreateOrder = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const priceVal = Number(newPrice);
      const effectiveDP = newInitPay === 'paid_full' ? 100 : (Number(newDP) || 30);
      const res = await apiFetch<{ id: string; order_code: string }>('/api/v1/orders', {
        method: 'POST',
        body: JSON.stringify({
          brand_id: activeBrandId !== 'all' ? activeBrandId : undefined,
          customer_id: newCustId,
          service_id: newSvcId || undefined,
          title: newTitle.trim(),
          scope: newScope.trim(),
          custom_total: Number.isFinite(priceVal) && priceVal > 0 ? Math.round(priceVal) : undefined,
          discount_amount: Number(newDiscount) || 0,
          dp_percent: effectiveDP,
          referral_code: newRef.trim() || undefined,
          repeat_from_order_id: repeatFromId || undefined,
          auto_accept: true,
          auto_create_invoice: true,
          initial_payment_status: newInitPay,
          initial_transfer_ref: newInitRef.trim() || undefined,
        }),
      });
      setCreateOrderOpen(false);
      setNewTitle(''); setNewScope(''); setNewDiscount('0'); setNewRef(''); setRepeatFromId(''); setNewInitPay('unpaid'); setNewInitRef('');
      toast.success(`Pesanan ${res.order_code} berhasil dibuat.`);
      navigate(`/orders/${res.id}`);
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membuat pesanan.');
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <PageHeader
        icon={<ShoppingBag className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lemon"
        title="Pesanan"
        subtitle="Kelola detail, status, dan progres seluruh pesanan."
        actions={
          <button type="button" onClick={() => setCreateOrderOpen(true)} className="pop-btn inline-flex flex-auto items-center justify-center gap-1 bg-lemon px-4 py-2 text-xs sm:flex-none">
            <Plus className="h-4 w-4" /> Buat Pesanan
          </button>
        }
      />

      <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="relative w-full max-w-xs">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/60" />
              <input
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder="Cari kode, judul, atau pelanggan…"
                className="pop-focus h-9 w-full rounded-[10px] border-2 border-ink bg-paper pl-9 pr-3 text-xs font-bold"
              />
            </div>
            <div className="flex w-full flex-wrap gap-1.5 sm:w-auto">
              {([
                ['all', 'Semua'],
                ['needs_price', 'Butuh Harga'],
                ['active', 'Aktif'],
                ['qc', 'Menunggu QC'],
                ['closed', 'Selesai'],
              ] as const).map(([k, lbl]) => (
                <button
                  key={k}
                  type="button"
                  onClick={() => setFilterChip(k)}
                  className={cn('flex-auto justify-center rounded-full border-2 border-ink px-3 py-1 text-center text-[11px] font-black', filterChip === k ? 'bg-mint' : 'bg-paper')}
                >
                  {lbl}
                </button>
              ))}
            </div>
          </div>

          <div className="pop-card overflow-x-auto p-4">
            <table className="w-full min-w-[780px] text-left text-sm">
              <thead>
                <tr className="border-b-2 border-ink text-xs font-black uppercase">
                  <th className="py-2 pr-3">Order & Pelanggan</th>
                  <th className="py-2 pr-3">Status</th>
                  <th className="py-2 pr-3">Pembayaran</th>
                  <th className="py-2 pr-3">Pekerjaan</th>
                  <th className="py-2 pr-3 text-right">Total / Sisa</th>
                  <th className="py-2 text-right">Aksi</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-warm-line font-bold">
                {filteredOrders.length === 0 ? (
                  <tr><td colSpan={6} className="py-8 text-center text-xs font-bold text-ink/60">Tidak ada pesanan yang cocok dengan filter.</td></tr>
                ) : (
                  filteredOrders.map((o) => (
                    <tr key={o.id} onClick={() => navigate(`/orders/${o.id}`)} className="cursor-pointer transition-colors hover:bg-mint-soft/30">
                      <td className="py-3 pr-3">
                        <div className="flex flex-wrap items-center gap-1.5 font-black">
                          {o.client_order_label && (
                            <span className="rounded border border-ink bg-lemon px-1.5 py-0.5 text-[10px] font-black leading-none">
                              {o.client_order_label}
                            </span>
                          )}
                          <span>{o.order_code} · {o.customer_name}</span>
                          {o.group_code && (
                            <span className="rounded-full border border-ink bg-lilac-soft px-1.5 py-0.5 text-[9px] font-black leading-none">
                              {o.group_code}
                            </span>
                          )}
                          {o.brand_name && <BrandBadge name={o.brand_name} color={o.brand_color} />}
                        </div>
                        <div className="text-xs text-ink/70">
                          {o.title}
                          {o.page_count ? ` · ${o.page_count} hlm` : ''}
                        </div>
                      </td>
                      <td className="py-3 pr-3">
                        <span className="rounded-full border border-ink bg-paper-muted px-2 py-0.5 text-[10px] font-black uppercase">{o.status}</span>
                        {o.needs_owner_price && <div className="mt-1 inline-block rounded border border-ink bg-lemon px-1.5 text-[9px] font-black">HARGA OWNER</div>}
                      </td>
                      <td className="py-3 pr-3">
                        <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black uppercase', o.payment_status === 'paid_full' ? 'bg-success-bg text-success' : o.payment_status === 'dp_paid' ? 'bg-lemon-soft' : 'bg-danger-bg text-danger')}>
                          {o.payment_status}
                        </span>
                      </td>
                      <td className="py-3 pr-3">
                        <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[10px] font-black uppercase">{o.job_status}</span>
                      </td>
                      <td className="py-3 pr-3 text-right">
                        <div className="font-black">{formatRupiah(o.net_amount)}</div>
                        <div className="text-[11px] text-ink/65">Sisa {formatRupiah(o.remaining_amount)}</div>
                      </td>
                      <td className="py-3 text-right" onClick={(e) => e.stopPropagation()}>
                        <button type="button" onClick={() => navigate(`/orders/${o.id}`)} className="pop-btn inline-flex items-center gap-1 bg-mint px-3 py-1 text-[11px]">
                          Kelola Detail <ArrowRight className="h-3 w-3" />
                        </button>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>

      {/* Modal: Create Order (Owner Fast-Track) */}
      {createOrderOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleCreateOrder} className="pop-card w-full max-w-lg space-y-3 p-5">
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-xl font-black">Buat Pesanan Cepat (Owner)</h2>
                <p className="text-[11px] font-bold text-ink/65">Otomatis deal & membuat invoice tanpa langkah persetujuan ulang.</p>
              </div>
              <button type="button" onClick={() => setCreateOrderOpen(false)}><X className="h-5 w-5" /></button>
            </div>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <label className="block text-[11px] font-black uppercase">
                Pelanggan
                <PopSelect
                  value={newCustId}
                  onChange={setNewCustId}
                  size="md"
                  className="mt-0.5"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Pilih pelanggan"
                  placeholder="Pilih pelanggan…"
                  options={customers.map((c) => ({ value: c.id, label: `${c.name} (${c.phone})` }))}
                />
              </label>
              <label className="block text-[11px] font-black uppercase">
                Layanan Katalog
                <PopSelect
                  value={newSvcId}
                  onChange={(sid) => {
                    setNewSvcId(sid);
                    const found = services.find((s) => s.id === sid);
                    if (found) setNewPrice(String(found.base_price));
                  }}
                  size="md"
                  className="mt-0.5"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Pilih layanan katalog"
                  placeholder="Pilih layanan…"
                  options={services.map((s) => ({
                    value: s.id,
                    label: `${s.name} (${s.is_fixed_price ? '' : 'mulai '}${formatRupiah(s.base_price)}/${s.unit})`,
                  }))}
                />
              </label>
            </div>
            <label className="block text-[11px] font-black uppercase">
              Judul Pesanan
              <input required placeholder="Mis. Pembuatan Makalah 15 halaman" value={newTitle} onChange={(e) => setNewTitle(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <div className="grid grid-cols-3 gap-2">
              <label className="text-[11px] font-black uppercase">
                Harga (Rp)
                <input required type="number" min={1} value={newPrice} onChange={(e) => setNewPrice(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <label className="text-[11px] font-black uppercase">
                Diskon (Rp)
                <input type="number" min={0} value={newDiscount} onChange={(e) => setNewDiscount(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <label className="text-[11px] font-black uppercase">
                DP %
                <input type="number" min={0} max={100} value={newInitPay === 'paid_full' ? '100' : newDP} disabled={newInitPay === 'paid_full'} onChange={(e) => setNewDP(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold disabled:opacity-60" />
              </label>
            </div>

            <div className="space-y-1.5">
              <div className="text-[11px] font-black uppercase">Status Pembayaran Awal</div>
              <div className="grid grid-cols-3 gap-1.5">
                {([
                  ['unpaid', 'Belum Bayar'],
                  ['dp_paid', 'DP Sudah Masuk'],
                  ['paid_full', 'Sudah Lunas'],
                ] as const).map(([val, lbl]) => (
                  <button
                    key={val}
                    type="button"
                    onClick={() => setNewInitPay(val)}
                    className={cn('rounded-[8px] border-2 border-ink px-2 py-1.5 text-[11px] font-black', newInitPay === val ? (val === 'unpaid' ? 'bg-lemon' : 'bg-mint') : 'bg-paper')}
                  >
                    {lbl}
                  </button>
                ))}
              </div>
              {newInitPay !== 'unpaid' && (
                <label className="block text-[11px] font-black uppercase">
                  Ref Bukti Transfer (opsional)
                  <input placeholder="Mis. BCA a.n. Budi" value={newInitRef} onChange={(e) => setNewInitRef(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
                </label>
              )}
            </div>

            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              <label className="text-[11px] font-black uppercase">
                Kode Referral (opsional)
                <input placeholder="NADIA10" value={newRef} onChange={(e) => setNewRef(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <label className="block text-[11px] font-black uppercase">
                Repeat Order (opsional)
                <PopSelect
                  value={repeatFromId}
                  onChange={setRepeatFromId}
                  size="md"
                  className="mt-0.5"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Repeat order"
                  options={[
                    { value: '', label: '— Order Baru —' },
                    ...orders.map((o) => ({ value: o.id, label: `${o.order_code} · ${o.title}` })),
                  ]}
                />
              </label>
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setCreateOrderOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" className="pop-btn bg-lemon px-4 py-1.5 text-xs">
                {newInitPay === 'unpaid' ? 'Buat & Siapkan Tagihan' : 'Buat & Aktifkan Order'}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
