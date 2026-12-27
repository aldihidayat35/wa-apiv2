import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ArrowRight, Briefcase, Clock, Sparkles } from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { formatDateTimeID, formatRupiah } from '../lib/utils';

interface JobCard {
  id: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  order_code: string;
  category: string;
  required_skill: string;
  worker_fee: number;
  status: string;
  deadline_at: string | null;
  public_summary: string;
}

export function WorkerDashboard() {
  const navigate = useNavigate();
  const { user, timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const reqSeq = useRef(0);
  const [skills, setSkills] = useState<string[]>([]);
  const [openJobs, setOpenJobs] = useState<JobCard[]>([]);
  const [myJobs, setMyJobs] = useState<JobCard[]>([]);
  const [loading, setLoading] = useState(true);

  const load = () => {
    const seq = ++reqSeq.current;
    setLoading(true);
    setOpenJobs([]);
    setMyJobs([]);
    apiFetch<{ skills: string[]; open_jobs: JobCard[]; my_jobs: JobCard[] }>(`/api/v1/worker/overview${brandQueryParam('?')}`)
      .then((res) => {
        if (seq === reqSeq.current) {
          setSkills(res.skills || []);
          setOpenJobs(res.open_jobs || []);
          setMyJobs(res.my_jobs || []);
        }
      })
      .finally(() => {
        if (seq === reqSeq.current) setLoading(false);
      });
  };

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeBrandId]);

  const claimJob = async (id: string) => {
    try {
      await apiFetch(`/api/v1/jobs/${id}/claim`, { method: 'POST' });
      toast.success('Berhasil! Tugas telah diklaim atas nama Anda.');
      load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengklaim tugas.');
      load();
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <div className="pop-card bg-mint p-5 sm:p-6">
        <h1 className="text-3xl font-black text-ink">Halo, {user?.full_name}!</h1>
        <p className="mt-1 text-sm font-bold text-ink/85">
          Bursa tugas disaring otomatis sesuai keahlian Anda. Identitas klien & lampiran pribadi terlindungi sebelum klaim.
        </p>
        <div className="mt-3 flex flex-wrap gap-2">
          {skills.length === 0 ? (
            <span className="rounded-full border-2 border-ink bg-paper px-3 py-0.5 text-xs font-extrabold">Belum ada skill terdaftar</span>
          ) : (
            skills.map((s) => (
              <span key={s} className="inline-flex items-center gap-1 rounded-full border-2 border-ink bg-lemon px-3 py-0.5 text-xs font-black">
                <Sparkles className="h-3.5 w-3.5" />
                {s}
              </span>
            ))
          )}
        </div>
      </div>

      <section>
        <h2 className="mb-3 flex items-center gap-2 text-xl font-black">
          <Briefcase className="h-5 w-5" />
          Tugas Terbuka Sesuai Keahlian ({openJobs.length})
        </h2>
        {loading ? (
          <div className="pop-card h-28 animate-pulse bg-paper-muted" />
        ) : openJobs.length === 0 ? (
          <div className="pop-card p-6 text-center text-sm font-bold text-ink/65">
            Belum ada tugas terbuka untuk keahlian Anda saat ini.
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            {openJobs.map((j) => (
              <div key={j.id} className="pop-card flex flex-col justify-between p-4">
                <div>
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="flex items-center gap-1.5">
                      <span className="rounded-full border-2 border-ink bg-lilac-soft px-2.5 py-0.5 text-xs font-black">{j.order_code}</span>
                      {j.brand_name && <BrandBadge name={j.brand_name} color={j.brand_color} />}
                    </span>
                    <span className="rounded-full border-2 border-ink bg-mint-soft px-2.5 py-0.5 text-xs font-extrabold">{j.required_skill}</span>
                  </div>
                  <p className="mt-2.5 text-sm font-bold text-ink">{j.public_summary}</p>
                  <div className="mt-3 flex items-center gap-1.5 text-xs font-bold text-ink/70">
                    <Clock className="h-3.5 w-3.5" />
                    Tenggat: {formatDateTimeID(j.deadline_at, timezone)} WIB
                  </div>
                </div>
                <div className="mt-4 flex items-center justify-between border-t border-warm-line pt-3">
                  <div>
                    <span className="block text-[11px] font-bold text-ink/60">Fee Worker</span>
                    <span className="text-lg font-black text-success">{formatRupiah(j.worker_fee)}</span>
                  </div>
                  <button
                    type="button"
                    onClick={() => claimJob(j.id)}
                    className="pop-btn bg-lemon px-4 py-2 text-xs font-black"
                  >
                    Ambil Tugas
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>

      <section>
        <h2 className="mb-3 text-xl font-black">Pekerjaan Saya ({myJobs.length})</h2>
        {myJobs.length === 0 ? (
          <div className="pop-card p-6 text-center text-sm font-bold text-ink/65">
            Anda belum memiliki tugas aktif.
          </div>
        ) : (
          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            {myJobs.map((j) => (
              <div key={j.id} className="pop-card flex flex-col justify-between p-4">
                <div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-sm font-black">{j.order_code}</span>
                    <span className="rounded-full border-2 border-ink bg-lemon-soft px-2.5 py-0.5 text-[11px] font-black uppercase">
                      {j.status.replace('_', ' ')}
                    </span>
                  </div>
                  <p className="mt-2 text-sm font-semibold text-ink/80">{j.public_summary}</p>
                </div>
                <div className="mt-3 flex items-center justify-between border-t border-warm-line pt-3">
                  <div className="text-sm font-black text-success">Fee: {formatRupiah(j.worker_fee)}</div>
                  <button
                    type="button"
                    onClick={() => navigate(`/worker/jobs/${j.id}`)}
                    className="pop-btn inline-flex items-center gap-1 bg-mint px-3 py-1.5 text-xs font-black"
                  >
                    Buka Ruang Kerja <ArrowRight className="h-3.5 w-3.5" />
                  </button>
                </div>
              </div>
            ))}
          </div>
        )}
      </section>
    </div>
  );
}
