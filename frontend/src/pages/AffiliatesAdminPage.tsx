import React, { useCallback, useEffect, useState } from 'react';
import { Link2, Percent, Plus, Wallet, X } from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID, formatRupiah } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';

interface AffRow {
  id: string;
  display_code: string;
  full_name: string;
  email: string;
  referral_code: string;
  pending: number;
  available: number;
  locked: number;
  paid_out: number;
}

interface WdRow {
  id: string;
  affiliate_name: string;
  amount: number;
  status: string;
  bank_name: string;
  account_number_masked: string;
  account_holder: string;
  transfer_ref: string;
  rejection_reason: string;
  created_at: string;
}

interface RuleRow {
  id: string;
  version: number;
  first_order_rate_bps: number;
  first_order_cap: number;
  repeat_order_rate_bps: number;
  repeat_order_cap: number;
  basis: string;
  min_withdrawal: number;
  payout_eta_days: number;
  is_active: boolean;
}

export function AffiliatesAdminPage() {
  const { timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const [affs, setAffs] = useState<AffRow[]>([]);
  const [wds, setWds] = useState<WdRow[]>([]);
  const [rules, setRules] = useState<RuleRow[]>([]);
  const [refInput, setRefInput] = useState<Record<string, string>>({});

  // Add affiliate modal
  const [addOpen, setAddOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [newEmail, setNewEmail] = useState('');
  const [newPhone, setNewPhone] = useState('');
  const [newPass, setNewPass] = useState('');
  const [newCode, setNewCode] = useState('');

  // Rule form
  const [firstPct, setFirstPct] = useState('10');
  const [firstCap, setFirstCap] = useState('50000');
  const [repeatPct, setRepeatPct] = useState('5');
  const [repeatCap, setRepeatCap] = useState('25000');
  const [basis, setBasis] = useState<'after_discount' | 'before_discount'>('after_discount');
  const [minWd, setMinWd] = useState('50000');
  const [etaDays, setEtaDays] = useState('2');

  const load = useCallback(async () => {
    const bq = brandQueryParam('?');
    const [a, w, r] = await Promise.all([
      apiFetch<{ items: AffRow[] }>(`/api/v1/affiliates${bq}`),
      apiFetch<{ items: WdRow[] }>(`/api/v1/withdrawals${bq}`),
      apiFetch<{ items: RuleRow[] }>(`/api/v1/affiliates/rules${bq}`),
    ]);
    setAffs(a.items || []);
    setWds(w.items || []);
    setRules(r.items || []);
    const act = (r.items || []).find((it) => it.is_active) || r.items?.[0];
    if (act) {
      setFirstPct(String(act.first_order_rate_bps / 100));
      setFirstCap(String(act.first_order_cap));
      setRepeatPct(String(act.repeat_order_rate_bps / 100));
      setRepeatCap(String(act.repeat_order_cap));
      setBasis(act.basis === 'before_discount' ? 'before_discount' : 'after_discount');
      setMinWd(String(act.min_withdrawal));
      setEtaDays(String(act.payout_eta_days));
    }
  }, [brandQueryParam]);

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  const handleCreateAffiliate = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/affiliates', {
        method: 'POST',
        body: JSON.stringify({
          full_name: newName,
          email: newEmail,
          phone: newPhone,
          password: newPass,
          referral_code: newCode,
        }),
      });
      setAddOpen(false);
      setNewName(''); setNewEmail(''); setNewPhone(''); setNewPass(''); setNewCode('');
      toast.success('Akun afiliasi & kode referral baru berhasil dibuat.');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menambah afiliasi.');
    }
  };

  const handleSaveRule = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/affiliates/rules', {
        method: 'POST',
        body: JSON.stringify({
          first_order_rate_bps: Math.round((Number(firstPct) || 0) * 100),
          first_order_cap: Number(firstCap) || 0,
          repeat_order_rate_bps: Math.round((Number(repeatPct) || 0) * 100),
          repeat_order_cap: Number(repeatCap) || 0,
          basis,
          min_withdrawal: Number(minWd) || 0,
          point_conversion_rate: 1,
          payout_eta_days: Number(etaDays) || 2,
        }),
      });
      toast.success('Versi baru aturan komisi diterbitkan (hanya berlaku untuk transaksi baru).');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan aturan komisi.');
    }
  };

  const processWd = async (id: string, action: 'succeed' | 'reject') => {
    try {
      await apiFetch(`/api/v1/withdrawals/${id}/process`, {
        method: 'POST',
        body: JSON.stringify(
          action === 'succeed'
            ? { action, transfer_ref: refInput[id] || 'TRF-MANUAL-OK' }
            : { action, reason: 'Ditolak saat verifikasi rekening' }
        ),
      });
      toast.success(action === 'succeed' ? 'Pencairan ditandai berhasil (idempoten).' : 'Pencairan ditolak & saldo dikembalikan.');
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memproses pencairan.');
    }
  };

  const activeRule = rules.find((r) => r.is_active);

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-black text-ink"><Link2 className="h-6 w-6" /> Afiliasi, Komisi & Pencairan</h1>
          <p className="text-sm font-semibold text-ink/70">Kelola akun & kode referral, aturan komisi berversi, 4 bucket saldo ledger, dan transfer manual idempoten.</p>
        </div>
        <button type="button" onClick={() => setAddOpen(true)} className="pop-btn inline-flex items-center gap-1 bg-lemon px-4 py-2 text-xs">
          <Plus className="h-4 w-4" /> Tambah Afiliasi
        </button>
      </div>

      {/* Commission Rule Form */}
      <form onSubmit={handleSaveRule} className="pop-card space-y-3 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-lg font-black"><Percent className="h-5 w-5" /> Aturan Komisi Berversi</h2>
          {activeRule && (
            <span className="rounded-full border border-ink bg-mint-soft px-2.5 py-0.5 text-[10px] font-black">
              Aktif: v{activeRule.version} · Pertama {activeRule.first_order_rate_bps / 100}% (maks {formatRupiah(activeRule.first_order_cap)}) · Ulang {activeRule.repeat_order_rate_bps / 100}% (maks {formatRupiah(activeRule.repeat_order_cap)})
            </span>
          )}
        </div>
        <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-4 lg:grid-cols-7">
          <label className="text-[10px] font-black uppercase">
            Order Pertama (%)
            <input type="number" step="0.5" min={0} max={100} value={firstPct} onChange={(e) => setFirstPct(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <label className="text-[10px] font-black uppercase">
            Batas Pertama (Rp)
            <input type="number" min={0} value={firstCap} onChange={(e) => setFirstCap(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <label className="text-[10px] font-black uppercase">
            Repeat (%)
            <input type="number" step="0.5" min={0} max={100} value={repeatPct} onChange={(e) => setRepeatPct(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <label className="text-[10px] font-black uppercase">
            Batas Repeat (Rp)
            <input type="number" min={0} value={repeatCap} onChange={(e) => setRepeatCap(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <label className="block text-[10px] font-black uppercase">
            Dasar Hitung
            <PopSelect
              value={basis}
              onChange={(v) => setBasis(v as typeof basis)}
              size="md"
              className="mt-0.5"
              buttonClassName="rounded-[8px]"
              ariaLabel="Dasar hitung komisi"
              options={[
                { value: 'after_discount', label: 'Setelah Diskon' },
                { value: 'before_discount', label: 'Sebelum Diskon' },
              ]}
            />
          </label>
          <label className="text-[10px] font-black uppercase">
            Min. Cair (Rp)
            <input type="number" min={0} value={minWd} onChange={(e) => setMinWd(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <label className="text-[10px] font-black uppercase">
            ETA (hari)
            <input type="number" min={1} value={etaDays} onChange={(e) => setEtaDays(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
        </div>
        <div className="flex justify-end">
          <button type="submit" className="pop-btn bg-mint px-4 py-1.5 text-xs">Terbitkan Versi Aturan Baru</button>
        </div>
      </form>

      <div className="pop-card overflow-x-auto p-5">
        <h2 className="mb-3 text-lg font-black">Daftar Afiliasi ({affs.length})</h2>
        <table className="w-full min-w-[700px] text-left text-sm">
          <thead>
            <tr className="border-b-2 border-ink text-xs font-black uppercase">
              <th className="py-2 pr-3">Afiliasi</th>
              <th className="py-2 pr-3">Kode</th>
              <th className="py-2 pr-3 text-right">Tertunda</th>
              <th className="py-2 pr-3 text-right">Tersedia</th>
              <th className="py-2 pr-3 text-right">Dikunci</th>
              <th className="py-2 text-right">Dicairkan</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-warm-line font-bold">
            {affs.map((a) => (
              <tr key={a.id}>
                <td className="py-2.5 pr-3">
                  <div className="font-black">{a.full_name}</div>
                  <div className="text-[11px] text-ink/65">{a.email}</div>
                </td>
                <td className="py-2.5 pr-3"><span className="rounded border border-ink bg-lemon-soft px-2 py-0.5 text-xs font-black">{a.referral_code || a.display_code}</span></td>
                <td className="py-2.5 pr-3 text-right">{formatRupiah(a.pending)}</td>
                <td className="py-2.5 pr-3 text-right font-black text-success">{formatRupiah(a.available)}</td>
                <td className="py-2.5 pr-3 text-right">{formatRupiah(a.locked)}</td>
                <td className="py-2.5 text-right">{formatRupiah(a.paid_out)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      <div className="pop-card overflow-x-auto p-5">
        <h2 className="mb-3 flex items-center gap-2 text-lg font-black"><Wallet className="h-5 w-5" /> Antrean Pencairan Manual ({wds.length})</h2>
        {wds.length === 0 ? (
          <p className="py-6 text-center text-sm font-bold text-ink/60">Belum ada pengajuan pencairan.</p>
        ) : (
          <table className="w-full min-w-[740px] text-left text-sm">
            <thead>
              <tr className="border-b-2 border-ink text-xs font-black uppercase">
                <th className="py-2 pr-3">Afiliasi</th>
                <th className="py-2 pr-3">Rekening Snapshot</th>
                <th className="py-2 pr-3 text-right">Nominal</th>
                <th className="py-2 pr-3">Status</th>
                <th className="py-2 text-right">Proses Owner</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-warm-line font-bold">
              {wds.map((w) => (
                <tr key={w.id}>
                  <td className="py-2.5 pr-3">
                    <div className="font-black">{w.affiliate_name}</div>
                    <div className="text-[11px] text-ink/60">{formatDateTimeID(w.created_at, timezone)}</div>
                  </td>
                  <td className="py-2.5 pr-3 text-xs">{w.bank_name} · {w.account_number_masked} ({w.account_holder})</td>
                  <td className="py-2.5 pr-3 text-right font-black">{formatRupiah(w.amount)}</td>
                  <td className="py-2.5 pr-3">
                    <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black uppercase', w.status === 'succeeded' ? 'bg-success-bg text-success' : w.status === 'rejected' ? 'bg-danger-bg text-danger' : 'bg-lemon-soft')}>
                      {w.status}
                    </span>
                  </td>
                  <td className="py-2.5 text-right">
                    {w.status === 'requested' || w.status === 'processing' ? (
                      <div className="inline-flex items-center gap-1.5">
                        <input
                          aria-label="Referensi bukti transfer"
                          placeholder="Ref transfer"
                          value={refInput[w.id] || ''}
                          onChange={(e) => setRefInput((p) => ({ ...p, [w.id]: e.target.value }))}
                          className="h-8 w-32 rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold"
                        />
                        <button type="button" onClick={() => processWd(w.id, 'succeed')} className="pop-btn bg-mint px-2.5 py-1 text-[11px]">Berhasil</button>
                        <button type="button" onClick={() => processWd(w.id, 'reject')} className="pop-btn bg-danger-bg px-2.5 py-1 text-[11px] text-danger">Tolak</button>
                      </div>
                    ) : (
                      <span className="text-xs text-ink/60">{w.transfer_ref || w.rejection_reason}</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      {/* Add Affiliate Modal */}
      {addOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleCreateAffiliate} className="pop-card w-full max-w-md space-y-2.5 p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">Tambah Afiliasi Baru</h2>
              <button type="button" onClick={() => setAddOpen(false)}><X className="h-5 w-5" /></button>
            </div>
            <label className="block text-[11px] font-black uppercase">
              Nama Lengkap
              <input required value={newName} onChange={(e) => setNewName(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Email Login
              <input required type="email" value={newEmail} onChange={(e) => setNewEmail(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Nomor HP (opsional)
              <input value={newPhone} onChange={(e) => setNewPhone(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Kata Sandi (min 8 karakter)
              <input required minLength={8} type="password" value={newPass} onChange={(e) => setNewPass(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Kode Referral Unik
              <input required placeholder="Mis. ALDI10" value={newCode} onChange={(e) => setNewCode(e.target.value.toUpperCase())} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setAddOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Afiliasi</button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
