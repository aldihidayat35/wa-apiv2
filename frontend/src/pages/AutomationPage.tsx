import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  AlertTriangle,
  ArrowRight,
  BarChart3,
  CalendarClock,
  CheckCircle2,
  Copy,
  Cpu,
  GraduationCap,
  PlugZap,
  Plus,
  Power,
  RefreshCw,
  Settings2,
  Sparkles,
  Terminal,
  Trash2,
  X,
  XCircle,
} from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';
import { PageHeader } from '../components/mint/PageHeader';

interface AISettings {
  ai_global_enabled: boolean;
  ai_mode: 'simulator' | 'live';
  ai_base_url: string;
  ai_model: string;
  ai_reasoning_effort: 'auto' | 'low' | 'medium' | 'high';
  smart_debounce_enabled: boolean;
  debounce_seconds: number;
  incomplete_detect_enabled: boolean;
  incomplete_extra_seconds: number;
  draft_auto_expire_enabled: boolean;
  draft_auto_expire_hours: number;
  ai_api_key_set: boolean;
  ai_api_key_masked: string;
  saved_models_count?: number;
  default_model_name?: string;
  custom_feature_routes_count?: number;
}

interface AIConnectionResult {
  ok: boolean;
  provider?: string;
  base_url?: string;
  model?: string;
  resolved_model?: string;
  reply?: string;
  latency_ms?: number;
  tokens_in?: number;
  tokens_out?: number;
  cost_idr?: number;
  balance_usd?: number;
  spend_usd?: number;
  max_budget_usd?: number;
  http_status?: number;
  error?: string;
  message?: string;
}

interface ScheduleRow {
  id: string;
  order_id: string | null;
  schedule_type: string;
  payload: { message?: string };
  run_at: string;
  recurrence: string;
  status: string;
  cancel_reason: string;
}

const GLM_PRESETS = [
  { id: 'glm-5.3-flash', label: 'glm-5.3-flash (Hemat · 50% Off)' },
  { id: 'glm-5.3-flash:fast', label: 'glm-5.3-flash:fast' },
  { id: 'glm-5.3', label: 'glm-5.3' },
  { id: 'glm-5.2', label: 'glm-5.2' },
];

export function AutomationPage() {
  const { timezone } = useAuth();
  const { brands, activeBrandId, brandQueryParam, requireSingleBrand } = useBrand();
  const { toast } = useToast();
  const reqSeq = useRef(0);
  const [settings, setSettings] = useState<AISettings>({
    ai_global_enabled: true,
    ai_mode: 'simulator',
    ai_base_url: 'https://ai.sumopod.com/v1',
    ai_model: 'glm-5.3-flash',
    ai_reasoning_effort: 'high',
    smart_debounce_enabled: true,
    debounce_seconds: 10,
    incomplete_detect_enabled: true,
    incomplete_extra_seconds: 5,
    draft_auto_expire_enabled: true,
    draft_auto_expire_hours: 24,
    ai_api_key_set: false,
    ai_api_key_masked: '',
  });
  const [apiKeyInput, setApiKeyInput] = useState('');
  const [testingConn, setTestingConn] = useState(false);
  const [testResult, setTestResult] = useState<AIConnectionResult | null>(null);
  const [runs, setRuns] = useState<Array<{ id: string; intent: string; status: string; tokens_in: number; tokens_out: number; cost_idr: number; draft_reply: string; model_id?: string }>>([]);
  const [schedules, setSchedules] = useState<ScheduleRow[]>([]);
  const [automations, setAutomations] = useState<Array<{ id: string; brand_id: string; brand_name: string; brand_color: string; kind: string; name: string; is_active: boolean; message_body: string; sender_device_id: string }>>([]);
  const [escalations, setEscalations] = useState<Array<{ id: string; brand_name: string; brand_color: string; reason_category: string; summary: string; owner_phone_snapshot: string; status: string; attempts: number; last_error: string; created_at: string }>>([]);
  const [autoOpen, setAutoOpen] = useState(false);
  const [autoBrandId, setAutoBrandId] = useState('');
  const [autoKind, setAutoKind] = useState('greeting');
  const [autoName, setAutoName] = useState('');
  const [autoBody, setAutoBody] = useState('');
  const [copyModal, setCopyModal] = useState<{ id: string; name: string; targetBrandId: string } | null>(null);
  const [schType, setSchType] = useState('payment_reminder');
  const [schMsg, setSchMsg] = useState('');
  const [schRunAt, setSchRunAt] = useState('');

  const load = useCallback(async () => {
    const seq = ++reqSeq.current;
    const bq = brandQueryParam('?');
    const [st, r, sc, au, es] = await Promise.all([
      apiFetch<AISettings>('/api/v1/ai/settings'),
      apiFetch<{ items: typeof runs }>('/api/v1/ai-runs'),
      apiFetch<{ items: ScheduleRow[] }>(`/api/v1/schedules${bq}`),
      apiFetch<{ items: typeof automations }>(`/api/v1/automations${bq}`).catch(() => ({ items: [] })),
      apiFetch<{ items: typeof escalations }>(`/api/v1/ai/escalations${bq}`).catch(() => ({ items: [] })),
    ]);
    if (seq === reqSeq.current) {
      setSettings(st);
      setRuns(r.items || []);
      setSchedules(sc.items || []);
      setAutomations(au.items || []);
      setEscalations(es.items || []);
    }
  }, [brandQueryParam]);

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  const handleCreateAutomation = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/automations', {
        method: 'POST',
        body: JSON.stringify({ brand_id: autoBrandId, kind: autoKind, name: autoName, message_body: autoBody }),
      });
      setAutoOpen(false);
      setAutoName(''); setAutoBody('');
      toast.success('Alur automasi brand tersimpan.');
      await load();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan automasi.');
    }
  };

  const handleCopyAutomation = async () => {
    if (!copyModal || !copyModal.targetBrandId) return;
    try {
      await apiFetch(`/api/v1/automations/${copyModal.id}/copy`, {
        method: 'POST',
        body: JSON.stringify({ target_brand_id: copyModal.targetBrandId }),
      });
      setCopyModal(null);
      toast.success('Alur berhasil disalin ke brand tujuan secara independen.');
      await load();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyalin automasi.');
    }
  };

  const handleRetryEsc = async (id: string) => {
    try {
      await apiFetch(`/api/v1/ai/escalations/${id}/retry`, { method: 'POST' });
      toast.info('Percobaan ulang eskalasi selesai dijalankan.');
      await load();
    } catch {
      toast.error('Gagal mengulang eskalasi.');
    }
  };

  const handleResolveEsc = async (id: string) => {
    await apiFetch(`/api/v1/ai/escalations/${id}/resolve`, { method: 'POST' });
    toast.success('Eskalasi ditandai selesai.');
    await load();
  };

  const toggleGlobal = async () => {
    await apiFetch('/api/v1/ai/settings', {
      method: 'PUT',
      body: JSON.stringify({ ai_global_enabled: !settings.ai_global_enabled }),
    });
    await load();
  };

  const saveSumoPod = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/ai/settings', {
        method: 'PUT',
        body: JSON.stringify({
          ai_mode: settings.ai_mode,
          ai_base_url: settings.ai_base_url,
          ai_model: settings.ai_model,
          ai_reasoning_effort: settings.ai_reasoning_effort,
          smart_debounce_enabled: settings.smart_debounce_enabled,
          debounce_seconds: Number(settings.debounce_seconds) || 10,
          incomplete_detect_enabled: settings.incomplete_detect_enabled,
          incomplete_extra_seconds: Number(settings.incomplete_extra_seconds) || 5,
          draft_auto_expire_enabled: settings.draft_auto_expire_enabled,
          draft_auto_expire_hours: Number(settings.draft_auto_expire_hours) || 24,
          ai_api_key: apiKeyInput.trim() || undefined,
        }),
      });
      setApiKeyInput('');
      toast.success('Konfigurasi AI SumoPod berhasil disimpan.');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan konfigurasi AI.');
    }
  };

  const testSumoPodConnection = async () => {
    setTestingConn(true);
    setTestResult(null);
    try {
      const resp = await fetch('/api/v1/ai/test-connection', {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          ai_base_url: settings.ai_base_url,
          ai_model: settings.ai_model,
          ai_api_key: apiKeyInput.trim() || undefined,
        }),
      });
      const data = (await resp.json().catch(() => ({}))) as AIConnectionResult;
      setTestResult(data);
      if (resp.ok && data.ok) {
        toast.success(`Koneksi SumoPod berhasil (${data.resolved_model || data.model} · ${data.latency_ms ?? 0} ms)!`);
      } else {
        toast.error(data.message || data.error || `Tes koneksi gagal (HTTP ${resp.status}).`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Gagal menghubungi server aplikasi.';
      setTestResult({ ok: false, error: msg });
      toast.error(msg);
    } finally {
      setTestingConn(false);
    }
  };

  const addSchedule = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!schRunAt) return;
    try {
      await apiFetch('/api/v1/schedules', {
        method: 'POST',
        body: JSON.stringify({
          schedule_type: schType,
          message: schMsg,
          run_at: new Date(schRunAt).toISOString(),
          recurrence: 'once',
        }),
      });
      setSchMsg(''); setSchRunAt('');
      toast.success('Jadwal pengingat baru berhasil ditambahkan.');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membuat jadwal.');
    }
  };

  const runDueSchedules = async () => {
    const res = await apiFetch<{ processed: number; sent: number; cancelled: number }>('/api/v1/schedules/run-due', { method: 'POST', body: '{}' });
    toast.info(`Jadwal diproses: ${res.processed} (terkirim: ${res.sent}, dibatalkan otomatis: ${res.cancelled}).`);
    await load();
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      {/* Header Banner */}
      <div className="pop-card bg-lilac-soft p-4 sm:p-5">
        <PageHeader
          icon={<Sparkles className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
          iconTone="paper"
          title={`AI & Otomasi (${settings.ai_model})`}
          subtitle="Konfigurasi penyedia AI, jadwal pengingat, dan riwayat."
          actions={
            <button type="button" onClick={toggleGlobal} className={cn('pop-btn inline-flex flex-auto items-center justify-center gap-2 px-4 py-2 text-xs sm:flex-none', settings.ai_global_enabled ? 'bg-mint' : 'bg-danger-bg text-danger')}>
              <Power className="h-4 w-4" />
              AI Global: {settings.ai_global_enabled ? 'AKTIF' : 'DIHENTIKAN'}
            </button>
          }
        />
      </div>

      {/* Shortcut to Dedicated Training Center */}
      <div className="pop-card flex flex-wrap items-center justify-between gap-3 bg-mint-soft p-4">
        <div className="flex items-center gap-3">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] border-2 border-ink bg-lemon">
            <GraduationCap className="h-5 w-5" />
          </span>
          <div>
            <div className="text-sm font-black text-ink">Pelatihan AI Sudah Dipisah ke Halaman Khusus!</div>
            <p className="text-xs font-semibold text-ink/75">Kelola Brand AI Agent, Personality, Skills, Bank Data Knowledge Base, Memory Pelanggan, dan Simulator Multi-Turn secara terpisah.</p>
          </div>
        </div>
        <Link to="/ai-training" className="pop-btn inline-flex items-center gap-1.5 bg-lemon px-4 py-2 text-xs">
          Buka Pusat Pelatihan AI <ArrowRight className="h-4 w-4" />
        </Link>
      </div>

      {/* Shortcut to Multi-Model Management */}
      <div className="pop-card flex flex-wrap items-center justify-between gap-3 bg-lemon-soft p-4">
        <div className="flex items-center gap-3">
          <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] border-2 border-ink bg-paper">
            <Cpu className="h-5 w-5" />
          </span>
          <div>
            <div className="text-sm font-black text-ink">
              Manajemen Multi-Model AI ({settings.saved_models_count ?? 1} model aktif · {settings.custom_feature_routes_count ?? 0} rute khusus)
            </div>
            <p className="text-xs font-semibold text-ink/75">
              Simpan banyak model (SumoPod, OpenAI, Gemini, OpenRouter, DeepSeek, Groq) lalu pilih model berbeda untuk Chat WA, AI Guide, Vision, Copilot Admin &amp; lainnya.
            </p>
          </div>
        </div>
        <Link to="/ai-models" className="pop-btn inline-flex items-center gap-1.5 bg-mint px-4 py-2 text-xs">
          Kelola Model AI <ArrowRight className="h-4 w-4" />
        </Link>
      </div>

      {/* SumoPod Config Card */}
      <form onSubmit={saveSumoPod} className="pop-card space-y-3 p-5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-lg font-black"><Settings2 className="h-5 w-5" /> Konfigurasi Penyedia AI (SumoPod)</h2>
          <div className="flex flex-wrap items-center gap-2">
            <Link to="/ai-models" className="pop-btn inline-flex items-center gap-1.5 bg-lemon px-3 py-1.5 text-xs">
              <Cpu className="h-3.5 w-3.5" /> Model AI
            </Link>
            <Link to="/ai-tracking" className="pop-btn inline-flex items-center gap-1.5 bg-mint px-3 py-1.5 text-xs">
              <Terminal className="h-3.5 w-3.5" /> Tracking AI Live
            </Link>
            <Link to="/ai-usage" className="pop-btn inline-flex items-center gap-1.5 bg-lilac px-3 py-1.5 text-xs">
              <BarChart3 className="h-3.5 w-3.5" /> Laporan Usage AI
            </Link>
            <span className={cn('rounded-full border border-ink px-2.5 py-0.5 text-[10px] font-black', settings.ai_api_key_set ? 'bg-success-bg text-success' : 'bg-lemon-soft')}>
              {settings.ai_api_key_set ? `API Key Tersimpan (${settings.ai_api_key_masked})` : 'API Key Belum Diisi (Simulator)'}
            </span>
          </div>
        </div>
        <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
          <label className="block text-[11px] font-black uppercase">
            Mode AI
            <PopSelect
              value={settings.ai_mode}
              onChange={(v) => setSettings({ ...settings, ai_mode: v as 'simulator' | 'live' })}
              size="md"
              className="mt-0.5"
              buttonClassName="rounded-[8px]"
              ariaLabel="Mode penyedia AI"
              options={[
                { value: 'simulator', label: 'Simulator (Aman)' },
                { value: 'live', label: 'SumoPod Live' },
              ]}
            />
          </label>
          <label className="text-[11px] font-black uppercase lg:col-span-2">
            Base URL SumoPod
            <input placeholder="https://ai.sumopod.com/v1" value={settings.ai_base_url} onChange={(e) => setSettings({ ...settings, ai_base_url: e.target.value })} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold" />
          </label>
          <label className="text-[11px] font-black uppercase">
            Model ID
            <input value={settings.ai_model} onChange={(e) => setSettings({ ...settings, ai_model: e.target.value })} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold" />
          </label>
          <label className="text-[11px] font-black uppercase">
            Tingkat Analisis (Reasoning Effort)
            <PopSelect
              value={settings.ai_reasoning_effort || 'high'}
              onChange={(v) => setSettings({ ...settings, ai_reasoning_effort: v as AISettings['ai_reasoning_effort'] })}
              className="mt-0.5"
              buttonClassName="rounded-[8px]"
              ariaLabel="Tingkat analisis reasoning effort"
              options={[
                { value: 'high', label: 'Tinggi (High · Analisis Mendalam — Disarankan)' },
                { value: 'medium', label: 'Sedang (Medium · Seimbang)' },
                { value: 'low', label: 'Rendah (Low · Cepat)' },
                { value: 'auto', label: 'Bawaan Model (Auto)' },
              ]}
            />
          </label>
        </div>

        {/* Smart Debounce AI Auto Reply */}
        <div className="rounded-[12px] border-2 border-ink bg-mint-soft/50 p-3 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="text-xs font-black uppercase tracking-wide text-ink">Smart Debounce AI Auto Reply</div>
              <p className="text-[11px] font-semibold text-ink/70">
                Gabungkan pesan beruntun klien menjadi satu request AI agar lebih hemat token dan respons terasa natural. Perintah Owner (ACC/TOLAK) tetap instan.
              </p>
            </div>
            <span className={cn('rounded-full border border-ink px-2.5 py-0.5 text-[10px] font-black', settings.smart_debounce_enabled ? 'bg-mint text-ink' : 'bg-paper text-ink/70')}>
              {settings.smart_debounce_enabled
                ? settings.incomplete_detect_enabled
                  ? `Tunggu ${settings.debounce_seconds} dtk · +${settings.incomplete_extra_seconds} dtk jika menggantung = ${Number(settings.debounce_seconds) + Number(settings.incomplete_extra_seconds)} dtk`
                  : `Tunggu ${settings.debounce_seconds} dtk (deteksi kalimat OFF)`
                : 'Nonaktif — balasan instan 0 dtk'}
            </span>
          </div>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
            <div className="text-[11px] font-black uppercase">
              Smart Debounce
              <button
                type="button"
                aria-pressed={settings.smart_debounce_enabled}
                onClick={() => setSettings({ ...settings, smart_debounce_enabled: !settings.smart_debounce_enabled })}
                className={cn(
                  'mt-0.5 flex h-9 w-full items-center justify-between rounded-[8px] border-2 border-ink px-3 text-xs font-black transition-colors',
                  settings.smart_debounce_enabled ? 'bg-mint text-ink shadow-pop-sm' : 'bg-paper text-ink/65'
                )}
              >
                <span>{settings.smart_debounce_enabled ? 'AKTIF' : 'NONAKTIF'}</span>
                <span className={cn('h-3.5 w-3.5 rounded-full border-2 border-ink', settings.smart_debounce_enabled ? 'bg-ink' : 'bg-paper')} />
              </button>
            </div>
            <label className="text-[11px] font-black uppercase">
              Waktu Tunggu Utama (detik)
              <input
                type="number"
                min={1}
                max={60}
                disabled={!settings.smart_debounce_enabled}
                value={settings.debounce_seconds}
                onChange={(e) => setSettings({ ...settings, debounce_seconds: Number(e.target.value) })}
                className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold disabled:opacity-50"
              />
            </label>
            <div className="text-[11px] font-black uppercase">
              Deteksi Kalimat Belum Selesai
              <button
                type="button"
                disabled={!settings.smart_debounce_enabled}
                aria-pressed={settings.incomplete_detect_enabled}
                onClick={() => setSettings({ ...settings, incomplete_detect_enabled: !settings.incomplete_detect_enabled })}
                className={cn(
                  'mt-0.5 flex h-9 w-full items-center justify-between rounded-[8px] border-2 border-ink px-3 text-xs font-black transition-colors disabled:opacity-50',
                  settings.incomplete_detect_enabled && settings.smart_debounce_enabled ? 'bg-lemon text-ink shadow-pop-sm' : 'bg-paper text-ink/65'
                )}
              >
                <span>{settings.incomplete_detect_enabled ? 'AKTIF' : 'NONAKTIF'}</span>
                <span className={cn('h-3.5 w-3.5 rounded-full border-2 border-ink', settings.incomplete_detect_enabled && settings.smart_debounce_enabled ? 'bg-ink' : 'bg-paper')} />
              </button>
            </div>
            <label className="text-[11px] font-black uppercase">
              Waktu Tunggu Tambahan (detik)
              <input
                type="number"
                min={1}
                max={30}
                disabled={!settings.smart_debounce_enabled || !settings.incomplete_detect_enabled}
                value={settings.incomplete_extra_seconds}
                onChange={(e) => setSettings({ ...settings, incomplete_extra_seconds: Number(e.target.value) })}
                className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold disabled:opacity-50"
              />
            </label>
          </div>
        </div>

        {/* Penghapusan Draf Otomatis */}
        <div className="rounded-[12px] border-2 border-ink bg-lemon-soft/45 p-3 space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="text-xs font-black uppercase tracking-wide text-ink">Penghapusan Draf Otomatis</div>
              <p className="text-[11px] font-semibold text-ink/70">
                Draf belum DP yang diam melewati batas waktu otomatis dihapus senyap &amp; konteks AI di-soft-reset agar tidak bentrok. Draf menunggu ACC bayar &amp; pesanan resmi tetap aman, serta chat lama otomatis dibaca ulang jika disinggung klien.
              </p>
            </div>
            <span className={cn('rounded-full border border-ink px-2.5 py-0.5 text-[10px] font-black', settings.draft_auto_expire_enabled ? 'bg-lemon text-ink' : 'bg-paper text-ink/70')}>
              {settings.draft_auto_expire_enabled
                ? `AKTIF · Hapus setelah ${settings.draft_auto_expire_hours} jam diam`
                : 'Nonaktif'}
            </span>
          </div>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
            <div className="text-[11px] font-black uppercase">
              Auto-Hapus Draf
              <button
                type="button"
                aria-pressed={settings.draft_auto_expire_enabled}
                onClick={() => setSettings({ ...settings, draft_auto_expire_enabled: !settings.draft_auto_expire_enabled })}
                className={cn(
                  'mt-0.5 flex h-9 w-full items-center justify-between rounded-[8px] border-2 border-ink px-3 text-xs font-black transition-colors',
                  settings.draft_auto_expire_enabled ? 'bg-lemon text-ink shadow-pop-sm' : 'bg-paper text-ink/65'
                )}
              >
                <span>{settings.draft_auto_expire_enabled ? 'AKTIF' : 'NONAKTIF'}</span>
                <span className={cn('h-3.5 w-3.5 rounded-full border-2 border-ink', settings.draft_auto_expire_enabled ? 'bg-ink' : 'bg-paper')} />
              </button>
            </div>
            <label className="text-[11px] font-black uppercase">
              Batas Waktu Draf (jam)
              <input
                type="number"
                min={1}
                max={168}
                disabled={!settings.draft_auto_expire_enabled}
                value={settings.draft_auto_expire_hours}
                onChange={(e) => setSettings({ ...settings, draft_auto_expire_hours: Number(e.target.value) })}
                className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold disabled:opacity-50"
              />
            </label>
            <div className="text-[11px] font-black uppercase">
              Preset Cepat
              <div className="mt-0.5 flex flex-wrap gap-1.5">
                {[6, 12, 24, 48].map((h) => (
                  <button
                    key={h}
                    type="button"
                    disabled={!settings.draft_auto_expire_enabled}
                    onClick={() => setSettings({ ...settings, draft_auto_expire_hours: h })}
                    className={cn(
                      'flex-auto h-9 rounded-[8px] border-2 border-ink px-2 text-xs font-black transition-colors disabled:opacity-50',
                      Number(settings.draft_auto_expire_hours) === h ? 'bg-mint text-ink shadow-pop-sm' : 'bg-paper hover:bg-mint-soft'
                    )}
                  >
                    {h} jam
                  </button>
                ))}
              </div>
            </div>
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="text-[10px] font-black uppercase text-ink/60">Preset Model GLM:</span>
          {GLM_PRESETS.map((m) => (
            <button
              key={m.id}
              type="button"
              onClick={() => setSettings({ ...settings, ai_model: m.id })}
              className={cn(
                'rounded-full border border-ink px-2.5 py-0.5 text-[10px] font-black transition-colors',
                settings.ai_model === m.id ? 'bg-lemon shadow-pop-sm' : 'bg-paper hover:bg-lemon-soft'
              )}
            >
              {m.label}
            </button>
          ))}
        </div>
        <div className="flex flex-wrap items-end gap-2">
          <label className="min-w-[240px] flex-1 text-[11px] font-black uppercase">
            API Key SumoPod (sk-...) — kosongkan jika tidak mengubah
            <input type="password" placeholder={settings.ai_api_key_set ? '•••••••• (tersimpan)' : 'sk-...'} value={apiKeyInput} onChange={(e) => setApiKeyInput(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold" />
          </label>
          <button
            type="button"
            disabled={testingConn}
            onClick={testSumoPodConnection}
            className="pop-btn inline-flex h-9 items-center gap-1.5 bg-mint px-4 text-xs disabled:opacity-60"
          >
            {testingConn ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <PlugZap className="h-3.5 w-3.5" />}
            {testingConn ? 'Menguji…' : 'Tes Koneksi SumoPod'}
          </button>
          <button type="submit" className="pop-btn h-9 bg-lemon px-4 text-xs">Simpan Konfigurasi</button>
        </div>

        {testResult && (
          <div className={cn('rounded-[12px] border-2 border-ink p-3.5 text-xs', testResult.ok ? 'bg-success-bg' : 'bg-danger-bg')}>
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5 font-black">
                {testResult.ok ? <CheckCircle2 className="h-4 w-4 text-success" /> : <XCircle className="h-4 w-4 text-danger" />}
                <span className={testResult.ok ? 'text-success' : 'text-danger'}>
                  {testResult.ok ? 'Koneksi SumoPod Berhasil!' : 'Tes Koneksi Gagal'}
                </span>
              </div>
              {testResult.http_status ? (
                <span className="rounded-full border border-ink bg-paper px-2 py-0.5 text-[10px] font-black">HTTP {testResult.http_status}</span>
              ) : null}
            </div>
            {testResult.ok ? (
              <div className="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-4">
                <div className="rounded-[8px] border border-ink bg-paper p-2">
                  <div className="text-[9px] font-black uppercase text-ink/60">Model</div>
                  <div className="truncate font-black">{testResult.resolved_model || testResult.model}</div>
                </div>
                <div className="rounded-[8px] border border-ink bg-paper p-2">
                  <div className="text-[9px] font-black uppercase text-ink/60">Latensi</div>
                  <div className="font-black">{testResult.latency_ms ?? 0} ms</div>
                </div>
                <div className="rounded-[8px] border border-ink bg-paper p-2">
                  <div className="text-[9px] font-black uppercase text-ink/60">Token & Estimasi</div>
                  <div className="font-black">{(testResult.tokens_in || 0) + (testResult.tokens_out || 0)} tok · Rp{testResult.cost_idr ?? 0}</div>
                </div>
                <div className="rounded-[8px] border border-ink bg-paper p-2">
                  <div className="text-[9px] font-black uppercase text-ink/60">Saldo SumoPod</div>
                  <div className="font-black">
                    {typeof testResult.balance_usd === 'number' ? `$${testResult.balance_usd.toFixed(2)} tersisa` : 'Aktif'}
                  </div>
                </div>
                {testResult.reply && (
                  <div className="col-span-full rounded-[8px] border border-ink bg-paper px-2.5 py-1.5 font-bold">
                    <span className="text-ink/60">Balasan Model:</span> {testResult.reply}
                  </div>
                )}
              </div>
            ) : (
              <p className="mt-1.5 font-bold text-danger">{testResult.message || testResult.error || 'Terjadi kesalahan saat menguji koneksi.'}</p>
            )}
          </div>
        )}
      </form>

      {/* Brand Automations Panel (Modul 11) */}
      <div className="pop-card p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="text-lg font-black">Alur Automasi Per Brand ({automations.length})</h2>
            <p className="text-xs font-semibold text-ink/65">Sambutan, follow-up, pengingat pembayaran, dan status pesanan terpisah per brand. Dapat disalin ke brand lain secara independen.</p>
          </div>
          <button
            type="button"
            onClick={() => requireSingleBrand((bid) => { setAutoBrandId(bid); setAutoOpen(true); }, 'Pilih Brand untuk Alur Automasi')}
            className="pop-btn flex items-center gap-1 bg-lemon px-3 py-1.5 text-xs"
          >
            <Plus className="h-3.5 w-3.5" /> Tambah Alur
          </button>
        </div>
        {automations.length === 0 ? (
          <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-5 text-center text-xs font-bold text-ink/60">Belum ada alur automasi khusus pada filter brand ini.</div>
        ) : (
          <div className="grid gap-2.5 md:grid-cols-2">
            {automations.map((a) => (
              <div key={a.id} className="rounded-[12px] border-2 border-ink bg-paper-muted p-3">
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <BrandBadge name={a.brand_name} color={a.brand_color} />
                      <span className="rounded border border-ink bg-paper px-1.5 py-0.5 text-[10px] font-black uppercase">{a.kind}</span>
                    </div>
                    <div className="mt-1 text-sm font-black">{a.name}</div>
                  </div>
                  <div className="flex gap-1">
                    <button
                      type="button"
                      onClick={() => {
                        const other = brands.find((b) => b.id !== a.brand_id);
                        setCopyModal({ id: a.id, name: a.name, targetBrandId: other?.id || '' });
                      }}
                      className="pop-btn bg-lilac px-2 py-1 text-[10px]"
                      title="Salin ke brand lain"
                    >
                      <Copy className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      onClick={async () => { await apiFetch(`/api/v1/automations/${a.id}`, { method: 'DELETE' }); await load(); }}
                      className="pop-btn bg-paper px-2 py-1 text-danger"
                    >
                      <Trash2 className="h-3 w-3" />
                    </button>
                  </div>
                </div>
                <p className="mt-1.5 text-xs font-semibold text-ink/80">{a.message_body || '-'}</p>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* AI Escalations History (Page 4 PRD) */}
      <div className="pop-card p-5">
        <h2 className="mb-1 flex items-center gap-2 text-lg font-black"><AlertTriangle className="h-5 w-5" /> Eskalasi AI ke WhatsApp Owner ({escalations.length})</h2>
        <p className="mb-3 text-xs font-semibold text-ink/65">Pesan eskalasi dikirim internal ke nomor WhatsApp Owner (tidak pernah bocor ke chat pelanggan).</p>
        {escalations.length === 0 ? (
          <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-5 text-center text-xs font-bold text-ink/60">Belum ada eskalasi AI tercatat.</div>
        ) : (
          <div className="space-y-2">
            {escalations.map((e) => (
              <div key={e.id} className={cn('rounded-[10px] border-2 border-ink p-3 text-xs', e.status === 'failed' ? 'bg-danger-bg' : 'bg-paper')}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-1.5 font-black">
                    <BrandBadge name={e.brand_name} color={e.brand_color} />
                    <span className="uppercase">{e.reason_category}</span>
                    <span className="rounded border border-ink bg-paper px-1.5 py-0.5 text-[10px] uppercase">{e.status} ({e.attempts}x)</span>
                  </div>
                  <div className="flex gap-1.5">
                    {e.status === 'failed' && (
                      <button type="button" onClick={() => void handleRetryEsc(e.id)} className="pop-btn bg-lemon px-2.5 py-1 text-[10px]">Coba Lagi</button>
                    )}
                    {e.status !== 'resolved' && (
                      <button type="button" onClick={() => void handleResolveEsc(e.id)} className="pop-btn bg-mint px-2.5 py-1 text-[10px]">Selesai</button>
                    )}
                  </div>
                </div>
                <p className="mt-1 font-semibold text-ink/85">{e.summary}</p>
                {e.last_error && <p className="mt-1 font-bold text-danger">Error: {e.last_error}</p>}
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Add Automation Modal */}
      {autoOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleCreateAutomation} className="pop-card w-full max-w-md space-y-3 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-base font-black">Tambah Alur Automasi</h3>
              <button type="button" onClick={() => setAutoOpen(false)}><X className="h-4 w-4" /></button>
            </div>
            <label className="block text-[11px] font-black uppercase">Jenis
              <PopSelect value={autoKind} onChange={setAutoKind} options={[
                { value: 'greeting', label: 'Sambutan' },
                { value: 'follow_up', label: 'Follow-up' },
                { value: 'payment_reminder', label: 'Pengingat Pembayaran' },
                { value: 'order_status', label: 'Status Pesanan' },
              ]} />
            </label>
            <label className="block text-[11px] font-black uppercase">Nama Alur
              <input required value={autoName} onChange={(e) => setAutoName(e.target.value)} className="mt-0.5 h-9 w-full rounded-lg border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">Isi Pesan Template
              <textarea required rows={3} value={autoBody} onChange={(e) => setAutoBody(e.target.value)} className="mt-0.5 w-full rounded-lg border-2 border-ink bg-paper p-2.5 text-xs font-semibold" />
            </label>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setAutoOpen(false)} className="pop-btn bg-paper px-3 py-1.5 text-xs">Batal</button>
              <button type="submit" className="pop-btn bg-mint px-4 py-1.5 text-xs">Simpan</button>
            </div>
          </form>
        </div>
      )}

      {/* Copy Automation Modal */}
      {copyModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-sm space-y-3 p-5">
            <h3 className="text-base font-black">Salin "{copyModal.name}"</h3>
            <p className="text-xs font-semibold text-ink/70">Salinan hanya akan memakai nomor &amp; template milik brand tujuan. Perubahan salinan tidak memengaruhi brand asal.</p>
            <PopSelect
              value={copyModal.targetBrandId}
              onChange={(v) => setCopyModal((m) => m ? { ...m, targetBrandId: v } : null)}
              options={brands.map((b) => ({ value: b.id, label: b.name }))}
            />
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setCopyModal(null)} className="pop-btn bg-paper px-3 py-1.5 text-xs">Batal</button>
              <button type="button" onClick={() => void handleCopyAutomation()} className="pop-btn bg-lilac px-4 py-1.5 text-xs">Salin ke Brand</button>
            </div>
          </div>
        </div>
      )}

      {/* AI Runs History */}
      <div className="pop-card p-5">
        <h2 className="mb-3 text-lg font-black">Riwayat Panggilan AI ({runs.length})</h2>
        <div className="max-h-96 space-y-2 overflow-y-auto">
          {runs.length === 0 ? (
            <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-6 text-center text-xs font-bold text-ink/60">Belum ada panggilan AI tercatat.</div>
          ) : (
            runs.map((r) => (
              <div key={r.id} className="rounded-[10px] border-2 border-ink bg-paper p-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2 text-[11px] font-black">
                  <span>{r.intent}</span>
                  <span className="uppercase text-ink/60">{r.status} · {r.tokens_in + r.tokens_out} tok · Rp{r.cost_idr}</span>
                </div>
                <p className="mt-1 text-xs font-semibold text-ink/80">{r.draft_reply || '-'}</p>
              </div>
            ))
          )}
        </div>
      </div>

      {/* Schedules Panel */}
      <div className="pop-card p-5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-2 text-lg font-black"><CalendarClock className="h-5 w-5" /> Jadwal Pengingat & Follow-up ({schedules.length})</h2>
          <button type="button" onClick={runDueSchedules} className="pop-btn bg-mint px-3 py-1.5 text-xs">Proses Jadwal Jatuh Tempo</button>
        </div>
        <form onSubmit={addSchedule} className="mb-3 grid grid-cols-1 gap-2 sm:grid-cols-4 sm:items-end">
          <label className="block text-[11px] font-black uppercase">
            Jenis Jadwal
            <PopSelect
              value={schType}
              onChange={setSchType}
              size="md"
              className="mt-0.5"
              buttonClassName="rounded-[8px]"
              ariaLabel="Jenis jadwal"
              options={[
                { value: 'payment_reminder', label: 'Pengingat Bayar' },
                { value: 'follow_up', label: 'Follow-up Chat' },
              ]}
            />
          </label>
          <label className="text-[11px] font-black uppercase">
            Waktu Kirim
            <input required type="datetime-local" value={schRunAt} onChange={(e) => setSchRunAt(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <label className="text-[11px] font-black uppercase">
            Isi Pesan Pengingat
            <input required placeholder="Mis. Halo kak, mengingatkan tagihan DP…" value={schMsg} onChange={(e) => setSchMsg(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
          </label>
          <button type="submit" className="pop-btn h-9 bg-lemon px-3 text-xs">Tambah Jadwal</button>
        </form>
        <div className="space-y-1.5 text-xs">
          {schedules.length === 0 ? (
            <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-4 text-center font-bold text-ink/60">Belum ada jadwal pengingat.</div>
          ) : (
            schedules.map((sc) => (
              <div key={sc.id} className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border border-ink bg-paper-muted p-2">
                <div>
                  <span className="font-black uppercase">{sc.schedule_type}</span> · {sc.payload?.message || '-'}
                  <div className="text-[10px] font-bold text-ink/65">{formatDateTimeID(sc.run_at, timezone)} WIB {sc.cancel_reason ? `· ${sc.cancel_reason}` : ''}</div>
                </div>
                <span className="rounded-full border border-ink bg-paper px-2 py-0.5 text-[10px] font-black uppercase">{sc.status}</span>
              </div>
            ))
          )}
        </div>
      </div>
    </div>
  );
}
