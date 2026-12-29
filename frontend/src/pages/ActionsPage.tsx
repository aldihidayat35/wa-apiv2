import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { ArrowRight, CircleAlert } from 'lucide-react';
import { apiFetch } from '../lib/api';
import { cn, formatDateTimeID } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { BrandBadge, useBrand } from '../context/BrandContext';
import { PageHeader } from '../components/mint/PageHeader';

interface ActionItem {
  id: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  kind: string;
  title: string;
  subtitle: string;
  href: string;
  severity: string;
  due_at?: string;
}

export function ActionsPage() {
  const { timezone } = useAuth();
  const { activeBrandId, brandQueryParam } = useBrand();
  const navigate = useNavigate();
  const reqSeq = useRef(0);
  const [items, setItems] = useState<ActionItem[]>([]);
  const [loading, setLoading] = useState(true);

  useEffect(() => {
    const seq = ++reqSeq.current;
    setLoading(true);
    setItems([]);
    apiFetch<{ items: ActionItem[] }>(`/api/v1/actions${brandQueryParam('?')}`)
      .then((r) => {
        if (seq === reqSeq.current) setItems(r.items || []);
      })
      .finally(() => {
        if (seq === reqSeq.current) setLoading(false);
      });
  }, [activeBrandId, brandQueryParam]);

  return (
    <div className="mx-auto max-w-5xl space-y-5">
      <PageHeader
        icon={<CircleAlert className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lemon"
        title={`Perlu Tindakan (${items.length})`}
        subtitle="Antrean prioritas yang menunggu tindak lanjut Anda."
      />

      {loading ? (
        <div className="pop-card h-32 animate-pulse bg-paper-muted" />
      ) : items.length === 0 ? (
        <div className="pop-card p-8 text-center text-sm font-bold text-ink/65">Semua antrean bersih pada filter brand ini.</div>
      ) : (
        <div className="space-y-3">
          {items.map((it) => (
            <button
              key={it.id}
              type="button"
              onClick={() => navigate(it.href)}
              className={cn(
                'pop-card pop-focus flex w-full items-center justify-between gap-4 p-4 text-left transition-transform hover:-translate-y-0.5',
                it.severity === 'lemon' ? 'bg-lemon-soft' : it.severity === 'lilac' ? 'bg-lilac-soft' : it.severity === 'danger' ? 'bg-danger-bg' : 'bg-mint-soft/70'
              )}
            >
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-base font-black text-ink">{it.title}</span>
                  {it.brand_name && <BrandBadge name={it.brand_name} color={it.brand_color} />}
                </div>
                <div className="text-xs font-bold text-ink/80">{it.subtitle}</div>
                {it.due_at && <div className="mt-0.5 text-[11px] font-bold text-ink/60">Tenggat: {formatDateTimeID(it.due_at, timezone)} WIB</div>}
              </div>
              <ArrowRight className="h-5 w-5 shrink-0 text-ink" strokeWidth={2.5} />
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
export default ActionsPage;
