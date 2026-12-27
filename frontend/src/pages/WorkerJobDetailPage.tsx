import React, { useCallback, useEffect, useState } from 'react';
import { useNavigate, useParams } from 'react-router-dom';
import { AlertTriangle, ArrowLeft, Clock, Download, FileText, Send, Upload } from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID, formatRupiah } from '../lib/utils';
import { PopSelect } from '../components/mint/PopSelect';

interface JobDetailPayload {
  id: string;
  order_id: string;
  order_code: string;
  status: string;
  worker_fee: number;
  category: string;
  required_skill: string;
  public_summary: string;
  hold_reason: string;
  deadline_at: string | null;
  brief?: {
    version: number;
    deliverables: string;
    specs: string;
    worker_visible_summary: string;
  };
  assets?: Array<{
    id: string;
    kind: string;
    filename: string;
    mime_type: string;
    size_bytes: number;
    created_at: string;
  }>;
  submissions?: Array<{
    id: string;
    version: number;
    brief_version: number;
    status: string;
    notes: string;
    submitted_at: string;
    files: Array<{ id: string; asset_id: string; filename: string; sort_order: number; caption: string; send_as: string }>;
    reviews: Array<{ decision: string; notes: string; created_at: string }>;
  }>;
}

export function WorkerJobDetailPage() {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { timezone } = useAuth();
  const { toast } = useToast();

  const [job, setJob] = useState<JobDetailPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');
  const [holdReason, setHoldReason] = useState('');
  const [holdOpen, setHoldOpen] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [selected, setSelected] = useState<Record<string, { checked: boolean; caption: string; send_as: 'document' | 'media' }>>({});
  const [subNotes, setSubNotes] = useState('');

  const load = useCallback(async () => {
    if (!id) return;
    try {
      const res = await apiFetch<JobDetailPayload>(`/api/v1/jobs/${id}`);
      setJob(res);
    } catch (e) {
      setErr(e instanceof ApiError ? e.message : 'Gagal memuat ruang kerja tugas.');
    } finally {
      setLoading(false);
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  const updateProgress = async (status: 'in_progress' | 'pending_hold', reason = '') => {
    if (!id) return;
    try {
      await apiFetch(`/api/v1/jobs/${id}/progress`, {
        method: 'POST',
        body: JSON.stringify({ status, reason }),
      });
      setHoldOpen(false);
      setHoldReason('');
      toast.success(status === 'in_progress' ? 'Progres diperbarui: Sedang dikerjakan.' : 'Kendala berhasil dilaporkan ke owner.');
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memperbarui progres.');
    }
  };

  const handleUpload = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file || !job?.order_id) return;
    setUploading(true);
    try {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('kind', 'worker_result');
      fd.append('is_worker_visible', 'true');
      const resp = await fetch(`/api/v1/orders/${job.order_id}/assets`, { method: 'POST', credentials: 'include', body: fd });
      if (!resp.ok) throw new Error('Unggah gagal (HTTP ' + resp.status + ')');
      toast.success(`File "${file.name}" berhasil diunggah.`);
      await load();
    } catch (e2) {
      toast.error(e2 instanceof Error ? e2.message : 'Gagal mengunggah file.');
    } finally {
      setUploading(false);
      e.target.value = '';
    }
  };

  const handleSubmitForQC = async () => {
    if (!job?.order_id) return;
    const files = Object.entries(selected)
      .filter(([, v]) => v.checked)
      .map(([asset_id, v], idx) => ({
        asset_id,
        sort_order: idx + 1,
        caption: v.caption,
        send_as: v.send_as,
      }));
    if (files.length === 0) {
      toast.error('Centang minimal 1 file hasil sebelum mengajukan pemeriksaan.');
      return;
    }
    if (files.length > 20) {
      toast.error('Maksimal 20 file per paket hasil.');
      return;
    }
    try {
      await apiFetch(`/api/v1/orders/${job.order_id}/submissions`, {
        method: 'POST',
        body: JSON.stringify({
          brief_version: job.brief?.version || 1,
          notes: subNotes,
          files,
        }),
      });
      setSelected({});
      setSubNotes('');
      toast.success('Hasil berhasil diajukan dan sekarang Menunggu Pemeriksaan Owner.');
      await load();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengajukan hasil.');
    }
  };

  if (loading) {
    return <div className="mx-auto max-w-5xl"><div className="pop-card h-44 animate-pulse bg-paper-muted" /></div>;
  }
  if (!job) {
    return (
      <div className="mx-auto max-w-4xl space-y-3">
        <button type="button" onClick={() => navigate('/worker')} className="pop-btn inline-flex items-center gap-1 bg-paper px-3 py-1.5 text-xs">
          <ArrowLeft className="h-4 w-4" /> Kembali
        </button>
        <div className="pop-card bg-danger-bg p-6 text-sm font-black text-danger">{err || 'Tugas tidak ditemukan atau akses ditolak.'}</div>
      </div>
    );
  }

  const workerResults = (job.assets || []).filter((a) => a.kind === 'worker_result');
  const inputs = (job.assets || []).filter((a) => a.kind !== 'worker_result');
  const latestRevision = job.submissions?.flatMap((s) => s.reviews).find((r) => r.decision === 'revision_requested');

  return (
    <div className="mx-auto max-w-5xl space-y-4">
      <div className="pop-card flex flex-wrap items-start justify-between gap-3 bg-paper p-4">
        <div>
          <button type="button" onClick={() => navigate('/worker')} className="mb-2 inline-flex items-center gap-1 text-xs font-black text-ink/70 hover:text-ink">
            <ArrowLeft className="h-3.5 w-3.5" /> Kembali ke Bursa
          </button>
          <div className="flex flex-wrap items-center gap-2">
            <span className="rounded-full border-2 border-ink bg-lilac-soft px-2.5 py-0.5 text-xs font-black">{job.order_code}</span>
            <span className="rounded-full border-2 border-ink bg-mint-soft px-2.5 py-0.5 text-xs font-black">{job.required_skill}</span>
            <span className="rounded-full border-2 border-ink bg-lemon-soft px-2.5 py-0.5 text-[11px] font-black uppercase">{job.status.replace('_', ' ')}</span>
          </div>
          <h1 className="mt-2 text-2xl font-black text-ink">{job.public_summary}</h1>
          <div className="mt-1 flex items-center gap-2 text-xs font-bold text-ink/70">
            <Clock className="h-3.5 w-3.5" /> Tenggat: {formatDateTimeID(job.deadline_at, timezone)} WIB
          </div>
        </div>
        <div className="text-right">
          <div className="text-[11px] font-bold text-ink/60">Fee Tugas Anda</div>
          <div className="text-2xl font-black text-success">{formatRupiah(job.worker_fee)}</div>
        </div>
      </div>

      {(job.status === 'revision_requested' || latestRevision) && (
        <div className="pop-card flex items-start gap-2.5 bg-danger-bg px-4 py-3 text-xs font-bold text-danger">
          <AlertTriangle className="h-5 w-5 shrink-0" />
          <div>
            <div className="font-black">Catatan Revisi dari Owner:</div>
            <div>{latestRevision?.notes || 'Periksa kembali brief & unggah versi perbaikan.'}</div>
          </div>
        </div>
      )}

      {/* Brief & Reference Materials */}
      <section className="pop-card p-4">
        <h2 className="flex items-center gap-2 text-lg font-black"><FileText className="h-5 w-5" /> Brief & Bahan (v{job.brief?.version || 1})</h2>
        <div className="mt-2 space-y-1.5 text-xs font-semibold text-ink/85">
          <div><span className="font-black text-ink">Keluaran:</span> {job.brief?.deliverables || '-'}</div>
          <div><span className="font-black text-ink">Spesifikasi:</span> {job.brief?.specs || '-'}</div>
          <div><span className="font-black text-ink">Ringkasan:</span> {job.brief?.worker_visible_summary || '-'}</div>
        </div>
        {inputs.length > 0 && (
          <div className="mt-3 flex flex-wrap gap-2">
            {inputs.map((a) => (
              <a key={a.id} href={`/api/v1/assets/${a.id}/download`} className="pop-btn inline-flex items-center gap-1 bg-paper-muted px-3 py-1 text-xs">
                <Download className="h-3.5 w-3.5" /> {a.filename}
              </a>
            ))}
          </div>
        )}

        <div className="mt-4 flex flex-wrap gap-2 border-t border-warm-line pt-3">
          <button type="button" onClick={() => updateProgress('in_progress')} className="pop-btn bg-mint px-3.5 py-1.5 text-xs">
            Tandai Sedang Dikerjakan
          </button>
          <button type="button" onClick={() => setHoldOpen((v) => !v)} className="pop-btn bg-lemon px-3.5 py-1.5 text-xs">
            Laporkan Kendala
          </button>
        </div>
        {holdOpen && (
          <div className="mt-2.5 flex flex-wrap items-end gap-2">
            <label className="min-w-[220px] flex-1 text-[11px] font-black uppercase">
              Alasan Kendala
              <input placeholder="Jelaskan kendala yang dialami…" value={holdReason} onChange={(e) => setHoldReason(e.target.value)} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <button type="button" onClick={() => updateProgress('pending_hold', holdReason)} className="pop-btn h-9 bg-danger-bg px-3 text-xs text-danger">Kirim</button>
          </div>
        )}
      </section>

      {/* Upload & Submit (1-20 files) */}
      <section className="pop-card p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="text-lg font-black">Unggah & Ajukan Hasil (1–20 File)</h2>
          <label className="pop-btn inline-flex cursor-pointer items-center gap-1.5 bg-mint px-3.5 py-1.5 text-xs">
            <Upload className="h-3.5 w-3.5" /> {uploading ? 'Mengunggah…' : 'Unggah File Hasil'}
            <input type="file" disabled={uploading} onChange={handleUpload} className="hidden" />
          </label>
        </div>

        <div className="mt-3 space-y-2">
          {workerResults.length === 0 ? (
            <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-4 text-center text-xs font-bold text-ink/60">
              Unggah minimal 1 file hasil agar tombol Ajukan Pemeriksaan aktif.
            </div>
          ) : (
            workerResults.map((a) => {
              const sel = selected[a.id];
              return (
                <div key={a.id} className="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-ink bg-paper-muted p-2.5 text-xs">
                  <label className="flex items-center gap-2 font-bold">
                    <input
                      type="checkbox"
                      checked={Boolean(sel?.checked)}
                      onChange={(e) =>
                        setSelected((prev) => ({
                          ...prev,
                          [a.id]: { checked: e.target.checked, caption: prev[a.id]?.caption || '', send_as: prev[a.id]?.send_as || 'document' },
                        }))
                      }
                    />
                    <span>{a.filename}</span>
                  </label>
                  <div className="flex items-center gap-2">
                    {sel?.checked && (
                      <>
                        <label className="text-[10px] font-black uppercase">
                          Caption (opsional)
                          <input
                            value={sel.caption}
                            onChange={(e) => setSelected((prev) => ({ ...prev, [a.id]: { ...prev[a.id], caption: e.target.value } }))}
                            className="mt-0.5 block h-7 w-32 rounded border border-ink bg-paper px-1.5 text-[11px]"
                          />
                        </label>
                        <label className="text-[10px] font-black uppercase">
                          Format Kirim
                          <PopSelect
                            value={sel.send_as}
                            onChange={(v) => setSelected((prev) => ({ ...prev, [a.id]: { ...prev[a.id], send_as: v as 'document' | 'media' } }))}
                            size="xs"
                            className="mt-0.5 w-28"
                            buttonClassName="rounded-[6px]"
                            ariaLabel="Format kirim file"
                            options={[
                              { value: 'document', label: 'Dokumen' },
                              { value: 'media', label: 'Media' },
                            ]}
                          />
                        </label>
                      </>
                    )}
                    <a href={`/api/v1/assets/${a.id}/download`} className="font-black underline">Unduh</a>
                  </div>
                </div>
              );
            })
          )}
        </div>

        <div className="mt-3 flex flex-col gap-2 sm:flex-row sm:items-end">
          <label className="flex-1 text-[11px] font-black uppercase">
            Catatan untuk Owner saat QC (opsional)
            <input placeholder="Mis. Sudah sesuai brief & revisi" value={subNotes} onChange={(e) => setSubNotes(e.target.value)} className="pop-focus mt-0.5 h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
          </label>
          <button
            type="button"
            disabled={!Object.values(selected).some((v) => v.checked)}
            onClick={handleSubmitForQC}
            className={cn('pop-btn inline-flex h-10 items-center justify-center gap-1.5 bg-lemon px-4 text-xs disabled:opacity-50')}
          >
            <Send className="h-3.5 w-3.5" /> Ajukan Pemeriksaan
          </button>
        </div>
      </section>

      {/* Submission history */}
      {(job.submissions?.length || 0) > 0 && (
        <section className="pop-card p-4">
          <h2 className="text-lg font-black">Riwayat Pengajuan ({job.submissions?.length})</h2>
          <div className="mt-2 space-y-2 text-xs">
            {job.submissions?.map((s) => (
              <div key={s.id} className="rounded-[10px] border-2 border-ink bg-paper p-3">
                <div className="flex items-center justify-between font-black">
                  <span>Versi v{s.version} ({s.files.length} file)</span>
                  <span className="uppercase">{s.status}</span>
                </div>
                {s.notes && <div className="mt-1 font-semibold text-ink/75">{s.notes}</div>}
                {s.reviews.map((rv, i) => (
                  <div key={i} className="mt-1.5 rounded border border-ink/30 bg-paper-muted px-2 py-1 text-[11px] font-bold">
                    QC ({rv.decision}): {rv.notes || '-'}
                  </div>
                ))}
              </div>
            ))}
          </div>
        </section>
      )}
    </div>
  );
}
