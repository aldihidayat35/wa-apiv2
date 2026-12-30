import { Fragment, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import {
  AlertTriangle,
  Archive,
  ArchiveRestore,
  ArrowDown,
  ArrowLeft,
  Bot,
  Brain,
  Check,
  CheckCheck,
  ChevronDown,
  CircleAlert,
  Clock,
  Copy,
  Download,
  Edit3,
  GraduationCap,
  Hand,
  Lock,
  MoreVertical,
  Paperclip,
  Pin,
  PinOff,
  Plus,
  QrCode,
  Reply,
  RotateCcw,
  Search,
  Send,
  ShieldCheck,
  SmilePlus,
  Sparkles,
  Trash2,
  Volume2,
  VolumeX,
  X,
} from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatRupiah, formatTimeID } from '../lib/utils';
import { CartoonAvatar } from '../components/mint/CartoonAvatar';
import { FileAttachmentCard } from '../components/mint/FileAttachmentCard';
import { PopSelect } from '../components/mint/PopSelect';
import { OrderControlPanel } from '../components/orders/OrderControlPanel';
import { AdminCopilotPanel } from '../components/inbox/AdminCopilotPanel';
import { useIsMobileInbox, useMobileSwipeBack } from '../hooks/useMobileSwipeBack';

interface GowaDevice {
  id: string;
  display_name: string;
  phone_number: string;
  state: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  auto_ai_enabled?: boolean;
}

interface LiveChatItem {
  jid: string;
  device_id?: string;
  brand_id?: string;
  brand_name?: string;
  brand_color?: string;
  name: string;
  is_group: boolean;
  last_message_time: string;
  last_message_preview?: string;
  last_preview_is_reaction?: boolean;
  last_reaction_emoji?: string;
  archived: boolean;
  customer_id?: string;
  ai_mode: string;
  active_orders_count: number;
  has_approved_revision?: boolean;
}

interface MessageReaction {
  emoji: string;
  sender_jid: string;
  sender_name: string;
  is_from_me: boolean;
  reacted_at?: string;
}

interface QuotedMessagePreview {
  id: string;
  sender_name: string;
  is_from_me: boolean;
  content?: string;
  media_type?: string;
  filename?: string;
  found: boolean;
}

interface LiveMessage {
  id: string;
  chat_jid: string;
  sender_jid?: string;
  sender_display_name?: string;
  content?: string;
  timestamp?: string;
  is_from_me?: boolean;
  media_type?: string;
  filename?: string;
  quoted_message?: QuotedMessagePreview | null;
  reactions?: MessageReaction[];
}

function formatQuotedPreviewText(q: QuotedMessagePreview): string {
  if (!q.found) return q.content || 'Pesan sebelumnya (tidak ada di halaman ini)';
  const caption = (q.content || '').trim();
  const fname = (q.filename || '').trim();
  switch ((q.media_type || '').toLowerCase()) {
    case 'image':
      return caption ? `📷 Foto: ${caption}` : '📷 Foto';
    case 'document':
    case 'file': {
      const label = fname ? `📄 ${fname}` : '📄 Dokumen';
      return caption ? `${label} — ${caption}` : label;
    }
    case 'video':
      return caption ? `🎥 Video: ${caption}` : '🎥 Video';
    case 'audio':
    case 'voice':
    case 'ptt':
      return caption ? `🎵 Audio: ${caption}` : '🎵 Pesan suara';
    case 'sticker':
      return '🏷️ Stiker';
    default:
      return caption || '(pesan kosong)';
  }
}

const QUICK_REACTIONS = ['⏳', '✅', '👍', '❤️', '😂', '🙏', '✈️'];
const ID_WEEKDAYS = ['Minggu', 'Senin', 'Selasa', 'Rabu', 'Kamis', 'Jumat', 'Sabtu'];

function getDateKeyInTZ(iso?: string | null, tz = 'Asia/Jakarta'): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  try {
    return new Intl.DateTimeFormat('en-CA', {
      timeZone: tz,
      year: 'numeric',
      month: '2-digit',
      day: '2-digit',
    }).format(d);
  } catch {
    return d.toISOString().slice(0, 10);
  }
}

function dayDiffFromKeys(fromKey: string, toKey: string): number {
  const [fy, fm, fd] = fromKey.split('-').map(Number);
  const [ty, tm, td] = toKey.split('-').map(Number);
  if (!fy || !fm || !fd || !ty || !tm || !td) return 999;
  const fromUTC = Date.UTC(fy, fm - 1, fd);
  const toUTC = Date.UTC(ty, tm - 1, td);
  return Math.round((toUTC - fromUTC) / 86_400_000);
}

const LAST_INBOX_DEVICE_KEY = 'ping_inbox_last_device_id';

function readLastInboxDeviceId(): string {
  try {
    return (localStorage.getItem(LAST_INBOX_DEVICE_KEY) || '').trim();
  } catch {
    return '';
  }
}

function saveLastInboxDeviceId(id: string): void {
  const clean = (id || '').trim();
  if (!clean) return;
  try {
    localStorage.setItem(LAST_INBOX_DEVICE_KEY, clean);
  } catch {}
}

function formatChatListPhone(jid: string, isGroup: boolean): string {
  if (isGroup || !jid) return '';
  return jid.split('@')[0].split(':')[0].trim();
}

function formatChatDateDivider(iso?: string | null, tz = 'Asia/Jakarta'): string {
  const msgKey = getDateKeyInTZ(iso, tz);
  if (!msgKey) return '';
  const now = new Date();
  const todayKey = getDateKeyInTZ(now.toISOString(), tz);
  const diff = dayDiffFromKeys(msgKey, todayKey);
  if (diff === 0) return 'Hari ini';
  if (diff === 1) return 'Kemarin';
  const [y, m, d] = msgKey.split('-').map(Number);
  const noonUTC = new Date(Date.UTC(y, m - 1, d, 12, 0, 0));
  if (diff >= 2 && diff <= 6) {
    return ID_WEEKDAYS[noonUTC.getUTCDay()];
  }
  try {
    return new Intl.DateTimeFormat('id-ID', {
      timeZone: 'UTC',
      day: 'numeric',
      month: 'short',
      year: 'numeric',
    }).format(noonUTC);
  } catch {
    return msgKey;
  }
}

function parsePayTrigger(raw: string): { amount: number; label: string } | null {
  const m = raw.trim().match(/^#pay-([^\s]+)(?:\s+([\s\S]+))?$/i);
  if (!m) return null;
  let token = m[1].trim().toLowerCase();
  if (token.startsWith('rp')) token = token.slice(2);
  let mult = 1;
  if (token.endsWith('rb')) {
    mult = 1000;
    token = token.slice(0, -2);
  } else if (token.endsWith('k')) {
    mult = 1000;
    token = token.slice(0, -1);
  } else if (token.endsWith('jt')) {
    mult = 1_000_000;
    token = token.slice(0, -2);
  }
  let amount = 0;
  if (mult > 1) {
    const numStr = token.replace(',', '.');
    if (!/^\d+(?:\.\d+)?$/.test(numStr)) return null;
    amount = Math.round(Number(numStr) * mult);
  } else {
    const digits = token.replace(/[.,]/g, '');
    if (!/^\d+$/.test(digits)) return null;
    amount = Number(digits);
  }
  if (!Number.isInteger(amount) || amount < 1 || amount > 1_000_000_000) return null;
  return { amount, label: (m[2] || '').trim() };
}

function reactionTargetText(m: LiveMessage): string {
  const mt = (m.media_type || '').toLowerCase();
  if (mt === 'sticker') return 'Stiker';
  if (mt === 'image') return m.content ? `Foto: ${m.content.slice(0, 40)}` : 'Foto';
  if (mt === 'video') return 'Video';
  if (mt === 'audio' || mt === 'ptt') return 'Audio';
  if (mt === 'document' || mt === 'file') return m.filename || 'Dokumen';
  return (m.content || 'pesan').replace(/\s+/g, ' ').trim().slice(0, 45);
}

interface SimConvItem {
  id: string;
  customer_name: string;
  customer_phone: string;
  avatar_seed: string;
  ai_mode: string;
  unread_count: number;
  last_message_at: string | null;
  last_message_preview: string;
  active_orders_count: number;
  has_approved_revision?: boolean;
}

interface ConvRevisionItem {
  id: string;
  order_id?: string | null;
  order_code?: string;
  title: string;
  revision_summary: string;
  deadline_note?: string;
  attached_filename?: string;
  status: 'pending' | 'approved' | 'rejected' | 'completed' | 'failed';
  reject_reason?: string;
  decided_at?: string | null;
  completed_at?: string | null;
  created_at: string;
  updated_at: string;
}

interface OrderSum {
  id: string;
  order_code: string;
  client_order_number?: number;
  client_order_label?: string;
  group_code?: string;
  group_position?: number;
  topic?: string;
  page_count?: number | null;
  special_instructions?: string;
  missing_fields?: string[];
  version?: number;
  deadline_at?: string | null;
  title: string;
  status: string;
  payment_status: string;
  job_status?: string;
  net_amount: number;
  paid_amount: number;
  remaining_amount: number;
  needs_owner_price: boolean;
  has_approved_submission?: boolean;
  created_at?: string;
}

function getOrderStatusMeta(o: OrderSum): {
  label: string;
  badgeClass: string;
  iconBgClass: string;
  icon: 'check' | 'rotate' | 'clock' | 'lock' | 'sparkles' | 'alert' | 'cancel';
} {
  if (o.status === 'cancelled') {
    return { label: 'Dibatalkan', badgeClass: 'bg-danger-bg text-danger', iconBgClass: 'bg-danger-bg text-danger', icon: 'cancel' };
  }
  if (o.status === 'closed') {
    return { label: 'Sudah Selesai', badgeClass: 'bg-success-bg text-success', iconBgClass: 'bg-mint text-ink', icon: 'check' };
  }
  if (o.needs_owner_price) {
    return { label: 'Butuh Harga', badgeClass: 'bg-lemon text-ink', iconBgClass: 'bg-lemon text-ink', icon: 'sparkles' };
  }
  if (o.job_status === 'revision_requested') {
    return { label: 'Perlu Revisi', badgeClass: 'bg-danger-bg text-danger', iconBgClass: 'bg-danger-bg text-danger', icon: 'rotate' };
  }
  if (o.job_status === 'awaiting_review') {
    return { label: 'Menunggu QC', badgeClass: 'bg-lilac-soft text-ink', iconBgClass: 'bg-lilac text-ink', icon: 'clock' };
  }
  if (o.payment_status === 'unpaid') {
    return { label: 'Menunggu DP', badgeClass: 'bg-lemon-soft text-ink', iconBgClass: 'bg-lemon-soft text-ink', icon: 'clock' };
  }
  if ((o.has_approved_submission || o.job_status === 'approved') && o.remaining_amount > 0) {
    return { label: 'Menunggu Lunas', badgeClass: 'bg-lemon text-ink', iconBgClass: 'bg-lemon text-ink', icon: 'lock' };
  }
  if (o.job_status === 'pending_hold') {
    return { label: 'Ada Kendala', badgeClass: 'bg-danger-bg text-danger', iconBgClass: 'bg-danger-bg text-danger', icon: 'alert' };
  }
  if (o.job_status === 'in_progress' || o.job_status === 'claimed') {
    return { label: 'Dikerjakan', badgeClass: 'bg-mint-soft text-ink', iconBgClass: 'bg-mint-soft text-ink', icon: 'clock' };
  }
  return { label: 'Aktif · Diproses', badgeClass: 'bg-mint-soft text-ink', iconBgClass: 'bg-mint-soft text-ink', icon: 'clock' };
}

function renderOrderStatusIcon(icon: ReturnType<typeof getOrderStatusMeta>['icon']) {
  if (icon === 'check') return <Check className="h-4 w-4" strokeWidth={3} />;
  if (icon === 'rotate') return <RotateCcw className="h-3.5 w-3.5" strokeWidth={2.5} />;
  if (icon === 'lock') return <Lock className="h-3.5 w-3.5" strokeWidth={2.5} />;
  if (icon === 'sparkles') return <Sparkles className="h-3.5 w-3.5" strokeWidth={2.5} />;
  if (icon === 'alert') return <AlertTriangle className="h-3.5 w-3.5" strokeWidth={2.5} />;
  if (icon === 'cancel') return <X className="h-4 w-4" strokeWidth={2.8} />;
  return <Clock className="h-3.5 w-3.5" strokeWidth={2.5} />;
}

interface AIDraft {
  id: string;
  intent: string;
  draft_reply: string;
  tokens_in: number;
  tokens_out: number;
  cost_idr: number;
}

export function InboxPage() {
  const { user, timezone, gateway, lastGowaEvent } = useAuth();
  const { activeBrandId, brands } = useBrand();
  const { toast } = useToast();
  const [params, setParams] = useSearchParams();
  const initialSim = params.get('mode') === 'sim' || (gateway?.mode === 'simulator');
  const [sourceMode] = useState<'live' | 'sim'>(initialSim ? 'sim' : 'live');

  // Shared UI
  const [pendingTemplateMedia, setPendingTemplateMedia] = useState<{
    id: string;
    code: string;
    title: string;
    mediaUrl: string;
    filename: string;
  } | null>(null);
  const [services, setServices] = useState<Array<{ id: string; name: string; base_price: number }>>([]);

  // --- LIVE GOWA STATE ---
  const [devices, setDevices] = useState<GowaDevice[]>([]);
  const [deviceId, setDeviceId] = useState<string>(() => {
    const urlDevice = (params.get('device') || params.get('device_id') || '').trim();
    if (urlDevice) return urlDevice;
    const saved = readLastInboxDeviceId();
    if (saved) return saved;
    return gateway?.device_id || 'ad';
  });
  const [sessionDropdownOpen, setSessionDropdownOpen] = useState(false);
  const [togglingSessionAutoAI, setTogglingSessionAutoAI] = useState(false);
  const sessionDropdownRef = useRef<HTMLDivElement | null>(null);
  const [liveFilter, setLiveFilter] = useState<'all' | 'dm' | 'group' | 'archived'>('all');
  const [liveSearch, setLiveSearch] = useState('');
  const [liveChats, setLiveChats] = useState<LiveChatItem[]>([]);
  const [liveOffset, setLiveOffset] = useState(0);
  const [hasMore, setHasMore] = useState(false);
  const [loadingChats, setLoadingChats] = useState(false);

  const [activeJID, setActiveJID] = useState(params.get('jid') || '');
  const [activeChatName, setActiveChatName] = useState('');
  const [activeArchived, setActiveArchived] = useState(false);
  const [pinnedJids, setPinnedJids] = useState<Record<string, boolean>>({});
  const [mutedJids, setMutedJids] = useState<Record<string, boolean>>({});
  const [liveMessages, setLiveMessages] = useState<LiveMessage[]>([]);
  const [activeIsGroup, setActiveIsGroup] = useState(false);
  const [activeCustomerID, setActiveCustomerID] = useState('');
  const [activeConvID, setActiveConvID] = useState('');
  const [activeAIMode, setActiveAIMode] = useState<'manual' | 'copilot' | 'auto'>('manual');
  const [activeOrders, setActiveOrders] = useState<OrderSum[]>([]);
  const [activeRevisions, setActiveRevisions] = useState<ConvRevisionItem[]>([]);
  const [rejectingRevId, setRejectingRevId] = useState('');
  const [rejectRevReason, setRejectRevReason] = useState('');
  const [revBusyId, setRevBusyId] = useState('');
  const [pendingDraft, setPendingDraft] = useState<{
    id: string;
    title: string;
    service_name: string;
    agent_stage: string;
    total_amount: number;
    dp_amount: number;
    dp_qris_sent_at?: string | null;
    payment_reported_at?: string | null;
    has_pending_verification: boolean;
    updated_at: string;
  } | null>(null);
  const [discardingDraft, setDiscardingDraft] = useState(false);
  const [activeMemoryResetAt, setActiveMemoryResetAt] = useState<string | null>(null);
  const [resettingMemory, setResettingMemory] = useState(false);
  const [expandedOrderId, setExpandedOrderId] = useState('');
  const [orderFilter, setOrderFilter] = useState<'all' | 'active' | 'done'>('all');
  const [activeDrafts, setActiveDrafts] = useState<AIDraft[]>([]);
  const [editedDraft, setEditedDraft] = useState('');
  const [composer, setComposer] = useState('');
  const [replyTo, setReplyTo] = useState<LiveMessage | null>(null);
  const [editTarget, setEditTarget] = useState<LiveMessage | null>(null);
  const [highlightedMsgId, setHighlightedMsgId] = useState<string | null>(null);
  const highlightTimerRef = useRef<number | null>(null);
  const msgNodeRefs = useRef<Record<string, HTMLDivElement | null>>({});
  const [reactTargetId, setReactTargetId] = useState<string | null>(null);
  const [customEmojiOpenId, setCustomEmojiOpenId] = useState<string | null>(null);
  const [customEmojiInput, setCustomEmojiInput] = useState('');
  const [showScrollBottom, setShowScrollBottom] = useState(false);
  const [floatingDateLabel, setFloatingDateLabel] = useState('');
  const [floatingDateVisible, setFloatingDateVisible] = useState(false);
  const floatingDateTimerRef = useRef<number | null>(null);
  const threadScrollRef = useRef<HTMLDivElement | null>(null);
  const autoScrollRef = useRef(true);

  const jumpToMessage = useCallback(
    (targetId: string) => {
      if (!targetId) return;
      const el = msgNodeRefs.current[targetId];
      if (!el) {
        toast.info('Pesan yang dibalas berada di riwayat lebih lama.');
        return;
      }
      autoScrollRef.current = false;
      el.scrollIntoView({ behavior: 'smooth', block: 'center' });
      setHighlightedMsgId(targetId);
      if (highlightTimerRef.current !== null) {
        window.clearTimeout(highlightTimerRef.current);
      }
      highlightTimerRef.current = window.setTimeout(() => {
        setHighlightedMsgId((cur) => (cur === targetId ? null : cur));
      }, 1600);
    },
    [toast]
  );

  useEffect(() => {
    return () => {
      if (highlightTimerRef.current !== null) window.clearTimeout(highlightTimerRef.current);
    };
  }, []);
  const [mediaOpen, setMediaOpen] = useState(false);
  const [mediaType, setMediaType] = useState<'image' | 'file' | 'video' | 'audio' | 'sticker'>('image');
  const [mediaCaption, setMediaCaption] = useState('');
  const [sending, setSending] = useState(false);
  const [failedMediaIds, setFailedMediaIds] = useState<Record<string, boolean>>({});
  const [downloadingId, setDownloadingId] = useState<string | null>(null);
  const [lightbox, setLightbox] = useState<{ url: string; filename?: string; caption?: string; msgId: string } | null>(null);
  const fileRef = useRef<HTMLInputElement | null>(null);

  // Dynamic GoPay QRIS modal
  const [qrisCfg, setQrisCfg] = useState<{ configured: boolean; enabled: boolean; merchant_name?: string; nmid?: string; default_caption?: string } | null>(null);
  const [qrisOpen, setQrisOpen] = useState(false);
  const [qrisAmt, setQrisAmt] = useState('50000');
  const [qrisPreviewAmt, setQrisPreviewAmt] = useState(50000);
  const [qrisLabel, setQrisLabel] = useState('');
  const [qrisCaption, setQrisCaption] = useState('');
  const [qrisCaptionDirty, setQrisCaptionDirty] = useState(false);
  const [qrisSending, setQrisSending] = useState(false);
  const [debouncedPay, setDebouncedPay] = useState<{ amount: number; label: string } | null>(null);
  const [correctModal, setCorrectModal] = useState<{
    agentId: string;
    agentName: string;
    userMessage: string;
    aiReply: string;
    idealReply: string;
    notes: string;
  } | null>(null);
  const [savingCorrection, setSavingCorrection] = useState(false);

  const openCorrectAIModal = useCallback(async (m: LiveMessage, idx: number) => {
    const prevInbound = liveMessages
      .slice(0, idx)
      .reverse()
      .find((x) => !x.is_from_me && x.content && x.content.trim().length > 0);
    const targetBrandId = devices.find((d) => d.id === deviceId)?.brand_id || activeBrandId;
    const activeBrandObj = brands.find((b) => b.id === targetBrandId);
    let targetId = activeBrandObj?.ai_agent_id || '';
    let targetName = activeBrandObj?.name || 'AI Agent';
    if (!targetId) {
      try {
        const res = await apiFetch<{ items: Array<{ id: string; name: string; brand_id?: string; is_default?: boolean }> }>('/api/v1/ai/agents');
        const list = res.items || [];
        const picked =
          list.find((a) => a.brand_id && a.brand_id === targetBrandId) ||
          list.find((a) => a.is_default) ||
          list[0];
        if (picked) {
          targetId = picked.id;
          targetName = picked.name;
        }
      } catch {
        // handled below
      }
    }
    if (!targetId) {
      toast.error('AI Agent untuk brand ini belum ditemukan. Atur di halaman Pelatihan AI terlebih dahulu.');
      return;
    }
    setCorrectModal({
      agentId: targetId,
      agentName: targetName,
      userMessage: prevInbound?.content?.trim() || '',
      aiReply: m.content?.trim() || '',
      idealReply: m.content?.trim() || '',
      notes: 'Koreksi dari chat live',
    });
  }, [liveMessages, brands, devices, deviceId, activeBrandId, toast]);

  const handleSaveCorrection = useCallback(async (e: React.FormEvent) => {
    e.preventDefault();
    if (!correctModal) return;
    if (!correctModal.userMessage.trim() || !correctModal.idealReply.trim()) {
      toast.error('Pesan pelanggan dan balasan ideal wajib diisi.');
      return;
    }
    setSavingCorrection(true);
    try {
      await apiFetch(`/api/v1/ai/agents/${encodeURIComponent(correctModal.agentId)}/examples`, {
        method: 'POST',
        body: JSON.stringify({
          user_message: correctModal.userMessage.trim(),
          ideal_reply: correctModal.idealReply.trim(),
          notes: correctModal.notes.trim() || 'Koreksi dari chat live',
          source: 'inbox_correction',
          is_active: true,
        }),
      });
      toast.success(`Koreksi disimpan ke Hasil Pelatihan ${correctModal.agentName}.`);
      setCorrectModal(null);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan koreksi AI.');
    } finally {
      setSavingCorrection(false);
    }
  }, [correctModal, toast]);

  const qrisActive = Boolean(qrisCfg?.configured && qrisCfg?.enabled);
  const parsedPay = useMemo(
    () => (sourceMode === 'live' && !editTarget && qrisActive ? parsePayTrigger(composer) : null),
    [sourceMode, editTarget, qrisActive, composer]
  );

  useEffect(() => {
    if (!parsedPay) {
      setDebouncedPay(null);
      return;
    }
    const t = setTimeout(() => {
      setDebouncedPay({ amount: parsedPay.amount, label: parsedPay.label });
    }, 250);
    return () => clearTimeout(t);
  }, [parsedPay?.amount, parsedPay?.label]);

  // Quick order modal (Owner Fast-Track)
  const [orderFormOpen, setOrderFormOpen] = useState(false);
  const [orderServiceId, setOrderServiceId] = useState('');
  const [orderTitle, setOrderTitle] = useState('');
  const [orderScope, setOrderScope] = useState('');
  const [orderPrice, setOrderPrice] = useState('250000');
  const [orderDP, setOrderDP] = useState('30');
  const [orderDiscount, setOrderDiscount] = useState('0');
  const [orderInitPay, setOrderInitPay] = useState<'unpaid' | 'dp_paid' | 'paid_full'>('unpaid');
  const [orderAutoSendQRIS, setOrderAutoSendQRIS] = useState(false);
  const [orderRefCode, setOrderRefCode] = useState('');
  const [orderRepeatFrom, setOrderRepeatFrom] = useState('');
  const composerRef = useRef<HTMLInputElement | null>(null);

  // --- SIMULATOR STATE (kept separate for demos) ---
  const [simConvs, setSimConvs] = useState<SimConvItem[]>([]);
  const [simConvId, setSimConvId] = useState(params.get('conv') || '');
  const [simMessages, setSimMessages] = useState<Array<{ id: string; direction: string; origin: string; body: string; delivery_status: string; sent_at: string }>>([]);

  // --- MOBILE LAYERED NAVIGATION (0: Chat List, 1: Chat Box, 2: Manajemen Pesanan) ---
  const isMobile = useIsMobileInbox();
  const [mobileLayer, setMobileLayer] = useState<0 | 1 | 2>(() =>
    params.get('jid') || params.get('conv') ? 1 : 0
  );
  const [mobileMoreOpen, setMobileMoreOpen] = useState(false);
  const [searchPanelOpen, setSearchPanelOpen] = useState(false);
  const liveSearchInputRef = useRef<HTMLInputElement | null>(null);
  const mobileMoreRef = useRef<HTMLDivElement | null>(null);
  const mobileLayerRef = useRef<0 | 1 | 2>(mobileLayer);
  const pushedDepthRef = useRef(0);
  const ignoreNextPopRef = useRef(false);
  const chatSwipeResetRef = useRef<() => void>(() => {});
  const orderSwipeResetRef = useRef<() => void>(() => {});
  mobileLayerRef.current = mobileLayer;

  const openMobileLayer = useCallback(
    (target: 0 | 1 | 2) => {
      chatSwipeResetRef.current();
      orderSwipeResetRef.current();
      setMobileMoreOpen(false);
      const curr = mobileLayerRef.current;
      // Update React layer state SYNCHRONOUSLY first so rapid taps never stall!
      setMobileLayer(target);
      if (isMobile && target > curr) {
        try {
          pushedDepthRef.current += 1;
          window.history.pushState(
            { ...(window.history.state || {}), inboxLayer: target },
            ''
          );
        } catch {
          // ignore history errors in sandboxed iframes
        }
      }
    },
    [isMobile]
  );

  const stepMobileBack = useCallback(() => {
    chatSwipeResetRef.current();
    orderSwipeResetRef.current();
    setMobileMoreOpen(false);
    const curr = mobileLayerRef.current;
    if (curr === 0) return;
    const next = (curr - 1) as 0 | 1 | 2;
    // Always transition layer SYNCHRONOUSLY so UI never waits on async popstate
    setMobileLayer(next);
    if (pushedDepthRef.current > 0) {
      pushedDepthRef.current -= 1;
      ignoreNextPopRef.current = true;
      try {
        window.history.back();
      } catch {
        ignoreNextPopRef.current = false;
      }
    }
  }, []);

  useEffect(() => {
    if (!isMobile) {
      setMobileMoreOpen(false);
      return;
    }
    const onPopState = (e: PopStateEvent) => {
      if (ignoreNextPopRef.current) {
        ignoreNextPopRef.current = false;
        return;
      }
      if (pushedDepthRef.current > 0) {
        pushedDepthRef.current -= 1;
      }
      chatSwipeResetRef.current();
      orderSwipeResetRef.current();
      const next = (e.state as { inboxLayer?: number } | null)?.inboxLayer;
      if (typeof next === 'number' && next >= 0 && next <= 2) {
        setMobileLayer(next as 0 | 1 | 2);
      } else if (mobileLayerRef.current > 0) {
        setMobileLayer((mobileLayerRef.current - 1) as 0 | 1 | 2);
      }
      setMobileMoreOpen(false);
    };
    window.addEventListener('popstate', onPopState);
    return () => window.removeEventListener('popstate', onPopState);
  }, [isMobile]);

  useEffect(() => {
    if (!mobileMoreOpen) return;
    const onOutside = (e: MouseEvent) => {
      if (mobileMoreRef.current && !mobileMoreRef.current.contains(e.target as Node)) {
        setMobileMoreOpen(false);
      }
    };
    document.addEventListener('mousedown', onOutside);
    return () => document.removeEventListener('mousedown', onOutside);
  }, [mobileMoreOpen]);

  const chatSwipe = useMobileSwipeBack({
    enabled: isMobile && mobileLayer === 1,
    onBack: stepMobileBack,
  });
  const orderSwipe = useMobileSwipeBack({
    enabled: isMobile && mobileLayer === 2,
    onBack: stepMobileBack,
  });
  chatSwipeResetRef.current = chatSwipe.reset;
  orderSwipeResetRef.current = orderSwipe.reset;

  const mobileActiveOrderCount = useMemo(
    () => activeOrders.filter((o) => o.status !== 'closed' && o.status !== 'cancelled').length,
    [activeOrders]
  );
  const mobileHasRevisionBadge = useMemo(
    () => activeRevisions.some((r) => r.status === 'approved' || r.status === 'pending'),
    [activeRevisions]
  );
  const mobileViewportW = typeof window !== 'undefined' ? window.innerWidth || 390 : 390;
  const panel1MobileStyle = isMobile
    ? {
        transform:
          mobileLayer === 0
            ? 'translate3d(0, 0, 0)'
            : mobileLayer === 1 && chatSwipe.isDragging
              ? `translate3d(${-Math.max(0, 1 - chatSwipe.dragX / mobileViewportW) * 18}%, 0, 0)`
              : 'translate3d(-18%, 0, 0)',
        transition: chatSwipe.isDragging ? 'none' : 'transform 280ms cubic-bezier(0.32, 0.72, 0, 1)',
        willChange: 'transform',
      }
    : undefined;
  const panel2MobileStyle = isMobile
    ? {
        transform:
          mobileLayer === 0
            ? 'translate3d(100%, 0, 0)'
            : mobileLayer === 1
              ? chatSwipe.isDragging
                ? `translate3d(${chatSwipe.dragX}px, 0, 0)`
                : 'translate3d(0, 0, 0)'
              : orderSwipe.isDragging
                ? `translate3d(${-Math.max(0, 1 - orderSwipe.dragX / mobileViewportW) * 18}%, 0, 0)`
                : 'translate3d(-18%, 0, 0)',
        transition:
          chatSwipe.isDragging || orderSwipe.isDragging
            ? 'none'
            : 'transform 280ms cubic-bezier(0.32, 0.72, 0, 1)',
        willChange: 'transform',
      }
    : undefined;
  const panel3MobileStyle = isMobile
    ? {
        transform:
          mobileLayer === 2
            ? orderSwipe.isDragging
              ? `translate3d(${orderSwipe.dragX}px, 0, 0)`
              : 'translate3d(0, 0, 0)'
            : 'translate3d(100%, 0, 0)',
        transition: orderSwipe.isDragging ? 'none' : 'transform 280ms cubic-bezier(0.32, 0.72, 0, 1)',
        willChange: 'transform',
      }
    : undefined;

  useEffect(() => {
    const bq = activeBrandId !== 'all' ? `?brand_id=${encodeURIComponent(activeBrandId)}` : '';
    apiFetch<{ items: typeof services }>(`/api/v1/services${bq}`).then((r) => {
      setServices(r.items || []);
      if (r.items?.length) {
        setOrderServiceId(r.items[0].id);
        setOrderPrice(String(r.items[0].base_price));
      }
    }).catch(() => {});
    apiFetch<{ items: GowaDevice[] }>(`/api/v1/gowa/devices${bq}`).then((r) => {
      const items = r.items || [];
      setDevices(items);
      if (!items.length) return;
      const saved = readLastInboxDeviceId();
      setDeviceId((prev) => {
        if (items.some((d) => d.id === prev)) return prev;
        if (saved && items.some((d) => d.id === saved)) return saved;
        const logged = items.find((d) => d.state === 'logged_in') || items[0];
        return logged.id;
      });
    }).catch(() => {});
    apiFetch<{ configured: boolean; enabled: boolean; merchant_name?: string; nmid?: string; default_caption?: string }>(`/api/v1/settings/qris${bq}`)
      .then((cfg) => setQrisCfg(cfg))
      .catch(() => setQrisCfg(null));
  }, [activeBrandId]);

  useEffect(() => {
    if (deviceId && devices.some((d) => d.id === deviceId)) {
      saveLastInboxDeviceId(deviceId);
    }
  }, [deviceId, devices]);

  useEffect(() => {
    const num = Math.max(0, Number(qrisAmt) || 0);
    const t = window.setTimeout(() => {
      setQrisPreviewAmt(num);
    }, 300);
    return () => window.clearTimeout(t);
  }, [qrisAmt]);

  useEffect(() => {
    if (!qrisOpen || qrisCaptionDirty) return;
    const amtNum = Math.max(0, Number(qrisAmt) || 0);
    const amtText = amtNum > 0 ? formatRupiah(amtNum) : 'Rp0';
    const tpl = qrisCfg?.default_caption || 'Silakan scan QRIS di atas untuk pembayaran sebesar {{amount}}. Nominal sudah terisi otomatis.\nSetelah transfer, mohon kirimkan bukti pembayarannya ya, Kak. Terima kasih!';
    setQrisCaption(tpl.replace(/\{\{amount\}\}/g, amtText).replace(/\{\{label\}\}/g, qrisLabel.trim()));
  }, [qrisOpen, qrisAmt, qrisLabel, qrisCfg, qrisCaptionDirty]);

  useEffect(() => {
    setPendingTemplateMedia(null);
  }, [activeJID, simConvId]);

  useEffect(() => {
    try {
      const rawPin = localStorage.getItem(`ping_pinned_${deviceId}`);
      const rawMute = localStorage.getItem(`ping_muted_${deviceId}`);
      setPinnedJids(rawPin ? (JSON.parse(rawPin) as Record<string, boolean>) : {});
      setMutedJids(rawMute ? (JSON.parse(rawMute) as Record<string, boolean>) : {});
    } catch {
      setPinnedJids({});
      setMutedJids({});
    }
  }, [deviceId]);

  useEffect(() => {
    if (!sessionDropdownOpen) return;
    const handleOutside = (e: MouseEvent) => {
      if (sessionDropdownRef.current && !sessionDropdownRef.current.contains(e.target as Node)) {
        setSessionDropdownOpen(false);
      }
    };
    document.addEventListener('mousedown', handleOutside);
    return () => document.removeEventListener('mousedown', handleOutside);
  }, [sessionDropdownOpen]);

  const loadLiveChats = useCallback(async (offset = 0, append = false) => {
    if (sourceMode !== 'live') return;
    setLoadingChats(true);
    try {
      const q = new URLSearchParams({
        device_id: deviceId,
        type: liveFilter,
        search: liveSearch,
        limit: '40',
        offset: String(offset),
      });
      const res = await apiFetch<{ items: LiveChatItem[]; total: number; next_offset: number; has_more: boolean }>('/api/v1/gowa/chats?' + q.toString());
      setLiveChats((prev) => (append ? [...prev, ...(res.items || [])] : (res.items || [])));
      setLiveOffset(res.next_offset || 0);
      setHasMore(Boolean(res.has_more));
      if (!activeJID && !append && res.items?.length) {
        setActiveJID(res.items[0].jid);
        setActiveChatName(res.items[0].name);
        setActiveArchived(Boolean(res.items[0].archived));
      }
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat chat live dari GOWA.');
    } finally {
      setLoadingChats(false);
    }
  }, [sourceMode, deviceId, liveFilter, liveSearch, activeJID, toast]);

  const loadLiveMessages = useCallback(async (jid: string) => {
    if (!jid || sourceMode !== 'live') return;
    try {
      const res = await apiFetch<{
        is_group: boolean;
        archived?: boolean;
        ai_mode?: string;
        chat_info?: { name?: string; archived?: boolean };
        messages: LiveMessage[];
        customer_id: string;
        conv_id: string;
        orders: OrderSum[];
        revisions?: ConvRevisionItem[];
        pending_draft?: typeof pendingDraft;
        memory_reset_at?: string | null;
        ai_drafts: AIDraft[];
      }>(`/api/v1/gowa/chats/${encodeURIComponent(jid)}/messages?device_id=${encodeURIComponent(deviceId)}&limit=50`);
      setLiveMessages(res.messages || []);
      setActiveIsGroup(Boolean(res.is_group));
      setActiveArchived(Boolean(res.archived ?? res.chat_info?.archived));
      const modeVal = res.ai_mode === 'copilot' || res.ai_mode === 'auto' ? res.ai_mode : 'manual';
      setActiveAIMode(res.is_group ? 'manual' : modeVal);
      if (res.chat_info?.name) setActiveChatName(res.chat_info.name);
      setActiveCustomerID(res.customer_id || '');
      setActiveConvID(res.conv_id || '');
      setActiveOrders(res.orders || []);
      setActiveRevisions(res.revisions || []);
      setPendingDraft(res.pending_draft || null);
      setActiveMemoryResetAt(res.memory_reset_at || null);
      setExpandedOrderId((prev) =>
        prev && (res.orders || []).some((o) => o.id === prev) ? prev : ''
      );
      setActiveDrafts(res.ai_drafts || []);
      setEditedDraft(res.ai_drafts?.[0]?.draft_reply || '');
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat riwayat pesan.');
    }
  }, [deviceId, sourceMode, toast]);

  useEffect(() => {
    if (sourceMode === 'live') void loadLiveChats(0, false);
  }, [sourceMode, deviceId, liveFilter, liveSearch]);

  useEffect(() => {
    setExpandedOrderId('');
    setOrderFilter('all');
    setActiveRevisions([]);
    setRejectingRevId('');
    setRejectRevReason('');
    setPendingDraft(null);
    setActiveMemoryResetAt(null);
    setFailedMediaIds({});
    setLightbox(null);
    setReactTargetId(null);
    setCustomEmojiOpenId(null);
    setCustomEmojiInput('');
    autoScrollRef.current = true;
    setShowScrollBottom(false);
    setFloatingDateLabel('');
    setFloatingDateVisible(false);
    if (floatingDateTimerRef.current !== null) {
      window.clearTimeout(floatingDateTimerRef.current);
      floatingDateTimerRef.current = null;
    }
    if (sourceMode === 'live' && activeJID) {
      setParams({ jid: activeJID });
      void loadLiveMessages(activeJID);
    }
  }, [activeJID, sourceMode, loadLiveMessages, setParams]);

  const scrollThreadToBottom = useCallback((behavior: ScrollBehavior = 'auto') => {
    const el = threadScrollRef.current;
    if (!el) return;
    el.scrollTo({ top: el.scrollHeight, behavior });
  }, []);

  const handleThreadScroll = () => {
    const el = threadScrollRef.current;
    if (!el) return;
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    setShowScrollBottom(distanceFromBottom > 160);
    autoScrollRef.current = distanceFromBottom <= 160;

    // WhatsApp-style floating sticky date pill tracking top visible message
    const nodes = el.querySelectorAll<HTMLElement>('[data-msg-date]');
    if (nodes.length > 0) {
      const containerRect = el.getBoundingClientRect();
      const threshold = containerRect.top + (isMobile ? 88 : 16);
      let picked = '';
      let firstVisible = '';
      for (const node of nodes) {
        const label = node.dataset.msgDate || '';
        if (!label) continue;
        const rect = node.getBoundingClientRect();
        if (!firstVisible && rect.bottom > containerRect.top + (isMobile ? 72 : 4)) {
          firstVisible = label;
        }
        if (rect.top <= threshold) {
          picked = label;
        } else {
          break;
        }
      }
      const nextLabel = picked || firstVisible;
      if (nextLabel) {
        setFloatingDateLabel(nextLabel);
        setFloatingDateVisible(true);
        if (floatingDateTimerRef.current !== null) {
          window.clearTimeout(floatingDateTimerRef.current);
        }
        floatingDateTimerRef.current = window.setTimeout(() => {
          setFloatingDateVisible(false);
          floatingDateTimerRef.current = null;
        }, 1400);
      }
    }
  };

  useEffect(() => {
    return () => {
      if (floatingDateTimerRef.current !== null) {
        window.clearTimeout(floatingDateTimerRef.current);
      }
    };
  }, []);

  useEffect(() => {
    if (autoScrollRef.current) {
      const raf = window.requestAnimationFrame(() => scrollThreadToBottom('auto'));
      return () => window.cancelAnimationFrame(raf);
    }
  }, [liveMessages, simMessages, activeJID, simConvId, scrollThreadToBottom]);

  useEffect(() => {
    if (!lightbox) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setLightbox(null);
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [lightbox]);

  // Live WebSocket auto-refresh
  useEffect(() => {
    if (sourceMode !== 'live' || !lastGowaEvent) return;
    if (lastGowaEvent.event === 'session_auto_ai' && lastGowaEvent.device_id) {
      const enabledVal = Boolean(lastGowaEvent.auto_ai_enabled);
      setDevices((prev) =>
        prev.map((d) => (d.id === lastGowaEvent.device_id ? { ...d, auto_ai_enabled: enabledVal } : d))
      );
      if (lastGowaEvent.device_id === deviceId) {
        void loadLiveChats(0, false);
        if (activeJID) void loadLiveMessages(activeJID);
      }
      return;
    }
    if (!lastGowaEvent.device_id || lastGowaEvent.device_id === deviceId) {
      void loadLiveChats(0, false);
      if (activeJID && (!lastGowaEvent.chat_jid || lastGowaEvent.chat_jid === activeJID)) {
        void loadLiveMessages(activeJID);
      }
    }
  }, [lastGowaEvent]);

  // Simulator loader
  useEffect(() => {
    if (sourceMode !== 'sim') return;
    apiFetch<{ items: SimConvItem[] }>('/api/v1/inbox/conversations').then((r) => {
      setSimConvs(r.items || []);
      if (!simConvId && r.items?.length) setSimConvId(r.items[0].id);
    }).catch(() => {});
  }, [sourceMode]);

  useEffect(() => {
    if (sourceMode !== 'sim' || !simConvId) return;
    setExpandedOrderId('');
    setOrderFilter('all');
    setFloatingDateLabel('');
    setFloatingDateVisible(false);
    if (floatingDateTimerRef.current !== null) {
      window.clearTimeout(floatingDateTimerRef.current);
      floatingDateTimerRef.current = null;
    }
    apiFetch<{
      messages: typeof simMessages;
      orders: OrderSum[];
      revisions?: ConvRevisionItem[];
      pending_draft?: typeof pendingDraft;
      memory_reset_at?: string | null;
      ai_drafts: AIDraft[];
    }>(`/api/v1/inbox/conversations/${simConvId}/messages`).then((r) => {
      setSimMessages(r.messages || []);
      setActiveOrders(r.orders || []);
      setActiveRevisions(r.revisions || []);
      setPendingDraft(r.pending_draft || null);
      setActiveMemoryResetAt(r.memory_reset_at || null);
      setActiveDrafts(r.ai_drafts || []);
      setEditedDraft(r.ai_drafts?.[0]?.draft_reply || '');
    }).catch(() => {});
  }, [sourceMode, simConvId]);

  const handleSendText = async () => {
    if ((!composer.trim() && !pendingTemplateMedia) || sending) return;
    setSending(true);
    try {
      if (sourceMode === 'sim') {
        await apiFetch(`/api/v1/inbox/conversations/${simConvId}/messages`, {
          method: 'POST', body: JSON.stringify({ body: composer.trim(), takeover: true }),
        });
        setComposer('');
        setPendingTemplateMedia(null);
        const r = await apiFetch<{ messages: typeof simMessages }>(`/api/v1/inbox/conversations/${simConvId}/messages`);
        setSimMessages(r.messages || []);
        toast.success('Pesan simulasi terkirim.');
        return;
      }
      if (editTarget) {
        await apiFetch(`/api/v1/gowa/messages/${encodeURIComponent(editTarget.id)}/edit`, {
          method: 'POST',
          body: JSON.stringify({ device_id: deviceId, phone: activeJID, message: composer.trim() }),
        });
        setEditTarget(null);
        toast.success('Pesan berhasil diedit.');
      } else if (parsedPay && qrisActive) {
        const amtText = formatRupiah(parsedPay.amount).replace('Rp ', 'Rp');
        const tpl = qrisCfg?.default_caption || 'Silakan scan QRIS di atas untuk pembayaran sebesar {{amount}}. Nominal sudah terisi otomatis.\nSetelah transfer, mohon kirimkan bukti pembayarannya ya, Kak. Terima kasih!';
        let caption = tpl.replace(/\{\{amount\}\}/g, amtText).replace(/\{\{label\}\}/g, parsedPay.label);
        if (parsedPay.label && !tpl.includes('{{label}}')) {
          caption = `${caption}\nCatatan: ${parsedPay.label}`;
        }
        await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/send-qris`, {
          method: 'POST',
          body: JSON.stringify({
            device_id: deviceId,
            amount: parsedPay.amount,
            label: parsedPay.label,
            caption,
            reply_message_id: replyTo?.id || '',
            display_name: activeChatName,
          }),
        });
        setPendingTemplateMedia(null);
        setReplyTo(null);
        toast.success(`QRIS ${amtText} berhasil dikirim ke WhatsApp.`);
      } else if (pendingTemplateMedia) {
        await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/send-template`, {
          method: 'POST',
          body: JSON.stringify({
            device_id: deviceId,
            template_id: pendingTemplateMedia.id,
            caption: composer.trim(),
            reply_message_id: replyTo?.id || '',
            display_name: activeChatName,
          }),
        });
        setPendingTemplateMedia(null);
        setReplyTo(null);
        toast.success('Template gambar & pesan terkirim ke WhatsApp.');
      } else {
        await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/send`, {
          method: 'POST',
          body: JSON.stringify({
            device_id: deviceId,
            message: composer.trim(),
            reply_message_id: replyTo?.id || '',
            display_name: activeChatName,
          }),
        });
        setReplyTo(null);
        toast.success('Pesan terkirim ke WhatsApp.');
      }
      setComposer('');
      autoScrollRef.current = true;
      await loadLiveMessages(activeJID);
      void loadLiveChats(0, false);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengirim pesan.');
    } finally {
      setSending(false);
    }
  };

  const handleSendMedia = async () => {
    const file = fileRef.current?.files?.[0];
    if (!file || !activeJID) return;
    setSending(true);
    try {
      const fd = new FormData();
      fd.append('device_id', deviceId);
      fd.append('media_type', mediaType);
      fd.append('caption', mediaCaption);
      if (replyTo?.id) fd.append('reply_message_id', replyTo.id);
      fd.append('file', file);
      const resp = await fetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/send-media`, {
        method: 'POST', credentials: 'include', body: fd,
      });
      if (!resp.ok) throw new Error('Gagal mengirim media (HTTP ' + resp.status + ')');
      setMediaOpen(false); setMediaCaption(''); setReplyTo(null);
      if (fileRef.current) fileRef.current.value = '';
      toast.success('Media berhasil dikirim ke WhatsApp.');
      await loadLiveMessages(activeJID);
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Gagal mengirim media.');
    } finally {
      setSending(false);
    }
  };

  const handleReaction = async (msg: LiveMessage, rawEmoji: string) => {
    const myCurrent = (msg.reactions || []).find((rx) => rx.is_from_me)?.emoji || '';
    const nextEmoji = rawEmoji === myCurrent ? '' : rawEmoji.trim();
    const targetPreview = reactionTargetText(msg);
    try {
      await apiFetch(`/api/v1/gowa/messages/${encodeURIComponent(msg.id)}/reaction`, {
        method: 'POST',
        body: JSON.stringify({
          device_id: deviceId,
          phone: activeJID,
          emoji: nextEmoji,
          target_preview: targetPreview,
        }),
      });
      setLiveMessages((prev) =>
        prev.map((item) => {
          if (item.id !== msg.id) return item;
          const others = (item.reactions || []).filter((rx) => !rx.is_from_me);
          if (!nextEmoji) return { ...item, reactions: others };
          return {
            ...item,
            reactions: [
              ...others,
              {
                emoji: nextEmoji,
                sender_jid: 'me',
                sender_name: 'Anda',
                is_from_me: true,
                reacted_at: new Date().toISOString(),
              },
            ],
          };
        })
      );
      setReactTargetId(null);
      setCustomEmojiOpenId(null);
      setCustomEmojiInput('');
      toast.success(nextEmoji ? `Reaksi ${nextEmoji} disimpan.` : 'Reaksi dihapus.');
      void loadLiveChats(0, false);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengirim reaksi.');
    }
  };

  const handleRevoke = async (msgId: string) => {
    if (!window.confirm('Tarik / hapus pesan ini untuk semua orang?')) return;
    try {
      await apiFetch(`/api/v1/gowa/messages/${encodeURIComponent(msgId)}/revoke`, {
        method: 'POST', body: JSON.stringify({ device_id: deviceId, phone: activeJID }),
      });
      toast.success('Pesan ditarik (revoke).');
      await loadLiveMessages(activeJID);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menarik pesan.');
    }
  };

  const inlineMediaUrl = (msgId: string, type: string) =>
    `/api/v1/gowa/messages/${encodeURIComponent(msgId)}/inline?phone=${encodeURIComponent(activeJID)}&device_id=${encodeURIComponent(deviceId)}&type=${encodeURIComponent(type)}`;

  const handleDownloadMedia = async (msgId: string, filename?: string) => {
    setDownloadingId(msgId);
    try {
      const fnParam = filename ? `&filename=${encodeURIComponent(filename)}` : '';
      const res = await apiFetch<{ results?: { download_proxy_url?: string; download_filename?: string; filename?: string } }>(
        `/api/v1/gowa/messages/${encodeURIComponent(msgId)}/download?phone=${encodeURIComponent(activeJID)}&device_id=${encodeURIComponent(deviceId)}${fnParam}`
      );
      if (res.results?.download_proxy_url) {
        const a = document.createElement('a');
        a.href = res.results.download_proxy_url;
        a.download = res.results.download_filename || filename || res.results.filename || '';
        document.body.appendChild(a);
        a.click();
        a.remove();
      } else {
        toast.info('Media diunduh oleh GOWA.');
      }
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengunduh media.');
    } finally {
      setDownloadingId(null);
    }
  };

  const activeDevice = devices.find((d) => d.id === deviceId);
  const sessionAutoAI = Boolean(activeDevice?.auto_ai_enabled);
  const activePinned = Boolean(activeJID && pinnedJids[activeJID]);
  const activeMuted = Boolean(activeJID && mutedJids[activeJID]);

  const handleToggleSessionAutoAI = async () => {
    if (!deviceId || togglingSessionAutoAI) return;
    const nextEnabled = !sessionAutoAI;
    setTogglingSessionAutoAI(true);
    try {
      const res = await apiFetch<{
        device_id: string;
        auto_ai_enabled: boolean;
        updated_conversations: number;
        group_chats_protected: number;
        message?: string;
      }>(`/api/v1/gowa/devices/${encodeURIComponent(deviceId)}/auto-ai`, {
        method: 'POST',
        body: JSON.stringify({ enabled: nextEnabled }),
      });
      setDevices((prev) =>
        prev.map((d) => (d.id === deviceId ? { ...d, auto_ai_enabled: Boolean(res.auto_ai_enabled) } : d))
      );
      if (res.auto_ai_enabled) {
        toast.success(
          `Auto AI sesi "${activeDevice?.display_name || deviceId}" AKTIF — ${res.updated_conversations} chat personal otomatis, ${res.group_chats_protected} grup tetap nonaktif.`
        );
      } else {
        toast.info(
          `Auto AI sesi "${activeDevice?.display_name || deviceId}" NONAKTIF — ${res.updated_conversations} chat personal kembali ke Manual.`
        );
      }
      await loadLiveChats(0, false);
      if (activeJID) await loadLiveMessages(activeJID);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengubah Auto AI sesi.');
    } finally {
      setTogglingSessionAutoAI(false);
    }
  };

  const handleToggleArchive = async () => {
    if (!activeJID) return;
    const nextArchived = !activeArchived;
    try {
      await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/archive`, {
        method: 'POST',
        body: JSON.stringify({ device_id: deviceId, archived: nextArchived }),
      });
      setActiveArchived(nextArchived);
      toast.success(nextArchived ? 'Chat diarsipkan.' : 'Arsip chat berhasil dibuka.');

      const movedOut =
        (liveFilter === 'archived' && !nextArchived) ||
        (liveFilter !== 'archived' && nextArchived);
      if (movedOut) {
        setLiveChats((prev) => prev.filter((c) => c.jid !== activeJID));
      } else {
        setLiveChats((prev) => prev.map((c) => (c.jid === activeJID ? { ...c, archived: nextArchived } : c)));
      }
      void loadLiveChats(0, false);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengubah status arsip.');
    }
  };

  const handleTogglePin = async () => {
    if (!activeJID) return;
    const nextPinned = !activePinned;
    try {
      await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/pin`, {
        method: 'POST',
        body: JSON.stringify({ device_id: deviceId, pinned: nextPinned }),
      });
      setPinnedJids((prev) => {
        const next = { ...prev, [activeJID]: nextPinned };
        if (!nextPinned) delete next[activeJID];
        try {
          localStorage.setItem(`ping_pinned_${deviceId}`, JSON.stringify(next));
        } catch {
          // ignore storage errors
        }
        return next;
      });
      toast.success(nextPinned ? 'Chat disematkan.' : 'Sematan chat dilepas.');
      void loadLiveChats(0, false);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengubah status sematan.');
    }
  };

  const handleMemoryResetAction = async (mode: 'reset' | 'restore') => {
    if (resettingMemory) return;
    if (sourceMode === 'live' && (!activeJID || activeIsGroup)) return;
    if (sourceMode === 'sim' && !simConvId) return;
    setResettingMemory(true);
    try {
      const res = sourceMode === 'live'
        ? await apiFetch<{ memory_reset_at: string | null }>(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/memory-reset`, {
            method: 'POST',
            body: JSON.stringify({ device_id: deviceId, mode }),
          })
        : await apiFetch<{ memory_reset_at: string | null }>(`/api/v1/inbox/conversations/${simConvId}/memory-reset`, {
            method: 'POST',
            body: JSON.stringify({ mode }),
          });
      setActiveMemoryResetAt(res.memory_reset_at || null);
      if (mode === 'reset') {
        setPendingDraft(null);
        toast.success('Memori AI direset — AI mulai segar (chat tetap tersimpan & bisa dibaca ulang jika diminta).');
      } else {
        toast.success('Memori AI dipulihkan kembali.');
      }
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memperbarui memori AI.');
    } finally {
      setResettingMemory(false);
    }
  };

  const handleDiscardPendingDraft = async () => {
    if (!pendingDraft || discardingDraft) return;
    setDiscardingDraft(true);
    try {
      await apiFetch(`/api/v1/orders/${pendingDraft.id}/draft`, { method: 'DELETE' });
      setPendingDraft(null);
      toast.success('Draft calon order dibatalkan.');
      if (sourceMode === 'live' && activeJID) void loadLiveMessages(activeJID);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal membatalkan draft.');
    } finally {
      setDiscardingDraft(false);
    }
  };

  const handleCopyRevisionSummary = async (summary: string) => {
    try {
      await navigator.clipboard.writeText(summary);
      toast.success('Catatan revisi disalin.');
    } catch {
      toast.error('Gagal menyalin catatan revisi.');
    }
  };

  const reloadCurrentChatAndList = async () => {
    if (sourceMode === 'live') {
      void loadLiveChats(0, false);
      if (activeJID) void loadLiveMessages(activeJID);
    } else if (simConvId) {
      const r = await apiFetch<{ orders: OrderSum[]; revisions?: ConvRevisionItem[] }>(`/api/v1/inbox/conversations/${simConvId}/messages`);
      setActiveOrders(r.orders || []);
      setActiveRevisions(r.revisions || []);
      const cr = await apiFetch<{ items: SimConvItem[] }>('/api/v1/inbox/conversations');
      setSimConvs(cr.items || []);
    }
  };

  const handleDecideRevision = async (revId: string, decision: 'approve' | 'reject', reason = '') => {
    if (revBusyId) return;
    if (decision === 'reject' && !reason.trim()) {
      toast.error('Alasan penolakan wajib diisi.');
      return;
    }
    setRevBusyId(revId);
    try {
      await apiFetch(`/api/v1/revisions/${revId}/decide`, {
        method: 'POST',
        body: JSON.stringify({ decision, reason: reason.trim() }),
      });
      setRejectingRevId('');
      setRejectRevReason('');
      toast.success(decision === 'approve' ? 'Revisi di-ACC & label Revisi aktif.' : 'Revisi ditolak & alasan sudah dikirim ke klien.');
      await reloadCurrentChatAndList();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memproses keputusan revisi.');
    } finally {
      setRevBusyId('');
    }
  };

  const handleCompleteRevision = async (revId: string) => {
    if (revBusyId) return;
    setRevBusyId(revId);
    try {
      await apiFetch(`/api/v1/revisions/${revId}/complete`, { method: 'POST', body: '{}' });
      toast.success('Revisi ditandai selesai & label Revisi dilepas.');
      await reloadCurrentChatAndList();
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal menyelesaikan revisi.');
    } finally {
      setRevBusyId('');
    }
  };

  const handleToggleMute = async () => {
    if (!activeJID) return;
    const nextMuted = !activeMuted;
    try {
      await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/mute`, {
        method: 'POST',
        body: JSON.stringify({ device_id: deviceId, muted: nextMuted }),
      });
      setMutedJids((prev) => {
        const next = { ...prev, [activeJID]: nextMuted };
        if (!nextMuted) delete next[activeJID];
        try {
          localStorage.setItem(`ping_muted_${deviceId}`, JSON.stringify(next));
        } catch {
          // ignore storage errors
        }
        return next;
      });
      toast.success(nextMuted ? 'Chat dibisukan.' : 'Notifikasi chat diaktifkan kembali.');
      void loadLiveChats(0, false);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengubah status bisukan.');
    }
  };

  const handleCreateAIDraft = async () => {
    try {
      let cID = sourceMode === 'sim' ? simConvId : activeConvID;
      if (sourceMode === 'live') {
        if (activeIsGroup) {
          toast.error('AI selalu dinonaktifkan pada chat grup.');
          return;
        }
        const ens = await apiFetch<{ conversation_id: string }>(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/ensure-customer`, {
          method: 'POST', body: JSON.stringify({ name: activeChatName, device_id: deviceId }),
        });
        cID = ens.conversation_id;
        setActiveConvID(cID);
      }
      const lastInbound = [...liveMessages].reverse().find((m) => !m.is_from_me && m.content)?.content || '';
      await apiFetch(`/api/v1/inbox/conversations/${cID}/ai-draft`, {
        method: 'POST',
        body: JSON.stringify({ message_text: sourceMode === 'live' ? lastInbound : undefined, force_copilot: true }),
      });
      toast.success('Draf AI dibuat untuk Anda tinjau (tidak terkirim otomatis).');
      if (sourceMode === 'live') await loadLiveMessages(activeJID);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal membuat draf AI.');
    }
  };

  const handleApproveDraft = async (runId: string) => {
    if (!window.confirm('Kirim draf balasan ini ke WhatsApp sekarang?')) return;
    try {
      await apiFetch(`/api/v1/ai-runs/${runId}/approve`, {
        method: 'POST', body: JSON.stringify({ edited_reply: editedDraft, owner_approved: true }),
      });
      toast.success('Draf disetujui & dikirim.');
      if (sourceMode === 'live') await loadLiveMessages(activeJID);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengirim draf.');
    }
  };

  const handleCancelDraft = async (runId: string) => {
    await apiFetch(`/api/v1/ai-runs/${runId}/cancel`, { method: 'POST' });
    if (sourceMode === 'live') await loadLiveMessages(activeJID);
  };

  const handleSetAIMode = async (nextMode: 'manual' | 'copilot' | 'auto') => {
    try {
      let cID = sourceMode === 'sim' ? simConvId : activeConvID;
      if (sourceMode === 'live') {
        if (activeIsGroup) {
          toast.error('AI selalu dinonaktifkan pada chat grup.');
          return;
        }
        if (!cID) {
          const ens = await apiFetch<{ customer_id: string; conversation_id: string }>(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/ensure-customer`, {
            method: 'POST', body: JSON.stringify({ name: activeChatName, device_id: deviceId }),
          });
          cID = ens.conversation_id;
          setActiveCustomerID(ens.customer_id);
          setActiveConvID(cID);
        }
      }
      await apiFetch(`/api/v1/inbox/conversations/${cID}`, {
        method: 'PATCH',
        body: JSON.stringify({ ai_mode: nextMode }),
      });
      setActiveAIMode(nextMode);
      setLiveChats((prev) => prev.map((c) => (c.jid === activeJID ? { ...c, ai_mode: nextMode } : c)));
      toast.info(nextMode === 'manual' ? 'Chat diambil alih ke mode Manual — AI berhenti membalas.' : `Mode AI diubah ke ${nextMode.toUpperCase()}.`);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal mengubah mode AI.');
    }
  };

  const handleCreateOrderForChat = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      let custID = activeCustomerID;
      if (!custID && sourceMode === 'live') {
        const ens = await apiFetch<{ customer_id: string }>(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/ensure-customer`, {
          method: 'POST', body: JSON.stringify({ name: activeChatName, device_id: deviceId }),
        });
        custID = ens.customer_id;
        setActiveCustomerID(custID);
      }
      const pVal = Number(orderPrice);
      const created = await apiFetch<{
        id: string;
        order_code: string;
        payment_status: string;
        invoice_id?: string;
        invoice_code?: string;
        invoice_amount?: number;
      }>('/api/v1/orders', {
        method: 'POST',
        body: JSON.stringify({
          customer_id: custID,
          service_id: orderServiceId || undefined,
          title: orderTitle.trim() || 'Pesanan Baru',
          scope: orderScope.trim(),
          custom_total: Number.isFinite(pVal) && pVal > 0 ? Math.round(pVal) : undefined,
          dp_percent: orderInitPay === 'paid_full' ? 100 : (Number(orderDP) || 30),
          discount_amount: Number(orderDiscount) || 0,
          referral_code: orderRefCode.trim() || undefined,
          repeat_from_order_id: orderRepeatFrom || undefined,
          auto_accept: true,
          auto_create_invoice: true,
          initial_payment_status: orderInitPay,
        }),
      });
      const shouldSendQRISNow = orderAutoSendQRIS && sourceMode === 'live' && orderInitPay === 'unpaid' && qrisActive && Boolean(created.invoice_id);
      setOrderFormOpen(false);
      setOrderTitle(''); setOrderScope(''); setOrderDiscount('0'); setOrderRefCode(''); setOrderRepeatFrom(''); setOrderInitPay('unpaid'); setOrderAutoSendQRIS(false);
      setExpandedOrderId(created.id);
      if (shouldSendQRISNow && created.invoice_id) {
        try {
          await apiFetch(`/api/v1/orders/${created.id}/invoices/${created.invoice_id}/send-wa`, {
            method: 'POST',
            body: JSON.stringify({ send_qris: true, device_id: deviceId }),
          });
          toast.success(`Pesanan ${created.order_code} dibuat & QRIS ${formatRupiah(created.invoice_amount || 0)} langsung terkirim ke WA!`);
        } catch (sendErr) {
          toast.error(`Pesanan ${created.order_code} dibuat, tetapi gagal kirim QRIS: ${sendErr instanceof ApiError ? sendErr.message : 'kesalahan gateway'}`);
        }
      } else {
        toast.success(`Pesanan ${created.order_code} (${created.payment_status === 'unpaid' ? 'invoice siap dikirim' : 'aktif'}) berhasil dibuat.`);
      }
      if (sourceMode === 'live') await loadLiveMessages(activeJID);
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membuat pesanan.');
    }
  };

  return (
    <div
      data-inbox-mobile-layer={isMobile ? mobileLayer : undefined}
      className="mx-auto flex h-full min-h-0 w-full max-w-[1460px] flex-col gap-2 overflow-hidden"
    >
      {/* Top Bar: Session Picker (40%) + Compact Auto-AI Control (60%) */}
      <div className="grid shrink-0 grid-cols-10 items-center gap-2 lg:flex lg:justify-between">
        <div className="col-span-4 min-w-0 lg:w-auto">
          {sourceMode === 'live' && devices.length > 0 ? (
            <div ref={sessionDropdownRef} className="relative">
              <button
                type="button"
                aria-haspopup="listbox"
                aria-expanded={sessionDropdownOpen}
                aria-label="Pilih sesi WhatsApp"
                onClick={() => setSessionDropdownOpen((o) => !o)}
                className="pop-btn pop-focus inline-flex h-9 w-full items-center justify-between gap-1.5 rounded-[12px] bg-paper px-2.5 text-xs font-black lg:w-auto lg:min-w-[190px] lg:px-3"
              >
                <span className="flex min-w-0 items-center gap-1.5">
                  <span
                    className={cn(
                      'h-2.5 w-2.5 shrink-0 rounded-full border border-ink',
                      activeDevice?.state === 'logged_in' ? 'bg-[#16A34A]' : 'bg-danger'
                    )}
                  />
                  <span className="truncate">{activeDevice?.display_name || deviceId}</span>
                </span>
                <ChevronDown
                  className={cn('h-3.5 w-3.5 shrink-0 transition-transform', sessionDropdownOpen && 'rotate-180')}
                  strokeWidth={2.5}
                />
              </button>

              {sessionDropdownOpen && (
                <div
                  role="listbox"
                  aria-label="Daftar sesi WhatsApp"
                  className="pop-card absolute left-0 z-50 mt-1.5 min-w-[230px] p-1.5"
                >
                  {devices.map((d) => {
                    const online = d.state === 'logged_in';
                    const selected = d.id === deviceId;
                    return (
                      <button
                        key={d.id}
                        type="button"
                        role="option"
                        aria-selected={selected}
                        onClick={() => {
                          setDeviceId(d.id);
                          saveLastInboxDeviceId(d.id);
                          setActiveJID('');
                          setActiveArchived(false);
                          setSessionDropdownOpen(false);
                          if (isMobile) setMobileLayer(0);
                        }}
                        className={cn(
                          'flex w-full items-center justify-between gap-2.5 rounded-[10px] border-2 px-2.5 py-2 text-left transition-colors',
                          selected
                            ? 'border-ink bg-mint-soft'
                            : 'border-transparent hover:border-ink/30 hover:bg-paper-muted'
                        )}
                      >
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            className={cn(
                              'h-2.5 w-2.5 shrink-0 rounded-full border border-ink',
                              online ? 'bg-[#16A34A]' : 'bg-danger'
                            )}
                          />
                          <div className="min-w-0">
                            <div className="truncate text-xs font-black text-ink">{d.display_name || d.id}</div>
                            {d.phone_number && (
                              <div className="truncate text-[10px] font-bold text-ink/65">{d.phone_number}</div>
                            )}
                          </div>
                        </div>
                        <span
                          className={cn(
                            'shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                            online ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                          )}
                        >
                          {online ? 'Aktif' : 'Terputus'}
                        </span>
                      </button>
                    );
                  })}
                </div>
              )}
            </div>
          ) : (
            <span className="inline-flex h-9 w-full items-center justify-center rounded-[12px] border-2 border-ink bg-paper px-2.5 text-xs font-black">
              {sourceMode === 'live' ? 'Sesi WA' : 'Simulasi'}
            </span>
          )}
        </div>

        <div className="col-span-6 min-w-0 lg:w-auto">
          {user?.role === 'owner' && sourceMode === 'live' && deviceId ? (
            <button
              type="button"
              disabled={togglingSessionAutoAI}
              onClick={() => void handleToggleSessionAutoAI()}
              title={
                sessionAutoAI
                  ? 'Klik untuk menonaktifkan Auto AI pada semua chat personal di sesi ini (grup selalu nonaktif)'
                  : 'Klik untuk mengaktifkan Auto AI pada semua chat personal di sesi ini (grup tetap nonaktif)'
              }
              className={cn(
                'pop-btn inline-flex h-9 w-full items-center justify-center gap-1.5 rounded-[12px] px-2.5 text-[11px] font-black transition-colors disabled:opacity-60 lg:w-auto lg:rounded-full lg:px-4',
                sessionAutoAI
                  ? 'bg-mint text-ink hover:bg-mint-soft'
                  : 'bg-paper text-ink hover:bg-lemon'
              )}
            >
              {sessionAutoAI ? (
                <Bot className="h-3.5 w-3.5 shrink-0" />
              ) : (
                <ShieldCheck className="h-3.5 w-3.5 shrink-0" />
              )}
              <span className="truncate">
                {togglingSessionAutoAI
                  ? 'Memperbarui…'
                  : sessionAutoAI
                    ? 'Auto AI Sesi: AKTIF'
                    : 'Aktifkan Auto AI'}
              </span>
            </button>
          ) : (
            <div
              className={cn(
                'inline-flex h-9 w-full items-center justify-center gap-1.5 rounded-[12px] border-2 border-ink px-2.5 text-[11px] font-black lg:w-auto lg:rounded-full lg:px-3.5',
                sessionAutoAI ? 'bg-mint text-ink' : 'bg-success-bg text-success'
              )}
            >
              {sessionAutoAI ? <Bot className="h-3.5 w-3.5 shrink-0" /> : <ShieldCheck className="h-3.5 w-3.5 shrink-0" />}
              <span className="truncate">{sessionAutoAI ? 'Auto AI: AKTIF' : 'AI: Manual (Aman)'}</span>
            </div>
          )}
        </div>
      </div>

      {/* 3-Panel Mint Pop Inbox (Desktop: 3 columns, Mobile: 3-layer slide-over stack) */}
      <div className="relative flex min-h-0 flex-1 flex-col overflow-hidden lg:grid lg:grid-cols-12 lg:gap-3.5">
        {/* Panel 1: Chat List (Layer 0) */}
        <section
          style={panel1MobileStyle}
          className="pop-card flex min-h-0 flex-1 flex-col overflow-hidden lg:col-span-3 lg:h-full"
        >
          <div className="border-b-2 border-ink bg-paper p-3">
            <div className="flex items-center justify-between gap-2">
              <h1 className="truncate text-lg font-black">{sourceMode === 'live' ? 'Chat WhatsApp' : 'Inbox Simulasi'}</h1>
              {sourceMode === 'live' && (
                <button
                  type="button"
                  aria-expanded={searchPanelOpen}
                  aria-label="Cari dan filter chat"
                  title="Cari & filter chat"
                  onClick={() => {
                    setSearchPanelOpen((v) => {
                      const next = !v;
                      if (next) {
                        window.setTimeout(() => liveSearchInputRef.current?.focus(), 60);
                      }
                      return next;
                    });
                  }}
                  className={cn(
                    'pop-btn relative flex h-8 w-8 shrink-0 items-center justify-center rounded-[10px]',
                    searchPanelOpen ? 'bg-mint' : 'bg-paper-muted hover:bg-lemon-soft'
                  )}
                >
                  <Search className="h-4 w-4" strokeWidth={2.5} />
                  {(liveSearch.trim() !== '' || liveFilter !== 'all') && !searchPanelOpen && (
                    <span className="absolute -right-1 -top-1 h-2.5 w-2.5 rounded-full border border-ink bg-lemon" />
                  )}
                </button>
              )}
            </div>
            {sourceMode === 'live' && searchPanelOpen && (
              <div className="mt-2.5 space-y-2 border-t border-ink/15 pt-2.5">
                <div className="relative">
                  <Search className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/60" />
                  <input
                    ref={liveSearchInputRef}
                    value={liveSearch}
                    onChange={(e) => setLiveSearch(e.target.value)}
                    placeholder="Cari nama atau nomor…"
                    className="pop-focus h-9 w-full rounded-[10px] border-2 border-ink bg-paper pl-8 pr-8 text-xs font-bold"
                  />
                  {liveSearch && (
                    <button
                      type="button"
                      aria-label="Hapus pencarian"
                      onClick={() => setLiveSearch('')}
                      className="absolute right-2 top-1/2 -translate-y-1/2 rounded p-0.5 text-ink/60 hover:text-ink"
                    >
                      <X className="h-3.5 w-3.5" />
                    </button>
                  )}
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {([['all', 'Semua'], ['dm', 'Personal'], ['group', 'Grup'], ['archived', 'Arsip']] as const).map(([k, lbl]) => (
                    <button
                      key={k}
                      type="button"
                      onClick={() => setLiveFilter(k)}
                      className={cn('flex-auto justify-center rounded-full border border-ink px-2.5 py-1 text-center text-[10px] font-black', liveFilter === k ? 'bg-mint' : 'bg-paper-muted')}
                    >
                      {lbl}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </div>

          <div className="no-scrollbar flex-1 divide-y divide-warm-line overflow-y-auto p-2">
            {sourceMode === 'live' ? (
              <>
                {liveChats.map((c) => {
                  const phoneStr = formatChatListPhone(c.jid, c.is_group);
                  const modeBadgeClass = c.is_group
                    ? 'bg-lilac-soft text-ink'
                    : c.ai_mode === 'auto'
                      ? 'bg-mint text-ink'
                      : c.ai_mode === 'copilot'
                        ? 'bg-lemon text-ink'
                        : 'bg-paper text-ink';
                  return (
                    <button
                      key={c.jid}
                      type="button"
                      onClick={() => {
                        setActiveJID(c.jid);
                        setActiveChatName(c.name);
                        setActiveArchived(Boolean(c.archived));
                        setReplyTo(null);
                        setEditTarget(null);
                        if (isMobile) openMobileLayer(1);
                      }}
                      className={cn(
                        'flex w-full items-center gap-2.5 rounded-[12px] p-2.5 text-left transition-colors',
                        activeJID === c.jid ? 'border-2 border-ink bg-mint-soft' : 'border-2 border-transparent hover:bg-paper-muted'
                      )}
                    >
                      <div className="relative shrink-0 pb-1.5">
                        <CartoonAvatar seed={c.name} name={c.name} size={40} />
                        <span
                          className={cn(
                            'absolute bottom-0 left-1/2 -translate-x-1/2 whitespace-nowrap rounded-full border-[1.5px] border-ink px-1.5 py-[1px] text-[8px] font-black uppercase leading-none shadow-[0_1px_0_#141414]',
                            modeBadgeClass
                          )}
                        >
                          {c.is_group ? 'GRUP' : c.ai_mode}
                        </span>
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-1">
                          <span className="truncate text-sm font-black">{c.name}</span>
                          <span className="shrink-0 text-[10px] font-bold text-ink/60">{formatTimeID(c.last_message_time, timezone)}</span>
                        </div>
                        {!c.is_group && phoneStr && phoneStr !== c.name.trim() && (
                          <div className="truncate text-[10px] font-bold leading-tight text-ink/55">{phoneStr}</div>
                        )}
                        <div
                          className={cn(
                            'truncate text-[11px] font-semibold',
                            c.last_preview_is_reaction ? 'italic text-ink/85' : 'text-ink/70'
                          )}
                          title={c.last_message_preview || c.jid.split('@')[0]}
                        >
                          {c.last_message_preview || c.jid.split('@')[0]}
                        </div>
                        {(c.archived || c.active_orders_count > 0 || c.has_approved_revision) && (
                          <div className="mt-1 flex flex-wrap items-center gap-1">
                            {c.archived && (
                              <span className="rounded border border-ink bg-lemon-soft px-1 text-[9px] font-black">ARSIP</span>
                            )}
                            {c.active_orders_count > 0 && (
                              <span className="rounded border border-ink bg-lemon px-1 text-[9px] font-black">{c.active_orders_count} order</span>
                            )}
                            {c.has_approved_revision && (
                              <span className="rounded border border-ink bg-purple-600 px-1.5 text-[9px] font-black text-white">Revisi</span>
                            )}
                          </div>
                        )}
                      </div>
                    </button>
                  );
                })}
                {hasMore && (
                  <button
                    type="button"
                    disabled={loadingChats}
                    onClick={() => loadLiveChats(liveOffset, true)}
                    className="pop-btn mt-2 w-full bg-paper-muted py-1.5 text-xs"
                  >
                    {loadingChats ? 'Memuat…' : 'Muat Lebih Banyak'}
                  </button>
                )}
              </>
            ) : (
              simConvs.map((c) => {
                const modeBadgeClass =
                  c.ai_mode === 'auto'
                    ? 'bg-mint text-ink'
                    : c.ai_mode === 'copilot'
                      ? 'bg-lemon text-ink'
                      : 'bg-paper text-ink';
                return (
                  <button
                    key={c.id}
                    type="button"
                    onClick={() => {
                      setSimConvId(c.id);
                      if (isMobile) openMobileLayer(1);
                    }}
                    className={cn(
                      'flex w-full items-center gap-2.5 rounded-[12px] p-2.5 text-left',
                      simConvId === c.id ? 'border-2 border-ink bg-mint-soft' : 'border-2 border-transparent hover:bg-paper-muted'
                    )}
                  >
                    <div className="relative shrink-0 pb-1.5">
                      <CartoonAvatar seed={c.avatar_seed} name={c.customer_name} size={40} />
                      <span
                        className={cn(
                          'absolute bottom-0 left-1/2 -translate-x-1/2 whitespace-nowrap rounded-full border-[1.5px] border-ink px-1.5 py-[1px] text-[8px] font-black uppercase leading-none shadow-[0_1px_0_#141414]',
                          modeBadgeClass
                        )}
                      >
                        {c.ai_mode}
                      </span>
                    </div>
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-sm font-black">{c.customer_name}</div>
                      {c.customer_phone && c.customer_phone.trim() !== c.customer_name.trim() && (
                        <div className="truncate text-[10px] font-bold leading-tight text-ink/55">{c.customer_phone}</div>
                      )}
                      <div className="truncate text-xs text-ink/70">{c.last_message_preview}</div>
                      {c.has_approved_revision && (
                        <div className="mt-1">
                          <span className="rounded border border-ink bg-purple-600 px-1.5 text-[9px] font-black text-white">Revisi</span>
                        </div>
                      )}
                    </div>
                  </button>
                );
              })
            )}
          </div>
        </section>

        {/* Mobile Layer 1 Backdrop */}
        {isMobile && mobileLayer >= 1 && (
          <div
            aria-hidden="true"
            onClick={() => {
              if (mobileLayer === 1) stepMobileBack();
            }}
            style={{
              opacity:
                mobileLayer === 1 && chatSwipe.isDragging
                  ? Math.max(0, 1 - chatSwipe.dragX / mobileViewportW)
                  : 1,
              transition: chatSwipe.isDragging ? 'none' : 'opacity 280ms ease',
            }}
            className="fixed inset-0 z-[54] bg-ink/35 lg:hidden"
          />
        )}

        {/* Panel 2: Thread (Layer 1 full-screen slide-over on mobile) */}
        <section
          style={panel2MobileStyle}
          aria-hidden={isMobile && mobileLayer === 0 ? true : undefined}
          {...(isMobile && mobileLayer === 1 ? chatSwipe.handlers : {})}
          className={cn(
            'fixed inset-0 z-[55] flex h-[100dvh] min-h-0 touch-pan-y flex-col overflow-hidden bg-paper shadow-[-8px_0_24px_rgba(20,20,20,0.2)]',
            'lg:static lg:inset-auto lg:z-auto lg:col-span-5 lg:h-full lg:touch-auto lg:rounded-[16px] lg:border-2 lg:border-ink lg:shadow-pop',
            isMobile && mobileLayer === 0 && 'pointer-events-none invisible'
          )}
        >
          {/* Mobile Header: floating mint rounded bar matching main navbar (← Name | AI Mode | (!) Orders | ⋮ Menu) */}
          <div className="absolute left-2.5 right-2.5 top-[calc(0.5rem+env(safe-area-inset-top))] z-30 flex h-[60px] items-center justify-between gap-1.5 rounded-[18px] border-2 border-ink bg-mint px-2.5 shadow-pop lg:hidden">
            <div className="flex min-w-0 flex-1 items-center gap-2">
              <button
                type="button"
                onClick={stepMobileBack}
                aria-label="Kembali ke daftar chat"
                className="pop-btn flex h-9 w-9 shrink-0 items-center justify-center bg-paper"
              >
                <ArrowLeft className="h-4 w-4" strokeWidth={2.6} />
              </button>
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-black leading-tight text-ink">
                  {sourceMode === 'live' ? (activeChatName || 'Pilih chat') : 'Thread Simulasi'}
                </div>
                <div className="truncate text-[10px] font-bold leading-tight text-ink/60">
                  {sourceMode === 'live' ? activeJID.split('@')[0] : 'Mode simulasi'}
                </div>
              </div>
            </div>

            <div className="flex shrink-0 items-center gap-1.5">
              {((sourceMode === 'live' && activeJID && !activeIsGroup) || (sourceMode === 'sim' && simConvId)) && (
                <PopSelect
                  ariaLabel="Mode AI percakapan"
                  value={activeAIMode}
                  onChange={(v) => void handleSetAIMode(v as 'manual' | 'copilot' | 'auto')}
                  size="sm"
                  align="right"
                  className="w-[84px]"
                  buttonClassName="h-9 rounded-[8px] px-2 text-[11px]"
                  options={[
                    { value: 'manual', label: 'Manual' },
                    { value: 'copilot', label: 'Copilot' },
                    { value: 'auto', label: 'Auto' },
                  ]}
                />
              )}

              {((sourceMode === 'live' && activeJID && !activeIsGroup) || (sourceMode === 'sim' && simConvId)) && (
                <button
                  type="button"
                  onClick={() => openMobileLayer(2)}
                  aria-label="Buka Manajemen Pesanan & Asisten AI"
                  title="Manajemen Pesanan & Asisten AI"
                  className="pop-btn relative flex h-9 w-9 shrink-0 items-center justify-center bg-lemon text-ink"
                >
                  <CircleAlert className="h-4 w-4" strokeWidth={2.6} />
                  {mobileHasRevisionBadge ? (
                    <span className="absolute -right-1 -top-1 h-3 w-3 rounded-full border border-ink bg-purple-600" />
                  ) : mobileActiveOrderCount > 0 ? (
                    <span className="absolute -right-1 -top-1 flex h-4 min-w-[16px] items-center justify-center rounded-full border border-ink bg-mint px-1 text-[9px] font-black leading-none text-ink">
                      {mobileActiveOrderCount}
                    </span>
                  ) : null}
                </button>
              )}

              <div ref={mobileMoreRef} className="relative">
                <button
                  type="button"
                  aria-label="Menu lainnya"
                  aria-expanded={mobileMoreOpen}
                  onClick={() => setMobileMoreOpen((v) => !v)}
                  className="pop-btn flex h-9 w-9 shrink-0 items-center justify-center bg-paper text-ink"
                >
                  <MoreVertical className="h-4 w-4" strokeWidth={2.6} />
                </button>
                {mobileMoreOpen && (
                  <div className="pop-card absolute right-0 top-[56px] z-50 w-52 space-y-1 p-1.5 shadow-pop">
                    {sourceMode === 'live' && activeJID && (
                      <>
                        <button
                          type="button"
                          onClick={() => { setMobileMoreOpen(false); void handleTogglePin(); }}
                          className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-2 text-left text-xs font-black hover:bg-paper-muted"
                        >
                          {activePinned ? <PinOff className="h-4 w-4" /> : <Pin className="h-4 w-4" />}
                          {activePinned ? 'Lepas Sematan' : 'Sematkan Chat'}
                        </button>
                        {!activeIsGroup && (
                          <button
                            type="button"
                            disabled={resettingMemory}
                            onClick={() => { setMobileMoreOpen(false); void handleMemoryResetAction('reset'); }}
                            className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-2 text-left text-xs font-black hover:bg-lemon-soft disabled:opacity-50"
                          >
                            <Brain className="h-4 w-4" />
                            Reset Memori AI
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => { setMobileMoreOpen(false); void handleToggleArchive(); }}
                          className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-2 text-left text-xs font-black hover:bg-paper-muted"
                        >
                          {activeArchived ? <ArchiveRestore className="h-4 w-4" /> : <Archive className="h-4 w-4" />}
                          {activeArchived ? 'Buka Arsip' : 'Arsipkan Chat'}
                        </button>
                        <button
                          type="button"
                          onClick={() => { setMobileMoreOpen(false); void handleToggleMute(); }}
                          className="flex w-full items-center gap-2 rounded-[8px] px-2.5 py-2 text-left text-xs font-black hover:bg-paper-muted"
                        >
                          {activeMuted ? <Volume2 className="h-4 w-4" /> : <VolumeX className="h-4 w-4" />}
                          {activeMuted ? 'Bunyikan Chat' : 'Bisukan Chat'}
                        </button>
                      </>
                    )}
                    {!(sourceMode === 'live' && activeIsGroup) && (
                      <>
                        {activeAIMode !== 'manual' && (
                          <button
                            type="button"
                            onClick={() => { setMobileMoreOpen(false); void handleSetAIMode('manual'); }}
                            className="flex w-full items-center gap-2 rounded-[8px] bg-lemon-soft px-2.5 py-2 text-left text-xs font-black hover:bg-lemon"
                          >
                            <Hand className="h-4 w-4" />
                            Ambil Alih Chat
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => { setMobileMoreOpen(false); void handleCreateAIDraft(); }}
                          className="flex w-full items-center gap-2 rounded-[8px] bg-lilac/60 px-2.5 py-2 text-left text-xs font-black hover:bg-lilac"
                        >
                          <Sparkles className="h-4 w-4" />
                          Buat Draf AI
                        </button>
                      </>
                    )}
                  </div>
                )}
              </div>
            </div>
          </div>

          {/* Desktop Header: unchanged */}
          <div className="hidden shrink-0 flex-wrap items-center justify-between gap-2 border-b-2 border-ink bg-paper-muted px-4 py-2.5 lg:flex">
            <div className="min-w-0">
              <div className="truncate text-sm font-black">{sourceMode === 'live' ? (activeChatName || 'Pilih chat') : 'Thread Simulasi'}</div>
              <div className="truncate text-[11px] font-bold text-ink/65">{sourceMode === 'live' ? activeJID : 'Mode simulasi PostgreSQL'}</div>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {sourceMode === 'live' && activeJID && (
                <>
                  <button
                    type="button"
                    aria-pressed={activePinned}
                    title={activePinned ? 'Lepas sematan' : 'Sematkan chat'}
                    onClick={handleTogglePin}
                    className={cn(
                      'pop-btn flex h-8 w-8 items-center justify-center',
                      activePinned ? 'bg-mint' : 'bg-paper'
                    )}
                  >
                    {activePinned ? <PinOff className="h-3.5 w-3.5" /> : <Pin className="h-3.5 w-3.5" />}
                  </button>
                  {!activeIsGroup && (
                    <button
                      type="button"
                      disabled={resettingMemory}
                      aria-pressed={Boolean(activeMemoryResetAt)}
                      title="Reset Memori AI (mulai obrolan segar, riwayat tetap aman & bisa dibaca ulang jika diminta)"
                      onClick={() => void handleMemoryResetAction('reset')}
                      className={cn(
                        'pop-btn flex h-8 w-8 items-center justify-center disabled:opacity-50',
                        activeMemoryResetAt ? 'bg-lemon' : 'bg-paper'
                      )}
                    >
                      <Brain className="h-3.5 w-3.5" />
                    </button>
                  )}
                  <button
                    type="button"
                    aria-pressed={activeArchived}
                    title={activeArchived ? 'Buka arsip chat' : 'Arsipkan chat'}
                    onClick={handleToggleArchive}
                    className={cn(
                      'pop-btn flex h-8 w-8 items-center justify-center',
                      activeArchived ? 'bg-lemon' : 'bg-paper'
                    )}
                  >
                    {activeArchived ? <ArchiveRestore className="h-3.5 w-3.5" /> : <Archive className="h-3.5 w-3.5" />}
                  </button>
                  <button
                    type="button"
                    aria-pressed={activeMuted}
                    title={activeMuted ? 'Bunyikan chat' : 'Bisukan chat'}
                    onClick={handleToggleMute}
                    className={cn(
                      'pop-btn flex h-8 w-8 items-center justify-center',
                      activeMuted ? 'bg-lilac' : 'bg-paper'
                    )}
                  >
                    {activeMuted ? <Volume2 className="h-3.5 w-3.5" /> : <VolumeX className="h-3.5 w-3.5" />}
                  </button>
                </>
              )}
              {activeJID && !(sourceMode === 'live' && activeIsGroup) && (
                <>
                  <PopSelect
                    ariaLabel="Mode AI percakapan"
                    value={activeAIMode}
                    onChange={(v) => void handleSetAIMode(v as 'manual' | 'copilot' | 'auto')}
                    size="sm"
                    align="right"
                    className="w-[106px]"
                    buttonClassName="rounded-[8px] text-[11px]"
                    options={[
                      { value: 'manual', label: 'Manual' },
                      { value: 'copilot', label: 'Copilot' },
                      { value: 'auto', label: 'Otomatis' },
                    ]}
                  />
                  {activeAIMode !== 'manual' && (
                    <button
                      type="button"
                      onClick={() => void handleSetAIMode('manual')}
                      title="Ambil alih chat & hentikan AI"
                      className="pop-btn inline-flex h-8 items-center gap-1 bg-lemon px-2 text-[11px]"
                    >
                      <Hand className="h-3.5 w-3.5" /> Ambil Alih
                    </button>
                  )}
                </>
              )}
              <button
                type="button"
                disabled={sourceMode === 'live' && activeIsGroup}
                onClick={handleCreateAIDraft}
                className="pop-btn inline-flex h-8 items-center gap-1 bg-lilac px-2.5 text-[11px] disabled:opacity-50"
              >
                <Sparkles className="h-3.5 w-3.5" />
                {sourceMode === 'live' && activeIsGroup ? 'AI Nonaktif (Grup)' : 'Buat Draf AI'}
              </button>
            </div>
          </div>

          {activeMemoryResetAt && !(sourceMode === 'live' && activeIsGroup) && (
            <div className="hidden shrink-0 items-center justify-between gap-2 border-b-2 border-ink bg-lemon-soft px-3.5 py-1.5 text-[11px] font-bold text-ink lg:flex">
              <div className="flex min-w-0 items-center gap-1.5">
                <Brain className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate">
                  Memori AI direset ({formatTimeID(activeMemoryResetAt)}) · mulai segar, tetap bisa baca ulang jika diminta
                </span>
              </div>
              <button
                type="button"
                disabled={resettingMemory}
                onClick={() => void handleMemoryResetAction('restore')}
                className="pop-btn inline-flex shrink-0 items-center gap-1 bg-paper px-2 py-0.5 text-[10px] font-black disabled:opacity-50"
              >
                <RotateCcw className="h-3 w-3" /> Pulihkan Memori
              </button>
            </div>
          )}

          <div className="relative flex min-h-0 flex-1 flex-col">
            {floatingDateLabel && (
              <div
                aria-hidden="true"
                className={cn(
                  'pointer-events-none absolute left-1/2 top-[calc(4.85rem+env(safe-area-inset-top))] z-20 -translate-x-1/2 transition-opacity duration-200 lg:top-2.5',
                  floatingDateVisible ? 'opacity-100' : 'opacity-0'
                )}
              >
                <span className="inline-block rounded-full border-2 border-ink bg-paper/95 px-3 py-0.5 text-[11px] font-black text-ink shadow-pop-sm backdrop-blur-[2px]">
                  {floatingDateLabel}
                </span>
              </div>
            )}
            <div
              ref={threadScrollRef}
              onScroll={handleThreadScroll}
              className="no-scrollbar flex-1 space-y-2.5 overflow-y-auto bg-paper px-3 pb-4 pt-[calc(5.15rem+env(safe-area-inset-top))] lg:p-4"
            >
            {activeMemoryResetAt && !(sourceMode === 'live' && activeIsGroup) && (
              <div className="flex items-center justify-between gap-2 rounded-[12px] border-2 border-ink bg-lemon-soft px-3 py-1.5 text-[11px] font-bold text-ink shadow-pop-sm lg:hidden">
                <div className="flex min-w-0 items-center gap-1.5">
                  <Brain className="h-3.5 w-3.5 shrink-0" />
                  <span className="truncate">
                    Memori AI direset ({formatTimeID(activeMemoryResetAt)})
                  </span>
                </div>
                <button
                  type="button"
                  disabled={resettingMemory}
                  onClick={() => void handleMemoryResetAction('restore')}
                  className="pop-btn inline-flex shrink-0 items-center gap-1 bg-paper px-2 py-0.5 text-[10px] font-black disabled:opacity-50"
                >
                  <RotateCcw className="h-3 w-3" /> Pulihkan
                </button>
              </div>
            )}
            {sourceMode === 'live' ? (
              liveMessages.length === 0 ? (
                <div className="flex h-full items-center justify-center text-sm font-bold text-ink/60">Belum ada pesan tersimpan pada chat ini.</div>
              ) : (
                liveMessages.map((m, idx) => {
                  const dateKey = getDateKeyInTZ(m.timestamp, timezone);
                  const prevDateKey = idx > 0 ? getDateKeyInTZ(liveMessages[idx - 1].timestamp, timezone) : '';
                  const showDateDivider = Boolean(dateKey && dateKey !== prevDateKey);
                  const dateLabel = formatChatDateDivider(m.timestamp, timezone);
                  const isSticker = m.media_type === 'sticker' && !failedMediaIds[m.id];
                  const isInlineImage = m.media_type === 'image' && !failedMediaIds[m.id];
                  const isStickerOnly = isSticker && !m.content;
                  const reactions = m.reactions || [];
                  const myReaction = reactions.find((rx) => rx.is_from_me)?.emoji || '';
                  const groupedReactions = Array.from(
                    reactions.reduce((acc, rx) => {
                      const prev = acc.get(rx.emoji) || { emoji: rx.emoji, count: 0, mine: false, names: [] as string[] };
                      prev.count += 1;
                      if (rx.is_from_me) prev.mine = true;
                      prev.names.push(rx.is_from_me ? 'Anda' : rx.sender_name || 'Klien');
                      acc.set(rx.emoji, prev);
                      return acc;
                    }, new Map<string, { emoji: string; count: number; mine: boolean; names: string[] }>())
                  ).map(([, v]) => v);

                  return (
                    <Fragment key={m.id}>
                      {showDateDivider && (
                        <div data-date-divider={dateLabel} className="my-2 flex justify-center">
                          <span className="rounded-full border-2 border-ink bg-paper-muted px-3 py-0.5 text-[11px] font-black text-ink shadow-pop-sm">
                            {dateLabel}
                          </span>
                        </div>
                      )}
                      <div
                        ref={(el) => {
                          msgNodeRefs.current[m.id] = el;
                        }}
                        data-msg-date={dateLabel}
                        className={cn(
                          'group flex flex-col rounded-[14px] transition-colors',
                          m.is_from_me ? 'items-end' : 'items-start'
                        )}
                      >
                      {isStickerOnly ? (
                        <div
                          className={cn(
                            'relative flex flex-col items-end rounded-[14px] p-1 transition-all',
                            highlightedMsgId === m.id && 'bg-lemon-soft ring-2 ring-ink'
                          )}
                        >
                          {!m.is_from_me && m.sender_display_name && (
                            <div className="mb-0.5 self-start text-[10px] font-black text-ink/70">{m.sender_display_name}</div>
                          )}
                          {m.quoted_message && (
                            <button
                              type="button"
                              onClick={() => jumpToMessage(m.quoted_message!.id)}
                              className="mb-1 flex w-full max-w-[240px] items-center gap-2 rounded-[9px] border border-ink/40 border-l-4 border-l-ink bg-paper px-2 py-1.5 text-left transition-colors hover:bg-lemon-soft"
                            >
                              <div className="min-w-0 flex-1">
                                <div className="flex items-center gap-1 text-[10px] font-black text-ink">
                                  <Reply className="h-2.5 w-2.5 shrink-0" strokeWidth={2.6} />
                                  <span className="truncate">{m.quoted_message.sender_name || 'Pesan'}</span>
                                </div>
                                <div className="line-clamp-2 text-[11px] font-semibold leading-snug text-ink/75">
                                  {formatQuotedPreviewText(m.quoted_message)}
                                </div>
                              </div>
                              {m.quoted_message.found && m.quoted_message.media_type === 'image' && (
                                <img
                                  src={inlineMediaUrl(m.quoted_message.id, 'image')}
                                  alt=""
                                  loading="lazy"
                                  className="h-[34px] w-[34px] shrink-0 rounded-[6px] border border-ink/50 object-cover"
                                />
                              )}
                            </button>
                          )}
                          <img
                            src={inlineMediaUrl(m.id, 'sticker')}
                            alt="Stiker WhatsApp"
                            loading="lazy"
                            decoding="async"
                            onLoad={() => autoScrollRef.current && scrollThreadToBottom('auto')}
                            onError={() => setFailedMediaIds((prev) => ({ ...prev, [m.id]: true }))}
                            className="h-32 w-32 object-contain drop-shadow-[2px_2px_0px_rgba(16,16,15,0.2)]"
                          />
                          <div className="mt-0.5 inline-flex items-center gap-1 rounded-full border border-ink/30 bg-paper px-2 py-0.5 text-[10px] font-bold text-ink/70">
                            <span>{formatTimeID(m.timestamp, timezone)}</span>
                            {m.is_from_me && <CheckCheck className="h-3 w-3" />}
                          </div>
                        </div>
                      ) : (
                        <div
                          className={cn(
                            'rounded-[14px] border-2 border-ink px-3 py-2 shadow-pop-sm transition-all',
                            isInlineImage ? 'w-[272px] max-w-[84%]' : 'max-w-[84%]',
                            m.is_from_me ? 'bg-mint-soft' : 'bg-paper-muted',
                            highlightedMsgId === m.id && '!bg-lemon-soft ring-2 ring-ink'
                          )}
                        >
                          {!m.is_from_me && m.sender_display_name && (
                            <div className="mb-1 text-[10px] font-black text-ink/70">{m.sender_display_name}</div>
                          )}

                          {m.quoted_message && (
                            <button
                              type="button"
                              onClick={() => jumpToMessage(m.quoted_message!.id)}
                              className={cn(
                                'mb-1.5 flex w-full items-center gap-2 rounded-[9px] border border-ink/35 border-l-4 border-l-ink px-2 py-1.5 text-left transition-colors hover:bg-lemon-soft',
                                m.is_from_me ? 'bg-paper/85' : 'bg-paper'
                              )}
                            >
                              <div className="min-w-0 flex-1">
                                <div className="flex items-center gap-1 text-[10px] font-black text-ink">
                                  <Reply className="h-2.5 w-2.5 shrink-0" strokeWidth={2.6} />
                                  <span className="truncate">{m.quoted_message.sender_name || 'Pesan'}</span>
                                </div>
                                <div className="line-clamp-2 text-[11px] font-semibold leading-snug text-ink/75">
                                  {formatQuotedPreviewText(m.quoted_message)}
                                </div>
                              </div>
                              {m.quoted_message.found && m.quoted_message.media_type === 'image' && (
                                <img
                                  src={inlineMediaUrl(m.quoted_message.id, 'image')}
                                  alt=""
                                  loading="lazy"
                                  className="h-[34px] w-[34px] shrink-0 rounded-[6px] border border-ink/50 object-cover"
                                />
                              )}
                            </button>
                          )}

                          {m.media_type && m.media_type !== 'call' && (
                            isSticker ? (
                              <div className="mb-1.5 flex justify-center">
                                <img
                                  src={inlineMediaUrl(m.id, 'sticker')}
                                  alt="Stiker WhatsApp"
                                  loading="lazy"
                                  decoding="async"
                                  onLoad={() => autoScrollRef.current && scrollThreadToBottom('auto')}
                                  onError={() => setFailedMediaIds((prev) => ({ ...prev, [m.id]: true }))}
                                  className="h-28 w-28 object-contain"
                                />
                              </div>
                            ) : isInlineImage ? (
                              <div className="relative mb-1.5 w-full overflow-hidden rounded-[10px] border-2 border-ink bg-white">
                                <button
                                  type="button"
                                  onClick={() =>
                                    setLightbox({
                                      url: inlineMediaUrl(m.id, 'image'),
                                      filename: m.filename,
                                      caption: m.content,
                                      msgId: m.id,
                                    })
                                  }
                                  className="block w-full cursor-zoom-in focus:outline-none"
                                  aria-label="Perbesar gambar"
                                >
                                  <img
                                    src={inlineMediaUrl(m.id, 'image')}
                                    alt={m.content || m.filename || 'Gambar WhatsApp'}
                                    loading="lazy"
                                    decoding="async"
                                    onLoad={() => autoScrollRef.current && scrollThreadToBottom('auto')}
                                    onError={() => setFailedMediaIds((prev) => ({ ...prev, [m.id]: true }))}
                                    className="block max-h-[340px] w-full object-contain"
                                  />
                                </button>
                                <button
                                  type="button"
                                  disabled={downloadingId === m.id}
                                  onClick={(e) => {
                                    e.stopPropagation();
                                    void handleDownloadMedia(m.id, m.filename);
                                  }}
                                  aria-label="Unduh gambar"
                                  title="Unduh gambar"
                                  className="pop-btn pop-focus absolute right-2 top-2 flex h-8 w-8 items-center justify-center rounded-[9px] bg-paper/95 text-ink hover:bg-lemon disabled:opacity-60"
                                >
                                  <Download className="h-3.5 w-3.5" strokeWidth={2.6} />
                                </button>
                              </div>
                            ) : (
                              <div className="mb-1.5 min-w-[210px] max-w-[320px]">
                                <FileAttachmentCard
                                  compact
                                  filename={m.filename || (m.media_type === 'sticker' ? 'Stiker WhatsApp.webp' : m.media_type === 'image' ? 'Gambar WhatsApp.jpg' : `Lampiran ${m.media_type}`)}
                                  mediaType={m.media_type}
                                  downloading={downloadingId === m.id}
                                  onDownload={() => void handleDownloadMedia(m.id, m.filename)}
                                />
                              </div>
                            )
                          )}

                          {m.media_type === 'call' && (
                            <div className="mb-1 rounded-lg border border-ink/30 bg-paper px-2 py-1 text-[10px] font-black uppercase text-ink/75">
                              📞 Panggilan WhatsApp
                            </div>
                          )}

                          {(m.content || !m.media_type) && (
                            <div className="break-words whitespace-pre-wrap text-sm font-semibold text-ink">{m.content || '(kosong)'}</div>
                          )}
                          <div className="mt-1 flex items-center justify-end gap-1.5 text-[10px] font-bold text-ink/60">
                            <span>{formatTimeID(m.timestamp, timezone)}</span>
                            {m.is_from_me && <CheckCheck className="h-3 w-3" />}
                          </div>
                        </div>
                      )}

                      {/* Persistent reaction pills tucked below bubble */}
                      {groupedReactions.length > 0 && (
                        <div className={cn('-mt-2 mb-0.5 z-10 flex flex-wrap gap-1 px-1.5', m.is_from_me ? 'justify-end' : 'justify-start')}>
                          {groupedReactions.map((gr) => (
                            <button
                              key={gr.emoji}
                              type="button"
                              title={gr.mine ? `${gr.names.join(', ')} (klik untuk hapus reaksi Anda)` : gr.names.join(', ')}
                              onClick={() => gr.mine ? void handleReaction(m, gr.emoji) : void handleReaction(m, gr.emoji)}
                              className={cn(
                                'inline-flex items-center gap-1 rounded-full border-2 border-ink px-2 py-0.5 text-[11px] font-black shadow-pop-sm transition-transform hover:scale-105',
                                gr.mine ? 'bg-lemon text-ink' : 'bg-paper text-ink'
                              )}
                            >
                              <span>{gr.emoji}</span>
                              {gr.count > 1 && <span className="text-[10px]">{gr.count}</span>}
                            </button>
                          ))}
                        </div>
                      )}

                      {/* Message action bar */}
                      <div className="mt-1 flex flex-wrap items-center gap-1 opacity-85 hover:opacity-100">
                        <button type="button" title="Balas" onClick={() => { setReplyTo(m); setEditTarget(null); }} className="rounded border border-ink/40 bg-paper px-1.5 py-0.5 text-[10px] font-bold hover:bg-lemon-soft">
                          <Reply className="inline h-3 w-3" />
                        </button>
                        <button
                          type="button"
                          title={myReaction ? `Reaksi Anda: ${myReaction} (ubah/hapus)` : 'Beri reaksi'}
                          onClick={() => {
                            setReactTargetId(reactTargetId === m.id ? null : m.id);
                            setCustomEmojiOpenId(null);
                            setCustomEmojiInput('');
                          }}
                          className={cn(
                            'inline-flex h-[22px] min-w-[24px] items-center justify-center rounded border px-1.5 py-0.5 text-[11px] font-black',
                            myReaction ? 'border-ink bg-lemon-soft' : 'border-ink/40 bg-paper hover:bg-lemon-soft'
                          )}
                        >
                          {myReaction ? myReaction : <SmilePlus className="h-3 w-3" />}
                        </button>
                        {m.is_from_me && !m.media_type && (
                          <>
                            <button type="button" title="Edit pesan" onClick={() => { setEditTarget(m); setComposer(m.content || ''); }} className="rounded border border-ink/40 bg-paper px-1.5 py-0.5 text-[10px] font-bold hover:bg-lilac-soft">
                              <Edit3 className="inline h-3 w-3" />
                            </button>
                            <button type="button" title="Tarik/Hapus" onClick={() => handleRevoke(m.id)} className="rounded border border-ink/40 bg-paper px-1.5 py-0.5 text-[10px] font-bold text-danger hover:bg-danger-bg">
                              <Trash2 className="inline h-3 w-3" />
                            </button>
                            {m.content && (
                              <button
                                type="button"
                                title="Koreksi balasan AI & simpan ke Pelatihan AI"
                                onClick={() => void openCorrectAIModal(m, idx)}
                                className="inline-flex items-center gap-1 rounded border border-ink/40 bg-lilac-soft px-1.5 py-0.5 text-[10px] font-black text-ink hover:bg-lilac"
                              >
                                <GraduationCap className="h-3 w-3" /> Koreksi AI
                              </button>
                            )}
                          </>
                        )}
                        {reactTargetId === m.id && (
                          <div className="flex flex-wrap items-center gap-1 rounded-full border-2 border-ink bg-paper px-2 py-0.5 shadow-pop-sm">
                            {QUICK_REACTIONS.map((em) => (
                              <button
                                key={em}
                                type="button"
                                title={myReaction === em ? `Hapus reaksi ${em}` : `Reaksi ${em}`}
                                onClick={() => void handleReaction(m, em)}
                                className={cn(
                                  'flex h-6 w-6 items-center justify-center rounded-full text-sm transition-transform hover:scale-125',
                                  myReaction === em && 'border border-ink bg-lemon'
                                )}
                              >
                                {em}
                              </button>
                            ))}
                            <button
                              type="button"
                              title="Emoji bebas lain"
                              onClick={() => setCustomEmojiOpenId(customEmojiOpenId === m.id ? null : m.id)}
                              className="flex h-6 w-6 items-center justify-center rounded-full border border-ink/50 bg-paper-muted text-xs font-black hover:bg-mint-soft"
                            >
                              <Plus className="h-3 w-3" />
                            </button>
                            {myReaction && (
                              <button
                                type="button"
                                onClick={() => void handleReaction(m, myReaction)}
                                className="rounded-full border border-ink/40 bg-danger-bg px-2 py-0.5 text-[10px] font-black text-danger hover:brightness-95"
                              >
                                Hapus
                              </button>
                            )}
                            {customEmojiOpenId === m.id && (
                              <form
                                onSubmit={(e) => {
                                  e.preventDefault();
                                  if (customEmojiInput.trim()) void handleReaction(m, customEmojiInput.trim());
                                }}
                                className="flex items-center gap-1 pl-1"
                              >
                                <input
                                  autoFocus
                                  value={customEmojiInput}
                                  onChange={(e) => setCustomEmojiInput(e.target.value)}
                                  placeholder="Emoji…"
                                  className="h-6 w-14 rounded-full border border-ink bg-paper px-2 text-center text-xs font-bold"
                                />
                                <button type="submit" className="rounded-full border border-ink bg-mint px-2 py-0.5 text-[10px] font-black">OK</button>
                              </form>
                            )}
                          </div>
                        )}
                      </div>
                    </div>
                    </Fragment>
                  );
                })
              )
            ) : (
              simMessages.map((m, idx) => {
                const dateKey = getDateKeyInTZ(m.sent_at, timezone);
                const prevDateKey = idx > 0 ? getDateKeyInTZ(simMessages[idx - 1].sent_at, timezone) : '';
                const showDateDivider = Boolean(dateKey && dateKey !== prevDateKey);
                const dateLabel = formatChatDateDivider(m.sent_at, timezone);
                return (
                  <Fragment key={m.id}>
                    {showDateDivider && (
                      <div data-date-divider={dateLabel} className="my-2 flex justify-center">
                        <span className="rounded-full border-2 border-ink bg-paper-muted px-3 py-0.5 text-[11px] font-black text-ink shadow-pop-sm">
                          {dateLabel}
                        </span>
                      </div>
                    )}
                    <div data-msg-date={dateLabel} className={cn('flex', m.direction === 'outbound' ? 'justify-end' : 'justify-start')}>
                      <div className={cn('max-w-[82%] rounded-[14px] border-2 border-ink px-3.5 py-2 shadow-pop-sm', m.direction === 'outbound' ? 'bg-mint-soft' : 'bg-paper-muted')}>
                        <div className="text-[10px] font-black uppercase text-ink/60">{m.origin}</div>
                        <div className="text-sm font-semibold">{m.body}</div>
                      </div>
                    </div>
                  </Fragment>
                );
              })
            )}

            {activeDrafts.length > 0 && (
              <div className="rounded-[12px] border-2 border-ink bg-lilac-soft p-3 shadow-pop-sm">
                <div className="flex items-center justify-between text-xs font-black">
                  <span className="inline-flex items-center gap-1"><Bot className="h-4 w-4" /> Draf AI Copilot ({activeDrafts[0].intent})</span>
                  <span className="text-[10px]">{activeDrafts[0].tokens_in + activeDrafts[0].tokens_out} tok</span>
                </div>
                <textarea value={editedDraft} onChange={(e) => setEditedDraft(e.target.value)} rows={3} className="pop-focus mt-2 w-full rounded-[8px] border-2 border-ink bg-paper p-2 text-xs font-bold" />
                <div className="mt-2 flex gap-2">
                  <button type="button" onClick={() => handleApproveDraft(activeDrafts[0].id)} className="pop-btn inline-flex items-center gap-1 bg-mint px-3 py-1 text-xs">
                    <Check className="h-3.5 w-3.5" /> Setujui & Kirim
                  </button>
                  <button type="button" onClick={() => handleCancelDraft(activeDrafts[0].id)} className="pop-btn bg-paper px-3 py-1 text-xs">Batal</button>
                </div>
              </div>
            )}
            </div>

            {showScrollBottom && (
              <button
                type="button"
                aria-label="Ke pesan terbaru"
                title="Ke pesan terbaru"
                onClick={() => {
                  autoScrollRef.current = true;
                  scrollThreadToBottom('smooth');
                }}
                className="pop-btn pop-focus absolute bottom-3 right-3 z-20 flex h-10 w-10 items-center justify-center rounded-full bg-paper text-ink shadow-pop-sm hover:bg-lemon"
              >
                <ArrowDown className="h-4 w-4" strokeWidth={2.8} />
              </button>
            )}
          </div>

          {/* Composer */}
          <div className="shrink-0 border-t-2 border-ink bg-paper-muted p-2.5 pb-[calc(0.625rem+env(safe-area-inset-bottom))] lg:p-3 lg:pb-3">
            {(replyTo || editTarget) && (
              <div className="mb-2 flex items-center justify-between gap-2 rounded-[8px] border border-ink bg-lemon-soft px-2.5 py-1 text-[11px] font-bold">
                <span className="truncate">
                  {editTarget
                    ? `Mengedit pesan: ${editTarget.content || '(kosong)'}`
                    : `Membalas: ${formatQuotedPreviewText({
                        id: replyTo!.id,
                        sender_name: replyTo!.is_from_me ? 'Anda' : replyTo!.sender_display_name || 'Klien',
                        is_from_me: Boolean(replyTo!.is_from_me),
                        content: replyTo!.content,
                        media_type: replyTo!.media_type,
                        filename: replyTo!.filename,
                        found: true,
                      })}`}
                </span>
                <button type="button" onClick={() => { setReplyTo(null); setEditTarget(null); }}><X className="h-3.5 w-3.5 shrink-0" /></button>
              </div>
            )}

            {mediaOpen && sourceMode === 'live' && (
              <div className="mb-2 flex flex-wrap items-center gap-2 rounded-[10px] border-2 border-ink bg-paper p-2.5">
                <PopSelect
                  value={mediaType}
                  onChange={(v) => setMediaType(v as typeof mediaType)}
                  size="sm"
                  className="w-32 shrink-0"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Jenis media"
                  options={[
                    { value: 'image', label: 'Gambar' },
                    { value: 'file', label: 'Dokumen/File' },
                    { value: 'video', label: 'Video' },
                    { value: 'audio', label: 'Audio' },
                    { value: 'sticker', label: 'Stiker' },
                  ]}
                />
                <input ref={fileRef} type="file" className="text-xs font-bold" />
                <input value={mediaCaption} onChange={(e) => setMediaCaption(e.target.value)} placeholder="Caption (opsional)" className="h-8 flex-1 rounded border-2 border-ink bg-paper px-2 text-xs font-bold" />
                <button type="button" disabled={sending} onClick={handleSendMedia} className="pop-btn bg-lemon px-3 py-1 text-xs">Kirim Media</button>
                <button type="button" onClick={() => setMediaOpen(false)}><X className="h-4 w-4" /></button>
              </div>
            )}

            {parsedPay && qrisActive && sourceMode === 'live' && (
              <div className="mb-2 flex items-center gap-2.5 rounded-[10px] border-2 border-ink bg-mint-soft p-2 shadow-pop-sm">
                {debouncedPay ? (
                  <button
                    type="button"
                    onClick={() =>
                      setLightbox({
                        url: `/api/v1/qris/image?amount=${debouncedPay.amount}&label=${encodeURIComponent(debouncedPay.label)}`,
                        filename: `QRIS-${debouncedPay.amount}.png`,
                        caption: `QRIS ${formatRupiah(debouncedPay.amount)}`,
                        msgId: `qris-preview-${debouncedPay.amount}`,
                      })
                    }
                    className="h-14 w-14 shrink-0 overflow-hidden rounded-[8px] border-2 border-ink bg-white"
                    title="Klik untuk memperbesar QRIS"
                  >
                    <img
                      src={`/api/v1/qris/image?amount=${debouncedPay.amount}&label=${encodeURIComponent(debouncedPay.label)}`}
                      alt={`Pratinjau QRIS ${formatRupiah(debouncedPay.amount)}`}
                      className="h-full w-full object-contain"
                    />
                  </button>
                ) : (
                  <div className="flex h-14 w-14 shrink-0 items-center justify-center rounded-[8px] border-2 border-ink bg-white">
                    <QrCode className="h-6 w-6 animate-pulse text-ink/50" />
                  </div>
                )}
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <span className="inline-flex items-center gap-1 rounded-full border border-ink bg-lemon px-2 py-0.5 text-[10px] font-black">
                      <QrCode className="h-2.5 w-2.5" /> #pay
                    </span>
                    <span className="text-xs font-black text-ink">
                      QRIS {formatRupiah(parsedPay.amount).replace('Rp ', 'Rp')}
                    </span>
                    {qrisCfg?.merchant_name && (
                      <span className="truncate text-[10px] font-bold text-ink/60">· {qrisCfg.merchant_name}</span>
                    )}
                  </div>
                  <p className="mt-0.5 line-clamp-2 text-[10px] font-bold leading-snug text-ink/75">
                    {(qrisCfg?.default_caption || 'Silakan scan QRIS di atas untuk pembayaran sebesar {{amount}}.')
                      .replace(/\{\{amount\}\}/g, formatRupiah(parsedPay.amount).replace('Rp ', 'Rp'))
                      .replace(/\{\{label\}\}/g, parsedPay.label)}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => setComposer('')}
                  className="pop-btn flex h-7 w-7 shrink-0 items-center justify-center bg-paper"
                  aria-label="Batalkan QRIS dinamis"
                  title="Batalkan QRIS dinamis"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            )}

            {pendingTemplateMedia && sourceMode === 'live' && !parsedPay && (
              <div className="mb-2 flex items-center gap-2.5 rounded-[10px] border-2 border-ink bg-lemon-soft p-2">
                <img
                  src={pendingTemplateMedia.mediaUrl}
                  alt={pendingTemplateMedia.title}
                  className="h-12 w-12 shrink-0 rounded-[8px] border-2 border-ink bg-white object-contain"
                />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <span className="rounded-full border border-ink bg-mint px-2 py-0.5 text-[10px] font-black">
                      #{pendingTemplateMedia.code.toLowerCase()}
                    </span>
                    <span className="truncate text-xs font-black text-ink">{pendingTemplateMedia.title}</span>
                  </div>
                  <div className="truncate text-[10px] font-bold text-ink/65">
                    Gambar siap dikirim bersama pesan ({pendingTemplateMedia.filename})
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => setPendingTemplateMedia(null)}
                  className="pop-btn flex h-7 w-7 shrink-0 items-center justify-center bg-paper"
                  aria-label="Lepas gambar template"
                  title="Lepas gambar template"
                >
                  <X className="h-3.5 w-3.5" />
                </button>
              </div>
            )}

            <div className="flex items-center gap-1.5 sm:gap-2">
              {sourceMode === 'live' && (
                <>
                  <button type="button" onClick={() => setMediaOpen((o) => !o)} title="Lampirkan media" className="pop-btn flex h-10 w-10 shrink-0 items-center justify-center bg-paper">
                    <Paperclip className="h-4 w-4" />
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      setQrisCaptionDirty(false);
                      setQrisOpen(true);
                    }}
                    title="Kirim QRIS Nominal Otomatis"
                    aria-label="Kirim QRIS Nominal Otomatis"
                    className="pop-btn flex h-10 w-10 shrink-0 items-center justify-center bg-lemon-soft hover:bg-lemon"
                  >
                    <QrCode className="h-4 w-4" />
                  </button>
                </>
              )}
              <input
                ref={composerRef}
                value={composer}
                onChange={(e) => setComposer(e.target.value)}
                onKeyDown={(e) => { if (e.key === 'Enter' && !e.shiftKey) { e.preventDefault(); void handleSendText(); } }}
                placeholder={editTarget ? 'Tulis revisi pesan…' : qrisActive ? 'Tulis pesan atau #pay-nominal…' : 'Tulis pesan WhatsApp…'}
                className="pop-focus h-10 min-w-0 flex-1 rounded-[10px] border-2 border-ink bg-paper px-2.5 text-sm font-bold sm:px-3"
              />
              <button type="button" disabled={sending} onClick={handleSendText} className="pop-btn inline-flex h-10 shrink-0 items-center gap-1.5 bg-mint px-3 text-xs disabled:opacity-60 sm:px-4">
                <Send className="h-4 w-4" /> {editTarget ? 'Simpan' : 'Kirim'}
              </button>
            </div>
          </div>
        </section>

        {/* Mobile Layer 2 Backdrop */}
        {isMobile && mobileLayer === 2 && (
          <div
            aria-hidden="true"
            onClick={stepMobileBack}
            style={{
              opacity: orderSwipe.isDragging
                ? Math.max(0, 1 - orderSwipe.dragX / mobileViewportW)
                : 1,
              transition: orderSwipe.isDragging ? 'none' : 'opacity 280ms ease',
            }}
            className="fixed inset-0 z-[64] bg-ink/35 lg:hidden"
          />
        )}

        {/* Panel 3: Manajemen Pesanan (Atas) + Asisten AI Admin (Bawah) — Layer 2 slide-over on mobile */}
        <section
          style={panel3MobileStyle}
          aria-hidden={isMobile && mobileLayer < 2 ? true : undefined}
          {...(isMobile && mobileLayer === 2 ? orderSwipe.handlers : {})}
          className={cn(
            'fixed inset-0 z-[65] flex h-[100dvh] min-h-0 touch-pan-y flex-col overflow-hidden bg-paper p-0 shadow-[-8px_0_24px_rgba(20,20,20,0.22)]',
            'lg:static lg:inset-auto lg:z-auto lg:col-span-4 lg:h-full lg:touch-auto lg:rounded-[16px] lg:border-2 lg:border-ink lg:shadow-pop',
            isMobile && mobileLayer < 2 && 'pointer-events-none invisible'
          )}
        >
          <div className="no-scrollbar flex min-h-0 flex-1 flex-col overflow-y-auto p-3.5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex min-w-0 items-center gap-2">
              <button
                type="button"
                onClick={stepMobileBack}
                aria-label="Kembali ke chat"
                className="pop-btn flex h-8 w-8 shrink-0 items-center justify-center bg-paper lg:hidden"
              >
                <ArrowLeft className="h-4 w-4" strokeWidth={2.6} />
              </button>
              <div className="min-w-0">
                <h2 className="truncate text-base font-black leading-tight">Manajemen Pesanan</h2>
                {sourceMode === 'live' && activeChatName && (
                  <div className="truncate text-[10px] font-bold text-ink/60 lg:hidden">{activeChatName}</div>
                )}
              </div>
            </div>
            {((sourceMode === 'live' && activeJID && !activeIsGroup) || (sourceMode === 'sim' && simConvId)) && (
              <button type="button" onClick={() => setOrderFormOpen((v) => !v)} className="pop-btn inline-flex items-center gap-1 bg-lemon px-2.5 py-1 text-[11px]">
                {orderFormOpen ? <X className="h-3 w-3" /> : <Plus className="h-3 w-3" />}
                {orderFormOpen ? 'Tutup' : 'Order'}
              </button>
            )}
          </div>

          {orderFormOpen && (
            <form onSubmit={handleCreateOrderForChat} className="mt-3 space-y-2 rounded-[12px] border-2 border-ink bg-lemon-soft p-3">
              <div className="text-[11px] font-black uppercase">Buat Pesanan Cepat (Owner)</div>
              <label className="block text-[10px] font-black uppercase">
                Judul Pesanan
                <input required placeholder="Mis. Video Promosi 60 detik" value={orderTitle} onChange={(e) => setOrderTitle(e.target.value)} className="mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <label className="block text-[10px] font-black uppercase">
                Layanan Katalog
                <PopSelect
                  value={orderServiceId}
                  onChange={(sid) => {
                    setOrderServiceId(sid);
                    const found = services.find((s) => s.id === sid);
                    if (found) setOrderPrice(String(found.base_price));
                  }}
                  size="sm"
                  className="mt-0.5"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Pilih layanan katalog"
                  placeholder="Pilih layanan…"
                  options={services.map((s) => ({ value: s.id, label: `${s.name} (${formatRupiah(s.base_price)})` }))}
                />
              </label>
              <div className="grid grid-cols-2 gap-1.5">
                <label className="text-[10px] font-black uppercase">
                  Harga (Rp)
                  <input required type="number" min={1} value={orderPrice} onChange={(e) => setOrderPrice(e.target.value)} className="mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <label className="text-[10px] font-black uppercase">
                  Diskon (Rp)
                  <input type="number" min={0} value={orderDiscount} onChange={(e) => setOrderDiscount(e.target.value)} className="mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
              </div>
              <label className="block text-[10px] font-black uppercase">
                Status Pembayaran Awal
                <PopSelect
                  value={orderInitPay}
                  onChange={(v) => setOrderInitPay(v as 'unpaid' | 'dp_paid' | 'paid_full')}
                  size="sm"
                  className="mt-0.5"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Status pembayaran awal"
                  options={[
                    { value: 'unpaid', label: 'Belum Bayar (otomatis buat invoice)' },
                    { value: 'dp_paid', label: 'DP Sudah Masuk (langsung aktif)' },
                    { value: 'paid_full', label: 'Sudah Lunas (langsung aktif)' },
                  ]}
                />
              </label>
              {orderInitPay !== 'paid_full' && (
                <div>
                  <div className="text-[10px] font-black uppercase">Skema DP / Lunas</div>
                  <div className="mt-0.5 flex gap-1">
                    {['30', '50', '100'].map((pct) => (
                      <button key={pct} type="button" onClick={() => setOrderDP(pct)} className={cn('flex-1 rounded-[6px] border border-ink py-1 text-[10px] font-black', orderDP === pct ? 'bg-mint' : 'bg-paper')}>
                        {pct === '100' ? 'Lunas' : `DP ${pct}%`}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              <label className="block text-[10px] font-black uppercase">
                Kode Referral (opsional)
                <input placeholder="Mis. NADIA10" value={orderRefCode} onChange={(e) => setOrderRefCode(e.target.value)} className="mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              {activeOrders.length > 0 && (
                <label className="block text-[10px] font-black uppercase">
                  Repeat dari Order Lama (opsional)
                  <PopSelect
                    value={orderRepeatFrom}
                    onChange={setOrderRepeatFrom}
                    size="sm"
                    className="mt-0.5"
                    buttonClassName="rounded-[8px]"
                    ariaLabel="Repeat dari order lama"
                    options={[
                      { value: '', label: '— Order Baru —' },
                      ...activeOrders.map((o) => ({ value: o.id, label: `Repeat: ${o.order_code}` })),
                    ]}
                  />
                </label>
              )}
              {sourceMode === 'live' && orderInitPay === 'unpaid' && qrisActive && (
                <label className="flex cursor-pointer items-center gap-2 rounded-[8px] border border-ink/40 bg-paper px-2.5 py-1.5 text-[11px] font-bold">
                  <input
                    type="checkbox"
                    checked={orderAutoSendQRIS}
                    onChange={(e) => setOrderAutoSendQRIS(e.target.checked)}
                    className="h-3.5 w-3.5 accent-mint"
                  />
                  <span>Langsung kirim QRIS tagihan awal ke WhatsApp</span>
                </label>
              )}
              <button type="submit" className="pop-btn w-full bg-mint py-1.5 text-xs">
                {orderInitPay === 'unpaid'
                  ? orderAutoSendQRIS && sourceMode === 'live' && qrisActive
                    ? 'Buat Order & Kirim QRIS'
                    : 'Buat & Siapkan Tagihan'
                  : 'Buat & Aktifkan Order'}
              </button>
            </form>
          )}

          <div className="mt-3 flex-1 space-y-2.5">
            {activeRevisions.map((rev) => {
              const isApproved = rev.status === 'approved';
              const isRejecting = rejectingRevId === rev.id;
              const isBusy = revBusyId === rev.id;
              return (
                <div
                  key={rev.id}
                  className={cn(
                    'rounded-[12px] border-2 p-3',
                    isApproved ? 'border-purple-700 bg-purple-50' : 'border-ink bg-lemon-soft'
                  )}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <span
                        className={cn(
                          'inline-flex items-center gap-1 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                          isApproved ? 'bg-purple-600 text-white' : 'bg-lemon text-ink'
                        )}
                      >
                        {isApproved ? 'Revisi ACC' : 'Draft Revisi · Menunggu ACC'}
                      </span>
                      <div className="mt-1 truncate text-xs font-black text-ink">{rev.title}</div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-1.5 text-[10px] font-bold text-ink/70">
                        <span>{rev.order_code || 'Order Lama / Tanpa Order'}</span>
                        {rev.deadline_note && <span>· Deadline: {rev.deadline_note}</span>}
                        {rev.attached_filename && <span className="truncate">· File: {rev.attached_filename}</span>}
                      </div>
                    </div>
                    <button
                      type="button"
                      onClick={() => void handleCopyRevisionSummary(rev.revision_summary)}
                      title="Salin catatan revisi"
                      className="pop-btn inline-flex shrink-0 items-center gap-1 bg-paper px-2 py-1 text-[10px] font-black"
                    >
                      <Copy className="h-3 w-3" /> Copy
                    </button>
                  </div>

                  <pre className="mt-2 whitespace-pre-wrap rounded-[8px] border border-ink/40 bg-paper p-2 font-sans text-[11px] font-semibold leading-snug text-ink">
                    {rev.revision_summary}
                  </pre>

                  {isApproved ? (
                    <button
                      type="button"
                      disabled={isBusy}
                      onClick={() => void handleCompleteRevision(rev.id)}
                      className="pop-btn mt-2 w-full bg-purple-600 py-1.5 text-[11px] font-black text-white disabled:opacity-50"
                    >
                      {isBusy ? 'Menyimpan…' : 'Tandai Selesai Revisi'}
                    </button>
                  ) : (
                    <div className="mt-2 space-y-2">
                      {isRejecting ? (
                        <div className="space-y-1.5">
                          <input
                            autoFocus
                            value={rejectRevReason}
                            onChange={(e) => setRejectRevReason(e.target.value)}
                            placeholder="Alasan penolakan (wajib untuk klien)…"
                            className="pop-focus h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-[11px] font-bold"
                          />
                          <div className="flex gap-1.5">
                            <button
                              type="button"
                              disabled={isBusy || !rejectRevReason.trim()}
                              onClick={() => void handleDecideRevision(rev.id, 'reject', rejectRevReason)}
                              className="pop-btn flex-1 bg-danger-bg py-1 text-[10px] font-black text-danger disabled:opacity-50"
                            >
                              Konfirmasi Tolak
                            </button>
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={() => {
                                setRejectingRevId('');
                                setRejectRevReason('');
                              }}
                              className="pop-btn bg-paper px-3 py-1 text-[10px] font-black"
                            >
                              Batal
                            </button>
                          </div>
                        </div>
                      ) : (
                        <div className="flex gap-1.5">
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => void handleDecideRevision(rev.id, 'approve')}
                            className="pop-btn flex-1 bg-mint py-1 text-[11px] font-black disabled:opacity-50"
                          >
                            ACC Revisi
                          </button>
                          <button
                            type="button"
                            disabled={isBusy}
                            onClick={() => {
                              setRejectingRevId(rev.id);
                              setRejectRevReason('');
                            }}
                            className="pop-btn flex-1 bg-danger-bg py-1 text-[11px] font-black text-danger disabled:opacity-50"
                          >
                            Tolak
                          </button>
                        </div>
                      )}
                    </div>
                  )}
                </div>
              );
            })}
            {pendingDraft && (
              <div className="rounded-[12px] border-2 border-ink bg-lemon-soft p-3">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <span className={cn(
                      'inline-flex items-center gap-1 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                      pendingDraft.has_pending_verification ? 'bg-lemon' : 'bg-mint'
                    )}>
                      <Clock className="h-2.5 w-2.5" />
                      {pendingDraft.has_pending_verification ? 'Menunggu ACC Owner' : 'Menunggu DP'}
                    </span>
                    <div className="mt-1 truncate text-xs font-black text-ink">
                      {pendingDraft.title || pendingDraft.service_name}
                    </div>
                    <div className="mt-0.5 flex flex-wrap items-center gap-2 text-[11px] font-bold text-ink/75">
                      {pendingDraft.total_amount > 0 && <span>Total {formatRupiah(pendingDraft.total_amount)}</span>}
                      {pendingDraft.dp_amount > 0 && <span>· DP {formatRupiah(pendingDraft.dp_amount)}</span>}
                    </div>
                  </div>
                  <button
                    type="button"
                    disabled={discardingDraft}
                    onClick={() => void handleDiscardPendingDraft()}
                    className="pop-btn shrink-0 bg-paper px-2 py-1 text-[10px] font-black text-coral disabled:opacity-50"
                  >
                    Batalkan Draft
                  </button>
                </div>
                <p className="mt-1.5 text-[10px] font-bold text-ink/60">
                  Baru tercatat ke Daftar Pesanan setelah DP di-ACC.
                </p>
              </div>
            )}
            {activeOrders.length === 0 ? (
              <div className="rounded-[10px] border-2 border-dashed border-ink/40 p-4 text-center text-xs font-bold text-ink/60">
                Belum ada pesanan tertaut untuk chat ini. Klik <strong>+ Order</strong> di atas untuk membuat pesanan baru.
              </div>
            ) : (
              (() => {
                const activeCount = activeOrders.filter((o) => o.status !== 'closed' && o.status !== 'cancelled').length;
                const doneCount = activeOrders.filter((o) => o.status === 'closed' || o.status === 'cancelled').length;
                const filtered = activeOrders.filter((o) => {
                  if (orderFilter === 'active') return o.status !== 'closed' && o.status !== 'cancelled';
                  if (orderFilter === 'done') return o.status === 'closed' || o.status === 'cancelled';
                  return true;
                });

                return (
                  <>
                    {activeOrders.length > 3 && (
                      <div className="flex flex-wrap gap-1.5">
                        {([
                          ['all', `Semua (${activeOrders.length})`],
                          ['active', `Aktif (${activeCount})`],
                          ['done', `Selesai (${doneCount})`],
                        ] as const).map(([key, label]) => (
                          <button
                            key={key}
                            type="button"
                            onClick={() => {
                              setOrderFilter(key);
                              setExpandedOrderId('');
                            }}
                            className={cn(
                              'flex-auto justify-center rounded-full border-2 border-ink px-2.5 py-0.5 text-center text-[10px] font-black transition-colors',
                              orderFilter === key ? 'bg-mint shadow-pop-sm' : 'bg-paper hover:bg-paper-muted'
                            )}
                          >
                            {label}
                          </button>
                        ))}
                      </div>
                    )}

                    <div className="space-y-2">
                      {filtered.length === 0 ? (
                        <div className="rounded-[10px] border-2 border-dashed border-ink/30 p-3 text-center text-[11px] font-bold text-ink/60">
                          Tidak ada pesanan pada filter ini.
                        </div>
                      ) : (
                        filtered.map((o) => {
                          const meta = getOrderStatusMeta(o);
                          const isOpen = expandedOrderId === o.id;
                          return (
                            <div
                              key={o.id}
                              className={cn(
                                'overflow-hidden rounded-[12px] border-2 border-ink bg-paper transition-all',
                                isOpen ? 'shadow-pop-sm' : 'hover:border-ink'
                              )}
                            >
                              <button
                                type="button"
                                aria-expanded={isOpen}
                                onClick={() => setExpandedOrderId((prev) => (prev === o.id ? '' : o.id))}
                                className={cn(
                                  'pop-focus flex w-full items-center gap-2.5 px-3 py-2.5 text-left transition-colors',
                                  isOpen ? 'bg-mint-soft/45' : 'hover:bg-paper-muted/70'
                                )}
                              >
                                <span
                                  className={cn(
                                    'flex h-8 w-8 shrink-0 items-center justify-center rounded-full border-2 border-ink',
                                    meta.iconBgClass
                                  )}
                                >
                                  {renderOrderStatusIcon(meta.icon)}
                                </span>
                                <div className="min-w-0 flex-1">
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    {o.client_order_label && (
                                      <span className="inline-flex shrink-0 items-center rounded border border-ink bg-lemon px-1.5 py-0.5 text-[9px] font-black leading-none text-ink">
                                        {o.client_order_label}
                                      </span>
                                    )}
                                    <span className="truncate text-[13px] font-black leading-tight text-ink">
                                      {o.title}
                                    </span>
                                  </div>
                                  <div className="mt-1 flex flex-wrap items-center gap-1.5">
                                    <span className="truncate text-[10px] font-bold text-ink/65">
                                      {o.order_code} · {formatRupiah(o.net_amount)}
                                      {o.page_count ? ` · ${o.page_count} hlm` : ''}
                                    </span>
                                    <span
                                      className={cn(
                                        'inline-flex shrink-0 items-center rounded-full border border-ink px-1.5 py-0.5 text-[9px] font-black leading-none',
                                        meta.badgeClass
                                      )}
                                    >
                                      {meta.label}
                                    </span>
                                    {o.group_code && (
                                      <span className="inline-flex shrink-0 items-center rounded-full border border-ink bg-lilac-soft px-1.5 py-0.5 text-[9px] font-black leading-none text-ink">
                                        Grup {o.group_position || 1}
                                      </span>
                                    )}
                                    {Array.isArray(o.missing_fields) && o.missing_fields.length > 0 && (
                                      <span className="inline-flex shrink-0 items-center rounded-full border border-ink bg-paper-muted px-1.5 py-0.5 text-[9px] font-black leading-none text-ink/80">
                                        Kurang: {o.missing_fields.join(', ')}
                                      </span>
                                    )}
                                  </div>
                                </div>
                                <ChevronDown
                                  className={cn(
                                    'h-4 w-4 shrink-0 text-ink transition-transform duration-150',
                                    isOpen && 'rotate-180'
                                  )}
                                  strokeWidth={2.6}
                                />
                              </button>

                              {isOpen && (
                                <div className="border-t-2 border-ink bg-paper-muted/35 p-2.5">
                                  <OrderControlPanel
                                    orderId={o.id}
                                    deviceId={sourceMode === 'live' ? deviceId : undefined}
                                    compact
                                    hideHeader
                                    onChanged={() => {
                                      if (sourceMode === 'live' && activeJID) {
                                        void loadLiveMessages(activeJID);
                                        void loadLiveChats(0, false);
                                      }
                                    }}
                                  />
                                </div>
                              )}
                            </div>
                          );
                        })
                      )}
                    </div>
                  </>
                );
              })()
            )}
          </div>
          </div>

          {((sourceMode === 'live' && activeJID && !activeIsGroup) || (sourceMode === 'sim' && simConvId)) && (
            <AdminCopilotPanel
              sourceMode={sourceMode}
              deviceId={sourceMode === 'live' ? deviceId : undefined}
              chatJID={sourceMode === 'live' ? activeJID : undefined}
              conversationId={sourceMode === 'sim' ? simConvId : undefined}
              services={services}
              orders={activeOrders}
              onDataMutated={() => {
                if (sourceMode === 'live' && activeJID) {
                  void loadLiveMessages(activeJID);
                  void loadLiveChats(0, false);
                } else if (sourceMode === 'sim' && simConvId) {
                  apiFetch<{
                    orders: OrderSum[];
                    revisions?: ConvRevisionItem[];
                  }>(`/api/v1/inbox/conversations/${simConvId}/messages`)
                    .then((r) => {
                      setActiveOrders(r.orders || []);
                      setActiveRevisions(r.revisions || []);
                    })
                    .catch(() => {});
                }
              }}
            />
          )}
        </section>
      </div>

      {/* Mint Pop Lightbox for Inline Images */}
      {lightbox && (
        <div
          className="fixed inset-0 z-[85] flex items-center justify-center bg-ink/75 p-4 backdrop-blur-[2px]"
          role="dialog"
          aria-modal="true"
          aria-label="Pratinjau Gambar"
          onClick={() => setLightbox(null)}
        >
          <div
            className="pop-card relative flex max-h-[90vh] max-w-[92vw] flex-col overflow-hidden bg-paper p-3 shadow-pop-lg sm:p-4"
            onClick={(e) => e.stopPropagation()}
          >
            <div className="mb-2.5 flex items-center justify-between gap-3">
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-black text-ink">
                  {lightbox.filename || 'Pratinjau Gambar (WebP)'}
                </div>
                {lightbox.caption && (
                  <div className="truncate text-xs font-semibold text-ink/70">{lightbox.caption}</div>
                )}
              </div>
              <div className="flex shrink-0 items-center gap-2">
                <button
                  type="button"
                  disabled={downloadingId === lightbox.msgId}
                  onClick={() => void handleDownloadMedia(lightbox.msgId, lightbox.filename)}
                  aria-label="Unduh gambar"
                  title="Unduh gambar asli"
                  className="pop-btn pop-focus inline-flex h-9 w-9 items-center justify-center bg-mint text-ink hover:bg-lemon disabled:opacity-60"
                >
                  <Download className="h-4 w-4" strokeWidth={2.5} />
                </button>
                <button
                  type="button"
                  onClick={() => setLightbox(null)}
                  aria-label="Tutup pratinjau"
                  className="pop-btn pop-focus inline-flex h-9 w-9 items-center justify-center bg-paper text-ink hover:bg-danger-bg hover:text-danger"
                >
                  <X className="h-4 w-4" strokeWidth={2.6} />
                </button>
              </div>
            </div>
            <div className="flex min-h-0 flex-1 items-center justify-center overflow-auto rounded-[10px] border-2 border-ink bg-paper-muted p-2">
              <img
                src={lightbox.url}
                alt={lightbox.caption || lightbox.filename || 'Pratinjau Gambar'}
                className="max-h-[72vh] max-w-[82vw] rounded-[6px] object-contain"
              />
            </div>
          </div>
        </div>
      )}

      {/* Modal: Send Dynamic GoPay QRIS */}
      {qrisOpen && (
        <div
          className="fixed inset-0 z-[75] flex items-center justify-center bg-ink/55 p-4"
          role="dialog"
          aria-modal="true"
          onClick={(e) => {
            if (e.target === e.currentTarget) setQrisOpen(false);
          }}
        >
          <div className="pop-card max-h-[92vh] w-full max-w-2xl overflow-y-auto p-5">
            <div className="flex items-start justify-between gap-3">
              <div>
                <h3 className="flex items-center gap-2 text-lg font-black text-ink">
                  <QrCode className="h-5 w-5" /> Kirim QRIS Nominal Otomatis
                </h3>
                <p className="text-xs font-bold text-ink/70">
                  Penerima: {activeChatName || activeJID || 'Pilih chat terlebih dahulu'}
                </p>
              </div>
              <button
                type="button"
                onClick={() => setQrisOpen(false)}
                aria-label="Tutup modal QRIS"
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            {!qrisCfg?.configured ? (
              <div className="mt-4 rounded-[12px] border-2 border-ink bg-lemon-soft p-4 text-xs font-bold">
                <p>QRIS statis GoPay belum diatur.</p>
                <Link to="/settings" onClick={() => setQrisOpen(false)} className="pop-btn mt-3 inline-block bg-mint px-4 py-1.5 text-xs">
                  Buka Pengaturan QRIS
                </Link>
              </div>
            ) : (
              <div className="mt-4 grid grid-cols-1 gap-4 md:grid-cols-2">
                <div className="space-y-3">
                  <div className="rounded-[10px] border-2 border-ink bg-mint-soft px-3 py-2 text-[11px] font-bold">
                    <div className="font-black text-ink">{qrisCfg.merchant_name || 'GoPay Merchant QRIS'}</div>
                    <div className="text-ink/70">NMID: {qrisCfg.nmid || '-'}</div>
                  </div>

                  <label className="block text-xs font-black">
                    Nominal Pembayaran (Rp)
                    <input
                      type="number"
                      min={1}
                      value={qrisAmt}
                      onChange={(e) => setQrisAmt(e.target.value)}
                      className="pop-focus mt-1 h-10 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-sm font-black"
                    />
                  </label>

                  <div className="flex flex-wrap gap-1.5">
                    {[
                      { label: '25rb', val: 25000 },
                      { label: '50rb', val: 50000 },
                      { label: '100rb', val: 100000 },
                      { label: '150rb', val: 150000 },
                      { label: '250rb', val: 250000 },
                    ].map((p) => (
                      <button
                        key={p.val}
                        type="button"
                        onClick={() => setQrisAmt(String(p.val))}
                        className={cn(
                          'flex-auto justify-center rounded-full border-2 border-ink px-2.5 py-0.5 text-center text-[10px] font-black',
                          Number(qrisAmt) === p.val ? 'bg-lemon shadow-pop-sm' : 'bg-paper hover:bg-lemon-soft'
                        )}
                      >
                        {p.label}
                      </button>
                    ))}
                  </div>

                  <label className="block text-xs font-black">
                    Keterangan / Label di Kartu (Opsional)
                    <input
                      value={qrisLabel}
                      onChange={(e) => setQrisLabel(e.target.value)}
                      placeholder="Mis. DP Makalah / INV-001"
                      className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
                    />
                  </label>

                  <label className="block text-xs font-black">
                    Caption WhatsApp
                    <textarea
                      rows={4}
                      value={qrisCaption}
                      onChange={(e) => {
                        setQrisCaptionDirty(true);
                        setQrisCaption(e.target.value);
                      }}
                      className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold"
                    />
                  </label>
                </div>

                <div className="flex flex-col items-center justify-center rounded-[12px] border-2 border-ink bg-white p-3">
                  {qrisPreviewAmt >= 1 ? (
                    <img
                      src={`/api/v1/qris/image?amount=${qrisPreviewAmt}&label=${encodeURIComponent(qrisLabel.trim())}`}
                      alt={`Pratinjau QRIS ${formatRupiah(qrisPreviewAmt)}`}
                      className="max-h-[340px] w-auto object-contain"
                    />
                  ) : (
                    <div className="text-xs font-bold text-ink/50">Masukkan nominal minimal Rp1 untuk melihat pratinjau QRIS.</div>
                  )}
                </div>
              </div>
            )}

            <div className="mt-4 flex justify-end gap-2">
              <button type="button" onClick={() => setQrisOpen(false)} className="pop-btn bg-paper px-4 py-2 text-xs">
                Tutup
              </button>
              {qrisCfg?.configured && (
                <button
                  type="button"
                  disabled={qrisSending || !activeJID || (Number(qrisAmt) || 0) < 1}
                  onClick={async () => {
                    const amtNum = Math.floor(Number(qrisAmt) || 0);
                    if (!activeJID || amtNum < 1) return;
                    setQrisSending(true);
                    try {
                      await apiFetch(`/api/v1/gowa/chats/${encodeURIComponent(activeJID)}/send-qris`, {
                        method: 'POST',
                        body: JSON.stringify({
                          device_id: deviceId,
                          amount: amtNum,
                          label: qrisLabel.trim(),
                          caption: qrisCaption.trim(),
                          reply_message_id: replyTo?.id || '',
                          display_name: activeChatName,
                        }),
                      });
                      setQrisOpen(false);
                      setQrisLabel('');
                      setReplyTo(null);
                      autoScrollRef.current = true;
                      toast.success(`QRIS ${formatRupiah(amtNum)} berhasil dikirim ke WhatsApp.`);
                      await loadLiveMessages(activeJID);
                      void loadLiveChats(0, false);
                    } catch (e) {
                      toast.error(e instanceof ApiError ? e.message : 'Gagal mengirim QRIS ke WhatsApp.');
                    } finally {
                      setQrisSending(false);
                    }
                  }}
                  className="pop-btn inline-flex items-center gap-1.5 bg-mint px-5 py-2 text-xs disabled:opacity-60"
                >
                  <Send className="h-3.5 w-3.5" /> {qrisSending ? 'Mengirim…' : 'Kirim QRIS ke WA'}
                </button>
              )}
            </div>
          </div>
        </div>
      )}

      {correctModal && (
        <div className="fixed inset-0 z-[75] flex items-center justify-center bg-ink/55 p-4" role="dialog" aria-modal="true" aria-label="Koreksi Balasan AI">
          <form onSubmit={handleSaveCorrection} className="pop-card w-full max-w-lg space-y-3 p-5">
            <div className="flex items-start justify-between gap-2">
              <div>
                <h3 className="flex items-center gap-2 text-lg font-black">
                  <span className="inline-flex h-8 w-8 items-center justify-center rounded-[10px] border-2 border-ink bg-lilac">
                    <GraduationCap className="h-4 w-4" />
                  </span>
                  Koreksi Balasan AI
                </h3>
                <p className="mt-1 text-xs font-semibold text-ink/70">
                  Simpan jawaban ideal langsung ke <strong>Hasil Pelatihan</strong> agent <strong>{correctModal.agentName}</strong>.
                </p>
              </div>
              <button type="button" onClick={() => setCorrectModal(null)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper">
                <X className="h-4 w-4" />
              </button>
            </div>

            <label className="block text-xs font-black">
              Pesan Pelanggan (Konteks)
              <textarea
                rows={2}
                required
                value={correctModal.userMessage}
                onChange={(e) => setCorrectModal({ ...correctModal, userMessage: e.target.value })}
                placeholder="Contoh: Kak, mau tanya harga makalah"
                className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold"
              />
            </label>

            {correctModal.aiReply && (
              <div className="rounded-[10px] border-2 border-dashed border-ink/30 bg-paper-muted p-2.5 text-xs">
                <div className="text-[10px] font-black uppercase text-ink/55">Balasan Sebelumnya:</div>
                <div className="mt-0.5 max-h-20 overflow-y-auto whitespace-pre-wrap font-semibold text-ink/75">{correctModal.aiReply}</div>
              </div>
            )}

            <label className="block text-xs font-black">
              Balasan Ideal (Untuk Ditiru AI)
              <textarea
                rows={4}
                required
                value={correctModal.idealReply}
                onChange={(e) => setCorrectModal({ ...correctModal, idealReply: e.target.value })}
                placeholder="Tulis versi jawaban yang seharusnya dikirim AI…"
                className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold"
              />
            </label>

            <label className="block text-xs font-black">
              Catatan (Opsional)
              <input
                type="text"
                value={correctModal.notes}
                onChange={(e) => setCorrectModal({ ...correctModal, notes: e.target.value })}
                placeholder="Mis. Jangan pakai nama profil / nada lebih santai"
                className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-semibold"
              />
            </label>

            <div className="flex justify-end gap-2 pt-1">
              <button type="button" onClick={() => setCorrectModal(null)} className="pop-btn bg-paper px-4 py-2 text-xs">
                Batal
              </button>
              <button type="submit" disabled={savingCorrection} className="pop-btn inline-flex items-center gap-1.5 bg-mint px-5 py-2 text-xs disabled:opacity-60">
                <GraduationCap className="h-3.5 w-3.5" /> {savingCorrection ? 'Menyimpan…' : 'Simpan ke Pelatihan AI'}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
