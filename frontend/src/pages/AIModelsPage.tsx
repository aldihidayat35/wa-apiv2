import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  AlertTriangle,
  ArrowLeft,
  Bot,
  CheckCircle2,
  Cpu,
  Edit3,
  Eye,
  FileText,
  GraduationCap,
  HelpCircle,
  Image as ImageIcon,
  KeyRound,
  Loader2,
  MessageSquare,
  PlugZap,
  Plus,
  Receipt,
  RefreshCw,
  ShieldCheck,
  Sparkles,
  Star,
  Trash2,
  Wand2,
  X,
  XCircle,
} from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn } from '../lib/utils';
import { useToast } from '../context/ToastContext';
import { PageHeader } from '../components/mint/PageHeader';
import { PopSelect } from '../components/mint/PopSelect';

interface AIModelItem {
  id: string;
  name: string;
  provider: string;
  base_url: string;
  uses_global_base_url: boolean;
  has_custom_api_key: boolean;
  uses_global_api_key: boolean;
  api_key_masked: string;
  model_id: string;
  reasoning_effort: string;
  supports_vision: boolean;
  input_price_per_1m_usd: number;
  output_price_per_1m_usd: number;
  notes: string;
  is_default: boolean;
  is_active: boolean;
  assigned_features: string[];
  created_at: string;
  updated_at: string;
}

interface AIFeatureRow {
  feature_key: string;
  label: string;
  description: string;
  requires_vision: boolean;
  supports_brand_override: boolean;
  assigned_model_id: string | null;
  effective_model_id: string;
  effective_model_name: string;
  effective_provider: string;
  effective_supports_vision: boolean;
  source: string;
}

interface AIModelsOverview {
  models: AIModelItem[];
  features: AIFeatureRow[];
  global_mode: string;
  global_base_url: string;
  global_model: string;
  global_api_key_set: boolean;
  global_api_key_masked: string;
}

interface TestResult {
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
  error?: string;
  message?: string;
}

interface ProviderPreset {
  slug: string;
  label: string;
  baseUrl: string;
  sampleModels: string[];
  hint: string;
}

const PROVIDER_PRESETS: ProviderPreset[] = [
  {
    slug: 'sumopod',
    label: 'SumoPod',
    baseUrl: '',
    sampleModels: ['glm-5.3-flash', 'glm-5.3-flash:fast', 'glm-5.3', 'glm-5.2'],
    hint: 'Kosongkan Base URL & API Key untuk memakai kredensial global di AI & Otomasi.',
  },
  {
    slug: 'openai',
    label: 'OpenAI',
    baseUrl: 'https://api.openai.com/v1',
    sampleModels: ['gpt-4o-mini', 'gpt-4o', 'gpt-4.1-mini', 'gpt-4.1'],
    hint: 'Masukkan API Key OpenAI (sk-...). Mendukung teks dan vision (gpt-4o / gpt-4o-mini).',
  },
  {
    slug: 'gemini',
    label: 'Google Gemini',
    baseUrl: 'https://generativelanguage.googleapis.com/v1beta/openai',
    sampleModels: ['gemini-2.5-flash', 'gemini-2.5-pro', 'gemini-2.0-flash'],
    hint: 'Gunakan API Key Google AI Studio (AIza...). Endpoint OpenAI-compatible otomatis dipertahankan.',
  },
  {
    slug: 'openrouter',
    label: 'OpenRouter',
    baseUrl: 'https://openrouter.ai/api/v1',
    sampleModels: ['google/gemini-2.5-flash', 'openai/gpt-4o-mini', 'anthropic/claude-3.5-sonnet', 'deepseek/deepseek-chat'],
    hint: 'Satu API Key (sk-or-...) untuk ratusan model dari berbagai vendor.',
  },
  {
    slug: 'deepseek',
    label: 'DeepSeek',
    baseUrl: 'https://api.deepseek.com/v1',
    sampleModels: ['deepseek-chat', 'deepseek-reasoner'],
    hint: 'Sangat hemat untuk teks & analisis, umumnya tanpa dukungan vision (matikan toggle Vision).',
  },
  {
    slug: 'groq',
    label: 'Groq',
    baseUrl: 'https://api.groq.com/openai/v1',
    sampleModels: ['llama-3.3-70b-versatile', 'llama-3.1-8b-instant'],
    hint: 'Respons sangat cepat untuk chat & ringkasan teks.',
  },
  {
    slug: 'custom',
    label: 'Custom',
    baseUrl: '',
    sampleModels: [],
    hint: 'Isi Base URL endpoint OpenAI-compatible lain beserta API Key dan Model ID-nya.',
  },
];

function providerBadgeLabel(slug: string): string {
  const found = PROVIDER_PRESETS.find((p) => p.slug === slug);
  return found ? found.label : slug.toUpperCase();
}

function providerBadgeTone(slug: string): string {
  switch (slug) {
    case 'sumopod':
      return 'bg-mint text-ink';
    case 'openai':
      return 'bg-lemon text-ink';
    case 'gemini':
      return 'bg-lilac text-ink';
    case 'openrouter':
      return 'bg-mint-soft text-ink';
    default:
      return 'bg-paper-muted text-ink';
  }
}

function featureIcon(featureKey: string) {
  switch (featureKey) {
    case 'chat_reply':
      return <MessageSquare className="h-4 w-4" strokeWidth={2.4} />;
    case 'app_guide':
      return <HelpCircle className="h-4 w-4" strokeWidth={2.4} />;
    case 'vision_payment':
      return <Receipt className="h-4 w-4" strokeWidth={2.4} />;
    case 'vision_general':
      return <ImageIcon className="h-4 w-4" strokeWidth={2.4} />;
    case 'admin_copilot':
      return <Bot className="h-4 w-4" strokeWidth={2.4} />;
    case 'manual_draft':
      return <Wand2 className="h-4 w-4" strokeWidth={2.4} />;
    case 'order_summary':
      return <FileText className="h-4 w-4" strokeWidth={2.4} />;
    case 'escalation_reply':
      return <ShieldCheck className="h-4 w-4" strokeWidth={2.4} />;
    case 'ai_lab':
      return <GraduationCap className="h-4 w-4" strokeWidth={2.4} />;
    default:
      return <Sparkles className="h-4 w-4" strokeWidth={2.4} />;
  }
}

export function AIModelsPage() {
  const { toast } = useToast();
  const [data, setData] = useState<AIModelsOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [savingFeature, setSavingFeature] = useState<string | null>(null);
  const [testingModelId, setTestingModelId] = useState<string | null>(null);
  const [modelTestResults, setModelTestResults] = useState<Record<string, TestResult>>({});
  const [deleteConfirmId, setDeleteConfirmId] = useState<string | null>(null);
  const [busyModelId, setBusyModelId] = useState<string | null>(null);

  // Modal create/edit
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<AIModelItem | null>(null);
  const [mName, setMName] = useState('');
  const [mProvider, setMProvider] = useState('sumopod');
  const [mBaseURL, setMBaseURL] = useState('');
  const [mAPIKey, setMAPIKey] = useState('');
  const [mClearKey, setMClearKey] = useState(false);
  const [mModelID, setMModelID] = useState('');
  const [mReasoning, setMReasoning] = useState('');
  const [mVision, setMVision] = useState(true);
  const [mInPrice, setMInPrice] = useState('0');
  const [mOutPrice, setMOutPrice] = useState('0');
  const [mNotes, setMNotes] = useState('');
  const [mDefault, setMDefault] = useState(false);
  const [mActive, setMActive] = useState(true);
  const [savingModal, setSavingModal] = useState(false);
  const [testingDraft, setTestingDraft] = useState(false);
  const [draftTestResult, setDraftTestResult] = useState<TestResult | null>(null);

  const load = useCallback(async () => {
    try {
      const res = await apiFetch<AIModelsOverview>('/api/v1/ai/models');
      setData(res);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal memuat daftar model AI.');
    } finally {
      setLoading(false);
    }
  }, [toast]);

  useEffect(() => {
    void load();
  }, [load]);

  const models = data?.models || [];
  const features = data?.features || [];
  const activeModels = useMemo(() => models.filter((m) => m.is_active), [models]);
  const defaultModel = useMemo(() => models.find((m) => m.is_default && m.is_active) || null, [models]);
  const customAssignedCount = useMemo(
    () => features.filter((f) => Boolean(f.assigned_model_id)).length,
    [features]
  );

  const featureLabelByKey = useMemo(() => {
    const map: Record<string, string> = {};
    for (const f of features) {
      map[f.feature_key] = f.label;
    }
    return map;
  }, [features]);

  const activePreset = useMemo(
    () => PROVIDER_PRESETS.find((p) => p.slug === mProvider) || PROVIDER_PRESETS[PROVIDER_PRESETS.length - 1],
    [mProvider]
  );

  const openCreateModal = () => {
    setEditing(null);
    setMName('');
    setMProvider('sumopod');
    setMBaseURL('');
    setMAPIKey('');
    setMClearKey(false);
    setMModelID('');
    setMReasoning('');
    setMVision(true);
    setMInPrice('0');
    setMOutPrice('0');
    setMNotes('');
    setMDefault(models.length === 0);
    setMActive(true);
    setDraftTestResult(null);
    setModalOpen(true);
  };

  const openEditModal = (m: AIModelItem) => {
    setEditing(m);
    setMName(m.name);
    setMProvider(m.provider || 'sumopod');
    setMBaseURL(m.base_url || '');
    setMAPIKey('');
    setMClearKey(false);
    setMModelID(m.model_id);
    setMReasoning(m.reasoning_effort || '');
    setMVision(Boolean(m.supports_vision));
    setMInPrice(String(m.input_price_per_1m_usd || 0));
    setMOutPrice(String(m.output_price_per_1m_usd || 0));
    setMNotes(m.notes || '');
    setMDefault(Boolean(m.is_default));
    setMActive(Boolean(m.is_active));
    setDraftTestResult(null);
    setModalOpen(true);
  };

  const handleSelectProviderPreset = (preset: ProviderPreset) => {
    setMProvider(preset.slug);
    if (!editing || mBaseURL === '' || PROVIDER_PRESETS.some((p) => p.baseUrl === mBaseURL)) {
      setMBaseURL(preset.baseUrl);
    }
    if (preset.slug === 'deepseek' || preset.slug === 'groq') {
      setMVision(false);
    } else if (preset.slug === 'sumopod' || preset.slug === 'gemini' || preset.slug === 'openai') {
      setMVision(true);
    }
  };

  const handleSaveFeatureModel = async (featureKey: string, aiModelId: string) => {
    setSavingFeature(featureKey);
    try {
      const res = await apiFetch<AIModelsOverview>('/api/v1/ai/feature-models', {
        method: 'PUT',
        body: JSON.stringify({ feature_key: featureKey, ai_model_id: aiModelId }),
      });
      setData(res);
      toast.success(`Model untuk "${featureLabelByKey[featureKey] || featureKey}" diperbarui.`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal memperbarui pemetaan model fitur.');
    } finally {
      setSavingFeature(null);
    }
  };

  const handleTestDraft = async () => {
    if (!mModelID.trim()) {
      toast.error('Isi Model ID terlebih dahulu sebelum tes koneksi.');
      return;
    }
    setTestingDraft(true);
    setDraftTestResult(null);
    try {
      const resp = await fetch('/api/v1/ai/models/test-draft', {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          existing_model_id: editing?.id || '',
          name: mName.trim(),
          base_url: mBaseURL.trim(),
          api_key: mAPIKey.trim(),
          clear_api_key: mClearKey,
          model_id: mModelID.trim(),
          input_price_per_1m_usd: Number(mInPrice) || 0,
          output_price_per_1m_usd: Number(mOutPrice) || 0,
        }),
      });
      const json = (await resp.json().catch(() => ({}))) as TestResult;
      setDraftTestResult(json);
      if (resp.ok && json.ok) {
        toast.success(`Tes koneksi berhasil (${json.latency_ms ?? 0} ms)!`);
      } else {
        toast.error(json.message || json.error || `Tes koneksi gagal (HTTP ${resp.status}).`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Gagal menghubungi server.';
      setDraftTestResult({ ok: false, error: msg });
      toast.error(msg);
    } finally {
      setTestingDraft(false);
    }
  };

  const handleSaveModel = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!mName.trim() || !mModelID.trim()) {
      toast.error('Nama tampilan dan Model ID wajib diisi.');
      return;
    }
    setSavingModal(true);
    try {
      const payload = {
        name: mName.trim(),
        provider: mProvider,
        base_url: mBaseURL.trim(),
        api_key: mAPIKey.trim() || undefined,
        clear_api_key: editing ? mClearKey : false,
        model_id: mModelID.trim(),
        reasoning_effort: mReasoning,
        supports_vision: mVision,
        input_price_per_1m_usd: Math.max(0, Number(mInPrice) || 0),
        output_price_per_1m_usd: Math.max(0, Number(mOutPrice) || 0),
        notes: mNotes.trim(),
        is_default: mDefault,
        is_active: mDefault ? true : mActive,
      };
      const res = editing
        ? await apiFetch<AIModelsOverview>(`/api/v1/ai/models/${editing.id}`, {
            method: 'PUT',
            body: JSON.stringify(payload),
          })
        : await apiFetch<AIModelsOverview>('/api/v1/ai/models', {
            method: 'POST',
            body: JSON.stringify(payload),
          });
      setData(res);
      setModalOpen(false);
      toast.success(editing ? 'Model AI berhasil diperbarui.' : 'Model AI baru berhasil ditambahkan.');
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan model AI.');
    } finally {
      setSavingModal(false);
    }
  };

  const handleTestSavedModel = async (m: AIModelItem) => {
    setTestingModelId(m.id);
    try {
      const resp = await fetch(`/api/v1/ai/models/${m.id}/test`, {
        method: 'POST',
        credentials: 'include',
        headers: { 'Content-Type': 'application/json' },
      });
      const json = (await resp.json().catch(() => ({}))) as TestResult;
      setModelTestResults((prev) => ({ ...prev, [m.id]: json }));
      if (resp.ok && json.ok) {
        toast.success(`${m.name} tersambung (${json.latency_ms ?? 0} ms)!`);
      } else {
        toast.error(json.message || json.error || `Gagal tes ${m.name}.`);
      }
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Gagal menghubungi server.';
      setModelTestResults((prev) => ({ ...prev, [m.id]: { ok: false, error: msg } }));
      toast.error(msg);
    } finally {
      setTestingModelId(null);
    }
  };

  const handleSetDefault = async (m: AIModelItem) => {
    setBusyModelId(m.id);
    try {
      const res = await apiFetch<AIModelsOverview>(`/api/v1/ai/models/${m.id}/default`, {
        method: 'POST',
      });
      setData(res);
      toast.success(`"${m.name}" sekarang menjadi Model Default.`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal mengubah model default.');
    } finally {
      setBusyModelId(null);
    }
  };

  const handleToggleActive = async (m: AIModelItem) => {
    setBusyModelId(m.id);
    try {
      const res = await apiFetch<AIModelsOverview>(`/api/v1/ai/models/${m.id}`, {
        method: 'PUT',
        body: JSON.stringify({ is_active: !m.is_active }),
      });
      setData(res);
      toast.success(m.is_active ? `"${m.name}" dinonaktifkan.` : `"${m.name}" diaktifkan kembali.`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal mengubah status model.');
    } finally {
      setBusyModelId(null);
    }
  };

  const handleDeleteModel = async (m: AIModelItem) => {
    setBusyModelId(m.id);
    try {
      const res = await apiFetch<AIModelsOverview>(`/api/v1/ai/models/${m.id}`, {
        method: 'DELETE',
      });
      setData(res);
      setDeleteConfirmId(null);
      toast.success(`Model "${m.name}" dihapus.`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menghapus model.');
    } finally {
      setBusyModelId(null);
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      {/* Header */}
      <div className="pop-card bg-lemon-soft p-4 sm:p-5">
        <PageHeader
          icon={<Cpu className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
          iconTone="paper"
          title="Manajemen Model AI"
          subtitle="Simpan banyak model AI dan pilih model mana yang dipakai setiap fitur."
          actions={
            <div className="flex flex-wrap items-center gap-2">
              <Link to="/automation" className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-paper px-3 py-2 text-xs sm:flex-none">
                <ArrowLeft className="h-3.5 w-3.5" /> AI &amp; Otomasi
              </Link>
              <button
                type="button"
                onClick={openCreateModal}
                className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-mint px-4 py-2 text-xs sm:flex-none"
              >
                <Plus className="h-4 w-4" strokeWidth={2.6} /> Tambah Model
              </button>
            </div>
          }
        />
      </div>

      {/* KPI Strip */}
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <div className="pop-card bg-paper p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/60">Model Tersimpan</div>
          <div className="mt-1 flex items-baseline gap-2">
            <span className="text-2xl font-black text-ink">{activeModels.length}</span>
            <span className="text-xs font-bold text-ink/60">aktif dari {models.length} total</span>
          </div>
          <div className="mt-1 truncate text-[11px] font-bold text-ink/65">
            Key global: {data?.global_api_key_set ? `Aktif (${data.global_api_key_masked})` : 'Belum diisi'}
          </div>
        </div>
        <div className="pop-card bg-mint-soft p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/65">Model Default Aktif</div>
          <div className="mt-1 truncate text-base font-black text-ink">
            {defaultModel ? defaultModel.name : 'Pengaturan Global'}
          </div>
          <div className="mt-0.5 truncate font-mono text-[11px] font-bold text-ink/75">
            {defaultModel ? `${defaultModel.model_id} · ${providerBadgeLabel(defaultModel.provider)}` : data?.global_model || '—'}
          </div>
        </div>
        <div className="pop-card bg-lilac-soft p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/65">Pemetaan Fitur Khusus</div>
          <div className="mt-1 flex items-baseline gap-2">
            <span className="text-2xl font-black text-ink">
              {customAssignedCount} / {features.length || 9}
            </span>
            <span className="text-xs font-bold text-ink/65">fitur diarahkan khusus</span>
          </div>
          <div className="mt-1 text-[11px] font-bold text-ink/70">Sisanya otomatis memakai Model Default</div>
        </div>
      </div>

      {loading ? (
        <div className="pop-card flex items-center justify-center gap-2 p-10 text-sm font-black">
          <Loader2 className="h-5 w-5 animate-spin" /> Memuat daftar model &amp; pemetaan fitur…
        </div>
      ) : (
        <>
          {/* Section 1: Per-Feature Routing Matrix */}
          <section className="pop-card space-y-4 bg-paper p-4 sm:p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="flex items-center gap-2 text-lg font-black text-ink">
                  <Sparkles className="h-5 w-5" /> Pemetaan Model per Fitur
                </h2>
                <p className="text-xs font-semibold text-ink/70">
                  Pilih model berbeda untuk setiap fitur (contoh: Chat WA pakai model pintar, AI Guide pakai model hemat, Vision pakai model multimodal).
                </p>
              </div>
              <button
                type="button"
                onClick={() => void load()}
                className="pop-btn inline-flex items-center gap-1.5 bg-paper-muted px-3 py-1.5 text-xs"
              >
                <RefreshCw className="h-3.5 w-3.5" /> Segarkan
              </button>
            </div>

            <div className="grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
              {features.map((f) => {
                const options = [
                  {
                    value: '',
                    label: defaultModel
                      ? `Ikut Default (${defaultModel.name})`
                      : `Ikut Pengaturan Global (${data?.global_model || 'glm-5.3-flash'})`,
                  },
                  ...activeModels.map((m) => ({
                    value: m.id,
                    label: `${m.name} · ${m.model_id}${m.supports_vision ? ' [Vision]' : ''}`,
                  })),
                ];
                const visionWarning = f.requires_vision && !f.effective_supports_vision;

                return (
                  <div
                    key={f.feature_key}
                    className={cn(
                      'flex flex-col justify-between gap-3 rounded-[12px] border-2 border-ink p-3.5 shadow-pop-sm',
                      visionWarning ? 'bg-danger-bg/50' : f.assigned_model_id ? 'bg-mint-soft/45' : 'bg-paper-muted/60'
                    )}
                  >
                    <div className="space-y-1.5">
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex items-center gap-2">
                          <span className="flex h-8 w-8 shrink-0 items-center justify-center rounded-[9px] border-2 border-ink bg-paper">
                            {featureIcon(f.feature_key)}
                          </span>
                          <div className="text-sm font-black leading-tight text-ink">{f.label}</div>
                        </div>
                        {savingFeature === f.feature_key && (
                          <Loader2 className="h-4 w-4 shrink-0 animate-spin text-ink" />
                        )}
                      </div>
                      <p className="text-[11px] font-semibold leading-snug text-ink/75">{f.description}</p>
                      <div className="flex flex-wrap gap-1.5 pt-0.5">
                        {f.requires_vision && (
                          <span className="inline-flex items-center gap-1 rounded-full border border-ink bg-lilac px-2 py-0.5 text-[10px] font-black text-ink">
                            <Eye className="h-2.5 w-2.5" /> Butuh Vision
                          </span>
                        )}
                        {f.supports_brand_override && (
                          <span className="inline-flex items-center gap-1 rounded-full border border-ink bg-mint-soft px-2 py-0.5 text-[10px] font-black text-ink">
                            Bisa Override/Brand
                          </span>
                        )}
                      </div>
                    </div>

                    <div className="space-y-1.5">
                      <PopSelect
                        value={f.assigned_model_id || ''}
                        onChange={(v) => void handleSaveFeatureModel(f.feature_key, v)}
                        disabled={savingFeature === f.feature_key}
                        size="sm"
                        buttonClassName="rounded-[8px]"
                        ariaLabel={`Pilih model untuk ${f.label}`}
                        options={options}
                      />
                      <div className="flex flex-wrap items-center justify-between gap-1 text-[10px] font-bold text-ink/70">
                        <span className="truncate">
                          Aktif: <span className="font-mono font-black text-ink">{f.effective_model_id}</span>
                        </span>
                        <span className={cn('rounded-full border border-ink px-1.5 py-0.5 text-[9px] font-black uppercase', providerBadgeTone(f.effective_provider))}>
                          {f.source === 'feature_route' ? 'Khusus' : 'Default'} · {providerBadgeLabel(f.effective_provider)}
                        </span>
                      </div>
                      {visionWarning && (
                        <div className="flex items-start gap-1.5 rounded-[8px] border border-danger bg-danger-bg px-2 py-1 text-[10px] font-bold text-danger">
                          <AlertTriangle className="mt-0.5 h-3 w-3 shrink-0" />
                          <span>Model ini ditandai tidak mendukung Vision — baca gambar mungkin gagal.</span>
                        </div>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          </section>

          {/* Section 2: Saved Models List */}
          <section className="pop-card space-y-4 bg-paper p-4 sm:p-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h2 className="flex items-center gap-2 text-lg font-black text-ink">
                  <Cpu className="h-5 w-5" /> Daftar Model AI Tersimpan ({models.length})
                </h2>
                <p className="text-xs font-semibold text-ink/70">
                  Simpan model dari SumoPod maupun penyedia OpenAI-compatible lain (OpenAI, Gemini, OpenRouter, DeepSeek, Groq, Custom).
                </p>
              </div>
              <button
                type="button"
                onClick={openCreateModal}
                className="pop-btn inline-flex items-center gap-1.5 bg-lemon px-3.5 py-1.5 text-xs"
              >
                <Plus className="h-3.5 w-3.5" strokeWidth={2.6} /> Tambah Model
              </button>
            </div>

            {models.length === 0 ? (
              <div className="rounded-[12px] border-2 border-dashed border-ink/40 bg-paper-muted/50 p-8 text-center">
                <p className="text-sm font-black text-ink">Belum ada model tersimpan.</p>
                <p className="mt-1 text-xs font-semibold text-ink/70">Klik <strong>Tambah Model</strong> untuk menyimpan model pertama Anda.</p>
              </div>
            ) : (
              <div className="grid grid-cols-1 gap-3 lg:grid-cols-2">
                {models.map((m) => {
                  const testRes = modelTestResults[m.id];
                  const isBusy = busyModelId === m.id;
                  return (
                    <div
                      key={m.id}
                      className={cn(
                        'flex flex-col justify-between gap-3 rounded-[14px] border-2 border-ink p-4 shadow-pop-sm',
                        !m.is_active ? 'bg-paper-muted/60 opacity-80' : m.is_default ? 'bg-mint-soft/40' : 'bg-paper'
                      )}
                    >
                      <div className="space-y-2">
                        <div className="flex flex-wrap items-start justify-between gap-2">
                          <div className="min-w-0 flex-1">
                            <div className="flex flex-wrap items-center gap-1.5">
                              <span className="truncate text-base font-black text-ink">{m.name}</span>
                              {m.is_default && (
                                <span className="inline-flex items-center gap-0.5 rounded-full border border-ink bg-lemon px-2 py-0.5 text-[10px] font-black text-ink">
                                  <Star className="h-2.5 w-2.5 fill-ink" /> DEFAULT
                                </span>
                              )}
                              {!m.is_active && (
                                <span className="rounded-full border border-ink bg-danger-bg px-2 py-0.5 text-[10px] font-black text-danger">
                                  NONAKTIF
                                </span>
                              )}
                            </div>
                            <div className="mt-0.5 font-mono text-xs font-bold text-ink/75">{m.model_id}</div>
                          </div>
                          <span className={cn('rounded-full border-2 border-ink px-2.5 py-0.5 text-[10px] font-black uppercase', providerBadgeTone(m.provider))}>
                            {providerBadgeLabel(m.provider)}
                          </span>
                        </div>

                        <div className="flex flex-wrap gap-1.5 text-[10px] font-black">
                          <span className={cn('inline-flex items-center gap-1 rounded-full border border-ink px-2 py-0.5', m.supports_vision ? 'bg-lilac text-ink' : 'bg-paper-muted text-ink/65')}>
                            <Eye className="h-2.5 w-2.5" /> {m.supports_vision ? 'Vision ON' : 'Teks Saja'}
                          </span>
                          <span className="inline-flex items-center gap-1 rounded-full border border-ink bg-paper px-2 py-0.5 text-ink">
                            <KeyRound className="h-2.5 w-2.5" />
                            {m.has_custom_api_key ? `Key Khusus (${m.api_key_masked})` : 'Key Global'}
                          </span>
                          <span className="rounded-full border border-ink bg-paper px-2 py-0.5 text-ink">
                            Reasoning: {m.reasoning_effort ? m.reasoning_effort.toUpperCase() : 'Global'}
                          </span>
                          {(m.input_price_per_1m_usd > 0 || m.output_price_per_1m_usd > 0) && (
                            <span className="rounded-full border border-ink bg-lemon-soft px-2 py-0.5 text-ink">
                              ${m.input_price_per_1m_usd}/${m.output_price_per_1m_usd} per 1M
                            </span>
                          )}
                        </div>

                        <div className="truncate text-[11px] font-semibold text-ink/65">
                          Base URL: {m.uses_global_base_url ? `Ikut global (${data?.global_base_url || 'SumoPod'})` : m.base_url}
                        </div>

                        {m.notes && (
                          <p className="rounded-[8px] border border-warm-line bg-paper-muted/70 px-2.5 py-1.5 text-[11px] font-semibold text-ink/75">
                            {m.notes}
                          </p>
                        )}

                        {m.assigned_features.length > 0 && (
                          <div className="flex flex-wrap items-center gap-1 pt-0.5">
                            <span className="text-[10px] font-black uppercase text-ink/55">Dipakai di:</span>
                            {m.assigned_features.map((fk) => (
                              <span key={fk} className="rounded-full border border-ink bg-mint px-2 py-0.5 text-[10px] font-black text-ink">
                                {featureLabelByKey[fk] || fk}
                              </span>
                            ))}
                          </div>
                        )}

                        {testRes && (
                          <div
                            className={cn(
                              'flex items-start gap-2 rounded-[9px] border-2 border-ink px-2.5 py-1.5 text-[11px] font-bold',
                              testRes.ok ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                            )}
                          >
                            {testRes.ok ? (
                              <CheckCircle2 className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                            ) : (
                              <XCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                            )}
                            <span className="break-words">
                              {testRes.ok
                                ? `OK · ${testRes.resolved_model || testRes.model} · ${testRes.latency_ms ?? 0} ms${
                                    typeof testRes.balance_usd === 'number' ? ` · Saldo $${testRes.balance_usd.toFixed(2)}` : ''
                                  }`
                                : testRes.message || testRes.error || 'Tes koneksi gagal.'}
                            </span>
                          </div>
                        )}
                      </div>

                      <div className="flex flex-wrap items-center gap-1.5 border-t border-warm-line pt-2.5">
                        <button
                          type="button"
                          disabled={testingModelId === m.id}
                          onClick={() => void handleTestSavedModel(m)}
                          className="pop-btn inline-flex items-center gap-1 bg-mint px-2.5 py-1 text-[11px] disabled:opacity-50"
                        >
                          {testingModelId === m.id ? <Loader2 className="h-3 w-3 animate-spin" /> : <PlugZap className="h-3 w-3" />}
                          Tes
                        </button>
                        {!m.is_default && (
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => void handleSetDefault(m)}
                            className="pop-btn inline-flex items-center gap-1 bg-lemon px-2.5 py-1 text-[11px] disabled:opacity-50"
                          >
                            <Star className="h-3 w-3" /> Default
                          </button>
                        )}
                        <button
                          type="button"
                          disabled={isBusy || m.is_default}
                          title={m.is_default ? 'Model default tidak dapat dinonaktifkan' : undefined}
                          onClick={() => void handleToggleActive(m)}
                          className="pop-btn inline-flex items-center gap-1 bg-paper px-2.5 py-1 text-[11px] disabled:opacity-45"
                        >
                          {m.is_active ? 'Nonaktifkan' : 'Aktifkan'}
                        </button>
                        <button
                          type="button"
                          disabled={isBusy}
                          onClick={() => openEditModal(m)}
                          className="pop-btn inline-flex items-center gap-1 bg-lilac-soft px-2.5 py-1 text-[11px] disabled:opacity-50"
                        >
                          <Edit3 className="h-3 w-3" /> Edit
                        </button>
                        {deleteConfirmId === m.id ? (
                          <div className="flex items-center gap-1">
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() => void handleDeleteModel(m)}
                              className="pop-btn bg-danger px-2.5 py-1 text-[11px] text-white"
                            >
                              Ya, Hapus
                            </button>
                            <button
                              type="button"
                              onClick={() => setDeleteConfirmId(null)}
                              className="pop-btn bg-paper px-2 py-1 text-[11px]"
                            >
                              Batal
                            </button>
                          </div>
                        ) : (
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => setDeleteConfirmId(m.id)}
                            className="pop-btn ml-auto inline-flex items-center gap-1 bg-danger-bg px-2.5 py-1 text-[11px] text-danger disabled:opacity-50"
                          >
                            <Trash2 className="h-3 w-3" /> Hapus
                          </button>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </section>
        </>
      )}

      {/* Create / Edit Modal */}
      {modalOpen && (
        <div className="fixed inset-0 z-50 flex items-end justify-center bg-ink/45 p-0 sm:items-center sm:p-4" role="dialog" aria-modal="true">
          <div className="pop-card max-h-[92dvh] w-full overflow-y-auto rounded-b-none bg-paper p-4 sm:max-w-2xl sm:rounded-[18px] sm:p-5">
            <div className="flex items-center justify-between gap-2 border-b-2 border-ink pb-3">
              <div>
                <h3 className="text-lg font-black text-ink">
                  {editing ? `Edit Model: ${editing.name}` : 'Tambah Model AI Baru'}
                </h3>
                <p className="text-[11px] font-semibold text-ink/70">
                  Mendukung semua endpoint OpenAI-compatible (SumoPod, OpenAI, Gemini, OpenRouter, DeepSeek, Groq, Custom).
                </p>
              </div>
              <button
                type="button"
                aria-label="Tutup"
                onClick={() => setModalOpen(false)}
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <form onSubmit={handleSaveModel} className="mt-4 space-y-3.5">
              {/* Provider Presets */}
              <div>
                <div className="mb-1.5 text-[11px] font-black uppercase text-ink/70">Pilih Preset Provider</div>
                <div className="flex flex-wrap gap-1.5">
                  {PROVIDER_PRESETS.map((p) => (
                    <button
                      key={p.slug}
                      type="button"
                      onClick={() => handleSelectProviderPreset(p)}
                      className={cn(
                        'rounded-full border-2 border-ink px-3 py-1 text-xs font-black transition-colors',
                        mProvider === p.slug ? 'bg-mint text-ink shadow-pop-sm' : 'bg-paper hover:bg-lemon-soft'
                      )}
                    >
                      {p.label}
                    </button>
                  ))}
                </div>
                <p className="mt-1.5 text-[11px] font-semibold text-ink/65">{activePreset.hint}</p>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="text-[11px] font-black uppercase">
                  Nama Tampilan *
                  <input
                    required
                    value={mName}
                    onChange={(e) => setMName(e.target.value)}
                    placeholder="Mis. GLM Hemat · AI Guide"
                    className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                  />
                </label>
                <label className="text-[11px] font-black uppercase">
                  Model ID *
                  <input
                    required
                    value={mModelID}
                    onChange={(e) => setMModelID(e.target.value)}
                    placeholder="Mis. glm-5.3-flash / gpt-4o-mini"
                    className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 font-mono text-xs font-bold"
                  />
                </label>
              </div>

              {activePreset.sampleModels.length > 0 && (
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-[10px] font-black uppercase text-ink/55">Contoh Model ID:</span>
                  {activePreset.sampleModels.map((sid) => (
                    <button
                      key={sid}
                      type="button"
                      onClick={() => setMModelID(sid)}
                      className={cn(
                        'rounded-full border border-ink px-2 py-0.5 font-mono text-[10px] font-bold',
                        mModelID === sid ? 'bg-lemon text-ink' : 'bg-paper-muted hover:bg-lemon-soft'
                      )}
                    >
                      {sid}
                    </button>
                  ))}
                </div>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="text-[11px] font-black uppercase">
                  Base URL (Kosong = Global)
                  <input
                    value={mBaseURL}
                    onChange={(e) => setMBaseURL(e.target.value)}
                    placeholder={data?.global_base_url || 'https://ai.sumopod.com/v1'}
                    className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                  />
                </label>
                <label className="text-[11px] font-black uppercase">
                  API Key ({editing?.has_custom_api_key ? `Tersimpan: ${editing.api_key_masked}` : 'Kosong = Global'})
                  <input
                    type="password"
                    value={mAPIKey}
                    disabled={mClearKey}
                    onChange={(e) => setMAPIKey(e.target.value)}
                    placeholder={editing?.has_custom_api_key ? 'Kosongkan untuk pertahankan key lama' : 'Kosongkan untuk ikut API Key global'}
                    className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold disabled:opacity-50"
                  />
                </label>
              </div>

              {editing?.has_custom_api_key && (
                <label className="inline-flex cursor-pointer items-center gap-2 text-xs font-bold text-ink">
                  <input
                    type="checkbox"
                    checked={mClearKey}
                    onChange={(e) => setMClearKey(e.target.checked)}
                    className="h-4 w-4 accent-[#10100F]"
                  />
                  <span>Hapus API Key khusus dan kembali memakai API Key global</span>
                </label>
              )}

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div className="text-[11px] font-black uppercase">
                  <span className="mb-1 block">Reasoning Effort</span>
                  <PopSelect
                    value={mReasoning}
                    onChange={setMReasoning}
                    size="sm"
                    buttonClassName="rounded-[8px]"
                    ariaLabel="Reasoning effort model"
                    options={[
                      { value: '', label: 'Ikut Global' },
                      { value: 'high', label: 'High (Mendalam)' },
                      { value: 'medium', label: 'Medium (Seimbang)' },
                      { value: 'low', label: 'Low (Cepat)' },
                      { value: 'auto', label: 'Auto (Bawaan)' },
                    ]}
                  />
                </div>
                <label className="text-[11px] font-black uppercase">
                  Harga Input ($ / 1M tok)
                  <input
                    type="number"
                    step="0.001"
                    min="0"
                    value={mInPrice}
                    onChange={(e) => setMInPrice(e.target.value)}
                    className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                  />
                </label>
                <label className="text-[11px] font-black uppercase">
                  Harga Output ($ / 1M tok)
                  <input
                    type="number"
                    step="0.001"
                    min="0"
                    value={mOutPrice}
                    onChange={(e) => setMOutPrice(e.target.value)}
                    className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                  />
                </label>
              </div>
              <p className="text-[10px] font-semibold text-ink/60">
                Jika harga input/output dibiarkan 0, estimasi biaya otomatis memakai tarif katalog bawaan GLM/SumoPod.
              </p>

              <label className="block text-[11px] font-black uppercase">
                Catatan (Opsional)
                <input
                  value={mNotes}
                  onChange={(e) => setMNotes(e.target.value)}
                  placeholder="Mis. Cocok untuk analisis bukti bayar & gambar soal"
                  className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <div className="flex flex-wrap gap-3 rounded-[10px] border-2 border-ink bg-paper-muted/70 p-3">
                <label className="inline-flex cursor-pointer items-center gap-2 text-xs font-black text-ink">
                  <input
                    type="checkbox"
                    checked={mVision}
                    onChange={(e) => setMVision(e.target.checked)}
                    className="h-4 w-4 accent-[#10100F]"
                  />
                  <span>Dukung Vision (Baca Gambar)</span>
                </label>
                <label className="inline-flex cursor-pointer items-center gap-2 text-xs font-black text-ink">
                  <input
                    type="checkbox"
                    checked={mDefault}
                    onChange={(e) => {
                      setMDefault(e.target.checked);
                      if (e.target.checked) setMActive(true);
                    }}
                    className="h-4 w-4 accent-[#10100F]"
                  />
                  <span>Jadikan Model Default</span>
                </label>
                <label className="inline-flex cursor-pointer items-center gap-2 text-xs font-black text-ink">
                  <input
                    type="checkbox"
                    checked={mDefault ? true : mActive}
                    disabled={mDefault}
                    onChange={(e) => setMActive(e.target.checked)}
                    className="h-4 w-4 accent-[#10100F]"
                  />
                  <span>Model Aktif</span>
                </label>
              </div>

              {draftTestResult && (
                <div
                  className={cn(
                    'flex items-start gap-2 rounded-[10px] border-2 border-ink px-3 py-2 text-xs font-bold',
                    draftTestResult.ok ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                  )}
                >
                  {draftTestResult.ok ? (
                    <CheckCircle2 className="mt-0.5 h-4 w-4 shrink-0" />
                  ) : (
                    <XCircle className="mt-0.5 h-4 w-4 shrink-0" />
                  )}
                  <span className="break-words">
                    {draftTestResult.ok
                      ? `Tersambung! ${draftTestResult.resolved_model || draftTestResult.model} · ${draftTestResult.latency_ms ?? 0} ms · Balasan: "${draftTestResult.reply || 'OK'}"`
                      : draftTestResult.message || draftTestResult.error || 'Tes koneksi gagal.'}
                  </span>
                </div>
              )}

              <div className="flex flex-wrap items-center justify-between gap-2 border-t-2 border-ink pt-3">
                <button
                  type="button"
                  disabled={testingDraft}
                  onClick={() => void handleTestDraft()}
                  className="pop-btn inline-flex items-center gap-1.5 bg-lilac px-3.5 py-2 text-xs disabled:opacity-50"
                >
                  {testingDraft ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <PlugZap className="h-3.5 w-3.5" />}
                  Tes Koneksi Dulu
                </button>
                <div className="flex items-center gap-2">
                  <button
                    type="button"
                    onClick={() => setModalOpen(false)}
                    className="pop-btn bg-paper px-4 py-2 text-xs"
                  >
                    Batal
                  </button>
                  <button
                    type="submit"
                    disabled={savingModal}
                    className="pop-btn inline-flex items-center gap-1.5 bg-mint px-4 py-2 text-xs disabled:opacity-50"
                  >
                    {savingModal && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                    Simpan Model
                  </button>
                </div>
              </div>
            </form>
          </div>
        </div>
      )}
    </div>
  );
}
export default AIModelsPage;
