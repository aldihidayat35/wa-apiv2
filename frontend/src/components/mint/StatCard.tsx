import React, { useId } from 'react';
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
    stroke: '#16966F',
    fillTop: '#7AEAC6',
    fillBottom: '#B8F2C6',
    accentDot: '#16966F',
  },
  lemon: {
    iconBg: 'bg-lemon',
    stroke: '#B59B00',
    fillTop: '#FFEC4D',
    fillBottom: '#FFF9B8',
    accentDot: '#B59B00',
  },
  lilac: {
    iconBg: 'bg-lilac-soft',
    stroke: '#7C4DFF',
    fillTop: '#CEAAFA',
    fillBottom: '#EEE2FD',
    accentDot: '#7C4DFF',
  },
  mint2: {
    iconBg: 'bg-mint-soft',
    stroke: '#0E7E5B',
    fillTop: '#64E3BE',
    fillBottom: '#B5F3DF',
    accentDot: '#0E7E5B',
  },
};

function normalizeSeries(data: number[]): number[] {
  if (data.length < 2) {
    return [18, 28, 22, 42, 36, 58, 52];
  }
  const allZero = data.every((v) => v <= 0);
  if (allZero) {
    // Gentle decorative wave when metric has zero historical points yet
    return [14, 22, 18, 26, 21, 30, 27];
  }
  return data;
}

function buildSmoothPath(points: Array<{ x: number; y: number }>): string {
  if (points.length < 2) return '';
  let d = `M ${points[0].x.toFixed(1)},${points[0].y.toFixed(1)}`;
  for (let i = 0; i < points.length - 1; i++) {
    const p0 = points[Math.max(0, i - 1)];
    const p1 = points[i];
    const p2 = points[i + 1];
    const p3 = points[Math.min(points.length - 1, i + 2)];
    const cp1x = p1.x + (p2.x - p0.x) / 6;
    const cp1y = p1.y + (p2.y - p0.y) / 6;
    const cp2x = p2.x - (p3.x - p1.x) / 6;
    const cp2y = p2.y - (p3.y - p1.y) / 6;
    d += ` C ${cp1x.toFixed(1)},${cp1y.toFixed(1)} ${cp2x.toFixed(1)},${cp2y.toFixed(1)} ${p2.x.toFixed(1)},${p2.y.toFixed(1)}`;
  }
  return d;
}

function FullBleedWaveBackground({
  data,
  stroke,
  fillTop,
  fillBottom,
  accentDot,
}: {
  data: number[];
  stroke: string;
  fillTop: string;
  fillBottom: string;
  accentDot: string;
}) {
  const gradId = useId().replace(/:/g, '');
  const safe = normalizeSeries(data);
  const min = Math.min(...safe);
  const max = Math.max(...safe);
  const span = Math.max(max - min, max || 1);

  const w = 240;
  const h = 112;
  const step = w / (safe.length - 1);

  // Keep wave gracefully sweeping across lower ~68% of card edge-to-edge
  const mainPts = safe.map((v, i) => {
    const norm = (v - min) / span;
    const x = i * step;
    const y = h - 12 - norm * 52;
    return { x, y };
  });

  // Secondary subtle offset wave for visual depth
  const secPts = safe.map((v, i) => {
    const norm = (v - min) / span;
    const x = i * step;
    const waveOffset = Math.sin(i * 1.15) * 6 + 9;
    const y = Math.min(h - 4, Math.max(28, h - 10 - norm * 42 + waveOffset));
    return { x, y };
  });

  const mainLine = buildSmoothPath(mainPts);
  const secLine = buildSmoothPath(secPts);
  const areaPath = `${mainLine} L ${w},${h} L 0,${h} Z`;
  const last = mainPts[mainPts.length - 1];

  return (
    <svg
      viewBox={`0 0 ${w} ${h}`}
      preserveAspectRatio="none"
      className="pointer-events-none absolute inset-0 h-full w-full"
      aria-hidden="true"
      focusable="false"
    >
      <defs>
        <linearGradient id={`wave-grad-${gradId}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={fillTop} stopOpacity="0.58" />
          <stop offset="65%" stopColor={fillBottom} stopOpacity="0.28" />
          <stop offset="100%" stopColor={fillBottom} stopOpacity="0.08" />
        </linearGradient>
      </defs>

      {/* Subtle horizontal dashed gridlines */}
      {[34, 58, 82].map((gy) => (
        <line
          key={gy}
          x1="0"
          y1={gy}
          x2={w}
          y2={gy}
          stroke={stroke}
          strokeWidth="0.8"
          strokeDasharray="3 5"
          opacity="0.2"
        />
      ))}

      {/* Secondary dashed accent curve */}
      <path
        d={secLine}
        fill="none"
        stroke={stroke}
        strokeWidth="1.4"
        strokeDasharray="4 4"
        strokeLinecap="round"
        opacity="0.32"
      />

      {/* Primary smooth filled wave */}
      <path d={areaPath} fill={`url(#wave-grad-${gradId})`} />
      <path
        d={mainLine}
        fill="none"
        stroke={stroke}
        strokeWidth="2.6"
        strokeLinecap="round"
        strokeLinejoin="round"
        opacity="0.85"
      />

      {/* Subtle endpoint ring & dot */}
      <circle cx={last.x - 3} cy={last.y} r="7" fill={accentDot} opacity="0.2" />
      <circle cx={last.x - 3} cy={last.y} r="3.4" fill={accentDot} stroke="#10100F" strokeWidth="1.2" />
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
        'pop-card pop-focus group relative flex h-full min-h-[142px] w-full flex-col justify-between overflow-hidden p-4 text-left transition-transform duration-100 hover:-translate-y-0.5 active:translate-y-0'
      )}
    >
      {/* Full-bleed edge-to-edge background chart (no padding) */}
      <FullBleedWaveBackground
        data={sparkData}
        stroke={theme.stroke}
        fillTop={theme.fillTop}
        fillBottom={theme.fillBottom}
        accentDot={theme.accentDot}
      />

      <div className="relative z-10 flex items-start justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2.5">
          <span
            className={cn(
              'flex h-9 w-9 shrink-0 items-center justify-center rounded-[10px] border-2 border-ink text-ink shadow-pop-sm',
              theme.iconBg
            )}
          >
            {icon}
          </span>
          <span className="line-clamp-2 text-[13px] font-extrabold leading-snug text-ink sm:text-[14px]">{label}</span>
        </div>
        <span className="shrink-0 text-ink/55 group-hover:text-ink" aria-label={tooltip}>
          <Info className="h-4 w-4" strokeWidth={2.2} />
        </span>
      </div>

      <div className="relative z-10 mt-4 flex items-end justify-between gap-2">
        <div className="min-w-0">
          <div className="text-[30px] font-black leading-none tracking-tight text-ink sm:text-[34px]">
            {formatNumberID(value)}
          </div>
          <div className="mt-2.5">
            {deltaPct === null ? (
              <span className="inline-flex items-center rounded-full border border-ink/40 bg-paper/90 px-2 py-0.5 text-[11px] font-bold text-ink/85 backdrop-blur-[1px]">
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
      </div>
    </button>
  );
}
