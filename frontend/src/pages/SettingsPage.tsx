import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Download, PhoneCall, QrCode, Settings, ShieldCheck, Upload, UserPlus } from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatRupiah } from '../lib/utils';
import { useToast } from '../context/ToastContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { PopSelect } from '../components/mint/PopSelect';
import { BrandingPWACard } from '../components/settings/BrandingPWACard';
import { PageHeader } from '../components/mint/PageHeader';

interface UserRow {
  id: string;
  email: string;
  full_name: string;
  phone: string;
  role: string;
  is_active: boolean;
  skills: string[];
}

interface QRISConfig {
  configured: boolean;
  enabled: boolean;
  provider_label: string;
  static_payload: string;
  merchant_name: string;
  merchant_city: string;
  nmid: string;
  acquirer: string;
  default_caption: string;
  updated_at?: string;
}

interface OwnerCallLog {
  id: string;
  source_type: string;
  summary: string;
  status: string;
  call_id?: string;
  sent_at: string;
  called_at?: string;
  answered_at?: string;
  last_error?: string;
}

interface OwnerCallStatus {
  voip_ready: boolean;
  active_call: boolean;
  voip_message?: string;
  device_id?: string;
  recent_logs: OwnerCallLog[];
}

export function SettingsPage() {
  const { toast } = useToast();
  const { activeBrandId, activeBrand, registerUnsavedGuard } = useBrand();
  const [users, setUsers] = useState<UserRow[]>([]);
  const [email, setEmail] = useState('');
  const [fullName, setFullName] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<'worker' | 'affiliate' | 'owner'>('worker');

  // Global settings (Page 4 Owner WA number + global defaults)
  const [gOwnerWA, setGOwnerWA] = useState('');
  const [gDP, setGDP] = useState('30');
  const [gHours, setGHours] = useState('Sen-Sab 08:00-21:00 WIB');
  const [gRetries, setGRetries] = useState('1');
  const [gCallEnabled, setGCallEnabled] = useState(true);
  const [gCallDelay, setGCallDelay] = useState('10');
  const [gCallRing, setGCallRing] = useState('25');
  const [callStatus, setCallStatus] = useState<OwnerCallStatus | null>(null);
  const [callTestBusy, setCallTestBusy] = useState(false);
  const [gBusy, setGBusy] = useState(false);
  const [gDirty, setGDirty] = useState(false);

  // Dynamic QRIS settings state (per brand)
  const [qris, setQris] = useState<QRISConfig | null>(null);
  const [qProvider, setQProvider] = useState('GoPay Merchant QRIS');
  const [qPayload, setQPayload] = useState('');
  const [qCaption, setQCaption] = useState('');
  const [qEnabled, setQEnabled] = useState(false);
  const [qFile, setQFile] = useState<File | null>(null);
  const [qBusy, setQBusy] = useState(false);
  const [qTestAmt, setQTestAmt] = useState('50000');
  const [qVersion, setQVersion] = useState(Date.now());
  const qFileRef = useRef<HTMLInputElement | null>(null);

  const qrisBrandParam = activeBrandId !== 'all' ? `?brand_id=${encodeURIComponent(activeBrandId)}` : '';

  const load = useCallback(() => {
    apiFetch<{ items: UserRow[] }>('/api/v1/users')
      .then((res) => setUsers(res.items || []))
      .catch(() => {});
    apiFetch<{
      owner_wa_number: string;
      default_dp_percent: number;
      default_working_hours: string;
      escalation_max_retries: number;
      owner_call_enabled?: boolean;
      owner_call_delay_minutes?: number;
      owner_call_ring_seconds?: number;
    }>('/api/v1/settings/global')
      .then((g) => {
        setGOwnerWA(g.owner_wa_number || '');
        setGDP(String(g.default_dp_percent ?? 30));
        setGHours(g.default_working_hours || 'Sen-Sab 08:00-21:00 WIB');
        setGRetries(String(g.escalation_max_retries ?? 1));
        setGCallEnabled(g.owner_call_enabled !== false);
        setGCallDelay(String(g.owner_call_delay_minutes ?? 10));
        setGCallRing(String(g.owner_call_ring_seconds ?? 25));
        setGDirty(false);
      })
      .catch(() => {});
    apiFetch<OwnerCallStatus>('/api/v1/settings/owner-call/status')
      .then((st) => setCallStatus(st))
      .catch(() => {});
    apiFetch<QRISConfig>(`/api/v1/settings/qris${qrisBrandParam}`)
      .then((cfg) => {
        setQris(cfg);
        setQProvider(cfg.provider_label || 'GoPay Merchant QRIS');
        setQPayload(cfg.static_payload || '');
        setQCaption(cfg.default_caption || '');
        setQEnabled(Boolean(cfg.enabled));
      })
      .catch(() => {});
  }, [qrisBrandParam]);

  useEffect(() => {
    load();
  }, [load]);

  const handleSaveGlobal = async (e?: React.FormEvent) => {
    if (e) e.preventDefault();
    setGBusy(true);
    try {
      await apiFetch('/api/v1/settings/global', {
        method: 'PUT',
        body: JSON.stringify({
          owner_wa_number: gOwnerWA.trim(),
          default_dp_percent: Math.max(0, Math.min(100, Number(gDP) || 30)),
          default_working_hours: gHours.trim(),
          escalation_max_retries: Math.max(0, Math.min(3, Number(gRetries) || 1)),
          owner_call_enabled: gCallEnabled,
          owner_call_delay_minutes: Math.max(1, Math.min(120, Number(gCallDelay) || 10)),
          owner_call_ring_seconds: Math.max(10, Math.min(60, Number(gCallRing) || 25)),
        }),
      });
      setGDirty(false);
      toast.success('Pengaturan global tersimpan (tidak menimpa pilihan khusus tiap brand).');
      apiFetch<OwnerCallStatus>('/api/v1/settings/owner-call/status')
        .then((st) => setCallStatus(st))
        .catch(() => {});
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menyimpan pengaturan global.');
    } finally {
      setGBusy(false);
    }
  };

  const handleTestOwnerCall = async () => {
    if (!gOwnerWA.trim()) {
      toast.error('Isi dan simpan Nomor WhatsApp Owner terlebih dahulu.');
      return;
    }
    setCallTestBusy(true);
    try {
      const resp = await apiFetch<{ status: string; call_id?: string; ring_seconds?: number }>('/api/v1/settings/owner-call/test', {
        method: 'POST',
      });
      toast.success(`Menelepon WA Owner... otomatis ditutup dalam ${resp.ring_seconds || Number(gCallRing) || 25} detik.`);
      apiFetch<OwnerCallStatus>('/api/v1/settings/owner-call/status')
        .then((st) => setCallStatus(st))
        .catch(() => {});
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal memulai panggilan tes ke WA Owner.');
    } finally {
      setCallTestBusy(false);
    }
  };

  useEffect(() => {
    registerUnsavedGuard({
      isDirty: () => gDirty,
      onSave: async () => { await handleSaveGlobal(); },
    });
    return () => registerUnsavedGuard(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [gDirty, gOwnerWA, gDP, gHours, gRetries, gCallEnabled, gCallDelay, gCallRing]);

  const handleSaveQRIS = async (e: React.FormEvent) => {
    e.preventDefault();
    setQBusy(true);
    try {
      const fd = new FormData();
      fd.append('enabled', qEnabled ? 'true' : 'false');
      fd.append('provider_label', qProvider.trim() || 'GoPay Merchant QRIS');
      fd.append('default_caption', qCaption.trim());
      if (qFile) {
        fd.append('image', qFile);
      } else if (qPayload.trim()) {
        fd.append('static_payload', qPayload.trim());
      }
      const resp = await fetch(`/api/v1/settings/qris${qrisBrandParam}`, { method: 'PUT', credentials: 'include', body: fd });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) throw new Error(data.message || `Gagal menyimpan QRIS (HTTP ${resp.status})`);
      setQris(data as QRISConfig);
      setQPayload(data.static_payload || '');
      setQEnabled(Boolean(data.enabled));
      setQFile(null);
      if (qFileRef.current) qFileRef.current.value = '';
      setQVersion(Date.now());
      toast.success(`QRIS ${data.merchant_name || ''} berhasil disimpan${data.enabled ? ' & aktif' : ''}.`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menyimpan pengaturan QRIS.');
    } finally {
      setQBusy(false);
    }
  };

  const handleToggleActive = async (u: UserRow) => {
    try {
      await apiFetch(`/api/v1/users/${u.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ is_active: !u.is_active }),
      });
      toast.success(u.is_active ? `Akun ${u.full_name} dinonaktifkan & semua sesi dicabut.` : `Akun ${u.full_name} diaktifkan kembali.`);
      load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memperbarui akun.');
    }
  };

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/users', {
        method: 'POST',
        body: JSON.stringify({ email, full_name: fullName, password, role }),
      });
      setEmail('');
      setFullName('');
      setPassword('');
      toast.success('Akun baru berhasil dibuat.');
      load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membuat akun.');
    }
  };

  const testAmtNum = Math.max(0, Number(qTestAmt) || 0);

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <PageHeader
        icon={<Settings className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="paper"
        title="Pengaturan Bisnis & Hak Akses"
        subtitle="Atur identitas aplikasi, QRIS dinamis, dan hak akses tim."
      />

      {/* App Branding & PWA Card */}
      <BrandingPWACard />

      {/* Global Settings Card (PRD Page 3-4: Nomor WhatsApp Owner + Nilai Bawaan Global) */}
      <form onSubmit={handleSaveGlobal} className="pop-card space-y-4 p-5">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <h2 className="text-lg font-black text-ink">Pengaturan Global (Berlaku Seluruh Brand)</h2>
            <p className="text-xs font-semibold text-ink/70">
              Nomor WhatsApp Owner dipakai khusus untuk eskalasi internal AI dan <strong>tidak pernah</strong> muncul di balasan pelanggan atau daftar broadcast. Perubahan nilai bawaan tidak menimpa pengaturan khusus brand.
            </p>
          </div>
          {gDirty && <span className="rounded-full border border-ink bg-lemon px-2.5 py-0.5 text-[10px] font-black">Belum Disimpan</span>}
        </div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-4">
          <label className="block text-xs font-black sm:col-span-2">
            Nomor WhatsApp Owner (Eskalasi Internal)
            <input
              value={gOwnerWA}
              onChange={(e) => { setGOwnerWA(e.target.value); setGDirty(true); }}
              placeholder="Contoh: 081234567890"
              className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
            />
          </label>
          <label className="block text-xs font-black">
            DP Bawaan (%)
            <input
              type="number"
              min={0}
              max={100}
              value={gDP}
              onChange={(e) => { setGDP(e.target.value); setGDirty(true); }}
              className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
            />
          </label>
          <label className="block text-xs font-black">
            Retry Eskalasi Otomatis
            <input
              type="number"
              min={0}
              max={3}
              value={gRetries}
              onChange={(e) => { setGRetries(e.target.value); setGDirty(true); }}
              className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
            />
          </label>
        </div>
        <label className="block text-xs font-black">
          Jam Kerja Bawaan (untuk brand baru)
          <input
            value={gHours}
            onChange={(e) => { setGHours(e.target.value); setGDirty(true); }}
            className="pop-focus mt-1 h-9 w-full max-w-md rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
          />
        </label>

        {/* Owner Auto-Call Escalation Sub-panel */}
        <div className="space-y-3 rounded-[14px] border-2 border-ink bg-paper-muted/70 p-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <PhoneCall className="h-4 w-4 text-ink" strokeWidth={2.5} />
              <span className="text-xs font-black text-ink">Telepon Otomatis Owner (Jika Belum Dijawab)</span>
            </div>
            <span
              className={cn(
                'rounded-full border border-ink px-2.5 py-0.5 text-[10px] font-black',
                callStatus?.voip_ready ? 'bg-success-bg text-success' : 'bg-lemon text-ink'
              )}
            >
              {callStatus?.voip_ready ? 'VoIP Siap' : 'VoIP Nonaktif'}
            </span>
          </div>
          {!callStatus?.voip_ready && callStatus?.voip_message && (
            <p className="text-[11px] font-semibold text-ink/75">{callStatus.voip_message}</p>
          )}
          <label className="flex items-center gap-2 text-xs font-bold text-ink">
            <input
              type="checkbox"
              checked={gCallEnabled}
              onChange={(e) => { setGCallEnabled(e.target.checked); setGDirty(true); }}
              className="h-4 w-4 rounded border-2 border-ink accent-mint"
            />
            Telepon WA Owner otomatis jika pesan verifikasi / revisi / eskalasi belum dijawab
          </label>
          <div className="flex flex-wrap items-end gap-3">
            <label className="block text-xs font-black">
              Jeda Tunggu (menit)
              <input
                type="number"
                min={1}
                max={120}
                value={gCallDelay}
                onChange={(e) => { setGCallDelay(e.target.value); setGDirty(true); }}
                className="pop-focus mt-1 h-9 w-28 rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>
            <label className="block text-xs font-black">
              Durasi Dering Maksimal (detik)
              <input
                type="number"
                min={10}
                max={60}
                value={gCallRing}
                onChange={(e) => { setGCallRing(e.target.value); setGDirty(true); }}
                className="pop-focus mt-1 h-9 w-28 rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>
            <button
              type="button"
              onClick={handleTestOwnerCall}
              disabled={!gOwnerWA.trim() || callTestBusy}
              className="pop-btn flex h-9 items-center gap-1.5 bg-paper px-4 text-xs font-black text-ink disabled:opacity-50"
            >
              <PhoneCall className="h-3.5 w-3.5" strokeWidth={2.5} />
              {callTestBusy ? 'Menelepon…' : 'Tes Telepon Owner'}
            </button>
          </div>
          {callStatus?.recent_logs && callStatus.recent_logs.length > 0 && (
            <div className="space-y-1 border-t border-ink/15 pt-2.5">
              <div className="text-[10px] font-black uppercase tracking-wide text-ink/60">Riwayat Pengingat Telepon Terbaru</div>
              <div className="space-y-1">
                {callStatus.recent_logs.slice(0, 5).map((log) => {
                  const statusLabel =
                    log.status === 'called' ? 'Ditelepon'
                    : log.status === 'calling' ? 'Memanggil'
                    : log.status === 'answered' ? 'Dijawab'
                    : log.status === 'failed' ? 'Gagal'
                    : log.status === 'cancelled' ? 'Batal'
                    : 'Menunggu';
                  const badgeCls =
                    log.status === 'called' || log.status === 'calling' ? 'bg-mint text-ink'
                    : log.status === 'answered' ? 'bg-success-bg text-success'
                    : log.status === 'failed' ? 'bg-danger-bg text-danger'
                    : 'bg-paper text-ink/75';
                  return (
                    <div key={log.id} className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border border-ink/20 bg-paper px-2.5 py-1.5 text-[11px]">
                      <span className="truncate font-bold text-ink">{log.summary || log.source_type}</span>
                      <div className="flex items-center gap-2">
                        {log.last_error && <span className="max-w-[200px] truncate text-[10px] font-semibold text-danger" title={log.last_error}>{log.last_error}</span>}
                        <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', badgeCls)}>{statusLabel}</span>
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>
          )}
        </div>

        <button type="submit" disabled={gBusy} className="pop-btn bg-mint px-5 py-2 text-xs font-black disabled:opacity-60">
          {gBusy ? 'Menyimpan…' : 'Simpan Pengaturan Global'}
        </button>
      </form>

      {/* Dynamic QRIS Settings Card (Per Brand) */}
      <div className="pop-card p-5">
        <div className="mb-4 flex flex-wrap items-start justify-between gap-3">
          <div>
            <h2 className="flex flex-wrap items-center gap-2 text-lg font-black text-ink">
              <QrCode className="h-5 w-5" strokeWidth={2.5} />
              Pembayaran QRIS Dinamis (GoPay)
              <BrandBadge name={activeBrand ? activeBrand.name : 'Brand Utama'} color={activeBrand?.color_token || 'mint'} />
            </h2>
            <p className="text-xs font-semibold text-ink/70">
              Konversi otomatis QRIS statis menjadi QRIS dinamis ber-nominal (EMVCo + CRC-16). Konfirmasi lunas tetap manual setelah cek mutasi di GoPay Merchant.
            </p>
          </div>
          <span
            className={cn(
              'rounded-full border-2 border-ink px-3 py-0.5 text-[11px] font-black',
              qris?.configured && qris.enabled ? 'bg-success-bg text-success' : 'bg-paper-muted text-ink/70'
            )}
          >
            {qris?.configured && qris.enabled ? '● QRIS Aktif' : qris?.configured ? '● Nonaktif' : 'Belum Diatur'}
          </span>
        </div>

        <div className="grid grid-cols-1 gap-5 lg:grid-cols-12">
          <form onSubmit={handleSaveQRIS} className="space-y-3 lg:col-span-7">
            {qris?.configured && (
              <div className="rounded-[12px] border-2 border-ink bg-mint-soft px-3.5 py-2.5 text-xs font-bold">
                <div className="font-black text-ink">{qris.merchant_name || 'Merchant QRIS'}</div>
                <div className="text-ink/75">
                  NMID: <span className="font-black text-ink">{qris.nmid || '-'}</span>
                  {qris.merchant_city ? ` · ${qris.merchant_city}` : ''}
                  {qris.acquirer ? ` · ${qris.acquirer}` : ''}
                </div>
              </div>
            )}

            <label className="block text-xs font-black">
              Label Penyedia
              <input
                value={qProvider}
                onChange={(e) => setQProvider(e.target.value)}
                placeholder="GoPay Merchant QRIS"
                className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>

            <div className="rounded-[12px] border-2 border-ink bg-paper-muted p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="text-xs font-black">Unggah Gambar QRIS Statis GoPay</div>
                  <div className="text-[10px] font-bold text-ink/60">Server otomatis membaca string QRIS EMVCo dari gambar JPG/PNG/WebP.</div>
                </div>
                <input
                  ref={qFileRef}
                  type="file"
                  accept="image/*"
                  onChange={(e) => setQFile(e.target.files?.[0] || null)}
                  className="hidden"
                />
                <button
                  type="button"
                  onClick={() => qFileRef.current?.click()}
                  className="pop-btn inline-flex items-center gap-1.5 bg-mint px-3 py-1.5 text-[11px]"
                >
                  <Upload className="h-3.5 w-3.5" /> {qFile ? 'Ganti File' : 'Pilih Gambar QRIS'}
                </button>
              </div>
              {qFile && (
                <div className="mt-2 text-[11px] font-black text-success">
                  File siap diunggah: {qFile.name}
                </div>
              )}
            </div>

            <label className="block text-xs font-black">
              String QRIS Statis (Opsional — terisi otomatis dari gambar)
              <textarea
                rows={2}
                value={qPayload}
                onChange={(e) => setQPayload(e.target.value)}
                placeholder="00020101021126..."
                className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 font-mono text-[11px] font-semibold"
              />
            </label>

            <label className="block text-xs font-black">
              Caption Default WhatsApp (gunakan <code>{'{{amount}}'}</code> untuk nominal otomatis)
              <textarea
                rows={3}
                value={qCaption}
                onChange={(e) => setQCaption(e.target.value)}
                className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold"
              />
            </label>

            <label className="flex cursor-pointer items-center gap-2 text-xs font-black">
              <input
                type="checkbox"
                checked={qEnabled}
                onChange={(e) => setQEnabled(e.target.checked)}
                className="h-4 w-4 rounded border-2 border-ink accent-mint"
              />
              Aktifkan QRIS Dinamis otomatis saat kirim tagihan &amp; tombol QRIS di Chat
            </label>

            <button
              type="submit"
              disabled={qBusy}
              className="pop-btn bg-lemon px-5 py-2 text-xs disabled:opacity-60"
            >
              {qBusy ? 'Menyimpan…' : 'Simpan Pengaturan QRIS'}
            </button>
          </form>

          {/* Live Preview Tester */}
          <div className="flex flex-col justify-between rounded-[14px] border-2 border-ink bg-paper-muted p-4 lg:col-span-5">
            <div>
              <div className="text-xs font-black uppercase text-ink">Pratinjau &amp; Tes Nominal</div>
              <div className="mt-2 flex flex-wrap gap-1.5">
                {[25000, 50000, 100000, 150000].map((amt) => (
                  <button
                    key={amt}
                    type="button"
                    onClick={() => setQTestAmt(String(amt))}
                    className={cn(
                      'rounded-full border-2 border-ink px-2.5 py-0.5 text-[10px] font-black',
                      Number(qTestAmt) === amt ? 'bg-lemon shadow-pop-sm' : 'bg-paper hover:bg-lemon-soft'
                    )}
                  >
                    {formatRupiah(amt)}
                  </button>
                ))}
              </div>
              <label className="mt-2 block text-[10px] font-black uppercase text-ink/70">
                Nominal Tes (Rp)
                <input
                  type="number"
                  min={1}
                  value={qTestAmt}
                  onChange={(e) => setQTestAmt(e.target.value)}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <div className="mt-3 flex min-h-[260px] items-center justify-center rounded-[12px] border-2 border-ink bg-white p-2">
                {qris?.configured && testAmtNum >= 1 ? (
                  <img
                    src={`/api/v1/qris/image?amount=${testAmtNum}&label=${encodeURIComponent('TES NOMINAL')}&v=${qVersion}`}
                    alt={`Pratinjau QRIS ${formatRupiah(testAmtNum)}`}
                    className="max-h-[300px] w-auto object-contain"
                  />
                ) : (
                  <div className="text-center text-xs font-bold text-ink/55">
                    Unggah QRIS GoPay Anda terlebih dahulu untuk melihat pratinjau nominal otomatis.
                  </div>
                )}
              </div>
            </div>

            {qris?.configured && testAmtNum >= 1 && (
              <a
                href={`/api/v1/qris/image?amount=${testAmtNum}&label=${encodeURIComponent('TES NOMINAL')}&download=1`}
                className="pop-btn mt-3 inline-flex items-center justify-center gap-1.5 bg-paper py-1.5 text-xs"
              >
                <Download className="h-3.5 w-3.5" /> Unduh PNG Tes ({formatRupiah(testAmtNum)})
              </a>
            )}
          </div>
        </div>
      </div>

      <div className="pop-card p-5">
        <h2 className="mb-3 flex items-center gap-2 text-lg font-black">
          <ShieldCheck className="h-5 w-5" />
          Daftar Pengguna ({users.length})
        </h2>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead>
              <tr className="border-b-2 border-ink text-xs font-black uppercase">
                <th className="py-2 pr-3">Nama</th>
                <th className="py-2 pr-3">Email</th>
                <th className="py-2 pr-3">Peran</th>
                <th className="py-2 pr-3">Keahlian</th>
                <th className="py-2 pr-3">Status</th>
                <th className="py-2 text-right">Aksi</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-warm-line font-bold">
              {users.map((u) => (
                <tr key={u.id}>
                  <td className="py-2.5 pr-3 font-black">{u.full_name}</td>
                  <td className="py-2.5 pr-3 text-ink/75">{u.email}</td>
                  <td className="py-2.5 pr-3">
                    <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[11px] font-black uppercase">{u.role}</span>
                  </td>
                  <td className="py-2.5 pr-3">
                    <div className="flex flex-wrap gap-1">
                      {(u.skills || []).map((sk) => (
                        <span key={sk} className="rounded border border-ink bg-mint-soft px-1.5 py-0.5 text-[10px] font-black">{sk}</span>
                      ))}
                    </div>
                  </td>
                  <td className="py-2.5 pr-3">
                    <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[11px] font-black', u.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger')}>
                      {u.is_active ? 'Aktif' : 'Nonaktif'}
                    </span>
                  </td>
                  <td className="py-2.5 text-right">
                    <button
                      type="button"
                      onClick={() => handleToggleActive(u)}
                      className="pop-btn bg-paper-muted px-3 py-1 text-xs"
                    >
                      {u.is_active ? 'Nonaktifkan' : 'Aktifkan'}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <form onSubmit={handleCreate} className="pop-card p-5">
        <h2 className="mb-3 flex items-center gap-2 text-lg font-black">
          <UserPlus className="h-5 w-5" />
          Tambah Akun Baru
        </h2>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <input required placeholder="Nama lengkap" value={fullName} onChange={(e) => setFullName(e.target.value)} className="pop-focus h-10 rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
          <input required type="email" placeholder="Email" value={email} onChange={(e) => setEmail(e.target.value)} className="pop-focus h-10 rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
          <input required type="password" minLength={8} placeholder="Kata sandi (min 8)" value={password} onChange={(e) => setPassword(e.target.value)} className="pop-focus h-10 rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
          <PopSelect
            value={role}
            onChange={(v) => setRole(v as 'worker' | 'affiliate' | 'owner')}
            size="lg"
            ariaLabel="Peran akun"
            options={[
              { value: 'worker', label: 'Worker' },
              { value: 'affiliate', label: 'Afiliasi' },
              { value: 'owner', label: 'Owner' },
            ]}
          />
        </div>
        <button type="submit" className="pop-btn mt-3 bg-lemon px-5 py-2 text-sm">
          Buat Akun
        </button>
      </form>
    </div>
  );
}
