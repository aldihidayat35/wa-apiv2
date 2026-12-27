import { Download } from 'lucide-react';
import { cn } from '../../lib/utils';

export interface FileAttachmentCardProps {
  filename: string;
  mediaType?: string;
  mimeType?: string;
  sizeBytes?: number;
  href?: string;
  onDownload?: () => void;
  downloading?: boolean;
  compact?: boolean;
  className?: string;
}

type FileKind = 'pdf' | 'word' | 'excel' | 'ppt' | 'archive' | 'video' | 'audio' | 'image' | 'file';

const FILE_THEME: Record<FileKind, { label: string; badge: string; fill: string; ribbon: string; text: string }> = {
  pdf: { label: 'PDF', badge: 'PDF', fill: '#FDE2E6', ribbon: '#FF6B7F', text: '#10100F' },
  word: { label: 'Word', badge: 'DOC', fill: '#E5DCFD', ribbon: '#7C5CFF', text: '#FFFFFF' },
  excel: { label: 'Excel', badge: 'XLS', fill: '#D7F9E8', ribbon: '#22C58B', text: '#10100F' },
  ppt: { label: 'PowerPoint', badge: 'PPT', fill: '#FFF9B8', ribbon: '#FFE047', text: '#10100F' },
  archive: { label: 'Arsip', badge: 'ZIP', fill: '#EFE0FD', ribbon: '#C490FA', text: '#10100F' },
  video: { label: 'Video', badge: 'VID', fill: '#EFE0FD', ribbon: '#B47CFA', text: '#10100F' },
  audio: { label: 'Audio', badge: 'AUD', fill: '#D7F9E8', ribbon: '#56EBC0', text: '#10100F' },
  image: { label: 'Gambar', badge: 'IMG', fill: '#FFF9B8', ribbon: '#FFF367', text: '#10100F' },
  file: { label: 'Dokumen', badge: 'FILE', fill: '#F7F1E3', ribbon: '#56EBC0', text: '#10100F' },
};

function detectFileKind(filename: string, mediaType?: string, mimeType?: string): { kind: FileKind; ext: string } {
  const cleanName = (filename || '').trim().toLowerCase();
  const dot = cleanName.lastIndexOf('.');
  const ext = dot >= 0 && dot < cleanName.length - 1 ? cleanName.slice(dot + 1).replace(/[^a-z0-9]/g, '') : '';
  const mt = (mediaType || '').toLowerCase();
  const mime = (mimeType || '').toLowerCase();

  if (ext === 'pdf' || mime.includes('pdf')) return { kind: 'pdf', ext: ext || 'pdf' };
  if (['doc', 'docx', 'odt', 'rtf'].includes(ext) || mime.includes('word') || mime.includes('officedocument.wordprocessingml')) {
    return { kind: 'word', ext: ext || 'docx' };
  }
  if (['xls', 'xlsx', 'csv', 'ods'].includes(ext) || mime.includes('excel') || mime.includes('spreadsheet')) {
    return { kind: 'excel', ext: ext || 'xlsx' };
  }
  if (['ppt', 'pptx', 'odp'].includes(ext) || mime.includes('powerpoint') || mime.includes('presentation')) {
    return { kind: 'ppt', ext: ext || 'pptx' };
  }
  if (['zip', 'rar', '7z', 'tar', 'gz'].includes(ext) || mime.includes('zip') || mime.includes('rar')) {
    return { kind: 'archive', ext: ext || 'zip' };
  }
  if (mt === 'video' || ['mp4', 'mov', 'webm', 'mkv', 'avi'].includes(ext) || mime.startsWith('video/')) {
    return { kind: 'video', ext: ext || 'mp4' };
  }
  if (mt === 'audio' || mt === 'ptt' || ['mp3', 'wav', 'ogg', 'm4a', 'opus'].includes(ext) || mime.startsWith('audio/')) {
    return { kind: 'audio', ext: ext || 'ogg' };
  }
  if (mt === 'image' || mt === 'sticker' || ['png', 'jpg', 'jpeg', 'webp', 'gif', 'svg'].includes(ext) || mime.startsWith('image/')) {
    return { kind: 'image', ext: ext || 'webp' };
  }
  return { kind: 'file', ext };
}

function formatBytes(bytes?: number): string {
  if (!bytes || bytes <= 0) return '';
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(bytes >= 10 * 1024 ? 0 : 1)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

function FileTypeEmblem({ kind, compact }: { kind: FileKind; compact?: boolean }) {
  const t = FILE_THEME[kind];
  const size = compact ? 34 : 40;
  return (
    <span className="inline-flex shrink-0 items-center justify-center" aria-hidden="true">
      <svg viewBox="0 0 40 44" width={size} height={Math.round((size * 44) / 40)} className="block">
        {/* Document body */}
        <path
          d="M6 3 H27 L35 11 V39 A2 2 0 0 1 33 41 H6 A2 2 0 0 1 4 39 V5 A2 2 0 0 1 6 3 Z"
          fill={t.fill}
          stroke="#10100F"
          strokeWidth="2.8"
          strokeLinejoin="round"
        />
        {/* Folded corner */}
        <path
          d="M27 3 V11 H35 Z"
          fill="#FFFFFF"
          stroke="#10100F"
          strokeWidth="2.4"
          strokeLinejoin="round"
        />
        {/* Inner glyph */}
        {kind === 'video' ? (
          <polygon points="15,15 26,21 15,27" fill={t.ribbon} stroke="#10100F" strokeWidth="2.2" strokeLinejoin="round" />
        ) : kind === 'audio' ? (
          <g stroke="#10100F" strokeWidth="2.6" strokeLinecap="round">
            <line x1="12" y1="21" x2="12" y2="25" />
            <line x1="17" y1="16" x2="17" y2="28" />
            <line x1="22" y1="19" x2="22" y2="26" />
            <line x1="27" y1="14" x2="27" y2="28" />
          </g>
        ) : kind === 'image' ? (
          <g>
            <circle cx="15" cy="17" r="2.5" fill="#10100F" />
            <path d="M11 26 L17 20 L22 24 L25 21 L29 26 Z" fill={t.ribbon} stroke="#10100F" strokeWidth="1.8" strokeLinejoin="round" />
          </g>
        ) : (
          <g stroke="#10100F" strokeWidth="2" strokeLinecap="round" opacity="0.45">
            <line x1="10" y1="15" x2="23" y2="15" />
            <line x1="10" y1="20" x2="27" y2="20" />
          </g>
        )}
        {/* Bottom badge ribbon */}
        <rect
          x="2"
          y="27"
          width="35"
          height="13"
          rx="4"
          fill={t.ribbon}
          stroke="#10100F"
          strokeWidth="2.4"
        />
        <text
          x="19.5"
          y="36.6"
          textAnchor="middle"
          fontSize="9.2"
          fontWeight="900"
          fill={t.text}
          fontFamily="Nunito Sans, system-ui, sans-serif"
          letterSpacing="0.4"
        >
          {t.badge}
        </text>
      </svg>
    </span>
  );
}

export function FileAttachmentCard({
  filename,
  mediaType,
  mimeType,
  sizeBytes,
  href,
  onDownload,
  downloading = false,
  compact = false,
  className,
}: FileAttachmentCardProps) {
  const { kind, ext } = detectFileKind(filename, mediaType, mimeType);
  const theme = FILE_THEME[kind];
  const displayName = (filename || '').trim() || `Lampiran ${theme.label}`;
  const sizeText = formatBytes(sizeBytes);
  const subParts = [ext ? ext.toUpperCase() : theme.label, sizeText].filter(Boolean);
  const subtitle = subParts.join(' · ');

  const downloadBtnClass = cn(
    'pop-btn pop-focus inline-flex shrink-0 items-center justify-center bg-paper text-ink hover:bg-lemon disabled:opacity-50',
    compact ? 'h-8 w-8 rounded-[9px]' : 'h-9 w-9 rounded-[10px]'
  );

  return (
    <div
      className={cn(
        'flex w-full min-w-0 items-center gap-2.5 rounded-[12px] border-2 border-ink bg-paper shadow-pop-sm',
        compact ? 'px-2.5 py-2' : 'px-3 py-2.5',
        className
      )}
    >
      <FileTypeEmblem kind={kind} compact={compact} />
      <div className="min-w-0 flex-1">
        <div
          className={cn('truncate font-black leading-tight text-ink', compact ? 'text-[11px]' : 'text-xs')}
          title={displayName}
        >
          {displayName}
        </div>
        <div className={cn('mt-0.5 truncate font-bold text-ink/65', compact ? 'text-[10px]' : 'text-[11px]')}>
          {subtitle}
        </div>
      </div>
      {href ? (
        <a
          href={href}
          download
          aria-label={`Unduh ${displayName}`}
          title={`Unduh ${displayName}`}
          className={downloadBtnClass}
        >
          <Download className="h-4 w-4" strokeWidth={2.5} />
        </a>
      ) : onDownload ? (
        <button
          type="button"
          disabled={downloading}
          onClick={onDownload}
          aria-label={`Unduh ${displayName}`}
          title={`Unduh ${displayName}`}
          className={downloadBtnClass}
        >
          <Download className={cn('h-4 w-4', downloading && 'animate-bounce')} strokeWidth={2.5} />
        </button>
      ) : null}
    </div>
  );
}
