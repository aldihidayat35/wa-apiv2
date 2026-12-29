import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  CalendarClock,
  CheckCircle2,
  Eye,
  Megaphone,
  Play,
  Plus,
  Send,
  Trash2,
  X,
  XCircle,
} from 'lucide-react';
import { apiFetch } from '../lib/api';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';
import { PageHeader } from '../components/mint/PageHeader';
import { cn } from '../lib/utils';

interface BroadcastItem {
  id: string;
  brand_id: string;
  brand_name: string;
  brand_color: string;
  name: string;
  template_id?: string;
  sender_device_id: string;
  body: string;
  status: string;
  scheduled_at?: string;
  total_recipients: number;
  sent_count: number;
  failed_count: number;
  created_at: string;
}

interface BroadcastRecipient {
  id: string;
  wa_jid: string;
  phone: string;
  name: string;
  status: string;
  error_message: string;
  sent_at?: string;
}

interface DeviceRow {
  id: string;
  display_name: string;
  phone_number: string;
  brand_id: string;
}

interface TemplateRow {
  id: string;
  code: string;
  title: string;
  body: string;
  brand_id: string;
}

interface CustomerRow {
  id: string;
  name: string;
  phone: string;
  brand_id: string;
}

export function BroadcastPage() {
  const { activeBrandId, brands, brandQueryParam, requireSingleBrand } = useBrand();
  const { toast } = useToast();
  const reqSeq = useRef(0);

  const [items, setItems] = useState<BroadcastItem[]>([]);
  const [loading, setLoading] = useState(true);
  const [createOpen, setCreateOpen] = useState(false);
  const [targetBrandId, setTargetBrandId] = useState('');

  const [devices, setDevices] = useState<DeviceRow[]>([]);
  const [templates, setTemplates] = useState<TemplateRow[]>([]);
  const [customers, setCustomers] = useState<CustomerRow[]>([]);
  const [selectedCustIds, setSelectedCustIds] = useState<string[]>([]);
  const [allCusts, setAllCusts] = useState(true);

  const [form, setForm] = useState({
    name: '',
    template_id: '',
    sender_device_id: '',
    body: '',
    scheduled_at: '',
  });
  const [saving, setSaving] = useState(false);

  const [detail, setDetail] = useState<{ broadcast: BroadcastItem; recipients: BroadcastRecipient[] } | null>(null);

  const loadBroadcasts = useCallback(async () => {
    const seq = ++reqSeq.current;
    setLoading(true);
    setItems([]);
    try {
      const res = await apiFetch<{ items: BroadcastItem[] }>(`/api/v1/broadcasts${brandQueryParam('?')}`);
      if (seq === reqSeq.current) {
        setItems(res.items || []);
      }
    } catch {
      if (seq === reqSeq.current) toast.error('Gagal memuat daftar broadcast');
    } finally {
      if (seq === reqSeq.current) setLoading(false);
    }
  }, [brandQueryParam, toast]);

  useEffect(() => {
    void loadBroadcasts();
  }, [loadBroadcasts, activeBrandId]);

  const openCreateModal = () => {
    requireSingleBrand(async (bid) => {
      setTargetBrandId(bid);
      setForm({ name: '', template_id: '', sender_device_id: '', body: '', scheduled_at: '' });
      setAllCusts(true);
      setSelectedCustIds([]);
      setCreateOpen(true);
      try {
        const [dRes, tRes, cRes] = await Promise.all([
          apiFetch<{ items: DeviceRow[] }>(`/api/v1/gowa/devices?brand_id=${bid}`),
          apiFetch<{ items: TemplateRow[] }>(`/api/v1/templates?brand_id=${bid}&active_only=true`),
          apiFetch<{ items: CustomerRow[] }>(`/api/v1/customers?brand_id=${bid}`),
        ]);
        const dList = dRes.items || [];
        setDevices(dList);
        setTemplates(tRes.items || []);
        setCustomers(cRes.items || []);
        if (dList.length > 0) {
          setForm((f) => ({ ...f, sender_device_id: dList[0].id }));
        }
      } catch {
        // ignore
      }
    }, 'Pilih Brand untuk Broadcast');
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!form.name.trim() || !form.body.trim()) {
      toast.error('Nama campaign dan isi pesan wajib diisi');
      return;
    }
    setSaving(true);
    try {
      await apiFetch('/api/v1/broadcasts', {
        method: 'POST',
        body: JSON.stringify({
          brand_id: targetBrandId,
          name: form.name.trim(),
          template_id: form.template_id || null,
          sender_device_id: form.sender_device_id,
          body: form.body.trim(),
          all_brand_customers: allCusts,
          customer_ids: allCusts ? [] : selectedCustIds,
          scheduled_at: form.scheduled_at ? new Date(form.scheduled_at).toISOString() : null,
        }),
      });
      setCreateOpen(false);
      await loadBroadcasts();
      toast.success('Campaign broadcast berhasil disimpan.');
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : 'Gagal membuat broadcast');
    } finally {
      setSaving(false);
    }
  };

  const handleSend = async (id: string) => {
    try {
      const res = await apiFetch<{ sent: number; failed: number }>(`/api/v1/broadcasts/${id}/send`, { method: 'POST' });
      toast.success(`Broadcast selesai: ${res.sent} terkirim, ${res.failed} gagal.`);
      await loadBroadcasts();
    } catch (err: unknown) {
      toast.error(err instanceof Error ? err.message : 'Gagal mengirim broadcast');
    }
  };

  const handleCancel = async (id: string) => {
    try {
      await apiFetch(`/api/v1/broadcasts/${id}/cancel`, { method: 'POST' });
      toast.success('Broadcast dibatalkan.');
      await loadBroadcasts();
    } catch {
      toast.error('Gagal membatalkan broadcast');
    }
  };

  const handleDelete = async (id: string) => {
    try {
      await apiFetch(`/api/v1/broadcasts/${id}`, { method: 'DELETE' });
      toast.success('Broadcast dihapus.');
      await loadBroadcasts();
    } catch {
      toast.error('Gagal menghapus broadcast');
    }
  };

  const handleViewDetail = async (id: string) => {
    try {
      const res = await apiFetch<{ broadcast: BroadcastItem; recipients: BroadcastRecipient[] }>(`/api/v1/broadcasts/${id}`);
      setDetail(res);
    } catch {
      toast.error('Gagal memuat laporan broadcast');
    }
  };

  const handleRunDue = async () => {
    try {
      const res = await apiFetch<{ processed: number; sent: number; failed: number }>('/api/v1/broadcasts/run-due', { method: 'POST', body: '{}' });
      toast.success(`Diproses ${res.processed} jadwal (${res.sent} terkirim, ${res.failed} gagal).`);
      await loadBroadcasts();
    } catch {
      toast.error('Gagal menjalankan jadwal broadcast');
    }
  };

  const targetBrandName = brands.find((b) => b.id === targetBrandId)?.name || 'Brand';

  const statusPill = (st: string) => {
    switch (st) {
      case 'completed': return 'bg-success-bg text-success';
      case 'scheduled': return 'bg-lemon/70 text-ink';
      case 'sending': return 'bg-mint text-ink';
      case 'cancelled': return 'bg-paper-muted text-ink/60';
      case 'failed': return 'bg-danger-bg text-danger';
      default: return 'bg-lilac/40 text-ink';
    }
  };

  return (
    <div className="space-y-5">
      <PageHeader
        icon={<Megaphone className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lemon"
        title="Broadcast Multi-Brand"
        subtitle="Kelola kampanye siaran terjadwal terpisah per brand."
        actions={
          <div className="flex w-full flex-wrap gap-2 sm:w-auto">
            <button type="button" onClick={() => void handleRunDue()} className="pop-btn flex flex-auto items-center justify-center gap-1.5 bg-paper px-3.5 py-2 text-xs font-black sm:flex-none">
              <Play className="h-3.5 w-3.5" /> Jalankan Jatuh Tempo
            </button>
            <button type="button" onClick={openCreateModal} className="pop-btn flex flex-auto items-center justify-center gap-1.5 bg-lemon px-4 py-2 text-sm font-black sm:flex-none">
              <Plus className="h-4 w-4" strokeWidth={2.8} /> Buat Broadcast
            </button>
          </div>
        }
      />

      {loading ? (
        <div className="pop-card bg-paper p-8 text-center text-sm font-bold text-ink/60">Memuat broadcast…</div>
      ) : items.length === 0 ? (
        <div className="pop-card flex flex-col items-center bg-paper p-10 text-center">
          <Megaphone className="h-10 w-10 text-ink/40" />
          <p className="mt-2 text-sm font-black">Belum ada campaign broadcast pada pilihan brand ini.</p>
          <p className="mt-1 text-xs font-semibold text-ink/65">Klik Buat Broadcast untuk menyiapkan pesan terjadwal atau kirim langsung.</p>
        </div>
      ) : (
        <div className="grid gap-3">
          {items.map((bc) => (
            <div key={bc.id} className="pop-card flex flex-col justify-between gap-3 bg-paper p-4 sm:flex-row sm:items-center">
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <BrandBadge name={bc.brand_name} color={bc.brand_color} />
                  <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black uppercase', statusPill(bc.status))}>
                    {bc.status}
                  </span>
                  <h3 className="truncate text-base font-black">{bc.name}</h3>
                </div>
                <p className="mt-1 line-clamp-1 text-xs font-semibold text-ink/75">{bc.body}</p>
                <div className="mt-1.5 flex flex-wrap gap-3 text-[11px] font-bold text-ink/65">
                  <span>Pengirim: {bc.sender_device_id || 'Otomatis brand'}</span>
                  <span>Penerima: {bc.total_recipients}</span>
                  <span className="text-success">Terkirim: {bc.sent_count}</span>
                  {bc.failed_count > 0 && <span className="text-danger">Gagal: {bc.failed_count}</span>}
                  {bc.scheduled_at && (
                    <span className="inline-flex items-center gap-1">
                      <CalendarClock className="h-3 w-3" /> {new Date(bc.scheduled_at).toLocaleString('id-ID')}
                    </span>
                  )}
                </div>
              </div>
              <div className="flex shrink-0 flex-wrap gap-2">
                <button type="button" onClick={() => void handleViewDetail(bc.id)} className="pop-btn flex items-center gap-1 bg-paper px-3 py-1.5 text-xs font-black">
                  <Eye className="h-3.5 w-3.5" /> Laporan
                </button>
                {(bc.status === 'draft' || bc.status === 'scheduled') && (
                  <>
                    <button type="button" onClick={() => void handleSend(bc.id)} className="pop-btn flex items-center gap-1 bg-mint px-3 py-1.5 text-xs font-black">
                      <Send className="h-3.5 w-3.5" /> Kirim
                    </button>
                    <button type="button" onClick={() => void handleCancel(bc.id)} className="pop-btn flex items-center gap-1 bg-paper-muted px-3 py-1.5 text-xs font-black">
                      <XCircle className="h-3.5 w-3.5" /> Batal
                    </button>
                  </>
                )}
                <button type="button" onClick={() => void handleDelete(bc.id)} aria-label="Hapus broadcast" className="pop-btn bg-paper px-2.5 py-1.5 text-danger">
                  <Trash2 className="h-3.5 w-3.5" />
                </button>
              </div>
            </div>
          ))}
        </div>
      )}

      {/* Create Broadcast Modal */}
      {createOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <form onSubmit={handleSubmit} className="pop-card max-h-[90vh] w-full max-w-xl overflow-y-auto bg-paper p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-lg font-black">Buat Broadcast — {targetBrandName}</h2>
              <button type="button" onClick={() => setCreateOpen(false)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper p-0">
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="mt-4 space-y-3">
              <div>
                <label className="mb-1 block text-xs font-black">Nama Campaign *</label>
                <input
                  required
                  value={form.name}
                  onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
                  placeholder="Promo Akhir Bulan"
                  className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-sm font-bold"
                />
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div>
                  <label className="mb-1 block text-xs font-black">Nomor Pengirim Brand</label>
                  <PopSelect
                    value={form.sender_device_id}
                    onChange={(v) => setForm((f) => ({ ...f, sender_device_id: v }))}
                    options={
                      devices.length > 0
                        ? devices.map((d) => ({ value: d.id, label: `${d.display_name || d.id} (${d.phone_number || d.id})` }))
                        : [{ value: '', label: 'Belum ada sesi terhubung' }]
                    }
                  />
                </div>
                <div>
                  <label className="mb-1 block text-xs font-black">Template Brand (opsional)</label>
                  <PopSelect
                    value={form.template_id}
                    onChange={(v) => {
                      const tpl = templates.find((t) => t.id === v);
                      setForm((f) => ({ ...f, template_id: v, body: tpl ? tpl.body : f.body }));
                    }}
                    options={[
                      { value: '', label: '— Tulis manual —' },
                      ...templates.map((t) => ({ value: t.id, label: `${t.code} · ${t.title}` })),
                    ]}
                  />
                </div>
              </div>
              <div>
                <label className="mb-1 block text-xs font-black">Isi Pesan * (gunakan {'{{name}}'} untuk nama)</label>
                <textarea
                  required
                  rows={4}
                  value={form.body}
                  onChange={(e) => setForm((f) => ({ ...f, body: e.target.value }))}
                  placeholder="Halo Kak {{name}}, ada info spesial..."
                  className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-sm font-semibold"
                />
              </div>
              <div>
                <label className="mb-1 block text-xs font-black">Jadwal Kirim (kosongkan untuk simpan Draf)</label>
                <input
                  type="datetime-local"
                  value={form.scheduled_at}
                  onChange={(e) => setForm((f) => ({ ...f, scheduled_at: e.target.value }))}
                  className="w-full rounded-xl border-2 border-ink bg-paper px-3 py-2 text-sm font-bold"
                />
              </div>
              <div className="rounded-xl border-2 border-ink/20 bg-paper-muted p-3">
                <label className="flex cursor-pointer items-center gap-2 text-xs font-black">
                  <input type="checkbox" checked={allCusts} onChange={(e) => setAllCusts(e.target.checked)} className="h-4 w-4 accent-ink" />
                  Kirim ke seluruh pelanggan brand ini ({customers.length} kontak, grup & nomor WA Owner otomatis dikecualikan)
                </label>
                {!allCusts && (
                  <div className="mt-2 max-h-40 space-y-1 overflow-y-auto pr-1">
                    {customers.map((c) => (
                      <label key={c.id} className="flex cursor-pointer items-center gap-2 rounded-lg bg-paper px-2 py-1 text-xs font-bold">
                        <input
                          type="checkbox"
                          checked={selectedCustIds.includes(c.id)}
                          onChange={(e) => {
                            setSelectedCustIds((prev) => (e.target.checked ? [...prev, c.id] : prev.filter((x) => x !== c.id)));
                          }}
                          className="h-3.5 w-3.5 accent-ink"
                        />
                        {c.name} <span className="text-ink/55">({c.phone})</span>
                      </label>
                    ))}
                  </div>
                )}
              </div>
            </div>
            <div className="mt-5 flex justify-end gap-2">
              <button type="button" onClick={() => setCreateOpen(false)} className="pop-btn bg-paper px-4 py-2 text-xs font-black">Batal</button>
              <button type="submit" disabled={saving} className="pop-btn bg-mint px-4 py-2 text-xs font-black disabled:opacity-60">
                {saving ? 'Menyimpan…' : 'Simpan Broadcast'}
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Detail / Report Modal */}
      {detail && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <div className="pop-card max-h-[85vh] w-full max-w-2xl overflow-y-auto bg-paper p-5">
            <div className="flex items-center justify-between">
              <div>
                <h2 className="text-lg font-black">Laporan Broadcast — {detail.broadcast.name}</h2>
                <div className="mt-1 flex items-center gap-2 text-xs font-bold text-ink/65">
                  <BrandBadge name={detail.broadcast.brand_name} color={detail.broadcast.brand_color} />
                  <span>Total: {detail.broadcast.total_recipients}</span>
                  <span className="text-success">Terkirim: {detail.broadcast.sent_count}</span>
                  <span className="text-danger">Gagal: {detail.broadcast.failed_count}</span>
                </div>
              </div>
              <button type="button" onClick={() => setDetail(null)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper p-0">
                <X className="h-4 w-4" />
              </button>
            </div>
            <div className="mt-4 space-y-2">
              {detail.recipients.map((rc) => (
                <div key={rc.id} className="flex items-center justify-between gap-2 rounded-xl border border-ink/20 bg-paper-muted px-3 py-2 text-xs font-bold">
                  <div>
                    <div>{rc.name || rc.phone}</div>
                    <div className="text-[11px] text-ink/60">{rc.wa_jid}</div>
                  </div>
                  <div className="flex items-center gap-1.5">
                    {rc.status === 'sent' && <CheckCircle2 className="h-3.5 w-3.5 text-success" />}
                    <span className="uppercase">{rc.status}</span>
                    {rc.error_message && <span className="max-w-[160px] truncate text-danger" title={rc.error_message}>({rc.error_message})</span>}
                  </div>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
export default BroadcastPage;
