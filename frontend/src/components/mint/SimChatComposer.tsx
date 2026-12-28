import React, { useEffect, useRef, useState } from 'react';
import { FileText, Image as ImageIcon, Paperclip, RefreshCw, Send, X } from 'lucide-react';
import { cn } from '../../lib/utils';

export interface SimDraftFile {
  id: string;
  file: File;
  isImage: boolean;
  previewUrl?: string;
}

interface SimChatComposerProps {
  value: string;
  onChange: (value: string) => void;
  files: SimDraftFile[];
  onFilesChange: (files: SimDraftFile[]) => void;
  onSubmit: () => void;
  sending?: boolean;
  placeholder?: string;
  maxFiles?: number;
  disabled?: boolean;
}

function formatBytes(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(0)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}

export function SimChatComposer({
  value,
  onChange,
  files,
  onFilesChange,
  onSubmit,
  sending = false,
  placeholder = 'Tulis pesan atau daftar list (Enter = baris baru, Ctrl+Enter = kirim)…',
  maxFiles = 10,
  disabled = false,
}: SimChatComposerProps) {
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [dragOver, setDragOver] = useState(false);

  // Auto-expand textarea height cleanly between 2 and ~8 lines.
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    const next = Math.min(Math.max(el.scrollHeight, 56), 210);
    el.style.height = `${next}px`;
  }, [value]);

  const appendFiles = (incoming: FileList | File[]) => {
    const list = Array.from(incoming);
    if (list.length === 0) return;
    const room = Math.max(0, maxFiles - files.length);
    const added: SimDraftFile[] = list.slice(0, room).map((file, idx) => {
      const isImage = file.type.startsWith('image/') || /\.(png|jpe?g|webp|gif)$/i.test(file.name);
      return {
        id: `${Date.now()}-${idx}-${Math.random().toString(36).slice(2, 7)}`,
        file,
        isImage,
        previewUrl: isImage ? URL.createObjectURL(file) : undefined,
      };
    });
    if (added.length > 0) {
      onFilesChange([...files, ...added]);
    }
  };

  const removeFile = (id: string) => {
    const target = files.find((f) => f.id === id);
    if (target?.previewUrl) URL.revokeObjectURL(target.previewUrl);
    onFilesChange(files.filter((f) => f.id !== id));
  };

  const handlePaste = (e: React.ClipboardEvent<HTMLTextAreaElement>) => {
    const items = e.clipboardData?.items;
    if (!items) return;
    const pastedImages: File[] = [];
    for (const item of Array.from(items)) {
      if (item.kind === 'file' && item.type.startsWith('image/')) {
        const f = item.getAsFile();
        if (f) {
          const ext = f.type.split('/')[1] || 'png';
          pastedImages.push(new File([f], `paste-${Date.now()}.${ext}`, { type: f.type }));
        }
      }
    }
    if (pastedImages.length > 0) {
      appendFiles(pastedImages);
    }
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
      e.preventDefault();
      if (!sending && !disabled && (value.trim() || files.length > 0)) {
        onSubmit();
      }
    }
  };

  const imageCount = files.filter((f) => f.isImage).length;

  return (
    <div
      onDragOver={(e) => {
        e.preventDefault();
        setDragOver(true);
      }}
      onDragLeave={() => setDragOver(false)}
      onDrop={(e) => {
        e.preventDefault();
        setDragOver(false);
        if (e.dataTransfer?.files?.length) {
          appendFiles(e.dataTransfer.files);
        }
      }}
      className={cn(
        'rounded-[14px] border-2 border-ink bg-paper p-2.5 transition-colors',
        dragOver && 'bg-mint-soft ring-2 ring-mint'
      )}
    >
      {/* Queued Attachment Chips */}
      {files.length > 0 && (
        <div className="mb-2 space-y-1.5">
          <div className="flex flex-wrap gap-1.5">
            {files.map((item) => (
              <div
                key={item.id}
                className="flex items-center gap-1.5 rounded-[10px] border-2 border-ink bg-paper-muted px-2 py-1 text-[10px] font-bold"
              >
                {item.isImage && item.previewUrl ? (
                  <img src={item.previewUrl} alt={item.file.name} className="h-7 w-7 rounded border border-ink object-cover" />
                ) : item.isImage ? (
                  <ImageIcon className="h-4 w-4 text-ink/70" />
                ) : (
                  <FileText className="h-4 w-4 text-ink/70" />
                )}
                <div className="max-w-[140px]">
                  <div className="truncate">{item.file.name}</div>
                  <div className="text-[9px] font-semibold text-ink/55">{formatBytes(item.file.size)}</div>
                </div>
                <button
                  type="button"
                  onClick={() => removeFile(item.id)}
                  className="ml-0.5 rounded-full border border-ink/40 p-0.5 hover:bg-danger-bg hover:text-danger"
                  title="Hapus lampiran"
                >
                  <X className="h-2.5 w-2.5" />
                </button>
              </div>
            ))}
          </div>
          {imageCount > 5 && (
            <div className="inline-flex items-center gap-1.5 rounded-lg border border-ink bg-lemon px-2.5 py-1 text-[10px] font-black text-ink">
              ⚡ Smart Image Gate: {imageCount} gambar (&gt;5) → AI Vision dilewati otomatis (0 token) kecuali bukti pembayaran.
            </div>
          )}
        </div>
      )}

      {/* Textarea + Controls */}
      <textarea
        ref={textareaRef}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onPaste={handlePaste}
        onKeyDown={handleKeyDown}
        disabled={disabled || sending}
        rows={2}
        placeholder={placeholder}
        className="pop-focus w-full resize-none rounded-[10px] border-2 border-ink/25 bg-paper px-3 py-2 text-xs font-semibold leading-relaxed text-ink focus:border-ink"
      />

      <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <input
            ref={fileInputRef}
            type="file"
            multiple
            accept=".docx,.pdf,.txt,.md,.csv,.json,.png,.jpg,.jpeg,.webp,.gif"
            className="hidden"
            onChange={(e) => {
              if (e.target.files) appendFiles(e.target.files);
              e.target.value = '';
            }}
          />
          <button
            type="button"
            disabled={disabled || sending || files.length >= maxFiles}
            onClick={() => fileInputRef.current?.click()}
            className="pop-btn inline-flex items-center gap-1 bg-lemon-soft px-2.5 py-1 text-[11px] disabled:opacity-50"
          >
            <Paperclip className="h-3.5 w-3.5" /> Lampirkan File/Gambar
          </button>
          <span className="text-[10px] font-bold text-ink/55">
            {dragOver ? 'Lepaskan file di sini!' : 'Enter = baris baru · Ctrl+Enter = kirim · Bisa Ctrl+V gambar'}
          </span>
        </div>

        <button
          type="button"
          disabled={sending || disabled || (!value.trim() && files.length === 0)}
          onClick={onSubmit}
          className="pop-btn inline-flex h-8 items-center gap-1.5 bg-mint px-4 text-xs disabled:opacity-50"
        >
          {sending ? <RefreshCw className="h-3.5 w-3.5 animate-spin" /> : <Send className="h-3.5 w-3.5" />}
          Kirim
        </button>
      </div>
    </div>
  );
}
