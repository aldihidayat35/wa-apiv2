import React from 'react';
import { ArrowUpRight, ArrowDownRight, Info } from 'lucide-react';
import { cn, formatNumberID } from '../../lib/utils';

export interface StatCardProps {
  label: string;
  value: number;
  deltaPct: number | null;
  tooltip: string;
  tone: 'mint' | 'lemon' | 'lilac' | 'mint2';
  icon: React.ReactNode;
  sparkData: number[];
  onClick?: () => void;
}

const TONE_MAP = {
  mint: {
    iconBg: 'bg-mint-soft',
    stroke: '#1FA87D',
    fill: '#A2F9DB',
  },
  lemon: {
    iconBg: 'bg-lemon',
    stroke: '#B59B00',
    fill: '#FFF367',
  },
  lilac: {
    iconBg: 'bg-lilac-soft',
    stroke: '#7C4DFF',
    fill: '#D9B7FA',
  },
  mint2: {
    iconBg: 'bg-mint-soft',
    stroke: '#0F8A64',
    fill: '#7CEFCF',
  },
};

function MiniSparkline({ data, stroke, fill }: { data: number[]; stroke: string; fill: string }) {
  const safe = data.length >= 2 ? data : [0, 1, 0.5, 1.2, 1];
  const max = Math.max(...safe, 1);
  const w = 120;
  const h = 44;
  const step = w / (safe.length - 1);
  const pts = safe.map((v, i) => {
    const x = i * step;
    const y = h - 4 - (v / max) * (h - 10);
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  });
  const linePath = `M ${pts.join(' L ')}`;
  const areaPath = `${linePath} L ${w},${h} L 0,${h} Z`;

  return (
    <svg viewBox={`0 0 ${w} ${h}`} className="h-11 w-24 shrink-0 sm:w-28" aria-hidden="true" focusable="false">
      <path d={areaPath} fill={fill} opacity="0.55" />
      <path d={linePath} fill="none" stroke={stroke} strokeWidth="2.8" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

export function StatCard({ label, value, deltaPct, tooltip, tone, icon, sparkData, onClick }: StatCardProps) {
  const theme = TONE_MAP[tone];
  const isUp = deltaPct !== null && deltaPct >= 0;

  return (
    <button
      type="button"
      onClick={onClick}
      title={tooltip}
      className={cn(
        'pop-card pop-focus group flex h-full w-full flex-col justify-between p-4 text-left transition-transform duration-100 hover:-translate-y-0.5 active:translate-y-0'
      )}
    >
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <span
            className={cn(
              'flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] border-2 border-ink text-ink',
              theme.iconBg
            )}
          >
            {icon}
          </span>
          <span className="truncate text-[14px] font-extrabold leading-tight text-ink">{label}</span>
        </div>
        <span className="shrink-0 text-ink/50 group-hover:text-ink" aria-label={tooltip}>
          <Info className="h-4 w-4" strokeWidth={2.2} />
        </span>
      </div>

      <div className="mt-3 flex items-end justify-between gap-2">
        <div className="min-w-0">
          <div className="text-[28px] font-black leading-none tracking-tight text-ink sm:text-[32px]">
            {formatNumberID(value)}
          </div>
          <div className="mt-2">
            {deltaPct === null ? (
              <span className="inline-flex items-center rounded-full border border-ink/40 bg-paper-muted px-2 py-0.5 text-[11px] font-bold text-ink/80">
                Belum ada pembanding
              </span>
            ) : (
              <span
                className={cn(
                  'inline-flex items-center gap-0.5 rounded-full border border-ink px-2 py-0.5 text-[12px] font-extrabold',
                  isUp ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                )}
              >
                {isUp ? <ArrowUpRight className="h-3.5 w-3.5" strokeWidth={2.6} /> : <ArrowDownRight className="h-3.5 w-3.5" strokeWidth={2.6} />}
                {isUp ? `+${deltaPct}%` : `${deltaPct}%`}
              </span>
            )}
          </div>
        </div>

        <MiniSparkline data={sparkData} stroke={theme.stroke} fill={theme.fill} />
      </div>
    </button>
  );
}
