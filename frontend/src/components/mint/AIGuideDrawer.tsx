import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import {
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  Compass,
  Loader2,
  RotateCcw,
  Search,
  Send,
  Sparkles,
  X,
} from 'lucide-react';
import { useBrand } from '../../context/BrandContext';
import { useAuth } from '../../context/AuthContext';
import { apiFetch } from '../../lib/api';
import { cn } from '../../lib/utils';

interface RouteSuggestion {
  path: string;
  label: string;
}

interface GuideTopic {
  id: string;
  category: string;
  title: string;
  route?: string;
  summary: string;
  steps?: string[];
  tips?: string[];
  keywords?: string[];
}

interface GuideLiveState {
  app_name: string;
  role: string;
  current_path: string;
  current_page_title: string;
  active_brand_name?: string;
  gateway_connected?: boolean;
  ai_global_enabled?: boolean;
  ai_mode?: string;
  ai_model?: string;
  qris_enabled?: boolean;
  owner_wa_configured?: boolean;
  dnd_active_or_scheduled?: boolean;
  active_brands_count?: number;
  active_services_count?: number;
  inactive_services_count?: number;
  active_devices_count?: number;
}

interface GuideMetaResponse {
  current_path: string;
  current_page_title: string;
  quick_questions: string[];
  topics: GuideTopic[];
  live_state: GuideLiveState;
}

interface GuideMessage {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  source?: 'ai_live' | 'manual_fallback';
  suggested_routes?: RouteSuggestion[];
  follow_up_questions?: string[];
  tokens_in?: number;
  tokens_out?: number;
  cost_idr?: number;
  created_at: string;
}

function storageKeyForUser(userId?: string) {
  return `catchat_ai_guide_history_v2_${userId || 'anon'}`;
}

function loadStoredMessages(userId?: string): GuideMessage[] {
  try {
    const raw = localStorage.getItem(storageKeyForUser(userId));
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    return Array.isArray(parsed) ? parsed.slice(-80) : [];
  } catch {
    return [];
  }
}

function renderInlineTokens(line: string, onNavigate: (path: string) => void) {
  const tokenRe = /(\[[^\]]+\]\(\/[^)\s]+\)|\*\*[^*]+\*\*|`[^`]+`)/g;
  const parts = line.split(tokenRe);
  return parts.map((part, pIdx) => {
    if (!part) return null;
    const linkMatch = /^\[([^\]]+)\]\((\/[^)\s]+)\)$/.exec(part);
    if (linkMatch) {
      const [, label, path] = linkMatch;
      return (
        <button
          key={pIdx}
          type="button"
          onClick={() => onNavigate(path)}
          className="mx-0.5 inline-flex items-center gap-0.5 rounded-[7px] border-[1.5px] border-ink bg-mint px-1.5 py-0.5 align-baseline text-[11px] font-black leading-tight text-ink transition-colors hover:bg-lemon"
        >
          <span>{label}</span>
          <ArrowUpRight className="h-3 w-3 shrink-0" strokeWidth={2.7} />
        </button>
      );
    }
    if (part.startsWith('**') && part.endsWith('**')) {
      return (
        <strong key={pIdx} className="font-black text-ink">
          {part.slice(2, -2)}
        </strong>
      );
    }
    if (part.startsWith('`') && part.endsWith('`')) {
      return (
        <code key={pIdx} className="rounded bg-paper-muted px-1 py-0.5 font-mono text-[11px] font-bold text-ink">
          {part.slice(1, -1)}
        </code>
      );
    }
    return <React.Fragment key={pIdx}>{part}</React.Fragment>;
  });
}

function renderFormattedText(text: string, onNavigate: (path: string) => void) {
  const blocks = text.split(/\n{2,}/);
  return (
    <div className="space-y-2">
      {blocks.map((block, bIdx) => {
        const lines = block.split('\n');
        return (
          <div key={bIdx} className="space-y-1">
            {lines.map((line, lIdx) => (
              <p key={lIdx} className="whitespace-pre-wrap break-words text-[13px] font-semibold leading-relaxed">
                {renderInlineTokens(line, onNavigate)}
              </p>
            ))}
          </div>
        );
      })}
    </div>
  );
}

export function AIGuideDrawer({
  open,
  onClose,
}: {
  open: boolean;
  onClose: () => void;
}) {
  const location = useLocation();
  const navigate = useNavigate();
  const { activeBrandId } = useBrand();
  const { appName, user } = useAuth();

  const [tab, setTab] = useState<'ask' | 'map'>('ask');
  const [meta, setMeta] = useState<GuideMetaResponse | null>(null);
  const [loadingMeta, setLoadingMeta] = useState(false);
  const [messages, setMessages] = useState<GuideMessage[]>(() => loadStoredMessages(user?.id));
  const [loadingHistory, setLoadingHistory] = useState(false);
  const [input, setInput] = useState('');
  const [sending, setSending] = useState(false);
  const [search, setSearch] = useState('');
  const [expandedTopic, setExpandedTopic] = useState<string | null>(null);

  const endRef = useRef<HTMLDivElement | null>(null);
  const inputRef = useRef<HTMLTextAreaElement | null>(null);

  // Sync localStorage cache keyed by user ID so history stays instantly visible on reopen.
  useEffect(() => {
    try {
      localStorage.setItem(storageKeyForUser(user?.id), JSON.stringify(messages.slice(-80)));
    } catch {
      // ignore storage quota errors
    }
  }, [messages, user?.id]);

  // Reload user cache when switching account.
  useEffect(() => {
    setMessages(loadStoredMessages(user?.id));
  }, [user?.id]);

  // Sync authoritative persistent chat history from DB whenever drawer opens.
  useEffect(() => {
    if (!open || !user) return;
    let active = true;
    setLoadingHistory(true);
    apiFetch<{ items: GuideMessage[] }>('/api/v1/ai/guide/messages')
      .then((res) => {
        if (!active || !Array.isArray(res.items)) return;
        setMessages(res.items);
      })
      .catch(() => {})
      .finally(() => {
        if (active) setLoadingHistory(false);
      });
    return () => {
      active = false;
    };
  }, [open, user]);

  const fetchMeta = useCallback(() => {
    if (!open || !user) return;
    setLoadingMeta(true);
    const params = new URLSearchParams();
    params.set('path', location.pathname);
    if (activeBrandId && activeBrandId !== 'all') {
      params.set('brand_id', activeBrandId);
    }
    apiFetch<GuideMetaResponse>(`/api/v1/ai/guide/meta?${params.toString()}`)
      .then((res) => setMeta(res))
      .catch(() => {})
      .finally(() => setLoadingMeta(false));
  }, [open, user, location.pathname, activeBrandId]);

  useEffect(() => {
    fetchMeta();
  }, [fetchMeta]);

  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKey);
    const t = window.setTimeout(() => {
      if (tab === 'ask') inputRef.current?.focus();
    }, 120);
    return () => {
      window.removeEventListener('keydown', onKey);
      window.clearTimeout(t);
    };
  }, [open, onClose, tab]);

  useEffect(() => {
    if (open && tab === 'ask') {
      endRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
    }
  }, [messages, sending, open, tab]);

  const handleAsk = async (rawQuestion?: string) => {
    const q = (rawQuestion ?? input).trim();
    if (!q || sending) return;
    setTab('ask');
    setInput('');
    const userMsg: GuideMessage = {
      id: `u-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
      role: 'user',
      content: q,
      created_at: new Date().toISOString(),
    };
    const nextHistory = [...messages, userMsg].slice(-8).map((m) => ({
      role: m.role,
      content: m.content,
    }));
    setMessages((prev) => [...prev, userMsg]);
    setSending(true);
    try {
      const res = await apiFetch<{
        answer: string;
        source?: 'ai_live' | 'manual_fallback';
        suggested_routes?: RouteSuggestion[];
        follow_up_questions?: string[];
        tokens_in?: number;
        tokens_out?: number;
        cost_idr?: number;
      }>('/api/v1/ai/guide/ask', {
        method: 'POST',
        body: JSON.stringify({
          question: q,
          current_path: location.pathname,
          brand_id: activeBrandId || '',
          history: nextHistory.slice(0, -1),
        }),
      });
      setMessages((prev) => [
        ...prev,
        {
          id: `a-${Date.now()}-${Math.random().toString(36).slice(2, 6)}`,
          role: 'assistant',
          content: res.answer,
          source: res.source,
          suggested_routes: res.suggested_routes || [],
          follow_up_questions: res.follow_up_questions || [],
          tokens_in: res.tokens_in,
          tokens_out: res.tokens_out,
          cost_idr: res.cost_idr,
          created_at: new Date().toISOString(),
        },
      ]);
    } catch (err) {
      setMessages((prev) => [
        ...prev,
        {
          id: `e-${Date.now()}`,
          role: 'assistant',
          content: err instanceof Error ? `Maaf, gagal menghubungi AI Guide: ${err.message}` : 'Maaf, gagal menghubungi AI Guide.',
          source: 'manual_fallback',
          created_at: new Date().toISOString(),
        },
      ]);
    } finally {
      setSending(false);
    }
  };

  const handleGoRoute = (path: string) => {
    navigate(path);
    onClose();
  };

  const handleResetChat = async () => {
    setMessages([]);
    try {
      localStorage.removeItem(storageKeyForUser(user?.id));
    } catch {
      // ignore
    }
    try {
      await apiFetch('/api/v1/ai/guide/messages', { method: 'DELETE' });
    } catch {
      // ignore transient errors; local state already cleared
    }
  };

  const filteredTopics = useMemo(() => {
    const all = meta?.topics || [];
    const q = search.trim().toLowerCase();
    if (!q) return all;
    return all.filter((t) => {
      const hay = [
        t.title,
        t.category,
        t.route || '',
        t.summary,
        ...(t.steps || []),
        ...(t.tips || []),
        ...(t.keywords || []),
      ]
        .join(' ')
        .toLowerCase();
      return hay.includes(q);
    });
  }, [meta?.topics, search]);

  if (!open) return null;

  const live = meta?.live_state;
  const pageTitle = meta?.current_page_title || location.pathname;
  const quickQuestions = meta?.quick_questions || [];

  return (
    <div
      className="fixed inset-0 z-50 flex justify-end bg-ink/45 backdrop-blur-[1px]"
      role="dialog"
      aria-modal="true"
      aria-label="AI Guide & Bantuan"
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <aside className="flex h-full w-full max-w-[460px] flex-col overflow-hidden border-l-2 border-ink bg-paper shadow-pop-lg sm:rounded-l-[24px]">
        {/* Header */}
        <div className="shrink-0 border-b-2 border-ink bg-mint px-4 pb-3 pt-[calc(0.85rem+env(safe-area-inset-top))]">
          <div className="flex items-start justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2.5">
              <span className="flex h-10 w-10 shrink-0 items-center justify-center rounded-[12px] border-2 border-ink bg-lemon shadow-pop-sm">
                <Sparkles className="h-5 w-5 text-ink" strokeWidth={2.5} />
              </span>
              <div className="min-w-0">
                <h2 className="truncate text-base font-black leading-tight text-ink">
                  AI Guide · {appName}
                </h2>
                <p className="truncate text-[11px] font-bold text-ink/75">
                  Halaman aktif: {pageTitle}
                </p>
              </div>
            </div>
            <div className="flex shrink-0 items-center gap-1.5">
              {tab === 'ask' && messages.length > 0 && (
                <button
                  type="button"
                  onClick={handleResetChat}
                  title="Bersihkan percakapan AI Guide"
                  aria-label="Bersihkan percakapan AI Guide"
                  className="pop-btn pop-focus flex h-9 items-center gap-1 bg-paper px-2.5 text-[11px] font-black text-ink"
                >
                  <RotateCcw className="h-3.5 w-3.5" strokeWidth={2.5} />
                  Reset
                </button>
              )}
              <button
                type="button"
                onClick={onClose}
                aria-label="Tutup AI Guide"
                className="pop-btn pop-focus flex h-9 w-9 items-center justify-center bg-paper"
              >
                <X className="h-4 w-4" strokeWidth={2.6} />
              </button>
            </div>
          </div>

          {/* Live diagnostic chips for Owner */}
          {user?.role === 'owner' && live && (
            <div className="no-scrollbar mt-2.5 flex items-center gap-1.5 overflow-x-auto pb-0.5">
              <span
                className={cn(
                  'shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                  live.gateway_connected ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                )}
              >
                WA: {live.gateway_connected ? 'Aktif' : 'Putus'}
              </span>
              <span
                className={cn(
                  'shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                  live.ai_global_enabled ? 'bg-paper text-ink' : 'bg-danger-bg text-danger'
                )}
              >
                AI: {live.ai_global_enabled ? (live.ai_mode || 'on') : 'OFF'}
              </span>
              <span
                className={cn(
                  'shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                  live.qris_enabled ? 'bg-paper text-ink' : 'bg-lemon text-ink'
                )}
              >
                QRIS: {live.qris_enabled ? 'Siap' : 'Belum'}
              </span>
              <span
                className={cn(
                  'shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                  live.owner_wa_configured ? 'bg-paper text-ink' : 'bg-lemon text-ink'
                )}
              >
                WA Owner: {live.owner_wa_configured ? 'OK' : 'Kosong'}
              </span>
              {live.dnd_active_or_scheduled && (
                <span className="shrink-0 rounded-full border border-ink bg-lilac px-2 py-0.5 text-[10px] font-black text-ink">
                  DND Aktif
                </span>
              )}
            </div>
          )}

          {/* Tabs */}
          <div className="mt-3 grid grid-cols-2 gap-1.5 rounded-[12px] border-2 border-ink bg-paper p-1">
            <button
              type="button"
              onClick={() => setTab('ask')}
              className={cn(
                'flex items-center justify-center gap-1.5 rounded-[8px] px-2 py-1.5 text-xs font-black transition-colors',
                tab === 'ask' ? 'border border-ink bg-lemon text-ink shadow-pop-sm' : 'text-ink/70 hover:bg-paper-muted'
              )}
            >
              <Sparkles className="h-3.5 w-3.5" strokeWidth={2.5} />
              Tanya AI Guide
            </button>
            <button
              type="button"
              onClick={() => setTab('map')}
              className={cn(
                'flex items-center justify-center gap-1.5 rounded-[8px] px-2 py-1.5 text-xs font-black transition-colors',
                tab === 'map' ? 'border border-ink bg-lemon text-ink shadow-pop-sm' : 'text-ink/70 hover:bg-paper-muted'
              )}
            >
              <Compass className="h-3.5 w-3.5" strokeWidth={2.5} />
              Peta Fitur ({meta?.topics?.length || 0})
            </button>
          </div>
        </div>

        {/* Body */}
        {tab === 'ask' ? (
          <>
            <div className="no-scrollbar flex-1 space-y-3 overflow-y-auto px-4 py-4">
              {loadingHistory && messages.length === 0 && (
                <div className="flex items-center gap-2 py-2 text-xs font-bold text-ink/60">
                  <Loader2 className="h-4 w-4 animate-spin" />
                  Memuat riwayat chat tersimpan…
                </div>
              )}
              {messages.length === 0 && !loadingHistory ? (
                <div className="space-y-3">
                  <div className="rounded-[16px] border-2 border-ink bg-mint-soft/55 p-3.5 shadow-pop-sm">
                    <div className="text-sm font-black text-ink">
                      Bingung pakai fitur di {appName}? Tanya aja di sini!
                    </div>
                    <p className="mt-1 text-xs font-semibold leading-relaxed text-ink/80">
                      AI Guide akan menjelaskan <strong>langkah demi langkah</strong>, menyertakan <strong>link halaman langsung</strong> di setiap langkah, dan menjelaskan <strong>efeknya di aplikasi</strong>. Riwayat chat Anda selalu tersimpan otomatis.
                    </p>
                  </div>

                  <div>
                    <div className="mb-1.5 text-[11px] font-black uppercase tracking-wide text-ink/60">
                      Pertanyaan cepat untuk {pageTitle}
                    </div>
                    {loadingMeta && quickQuestions.length === 0 ? (
                      <div className="flex items-center gap-2 py-3 text-xs font-bold text-ink/60">
                        <Loader2 className="h-4 w-4 animate-spin" />
                        Memuat panduan…
                      </div>
                    ) : (
                      <div className="space-y-2">
                        {quickQuestions.map((qq) => (
                          <button
                            key={qq}
                            type="button"
                            onClick={() => void handleAsk(qq)}
                            className="pop-focus flex w-full items-center justify-between gap-2 rounded-[12px] border-2 border-ink bg-paper px-3 py-2.5 text-left text-xs font-extrabold text-ink shadow-pop-sm transition-transform hover:-translate-y-0.5 hover:bg-lemon/40"
                          >
                            <span>{qq}</span>
                            <ArrowRight className="h-3.5 w-3.5 shrink-0" strokeWidth={2.5} />
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                </div>
              ) : (
                messages.map((m) => (
                  <div
                    key={m.id}
                    className={cn('flex flex-col', m.role === 'user' ? 'items-end' : 'items-start')}
                  >
                    <div
                      className={cn(
                        'max-w-[92%] rounded-[16px] border-2 border-ink px-3.5 py-2.5 shadow-pop-sm',
                        m.role === 'user' ? 'bg-lemon text-ink' : 'bg-paper text-ink'
                      )}
                    >
                      {m.role === 'assistant' && (
                        <div className="mb-1.5 flex items-center justify-between gap-2">
                          <span
                            className={cn(
                              'rounded-full border border-ink px-2 py-0.5 text-[9px] font-black uppercase tracking-wide',
                              m.source === 'ai_live' ? 'bg-mint text-ink' : 'bg-paper-muted text-ink/75'
                            )}
                          >
                            {m.source === 'ai_live' ? 'AI Live' : 'Panduan Instan'}
                          </span>
                          {m.source === 'ai_live' && typeof m.cost_idr === 'number' && (
                            <span className="text-[10px] font-bold text-ink/55">
                              {m.tokens_in || 0}→{m.tokens_out || 0} tok · Rp{m.cost_idr}
                            </span>
                          )}
                        </div>
                      )}
                      {renderFormattedText(m.content, handleGoRoute)}

                      {m.role === 'assistant' && m.suggested_routes && m.suggested_routes.length > 0 && (
                        <div className="mt-2.5 flex flex-wrap gap-1.5 border-t border-warm-line pt-2">
                          {m.suggested_routes.map((rt) => (
                            <button
                              key={`${m.id}-${rt.path}`}
                              type="button"
                              onClick={() => handleGoRoute(rt.path)}
                              className="inline-flex items-center gap-1 rounded-[9px] border-[1.5px] border-ink bg-mint px-2.5 py-1 text-[11px] font-black text-ink transition-transform hover:-translate-y-0.5"
                            >
                              Buka {rt.label}
                              <ArrowRight className="h-3 w-3" strokeWidth={2.6} />
                            </button>
                          ))}
                        </div>
                      )}

                      {m.role === 'assistant' && m.follow_up_questions && m.follow_up_questions.length > 0 && (
                        <div className="mt-2 flex flex-wrap gap-1.5">
                          {m.follow_up_questions.map((fq) => (
                            <button
                              key={`${m.id}-${fq}`}
                              type="button"
                              disabled={sending}
                              onClick={() => void handleAsk(fq)}
                              className="rounded-full border border-ink/50 bg-paper-muted px-2.5 py-1 text-left text-[10px] font-extrabold text-ink hover:border-ink hover:bg-lemon/50 disabled:opacity-50"
                            >
                              {fq}
                            </button>
                          ))}
                        </div>
                      )}
                    </div>
                  </div>
                ))
              )}

              {sending && (
                <div className="flex items-start">
                  <div className="flex items-center gap-2 rounded-[14px] border-2 border-ink bg-paper px-3.5 py-2.5 text-xs font-extrabold text-ink/75 shadow-pop-sm">
                    <Loader2 className="h-4 w-4 animate-spin text-ink" />
                    AI Guide sedang menyiapkan jawaban…
                  </div>
                </div>
              )}
              <div ref={endRef} />
            </div>

            {/* Composer */}
            <div className="shrink-0 border-t-2 border-ink bg-paper-muted p-3 pb-[calc(0.75rem+env(safe-area-inset-bottom))]">
              <div className="flex items-end gap-2">
                <textarea
                  ref={inputRef}
                  rows={2}
                  value={input}
                  onChange={(e) => setInput(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey) {
                      e.preventDefault();
                      void handleAsk();
                    }
                  }}
                  placeholder="Tanya cara pakai fitur, tombol, atau kendala…"
                  className="pop-focus max-h-28 min-h-[44px] flex-1 resize-none rounded-[12px] border-2 border-ink bg-paper px-3 py-2 text-[13px] font-semibold text-ink placeholder:text-ink/45"
                />
                <button
                  type="button"
                  disabled={sending || !input.trim()}
                  onClick={() => void handleAsk()}
                  aria-label="Kirim pertanyaan ke AI Guide"
                  className="pop-btn pop-focus flex h-11 w-11 shrink-0 items-center justify-center bg-mint text-ink disabled:opacity-50"
                >
                  {sending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" strokeWidth={2.5} />}
                </button>
              </div>
              <div className="mt-1.5 flex items-center justify-between text-[10px] font-bold text-ink/55">
                <span>Enter kirim · Shift+Enter baris baru</span>
                <span>Pintasan: Shift + ?</span>
              </div>
            </div>
          </>
        ) : (
          <div className="flex min-h-0 flex-1 flex-col">
            <div className="shrink-0 border-b-2 border-warm-line bg-paper p-3">
              <div className="relative">
                <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" strokeWidth={2.5} />
                <input
                  type="text"
                  value={search}
                  onChange={(e) => setSearch(e.target.value)}
                  placeholder="Cari fitur, #pay, ACC, DND, Reset Memori…"
                  className="pop-focus h-10 w-full rounded-[12px] border-2 border-ink bg-paper-muted pl-9 pr-3 text-xs font-bold text-ink placeholder:text-ink/45"
                />
              </div>
            </div>
            <div className="no-scrollbar flex-1 space-y-2.5 overflow-y-auto p-3 pb-[calc(1rem+env(safe-area-inset-bottom))]">
              {filteredTopics.length === 0 ? (
                <div className="rounded-[14px] border-2 border-dashed border-ink/30 p-6 text-center text-xs font-bold text-ink/60">
                  Tidak ada fitur yang cocok dengan "{search}".
                </div>
              ) : (
                filteredTopics.map((t) => {
                  const isOpen = expandedTopic === t.id;
                  return (
                    <div
                      key={t.id}
                      className="rounded-[14px] border-2 border-ink bg-paper p-3 shadow-pop-sm"
                    >
                      <div className="flex items-start justify-between gap-2">
                        <button
                          type="button"
                          onClick={() => setExpandedTopic(isOpen ? null : t.id)}
                          className="min-w-0 flex-1 text-left"
                        >
                          <div className="flex items-center gap-1.5">
                            <span className="rounded-full border border-ink bg-lilac/45 px-2 py-0.5 text-[9px] font-black uppercase text-ink">
                              {t.category}
                            </span>
                            {t.route && (
                              <span className="truncate text-[10px] font-bold text-ink/50">{t.route}</span>
                            )}
                          </div>
                          <div className="mt-1 flex items-center gap-1.5 text-[13px] font-black text-ink">
                            <BookOpen className="h-3.5 w-3.5 shrink-0 text-ink/70" strokeWidth={2.4} />
                            <span className="truncate">{t.title}</span>
                          </div>
                        </button>
                        {t.route && (
                          <button
                            type="button"
                            onClick={() => handleGoRoute(t.route!)}
                            className="pop-btn shrink-0 bg-mint px-2.5 py-1 text-[11px] font-black text-ink"
                          >
                            Buka →
                          </button>
                        )}
                      </div>
                      <p className="mt-1.5 text-xs font-semibold leading-relaxed text-ink/80">
                        {t.summary}
                      </p>
                      {(isOpen || search.trim() !== '') && (t.steps?.length || t.tips?.length) ? (
                        <div className="mt-2 space-y-1.5 border-t border-warm-line pt-2 text-xs font-semibold text-ink/85">
                          {t.steps && t.steps.length > 0 && (
                            <ol className="list-decimal space-y-1 pl-4">
                              {t.steps.map((s, idx) => (
                                <li key={idx}>{renderInlineTokens(s, handleGoRoute)}</li>
                              ))}
                            </ol>
                          )}
                          {t.tips && t.tips.length > 0 && (
                            <ul className="list-disc space-y-0.5 pl-4 text-[11px] text-ink/70">
                              {t.tips.map((tp, idx) => (
                                <li key={idx}>{renderInlineTokens(tp, handleGoRoute)}</li>
                              ))}
                            </ul>
                          )}
                        </div>
                      ) : (t.steps?.length || t.tips?.length) ? (
                        <button
                          type="button"
                          onClick={() => setExpandedTopic(t.id)}
                          className="mt-1.5 text-[11px] font-black text-ink/70 underline hover:text-ink"
                        >
                          Lihat langkah &amp; tips
                        </button>
                      ) : null}
                    </div>
                  );
                })
              )}
            </div>
          </div>
        )}
      </aside>
    </div>
  );
}
