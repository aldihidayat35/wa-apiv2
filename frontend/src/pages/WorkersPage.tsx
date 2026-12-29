import React, { useCallback, useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Briefcase, Plus, Users, X } from 'lucide-react';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID, formatRupiah } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';
import { PageHeader } from '../components/mint/PageHeader';

interface JobRow {
  id: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  order_id: string;
  order_code: string;
  order_title: string;
  executor_type: string;
  status: string;
  worker_name: string;
  worker_fee: number;
  required_skill: string;
  deadline_at: string | null;
}

interface UserBrandChip {
  brand_id: string;
  brand_name: string;
  color_token: string;
  can_cs: boolean;
}

interface UserRow {
  id: string;
  email: string;
  full_name: string;
  phone: string;
  role: string;
  is_active: boolean;
  skills: string[];
  brands?: UserBrandChip[];
}

export function WorkersPage() {
  const navigate = useNavigate();
  const { timezone } = useAuth();
  const { brands, activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const [jobs, setJobs] = useState<JobRow[]>([]);
  const [workers, setWorkers] = useState<UserRow[]>([]);
  const [skillDraft, setSkillDraft] = useState<Record<string, string>>({});
  const [brandModal, setBrandModal] = useState<{ user: UserRow; map: Record<string, { assigned: boolean; can_cs: boolean }> } | null>(null);

  // Add worker modal
  const [addOpen, setAddOpen] = useState(false);
  const [nwName, setNwName] = useState('');
  const [nwEmail, setNwEmail] = useState('');
  const [nwPhone, setNwPhone] = useState('');
  const [nwPass, setNwPass] = useState('');

  // Reassign modal
  const [reassignModal, setReassignModal] = useState<{ job: JobRow; newWorkerId: string; reason: string } | null>(null);

  const load = useCallback(async () => {
    const [jRes, uRes] = await Promise.all([
      apiFetch<{ items: JobRow[] }>(`/api/v1/jobs${brandQueryParam('?')}`),
      apiFetch<{ items: UserRow[] }>('/api/v1/users'),
    ]);
    setJobs(jRes.items || []);
    const wk = (uRes.items || []).filter((u) => u.role === 'worker');
    setWorkers(wk);
    const sd: Record<string, string> = {};
    wk.forEach((w) => {
      sd[w.id] = (w.skills || []).join(', ');
    });
    setSkillDraft(sd);
  }, [brandQueryParam]);

  useEffect(() => {
    void load();
  }, [load, activeBrandId]);

  const openBrandModal = (w: UserRow) => {
    const map: Record<string, { assigned: boolean; can_cs: boolean }> = {};
    brands.forEach((b) => {
      const ex = (w.brands || []).find((ub) => ub.brand_id === b.id);
      map[b.id] = { assigned: Boolean(ex), can_cs: Boolean(ex?.can_cs) };
    });
    setBrandModal({ user: w, map });
  };

  const saveUserBrands = async () => {
    if (!brandModal) return;
    const payload = Object.entries(brandModal.map)
      .filter(([, v]) => v.assigned)
      .map(([brand_id, v]) => ({ brand_id, can_cs: v.can_cs }));
    try {
      await apiFetch(`/api/v1/users/${brandModal.user.id}/brands`, {
        method: 'PUT',
        body: JSON.stringify({ brands: payload }),
      });
      toast.success(`Penugasan brand ${brandModal.user.full_name} diperbarui.`);
      setBrandModal(null);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan penugasan brand.');
    }
  };

  const handleAddWorker = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch('/api/v1/users', {
        method: 'POST',
        body: JSON.stringify({
          full_name: nwName,
          email: nwEmail,
          phone: nwPhone,
          password: nwPass,
          role: 'worker',
        }),
      });
      setAddOpen(false);
      setNwName(''); setNwEmail(''); setNwPhone(''); setNwPass('');
      toast.success('Akun worker baru berhasil dibuat.');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menambah worker.');
    }
  };

  const saveSkills = async (workerId: string) => {
    const parsed = (skillDraft[workerId] || '')
      .split(',')
      .map((s) => s.trim().toLowerCase())
      .filter(Boolean);
    try {
      await apiFetch(`/api/v1/users/${workerId}/skills`, {
        method: 'PUT',
        body: JSON.stringify({ skills: parsed }),
      });
      toast.success('Skill worker berhasil diperbarui.');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan skill.');
    }
  };

  const toggleActive = async (w: UserRow) => {
    await apiFetch(`/api/v1/users/${w.id}`, {
      method: 'PATCH',
      body: JSON.stringify({ is_active: !w.is_active }),
    });
    toast.success(`Akun ${w.full_name} ${!w.is_active ? 'diaktifkan' : 'dinonaktifkan & sesi dicabut'}.`);
    await load();
  };

  const handleReassignSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!reassignModal) return;
    try {
      await apiFetch(`/api/v1/jobs/${reassignModal.job.id}/reassign`, {
        method: 'POST',
        body: JSON.stringify({
          new_worker_id: reassignModal.newWorkerId || null,
          reason: reassignModal.reason,
        }),
      });
      setReassignModal(null);
      toast.success('Penugasan berhasil dialihkan & akses worker lama dicabut.');
      await load();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mengalihkan tugas.');
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <PageHeader
        icon={<Briefcase className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lilac"
        title="Worker & Bursa Tugas"
        subtitle="Kelola tim worker, skill, penugasan, dan fee pengerjaan."
        actions={
          <button type="button" onClick={() => setAddOpen(true)} className="pop-btn inline-flex flex-auto items-center justify-center gap-1 bg-lemon px-4 py-2 text-xs sm:flex-none">
            <Plus className="h-4 w-4" /> Tambah Worker
          </button>
        }
      />

      {/* Worker Accounts & Skills */}
      <div className="pop-card overflow-x-auto p-4">
        <h2 className="mb-3 flex items-center gap-2 text-lg font-black"><Users className="h-5 w-5" /> Akun & Skill Worker ({workers.length})</h2>
        <table className="w-full min-w-[700px] text-left text-sm">
          <thead>
            <tr className="border-b-2 border-ink text-xs font-black uppercase">
              <th className="py-2 pr-3">Worker</th>
              <th className="py-2 pr-3">Status</th>
              <th className="py-2 pr-3">Skill (pisahkan dengan koma)</th>
              <th className="py-2 text-right">Aksi</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-warm-line font-bold">
            {workers.map((w) => (
              <tr key={w.id}>
                <td className="py-2.5 pr-3">
                  <div className="font-black">{w.full_name}</div>
                  <div className="text-[11px] text-ink/65">{w.email}</div>
                  <div className="mt-1 flex flex-wrap gap-1">
                    {(w.brands || []).length === 0 ? (
                      <span className="text-[10px] font-bold text-danger">Belum ada brand</span>
                    ) : (
                      (w.brands || []).map((ub) => (
                        <BrandBadge key={ub.brand_id} name={`${ub.brand_name}${ub.can_cs ? ' · CS' : ''}`} color={ub.color_token} />
                      ))
                    )}
                  </div>
                </td>
                <td className="py-2.5 pr-3">
                  <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', w.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger')}>
                    {w.is_active ? 'Aktif' : 'Nonaktif'}
                  </span>
                </td>
                <td className="py-2.5 pr-3">
                  <input
                    value={skillDraft[w.id] ?? ''}
                    onChange={(e) => setSkillDraft((prev) => ({ ...prev, [w.id]: e.target.value }))}
                    placeholder="makalah, ppt, video_animasi"
                    className="pop-focus h-8 w-full max-w-sm rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
                  />
                </td>
                <td className="py-2.5 text-right">
                  <div className="inline-flex gap-1.5">
                    <button type="button" onClick={() => openBrandModal(w)} className="pop-btn bg-lilac px-2.5 py-1 text-[11px]">Brand</button>
                    <button type="button" onClick={() => saveSkills(w.id)} className="pop-btn bg-mint px-2.5 py-1 text-[11px]">Simpan Skill</button>
                    <button type="button" onClick={() => toggleActive(w)} className="pop-btn bg-paper-muted px-2.5 py-1 text-[11px]">
                      {w.is_active ? 'Nonaktifkan' : 'Aktifkan'}
                    </button>
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {/* Job Board / Assignments */}
      <div className="pop-card overflow-x-auto p-4">
        <h2 className="mb-3 flex items-center gap-2 text-lg font-black"><Briefcase className="h-5 w-5" /> Daftar Penugasan ({jobs.length})</h2>
        <table className="w-full min-w-[700px] text-left text-sm">
          <thead>
            <tr className="border-b-2 border-ink text-xs font-black uppercase">
              <th className="py-2 pr-3">Order</th>
              <th className="py-2 pr-3">Skill</th>
              <th className="py-2 pr-3">Pelaksana</th>
              <th className="py-2 pr-3">Status</th>
              <th className="py-2 pr-3 text-right">Fee</th>
              <th className="py-2 text-right">Aksi</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-warm-line font-bold">
            {jobs.map((j) => (
              <tr key={j.id}>
                <td className="py-2.5 pr-3">
                  <button type="button" onClick={() => navigate(`/orders/${j.order_id}`)} className="font-black underline hover:text-success">{j.order_code}</button>
                  <div className="text-xs text-ink/70">{j.order_title}</div>
                  <div className="text-[10px] text-ink/55">Tenggat: {formatDateTimeID(j.deadline_at, timezone)}</div>
                </td>
                <td className="py-2.5 pr-3"><span className="rounded border border-ink bg-mint-soft px-1.5 py-0.5 text-[10px] font-black">{j.required_skill}</span></td>
                <td className="py-2.5 pr-3">{j.worker_name || j.executor_type}</td>
                <td className="py-2.5 pr-3"><span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[10px] font-black uppercase">{j.status}</span></td>
                <td className="py-2.5 pr-3 text-right font-black text-success">{formatRupiah(j.worker_fee)}</td>
                <td className="py-2.5 text-right">
                  {j.status === 'claimed' || j.status === 'in_progress' || j.status === 'pending_hold' ? (
                    <button
                      type="button"
                      onClick={() => setReassignModal({ job: j, newWorkerId: '', reason: '' })}
                      className="pop-btn bg-paper-muted px-2.5 py-1 text-[11px]"
                    >
                      Alihkan / Buka Ulang
                    </button>
                  ) : null}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>

      {/* Add Worker Modal */}
      {addOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleAddWorker} className="pop-card w-full max-w-md space-y-2.5 p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">Tambah Worker Baru</h2>
              <button type="button" onClick={() => setAddOpen(false)}><X className="h-5 w-5" /></button>
            </div>
            <label className="block text-[11px] font-black uppercase">
              Nama Lengkap
              <input required value={nwName} onChange={(e) => setNwName(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Email Login
              <input required type="email" value={nwEmail} onChange={(e) => setNwEmail(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Nomor HP (opsional)
              <input value={nwPhone} onChange={(e) => setNwPhone(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Kata Sandi (min 8 karakter)
              <input required minLength={8} type="password" value={nwPass} onChange={(e) => setNwPass(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setAddOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Worker</button>
            </div>
          </form>
        </div>
      )}

      {/* Brand Assignment Modal */}
      {brandModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md space-y-3 p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">Brand & Akses CS — {brandModal.user.full_name}</h2>
              <button type="button" onClick={() => setBrandModal(null)}><X className="h-5 w-5" /></button>
            </div>
            <p className="text-xs font-semibold text-ink/70">Cabut centang brand langsung mencabut akses worker pada permintaan berikutnya.</p>
            <div className="space-y-2">
              {brands.map((b) => {
                const st = brandModal.map[b.id] || { assigned: false, can_cs: false };
                return (
                  <div key={b.id} className="flex items-center justify-between gap-2 rounded-xl border-2 border-ink/20 bg-paper-muted p-2.5">
                    <label className="flex flex-1 cursor-pointer items-center gap-2 text-sm font-black">
                      <input
                        type="checkbox"
                        checked={st.assigned}
                        onChange={(e) => setBrandModal((m) => m ? { ...m, map: { ...m.map, [b.id]: { assigned: e.target.checked, can_cs: e.target.checked ? st.can_cs : false } } } : null)}
                        className="h-4 w-4 accent-ink"
                      />
                      <BrandBadge name={b.name} color={b.color_token} />
                    </label>
                    {st.assigned && (
                      <label className="flex cursor-pointer items-center gap-1 rounded border border-ink bg-paper px-2 py-0.5 text-[11px] font-black">
                        <input
                          type="checkbox"
                          checked={st.can_cs}
                          onChange={(e) => setBrandModal((m) => m ? { ...m, map: { ...m.map, [b.id]: { ...st, can_cs: e.target.checked } } } : null)}
                          className="h-3.5 w-3.5 accent-ink"
                        />
                        CS Chat
                      </label>
                    )}
                  </div>
                );
              })}
            </div>
            <div className="flex justify-end gap-2 pt-2">
              <button type="button" onClick={() => setBrandModal(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="button" onClick={() => void saveUserBrands()} className="pop-btn bg-mint px-4 py-1.5 text-xs">Simpan Akses</button>
            </div>
          </div>
        </div>
      )}

      {/* Reassign Modal */}
      {reassignModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleReassignSubmit} className="pop-card w-full max-w-md space-y-3 p-5">
            <h2 className="text-lg font-black">Alihkan Tugas {reassignModal.job.order_code}</h2>
            <p className="text-xs font-bold text-ink/70">Akses worker sebelumnya akan dicabut otomatis segera setelah pengalihan disimpan.</p>
            <label className="block text-[11px] font-black uppercase">
              Pilih Worker Baru
              <PopSelect
                value={reassignModal.newWorkerId}
                onChange={(v) => setReassignModal({ ...reassignModal, newWorkerId: v })}
                size="md"
                className="mt-0.5"
                buttonClassName="rounded-[8px]"
                ariaLabel="Pilih worker baru"
                options={[
                  { value: '', label: '— Kembalikan ke Bursa Terbuka —' },
                  ...workers
                    .filter((w) => w.is_active)
                    .map((w) => ({ value: w.id, label: `${w.full_name} (${w.skills.join(', ') || 'tanpa skill'})` })),
                ]}
              />
            </label>
            <label className="block text-[11px] font-black uppercase">
              Alasan Pengalihan (wajib)
              <input
                required
                placeholder="Mis. Worker sebelumnya berhalangan"
                value={reassignModal.reason}
                onChange={(e) => setReassignModal({ ...reassignModal, reason: e.target.value })}
                className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setReassignModal(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Pengalihan</button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
