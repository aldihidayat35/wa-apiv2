import { useCallback, useEffect, useState } from 'react';
import {
  CheckCircle2,
  KeyRound,
  LogOut,
  Plus,
  QrCode,
  RefreshCw,
  Search,
  Smartphone,
  Trash2,
  Webhook,
  X,
} from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID } from '../lib/utils';
import { PopSelect } from '../components/mint/PopSelect';

interface GowaDevice {
  id: string;
  phone_number: string;
  display_name: string;
  state: string;
  jid: string;
  created_at: string;
  webhook_url: string;
  webhook_events: string;
  webhook_synced: boolean;
  is_default: boolean;
  template_package_id?: string;
  template_package_name?: string;
  ai_agent_id?: string;
  ai_agent_name?: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
}

export function IntegrationsPage() {
  const { gateway, setGateway, timezone } = useAuth();
  const { brands, activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const [devices, setDevices] = useState<GowaDevice[]>([]);
  const [webhookTarget, setWebhookTarget] = useState('');
  const [baseUrl, setBaseUrl] = useState('');
  const [newDeviceId, setNewDeviceId] = useState('');
  const [busy, setBusy] = useState(false);

  // QR modal
  const [qrModal, setQrModal] = useState<{ deviceId: string; url: string; duration?: number } | null>(null);
  // Pairing code modal
  const [pairModal, setPairModal] = useState<{ deviceId: string; phone: string; code: string } | null>(null);

  // Check WA Number & Profile
  const [checkDevice, setCheckDevice] = useState('');
  const [checkPhone, setCheckPhone] = useState('');
  const [checkResult, setCheckResult] = useState<string>('');
  const [pushName, setPushName] = useState('');
  const [aboutText, setAboutText] = useState('');

  const load = useCallback(async () => {
    try {
      const res = await apiFetch<{ mode: string; base_url?: string; webhook_target: string; items: GowaDevice[] }>(`/api/v1/gowa/devices${brandQueryParam('?')}`);
      setDevices(res.items || []);
      setWebhookTarget(res.webhook_target || '');
      setBaseUrl(res.base_url || '');
      if (!checkDevice && res.items?.length) setCheckDevice(res.items[0].id);
      const h = await apiFetch<{ gateway: typeof gateway }>('/api/v1/system/health');
      if (h.gateway) setGateway(h.gateway);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat daftar sesi GOWA.');
    }
  }, [checkDevice, setGateway, toast, brandQueryParam]);

  const handleAssignBrand = async (deviceId: string, brandId: string) => {
    try {
      const res = await apiFetch<{ brand_name: string; brand_color: string; ai_agent_id: string; ai_agent_name: string }>(
        `/api/v1/gowa/devices/${encodeURIComponent(deviceId)}/brand`,
        { method: 'PUT', body: JSON.stringify({ brand_id: brandId }) }
      );
      setDevices((prev) =>
        prev.map((d) =>
          d.id === deviceId
            ? { ...d, brand_id: brandId, brand_name: res.brand_name, brand_color: res.brand_color, ai_agent_id: res.ai_agent_id, ai_agent_name: res.ai_agent_name }
            : d
        )
      );
      toast.success(`Sesi "${deviceId}" dihubungkan ke Brand "${res.brand_name}" (AI Agent & Template tersinkron otomatis).`);
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menetapkan brand sesi.');
    }
  };

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  // Poll QR modal status every 3s until logged_in
  useEffect(() => {
    if (!qrModal) return;
    const timer = setInterval(async () => {
      try {
        const st = await apiFetch<{ results?: { is_logged_in?: boolean } }>(`/api/v1/gowa/devices/${encodeURIComponent(qrModal.deviceId)}/status`);
        if (st.results?.is_logged_in) {
          setQrModal(null);
          toast.success(`Sesi "${qrModal.deviceId}" berhasil terhubung ke WhatsApp!`);
          void load();
        }
      } catch {
        // ignore poll error
      }
    }, 3000);
    return () => clearInterval(timer);
  }, [qrModal, load, toast]);

  const handleAddDevice = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!newDeviceId.trim()) return;
    setBusy(true);
    try {
      await apiFetch('/api/v1/gowa/devices', { method: 'POST', body: JSON.stringify({ device_id: newDeviceId.trim() }) });
      toast.success(`Sesi "${newDeviceId.trim()}" dibuat & webhook otomatis disinkronkan.`);
      setNewDeviceId('');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menambah sesi.');
    } finally {
      setBusy(false);
    }
  };

  const handleOpenQR = async (id: string) => {
    setBusy(true);
    try {
      const res = await apiFetch<{ results?: { qr_proxy_url?: string; qr_duration?: number } }>(`/api/v1/gowa/devices/${encodeURIComponent(id)}/login`);
      if (res.results?.qr_proxy_url) {
        setQrModal({ deviceId: id, url: res.results.qr_proxy_url + '&t=' + Date.now(), duration: res.results.qr_duration });
      } else {
        toast.info(`Sesi "${id}" mungkin sudah terhubung atau QR belum tersedia.`);
      }
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mengambil QR code.');
    } finally {
      setBusy(false);
    }
  };

  const handleRequestPairCode = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pairModal) return;
    setBusy(true);
    try {
      const res = await apiFetch<{ results?: { pair_code?: string; code?: string } }>(
        `/api/v1/gowa/devices/${encodeURIComponent(pairModal.deviceId)}/login/code`,
        { method: 'POST', body: JSON.stringify({ phone: pairModal.phone.trim() }) }
      );
      setPairModal({ ...pairModal, code: res.results?.pair_code || res.results?.code || JSON.stringify(res.results) });
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membuat pairing code.');
    } finally {
      setBusy(false);
    }
  };

  const handleSyncWebhook = async (id: string) => {
    setBusy(true);
    try {
      await apiFetch(`/api/v1/gowa/devices/${encodeURIComponent(id)}/webhook/sync`, { method: 'POST' });
      toast.success(`Webhook sesi "${id}" berhasil diarahkan ke ${webhookTarget}.`);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyinkronkan webhook.');
    } finally {
      setBusy(false);
    }
  };

  const handleReconnect = async (id: string) => {
    setBusy(true);
    try {
      await apiFetch(`/api/v1/gowa/devices/${encodeURIComponent(id)}/reconnect`, { method: 'POST' });
      toast.info(`Permintaan reconnect dikirim untuk sesi "${id}".`);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal reconnect.');
    } finally {
      setBusy(false);
    }
  };

  const handleLogout = async (id: string) => {
    if (!window.confirm(`Yakin ingin logout sesi WhatsApp "${id}"? Anda perlu scan QR ulang nanti.`)) return;
    setBusy(true);
    try {
      await apiFetch(`/api/v1/gowa/devices/${encodeURIComponent(id)}/logout`, { method: 'POST' });
      toast.success(`Sesi "${id}" telah logout.`);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal logout sesi.');
    } finally {
      setBusy(false);
    }
  };

  const handleDelete = async (id: string) => {
    if (!window.confirm(`Hapus permanen slot sesi "${id}" dari GOWA?`)) return;
    setBusy(true);
    try {
      await apiFetch(`/api/v1/gowa/devices/${encodeURIComponent(id)}`, { method: 'DELETE' });
      toast.success(`Sesi "${id}" dihapus.`);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menghapus sesi.');
    } finally {
      setBusy(false);
    }
  };

  const handleCheckNumber = async (e: React.FormEvent) => {
    e.preventDefault();
    setCheckResult('');
    try {
      const res = await apiFetch<{ results?: { is_on_whatsapp?: boolean; jid?: string } }>(
        `/api/v1/gowa/user/check?device_id=${encodeURIComponent(checkDevice)}&phone=${encodeURIComponent(checkPhone)}`
      );
      setCheckResult(
        res.results?.is_on_whatsapp
          ? `Terdaftar di WhatsApp (${res.results.jid || checkPhone})`
          : 'Nomor tidak terdaftar di WhatsApp.'
      );
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal memeriksa nomor.');
    }
  };

  const handleUpdateProfile = async (type: 'pushname' | 'about') => {
    try {
      await apiFetch(`/api/v1/gowa/user/${type}`, {
        method: 'POST',
        body: JSON.stringify(type === 'pushname' ? { device_id: checkDevice, pushname: pushName } : { device_id: checkDevice, about: aboutText }),
      });
      toast.success(type === 'pushname' ? 'Nama profil WA berhasil diperbarui.' : 'Bio / About WA berhasil diperbarui.');
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal memperbarui profil.');
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-black text-ink">Manajemen Sesi & Integrasi GOWA</h1>
          <p className="text-sm font-semibold text-ink/70">
            Seluruh sesi WhatsApp dikelola langsung di sini tanpa perlu membuka halaman GOWA.
            {baseUrl && <span className="ml-1 font-extrabold text-ink">({baseUrl})</span>}
          </p>
        </div>
        <button type="button" disabled={busy} onClick={load} className="pop-btn inline-flex items-center gap-1.5 bg-paper px-3.5 py-2 text-xs">
          <RefreshCw className="h-4 w-4" /> Segarkan Sesi
        </button>
      </div>

      {/* Add new session */}
      <form onSubmit={handleAddDevice} className="pop-card flex flex-wrap items-end gap-3 p-4">
        <div className="min-w-[220px] flex-1">
          <label className="mb-1 block text-xs font-black uppercase">Tambah Slot Sesi Baru</label>
          <input
            value={newDeviceId}
            onChange={(e) => setNewDeviceId(e.target.value)}
            placeholder="Contoh: cs-utama atau marketing-2"
            className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold"
          />
        </div>
        <button type="submit" disabled={busy} className="pop-btn inline-flex h-10 items-center gap-1.5 bg-lemon px-4 text-xs">
          <Plus className="h-4 w-4" /> Tambah & Hubungkan Webhook
        </button>
      </form>

      {/* Session Cards */}
      <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
        {devices.length === 0 ? (
          <div className="pop-card col-span-full p-8 text-center text-sm font-bold text-ink/65">
            Belum ada sesi terdaftar di GOWA. Tambahkan sesi baru di atas.
          </div>
        ) : (
          devices.map((d) => {
            const connected = d.state === 'logged_in' || d.state === 'connected';
            return (
              <div key={d.id} className="pop-card flex flex-col justify-between p-5">
                <div>
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-3">
                      <span className={cn('flex h-11 w-11 items-center justify-center rounded-[12px] border-2 border-ink', connected ? 'bg-mint' : 'bg-paper-muted')}>
                        <Smartphone className="h-5 w-5" strokeWidth={2.5} />
                      </span>
                      <div>
                        <div className="flex items-center gap-2">
                          <h2 className="text-lg font-black">{d.display_name || d.id}</h2>
                          <span className="rounded border border-ink bg-lilac-soft px-1.5 py-0.5 text-[10px] font-black">{d.id}</span>
                          {d.is_default && <span className="rounded border border-ink bg-lemon px-1.5 py-0.5 text-[10px] font-black">UTAMA</span>}
                        </div>
                        <div className="text-xs font-bold text-ink/70">{d.phone_number ? `+${d.phone_number.replace(/^\+/, '')}` : 'Belum pairing'}</div>
                      </div>
                    </div>
                    <span className={cn('rounded-full border-2 border-ink px-2.5 py-0.5 text-[11px] font-black', connected ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger')}>
                      {connected ? '● Terhubung' : `● ${d.state || 'terputus'}`}
                    </span>
                  </div>

                  <div className="mt-3 rounded-[10px] border-2 border-ink/20 bg-paper-muted px-3 py-2 text-[11px] font-bold">
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1">
                        <Webhook className="h-3.5 w-3.5" /> Webhook Real-Time
                      </span>
                      {d.webhook_synced ? (
                        <span className="inline-flex items-center gap-1 text-success font-black"><CheckCircle2 className="h-3.5 w-3.5" /> Terhubung</span>
                      ) : (
                        <span className="text-danger font-black">Belum Sinkron</span>
                      )}
                    </div>
                    <div className="mt-0.5 truncate text-ink/65">{d.webhook_url || 'Kosong'}</div>
                    {d.created_at && <div className="mt-0.5 text-ink/55">Dibuat: {formatDateTimeID(d.created_at, timezone)} WIB</div>}
                  </div>

                  {brands.length > 0 && (
                    <div className="mt-3 rounded-[10px] border-2 border-ink/20 bg-paper-muted/60 p-2.5">
                      <div className="mb-1 flex items-center justify-between gap-2">
                        <label className="block text-[10px] font-black uppercase text-ink/75">
                          Brand Terhubung (Auto-sinkron Template & AI Agent)
                        </label>
                        {d.brand_name && <BrandBadge name={d.brand_name} color={d.brand_color} />}
                      </div>
                      <PopSelect
                        value={d.brand_id || brands[0].id}
                        onChange={(bid) => void handleAssignBrand(d.id, bid)}
                        size="sm"
                        ariaLabel={`Brand untuk sesi ${d.id}`}
                        options={brands.map((b) => ({
                          value: b.id,
                          label: b.name,
                        }))}
                      />
                      <p className="mt-1 text-[10px] font-semibold text-ink/60">
                        Satu brand dapat memiliki beberapa nomor WA. AI Agent: <strong>{d.ai_agent_name || d.brand_name || '-'}</strong>.
                      </p>
                    </div>
                  )}
                </div>

                <div className="mt-4 flex flex-wrap gap-2">
                  {!connected && (
                    <>
                      <button type="button" disabled={busy} onClick={() => handleOpenQR(d.id)} className="pop-btn inline-flex items-center gap-1 bg-mint px-3 py-1.5 text-xs">
                        <QrCode className="h-3.5 w-3.5" /> Scan QR
                      </button>
                      <button type="button" disabled={busy} onClick={() => setPairModal({ deviceId: d.id, phone: '', code: '' })} className="pop-btn inline-flex items-center gap-1 bg-lemon px-3 py-1.5 text-xs">
                        <KeyRound className="h-3.5 w-3.5" /> Pairing Code
                      </button>
                    </>
                  )}
                  <button type="button" disabled={busy} onClick={() => handleSyncWebhook(d.id)} className="pop-btn inline-flex items-center gap-1 bg-lilac px-3 py-1.5 text-xs">
                    <Webhook className="h-3.5 w-3.5" /> Sinkron Webhook
                  </button>
                  <button type="button" disabled={busy} onClick={() => handleReconnect(d.id)} className="pop-btn inline-flex items-center gap-1 bg-paper px-3 py-1.5 text-xs">
                    <RefreshCw className="h-3.5 w-3.5" /> Reconnect
                  </button>
                  {connected && (
                    <button type="button" disabled={busy} onClick={() => handleLogout(d.id)} className="pop-btn inline-flex items-center gap-1 bg-danger-bg px-3 py-1.5 text-xs text-danger">
                      <LogOut className="h-3.5 w-3.5" /> Logout
                    </button>
                  )}
                  <button type="button" disabled={busy} onClick={() => handleDelete(d.id)} className="pop-btn inline-flex items-center gap-1 bg-paper-muted px-2.5 py-1.5 text-xs text-danger" aria-label={`Hapus sesi ${d.id}`}>
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            );
          })
        )}
      </div>

      {/* Check Number & Profile Tools */}
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <form onSubmit={handleCheckNumber} className="pop-card space-y-3 p-5">
          <h2 className="flex items-center gap-2 text-lg font-black"><Search className="h-5 w-5" /> Cek Nomor WhatsApp</h2>
          <div className="flex gap-2">
            <PopSelect
              value={checkDevice}
              onChange={setCheckDevice}
              size="lg"
              className="w-32 shrink-0"
              ariaLabel="Pilih sesi WhatsApp"
              options={devices.map((d) => ({ value: d.id, label: d.id }))}
            />
            <input required value={checkPhone} onChange={(e) => setCheckPhone(e.target.value)} placeholder="6281234567890" className="pop-focus h-10 flex-1 rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
            <button type="submit" className="pop-btn bg-mint px-4 text-xs">Cek</button>
          </div>
          {checkResult && <div className="rounded-[10px] border-2 border-ink bg-paper-muted px-3 py-2 text-xs font-extrabold">{checkResult}</div>}
        </form>

        <div className="pop-card space-y-3 p-5">
          <h2 className="text-lg font-black">Profil WhatsApp ({checkDevice || '-'})</h2>
          <div className="flex gap-2">
            <input value={pushName} onChange={(e) => setPushName(e.target.value)} placeholder="Nama tampilan baru" className="pop-focus h-10 flex-1 rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
            <button type="button" onClick={() => handleUpdateProfile('pushname')} className="pop-btn bg-lemon px-3 text-xs">Ubah Nama</button>
          </div>
          <div className="flex gap-2">
            <input value={aboutText} onChange={(e) => setAboutText(e.target.value)} placeholder="Status Bio / About baru" className="pop-focus h-10 flex-1 rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
            <button type="button" onClick={() => handleUpdateProfile('about')} className="pop-btn bg-lilac px-3 text-xs">Ubah Bio</button>
          </div>
        </div>
      </div>

      {/* QR Modal */}
      {qrModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/50 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-sm p-5 text-center">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">Scan QR · {qrModal.deviceId}</h3>
              <button type="button" onClick={() => setQrModal(null)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <img src={qrModal.url} alt="QR Code WhatsApp" className="mx-auto my-4 h-60 w-60 rounded-[12px] border-2 border-ink bg-white p-2 object-contain" />
            <p className="text-xs font-bold text-ink/75">Buka WhatsApp di HP → Perangkat Tertaut → Tautkan Perangkat. Menunggu pairing…</p>
          </div>
        </div>
      )}

      {/* Pairing Code Modal */}
      {pairModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/50 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-sm p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">Pairing Code · {pairModal.deviceId}</h3>
              <button type="button" onClick={() => setPairModal(null)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <form onSubmit={handleRequestPairCode} className="mt-4 space-y-3">
              <input required value={pairModal.phone} onChange={(e) => setPairModal({ ...pairModal, phone: e.target.value })} placeholder="6281234567890" className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-bold" />
              <button type="submit" disabled={busy} className="pop-btn h-10 w-full bg-lemon text-xs">Buat Kode Pairing</button>
            </form>
            {pairModal.code && (
              <div className="mt-4 rounded-[12px] border-2 border-ink bg-mint-soft p-3 text-center">
                <div className="text-[11px] font-bold uppercase">Masukkan di WhatsApp HP</div>
                <div className="mt-1 text-2xl font-black tracking-widest">{pairModal.code}</div>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
