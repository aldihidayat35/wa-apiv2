import React from 'react';
import {
  AlertTriangle,
  Brain,
  Check,
  CheckCircle2,
  ClipboardList,
  Clock,
  CreditCard,
  Eye,
  Hand,
  MessageSquareHeart,
  QrCode,
  ShieldCheck,
  Sparkles,
  Wrench,
} from 'lucide-react';
import { cn } from '../../lib/utils';

export interface AILabZoneMeta {
  id: string;
  order: number;
  label: string;
  short_label: string;
  description: string;
  entry_criteria: string;
  exit_criteria: string;
  guardrails: string[];
  skill_categories: string[];
  is_branch: boolean;
}

export interface SimImageGateReport {
  total_images_batch: number;
  total_images_burst: number;
  action: string;
  vision_calls_used: number;
  tokens_saved: boolean;
  summary: string;
  payment_proof_match?: string;
}

interface AIZoneFlowchartProps {
  zones: AILabZoneMeta[];
  currentZone: string;
  visitedZones: string[];
  selectedZone: string;
  onSelectZone: (zoneId: string) => void;
  lastImageGate?: SimImageGateReport | null;
  zoneReason?: string;
}

const ZONE_ICONS: Record<string, React.ReactNode> = {
  SAPAAN_AWAL: <MessageSquareHeart className="h-4 w-4" strokeWidth={2.5} />,
  MENUNGGU_FORM: <ClipboardList className="h-4 w-4" strokeWidth={2.5} />,
  GALI_KEBUTUHAN: <Brain className="h-4 w-4" strokeWidth={2.5} />,
  MENUNGGU_HARGA_OWNER: <Clock className="h-4 w-4" strokeWidth={2.5} />,
  MENUNGGU_SETUJU_DP: <Hand className="h-4 w-4" strokeWidth={2.5} />,
  MENUNGGU_BAYAR_DP: <QrCode className="h-4 w-4" strokeWidth={2.5} />,
  MENUNGGU_VERIFIKASI_OWNER: <CreditCard className="h-4 w-4" strokeWidth={2.5} />,
  DIPROSES: <Wrench className="h-4 w-4" strokeWidth={2.5} />,
  SELESAI_REVISI: <CheckCircle2 className="h-4 w-4" strokeWidth={2.5} />,
  ESKALASI_OWNER: <AlertTriangle className="h-4 w-4" strokeWidth={2.5} />,
};

interface NodePos {
  id: string;
  x: number; // center x in SVG viewBox (0..1040)
  y: number; // center y in SVG viewBox (0..330)
}

const NODE_POSITIONS: NodePos[] = [
  { id: 'SAPAAN_AWAL', x: 85, y: 155 },
  { id: 'MENUNGGU_FORM', x: 230, y: 155 },
  { id: 'GALI_KEBUTUHAN', x: 375, y: 155 },
  { id: 'MENUNGGU_HARGA_OWNER', x: 455, y: 52 },
  { id: 'MENUNGGU_SETUJU_DP', x: 530, y: 155 },
  { id: 'MENUNGGU_BAYAR_DP', x: 675, y: 155 },
  { id: 'MENUNGGU_VERIFIKASI_OWNER', x: 815, y: 155 },
  { id: 'DIPROSES', x: 955, y: 155 },
  { id: 'SELESAI_REVISI', x: 955, y: 270 },
  { id: 'ESKALASI_OWNER', x: 230, y: 272 },
];

const EDGES: Array<{ from: string; to: string; dashed?: boolean; label?: string; lx?: number; ly?: number }> = [
  { from: 'SAPAAN_AWAL', to: 'MENUNGGU_FORM' },
  { from: 'MENUNGGU_FORM', to: 'GALI_KEBUTUHAN' },
  { from: 'GALI_KEBUTUHAN', to: 'MENUNGGU_SETUJU_DP', label: 'Harga pas', lx: 452, ly: 145 },
  { from: 'GALI_KEBUTUHAN', to: 'MENUNGGU_HARGA_OWNER', dashed: true, label: 'Fleksibel', lx: 392, ly: 92 },
  { from: 'MENUNGGU_HARGA_OWNER', to: 'MENUNGGU_SETUJU_DP', dashed: true, label: 'Balas harga', lx: 518, ly: 92 },
  { from: 'MENUNGGU_SETUJU_DP', to: 'MENUNGGU_BAYAR_DP' },
  { from: 'MENUNGGU_BAYAR_DP', to: 'MENUNGGU_VERIFIKASI_OWNER' },
  { from: 'MENUNGGU_VERIFIKASI_OWNER', to: 'DIPROSES', label: 'ACC', lx: 885, ly: 145 },
  { from: 'DIPROSES', to: 'SELESAI_REVISI' },
  { from: 'SAPAAN_AWAL', to: 'ESKALASI_OWNER', dashed: true, label: 'Tak tahu', lx: 122, ly: 226 },
  { from: 'GALI_KEBUTUHAN', to: 'ESKALASI_OWNER', dashed: true },
];

export function AIZoneFlowchart({
  zones,
  currentZone,
  visitedZones,
  selectedZone,
  onSelectZone,
  lastImageGate,
  zoneReason,
}: AIZoneFlowchartProps) {
  const zoneMap = React.useMemo(() => {
    const m = new Map<string, AILabZoneMeta>();
    for (const z of zones) m.set(z.id, z);
    return m;
  }, [zones]);

  const posMap = React.useMemo(() => {
    const m = new Map<string, NodePos>();
    for (const p of NODE_POSITIONS) m.set(p.id, p);
    return m;
  }, []);

  const visitedSet = React.useMemo(() => new Set(visitedZones), [visitedZones]);
  const selectedMeta = zoneMap.get(selectedZone) || zoneMap.get(currentZone) || zones[0];
  const currentMeta = zoneMap.get(currentZone);

  const gateBadge = (() => {
    if (!lastImageGate || lastImageGate.action === 'none') {
      return { text: 'Smart Image Gate: Siaga (≤5 baca Vision · >5 skip 0 token)', cls: 'bg-paper text-ink/70' };
    }
    if (lastImageGate.action === 'skipped_bulk_docs' || lastImageGate.action === 'skipped_doc_caption') {
      return { text: `Smart Image Gate: SKIP 0 Token (${lastImageGate.total_images_burst} foto)`, cls: 'bg-lemon text-ink' };
    }
    if (lastImageGate.action === 'payment_proof_analyzed') {
      return { text: `Smart Image Gate: Bukti Bayar Vision (${lastImageGate.payment_proof_match || 'CEK'})`, cls: 'bg-mint text-ink' };
    }
    if (lastImageGate.action === 'vision_read') {
      return { text: `Smart Image Gate: Baca ${lastImageGate.vision_calls_used} Gambar Soal`, cls: 'bg-lilac-soft text-ink' };
    }
    return { text: 'Smart Image Gate: Fallback Cek Manual', cls: 'bg-lemon-soft text-ink' };
  })();

  return (
    <div className="space-y-3">
      {/* Status Banner */}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <span className="inline-flex items-center gap-1.5 rounded-full border-2 border-ink bg-mint px-3 py-1 text-[11px] font-black shadow-pop-sm">
            <span className="h-2 w-2 animate-ping rounded-full bg-ink" />
            Zona Aktif: {currentMeta?.short_label || currentZone}
          </span>
          {zoneReason && (
            <span className="text-[11px] font-bold text-ink/70">{zoneReason}</span>
          )}
        </div>
        <span className={cn('inline-flex items-center gap-1 rounded-full border-2 border-ink px-2.5 py-0.5 text-[10px] font-black', gateBadge.cls)}>
          <Eye className="h-3 w-3" /> {gateBadge.text}
        </span>
      </div>

      {/* Flowchart Canvas */}
      <div className="overflow-x-auto rounded-[16px] border-2 border-ink bg-[#fdfbf4] p-3 shadow-pop-sm">
        <div className="relative mx-auto min-w-[960px]" style={{ width: '1040px', height: '330px' }}>
          <svg
            viewBox="0 0 1040 330"
            className="pointer-events-none absolute inset-0 h-full w-full"
            aria-hidden="true"
          >
            <defs>
              <marker id="arrow-active" markerWidth="9" markerHeight="9" refX="8" refY="4.5" orient="auto">
                <path d="M0,1 L8,4.5 L0,8 Z" fill="#18181b" />
              </marker>
              <marker id="arrow-muted" markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto">
                <path d="M0,1 L7,4 L0,7 Z" fill="#a1a1aa" />
              </marker>
            </defs>

            {EDGES.map((e, idx) => {
              const p1 = posMap.get(e.from);
              const p2 = posMap.get(e.to);
              if (!p1 || !p2) return null;
              const dx = p2.x - p1.x;
              const dy = p2.y - p1.y;
              const dist = Math.hypot(dx, dy) || 1;
              const pad = 34;
              const x1 = p1.x + (dx / dist) * pad;
              const y1 = p1.y + (dy / dist) * pad;
              const x2 = p2.x - (dx / dist) * (pad + 4);
              const y2 = p2.y - (dy / dist) * (pad + 4);
              const isTraversed = visitedSet.has(e.from) && visitedSet.has(e.to);
              return (
                <g key={`${e.from}-${e.to}-${idx}`}>
                  <line
                    x1={x1}
                    y1={y1}
                    x2={x2}
                    y2={y2}
                    stroke={isTraversed ? '#18181b' : '#b4b4bb'}
                    strokeWidth={isTraversed ? 3 : 2}
                    strokeDasharray={e.dashed && !isTraversed ? '6 5' : undefined}
                    markerEnd={isTraversed ? 'url(#arrow-active)' : 'url(#arrow-muted)'}
                  />
                  {e.label && e.lx && e.ly && (
                    <g>
                      <rect
                        x={e.lx - 32}
                        y={e.ly - 10}
                        width={64}
                        height={16}
                        rx={8}
                        fill="#ffffff"
                        stroke={isTraversed ? '#18181b' : '#d4d4d8'}
                        strokeWidth={1.2}
                      />
                      <text
                        x={e.lx}
                        y={e.ly + 2}
                        textAnchor="middle"
                        fontSize="9"
                        fontWeight="800"
                        fill={isTraversed ? '#18181b' : '#71717a'}
                      >
                        {e.label}
                      </text>
                    </g>
                  )}
                </g>
              );
            })}
          </svg>

          {NODE_POSITIONS.map((pos) => {
            const meta = zoneMap.get(pos.id);
            const isActive = currentZone === pos.id;
            const isVisited = visitedSet.has(pos.id) && !isActive;
            const isSelected = selectedZone === pos.id;
            const isBranch = Boolean(meta?.is_branch);

            const circleClass = isActive
              ? isBranch
                ? 'bg-lilac-soft ring-4 ring-mint/60 scale-105'
                : 'bg-mint ring-4 ring-lemon/70 scale-105'
              : isVisited
                ? 'bg-lemon-soft'
                : 'bg-paper opacity-90';

            return (
              <button
                key={pos.id}
                type="button"
                onClick={() => onSelectZone(pos.id)}
                className="group absolute flex -translate-x-1/2 -translate-y-1/2 flex-col items-center focus:outline-none"
                style={{ left: `${pos.x}px`, top: `${pos.y}px`, width: '112px' }}
                title={meta?.label || pos.id}
              >
                <div
                  className={cn(
                    'relative flex h-14 w-14 items-center justify-center rounded-full border-[2.5px] border-ink transition-all duration-200 group-hover:-translate-y-0.5',
                    circleClass,
                    isActive ? 'shadow-pop' : 'shadow-pop-sm',
                    isSelected && 'outline outline-2 outline-offset-2 outline-ink'
                  )}
                >
                  {isActive && (
                    <span className="absolute -inset-1 animate-ping rounded-full border-2 border-mint opacity-50" />
                  )}
                  <span className="text-ink">{ZONE_ICONS[pos.id] || <Sparkles className="h-4 w-4" />}</span>
                  {isVisited && (
                    <span className="absolute -right-1 -top-1 flex h-5 w-5 items-center justify-center rounded-full border-2 border-ink bg-mint text-ink">
                      <Check className="h-3 w-3" strokeWidth={3} />
                    </span>
                  )}
                  {isActive && (
                    <span className="absolute -top-2.5 rounded-full border border-ink bg-lemon px-1.5 py-0 text-[8px] font-black uppercase tracking-wide text-ink">
                      AKTIF
                    </span>
                  )}
                </div>
                <span
                  className={cn(
                    'mt-1.5 rounded-md px-1.5 py-0.5 text-center text-[10px] font-black leading-tight',
                    isActive ? 'bg-ink text-paper' : isVisited ? 'bg-lemon-soft/80 text-ink' : 'text-ink/75'
                  )}
                >
                  {meta?.short_label || pos.id}
                </span>
              </button>
            );
          })}
        </div>
      </div>

      {/* Legend */}
      <div className="flex flex-wrap items-center gap-3 text-[10px] font-bold text-ink/70">
        <span className="inline-flex items-center gap-1"><span className="h-3 w-3 rounded-full border-2 border-ink bg-mint" /> Zona Aktif</span>
        <span className="inline-flex items-center gap-1"><span className="h-3 w-3 rounded-full border-2 border-ink bg-lemon-soft" /> Sudah Dilewati</span>
        <span className="inline-flex items-center gap-1"><span className="h-3 w-3 rounded-full border-2 border-ink bg-lilac-soft" /> Cabang Owner / Eskalasi</span>
        <span className="inline-flex items-center gap-1"><span className="h-3 w-3 rounded-full border-2 border-ink bg-paper" /> Belum Dilewati</span>
        <span className="ml-auto italic">Klik bulatan zona untuk melihat aturan & skill aktif.</span>
      </div>

      {/* Selected Zone Inspector */}
      {selectedMeta && (
        <div className="rounded-[14px] border-2 border-ink bg-paper p-3.5 shadow-pop-sm">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="rounded border border-ink bg-lemon px-1.5 py-0.5 text-[9px] font-black uppercase">
                  Zona #{selectedMeta.order} · {selectedMeta.id}
                </span>
                {selectedMeta.id === currentZone && (
                  <span className="rounded border border-ink bg-mint px-1.5 py-0.5 text-[9px] font-black uppercase">
                    Posisi Saat Ini
                  </span>
                )}
              </div>
              <h4 className="mt-1 text-sm font-black">{selectedMeta.label}</h4>
              <p className="mt-0.5 text-xs font-semibold text-ink/75">{selectedMeta.description}</p>
            </div>
          </div>

          <div className="mt-2.5 grid grid-cols-1 gap-2.5 md:grid-cols-3">
            <div className="rounded-[10px] border border-ink/25 bg-paper-muted p-2.5 text-[11px]">
              <div className="text-[9px] font-black uppercase text-ink/55">Syarat Masuk</div>
              <div className="mt-0.5 font-semibold text-ink/85">{selectedMeta.entry_criteria}</div>
              <div className="mt-2 text-[9px] font-black uppercase text-ink/55">Syarat Lanjut</div>
              <div className="mt-0.5 font-semibold text-ink/85">{selectedMeta.exit_criteria}</div>
            </div>
            <div className="rounded-[10px] border border-ink/25 bg-paper-muted p-2.5 text-[11px] md:col-span-2">
              <div className="flex items-center gap-1 text-[9px] font-black uppercase text-ink/55">
                <ShieldCheck className="h-3 w-3 text-ink" /> Aturan Keras (Guardrails)
              </div>
              <ul className="mt-1 space-y-1 font-semibold text-ink/85">
                {(selectedMeta.guardrails || []).map((g, idx) => (
                  <li key={idx} className="flex items-start gap-1.5">
                    <span className="mt-1 h-1.5 w-1.5 shrink-0 rounded-full bg-ink" />
                    <span>{g}</span>
                  </li>
                ))}
              </ul>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
