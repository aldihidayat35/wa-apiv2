import React, { useEffect, useState } from 'react';
import { Copy, Check, Wallet } from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { formatDateTimeID, formatRupiah } from '../lib/utils';

interface AffiliateData {
  display_code: string;
  referral_code: string;
  balances: { pending: number; available: number; locked: number; paid_out: number };
  min_withdrawal: number;
  payout_eta_days: number;
  payout_account: { configured: boolean; bank_name: string; account_number_masked: string; account_holder: string };
  commissions: Array<{ order_code: string; classification: string; basis_amount: number; computed_amount: number; status: string; created_at: string }>;
}

export function AffiliateDashboard() {
  const { user, timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const [data, setData] = useState<AffiliateData | null>(null);
  const [copied, setCopied] = useState(false);
  const [bankName, setBankName] = useState('');
  const [accNum, setAccNum] = useState('');
  const [accHolder, setAccHolder] = useState('');
  const [wdAmount, setWdAmount] = useState('');
  const [wdList, setWdList] = useState<Array<{ id: string; amount: number; status: string; bank_name: string; account_number_masked: string; transfer_ref: string; estimated_complete_at: string }>>([]);

  const load = () => {
    const bq = brandQueryParam('?');
    apiFetch<AffiliateData>(`/api/v1/affiliate/overview${bq}`)
      .then((res) => {
        setData(res);
        setBankName(res.payout_account.bank_name || '');
        setAccHolder(res.payout_account.account_holder || '');
      })
      .catch(() => {});
    apiFetch<{ items: typeof wdList }>(`/api/v1/withdrawals${bq}`)
      .then((r) => setWdList(r.items || []))
      .catch(() => {});
  };

  const handleRequestWd = async (e: React.FormEvent) => {
    e.preventDefault();
    const amt = Math.round(Number(wdAmount));
    if (!Number.isFinite(amt) || amt <= 0) {
      toast.error('Masukkan nominal pencairan yang valid.');
      return;
    }
    try {
      await apiFetch('/api/v1/withdrawals', {
        method: 'POST',
        body: JSON.stringify({ amount: amt, idempotency_key: `UI-${Date.now()}-${amt}` }),
      });
      setWdAmount('');
      toast.success(`Pengajuan pencairan ${formatRupiah(amt)} dikirim & saldo dikunci.`);
      load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mengajukan pencairan.');
    }
  };

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeBrandId]);

  const handleCopy = () => {
    if (!data?.referral_code) return;
    navigator.clipboard?.writeText(data.referral_code);
    setCopied(true);
    setTimeout(() => setCopied(false), 1800);
  };

  const handleSaveBank = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/affiliate/payout-account', {
        method: 'PUT',
        body: JSON.stringify({ bank_name: bankName, account_number: accNum, account_holder: accHolder }),
      });
      toast.success('Rekening tujuan berhasil diperbarui.');
      setAccNum('');
      load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan rekening.');
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <div className="pop-card flex flex-wrap items-center justify-between gap-4 bg-mint p-5 sm:p-6">
        <div>
          <h1 className="text-3xl font-black text-ink">Halo, {user?.full_name}!</h1>
          <p className="mt-1 text-sm font-bold text-ink/85">Pantau komisi referral dan saldo dompet Anda (transaksi ditampilkan tersamarkan).</p>
        </div>
        {data?.referral_code && (
          <div className="rounded-[14px] border-2 border-ink bg-paper p-3 shadow-pop-sm">
            <div className="text-[11px] font-black uppercase text-ink/60">Kode Referral Anda</div>
            <div className="mt-1 flex items-center gap-2">
              <span className="text-xl font-black tracking-wide">{data.referral_code}</span>
              <button type="button" onClick={handleCopy} className="pop-btn inline-flex items-center gap-1 bg-lemon px-2.5 py-1 text-xs">
                {copied ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
                {copied ? 'Disalin' : 'Salin'}
              </button>
            </div>
          </div>
        )}
      </div>

      {/* 4 Wallet Buckets */}
      <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
        {[
          { label: 'Saldo Tersedia', value: data?.balances.available || 0, bg: 'bg-success-bg' },
          { label: 'Komisi Tertunda', value: data?.balances.pending || 0, bg: 'bg-lemon-soft' },
          { label: 'Sedang Dikunci', value: data?.balances.locked || 0, bg: 'bg-lilac-soft' },
          { label: 'Sudah Dicairkan', value: data?.balances.paid_out || 0, bg: 'bg-mint-soft' },
        ].map((b) => (
          <div key={b.label} className={`pop-card p-4 ${b.bg}`}>
            <div className="text-xs font-black uppercase tracking-wide text-ink/75">{b.label}</div>
            <div className="mt-2 text-2xl font-black text-ink">{formatRupiah(b.value)}</div>
          </div>
        ))}
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
        {/* Commission History */}
        <div className="pop-card p-5 lg:col-span-7">
          <h2 className="mb-3 text-lg font-black">Riwayat Komisi (Tersamarkan)</h2>
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead>
                <tr className="border-b-2 border-ink text-xs font-black uppercase">
                  <th className="py-2 pr-3">Order</th>
                  <th className="py-2 pr-3">Jenis</th>
                  <th className="py-2 pr-3 text-right">Dasar</th>
                  <th className="py-2 pr-3 text-right">Komisi</th>
                  <th className="py-2">Status</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-warm-line font-bold">
                {(data?.commissions || []).length === 0 ? (
                  <tr>
                    <td colSpan={5} className="py-6 text-center text-ink/60">Belum ada komisi tercatat.</td>
                  </tr>
                ) : (
                  (data?.commissions || []).map((c) => (
                    <tr key={c.order_code}>
                      <td className="py-2.5 pr-3">
                        <div className="font-black">{c.order_code}</div>
                        <div className="text-[11px] text-ink/60">{formatDateTimeID(c.created_at, timezone)}</div>
                      </td>
                      <td className="py-2.5 pr-3 capitalize">{c.classification}</td>
                      <td className="py-2.5 pr-3 text-right">{formatRupiah(c.basis_amount)}</td>
                      <td className="py-2.5 pr-3 text-right font-black text-success">{formatRupiah(c.computed_amount)}</td>
                      <td className="py-2.5">
                        <span className="rounded-full border border-ink bg-lemon-soft px-2 py-0.5 text-[11px] font-black uppercase">
                          {c.status}
                        </span>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>

        {/* Payout Account */}
        <div className="pop-card p-5 lg:col-span-5">
          <h2 className="mb-1 flex items-center gap-2 text-lg font-black">
            <Wallet className="h-5 w-5" />
            Rekening Tujuan
          </h2>
          <p className="text-xs font-bold text-ink/70">
            Min. pencairan {formatRupiah(data?.min_withdrawal || 50000)} · Estimasi {data?.payout_eta_days || 2} hari kerja.
          </p>
          {data?.payout_account.configured && (
            <div className="mt-3 rounded-[10px] border-2 border-ink bg-mint-soft/50 p-3 text-xs font-extrabold">
              {data.payout_account.bank_name} · {data.payout_account.account_number_masked} · a.n. {data.payout_account.account_holder}
            </div>
          )}
          <form onSubmit={handleSaveBank} className="mt-3 space-y-2.5">
            <input
              type="text"
              required
              placeholder="Nama Bank (mis. BCA / Mandiri)"
              value={bankName}
              onChange={(e) => setBankName(e.target.value)}
              className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold"
            />
            <input
              type="text"
              required
              placeholder="Nomor Rekening Baru"
              value={accNum}
              onChange={(e) => setAccNum(e.target.value)}
              className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold"
            />
            <input
              type="text"
              required
              placeholder="Nama Pemilik Rekening"
              value={accHolder}
              onChange={(e) => setAccHolder(e.target.value)}
              className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold"
            />
            <button type="submit" className="pop-btn h-10 w-full bg-lilac text-sm">
              Simpan Rekening Tujuan
            </button>
          </form>

          <form onSubmit={handleRequestWd} className="mt-5 border-t-2 border-warm-line pt-4 space-y-2.5">
            <h3 className="text-sm font-black">Ajukan Pencairan Saldo</h3>
            <input
              type="number"
              min={data?.min_withdrawal || 50000}
              placeholder={`Min ${formatRupiah(data?.min_withdrawal || 50000)}`}
              value={wdAmount}
              onChange={(e) => setWdAmount(e.target.value)}
              className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold"
            />
            <button type="submit" className="pop-btn h-10 w-full bg-lemon text-sm">
              Ajukan Pencairan
            </button>
          </form>

          {wdList.length > 0 && (
            <div className="mt-4 space-y-1.5">
              {wdList.map((w) => (
                <div key={w.id} className="flex items-center justify-between rounded-[8px] border border-ink bg-paper-muted px-2.5 py-1.5 text-[11px] font-bold">
                  <span>{formatRupiah(w.amount)} · {w.bank_name} {w.account_number_masked}</span>
                  <span className="uppercase font-black">{w.status}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
}
