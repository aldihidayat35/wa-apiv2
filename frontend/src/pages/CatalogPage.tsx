import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { CheckCircle2, Clock, Edit3, History, Package, Plus, Power, RotateCcw, Search, Trash2, X } from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID, formatRupiah } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';

interface FormConfigField {
  key: string;
  label: string;
  aliases?: string[];
  required: boolean;
}

interface FormConfig {
  template_code?: string;
  form_text?: string;
  required_fields?: FormConfigField[];
  optional_fields?: string[];
}

interface ServiceItem {
  id: string;
  brand_id: string;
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
  inactive_reason?: string;
  description: string;
  form_config?: FormConfig;
}

interface PriceVer {
  id: string;
  version: number;
  price: number;
  created_at: string;
}

interface FormState {
  brand_id: string;
  code: string;
  name: string;
  category: string;
  skill_required: string;
  unit: string;
  base_price: string;
  duration_days: string;
  revision_limit: string;
  description: string;
  is_fixed_price: boolean;
  is_active: boolean;
  inactive_reason: string;
  form_template_code: string;
  form_required_labels: string;
  form_text: string;
}

const EMPTY_FORM = (brandId: string): FormState => ({
  brand_id: brandId,
  code: '',
  name: '',
  category: '',
  skill_required: 'makalah',
  unit: 'paket',
  base_price: '50000',
  duration_days: '2',
  revision_limit: '1',
  description: '',
  is_fixed_price: true,
  is_active: true,
  inactive_reason: '',
  form_template_code: '',
  form_required_labels: '',
  form_text: '',
});

function formatRevisionLabel(limit: number): string {
  if (limit >= 99) return 'Free Revisi sampai ACC';
  if (limit <= 0) return 'Tanpa revisi';
  return `Revisi ${limit}x`;
}

export function CatalogPage() {
  const { timezone } = useAuth();
  const { brands, activeBrandId, isAllBrands, brandQueryParam, requireSingleBrand } = useBrand();
  const { toast } = useToast();

  const [services, setServices] = useState<ServiceItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [search, setSearch] = useState('');
  const [selectedCategory, setSelectedCategory] = useState('all');
  const [statusFilter, setStatusFilter] = useState<'all' | 'active' | 'inactive'>('all');
  const [togglingId, setTogglingId] = useState<string | null>(null);
  const [priceHist, setPriceHist] = useState<Record<string, PriceVer[] | undefined>>({});

  // Create / Edit modal state
  const [modalMode, setModalMode] = useState<'create' | 'edit' | null>(null);
  const [editingId, setEditingId] = useState<string | null>(null);
  const [form, setForm] = useState<FormState>(() => EMPTY_FORM(''));
  const [submitting, setSubmitting] = useState(false);

  // Delete confirm modal state
  const [deleteTarget, setDeleteTarget] = useState<ServiceItem | null>(null);
  const [deleting, setDeleting] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await apiFetch<{ items: ServiceItem[] }>(`/api/v1/services${brandQueryParam('?')}`);
      setServices(res.items || []);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat katalog layanan.');
    } finally {
      setLoading(false);
    }
  }, [brandQueryParam, toast]);

  useEffect(() => {
    setSelectedCategory('all');
    void load();
  }, [load, activeBrandId]);

  const categories = useMemo(() => {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const s of services) {
      const c = s.category || 'Umum';
      if (!seen.has(c)) {
        seen.add(c);
        out.push(c);
      }
    }
    return out;
  }, [services]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return services.filter((s) => {
      if (statusFilter === 'active' && !s.is_active) return false;
      if (statusFilter === 'inactive' && s.is_active) return false;
      if (selectedCategory !== 'all' && (s.category || 'Umum') !== selectedCategory) return false;
      if (!q) return true;
      return (
        s.name.toLowerCase().includes(q) ||
        s.code.toLowerCase().includes(q) ||
        (s.category || '').toLowerCase().includes(q) ||
        (s.skill_required || '').toLowerCase().includes(q) ||
        (s.description || '').toLowerCase().includes(q) ||
        (s.inactive_reason || '').toLowerCase().includes(q)
      );
    });
  }, [services, search, selectedCategory, statusFilter]);

  const grouped = useMemo(() => {
    const map = new Map<string, ServiceItem[]>();
    for (const s of filtered) {
      const cat = s.category || 'Umum';
      const arr = map.get(cat) || [];
      arr.push(s);
      map.set(cat, arr);
    }
    return Array.from(map.entries());
  }, [filtered]);

  const activeCount = useMemo(() => services.filter((s) => s.is_active).length, [services]);
  const inactiveCount = useMemo(() => services.filter((s) => !s.is_active).length, [services]);

  const handleToggleActive = async (svc: ServiceItem) => {
    setTogglingId(svc.id);
    try {
      const nextActive = !svc.is_active;
      await apiFetch(`/api/v1/services/${svc.id}`, {
        method: 'PUT',
        body: JSON.stringify({ is_active: nextActive }),
      });
      toast.success(
        nextActive
          ? `Layanan "${svc.name}" diaktifkan kembali.`
          : `Layanan "${svc.name}" dinonaktifkan (stok kosong). AI otomatis tahu.`
      );
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mengubah status layanan.');
    } finally {
      setTogglingId(null);
    }
  };

  const openCreateModal = () => {
    requireSingleBrand((pickedBrandId) => {
      setEditingId(null);
      setForm(EMPTY_FORM(pickedBrandId));
      setModalMode('create');
    }, 'Pilih Brand untuk Layanan Baru');
  };

  const openEditModal = (svc: ServiceItem) => {
    setEditingId(svc.id);
    const reqLabels = (svc.form_config?.required_fields || [])
      .filter((f) => f.required !== false)
      .map((f) => f.label)
      .join(', ');
    setForm({
      brand_id: svc.brand_id,
      code: svc.code,
      name: svc.name,
      category: svc.category || 'Umum',
      skill_required: svc.skill_required,
      unit: svc.unit,
      base_price: String(svc.base_price),
      duration_days: String(svc.duration_days),
      revision_limit: String(svc.revision_limit),
      description: svc.description || '',
      is_fixed_price: svc.is_fixed_price,
      is_active: svc.is_active,
      inactive_reason: svc.inactive_reason || '',
      form_template_code: svc.form_config?.template_code || '',
      form_required_labels: reqLabels,
      form_text: svc.form_config?.form_text || '',
    });
    setModalMode('edit');
  };

  const buildFormConfigPayload = (f: FormState): FormConfig => {
    const labels = f.form_required_labels
      .split(',')
      .map((x) => x.trim())
      .filter(Boolean);
    const required_fields: FormConfigField[] = labels.map((lbl) => ({
      key: lbl
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '_')
        .replace(/^_+|_+$/g, ''),
      label: lbl,
      aliases: [lbl.toLowerCase()],
      required: true,
    }));
    return {
      template_code: f.form_template_code.trim().toUpperCase(),
      form_text: f.form_text.trim(),
      required_fields,
    };
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setSubmitting(true);
    try {
      const form_config = buildFormConfigPayload(form);
      if (modalMode === 'create') {
        await apiFetch('/api/v1/services', {
          method: 'POST',
          body: JSON.stringify({
            brand_id: form.brand_id,
            code: form.code.trim(),
            name: form.name.trim(),
            category: form.category.trim() || 'Umum',
            skill_required: form.skill_required.trim(),
            unit: form.unit.trim() || 'paket',
            base_price: Number(form.base_price) || 0,
            duration_days: Number(form.duration_days) || 1,
            revision_limit: Number(form.revision_limit) || 0,
            description: form.description.trim(),
            is_fixed_price: form.is_fixed_price,
            inactive_reason: form.inactive_reason.trim(),
            form_config,
          }),
        });
        toast.success(`Layanan "${form.name.trim()}" berhasil ditambahkan.`);
      } else if (modalMode === 'edit' && editingId) {
        await apiFetch(`/api/v1/services/${editingId}`, {
          method: 'PUT',
          body: JSON.stringify({
            name: form.name.trim(),
            category: form.category.trim() || 'Umum',
            skill_required: form.skill_required.trim(),
            unit: form.unit.trim() || 'paket',
            base_price: Number(form.base_price) || 0,
            duration_days: Number(form.duration_days) || 1,
            revision_limit: Number(form.revision_limit) || 0,
            description: form.description.trim(),
            is_fixed_price: form.is_fixed_price,
            is_active: form.is_active,
            inactive_reason: form.inactive_reason.trim(),
            form_config,
          }),
        });
        toast.success(`Perubahan & versi harga baru "${form.name.trim()}" disimpan.`);
      }
      setModalMode(null);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan layanan.');
    } finally {
      setSubmitting(false);
    }
  };

  const handleConfirmDelete = async () => {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await apiFetch(`/api/v1/services/${deleteTarget.id}`, { method: 'DELETE' });
      toast.success(`Layanan "${deleteTarget.name}" dihapus dari katalog.`);
      setDeleteTarget(null);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menghapus layanan.');
    } finally {
      setDeleting(false);
    }
  };

  const togglePriceHistory = async (svcId: string) => {
    if (priceHist[svcId]) {
      setPriceHist((prev) => ({ ...prev, [svcId]: undefined }));
      return;
    }
    try {
      const res = await apiFetch<{ items: PriceVer[] }>(`/api/v1/services/${svcId}/price-versions`);
      setPriceHist((prev) => ({ ...prev, [svcId]: res.items || [] }));
    } catch {
      toast.error('Gagal memuat riwayat harga.');
    }
  };

  const activeFormBrand = brands.find((b) => b.id === form.brand_id);

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      {/* Header */}
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <h1 className="flex items-center gap-2 text-2xl font-black text-ink">
            <span className="flex h-9 w-9 items-center justify-center rounded-[12px] border-2 border-ink bg-lemon shadow-pop-sm">
              <Package className="h-5 w-5" strokeWidth={2.4} />
            </span>
            Katalog Layanan
          </h1>
          <p className="mt-1 text-sm font-semibold text-ink/70">
            Daftar layanan & harga resmi per brand yang otomatis dipakai oleh pesanan dan AI Agent.
          </p>
        </div>
        <button
          type="button"
          onClick={openCreateModal}
          className="pop-btn inline-flex items-center gap-1.5 bg-mint px-4 py-2 text-xs font-black text-ink"
        >
          <Plus className="h-4 w-4" strokeWidth={2.6} /> Tambah Layanan
        </button>
      </div>

      {/* KPI Pills */}
      <div className="flex flex-wrap gap-2.5">
        <div className="inline-flex items-center gap-2 rounded-full border-2 border-ink bg-paper px-3.5 py-1.5 text-xs font-black shadow-pop-sm">
          <Package className="h-3.5 w-3.5" />
          Total Layanan: <span className="rounded-full border border-ink bg-lemon px-2 py-0.5 text-[11px]">{services.length}</span>
        </div>
        <div className="inline-flex items-center gap-2 rounded-full border-2 border-ink bg-paper px-3.5 py-1.5 text-xs font-black shadow-pop-sm">
          <CheckCircle2 className="h-3.5 w-3.5 text-success" />
          Aktif: <span className="rounded-full border border-ink bg-success-bg px-2 py-0.5 text-[11px] text-success">{activeCount}</span>
        </div>
        <div className="inline-flex items-center gap-2 rounded-full border-2 border-ink bg-paper px-3.5 py-1.5 text-xs font-black shadow-pop-sm">
          <Power className="h-3.5 w-3.5 text-danger" />
          Kosong: <span className="rounded-full border border-ink bg-danger-bg px-2 py-0.5 text-[11px] text-danger">{inactiveCount}</span>
        </div>
        <div className="inline-flex items-center gap-2 rounded-full border-2 border-ink bg-paper px-3.5 py-1.5 text-xs font-black shadow-pop-sm">
          Kategori: <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[11px]">{categories.length}</span>
        </div>
      </div>

      {/* Search + Status & Category Filter Pills */}
      <div className="pop-card space-y-3 bg-paper p-4">
        <div className="flex flex-wrap items-center justify-between gap-2.5">
          <div className="relative w-full max-w-md">
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/60" />
            <input
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder="Cari layanan, kode, kategori, atau catatan…"
              className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper-muted/50 pl-9 pr-3 text-xs font-bold"
            />
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            {([
              { id: 'all', label: `Semua (${services.length})`, activeCls: 'bg-mint shadow-pop-sm' },
              { id: 'active', label: `Aktif (${activeCount})`, activeCls: 'bg-success-bg text-success shadow-pop-sm' },
              { id: 'inactive', label: `Kosong (${inactiveCount})`, activeCls: 'bg-danger-bg text-danger shadow-pop-sm' },
            ] as const).map((tab) => (
              <button
                key={tab.id}
                type="button"
                onClick={() => setStatusFilter(tab.id)}
                className={cn(
                  'rounded-full border-2 border-ink px-3 py-1 text-[11px] font-black transition-colors',
                  statusFilter === tab.id ? tab.activeCls : 'bg-paper hover:bg-paper-muted'
                )}
              >
                {tab.label}
              </button>
            ))}
          </div>
        </div>
        <div className="flex flex-wrap gap-1.5">
          <button
            type="button"
            onClick={() => setSelectedCategory('all')}
            className={cn(
              'rounded-full border-2 border-ink px-3 py-1 text-[11px] font-black transition-colors',
              selectedCategory === 'all' ? 'bg-mint shadow-pop-sm' : 'bg-paper hover:bg-paper-muted'
            )}
          >
            Semua ({services.length})
          </button>
          {categories.map((cat) => {
            const count = services.filter((s) => (s.category || 'Umum') === cat).length;
            return (
              <button
                key={cat}
                type="button"
                onClick={() => setSelectedCategory(cat)}
                className={cn(
                  'rounded-full border-2 border-ink px-3 py-1 text-[11px] font-black transition-colors',
                  selectedCategory === cat ? 'bg-lemon shadow-pop-sm' : 'bg-paper hover:bg-paper-muted'
                )}
              >
                {cat} ({count})
              </button>
            );
          })}
        </div>
      </div>

      {/* Grouped Service Cards */}
      {loading ? (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="pop-card h-36 animate-pulse bg-paper-muted" />
          ))}
        </div>
      ) : grouped.length === 0 ? (
        <div className="pop-card p-8 text-center">
          <p className="text-sm font-black text-ink/70">Belum ada layanan yang sesuai dengan filter.</p>
          <button type="button" onClick={openCreateModal} className="pop-btn mt-3 inline-flex items-center gap-1 bg-lemon px-4 py-2 text-xs">
            <Plus className="h-4 w-4" /> Tambah Layanan Pertama
          </button>
        </div>
      ) : (
        <div className="space-y-6">
          {grouped.map(([cat, items]) => (
            <section key={cat} className="space-y-3">
              <div className="flex items-center justify-between gap-2 border-b-2 border-ink pb-1.5">
                <h2 className="text-base font-black text-ink">{cat}</h2>
                <span className="rounded-full border-2 border-ink bg-paper px-2.5 py-0.5 text-[11px] font-black">
                  {items.length} layanan
                </span>
              </div>

              <div className="grid grid-cols-1 gap-3.5 md:grid-cols-2">
                {items.map((s) => (
                  <article key={s.id} className={cn('pop-card flex flex-col justify-between p-4', !s.is_active && 'opacity-70')}>
                    <div>
                      {/* Top badges */}
                      <div className="flex flex-wrap items-center gap-1.5">
                        {isAllBrands && s.brand_name && <BrandBadge name={s.brand_name} color={s.brand_color} />}
                        <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[10px] font-black">
                          {s.code}
                        </span>
                        <span className="rounded-full border border-ink/50 bg-paper-muted px-2 py-0.5 text-[10px] font-bold">
                          {s.skill_required}
                        </span>
                        <span
                          className={cn(
                            'rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                            s.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                          )}
                        >
                          {s.is_active ? 'Aktif' : 'Kosong / Nonaktif'}
                        </span>
                        <span
                          className={cn(
                            'rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                            s.is_fixed_price ? 'bg-mint-soft' : 'bg-lemon-soft'
                          )}
                        >
                          {s.is_fixed_price ? 'Harga Tetap' : 'Harga Fleksibel'}
                        </span>
                      </div>

                      {/* Name + Price */}
                      <div className="mt-2.5 flex items-start justify-between gap-3">
                        <h3 className="text-[15px] font-black leading-snug text-ink">{s.name}</h3>
                        <div className="shrink-0 text-right">
                          <div className="text-base font-black text-success">
                            {s.is_fixed_price ? '' : 'Mulai '}
                            {formatRupiah(s.base_price)}
                          </div>
                          <div className="text-[10px] font-bold text-ink/60">/ {s.unit}</div>
                        </div>
                      </div>

                      {/* Description */}
                      {s.description && (
                        <p className="mt-1.5 text-xs font-semibold leading-relaxed text-ink/75">
                          {s.description}
                        </p>
                      )}

                      {!s.is_active && s.inactive_reason && (
                        <div className="mt-2 rounded-[8px] border border-danger/50 bg-danger-bg px-2.5 py-1.5 text-[11px] font-bold text-danger">
                          Alasan kosong: {s.inactive_reason}
                        </div>
                      )}

                      {/* Meta */}
                      <div className="mt-2.5 flex flex-wrap items-center gap-3 text-[11px] font-bold text-ink/70">
                        <span className="inline-flex items-center gap-1">
                          <Clock className="h-3.5 w-3.5" /> {s.duration_days} hari
                        </span>
                        <span className="inline-flex items-center gap-1">
                          <RotateCcw className="h-3.5 w-3.5" /> {formatRevisionLabel(s.revision_limit)}
                        </span>
                      </div>
                    </div>

                    {/* Footer actions */}
                    <div className="mt-3.5 flex flex-wrap items-center justify-between gap-2 border-t border-warm-line pt-2.5">
                      <button
                        type="button"
                        onClick={() => void togglePriceHistory(s.id)}
                        className="pop-btn inline-flex items-center gap-1 bg-paper-muted px-2.5 py-1 text-[11px]"
                      >
                        <History className="h-3.5 w-3.5" /> Riwayat Harga
                      </button>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          disabled={togglingId === s.id}
                          onClick={() => void handleToggleActive(s)}
                          className={cn(
                            'pop-btn inline-flex items-center gap-1 px-2.5 py-1 text-[11px] disabled:opacity-60',
                            s.is_active ? 'bg-danger-bg text-danger' : 'bg-mint text-ink'
                          )}
                        >
                          <Power className="h-3.5 w-3.5" />
                          {togglingId === s.id ? 'Menyimpan…' : s.is_active ? 'Nonaktifkan' : 'Aktifkan'}
                        </button>
                        <button
                          type="button"
                          onClick={() => openEditModal(s)}
                          className="pop-btn inline-flex items-center gap-1 bg-lemon px-2.5 py-1 text-[11px]"
                        >
                          <Edit3 className="h-3.5 w-3.5" /> Edit
                        </button>
                        <button
                          type="button"
                          onClick={() => setDeleteTarget(s)}
                          aria-label={`Hapus ${s.name}`}
                          className="pop-btn inline-flex items-center gap-1 bg-danger-bg px-2.5 py-1 text-[11px] text-danger"
                        >
                          <Trash2 className="h-3.5 w-3.5" /> Hapus
                        </button>
                      </div>
                    </div>

                    {priceHist[s.id] && (
                      <div className="mt-2.5 space-y-1 rounded-[10px] border border-ink/30 bg-paper-muted p-2.5 text-[11px] font-bold">
                        {priceHist[s.id]!.length === 0 ? (
                          <div>Belum ada perubahan versi tercatat.</div>
                        ) : (
                          priceHist[s.id]!.map((pv) => (
                            <div key={pv.id} className="flex justify-between gap-2">
                              <span>
                                v{pv.version} · {formatDateTimeID(pv.created_at, timezone)}
                              </span>
                              <span className="font-black">{formatRupiah(pv.price)}</span>
                            </div>
                          ))
                        )}
                      </div>
                    )}
                  </article>
                ))}
              </div>
            </section>
          ))}
        </div>
      )}

      {/* Create / Edit Modal */}
      {modalMode && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleSubmit} className="pop-card max-h-[90vh] w-full max-w-xl space-y-3 overflow-y-auto bg-paper p-5">
            <div className="flex items-start justify-between gap-2">
              <div>
                <h2 className="text-xl font-black">
                  {modalMode === 'create' ? 'Tambah Layanan Baru' : 'Edit Layanan'}
                </h2>
                {activeFormBrand && (
                  <div className="mt-1">
                    <BrandBadge name={activeFormBrand.name} color={activeFormBrand.color_token} />
                  </div>
                )}
              </div>
              <button type="button" onClick={() => setModalMode(null)} aria-label="Tutup">
                <X className="h-5 w-5" />
              </button>
            </div>

            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
              <label className="text-[11px] font-black uppercase">
                Kode Layanan
                <input
                  required
                  disabled={modalMode === 'edit'}
                  placeholder="Mis. TKT-MAKALAH"
                  value={form.code}
                  onChange={(e) => setForm((f) => ({ ...f, code: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold disabled:bg-paper-muted disabled:opacity-70"
                />
              </label>
              <label className="text-[11px] font-black uppercase sm:col-span-2">
                Nama Layanan
                <input
                  required
                  placeholder="Mis. Review Jurnal / CJR"
                  value={form.name}
                  onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <label className="text-[11px] font-black uppercase sm:col-span-2">
                Kategori
                <input
                  required
                  list="catalog-category-suggestions"
                  placeholder="Pilih atau ketik kategori baru…"
                  value={form.category}
                  onChange={(e) => setForm((f) => ({ ...f, category: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
                <datalist id="catalog-category-suggestions">
                  {categories.map((cat) => (
                    <option key={cat} value={cat} />
                  ))}
                </datalist>
              </label>

              <label className="text-[11px] font-black uppercase">
                Skill Wajib
                <input
                  required
                  placeholder="Mis. makalah"
                  value={form.skill_required}
                  onChange={(e) => setForm((f) => ({ ...f, skill_required: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <label className="text-[11px] font-black uppercase">
                Harga (Rp)
                <input
                  required
                  type="number"
                  min={0}
                  value={form.base_price}
                  onChange={(e) => setForm((f) => ({ ...f, base_price: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <label className="text-[11px] font-black uppercase">
                Satuan
                <input
                  required
                  placeholder="paket / menit / bab"
                  value={form.unit}
                  onChange={(e) => setForm((f) => ({ ...f, unit: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <label className="text-[11px] font-black uppercase">
                Durasi (hari)
                <input
                  required
                  type="number"
                  min={1}
                  value={form.duration_days}
                  onChange={(e) => setForm((f) => ({ ...f, duration_days: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <label className="text-[11px] font-black uppercase sm:col-span-3">
                Batas Revisi Gratis <span className="font-bold normal-case text-ink/60">(isi 99 untuk Free Revisi sampai ACC)</span>
                <input
                  type="number"
                  min={0}
                  value={form.revision_limit}
                  onChange={(e) => setForm((f) => ({ ...f, revision_limit: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>

              <label className="text-[11px] font-black uppercase sm:col-span-3">
                Catatan / Deskripsi
                <textarea
                  rows={2}
                  placeholder="Mis. Garansi plagiat di bawah 20%, atau jika banyak ada biaya khusus."
                  value={form.description}
                  onChange={(e) => setForm((f) => ({ ...f, description: e.target.value }))}
                  className="pop-focus mt-0.5 w-full rounded-[8px] border-2 border-ink bg-paper px-3 py-2 text-xs font-bold"
                />
              </label>

              <div className="sm:col-span-3 rounded-[10px] border-2 border-ink/30 bg-paper-muted/60 p-3 space-y-2">
                <div className="text-[11px] font-black uppercase text-ink">Konfigurasi Formulir Order (Tahap 1)</div>
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                  <label className="text-[10px] font-black uppercase">
                    Kode Template (opsional)
                    <input
                      placeholder="Mis. ARTIKEL"
                      value={form.form_template_code}
                      onChange={(e) => setForm((f) => ({ ...f, form_template_code: e.target.value }))}
                      className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
                    />
                  </label>
                  <label className="text-[10px] font-black uppercase sm:col-span-2">
                    Kolom Wajib (pisah dengan koma)
                    <input
                      placeholder="Mis. Judul Artikel, Nama Penulis, Email"
                      value={form.form_required_labels}
                      onChange={(e) => setForm((f) => ({ ...f, form_required_labels: e.target.value }))}
                      className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
                    />
                  </label>
                </div>
                <label className="block text-[10px] font-black uppercase">
                  Teks Formulir Kustom (opsional — kosongkan jika memakai kode template)
                  <textarea
                    rows={2}
                    placeholder="FORMAT ORDER..."
                    value={form.form_text}
                    onChange={(e) => setForm((f) => ({ ...f, form_text: e.target.value }))}
                    className="pop-focus mt-0.5 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 py-1.5 text-xs font-bold"
                  />
                </label>
              </div>
            </div>

            <div className="grid grid-cols-1 gap-3">
              <label className="block text-[11px] font-black uppercase text-ink">
                Catatan Nonaktif / Alasan Kosong (Opsional)
                <input
                  placeholder="Mis. slot habis sampai besok / maintenance (opsional)"
                  value={form.inactive_reason}
                  onChange={(e) => setForm((f) => ({ ...f, inactive_reason: e.target.value }))}
                  className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                />
              </label>
            </div>

            <div className="flex flex-wrap items-center gap-4 pt-1 text-xs font-bold">
              <label className="inline-flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={form.is_fixed_price}
                  onChange={(e) => setForm((f) => ({ ...f, is_fixed_price: e.target.checked }))}
                />
                Harga tetap (matikan untuk "Harga Fleksibel" — AI wajib cek harga fix & DP ke Owner sebelum deal)
              </label>
              {modalMode === 'edit' && (
                <label className="inline-flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={form.is_active}
                    onChange={(e) => setForm((f) => ({ ...f, is_active: e.target.checked }))}
                  />
                  Layanan aktif
                </label>
              )}
            </div>

            <div className="flex justify-end gap-2 border-t border-warm-line pt-3">
              <button type="button" onClick={() => setModalMode(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">
                Batal
              </button>
              <button type="submit" disabled={submitting} className="pop-btn bg-lemon px-4 py-1.5 text-xs disabled:opacity-60">
                {submitting ? 'Menyimpan…' : modalMode === 'create' ? 'Simpan Layanan' : 'Simpan Versi Baru'}
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Delete Confirmation Modal */}
      {deleteTarget && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md space-y-3 bg-paper p-5">
            <h2 className="text-lg font-black text-danger">Hapus Layanan?</h2>
            <p className="text-xs font-semibold leading-relaxed text-ink/80">
              Layanan <strong>{deleteTarget.name}</strong> ({deleteTarget.code}) akan dihapus permanen dari katalog.
              Pesanan lama yang pernah menggunakan layanan ini <strong>tetap aman</strong> dan tidak ikut terhapus.
            </p>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setDeleteTarget(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">
                Batal
              </button>
              <button
                type="button"
                disabled={deleting}
                onClick={() => void handleConfirmDelete()}
                className="pop-btn bg-danger px-4 py-1.5 text-xs text-paper disabled:opacity-60"
              >
                {deleting ? 'Menghapus…' : 'Ya, Hapus'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
