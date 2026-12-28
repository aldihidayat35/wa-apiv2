import React, { useCallback, useEffect, useState } from 'react';
import {
  Check,
  Edit3,
  Plus,
  Store,
  Users,
  X,
  MessageSquare,
  Layers,
  ShoppingBag,
  Plug,
} from 'lucide-react';
import { apiFetch } from '../lib/api';
import { Brand, brandBgClass, brandDotClass, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';
import { cn } from '../lib/utils';

interface UserRow {
  id: string;
  full_name: string;
  email: string;
  role: 'owner' | 'worker' | 'affiliate';
  is_active: boolean;
}

interface AssignmentRow {
  user_id: string;
  full_name: string;
  email: string;
  role: string;
  is_active: boolean;
  can_cs: boolean;
}

const COLOR_OPTIONS = [
  { value: 'mint', label: 'Mint Green' },
  { value: 'lilac', label: 'Lilac Purple' },
  { value: 'lemon', label: 'Lemon Yellow' },
  { value: 'sky', label: 'Sky Blue' },
  { value: 'coral', label: 'Coral Peach' },
];

export function BrandsPage() {
  const { brands, refreshBrands, setBrandId } = useBrand();
  const { toast } = useToast();

  const [users, setUsers] = useState<UserRow[]>([]);
  const [createOpen, setCreateOpen] = useState(false);
  const [editing, setEditing] = useState<Brand | null>(null);
  const [assignBrand, setAssignBrand] = useState<Brand | null>(null);
  const [assignments, setAssignments] = useState<Record<string, { assigned: boolean; can_cs: boolean }>>({});
  const [saving, setSaving] = useState(false);

  const [form, setForm] = useState({
    name: '',
    slug: '',
    tagline: '',
    color_token: 'lilac',
    admin_contact_name: '',
    admin_contact_phone: '',
    dp_min_percent: '20',
    dp_max_percent: '30',
    dp_rounding_step: '0',
  });

  const loadUsers = useCallback(async () => {
    try {
      const res = await apiFetch<{ items: UserRow[] }>('/api/v1/users');
      setUsers((res.items || []).filter((u) => u.role !== 'owner'));
    } catch {
      // ignore
    }
  }, []);

  useEffect(() => {
    void refreshBrands();
    void loadUsers();
  }, [refreshBrands, loadUsers]);

  const openCreate = () => {
    setForm({
      name: '', slug: '', tagline: '', color_token: 'lilac',
      admin_contact_name: '', admin_contact_phone: '',
      dp_min_percent: '20', dp_max_percent: '30', dp_rounding_step: '0',
    });
    setCreateOpen(true);
  };

  const openEdit = (b: Brand) => {
    const ps = (b.payment_settings || {}) as Record<string, unknown>;
    setForm({
      name: b.name,
      slug: b.slug,
      tagline: b.tagline || '',
      color_token: b.color_token || 'mint',
      admin_contact_name: b.admin_contact_name || '',
      admin_contact_phone: b.admin_contact_phone || '',
      dp_min_percent: String(ps.dp_min_percent ?? 20),
      dp_max_percent: String(ps.dp_max_percent ?? 30),
      dp_rounding_step: String(ps.dp_rounding_step ?? 0),
    });
    setEditing(b);
  };

  const handleSaveCreate = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form.name.trim()) return;
    setSaving(true);
    try {
      await apiFetch('/api/v1/brands', {
        method: 'POST',
        body: JSON.stringify(form),
      });
      await refreshBrands();
      setCreateOpen(false);
      toast.success(`Brand "${form.name.trim()}" berhasil didaftarkan dan otomatis tersedia di Pelatihan AI.`);
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : 'Gagal menambah brand');
    } finally {
      setSaving(false);
    }
  };

  const handleSaveEdit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editing || !form.name.trim()) return;
    setSaving(true);
    try {
      const minPct = Math.max(20, Math.min(30, Number(form.dp_min_percent) || 20));
      const maxPct = Math.max(minPct, Math.min(30, Number(form.dp_max_percent) || 30));
      const roundStep = Math.max(0, Number(form.dp_rounding_step) || 0);
      await apiFetch(`/api/v1/brands/${editing.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: form.name.trim(),
          tagline: form.tagline.trim(),
          color_token: form.color_token,
          admin_contact_name: form.admin_contact_name.trim(),
          admin_contact_phone: form.admin_contact_phone.trim(),
          payment_settings: {
            ...(editing.payment_settings || {}),
            dp_min_percent: minPct,
            dp_max_percent: maxPct,
            dp_rounding_strategy: roundStep > 0 ? 'fixed_step_in_range' : 'auto_round_in_range',
            dp_rounding_step: roundStep,
            dp_rule_configured: true,
          },
        }),
      });
      await refreshBrands();
      setEditing(null);
      toast.success(`Profil brand "${form.name.trim()}" diperbarui. Riwayat tetap utuh.`);
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : 'Gagal memperbarui brand');
    } finally {
      setSaving(false);
    }
  };

  const openAssignments = async (b: Brand) => {
    setAssignBrand(b);
    try {
      const res = await apiFetch<{ items: AssignmentRow[] }>(`/api/v1/brands/${b.id}/assignments`);
      const map: Record<string, { assigned: boolean; can_cs: boolean }> = {};
      for (const u of users) {
        map[u.id] = { assigned: false, can_cs: false };
      }
      for (const row of res.items || []) {
        map[row.user_id] = { assigned: true, can_cs: row.can_cs };
      }
      setAssignments(map);
    } catch {
      toast.error('Gagal memuat penugasan tim brand');
    }
  };

  const handleSaveAssignments = async () => {
    if (!assignBrand) return;
    setSaving(true);
    try {
      const list = Object.entries(assignments)
        .filter(([, v]) => v.assigned)
        .map(([user_id, v]) => ({ user_id, can_cs: v.can_cs }));
      await apiFetch(`/api/v1/brands/${assignBrand.id}/assignments`, {
        method: 'PUT',
        body: JSON.stringify({ assignments: list }),
      });
      await refreshBrands();
      setAssignBrand(null);
      toast.success(`Penugasan tim untuk brand "${assignBrand.name}" disimpan.`);
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : 'Gagal menyimpan penugasan');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-2xl font-black tracking-tight">Manajemen Brand</h1>
          <p className="text-sm font-semibold text-ink/70">
            Daftarkan brand sekali di sini. Setiap brand otomatis muncul di pemilih header, Pelatihan AI, Template, Katalog, dan Laporan.
          </p>
        </div>
        <button type="button" onClick={openCreate} className="pop-btn flex items-center gap-2 bg-lemon px-4 py-2.5 text-sm font-black">
          <Plus className="h-4 w-4" strokeWidth={2.8} />
          Tambah Brand
        </button>
      </div>

      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        {brands.map((b) => (
          <div key={b.id} className="pop-card flex flex-col justify-between bg-paper p-5">
            <div>
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-2.5">
                  <div className={cn('flex h-11 w-11 items-center justify-center rounded-xl border-2 border-ink', brandBgClass(b.color_token))}>
                    <Store className="h-5 w-5" strokeWidth={2.4} />
                  </div>
                  <div>
                    <div className="flex items-center gap-1.5">
                      <h2 className="text-base font-black leading-tight">{b.name}</h2>
                      {b.is_default && (
                        <span className="rounded-full border border-ink bg-lemon px-1.5 py-0.5 text-[10px] font-black">UTAMA</span>
                      )}
                    </div>
                    <p className="text-[11px] font-bold text-ink/60">/{b.slug}</p>
                  </div>
                </div>
                <span className={cn('h-3.5 w-3.5 shrink-0 rounded-full border-2 border-ink', brandDotClass(b.color_token))} />
              </div>

              <p className="mt-3 min-h-[36px] text-xs font-semibold text-ink/80">
                {b.tagline || 'Belum ada deskripsi brand.'}
              </p>

              {(b.admin_contact_name || b.admin_contact_phone) && (
                <div className="mt-2 rounded-lg border border-ink/20 bg-paper-muted px-2.5 py-1.5 text-[11px] font-bold text-ink/75">
                  Admin Info: {b.admin_contact_name || '-'} {b.admin_contact_phone ? `(${b.admin_contact_phone})` : ''}
                </div>
              )}

              <div className="mt-4 grid grid-cols-2 gap-2 text-xs font-bold">
                <div className="flex items-center gap-1.5 rounded-lg border-2 border-ink/15 bg-paper-muted px-2.5 py-1.5">
                  <Plug className="h-3.5 w-3.5" /> {b.device_count ?? 0} Nomor WA
                </div>
                <div className="flex items-center gap-1.5 rounded-lg border-2 border-ink/15 bg-paper-muted px-2.5 py-1.5">
                  <ShoppingBag className="h-3.5 w-3.5" /> {b.order_count ?? 0} Pesanan
                </div>
                <div className="flex items-center gap-1.5 rounded-lg border-2 border-ink/15 bg-paper-muted px-2.5 py-1.5">
                  <Layers className="h-3.5 w-3.5" /> {b.template_count ?? 0} Template
                </div>
                <div className="flex items-center gap-1.5 rounded-lg border-2 border-ink/15 bg-paper-muted px-2.5 py-1.5">
                  <Users className="h-3.5 w-3.5" /> {b.team_count ?? 0} Tim
                </div>
              </div>
            </div>

            <div className="mt-4 flex flex-wrap gap-2 border-t-2 border-warm-line pt-3">
              <button
                type="button"
                onClick={() => setBrandId(b.id)}
                className="pop-btn flex-1 bg-mint px-3 py-1.5 text-xs font-black"
              >
                Buka Brand
              </button>
              <button
                type="button"
                onClick={() => void openAssignments(b)}
                className="pop-btn flex items-center gap-1 bg-lilac px-3 py-1.5 text-xs font-black"
              >
                <Users className="h-3.5 w-3.5" /> Tim
              </button>
              <button
                type="button"
                onClick={() => openEdit(b)}
                aria-label={`Edit ${b.name}`}
                className="pop-btn flex items-center justify-center bg-paper px-2.5 py-1.5 text-xs font-black"
              >
                <Edit3 className="h-3.5 w-3.5" />
              </button>
            </div>
          </div>
        ))}
      </div>

      {/* Create / Edit Modal */}
      {(createOpen || editing) && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <form
            onSubmit={editing ? handleSaveEdit : handleSaveCreate}
            className="pop-card w-full max-w-md bg-paper p-5"
          >
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">{editing ? `Edit Brand: ${editing.name}` : 'Tambah Brand Baru'}</h2>
              <button
                type="button"
                onClick={() => { setCreateOpen(false); setEditing(null); }}
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper p-0"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 space-y-3">
              <div>
                <label className="mb-1 block text-xs font-black">Nama Brand *</label>
                <input
                  required
                  value={form.name}
                  onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                  placeholder="Contoh: Desain Kreatif"
                  className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-sm font-bold"
                />
              </div>
              {!editing && (
                <div>
                  <label className="mb-1 block text-xs font-black">Slug URL (opsional)</label>
                  <input
                    value={form.slug}
                    onChange={(e) => setForm((f) => ({ ...f, slug: e.target.value }))}
                    placeholder="Otomatis dari nama brand"
                    className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-sm font-bold"
                  />
                </div>
              )}
              <div>
                <label className="mb-1 block text-xs font-black">Deskripsi Singkat</label>
                <textarea
                  rows={2}
                  value={form.tagline}
                  onChange={(e) => setForm((f) => ({ ...f, tagline: e.target.value }))}
                  placeholder="Fokus layanan brand ini"
                  className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-sm font-semibold"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-black">Warna Label Brand</label>
                <PopSelect
                  value={form.color_token}
                  onChange={(v) => setForm((f) => ({ ...f, color_token: v }))}
                  options={COLOR_OPTIONS}
                />
              </div>
              <div className="grid grid-cols-2 gap-2">
                <div>
                  <label className="mb-1 block text-xs font-black">Nama Kontak Admin (Info)</label>
                  <input
                    value={form.admin_contact_name}
                    onChange={(e) => setForm((f) => ({ ...f, admin_contact_name: e.target.value }))}
                    placeholder="Tidak memberi hak akses"
                    className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-xs font-bold"
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-black">Telepon Admin (Info)</label>
                  <input
                    value={form.admin_contact_phone}
                    onChange={(e) => setForm((f) => ({ ...f, admin_contact_phone: e.target.value }))}
                    placeholder="08xx..."
                    className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-xs font-bold"
                  />
                </div>
              </div>
              {editing && (
                <div className="rounded-xl border-2 border-ink/30 bg-paper-muted/60 p-3">
                  <div className="mb-2 text-[11px] font-black uppercase">Aturan DP Tahap 1 (20%–30%)</div>
                  <div className="grid grid-cols-3 gap-2">
                    <label className="text-[10px] font-black">
                      Min (%)
                      <input
                        type="number"
                        min={20}
                        max={30}
                        value={form.dp_min_percent}
                        onChange={(e) => setForm((f) => ({ ...f, dp_min_percent: e.target.value }))}
                        className="mt-0.5 w-full rounded-lg border-2 border-ink bg-paper px-2 py-1 text-xs font-bold"
                      />
                    </label>
                    <label className="text-[10px] font-black">
                      Max (%)
                      <input
                        type="number"
                        min={20}
                        max={30}
                        value={form.dp_max_percent}
                        onChange={(e) => setForm((f) => ({ ...f, dp_max_percent: e.target.value }))}
                        className="mt-0.5 w-full rounded-lg border-2 border-ink bg-paper px-2 py-1 text-xs font-bold"
                      />
                    </label>
                    <label className="text-[10px] font-black">
                      Kelipatan (0=Auto)
                      <input
                        type="number"
                        min={0}
                        step={1000}
                        value={form.dp_rounding_step}
                        onChange={(e) => setForm((f) => ({ ...f, dp_rounding_step: e.target.value }))}
                        className="mt-0.5 w-full rounded-lg border-2 border-ink bg-paper px-2 py-1 text-xs font-bold"
                      />
                    </label>
                  </div>
                </div>
              )}
            </div>

            <div className="mt-5 flex justify-end gap-2">
              <button
                type="button"
                onClick={() => { setCreateOpen(false); setEditing(null); }}
                className="pop-btn bg-paper px-4 py-2 text-xs font-black"
              >
                Batal
              </button>
              <button
                type="submit"
                disabled={saving}
                className="pop-btn bg-mint px-4 py-2 text-xs font-black disabled:opacity-60"
              >
                {saving ? 'Menyimpan…' : 'Simpan Brand'}
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Team Assignments Modal */}
      {assignBrand && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-lg bg-paper p-5">
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-lg font-black">Penugasan Tim — {assignBrand.name}</h2>
                <p className="text-xs font-semibold text-ink/65">
                  Pilih worker & affiliate yang boleh mengakses brand ini. Cabut akses berlaku seketika di server.
                </p>
              </div>
              <button
                type="button"
                onClick={() => setAssignBrand(null)}
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper p-0"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="mt-4 max-h-80 space-y-2 overflow-y-auto pr-1">
              {users.length === 0 ? (
                <p className="py-6 text-center text-xs font-bold text-ink/60">Belum ada akun worker atau affiliate.</p>
              ) : (
                users.map((u) => {
                  const st = assignments[u.id] || { assigned: false, can_cs: false };
                  return (
                    <div key={u.id} className={cn('flex items-center justify-between gap-3 rounded-xl border-2 p-3', st.assigned ? 'border-ink bg-mint-soft/40' : 'border-ink/20 bg-paper')}>
                      <label className="flex flex-1 cursor-pointer items-center gap-2.5">
                        <input
                          type="checkbox"
                          checked={st.assigned}
                          onChange={(e) => setAssignments((prev) => ({
                            ...prev,
                            [u.id]: { assigned: e.target.checked, can_cs: e.target.checked ? (prev[u.id]?.can_cs ?? false) : false },
                          }))}
                          className="h-4 w-4 accent-ink"
                        />
                        <div>
                          <div className="text-sm font-black leading-tight">{u.full_name}</div>
                          <div className="text-[11px] font-bold text-ink/65">
                            {u.email} · <span className="uppercase">{u.role}</span>
                          </div>
                        </div>
                      </label>
                      {u.role === 'worker' && st.assigned && (
                        <label className="flex cursor-pointer items-center gap-1.5 rounded-lg border border-ink bg-paper px-2 py-1 text-[11px] font-black">
                          <input
                            type="checkbox"
                            checked={st.can_cs}
                            onChange={(e) => setAssignments((prev) => ({
                              ...prev,
                              [u.id]: { ...st, can_cs: e.target.checked },
                            }))}
                            className="h-3.5 w-3.5 accent-ink"
                          />
                          <MessageSquare className="h-3 w-3" /> CS Chat
                        </label>
                      )}
                    </div>
                  );
                })
              )}
            </div>

            <div className="mt-5 flex justify-end gap-2">
              <button type="button" onClick={() => setAssignBrand(null)} className="pop-btn bg-paper px-4 py-2 text-xs font-black">
                Batal
              </button>
              <button
                type="button"
                disabled={saving}
                onClick={() => void handleSaveAssignments()}
                className="pop-btn flex items-center gap-1.5 bg-mint px-4 py-2 text-xs font-black disabled:opacity-60"
              >
                <Check className="h-4 w-4" /> {saving ? 'Menyimpan…' : 'Simpan Penugasan'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
export default BrandsPage;
