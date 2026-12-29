import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Copy,
  Download,
  Edit3,
  Eye,
  FolderKanban,
  Image as ImageIcon,
  Layers,
  Plus,
  Power,
  Search,
  Smartphone,
  Trash2,
  Upload,
  X,
} from 'lucide-react';
import { useToast } from '../context/ToastContext';
import { useBrand } from '../context/BrandContext';
import { apiFetch, ApiError } from '../lib/api';
import { PageHeader } from '../components/mint/PageHeader';
import { cn, formatDateTimeID } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { PopSelect } from '../components/mint/PopSelect';

interface TemplatePackage {
  id: string;
  name: string;
  description: string;
  is_default: boolean;
  is_active: boolean;
  template_count: number;
  created_at: string;
  updated_at: string;
}

interface TemplateItem {
  id: string;
  package_id: string;
  package_name: string;
  code: string;
  title: string;
  description: string;
  body: string;
  trigger_keyword: string;
  category: string;
  is_active: boolean;
  has_media: boolean;
  media_url: string;
  media_filename: string;
  media_mimetype: string;
  media_size_bytes: number;
  created_at: string;
  updated_at: string;
}

interface GowaSession {
  id: string;
  display_name: string;
  phone_number: string;
  state: string;
  template_package_id?: string;
  template_package_name?: string;
}

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MB`;
}

export function TemplatesPage() {
  const { toast } = useToast();
  const { timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();

  const [packages, setPackages] = useState<TemplatePackage[]>([]);
  const [templates, setTemplates] = useState<TemplateItem[]>([]);
  const [sessions, setSessions] = useState<GowaSession[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);

  // Filters
  const [selectedPkg, setSelectedPkg] = useState<string>('all');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [searchQuery, setSearchQuery] = useState('');

  // Modals
  const [detailTarget, setDetailTarget] = useState<TemplateItem | null>(null);
  const [formOpen, setFormOpen] = useState(false);
  const [editingTemplate, setEditingTemplate] = useState<TemplateItem | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<{ kind: 'template' | 'package'; id: string; label: string } | null>(null);
  const [pkgModalOpen, setPkgModalOpen] = useState(false);

  // Template Form State
  const [fCode, setFCode] = useState('');
  const [fTitle, setFTitle] = useState('');
  const [fDesc, setFDesc] = useState('');
  const [fTrigger, setFTrigger] = useState('');
  const [fPkgId, setFPkgId] = useState('');
  const [fCategory, setFCategory] = useState('umum');
  const [fBody, setFBody] = useState('');
  const [fActive, setFActive] = useState(true);
  const [fImageFile, setFImageFile] = useState<File | null>(null);
  const [fImagePreview, setFImagePreview] = useState('');
  const [fRemoveMedia, setFRemoveMedia] = useState(false);
  const imageInputRef = useRef<HTMLInputElement | null>(null);

  // Package Form State
  const [pkgEditId, setPkgEditId] = useState<string | null>(null);
  const [pkgName, setPkgName] = useState('');
  const [pkgDesc, setPkgDesc] = useState('');

  // Import file ref
  const importInputRef = useRef<HTMLInputElement | null>(null);

  const loadAll = useCallback(async () => {
    setLoading(true);
    try {
      const bq = brandQueryParam('?');
      const [pkgRes, tplRes, devRes] = await Promise.all([
        apiFetch<{ items: TemplatePackage[] }>('/api/v1/template-packages'),
        apiFetch<{ items: TemplateItem[] }>(`/api/v1/templates${bq}`),
        apiFetch<{ items: GowaSession[] }>(`/api/v1/gowa/devices${bq}`).catch(() => ({ items: [] as GowaSession[] })),
      ]);
      setPackages(pkgRes.items || []);
      setTemplates(tplRes.items || []);
      setSessions(devRes.items || []);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat data template.');
    } finally {
      setLoading(false);
    }
  }, [toast, brandQueryParam]);

  useEffect(() => {
    void loadAll();
  }, [loadAll, activeBrandId]);

  // Revoke object URL when preview changes
  useEffect(() => {
    return () => {
      if (fImagePreview && fImagePreview.startsWith('blob:')) {
        URL.revokeObjectURL(fImagePreview);
      }
    };
  }, [fImagePreview]);

  const filteredTemplates = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return templates.filter((t) => {
      if (selectedPkg !== 'all' && t.package_id !== selectedPkg) return false;
      if (statusFilter === 'active' && !t.is_active) return false;
      if (statusFilter === 'inactive' && t.is_active) return false;
      if (q) {
        const hay = `${t.code} ${t.title} ${t.description} ${t.body} ${t.trigger_keyword} ${t.package_name}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [templates, selectedPkg, statusFilter, searchQuery]);

  const defaultPkgId = useMemo(() => {
    return packages.find((p) => p.is_default)?.id || packages[0]?.id || '';
  }, [packages]);

  const openCreateModal = () => {
    setEditingTemplate(null);
    setFCode('');
    setFTitle('');
    setFDesc('');
    setFTrigger('');
    setFPkgId(selectedPkg !== 'all' ? selectedPkg : defaultPkgId);
    setFCategory('umum');
    setFBody('');
    setFActive(true);
    setFImageFile(null);
    setFImagePreview('');
    setFRemoveMedia(false);
    if (imageInputRef.current) imageInputRef.current.value = '';
    setFormOpen(true);
  };

  const openEditModal = (t: TemplateItem) => {
    setEditingTemplate(t);
    setFCode(t.code);
    setFTitle(t.title);
    setFDesc(t.description || '');
    setFTrigger(t.trigger_keyword || `#${t.code.toLowerCase()}`);
    setFPkgId(t.package_id || defaultPkgId);
    setFCategory(t.category || 'umum');
    setFBody(t.body);
    setFActive(t.is_active);
    setFImageFile(null);
    setFImagePreview(t.has_media ? t.media_url : '');
    setFRemoveMedia(false);
    if (imageInputRef.current) imageInputRef.current.value = '';
    setFormOpen(true);
  };

  const handleImagePick = (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    if (!file.type.startsWith('image/')) {
      toast.error('Hanya file gambar (PNG, JPG, WebP, GIF) yang diizinkan.');
      e.target.value = '';
      return;
    }
    if (file.size > 10 * 1024 * 1024) {
      toast.error('Ukuran gambar maksimal 10 MB.');
      e.target.value = '';
      return;
    }
    setFImageFile(file);
    setFRemoveMedia(false);
    const objUrl = URL.createObjectURL(file);
    setFImagePreview(objUrl);
  };

  const handleRemoveImageSelection = () => {
    setFImageFile(null);
    setFImagePreview('');
    setFRemoveMedia(true);
    if (imageInputRef.current) imageInputRef.current.value = '';
  };

  const handleSaveTemplate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!fCode.trim() || !fBody.trim()) {
      toast.error('Kode dan isi pesan template wajib diisi.');
      return;
    }
    setBusy(true);
    try {
      const fd = new FormData();
      fd.append('code', fCode.trim().toUpperCase());
      fd.append('title', fTitle.trim() || fCode.trim().toUpperCase());
      fd.append('description', fDesc.trim());
      fd.append('trigger_keyword', fTrigger.trim());
      fd.append('package_id', fPkgId || defaultPkgId);
      fd.append('category', fCategory.trim() || 'umum');
      fd.append('body', fBody);
      fd.append('is_active', fActive ? 'true' : 'false');
      if (fRemoveMedia) fd.append('remove_media', 'true');
      if (fImageFile) fd.append('image', fImageFile);

      const url = editingTemplate ? `/api/v1/templates/${editingTemplate.id}` : '/api/v1/templates';
      const method = editingTemplate ? 'PUT' : 'POST';
      const resp = await fetch(url, { method, credentials: 'include', body: fd });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        throw new Error(data.message || `Gagal menyimpan template (HTTP ${resp.status})`);
      }
      toast.success(editingTemplate ? `Template #${fCode.trim().toLowerCase()} diperbarui.` : `Template #${fCode.trim().toLowerCase()} ditambahkan.`);
      setFormOpen(false);
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menyimpan template.');
    } finally {
      setBusy(false);
    }
  };

  const handleToggleStatus = async (t: TemplateItem) => {
    setBusy(true);
    try {
      await apiFetch(`/api/v1/templates/${t.id}/status`, {
        method: 'PATCH',
        body: JSON.stringify({ is_active: !t.is_active }),
      });
      toast.success(`Template ${t.trigger_keyword || `#${t.code.toLowerCase()}`} ${!t.is_active ? 'diaktifkan' : 'dinonaktifkan'}.`);
      if (detailTarget?.id === t.id) {
        setDetailTarget({ ...detailTarget, is_active: !t.is_active });
      }
      await loadAll();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengubah status template.');
    } finally {
      setBusy(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setBusy(true);
    try {
      if (deleteTarget.kind === 'template') {
        await apiFetch(`/api/v1/templates/${deleteTarget.id}`, { method: 'DELETE' });
        toast.success(`Template "${deleteTarget.label}" dihapus.`);
        if (detailTarget?.id === deleteTarget.id) setDetailTarget(null);
      } else {
        await apiFetch(`/api/v1/template-packages/${deleteTarget.id}`, { method: 'DELETE' });
        toast.success(`Paket "${deleteTarget.label}" dihapus. Template dipindahkan ke paket bawaan.`);
        if (selectedPkg === deleteTarget.id) setSelectedPkg('all');
      }
      setDeleteTarget(null);
      await loadAll();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menghapus data.');
    } finally {
      setBusy(false);
    }
  };

  const handleAssignSessionPackage = async (deviceId: string, packageId: string) => {
    try {
      const res = await apiFetch<{ template_package_name: string }>(
        `/api/v1/gowa/devices/${encodeURIComponent(deviceId)}/template-package`,
        { method: 'PUT', body: JSON.stringify({ package_id: packageId }) }
      );
      setSessions((prev) =>
        prev.map((s) =>
          s.id === deviceId ? { ...s, template_package_id: packageId, template_package_name: res.template_package_name } : s
        )
      );
      toast.success(`Sesi "${deviceId}" kini memakai paket "${res.template_package_name}".`);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menetapkan paket sesi.');
    }
  };

  const handleSavePackage = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!pkgName.trim()) return;
    setBusy(true);
    try {
      if (pkgEditId) {
        await apiFetch(`/api/v1/template-packages/${pkgEditId}`, {
          method: 'PUT',
          body: JSON.stringify({ name: pkgName.trim(), description: pkgDesc.trim() }),
        });
        toast.success(`Paket "${pkgName.trim()}" diperbarui.`);
      } else {
        await apiFetch('/api/v1/template-packages', {
          method: 'POST',
          body: JSON.stringify({ name: pkgName.trim(), description: pkgDesc.trim() }),
        });
        toast.success(`Paket "${pkgName.trim()}" dibuat.`);
      }
      setPkgEditId(null);
      setPkgName('');
      setPkgDesc('');
      await loadAll();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan paket.');
    } finally {
      setBusy(false);
    }
  };

  const handleExport = () => {
    const qs = selectedPkg !== 'all' ? `?package_id=${encodeURIComponent(selectedPkg)}` : '';
    const a = document.createElement('a');
    a.href = `/api/v1/templates/export${qs}`;
    a.rel = 'noopener';
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast.info('Mengunduh file cadangan template JSON…');
  };

  const handleImportFile = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file) return;
    setBusy(true);
    try {
      const fd = new FormData();
      fd.append('file', file);
      const resp = await fetch('/api/v1/templates/import', {
        method: 'POST',
        credentials: 'include',
        body: fd,
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        throw new Error(data.message || `Gagal mengimpor file (HTTP ${resp.status})`);
      }
      const created = data.created ?? 0;
      const updated = data.updated ?? 0;
      const skipped = data.skipped ?? 0;
      const warnCount = Array.isArray(data.warnings) ? data.warnings.length : 0;
      toast.success(`Impor selesai: ${created} baru, ${updated} diperbarui${skipped ? `, ${skipped} dilewati` : ''}${warnCount ? ` (${warnCount} peringatan)` : ''}.`);
      await loadAll();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal mengimpor template.');
    } finally {
      setBusy(false);
      if (importInputRef.current) importInputRef.current.value = '';
    }
  };

  const handleCopyBody = async (text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      toast.success('Teks template disalin ke clipboard.');
    } catch {
      toast.error('Tidak dapat menyalin teks.');
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      {/* Header & Main Actions */}
      <PageHeader
        icon={<Layers className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lilac"
        title="Template Chat"
        subtitle="Kelola balasan cepat, media WebP, dan ekspor JSON."
        actions={
          <div className="flex w-full flex-wrap gap-2 sm:w-auto">
            <input
              ref={importInputRef}
              type="file"
              accept=".json,application/json"
              onChange={handleImportFile}
              className="hidden"
            />
            <button
              type="button"
              disabled={busy}
              onClick={() => importInputRef.current?.click()}
              className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-paper px-3 py-2 text-xs sm:flex-none"
            >
              <Upload className="h-4 w-4" /> Impor JSON
            </button>
          <button
            type="button"
            disabled={busy}
            onClick={handleExport}
            className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-paper px-3 py-2 text-xs sm:flex-none"
          >
            <Download className="h-4 w-4" /> Ekspor Cadangan
          </button>
          <button
            type="button"
            onClick={() => {
              setPkgEditId(null);
              setPkgName('');
              setPkgDesc('');
              setPkgModalOpen(true);
            }}
            className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-lilac px-3 py-2 text-xs sm:flex-none"
          >
            <FolderKanban className="h-4 w-4" /> Kelola Paket
          </button>
          <button
            type="button"
            onClick={openCreateModal}
            className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-lemon px-3.5 py-2 text-xs sm:flex-none"
          >
            <Plus className="h-4 w-4" strokeWidth={2.8} /> Tambah Template
          </button>
        </div>
        }
      />

      {/* Session Package Assignment Strip */}
      <div className="pop-card p-4">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div>
            <h2 className="flex items-center gap-1.5 text-sm font-black uppercase tracking-wide text-ink">
              <Smartphone className="h-4 w-4" /> Paket Aktif per Sesi WhatsApp
            </h2>
            <p className="text-xs font-semibold text-ink/65">
              Quick template di halaman Chat otomatis menyesuaikan paket yang dipilih untuk masing-masing sesi.
            </p>
          </div>
          <span className="rounded-full border-2 border-ink bg-mint-soft px-2.5 py-0.5 text-[11px] font-black">
            {sessions.length} Sesi Terdeteksi
          </span>
        </div>

        {sessions.length === 0 ? (
          <div className="rounded-[10px] border-2 border-dashed border-ink/25 bg-paper-muted px-4 py-3 text-xs font-bold text-ink/65">
            Belum ada sesi WhatsApp aktif. Template default akan digunakan saat sesi terhubung.
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
            {sessions.map((s) => {
              const connected = s.state === 'logged_in' || s.state === 'connected';
              return (
                <div key={s.id} className="flex flex-col gap-2 rounded-[12px] border-2 border-ink bg-paper-muted p-3">
                  <div className="flex items-center justify-between gap-2">
                    <div className="min-w-0">
                      <div className="truncate text-sm font-black text-ink">{s.display_name || s.id}</div>
                      <div className="truncate text-[11px] font-bold text-ink/65">
                        ID: {s.id} {s.phone_number ? `· +${s.phone_number.replace(/^\+/, '')}` : ''}
                      </div>
                    </div>
                    <span
                      className={cn(
                        'shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                        connected ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                      )}
                    >
                      {connected ? 'Aktif' : 'Putus'}
                    </span>
                  </div>
                  <div>
                    <label className="mb-1 block text-[10px] font-black uppercase text-ink/70">Paket Template Sesi</label>
                    <PopSelect
                      value={s.template_package_id || defaultPkgId}
                      onChange={(pid) => handleAssignSessionPackage(s.id, pid)}
                      size="sm"
                      ariaLabel={`Paket template untuk sesi ${s.display_name || s.id}`}
                      options={packages.map((p) => ({
                        value: p.id,
                        label: `${p.name} (${p.template_count})`,
                      }))}
                    />
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Filters Bar */}
      <div className="pop-card space-y-3 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[220px] flex-1">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" />
            <input
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              placeholder="Cari kode, judul, deskripsi, atau isi pesan…"
              className="pop-focus h-9 w-full rounded-[10px] border-2 border-ink bg-paper pl-9 pr-3 text-xs font-bold"
            />
          </div>
          <div className="w-40 shrink-0">
            <PopSelect
              value={statusFilter}
              onChange={setStatusFilter}
              size="sm"
              ariaLabel="Filter status template"
              options={[
                { value: 'all', label: 'Semua Status' },
                { value: 'active', label: 'Aktif Saja' },
                { value: 'inactive', label: 'Nonaktif Saja' },
              ]}
            />
          </div>
        </div>

        {/* Package Filter Chips */}
        <div className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            onClick={() => setSelectedPkg('all')}
            className={cn(
              'rounded-full border-2 border-ink px-3 py-1 text-[11px] font-black transition-transform active:translate-y-px',
              selectedPkg === 'all' ? 'bg-mint shadow-pop-sm' : 'bg-paper hover:bg-mint-soft'
            )}
          >
            Semua Paket ({templates.length})
          </button>
          {packages.map((p) => (
            <button
              key={p.id}
              type="button"
              onClick={() => setSelectedPkg(p.id)}
              className={cn(
                'rounded-full border-2 border-ink px-3 py-1 text-[11px] font-black transition-transform active:translate-y-px',
                selectedPkg === p.id ? 'bg-lemon shadow-pop-sm' : 'bg-paper hover:bg-lemon-soft'
              )}
            >
              {p.name} ({p.template_count})
            </button>
          ))}
        </div>
      </div>

      {/* Templates Grid */}
      {loading ? (
        <div className="pop-card p-10 text-center text-sm font-bold text-ink/60">Memuat daftar template…</div>
      ) : filteredTemplates.length === 0 ? (
        <div className="pop-card p-10 text-center">
          <Layers className="mx-auto mb-2 h-8 w-8 text-ink/35" />
          <p className="text-sm font-black text-ink/70">Belum ada template yang cocok dengan filter ini.</p>
          <button type="button" onClick={openCreateModal} className="pop-btn mt-3 inline-flex items-center gap-1.5 bg-lemon px-4 py-1.5 text-xs">
            <Plus className="h-4 w-4" /> Tambah Template Pertama
          </button>
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
          {filteredTemplates.map((t) => (
            <article
              key={t.id}
              className={cn(
                'pop-card flex flex-col overflow-hidden transition-opacity',
                !t.is_active && 'opacity-75'
              )}
            >
              {/* Thumbnail */}
              <button
                type="button"
                onClick={() => setDetailTarget(t)}
                className="relative flex aspect-[16/10] w-full items-center justify-center overflow-hidden border-b-2 border-ink bg-white text-left"
                aria-label={`Lihat detail template ${t.title}`}
              >
                {t.has_media && t.media_url ? (
                  <img
                    src={t.media_url}
                    alt={t.title}
                    loading="lazy"
                    className="h-full w-full object-contain bg-white"
                  />
                ) : (
                  <div className="flex flex-col items-center gap-1 text-ink/35">
                    <ImageIcon className="h-8 w-8" />
                    <span className="text-[10px] font-black uppercase">Tanpa Gambar</span>
                  </div>
                )}
                <div className="absolute left-2 top-2 flex flex-wrap gap-1">
                  <span className="rounded-full border-2 border-ink bg-mint px-2 py-0.5 text-[10px] font-black shadow-pop-sm">
                    {t.trigger_keyword || `#${t.code.toLowerCase()}`}
                  </span>
                  {t.has_media && (
                    <span className="rounded-full border-2 border-ink bg-lemon px-2 py-0.5 text-[10px] font-black">
                      WEBP · {formatBytes(t.media_size_bytes)}
                    </span>
                  )}
                </div>
                <span
                  className={cn(
                    'absolute right-2 top-2 rounded-full border-2 border-ink px-2 py-0.5 text-[10px] font-black',
                    t.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                  )}
                >
                  {t.is_active ? 'Aktif' : 'Nonaktif'}
                </span>
              </button>

              {/* Content */}
              <div className="flex flex-1 flex-col p-4">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <h3 className="truncate text-sm font-black text-ink">{t.title}</h3>
                    <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[10px] font-bold text-ink/60">
                      <span className="rounded border border-ink/30 bg-lilac-soft px-1.5 py-0.5 font-black text-ink">
                        {t.package_name || 'Umum / Default'}
                      </span>
                      <span>Kode: {t.code}</span>
                    </div>
                  </div>
                </div>

                {t.description && (
                  <p className="mt-2 line-clamp-1 text-[11px] font-bold text-ink/65">{t.description}</p>
                )}

                <p className="mt-2 line-clamp-3 flex-1 whitespace-pre-wrap text-xs font-semibold text-ink/80">
                  {t.body}
                </p>

                {/* Actions */}
                <div className="mt-4 flex flex-wrap items-center gap-1.5 border-t-2 border-dashed border-ink/15 pt-3">
                  <button
                    type="button"
                    onClick={() => setDetailTarget(t)}
                    className="pop-btn inline-flex items-center gap-1 bg-mint-soft px-2.5 py-1 text-[11px]"
                  >
                    <Eye className="h-3.5 w-3.5" /> Detail
                  </button>
                  <button
                    type="button"
                    onClick={() => openEditModal(t)}
                    className="pop-btn inline-flex items-center gap-1 bg-lemon-soft px-2.5 py-1 text-[11px]"
                  >
                    <Edit3 className="h-3.5 w-3.5" /> Edit
                  </button>
                  <button
                    type="button"
                    disabled={busy}
                    onClick={() => handleToggleStatus(t)}
                    className={cn(
                      'pop-btn inline-flex items-center gap-1 px-2.5 py-1 text-[11px]',
                      t.is_active ? 'bg-paper text-ink/80' : 'bg-success-bg text-success'
                    )}
                    title={t.is_active ? 'Nonaktifkan template' : 'Aktifkan template'}
                  >
                    <Power className="h-3.5 w-3.5" /> {t.is_active ? 'Nonaktif' : 'Aktifkan'}
                  </button>
                  <button
                    type="button"
                    onClick={() => setDeleteTarget({ kind: 'template', id: t.id, label: t.title || t.code })}
                    className="pop-btn ml-auto inline-flex items-center justify-center bg-danger-bg p-1.5 text-danger"
                    aria-label={`Hapus template ${t.title}`}
                    title="Hapus template"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            </article>
          ))}
        </div>
      )}

      {/* Detail Modal */}
      {detailTarget && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDetailTarget(null);
          }}
        >
          <div className="pop-card max-h-[90vh] w-full max-w-2xl overflow-y-auto p-5">
            <div className="flex items-start justify-between gap-3">
              <div>
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="rounded-full border-2 border-ink bg-mint px-2.5 py-0.5 text-[11px] font-black">
                    {detailTarget.trigger_keyword || `#${detailTarget.code.toLowerCase()}`}
                  </span>
                  <span className="rounded-full border-2 border-ink bg-lilac-soft px-2.5 py-0.5 text-[11px] font-black">
                    {detailTarget.package_name}
                  </span>
                  <span
                    className={cn(
                      'rounded-full border-2 border-ink px-2.5 py-0.5 text-[11px] font-black',
                      detailTarget.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                    )}
                  >
                    {detailTarget.is_active ? 'Aktif' : 'Nonaktif'}
                  </span>
                </div>
                <h2 className="mt-2 text-xl font-black text-ink">{detailTarget.title}</h2>
                <p className="text-xs font-bold text-ink/60">
                  Kode: {detailTarget.code} · Diperbarui {formatDateTimeID(detailTarget.updated_at, timezone)} WIB
                </p>
              </div>
              <button
                type="button"
                onClick={() => setDetailTarget(null)}
                className="pop-btn flex h-8 w-8 shrink-0 items-center justify-center bg-paper"
                aria-label="Tutup detail"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {detailTarget.has_media && detailTarget.media_url && (
              <div className="mt-4 overflow-hidden rounded-[12px] border-2 border-ink bg-white p-2">
                <img
                  src={detailTarget.media_url}
                  alt={detailTarget.title}
                  className="mx-auto max-h-[340px] w-auto rounded-[8px] object-contain"
                />
                <div className="mt-2 flex items-center justify-between text-[11px] font-bold text-ink/65">
                  <span>{detailTarget.media_filename || 'template.webp'}</span>
                  <span>
                    {detailTarget.media_mimetype || 'image/webp'} · {formatBytes(detailTarget.media_size_bytes)}
                  </span>
                </div>
              </div>
            )}

            {detailTarget.description && (
              <div className="mt-4 rounded-[10px] border-2 border-ink/20 bg-paper-muted p-3">
                <div className="text-[10px] font-black uppercase text-ink/60">Deskripsi</div>
                <p className="mt-0.5 text-xs font-bold text-ink/85">{detailTarget.description}</p>
              </div>
            )}

            <div className="mt-4 rounded-[12px] border-2 border-ink bg-paper-muted p-3.5">
              <div className="text-[10px] font-black uppercase text-ink/60">Isi Pesan / Caption</div>
              <p className="mt-1 whitespace-pre-wrap text-sm font-semibold leading-relaxed text-ink">
                {detailTarget.body}
              </p>
            </div>

            <div className="mt-5 flex flex-wrap justify-end gap-2">
              <button
                type="button"
                onClick={() => handleCopyBody(detailTarget.body)}
                className="pop-btn inline-flex items-center gap-1.5 bg-paper px-3.5 py-2 text-xs"
              >
                <Copy className="h-4 w-4" /> Salin Pesan
              </button>
              <button
                type="button"
                onClick={() => handleToggleStatus(detailTarget)}
                className="pop-btn inline-flex items-center gap-1.5 bg-lilac-soft px-3.5 py-2 text-xs"
              >
                <Power className="h-4 w-4" /> {detailTarget.is_active ? 'Nonaktifkan' : 'Aktifkan'}
              </button>
              <button
                type="button"
                onClick={() => {
                  const target = detailTarget;
                  setDetailTarget(null);
                  openEditModal(target);
                }}
                className="pop-btn inline-flex items-center gap-1.5 bg-lemon px-3.5 py-2 text-xs"
              >
                <Edit3 className="h-4 w-4" /> Edit Template
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Create / Edit Template Modal */}
      {formOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget) setFormOpen(false);
          }}
        >
          <form onSubmit={handleSaveTemplate} className="pop-card max-h-[92vh] w-full max-w-xl space-y-3.5 overflow-y-auto p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black text-ink">
                {editingTemplate ? `Edit Template · ${editingTemplate.code}` : 'Tambah Template Baru'}
              </h2>
              <button
                type="button"
                onClick={() => setFormOpen(false)}
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"
                aria-label="Tutup form"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="block text-xs font-black">
                Kode Template
                <input
                  required
                  value={fCode}
                  onChange={(e) => setFCode(e.target.value)}
                  placeholder="Mis. PAY atau PROMO"
                  className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold uppercase"
                />
              </label>
              <label className="block text-xs font-black">
                Judul Template
                <input
                  value={fTitle}
                  onChange={(e) => setFTitle(e.target.value)}
                  placeholder="Mis. Pembayaran QRIS"
                  className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>
            </div>

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="text-xs font-black">
                <span className="mb-1 block">Paket Template</span>
                <PopSelect
                  value={fPkgId || defaultPkgId}
                  onChange={setFPkgId}
                  size="sm"
                  ariaLabel="Pilih paket template"
                  options={packages.map((p) => ({ value: p.id, label: p.name }))}
                />
              </div>
              <label className="block text-xs font-black">
                Trigger Cepat (Chat)
                <input
                  value={fTrigger}
                  onChange={(e) => setFTrigger(e.target.value)}
                  placeholder="Otomatis #kode jika kosong"
                  className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>
            </div>

            <label className="block text-xs font-black">
              Deskripsi Singkat (Opsional)
              <input
                value={fDesc}
                onChange={(e) => setFDesc(e.target.value)}
                placeholder="Catatan singkat kegunaan template ini"
                className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>

            <label className="block text-xs font-black">
              Isi Pesan / Caption
              <textarea
                required
                rows={5}
                value={fBody}
                onChange={(e) => setFBody(e.target.value)}
                placeholder="Tulis isi pesan atau caption yang akan dikirim ke WhatsApp…"
                className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-3 text-xs font-semibold"
              />
            </label>

            {/* Image Attachment */}
            <div className="space-y-2 rounded-[12px] border-2 border-ink bg-paper-muted p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="text-xs font-black">Lampiran Gambar (Opsional)</div>
                  <div className="text-[10px] font-bold text-ink/60">Otomatis dikonversi ke WebP agar hemat storage (maks 10 MB).</div>
                </div>
                <input
                  ref={imageInputRef}
                  type="file"
                  accept="image/*"
                  onChange={handleImagePick}
                  className="hidden"
                />
                <button
                  type="button"
                  onClick={() => imageInputRef.current?.click()}
                  className="pop-btn inline-flex items-center gap-1 bg-mint px-2.5 py-1 text-[11px]"
                >
                  <ImageIcon className="h-3.5 w-3.5" /> {fImagePreview ? 'Ganti Gambar' : 'Pilih Gambar'}
                </button>
              </div>
              {fImagePreview && (
                <div className="relative overflow-hidden rounded-[10px] border-2 border-ink bg-white p-2">
                  <img
                    src={fImagePreview}
                    alt="Preview lampiran template"
                    className="mx-auto max-h-44 w-auto object-contain"
                  />
                  <button
                    type="button"
                    onClick={handleRemoveImageSelection}
                    className="pop-btn absolute right-2 top-2 inline-flex items-center gap-1 bg-danger-bg px-2 py-1 text-[10px] text-danger"
                  >
                    <Trash2 className="h-3 w-3" /> Hapus Gambar
                  </button>
                </div>
              )}
            </div>

            <label className="flex cursor-pointer items-center gap-2 text-xs font-black">
              <input
                type="checkbox"
                checked={fActive}
                onChange={(e) => setFActive(e.target.checked)}
                className="h-4 w-4 rounded border-2 border-ink accent-mint"
              />
              Aktifkan template (tampilkan di quick template halaman Chat)
            </label>

            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setFormOpen(false)} className="pop-btn bg-paper px-4 py-2 text-xs">
                Batal
              </button>
              <button type="submit" disabled={busy} className="pop-btn bg-lemon px-5 py-2 text-xs disabled:opacity-60">
                {busy ? 'Menyimpan…' : editingTemplate ? 'Simpan Perubahan' : 'Simpan Template'}
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Manage Packages Modal */}
      {pkgModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget) setPkgModalOpen(false);
          }}
        >
          <div className="pop-card max-h-[90vh] w-full max-w-lg space-y-4 overflow-y-auto p-5">
            <div className="flex items-center justify-between">
              <h2 className="flex items-center gap-2 text-lg font-black text-ink">
                <FolderKanban className="h-5 w-5" /> Kelola Paket Template
              </h2>
              <button
                type="button"
                onClick={() => setPkgModalOpen(false)}
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"
                aria-label="Tutup kelola paket"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <form onSubmit={handleSavePackage} className="space-y-2.5 rounded-[12px] border-2 border-ink bg-lilac-soft p-3.5">
              <div className="text-xs font-black uppercase">{pkgEditId ? 'Edit Paket' : 'Buat Paket Baru'}</div>
              <label className="block text-xs font-black">
                Nama Paket
                <input
                  required
                  value={pkgName}
                  onChange={(e) => setPkgName(e.target.value)}
                  placeholder="Mis. CS Utama / Layanan Desain"
                  className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>
              <label className="block text-xs font-black">
                Deskripsi Paket (Opsional)
                <input
                  value={pkgDesc}
                  onChange={(e) => setPkgDesc(e.target.value)}
                  placeholder="Penjelasan singkat paket template ini"
                  className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>
              <div className="flex justify-end gap-2">
                {pkgEditId && (
                  <button
                    type="button"
                    onClick={() => {
                      setPkgEditId(null);
                      setPkgName('');
                      setPkgDesc('');
                    }}
                    className="pop-btn bg-paper px-3 py-1.5 text-xs"
                  >
                    Batal Edit
                  </button>
                )}
                <button type="submit" disabled={busy} className="pop-btn bg-lemon px-3.5 py-1.5 text-xs">
                  {pkgEditId ? 'Simpan Paket' : '+ Tambah Paket'}
                </button>
              </div>
            </form>

            <div className="space-y-2">
              {packages.map((p) => (
                <div key={p.id} className="flex items-center justify-between gap-2 rounded-[12px] border-2 border-ink bg-paper p-3">
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-sm font-black text-ink">{p.name}</span>
                      {p.is_default && (
                        <span className="rounded-full border border-ink bg-mint px-2 py-0.5 text-[10px] font-black">UTAMA</span>
                      )}
                      <span className="rounded-full border border-ink/30 bg-paper-muted px-2 py-0.5 text-[10px] font-black">
                        {p.template_count} template
                      </span>
                    </div>
                    {p.description && <p className="mt-0.5 truncate text-[11px] font-semibold text-ink/65">{p.description}</p>}
                  </div>
                  <div className="flex shrink-0 gap-1.5">
                    <button
                      type="button"
                      onClick={() => {
                        setPkgEditId(p.id);
                        setPkgName(p.name);
                        setPkgDesc(p.description || '');
                      }}
                      className="pop-btn bg-lemon-soft p-1.5"
                      aria-label={`Edit paket ${p.name}`}
                    >
                      <Edit3 className="h-3.5 w-3.5" />
                    </button>
                    {!p.is_default && (
                      <button
                        type="button"
                        onClick={() => setDeleteTarget({ kind: 'package', id: p.id, label: p.name })}
                        className="pop-btn bg-danger-bg p-1.5 text-danger"
                        aria-label={`Hapus paket ${p.name}`}
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}

      {/* Confirm Delete Modal */}
      {deleteTarget && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget) setDeleteTarget(null);
          }}
        >
          <div className="pop-card w-full max-w-sm space-y-4 p-5">
            <h3 className="text-lg font-black text-ink">Konfirmasi Hapus</h3>
            <p className="text-xs font-semibold leading-relaxed text-ink/80">
              {deleteTarget.kind === 'template'
                ? `Hapus permanen template "${deleteTarget.label}" beserta lampiran gambarnya?`
                : `Hapus paket "${deleteTarget.label}"? Seluruh template di dalam paket ini akan dipindahkan ke paket bawaan (Umum / Default).`}
            </p>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setDeleteTarget(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">
                Batal
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={handleConfirmDelete}
                className="pop-btn bg-danger px-4 py-1.5 text-xs text-white"
              >
                Ya, Hapus
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
