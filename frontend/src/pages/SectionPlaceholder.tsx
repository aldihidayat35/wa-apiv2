import { Hammer } from 'lucide-react';
import { useNavigate } from 'react-router-dom';

export function SectionPlaceholder({
  title,
  phase,
  description,
}: {
  title: string;
  phase: string;
  description: string;
}) {
  const navigate = useNavigate();
  return (
    <div className="mx-auto max-w-3xl">
      <div className="pop-card p-6 sm:p-8 text-center">
        <span className="mx-auto flex h-14 w-14 items-center justify-center rounded-[14px] border-2 border-ink bg-lemon shadow-pop-sm">
          <Hammer className="h-7 w-7 text-ink" strokeWidth={2.5} />
        </span>
        <span className="mt-4 inline-block rounded-full border-2 border-ink bg-lilac-soft px-3 py-0.5 text-xs font-black">
          Dijadwalkan pada {phase}
        </span>
        <h1 className="mt-3 text-2xl font-black text-ink">{title}</h1>
        <p className="mx-auto mt-2 max-w-lg text-sm font-semibold text-ink/75">{description}</p>
        <button
          type="button"
          onClick={() => navigate('/dashboard')}
          className="pop-btn mt-5 bg-mint px-5 py-2 text-sm"
        >
          Kembali ke Dashboard
        </button>
      </div>
    </div>
  );
}
