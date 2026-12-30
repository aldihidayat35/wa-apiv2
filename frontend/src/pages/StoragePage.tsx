import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  CalendarClock,
  Check,
  Download,
  Eye,
  File,
  FileAudio,
  FileImage,
  FileText,
  FileVideo,
  Grid,
  HardDrive,
  List,
  Lock,
  RefreshCw,
  Search,
  Settings2,
  ShieldCheck,
  Sticker,
  Trash2,
  X,
} from 'lucide-react';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { cn } from '../lib/utils';
import { PageHeader } from '../components/mint/PageHeader';
import { PopSelect } from '../components/mint/PopSelect';

interface StorageSummary {
  total_files: number;
  total_bytes: number;
  media_count: number;
  media_bytes: number;
  document_count: number;
  document_bytes: number;
  session_count: number;
  system_protected_bytes: number;
}

interface StorageSessionSummary {
  session_id: string;
  session_name: string;
  phone_number?: string;
  online: boolean;
  is_unassigned: boolean;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  total_files: number;
  total_bytes: number;
  media_count: number;
  media_bytes: number;
  document_count: number;
  document_bytes: number;
  image_bytes: number;
  video_bytes: number;
  audio_bytes: number;
  sticker_bytes: number;
  other_bytes: number;
  protected_count: number;
}

interface StorageItem {
  id: string;
  source: 'chat_media' | 'gowa_file' | 'order_asset' | 'media_cache';
  category: 'image' | 'video' | 'audio' | 'sticker' | 'document' | 'other';
  session_id: string;
  session_name: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  filename: string;
  raw_filename?: string;
  mime_type: string;
  size_bytes: number;
  on_disk: boolean;
  customer_name?: string;
  customer_phone?: string;
  order_id?: string;
  order_code?: string;
  order_status?: string;
  asset_kind?: string;
  retention_hold?: boolean;
  protected_active: boolean;
  created_at: string;
  preview_url?: string;
  download_url?: string;
}

interface StorageRetentionPolicy {
  enabled: boolean;
  max_age_days: number;
  skip_active_orders: boolean;
  last_run_at?: string | null;
  last_deleted_count: number;
  last_freed_bytes: number;
}

interface StorageOverviewResponse {
  summary: StorageSummary;
  sessions: StorageSessionSummary[];
  items: StorageItem[];
  total_items: number;
  limit: number;
  offset: number;
  retention: StorageRetentionPolicy;
}

interface BulkDryRunResponse {
  dry_run: boolean;
  cutoff_at: string;
  matched_count: number;
  matched_bytes: number;
  skipped_protected_count: number;
  by_session: Array<{
    session_id: string;
    session_name: string;
    count: number;
    bytes: number;
  }>;
  sample_items: StorageItem[];
}

const CATEGORY_CHIPS: Array<{ key: string; label: string }> = [
  { key: 'all', label: 'Semua' },
  { key: 'media', label: 'Media' },
  { key: 'document', label: 'Dokumen' },
  { key: 'image', label: 'Gambar' },
  { key: 'video', label: 'Video' },
  { key: 'audio', label: 'Audio' },
  { key: 'sticker', label: 'Stiker' },
];

const SOURCE_OPTIONS = [
  { value: 'all', label: 'Semua Sumber' },
  { value: 'chat_media', label: 'Media Chat (Tercatat)' },
  { value: 'gowa_file', label: 'Media Gateway (GOWA)' },
  { value: 'order_asset', label: 'Aset Pesanan' },
  { value: 'media_cache', label: 'Cache Thumbnail' },
];

const SORT_OPTIONS = [
  { value: 'newest', label: 'Terbaru' },
  { value: 'oldest', label: 'Terlama' },
  { value: 'largest', label: 'Terbesar' },
  { value: 'smallest', label: 'Terkecil' },
];

const DAY_PRESETS = [7, 14, 30, 60, 90];

const SOURCE_LABEL: Record<string, string> = {
  chat_media: 'Chat',
  gowa_file: 'GOWA',
  order_asset: 'Order',
  media_cache: 'Cache',
};

const CATEGORY_LABEL: Record<string, string> = {
  image: 'Gambar',
  video: 'Video',
  audio: 'Audio',
  sticker: 'Stiker',
  document: 'Dokumen',
  other: 'Lainnya',
};

const CATEGORY_BADGE_CLASS: Record<string, string> = {
  image: 'bg-mint-soft text-ink',
  video: 'bg-lilac-soft text-ink',
  audio: 'bg-sky-100 text-ink',
  sticker: 'bg-lemon-soft text-ink',
  document: 'bg-peach text-ink',
  other: 'bg-paper-muted text-ink',
};

function formatBytes(bytes: number): string {
  const b = Math.max(0, Number(bytes) || 0);
  if (b < 1024) return `${b} B`;
  const kb = b / 1024;
  if (kb < 1024) return `${kb.toFixed(kb >= 100 ? 0 : 1)} KB`;
  const mb = kb / 1024;
  if (mb < 1024) return `${mb.toFixed(mb >= 100 ? 0 : 1)} MB`;
  const gb = mb / 1024;
  return `${gb.toFixed(2)} GB`;
}

function formatDateTimeWIB(iso?: string | null): string {
  if (!iso) return '—';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return d.toLocaleString('id-ID', {
    timeZone: 'Asia/Jakarta',
    day: '2-digit',
    month: 'short',
    year: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
}

function formatRelativeAge(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const diffMs = Date.now() - d.getTime();
  const mins = Math.floor(diffMs / 60000);
  if (mins < 1) return 'baru saja';
  if (mins < 60) return `${mins} mnt lalu`;
  const hrs = Math.floor(mins / 60);
  if (hrs < 24) return `${hrs} jam lalu`;
  const days = Math.floor(hrs / 24);
  if (days < 30) return `${days} hari lalu`;
  const months = Math.floor(days / 30);
  if (months < 12) return `${months} bln lalu`;
  return `${Math.floor(months / 12)} thn lalu`;
}

function CategoryIcon({ category, className }: { category: string; className?: string }) {
  switch (category) {
    case 'image':
      return <FileImage className={className} strokeWidth={2.2} />;
    case 'video':
      return <FileVideo className={className} strokeWidth={2.2} />;
    case 'audio':
      return <FileAudio className={className} strokeWidth={2.2} />;
    case 'sticker':
      return <Sticker className={className} strokeWidth={2.2} />;
    case 'document':
      return <FileText className={className} strokeWidth={2.2} />;
    default:
      return <File className={className} strokeWidth={2.2} />;
  }
}

function defaultBeforeDateStr(daysAgo = 30): string {
  const d = new Date(Date.now() - daysAgo * 86400000);
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, '0');
  const day = String(d.getDate()).padStart(2, '0');
  return `${y}-${m}-${day}`;
}

export function StoragePage() {
  const { activeBrandId } = useBrand();
  const { toast } = useToast();

  const [sessionFilter, setSessionFilter] = useState('all');
  const [categoryFilter, setCategoryFilter] = useState('all');
  const [sourceFilter, setSourceFilter] = useState('all');
  const [sortKey, setSortKey] = useState('newest');
  const [searchInput, setSearchInput] = useState('');
  const [search, setSearch] = useState('');
  const [viewMode, setViewMode] = useState<'list' | 'grid'>('list');
  const [offset, setOffset] = useState(0);
  const limit = 50;

  const [data, setData] = useState<StorageOverviewResponse | null>(null);
  const [loading, setLoading] = useState(false);

  const [selectedIds, setSelectedIds] = useState<Record<string, boolean>>({});
  const [confirmDeleteItems, setConfirmDeleteItems] = useState<StorageItem[] | null>(null);
  const [deleting, setDeleting] = useState(false);

  const [previewItem, setPreviewItem] = useState<StorageItem | null>(null);

  // Bulk delete modal state
  const [bulkOpen, setBulkOpen] = useState(false);
  const [bulkSession, setBulkSession] = useState('all');
  const [bulkCategory, setBulkCategory] = useState('all');
  const [bulkSource, setBulkSource] = useState('all');
  const [bulkMode, setBulkMode] = useState<'days' | 'date'>('days');
  const [bulkDays, setBulkDays] = useState(30);
  const [bulkDate, setBulkDate] = useState(defaultBeforeDateStr(30));
  const [bulkSkipActive, setBulkSkipActive] = useState(true);
  const [bulkPreview, setBulkPreview] = useState<BulkDryRunResponse | null>(null);
  const [bulkLoadingPreview, setBulkLoadingPreview] = useState(false);
  const [bulkExecuting, setBulkExecuting] = useState(false);

  // Retention settings modal state
  const [retentionOpen, setRetentionOpen] = useState(false);
  const [retEnabled, setRetEnabled] = useState(false);
  const [retDays, setRetDays] = useState(30);
  const [retSkipActive, setRetSkipActive] = useState(true);
  const [retSaving, setRetSaving] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const qs = new URLSearchParams();
      if (activeBrandId && activeBrandId !== 'all') qs.set('brand_id', activeBrandId);
      if (sessionFilter && sessionFilter !== 'all') qs.set('session_id', sessionFilter);
      if (categoryFilter && categoryFilter !== 'all') qs.set('category', categoryFilter);
      if (sourceFilter && sourceFilter !== 'all') qs.set('source', sourceFilter);
      if (search.trim()) qs.set('q', search.trim());
      qs.set('sort', sortKey);
      qs.set('limit', String(limit));
      qs.set('offset', String(offset));

      const res = await apiFetch<StorageOverviewResponse>(`/api/v1/storage/overview?${qs.toString()}`);
      setData(res);
      setSelectedIds({});
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat data manajemen storage.');
    } finally {
      setLoading(false);
    }
  }, [activeBrandId, sessionFilter, categoryFilter, sourceFilter, search, sortKey, offset, toast]);

  useEffect(() => {
    void load();
  }, [load]);

  const openBulkModal = (presetSession = 'all') => {
    setBulkSession(presetSession);
    setBulkCategory('all');
    setBulkSource('all');
    setBulkMode('days');
    setBulkDays(30);
    setBulkDate(defaultBeforeDateStr(30));
    setBulkSkipActive(true);
    setBulkPreview(null);
    setBulkOpen(true);
  };

  const openRetentionModal = () => {
    const r = data?.retention;
    setRetEnabled(Boolean(r?.enabled));
    setRetDays(r?.max_age_days || 30);
    setRetSkipActive(r?.skip_active_orders ?? true);
    setRetentionOpen(true);
  };

  // Auto dry-run preview whenever Bulk Delete modal filters change
  useEffect(() => {
    if (!bulkOpen) return;
    if (bulkMode === 'days' && (!Number.isFinite(bulkDays) || bulkDays < 1)) {
      setBulkPreview(null);
      return;
    }
    if (bulkMode === 'date' && !bulkDate) {
      setBulkPreview(null);
      return;
    }
    let cancelled = false;
    const timer = window.setTimeout(async () => {
      setBulkLoadingPreview(true);
      try {
        const body: Record<string, unknown> = {
          session_id: bulkSession === 'all' ? '' : bulkSession,
          category: bulkCategory === 'all' ? '' : bulkCategory,
          source: bulkSource === 'all' ? '' : bulkSource,
          skip_active_orders: bulkSkipActive,
          dry_run: true,
        };
        if (bulkMode === 'days') body.older_than_days = Math.floor(bulkDays);
        else body.before_date = bulkDate;

        const res = await apiFetch<BulkDryRunResponse>('/api/v1/storage/bulk-delete', {
          method: 'POST',
          body: JSON.stringify(body),
        });
        if (!cancelled) setBulkPreview(res);
      } catch (e) {
        if (!cancelled) {
          setBulkPreview(null);
          toast.error(e instanceof ApiError ? e.message : 'Gagal menghitung pratinjau hapus massal.');
        }
      } finally {
        if (!cancelled) setBulkLoadingPreview(false);
      }
    }, 220);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [bulkOpen, bulkSession, bulkCategory, bulkSource, bulkMode, bulkDays, bulkDate, bulkSkipActive, toast]);

  const handleExecuteBulkDelete = async () => {
    if (!bulkPreview || bulkPreview.matched_count === 0) return;
    setBulkExecuting(true);
    try {
      const body: Record<string, unknown> = {
        session_id: bulkSession === 'all' ? '' : bulkSession,
        category: bulkCategory === 'all' ? '' : bulkCategory,
        source: bulkSource === 'all' ? '' : bulkSource,
        skip_active_orders: bulkSkipActive,
        dry_run: false,
      };
      if (bulkMode === 'days') body.older_than_days = Math.floor(bulkDays);
      else body.before_date = bulkDate;

      const res = await apiFetch<{
        deleted_count: number;
        freed_bytes: number;
        skipped_protected_count: number;
        failed_count: number;
      }>('/api/v1/storage/bulk-delete', {
        method: 'POST',
        body: JSON.stringify(body),
      });
      toast.success(
        `Berhasil menghapus ${res.deleted_count} file (${formatBytes(res.freed_bytes)} dibebaskan)` +
          (res.skipped_protected_count > 0 ? ` · ${res.skipped_protected_count} file aktif dilewati.` : '.')
      );
      setBulkOpen(false);
      setOffset(0);
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menjalankan hapus massal.');
    } finally {
      setBulkExecuting(false);
    }
  };

  const handleSaveRetention = async () => {
    const cleanDays = Math.max(1, Math.min(3650, Math.floor(Number(retDays) || 30)));
    setRetSaving(true);
    try {
      await apiFetch<StorageRetentionPolicy>('/api/v1/storage/retention', {
        method: 'PUT',
        body: JSON.stringify({
          enabled: retEnabled,
          max_age_days: cleanDays,
          skip_active_orders: retSkipActive,
        }),
      });
      toast.success(
        retEnabled
          ? `Retensi otomatis aktif: hapus file > ${cleanDays} hari.`
          : 'Retensi otomatis dimatikan.'
      );
      setRetentionOpen(false);
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menyimpan pengaturan retensi.');
    } finally {
      setRetSaving(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!confirmDeleteItems?.length) return;
    setDeleting(true);
    try {
      const ids = confirmDeleteItems.map((it) => it.id);
      const res = await apiFetch<{ deleted_count: number; freed_bytes: number; failed_count: number }>('/api/v1/storage/delete', {
        method: 'POST',
        body: JSON.stringify({ ids }),
      });
      if (res.deleted_count > 0) {
        toast.success(`Berhasil menghapus ${res.deleted_count} file (${formatBytes(res.freed_bytes)} dibebaskan).`);
      } else {
        toast.error('Tidak ada file yang berhasil dihapus.');
      }
      setConfirmDeleteItems(null);
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menghapus file.');
    } finally {
      setDeleting(false);
    }
  };

  const items = data?.items || [];
  const sessions = data?.sessions || [];
  const summary = data?.summary;
  const retention = data?.retention;

  const selectedItems = useMemo(
    () => items.filter((it) => selectedIds[it.id]),
    [items, selectedIds]
  );
  const selectedBytes = useMemo(
    () => selectedItems.reduce((acc, it) => acc + (it.size_bytes || 0), 0),
    [selectedItems]
  );
  const allVisibleSelected = items.length > 0 && items.every((it) => selectedIds[it.id]);

  const toggleSelectAll = () => {
    if (allVisibleSelected) {
      setSelectedIds({});
    } else {
      const next: Record<string, boolean> = {};
      for (const it of items) next[it.id] = true;
      setSelectedIds(next);
    }
  };

  const sessionSelectOptions = useMemo(
    () => [
      { value: 'all', label: 'Semua Session' },
      ...sessions.map((s) => ({
        value: s.session_id,
        label: `${s.session_name} (${s.total_files} file · ${formatBytes(s.total_bytes)})`,
      })),
    ],
    [sessions]
  );

  const totalItems = data?.total_items || 0;
  const totalPages = Math.max(1, Math.ceil(totalItems / limit));
  const currentPage = Math.floor(offset / limit) + 1;

  return (
    <div className="mx-auto max-w-6xl space-y-5 pb-16">
      {/* Header */}
      <div className="pop-card space-y-3 bg-mint-soft p-4 sm:p-5">
        <PageHeader
          icon={<HardDrive className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
          iconTone="lemon"
          title="Manajemen Storage"
          subtitle="Kelola media & dokumen per session WhatsApp serta bersihkan file lama sesuai tenggat."
          actions={
            <>
              <button
                type="button"
                onClick={() => openBulkModal(sessionFilter)}
                className="pop-btn flex items-center gap-1.5 bg-danger px-3 py-2 text-xs font-black text-white"
              >
                <CalendarClock className="h-4 w-4" strokeWidth={2.3} />
                Hapus Massal (Tenggat)
              </button>
              <button
                type="button"
                onClick={openRetentionModal}
                className={cn(
                  'pop-btn flex items-center gap-1.5 px-3 py-2 text-xs font-black',
                  retention?.enabled ? 'bg-lemon text-ink' : 'bg-paper text-ink'
                )}
              >
                <Settings2 className="h-4 w-4" strokeWidth={2.3} />
                Retensi:{' '}
                <span className={cn('rounded-full border border-ink px-1.5 py-0.5 text-[10px]', retention?.enabled ? 'bg-mint' : 'bg-paper-muted')}>
                  {retention?.enabled ? `ON · ${retention.max_age_days}h` : 'OFF'}
                </span>
              </button>
              <button
                type="button"
                onClick={() => void load()}
                disabled={loading}
                className="pop-btn flex items-center gap-1.5 bg-paper px-3 py-2 text-xs font-black"
              >
                <RefreshCw className={cn('h-4 w-4', loading && 'animate-spin')} strokeWidth={2.3} />
                Muat Ulang
              </button>
            </>
          }
        />
      </div>

      {/* 4 Summary KPI Cards */}
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div className="pop-card bg-paper p-3.5 sm:p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/60">Total Storage Terpakai</div>
          <div className="mt-1 text-xl font-black text-ink sm:text-2xl">{formatBytes(summary?.total_bytes || 0)}</div>
          <div className="mt-1 flex items-center gap-1 text-[11px] font-bold text-ink/60">
            <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[#16A34A]" strokeWidth={2.4} />
            <span className="truncate">+{formatBytes(summary?.system_protected_bytes || 0)} aset sistem</span>
          </div>
        </div>
        <div className="pop-card bg-mint-soft/70 p-3.5 sm:p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/60">Media (Foto/Video/Audio)</div>
          <div className="mt-1 text-xl font-black text-ink sm:text-2xl">{formatBytes(summary?.media_bytes || 0)}</div>
          <div className="mt-1 text-[11px] font-bold text-ink/65">{summary?.media_count || 0} file media</div>
        </div>
        <div className="pop-card bg-lemon-soft/80 p-3.5 sm:p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/60">Dokumen & Arsip</div>
          <div className="mt-1 text-xl font-black text-ink sm:text-2xl">{formatBytes(summary?.document_bytes || 0)}</div>
          <div className="mt-1 text-[11px] font-bold text-ink/65">{summary?.document_count || 0} dokumen</div>
        </div>
        <div className="pop-card bg-lilac-soft/80 p-3.5 sm:p-4">
          <div className="text-[11px] font-black uppercase tracking-wide text-ink/60">Session Tercatat</div>
          <div className="mt-1 text-xl font-black text-ink sm:text-2xl">{summary?.session_count || 0}</div>
          <div className="mt-1 text-[11px] font-bold text-ink/65">{summary?.total_files || 0} total item</div>
        </div>
      </div>

      {/* Session Grouping Cards */}
      <section className="space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-sm font-black uppercase tracking-wide text-ink">Pengelompokan per Session WhatsApp</h2>
          <span className="text-xs font-bold text-ink/60">Klik kartu session untuk memfilter file</span>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {/* All Sessions Card */}
          <button
            type="button"
            onClick={() => {
              setSessionFilter('all');
              setOffset(0);
            }}
            className={cn(
              'pop-card flex flex-col justify-between p-3.5 text-left transition-colors',
              sessionFilter === 'all' ? 'bg-lemon-soft ring-2 ring-ink' : 'bg-paper hover:bg-paper-muted'
            )}
          >
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0">
                <div className="text-sm font-black text-ink">Semua Session</div>
                <div className="text-[11px] font-bold text-ink/60">{summary?.session_count || 0} sumber session aktif</div>
              </div>
              <span className="rounded-full border border-ink bg-mint px-2 py-0.5 text-[10px] font-black">
                {summary?.total_files || 0} file
              </span>
            </div>
            <div className="mt-3 text-lg font-black text-ink">{formatBytes(summary?.total_bytes || 0)}</div>
            <div className="mt-1 text-[11px] font-bold text-ink/65">
              Media {formatBytes(summary?.media_bytes || 0)} · Dokumen {formatBytes(summary?.document_bytes || 0)}
            </div>
          </button>

          {/* Individual Session Cards */}
          {sessions.map((s) => {
            const active = sessionFilter === s.session_id;
            const totalB = Math.max(1, s.total_bytes);
            const imgPct = (s.image_bytes / totalB) * 100;
            const vidPct = (s.video_bytes / totalB) * 100;
            const docPct = (s.document_bytes / totalB) * 100;
            const othPct = Math.max(0, 100 - imgPct - vidPct - docPct);
            return (
              <div
                key={s.session_id}
                onClick={() => {
                  setSessionFilter(s.session_id);
                  setOffset(0);
                }}
                role="button"
                tabIndex={0}
                onKeyDown={(e) => {
                  if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    setSessionFilter(s.session_id);
                    setOffset(0);
                  }
                }}
                className={cn(
                  'pop-card flex cursor-pointer flex-col justify-between p-3.5 text-left transition-colors',
                  active ? 'bg-mint-soft ring-2 ring-ink' : 'bg-paper hover:bg-paper-muted'
                )}
              >
                <div className="flex items-start justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-2">
                    <span
                      className={cn(
                        'h-2.5 w-2.5 shrink-0 rounded-full border border-ink',
                        s.is_unassigned ? 'bg-lemon' : s.online ? 'bg-[#16A34A]' : 'bg-danger'
                      )}
                      title={s.is_unassigned ? 'Gateway / Cache Umum' : s.online ? 'Online' : 'Offline'}
                    />
                    <div className="min-w-0">
                      <div className="truncate text-sm font-black text-ink">{s.session_name}</div>
                      <div className="truncate text-[10px] font-bold text-ink/55">
                        {s.phone_number || (s.is_unassigned ? 'File belum terikat session' : s.session_id)}
                      </div>
                    </div>
                  </div>
                  <span className="shrink-0 rounded-full border border-ink bg-paper px-2 py-0.5 text-[10px] font-black">
                    {s.total_files} file
                  </span>
                </div>

                <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2">
                  <span className="text-lg font-black text-ink">{formatBytes(s.total_bytes)}</span>
                  {s.brand_name && <BrandBadge name={s.brand_name} color={s.brand_color} />}
                </div>

                {/* Stacked Breakdown Bar */}
                <div className="mt-2 h-2 w-full overflow-hidden rounded-full border border-ink bg-paper-muted flex">
                  {s.total_bytes > 0 && (
                    <>
                      {imgPct > 0 && <div className="h-full bg-mint" style={{ width: `${imgPct}%` }} title={`Gambar: ${formatBytes(s.image_bytes)}`} />}
                      {vidPct > 0 && <div className="h-full bg-lilac" style={{ width: `${vidPct}%` }} title={`Video: ${formatBytes(s.video_bytes)}`} />}
                      {docPct > 0 && <div className="h-full bg-peach" style={{ width: `${docPct}%` }} title={`Dokumen: ${formatBytes(s.document_bytes)}`} />}
                      {othPct > 0 && <div className="h-full bg-lemon" style={{ width: `${othPct}%` }} title={`Audio/Stiker/Lainnya`} />}
                    </>
                  )}
                </div>

                <div className="mt-2 flex items-center justify-between gap-2 text-[10px] font-bold text-ink/65">
                  <span className="truncate">
                    Media {formatBytes(s.media_bytes)} · Dok {formatBytes(s.document_bytes)}
                    {s.protected_count > 0 ? ` · ${s.protected_count} aktif` : ''}
                  </span>
                  {s.total_files > 0 && (
                    <button
                      type="button"
                      onClick={(e) => {
                        e.stopPropagation();
                        openBulkModal(s.session_id);
                      }}
                      className="shrink-0 rounded-full border border-ink bg-lemon-soft px-2 py-0.5 text-[10px] font-black text-ink hover:bg-danger hover:text-white"
                    >
                      Bersihkan
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      </section>

      {/* File Browser Card */}
      <section className="pop-card space-y-3 bg-paper p-3.5 sm:p-5">
        {/* Toolbar Row 1: Category Chips + View Toggle */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="no-scrollbar flex max-w-full flex-wrap items-center gap-1.5">
            {CATEGORY_CHIPS.map((c) => (
              <button
                key={c.key}
                type="button"
                onClick={() => {
                  setCategoryFilter(c.key);
                  setOffset(0);
                }}
                className={cn(
                  'rounded-full border-2 border-ink px-2.5 py-1 text-xs font-black transition-colors',
                  categoryFilter === c.key ? 'bg-lemon text-ink shadow-pop-sm' : 'bg-paper text-ink/75 hover:bg-lemon-soft'
                )}
              >
                {c.label}
              </button>
            ))}
          </div>

          <div className="flex items-center rounded-[10px] border-2 border-ink bg-paper-muted p-0.5">
            <button
              type="button"
              onClick={() => setViewMode('list')}
              className={cn(
                'flex items-center gap-1 rounded-[7px] px-2.5 py-1 text-xs font-black',
                viewMode === 'list' ? 'bg-mint text-ink shadow-pop-sm' : 'text-ink/65'
              )}
              aria-label="Tampilan daftar"
            >
              <List className="h-3.5 w-3.5" strokeWidth={2.4} />
              List
            </button>
            <button
              type="button"
              onClick={() => setViewMode('grid')}
              className={cn(
                'flex items-center gap-1 rounded-[7px] px-2.5 py-1 text-xs font-black',
                viewMode === 'grid' ? 'bg-mint text-ink shadow-pop-sm' : 'text-ink/65'
              )}
              aria-label="Tampilan grid"
            >
              <Grid className="h-3.5 w-3.5" strokeWidth={2.4} />
              Grid
            </button>
          </div>
        </div>

        {/* Toolbar Row 2: Search + Source + Sort */}
        <div className="grid grid-cols-1 gap-2 sm:grid-cols-[1fr_200px_160px]">
          <form
            onSubmit={(e) => {
              e.preventDefault();
              setOffset(0);
              setSearch(searchInput);
            }}
            className="flex gap-1.5"
          >
            <div className="relative flex-1">
              <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" />
              <input
                type="text"
                value={searchInput}
                onChange={(e) => setSearchInput(e.target.value)}
                placeholder="Cari nama file, klien, nomor, kode order…"
                className="pop-input w-full py-2 pl-9 pr-8 text-xs font-semibold"
              />
              {searchInput && (
                <button
                  type="button"
                  onClick={() => {
                    setSearchInput('');
                    setSearch('');
                    setOffset(0);
                  }}
                  className="absolute right-2.5 top-1/2 -translate-y-1/2 text-ink/50 hover:text-ink"
                  aria-label="Hapus pencarian"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              )}
            </div>
            <button type="submit" className="pop-btn bg-mint px-3 py-2 text-xs font-black">
              Cari
            </button>
          </form>

          <PopSelect
            value={sourceFilter}
            onChange={(val) => {
              setSourceFilter(val);
              setOffset(0);
            }}
            options={SOURCE_OPTIONS}
          />
          <PopSelect
            value={sortKey}
            onChange={(val) => {
              setSortKey(val);
              setOffset(0);
            }}
            options={SORT_OPTIONS}
          />
        </div>

        {/* Selection Bar */}
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-[12px] border-2 border-ink bg-paper-muted px-3 py-2">
          <label className="flex cursor-pointer items-center gap-2 text-xs font-black text-ink">
            <input
              type="checkbox"
              checked={allVisibleSelected}
              onChange={toggleSelectAll}
              className="h-4 w-4 accent-ink"
            />
            Pilih semua di halaman ini ({items.length})
          </label>
          <div className="flex flex-wrap items-center gap-2">
            {selectedItems.length > 0 && (
              <>
                <span className="text-xs font-bold text-ink/75">
                  Terpilih: <b>{selectedItems.length}</b> file ({formatBytes(selectedBytes)})
                </span>
                <button
                  type="button"
                  onClick={() => setConfirmDeleteItems(selectedItems)}
                  className="pop-btn flex items-center gap-1 bg-danger px-2.5 py-1 text-xs font-black text-white"
                >
                  <Trash2 className="h-3.5 w-3.5" strokeWidth={2.4} />
                  Hapus Terpilih
                </button>
              </>
            )}
            <span className="text-[11px] font-bold text-ink/60">
              Menampilkan {items.length} dari {totalItems} item
            </span>
          </div>
        </div>

        {/* Content */}
        {loading && items.length === 0 ? (
          <div className="py-12 text-center text-sm font-black text-ink/60">Memindai file storage…</div>
        ) : items.length === 0 ? (
          <div className="rounded-[12px] border-2 border-dashed border-ink/30 py-12 text-center">
            <HardDrive className="mx-auto mb-2 h-8 w-8 text-ink/35" />
            <div className="text-sm font-black text-ink/70">Tidak ada file yang cocok dengan filter</div>
            <div className="mt-1 text-xs font-semibold text-ink/50">Coba ubah filter session, kategori, atau kata kunci pencarian.</div>
          </div>
        ) : viewMode === 'list' ? (
          <div className="divide-y-2 divide-ink/15 overflow-hidden rounded-[12px] border-2 border-ink">
            {items.map((it) => {
              const checked = Boolean(selectedIds[it.id]);
              return (
                <div
                  key={it.id}
                  className={cn(
                    'flex flex-col gap-2.5 p-3 transition-colors sm:flex-row sm:items-center',
                    checked ? 'bg-lemon-soft/70' : 'bg-paper hover:bg-paper-muted/60'
                  )}
                >
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    <input
                      type="checkbox"
                      checked={checked}
                      onChange={() =>
                        setSelectedIds((prev) => ({
                          ...prev,
                          [it.id]: !prev[it.id],
                        }))
                      }
                      className="h-4 w-4 shrink-0 accent-ink"
                    />

                    {/* Thumbnail or Icon */}
                    {it.preview_url ? (
                      <button
                        type="button"
                        onClick={() => setPreviewItem(it)}
                        className="h-12 w-12 shrink-0 overflow-hidden rounded-[10px] border-2 border-ink bg-paper-muted"
                        title="Lihat pratinjau"
                      >
                        <img
                          src={it.preview_url}
                          alt={it.filename}
                          loading="lazy"
                          className="h-full w-full object-cover"
                        />
                      </button>
                    ) : (
                      <div
                        className={cn(
                          'flex h-12 w-12 shrink-0 items-center justify-center rounded-[10px] border-2 border-ink',
                          CATEGORY_BADGE_CLASS[it.category] || 'bg-paper-muted'
                        )}
                      >
                        <CategoryIcon category={it.category} className="h-5 w-5" />
                      </div>
                    )}

                    {/* Meta */}
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="truncate text-sm font-black text-ink" title={it.raw_filename || it.filename}>
                          {it.filename}
                        </span>
                        {!it.on_disk && (
                          <span className="rounded-full border border-ink bg-paper-muted px-1.5 py-0.5 text-[9px] font-black">
                            DB Only
                          </span>
                        )}
                        {it.protected_active && (
                          <span
                            className="inline-flex items-center gap-0.5 rounded-full border border-ink bg-lemon px-1.5 py-0.5 text-[9px] font-black"
                            title={it.retention_hold ? 'Dilindungi retention hold' : 'Terikat order aktif'}
                          >
                            <Lock className="h-2.5 w-2.5" strokeWidth={2.6} />
                            {it.retention_hold ? 'Hold' : 'Order Aktif'}
                          </span>
                        )}
                      </div>

                      <div className="mt-1 flex flex-wrap items-center gap-1.5 text-[10px] font-bold">
                        <span className={cn('rounded-full border border-ink px-1.5 py-0.5', CATEGORY_BADGE_CLASS[it.category])}>
                          {CATEGORY_LABEL[it.category] || it.category}
                        </span>
                        <span className="rounded-full border border-ink/50 bg-paper px-1.5 py-0.5 text-ink/75">
                          {SOURCE_LABEL[it.source] || it.source}
                        </span>
                        <span className="rounded-full border border-ink/50 bg-mint-soft px-1.5 py-0.5 text-ink">
                          {it.session_name}
                        </span>
                        {it.customer_name && (
                          <span className="truncate text-ink/70">
                            · {it.customer_name}
                            {it.customer_phone ? ` (${it.customer_phone})` : ''}
                          </span>
                        )}
                        {it.order_code && (
                          <span className="rounded border border-ink/40 bg-lemon-soft px-1 text-ink">
                            {it.order_code}
                          </span>
                        )}
                      </div>
                    </div>
                  </div>

                  {/* Right Size / Time / Actions */}
                  <div className="flex flex-wrap items-center justify-between gap-2 pl-7 sm:shrink-0 sm:justify-end sm:pl-0">
                    <div className="text-left sm:text-right">
                      <div className="text-xs font-black text-ink">{formatBytes(it.size_bytes)}</div>
                      <div className="text-[10px] font-bold text-ink/55">
                        {formatDateTimeWIB(it.created_at)} · {formatRelativeAge(it.created_at)}
                      </div>
                    </div>
                    <div className="flex items-center gap-1.5">
                      {it.preview_url && (
                        <button
                          type="button"
                          onClick={() => setPreviewItem(it)}
                          className="pop-btn bg-paper p-1.5 text-ink hover:bg-lemon-soft"
                          title="Pratinjau"
                        >
                          <Eye className="h-3.5 w-3.5" strokeWidth={2.4} />
                        </button>
                      )}
                      {it.download_url && (
                        <a
                          href={it.download_url}
                          className="pop-btn bg-mint p-1.5 text-ink hover:bg-mint-soft"
                          title="Unduh file"
                        >
                          <Download className="h-3.5 w-3.5" strokeWidth={2.4} />
                        </a>
                      )}
                      <button
                        type="button"
                        onClick={() => setConfirmDeleteItems([it])}
                        className="pop-btn bg-danger/90 p-1.5 text-white hover:bg-danger"
                        title="Hapus file"
                      >
                        <Trash2 className="h-3.5 w-3.5" strokeWidth={2.4} />
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        ) : (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 md:grid-cols-4 lg:grid-cols-5">
            {items.map((it) => {
              const checked = Boolean(selectedIds[it.id]);
              return (
                <div
                  key={it.id}
                  className={cn(
                    'flex flex-col overflow-hidden rounded-[12px] border-2 border-ink shadow-pop-sm',
                    checked ? 'bg-lemon-soft' : 'bg-paper'
                  )}
                >
                  <div className="relative flex aspect-square items-center justify-center border-b-2 border-ink bg-paper-muted">
                    {it.preview_url ? (
                      <img
                        src={it.preview_url}
                        alt={it.filename}
                        loading="lazy"
                        onClick={() => setPreviewItem(it)}
                        className="h-full w-full cursor-pointer object-cover"
                      />
                    ) : (
                      <div className={cn('flex h-14 w-14 items-center justify-center rounded-2xl border-2 border-ink', CATEGORY_BADGE_CLASS[it.category])}>
                        <CategoryIcon category={it.category} className="h-7 w-7" />
                      </div>
                    )}
                    <button
                      type="button"
                      onClick={() => setSelectedIds((prev) => ({ ...prev, [it.id]: !prev[it.id] }))}
                      className={cn(
                        'absolute left-2 top-2 flex h-5 w-5 items-center justify-center rounded border-2 border-ink',
                        checked ? 'bg-ink text-white' : 'bg-paper/90 text-transparent'
                      )}
                      aria-label="Pilih file"
                    >
                      <Check className="h-3 w-3" strokeWidth={3} />
                    </button>
                    {it.protected_active && (
                      <span className="absolute right-2 top-2 rounded-full border border-ink bg-lemon p-1" title="Order aktif / Hold">
                        <Lock className="h-3 w-3" strokeWidth={2.5} />
                      </span>
                    )}
                  </div>
                  <div className="flex flex-1 flex-col justify-between gap-2 p-2.5">
                    <div>
                      <div className="truncate text-xs font-black text-ink" title={it.filename}>
                        {it.filename}
                      </div>
                      <div className="mt-0.5 truncate text-[10px] font-bold text-ink/60">
                        {it.session_name} · {formatBytes(it.size_bytes)}
                      </div>
                      <div className="text-[10px] font-semibold text-ink/50">{formatRelativeAge(it.created_at)}</div>
                    </div>
                    <div className="flex items-center justify-end gap-1">
                      {it.download_url && (
                        <a href={it.download_url} className="rounded border border-ink bg-mint p-1" title="Unduh">
                          <Download className="h-3 w-3" />
                        </a>
                      )}
                      <button
                        type="button"
                        onClick={() => setConfirmDeleteItems([it])}
                        className="rounded border border-ink bg-danger p-1 text-white"
                        title="Hapus"
                      >
                        <Trash2 className="h-3 w-3" />
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}

        {/* Pagination */}
        {totalItems > limit && (
          <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
            <span className="text-xs font-bold text-ink/65">
              Halaman {currentPage} dari {totalPages}
            </span>
            <div className="flex gap-2">
              <button
                type="button"
                disabled={offset <= 0 || loading}
                onClick={() => setOffset(Math.max(0, offset - limit))}
                className="pop-btn bg-paper px-3 py-1.5 text-xs font-black disabled:opacity-40"
              >
                Sebelumnya
              </button>
              <button
                type="button"
                disabled={offset + limit >= totalItems || loading}
                onClick={() => setOffset(offset + limit)}
                className="pop-btn bg-mint px-3 py-1.5 text-xs font-black disabled:opacity-40"
              >
                Berikutnya
              </button>
            </div>
          </div>
        )}
      </section>

      {/* Modal: Bulk Delete by Cutoff / Deadline */}
      {bulkOpen && (
        <div className="fixed inset-0 z-[70] flex items-center justify-center bg-ink/45 p-3 sm:p-4">
          <div className="pop-card no-scrollbar max-h-[92vh] w-full max-w-xl overflow-y-auto bg-paper p-4 sm:p-5">
            <div className="flex items-start justify-between gap-3">
              <div>
                <h3 className="text-lg font-black text-ink">Hapus Massal Berdasarkan Tenggat Waktu</h3>
                <p className="mt-0.5 text-xs font-semibold text-ink/65">
                  Aset sistem (logo, QRIS, banner template) selalu terlindungi dan tidak pernah ikut terhapus.
                </p>
              </div>
              <button type="button" onClick={() => setBulkOpen(false)} className="pop-btn bg-paper-muted p-1.5">
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 space-y-3">
              <div>
                <label className="mb-1 block text-xs font-black text-ink">Session WhatsApp</label>
                <PopSelect value={bulkSession} onChange={setBulkSession} options={sessionSelectOptions} />
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs font-black text-ink">Kategori File</label>
                  <PopSelect
                    value={bulkCategory}
                    onChange={setBulkCategory}
                    options={CATEGORY_CHIPS.map((c) => ({ value: c.key, label: c.label }))}
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-black text-ink">Sumber Data</label>
                  <PopSelect value={bulkSource} onChange={setBulkSource} options={SOURCE_OPTIONS} />
                </div>
              </div>

              {/* Cutoff Mode */}
              <div>
                <label className="mb-1 block text-xs font-black text-ink">Tenggat Waktu</label>
                <div className="mb-2 flex rounded-[10px] border-2 border-ink bg-paper-muted p-0.5">
                  <button
                    type="button"
                    onClick={() => setBulkMode('days')}
                    className={cn(
                      'flex-1 rounded-[7px] py-1.5 text-xs font-black',
                      bulkMode === 'days' ? 'bg-lemon text-ink shadow-pop-sm' : 'text-ink/70'
                    )}
                  >
                    Lebih Lama dari (Hari)
                  </button>
                  <button
                    type="button"
                    onClick={() => setBulkMode('date')}
                    className={cn(
                      'flex-1 rounded-[7px] py-1.5 text-xs font-black',
                      bulkMode === 'date' ? 'bg-lemon text-ink shadow-pop-sm' : 'text-ink/70'
                    )}
                  >
                    Sebelum Tanggal
                  </button>
                </div>

                {bulkMode === 'days' ? (
                  <div className="space-y-2">
                    <div className="flex flex-wrap gap-1.5">
                      {DAY_PRESETS.map((d) => (
                        <button
                          key={d}
                          type="button"
                          onClick={() => setBulkDays(d)}
                          className={cn(
                            'rounded-full border-2 border-ink px-2.5 py-1 text-xs font-black',
                            bulkDays === d ? 'bg-mint text-ink' : 'bg-paper hover:bg-lemon-soft'
                          )}
                        >
                          &gt; {d} hari
                        </button>
                      ))}
                    </div>
                    <div className="flex items-center gap-2">
                      <input
                        type="number"
                        min={1}
                        max={3650}
                        value={bulkDays}
                        onChange={(e) => setBulkDays(Number(e.target.value))}
                        className="pop-input w-28 px-3 py-1.5 text-xs font-black"
                      />
                      <span className="text-xs font-bold text-ink/70">hari ke belakang</span>
                    </div>
                  </div>
                ) : (
                  <input
                    type="date"
                    value={bulkDate}
                    onChange={(e) => setBulkDate(e.target.value)}
                    className="pop-input w-full px-3 py-2 text-xs font-black"
                  />
                )}
              </div>

              <label className="flex cursor-pointer items-center gap-2 rounded-[10px] border-2 border-ink bg-lemon-soft/70 px-3 py-2 text-xs font-black text-ink">
                <input
                  type="checkbox"
                  checked={bulkSkipActive}
                  onChange={(e) => setBulkSkipActive(e.target.checked)}
                  className="h-4 w-4 accent-ink"
                />
                Lindungi file yang terikat order aktif / retention hold
              </label>

              {/* Live Dry-Run Summary */}
              <div className="rounded-[12px] border-2 border-ink bg-paper-muted p-3">
                {bulkLoadingPreview ? (
                  <div className="text-xs font-bold text-ink/60">Menghitung file yang cocok…</div>
                ) : bulkPreview ? (
                  <div className="space-y-2">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="text-sm font-black text-ink">
                        Akan dihapus: <span className="text-danger">{bulkPreview.matched_count} file</span> ({formatBytes(bulkPreview.matched_bytes)})
                      </div>
                      <span className="text-[10px] font-bold text-ink/60">
                        Batas: &lt; {formatDateTimeWIB(bulkPreview.cutoff_at)}
                      </span>
                    </div>

                    {bulkPreview.skipped_protected_count > 0 && (
                      <div className="flex items-center gap-1 text-[11px] font-bold text-ink/75">
                        <Lock className="h-3.5 w-3.5 shrink-0" />
                        {bulkPreview.skipped_protected_count} file aktif dilewati (aman).
                      </div>
                    )}

                    {bulkPreview.by_session?.length > 0 && (
                      <div className="flex flex-wrap gap-1.5 pt-1">
                        {bulkPreview.by_session.map((bs) => (
                          <span key={bs.session_id} className="rounded-full border border-ink bg-paper px-2 py-0.5 text-[10px] font-black">
                            {bs.session_name}: {bs.count} file ({formatBytes(bs.bytes)})
                          </span>
                        ))}
                      </div>
                    )}

                    {bulkPreview.sample_items?.length > 0 && (
                      <div className="mt-2 space-y-1 border-t border-ink/15 pt-2">
                        <div className="text-[10px] font-black uppercase text-ink/55">Contoh file terbesar:</div>
                        {bulkPreview.sample_items.map((si) => (
                          <div key={si.id} className="flex items-center justify-between gap-2 text-[11px] font-semibold">
                            <span className="truncate text-ink/85">{si.filename}</span>
                            <span className="shrink-0 font-black text-ink/70">{formatBytes(si.size_bytes)}</span>
                          </div>
                        ))}
                      </div>
                    )}
                  </div>
                ) : (
                  <div className="text-xs font-bold text-ink/55">Tentukan tenggat waktu untuk melihat pratinjau file.</div>
                )}
              </div>
            </div>

            <div className="mt-4 flex flex-wrap justify-end gap-2">
              <button type="button" onClick={() => setBulkOpen(false)} className="pop-btn bg-paper px-4 py-2 text-xs font-black">
                Batal
              </button>
              <button
                type="button"
                disabled={!bulkPreview || bulkPreview.matched_count === 0 || bulkExecuting || bulkLoadingPreview}
                onClick={() => void handleExecuteBulkDelete()}
                className="pop-btn flex items-center gap-1.5 bg-danger px-4 py-2 text-xs font-black text-white disabled:opacity-40"
              >
                <Trash2 className="h-4 w-4" strokeWidth={2.4} />
                {bulkExecuting ? 'Menghapus…' : `Hapus ${bulkPreview?.matched_count || 0} File`}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Retention Policy */}
      {retentionOpen && (
        <div className="fixed inset-0 z-[70] flex items-center justify-center bg-ink/45 p-3 sm:p-4">
          <div className="pop-card w-full max-w-md bg-paper p-4 sm:p-5">
            <div className="flex items-start justify-between gap-3">
              <div>
                <h3 className="text-lg font-black text-ink">Retensi Otomatis Storage</h3>
                <p className="mt-0.5 text-xs font-semibold text-ink/65">
                  Berjalan otomatis setiap jam jika diaktifkan untuk membersihkan file yang melewati batas usia.
                </p>
              </div>
              <button type="button" onClick={() => setRetentionOpen(false)} className="pop-btn bg-paper-muted p-1.5">
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 space-y-3">
              <label className="flex cursor-pointer items-center justify-between rounded-[12px] border-2 border-ink bg-mint-soft px-3 py-2.5">
                <span className="text-xs font-black text-ink">Aktifkan Pembersihan Otomatis</span>
                <input
                  type="checkbox"
                  checked={retEnabled}
                  onChange={(e) => setRetEnabled(e.target.checked)}
                  className="h-5 w-5 accent-ink"
                />
              </label>

              <div>
                <label className="mb-1 block text-xs font-black text-ink">Hapus file lebih lama dari (hari)</label>
                <div className="flex flex-wrap gap-1.5 mb-2">
                  {[14, 30, 60, 90, 180].map((d) => (
                    <button
                      key={d}
                      type="button"
                      onClick={() => setRetDays(d)}
                      className={cn(
                        'rounded-full border-2 border-ink px-2.5 py-0.5 text-[11px] font-black',
                        retDays === d ? 'bg-lemon' : 'bg-paper'
                      )}
                    >
                      {d} hari
                    </button>
                  ))}
                </div>
                <input
                  type="number"
                  min={1}
                  max={3650}
                  value={retDays}
                  onChange={(e) => setRetDays(Number(e.target.value))}
                  className="pop-input w-full px-3 py-2 text-xs font-black"
                />
              </div>

              <label className="flex cursor-pointer items-center gap-2 rounded-[10px] border-2 border-ink bg-lemon-soft/70 px-3 py-2 text-xs font-black text-ink">
                <input
                  type="checkbox"
                  checked={retSkipActive}
                  onChange={(e) => setRetSkipActive(e.target.checked)}
                  className="h-4 w-4 accent-ink"
                />
                Lewati file order aktif / retention hold
              </label>

              {retention?.last_run_at && (
                <div className="rounded-[10px] border border-ink/30 bg-paper-muted px-3 py-2 text-[11px] font-bold text-ink/70">
                  Terakhir jalan: {formatDateTimeWIB(retention.last_run_at)} · {retention.last_deleted_count} file ({formatBytes(retention.last_freed_bytes)})
                </div>
              )}
            </div>

            <div className="mt-4 flex justify-end gap-2">
              <button type="button" onClick={() => setRetentionOpen(false)} className="pop-btn bg-paper px-4 py-2 text-xs font-black">
                Tutup
              </button>
              <button
                type="button"
                disabled={retSaving}
                onClick={() => void handleSaveRetention()}
                className="pop-btn bg-mint px-4 py-2 text-xs font-black disabled:opacity-50"
              >
                {retSaving ? 'Menyimpan…' : 'Simpan Pengaturan'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Single / Selected Delete Confirmation */}
      {confirmDeleteItems && (
        <div className="fixed inset-0 z-[75] flex items-center justify-center bg-ink/45 p-3 sm:p-4">
          <div className="pop-card w-full max-w-md bg-paper p-4 sm:p-5">
            <h3 className="text-lg font-black text-ink">Konfirmasi Hapus File</h3>
            <p className="mt-1 text-xs font-semibold text-ink/70">
              {confirmDeleteItems.length === 1
                ? `Hapus permanen "${confirmDeleteItems[0].filename}" (${formatBytes(confirmDeleteItems[0].size_bytes)})?`
                : `Hapus permanen ${confirmDeleteItems.length} file terpilih (${formatBytes(confirmDeleteItems.reduce((a, b) => a + b.size_bytes, 0))})?`}
            </p>
            {confirmDeleteItems.some((it) => it.protected_active) && (
              <div className="mt-2.5 flex items-start gap-2 rounded-[10px] border-2 border-ink bg-lemon p-2.5 text-[11px] font-bold text-ink">
                <Lock className="mt-0.5 h-4 w-4 shrink-0" />
                <span>Sebagian file masih terikat order aktif atau retention hold. Pastikan memang ingin menghapusnya.</span>
              </div>
            )}
            <div className="mt-4 flex justify-end gap-2">
              <button type="button" disabled={deleting} onClick={() => setConfirmDeleteItems(null)} className="pop-btn bg-paper px-4 py-2 text-xs font-black">
                Batal
              </button>
              <button
                type="button"
                disabled={deleting}
                onClick={() => void handleConfirmDelete()}
                className="pop-btn bg-danger px-4 py-2 text-xs font-black text-white disabled:opacity-50"
              >
                {deleting ? 'Menghapus…' : 'Ya, Hapus Permanen'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Image/Sticker Lightbox Preview */}
      {previewItem && (
        <div
          className="fixed inset-0 z-[80] flex items-center justify-center bg-ink/75 p-4"
          onClick={() => setPreviewItem(null)}
        >
          <div
            className="pop-card max-h-[90vh] w-full max-w-2xl overflow-hidden bg-paper"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="flex items-center justify-between gap-2 border-b-2 border-ink bg-mint-soft px-4 py-2.5">
              <div className="min-w-0">
                <div className="truncate text-sm font-black text-ink">{previewItem.filename}</div>
                <div className="text-[11px] font-bold text-ink/65">
                  {previewItem.session_name} · {formatBytes(previewItem.size_bytes)} · {formatDateTimeWIB(previewItem.created_at)}
                </div>
              </div>
              <div className="flex items-center gap-1.5">
                {previewItem.download_url && (
                  <a href={previewItem.download_url} className="pop-btn bg-lemon px-2.5 py-1 text-xs font-black">
                    Unduh
                  </a>
                )}
                <button type="button" onClick={() => setPreviewItem(null)} className="pop-btn bg-paper p-1">
                  <X className="h-4 w-4" />
                </button>
              </div>
            </div>
            <div className="flex max-h-[75vh] items-center justify-center bg-paper-muted p-4">
              {previewItem.preview_url && (
                <img
                  src={previewItem.preview_url}
                  alt={previewItem.filename}
                  className="max-h-[68vh] w-auto rounded-[10px] border-2 border-ink object-contain"
                />
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
