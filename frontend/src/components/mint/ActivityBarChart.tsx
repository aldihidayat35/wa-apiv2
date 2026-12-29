import { useState } from 'react';
import { BarChart3 } from 'lucide-react';
import { formatNumberID } from '../../lib/utils';
import { PopSelect } from './PopSelect';

export interface ChartPoint {
  label: string;
  date: string;
  inbound: number;
  outbound: number;
  ai_replied?: number;
}

export function ActivityBarChart({
  data,
  period,
  onPeriodChange,
}: {
  data: ChartPoint[];
  period: string;
  onPeriodChange: (p: string) => void;
}) {
  const [hoveredIdx, setHoveredIdx] = useState<number | null>(null);

  const rawMax = Math.max(...data.flatMap((d) => [d.inbound, d.outbound]), 1);
  // Nice rounded top tick
  const step = rawMax <= 10 ? 2 : rawMax <= 25 ? 5 : rawMax <= 50 ? 10 : Math.ceil(rawMax / 5 / 10) * 10;
  const maxVal = Math.max(step * 5, 10);
  const ticks = [0, 1, 2, 3, 4, 5].map((i) => i * step).reverse();

  const totalIn = data.reduce((s, d) => s + d.inbound, 0);
  const totalOut = data.reduce((s, d) => s + d.outbound, 0);

  return (
    <div className="pop-card flex h-full flex-col p-4 sm:p-5">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex items-start gap-2.5">
          <span className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg border-2 border-ink bg-paper-muted">
            <BarChart3 className="h-4 w-4 text-ink" strokeWidth={2.5} />
          </span>
          <div>
            <h2 className="text-[20px] font-black leading-tight text-ink">Aktivitas Pesan</h2>
            <p className="text-[13px] font-semibold text-ink/70">Perbandingan pesan masuk dan terkirim.</p>
          </div>
        </div>

        <PopSelect
          value={period}
          onChange={onPeriodChange}
          size="md"
          align="right"
          ariaLabel="Pilih periode grafik"
          className="w-[126px]"
          buttonClassName="rounded-[10px] text-[13px] shadow-pop-sm"
          options={[
            { value: '1d', label: 'Hari Ini' },
            { value: '7d', label: '7 Hari' },
            { value: '30d', label: '30 Hari' },
            { value: '1y', label: '1 Tahun' },
          ]}
        />
      </div>

      {/* Screen-reader accessible summary so color is never the sole indicator */}
      <p className="sr-only">
        Ringkasan periode {period}: total {formatNumberID(totalIn)} pesan masuk dan {formatNumberID(totalOut)} pesan terkirim.
      </p>

      {/* Bar chart area */}
      <div className="relative mt-5 flex-1 min-h-[210px] overflow-x-auto pb-1">
        <div className={data.length >= 12 ? 'flex h-[200px] min-w-[440px] gap-2 sm:min-w-[320px]' : 'flex h-[200px] min-w-[320px] gap-2'}>
          {/* Y-axis labels */}
          <div className="flex flex-col justify-between pb-6 pr-1 text-right text-[12px] font-bold text-ink/70">
            {ticks.map((t) => (
              <span key={t} className="leading-none">
                {formatNumberID(t)}
              </span>
            ))}
          </div>

          {/* Plot */}
          <div className="relative flex flex-1 flex-col">
            {/* Horizontal grid lines */}
            <div className="pointer-events-none absolute inset-x-0 bottom-6 top-0 flex flex-col justify-between">
              {ticks.map((t) => (
                <div key={t} className="w-full border-t border-dashed border-warm-line" />
              ))}
            </div>

            {/* Bars */}
            <div className="relative z-10 flex flex-1 items-end justify-around gap-1.5 border-b-2 border-ink px-1 pb-0">
              {data.length === 0 ? (
                <div className="flex h-full w-full items-center justify-center text-sm font-bold text-ink/60">
                  Belum ada aktivitas pesan pada periode ini.
                </div>
              ) : (
                data.map((d, idx) => {
                  const inH = Math.max(2, (d.inbound / maxVal) * 100);
                  const outH = Math.max(2, (d.outbound / maxVal) * 100);
                  return (
                    <div
                      key={d.date}
                      onMouseEnter={() => setHoveredIdx(idx)}
                      onMouseLeave={() => setHoveredIdx(null)}
                      className="group relative flex h-full flex-1 flex-col items-center justify-end"
                    >
                      {hoveredIdx === idx && (
                        <div className="pointer-events-none absolute -top-12 left-1/2 z-20 -translate-x-1/2 whitespace-nowrap rounded-lg border-2 border-ink bg-ink px-2.5 py-1 text-[11px] font-extrabold text-paper shadow-pop-sm">
                          {/^\d{4}-\d{2}$/.test(d.date) ? `${d.label} ${d.date.slice(0, 4)}` : d.label}: Masuk {formatNumberID(d.inbound)} · Keluar {formatNumberID(d.outbound)}
                        </div>
                      )}
                      <div className="flex h-full w-full max-w-[44px] items-end justify-center gap-0.5 sm:gap-1">
                        <div
                          className="w-1/2 rounded-t-[5px] border-2 border-b-0 border-ink bg-mint transition-all duration-200 group-hover:brightness-95"
                          style={{ height: `${inH}%` }}
                          title={`Pesan Masuk (${d.label}): ${d.inbound}`}
                        />
                        <div
                          className="w-1/2 rounded-t-[5px] border-2 border-b-0 border-ink bg-lilac transition-all duration-200 group-hover:brightness-95"
                          style={{ height: `${outH}%` }}
                          title={`Pesan Terkirim (${d.label}): ${d.outbound}`}
                        />
                      </div>
                    </div>
                  );
                })
              )}
            </div>

            {/* X-axis labels */}
            <div className="flex h-6 items-center justify-around px-1">
              {data.map((d) => (
                <span key={d.date} className="flex-1 truncate text-center text-[12px] font-extrabold text-ink/80">
                  {d.label}
                </span>
              ))}
            </div>
          </div>
        </div>
      </div>

      {/* Legend */}
      <div className="mt-3 flex flex-wrap items-center justify-center gap-5 text-[13px] font-extrabold text-ink">
        <span className="inline-flex items-center gap-2">
          <span className="inline-block h-3.5 w-3.5 rounded-[4px] border-2 border-ink bg-mint" />
          Pesan Masuk ({formatNumberID(totalIn)})
        </span>
        <span className="inline-flex items-center gap-2">
          <span className="inline-block h-3.5 w-3.5 rounded-[4px] border-2 border-ink bg-lilac" />
          Pesan Terkirim ({formatNumberID(totalOut)})
        </span>
      </div>
    </div>
  );
}
