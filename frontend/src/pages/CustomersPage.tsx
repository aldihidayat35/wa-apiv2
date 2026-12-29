import { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Check, Edit3, MessageSquare, Search, Users, X } from 'lucide-react';
import { apiFetch } from '../lib/api';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { cn } from '../lib/utils';
import { CartoonAvatar } from '../components/mint/CartoonAvatar';
import { PageHeader } from '../components/mint/PageHeader';

interface CustItem {
  id: string;
  brand_id: string;
  brand_name: string;
  brand_color: string;
  phone: string;
  name: string;
  avatar_seed: string;
  latest_source: string;
  internal_notes: string;
  total_orders: number;
  active_orders: number;
}

interface GowaContact {
  jid: string;
  name: string;
}

export function CustomersPage() {
  const navigate = useNavigate();
  const { activeBrandId, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const reqSeq = useRef(0);

  const [tab, setTab] = useState<'crm' | 'gowa'>('crm');
  const [crmItems, setCrmItems] = useState<CustItem[]>([]);
  const [waContacts, setWaContacts] = useState<GowaContact[]>([]);
  const [waTotal, setWaTotal] = useState(0);
  const [q, setQ] = useState('');

  const [editingNote, setEditingNote] = useState<CustItem | null>(null);
  const [noteText, setNoteText] = useState('');
  const [savingNote, setSavingNote] = useState(false);

  const loadCRM = useCallback(async () => {
    const seq = ++reqSeq.current;
    setCrmItems([]);
    try {
      const qs = `?q=${encodeURIComponent(q)}${brandQueryParam('&')}`;
      const r = await apiFetch<{ items: CustItem[] }>(`/api/v1/customers${qs}`);
      if (seq === reqSeq.current) setCrmItems(r.items || []);
    } catch {
      if (seq === reqSeq.current) setCrmItems([]);
    }
  }, [q, brandQueryParam]);

  const loadContacts = useCallback(() => {
    apiFetch<{ items: GowaContact[]; total: number }>(`/api/v1/gowa/contacts?q=${encodeURIComponent(q)}`)
      .then((r) => {
        setWaContacts(r.items || []);
        setWaTotal(r.total || 0);
      })
      .catch(() => {});
  }, [q]);

  useEffect(() => {
    void loadCRM();
  }, [loadCRM, activeBrandId]);

  useEffect(() => {
    if (tab === 'gowa') void loadContacts();
  }, [tab, loadContacts]);

  const handleSaveNote = async () => {
    if (!editingNote) return;
    setSavingNote(true);
    try {
      await apiFetch(`/api/v1/customers/${editingNote.id}/notes`, {
        method: 'PATCH',
        body: JSON.stringify({ internal_notes: noteText }),
      });
      setCrmItems((prev) => prev.map((c) => (c.id === editingNote.id ? { ...c, internal_notes: noteText } : c)));
      setEditingNote(null);
      toast.success('Catatan internal brand tersimpan terpisah.');
    } catch {
      toast.error('Gagal menyimpan catatan internal');
    } finally {
      setSavingNote(false);
    }
  };

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      <PageHeader
        icon={<Users className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="mint"
        title="Kontak & Pelanggan"
        subtitle="Riwayat dan catatan pelanggan terpisah per brand."
        actions={
          <div className="flex w-full gap-2 sm:w-auto">
            <button type="button" onClick={() => setTab('crm')} className={cn('pop-btn flex-auto justify-center px-4 py-2 text-xs sm:flex-none', tab === 'crm' ? 'bg-lemon' : 'bg-paper')}>
              Pelanggan CRM ({crmItems.length})
            </button>
            <button type="button" onClick={() => setTab('gowa')} className={cn('pop-btn flex-auto justify-center px-4 py-2 text-xs sm:flex-none', tab === 'gowa' ? 'bg-mint' : 'bg-paper')}>
              Kontak WA Live ({waTotal})
            </button>
          </div>
        }
      />

      <div className="relative max-w-md">
        <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/60" />
        <input
          value={q}
          onChange={(e) => setQ(e.target.value)}
          placeholder="Cari nama atau nomor pelanggan…"
          className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper pl-9 pr-3 text-sm font-bold"
        />
      </div>

      {tab === 'gowa' ? (
        <div className="pop-card p-5 space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {waContacts.map((c) => (
              <div key={c.jid} className="flex items-center gap-3 rounded-[12px] border-2 border-ink bg-paper-muted p-3">
                <CartoonAvatar seed={c.name} name={c.name} size={40} />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm font-black">{c.name}</div>
                  <div className="truncate text-[11px] font-bold text-ink/65">{c.jid.split('@')[0]}</div>
                </div>
                <button
                  type="button"
                  onClick={() => navigate(`/inbox?jid=${encodeURIComponent(c.jid)}`)}
                  className="pop-btn inline-flex h-8 w-8 shrink-0 items-center justify-center bg-mint"
                  title="Buka di Chat"
                >
                  <MessageSquare className="h-4 w-4" />
                </button>
              </div>
            ))}
          </div>
        </div>
      ) : (
        <div className="pop-card p-5">
          <h2 className="mb-3 flex items-center gap-2 text-lg font-black"><Users className="h-5 w-5" /> Pelanggan CRM ({crmItems.length})</h2>
          {crmItems.length === 0 ? (
            <p className="py-8 text-center text-sm font-bold text-ink/60">Belum ada pelanggan pada brand yang dipilih.</p>
          ) : (
            <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
              {crmItems.map((c) => (
                <div key={c.id} className="rounded-[12px] border-2 border-ink bg-paper-muted p-3.5">
                  <div className="flex items-center gap-3">
                    <CartoonAvatar seed={c.avatar_seed} name={c.name} size={46} />
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="truncate text-base font-black">{c.name}</span>
                        <BrandBadge name={c.brand_name} color={c.brand_color} />
                      </div>
                      <div className="text-xs font-bold text-ink/70">{c.phone} · Sumber: {c.latest_source}</div>
                    </div>
                    <div className="text-right">
                      <span className="inline-block rounded-full border border-ink bg-mint px-2.5 py-0.5 text-xs font-black">{c.active_orders} aktif</span>
                      <div className="mt-0.5 text-[11px] font-bold text-ink/60">Total {c.total_orders}</div>
                    </div>
                  </div>
                  <div className="mt-2.5 flex items-start justify-between gap-2 rounded-lg border border-ink/20 bg-paper px-2.5 py-2 text-xs">
                    <div className="min-w-0 flex-1">
                      <span className="font-black text-ink/60">Catatan internal ({c.brand_name}): </span>
                      <span className="font-semibold text-ink/85">{c.internal_notes || 'Belum ada catatan.'}</span>
                    </div>
                    <button
                      type="button"
                      onClick={() => { setEditingNote(c); setNoteText(c.internal_notes || ''); }}
                      className="pop-btn shrink-0 bg-paper px-2 py-1 text-[10px] font-black"
                    >
                      <Edit3 className="h-3 w-3" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {editingNote && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md bg-paper p-5">
            <div className="flex items-center justify-between">
              <div>
                <h3 className="text-base font-black">Catatan Internal — {editingNote.name}</h3>
                <BrandBadge name={editingNote.brand_name} color={editingNote.brand_color} className="mt-1" />
              </div>
              <button type="button" onClick={() => setEditingNote(null)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper p-0">
                <X className="h-4 w-4" />
              </button>
            </div>
            <p className="mt-2 text-xs font-semibold text-ink/65">Catatan ini hanya berlaku di brand <strong>{editingNote.brand_name}</strong> dan tidak muncul di brand lain.</p>
            <textarea
              rows={4}
              value={noteText}
              onChange={(e) => setNoteText(e.target.value)}
              placeholder="Contoh: Suka revisi malam hari, referensi formal APA 7..."
              className="mt-3 w-full rounded-xl border-2 border-ink bg-paper p-3 text-sm font-semibold"
            />
            <div className="mt-4 flex justify-end gap-2">
              <button type="button" onClick={() => setEditingNote(null)} className="pop-btn bg-paper px-4 py-2 text-xs font-black">Batal</button>
              <button type="button" disabled={savingNote} onClick={() => void handleSaveNote()} className="pop-btn flex items-center gap-1 bg-mint px-4 py-2 text-xs font-black disabled:opacity-60">
                <Check className="h-3.5 w-3.5" /> {savingNote ? 'Menyimpan…' : 'Simpan'}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
export default CustomersPage;
