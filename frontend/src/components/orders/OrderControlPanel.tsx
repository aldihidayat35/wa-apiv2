import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  AlertTriangle,
  ArrowLeft,
  Check,
  CheckCircle2,
  Copy,
  CreditCard,
  Edit3,
  ExternalLink,
  FileText,
  ImagePlus,
  Lock,
  MessageSquare,
  Paperclip,
  QrCode,
  RefreshCw,
  RotateCcw,
  Send,
  Settings2,
  ShieldAlert,
  Sparkles,
  Upload,
  X,
  XCircle,
} from 'lucide-react';
import { useAuth } from '../../context/AuthContext';
import { useToast } from '../../context/ToastContext';
import { apiFetch, ApiError } from '../../lib/api';
import { cn, formatDateTimeID, formatRupiah } from '../../lib/utils';
import { PopSelect } from '../mint/PopSelect';
import { FileAttachmentCard } from '../mint/FileAttachmentCard';

interface OrderInfo {
  id: string;
  order_code: string;
  customer_id: string;
  customer_name: string;
  customer_phone: string;
  customer_wa_jid: string;
  title: string;
  status: string;
  payment_status: string;
  total_amount: number;
  discount_amount: number;
  net_amount: number;
  dp_percent: number;
  dp_amount: number;
  paid_amount: number;
  remaining_amount: number;
  deadline_at: string | null;
  active_quote_version_id: string | null;
  approved_submission_id: string | null;
  affiliate_id: string | null;
  is_repeat_order: boolean;
  needs_owner_price: boolean;
  latest_source: string;
  agent_stage?: string | null;
  summary_text?: string | null;
  summary_version?: number;
  client_confirmed_summary_version?: number | null;
  dp_offered_amount?: number | null;
  client_order_number?: number;
  client_order_label?: string;
  group_id?: string | null;
  group_code?: string;
  group_position?: number;
  topic?: string;
  description?: string;
  page_count?: number | null;
  special_instructions?: string;
  version?: number;
  missing_fields?: string[];
  brief_notes?: Array<{ text: string; attachment_name?: string; scope?: string }>;
}

interface QuoteRow {
  id: string;
  version: number;
  scope: string;
  subtotal: number;
  discount: number;
  total: number;
  dp_amount: number;
  status: string;
  created_at: string;
}

interface InvoiceRow {
  id: string;
  invoice_code: string;
  invoice_type: string;
  amount: number;
  status: string;
  payment_url: string;
  expires_at: string | null;
  paid_at: string | null;
}

interface PaymentRow {
  id: string;
  invoice_id: string | null;
  provider: string;
  provider_tx_ref: string;
  amount: number;
  status: string;
  paid_at: string;
}

interface AssetRow {
  id: string;
  kind: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
  is_worker_visible: boolean;
  created_at: string;
}

interface SubFileRow {
  id: string;
  asset_id: string;
  filename: string;
  mime_type: string;
  size_bytes: number;
  sort_order: number;
  caption: string;
  send_as: string;
}

interface SubReviewRow {
  decision: string;
  notes: string;
  created_at: string;
}

interface SubmissionRow {
  id: string;
  version: number;
  brief_version: number;
  status: string;
  notes: string;
  submitted_at: string;
  submitted_by_name: string;
  files: SubFileRow[];
  reviews: SubReviewRow[];
}

interface DeliveryRow {
  id: string;
  submission_id: string;
  sort_order: number;
  filename: string;
  status: string;
  gateway_message_id: string | null;
  attempts: number;
  last_error: string;
  sent_at: string | null;
}

interface AssignmentInfo {
  id: string;
  executor_type: string;
  status: string;
  worker_id: string | null;
  worker_fee: number;
  category: string;
  required_skill: string;
  public_summary: string;
  hold_reason?: string;
}

interface BriefInfo {
  version: number;
  deliverables: string;
  specs: string;
  owner_notes: string;
  worker_visible_summary: string;
}

interface RevisionApprovalRow {
  id: string;
  status: string;
  revision_summary: string;
  reject_reason: string;
  decided_at?: string | null;
  created_at: string;
}

interface ChangeHistoryRow {
  id: string;
  action_type: string;
  source_message_ref: string;
  note: string;
  created_at: string;
}

interface OrderDetailPayload {
  order: OrderInfo;
  change_history?: ChangeHistoryRow[];
  revision_approvals?: RevisionApprovalRow[];
  quotes: QuoteRow[];
  invoices: InvoiceRow[];
  payments: PaymentRow[];
  assignment: AssignmentInfo | null;
  brief: BriefInfo | null;
  assets: AssetRow[];
  submissions: SubmissionRow[];
  deliveries: DeliveryRow[];
}

const ORDER_STATUS_LABEL: Record<string, string> = {
  draft: 'Draf',
  awaiting_initial_payment: 'Menunggu DP',
  active: 'Aktif',
  closed: 'Selesai',
  cancelled: 'Dibatalkan',
};

const PAY_STATUS_LABEL: Record<string, string> = {
  unpaid: 'Belum Bayar',
  dp_paid: 'DP Terbayar',
  paid_full: 'Lunas',
};

const JOB_STATUS_LABEL: Record<string, string> = {
  pending_assignment: 'Belum Dikerjakan',
  open: 'Terbuka di Bursa',
  claimed: 'Diklaim Worker',
  in_progress: 'Sedang Dikerjakan',
  pending_hold: 'Kendala / Tertunda',
  awaiting_review: 'Menunggu QC',
  revision_requested: 'Revisi',
  approved: 'Disetujui',
};

function maskPhone(p: string) {
  const clean = (p || '').trim();
  if (clean.length <= 6) return clean;
  return clean.slice(0, 4) + '••••' + clean.slice(-3);
}

export function OrderControlPanel({
  orderId,
  deviceId,
  compact = false,
  hideHeader = false,
  onChanged,
}: {
  orderId: string;
  deviceId?: string;
  compact?: boolean;
  hideHeader?: boolean;
  onChanged?: () => void;
}) {
  const navigate = useNavigate();
  const { timezone } = useAuth();
  const { toast } = useToast();

  const [data, setData] = useState<OrderDetailPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState('');

  // UI navigation
  const [activeTab, setActiveTab] = useState<'payments' | 'files' | 'brief'>('payments');
  const [execMode, setExecMode] = useState<'owner' | 'worker'>('owner');

  // Brief editor
  const [bDeliv, setBDeliv] = useState('');
  const [bSpecs, setBSpecs] = useState('');
  const [bOwnerNotes, setBOwnerNotes] = useState('');
  const [bWorkerSum, setBWorkerSum] = useState('');

  // Quote / Revise Price form
  const [qScope, setQScope] = useState('');
  const [qSubtotal, setQSubtotal] = useState('');
  const [qDiscount, setQDiscount] = useState('0');
  const [qDPPct, setQDPPct] = useState('30');
  const [qNotes, setQNotes] = useState('');

  // Invoice creation & modals
  const [invType, setInvType] = useState<'dp' | 'full' | 'settlement' | 'addon'>('dp');
  const [invAddonAmt, setInvAddonAmt] = useState('');
  const [qrisEnabled, setQrisEnabled] = useState(false);
  const [sendingInv, setSendingInv] = useState<string | null>(null);
const MAX_PREVIEW_IMAGES = 5;

async function normalizeImageFileForUpload(file: File): Promise<File> {
  if (file.type === 'image/png' || file.type === 'image/jpeg') {
    const ext = file.type === 'image/jpeg' ? '.jpg' : '.png';
    const name = file.name && file.name.trim() ? file.name : `screenshot-${Date.now()}${ext}`;
    return file.name ? file : new File([file], name, { type: file.type });
  }
  return await new Promise<File>((resolve) => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => {
      try {
        const canvas = document.createElement('canvas');
        canvas.width = img.naturalWidth || img.width;
        canvas.height = img.naturalHeight || img.height;
        const ctx = canvas.getContext('2d');
        if (!ctx) {
          URL.revokeObjectURL(url);
          resolve(file);
          return;
        }
        ctx.drawImage(img, 0, 0);
        canvas.toBlob((blob) => {
          URL.revokeObjectURL(url);
          if (!blob) {
            resolve(file);
            return;
          }
          const stem = (file.name || `screenshot-${Date.now()}`).replace(/\.[^.]+$/, '');
          resolve(new File([blob], `${stem}.png`, { type: 'image/png' }));
        }, 'image/png');
      } catch {
        URL.revokeObjectURL(url);
        resolve(file);
      }
    };
    img.onerror = () => {
      URL.revokeObjectURL(url);
      resolve(file);
    };
    img.src = url;
  });
}

  const [sendWAModal, setSendWAModal] = useState<{
    inv: InvoiceRow;
    message: string;
    previewCaption: string;
    sendQris: boolean;
    previews: Array<{ id: string; file: File; url: string; name: string; size: number }>;
  } | null>(null);
  const previewInputRef = useRef<HTMLInputElement | null>(null);
  const [dragOverSS, setDragOverSS] = useState(false);
  const [confirmPayModal, setConfirmPayModal] = useState<{ inv: InvoiceRow; amount: string; ref: string; notes: string } | null>(null);

  // Worker job publish form
  const [jobFee, setJobFee] = useState('100000');
  const [jobCat, setJobCat] = useState('umum');
  const [jobSkill, setJobSkill] = useState('makalah');
  const [jobDeadline, setJobDeadline] = useState('');
  const [jobSummary, setJobSummary] = useState('');

  // Stage 3 structured detail inline editor & history
  const [editStage3Open, setEditStage3Open] = useState(false);
  const [editTopic, setEditTopic] = useState('');
  const [editPages, setEditPages] = useState('');
  const [editSpec, setEditSpec] = useState('');
  const [savingStage3, setSavingStage3] = useState(false);
  const [showChangeHist, setShowChangeHist] = useState(false);

  // Fast-track owner self-complete queue
  const [uploading, setUploading] = useState(false);
  const [selectedAssets, setSelectedAssets] = useState<Record<string, { checked: boolean; caption: string; send_as: 'document' | 'media' }>>({});
  const [ownerDoneNotes, setOwnerDoneNotes] = useState('');
  const [ownerCompleteModalOpen, setOwnerCompleteModalOpen] = useState(false);

  // Reference upload (in Files tab)
  const [refWorkerVisible, setRefWorkerVisible] = useState(true);

  // QC confirmation dialog (Worker submissions only)
  const [qcModal, setQcModal] = useState<{ sub: SubmissionRow; decision: 'approved' | 'revision_requested'; notes: string } | null>(null);

  // Post-delivery / Revision form
  const [revOpen, setRevOpen] = useState(false);
  const [revNotes, setRevNotes] = useState('');
  const [revAddon, setRevAddon] = useState('0');
  const [copiedCard, setCopiedCard] = useState<'order' | 'revision' | null>(null);
  const [summarizingNotes, setSummarizingNotes] = useState(false);

  const copyToClipboard = useCallback(async (text: string, kind: 'order' | 'revision') => {
    try {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const ta = document.createElement('textarea');
        ta.value = text;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.focus();
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
      }
      setCopiedCard(kind);
      window.setTimeout(() => setCopiedCard((prev) => (prev === kind ? null : prev)), 2000);
      toast.success(kind === 'order' ? 'Catatan Order disalin (tanpa data pribadi klien).' : 'Catatan Revisi disalin (siap tempel ke worker).');
    } catch {
      toast.error('Gagal menyalin teks ke clipboard.');
    }
  }, [toast]);

  const handleRefreshSummaryFromChat = useCallback(async () => {
    if (!orderId) return;
    setSummarizingNotes(true);
    try {
      await apiFetch(`/api/v1/orders/${orderId}/summarize-notes`, { method: 'POST' });
      await load();
      toast.success('Catatan Order berhasil diperbarui dari riwayat chat.');
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal merangkum catatan order dari chat.');
    } finally {
      setSummarizingNotes(false);
    }
  }, [orderId, toast]);

  // Refund & Cancel
  const [refundOpen, setRefundOpen] = useState(false);
  const [refundPayId, setRefundPayId] = useState('');
  const [refundAmt, setRefundAmt] = useState('');
  const [refundReason, setRefundReason] = useState('');
  const [cancelOpen, setCancelOpen] = useState(false);
  const [cancelModalOpen, setCancelModalOpen] = useState(false);
  const [cancelReason, setCancelReason] = useState('');
  const [cancelNotifyWA, setCancelNotifyWA] = useState(true);
  const [cancelMessage, setCancelMessage] = useState('');
  const [cancelMessageDirty, setCancelMessageDirty] = useState(false);
  const [cancelling, setCancelling] = useState(false);

  const buildDefaultCancelMessage = useCallback((ord: OrderInfo, reason: string) => {
    const labelBase = ord.client_order_label?.trim()
      ? ord.title?.trim()
        ? `${ord.client_order_label.trim()} — ${ord.title.trim()}`
        : ord.client_order_label.trim()
      : ord.title?.trim() || 'pesanan Anda';
    const r = reason.trim();
    if (r) {
      return `Halo Kak, kami informasikan bahwa pesanan ${labelBase} telah dibatalkan.\n\nAlasan: ${r}\n\nJika Kakak ingin memesan kembali atau ada yang ingin ditanyakan, silakan hubungi kami kapan saja ya 😊`;
    }
    return `Halo Kak, kami informasikan bahwa pesanan ${labelBase} telah dibatalkan.\n\nJika Kakak ingin memesan kembali atau ada yang ingin ditanyakan, silakan hubungi kami kapan saja ya 😊`;
  }, []);

  const openCancelModal = useCallback(() => {
    if (!data?.order) return;
    setCancelReason('');
    setCancelNotifyWA(true);
    setCancelMessageDirty(false);
    setCancelMessage(buildDefaultCancelMessage(data.order, ''));
    setCancelModalOpen(true);
  }, [data, buildDefaultCancelMessage]);

  const load = useCallback(async () => {
    if (!orderId) return;
    try {
      const res = await apiFetch<OrderDetailPayload>(`/api/v1/orders/${orderId}`);
      setData(res);
      setBDeliv(res.brief?.deliverables || res.order.title);
      setBSpecs(res.brief?.specs || '');
      setBOwnerNotes(res.brief?.owner_notes || '');
      setBWorkerSum(res.brief?.worker_visible_summary || res.order.title);
      setQScope(res.quotes?.[0]?.scope || res.order.title);
      setQSubtotal(String(res.order.total_amount || 0));
      setQDiscount(String(res.order.discount_amount || 0));
      setQDPPct(String(res.order.dp_percent || 30));
      setJobSummary(res.brief?.worker_visible_summary || res.order.title);
      if (res.assignment?.executor_type === 'worker' && res.assignment.status !== 'approved') {
        setExecMode('worker');
      }
      if (res.order.remaining_amount > 0 && res.order.paid_amount > 0) {
        setInvType('settlement');
      }
      if (res.payments?.length && !refundPayId) {
        setRefundPayId(res.payments[0].id);
      }
    } catch (e) {
      setErr(e instanceof ApiError ? e.message : 'Gagal memuat detail pesanan.');
    } finally {
      setLoading(false);
    }
  }, [orderId]);

  useEffect(() => {
    setLoading(true);
    setErr('');
    setRevOpen(false);
    setSelectedAssets({});
    void load();
  }, [orderId]);

  useEffect(() => {
    apiFetch<{ configured: boolean; enabled: boolean }>('/api/v1/settings/qris')
      .then((cfg) => setQrisEnabled(Boolean(cfg.configured && cfg.enabled)))
      .catch(() => setQrisEnabled(false));
  }, []);

  const refresh = async () => {
    await load();
    onChanged?.();
  };

  const handleSaveBrief = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch(`/api/v1/orders/${orderId}/brief`, {
        method: 'POST',
        body: JSON.stringify({
          deliverables: bDeliv,
          specs: bSpecs,
          owner_notes: bOwnerNotes,
          worker_visible_summary: bWorkerSum,
        }),
      });
      toast.success('Brief versi baru berhasil disimpan.');
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan brief.');
    }
  };

  const handleApprovePrice = async (reject = false) => {
    try {
      await apiFetch(`/api/v1/orders/${orderId}/approve-price`, {
        method: 'POST',
        body: JSON.stringify({
          scope: qScope,
          subtotal: Number(qSubtotal) || 0,
          discount: Number(qDiscount) || 0,
          dp_percent: Number(qDPPct) || 30,
          notes: qNotes,
          reject,
        }),
      });
      toast.success(reject ? 'Permintaan harga khusus ditolak.' : 'Harga penawaran berhasil diperbarui.');
      setQNotes('');
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal memproses harga penawaran.');
    }
  };

  const createQuickInvoice = async (type: 'dp' | 'full' | 'settlement' | 'addon', addonAmt?: number) => {
    try {
      const payload: Record<string, unknown> = { invoice_type: type };
      if (type === 'addon') payload.amount = addonAmt || 0;
      const res = await apiFetch<{ invoice_code: string; amount: number; reused: boolean }>(`/api/v1/orders/${orderId}/invoices`, {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      toast.success(`Invoice ${res.invoice_code} (${formatRupiah(res.amount)}) ${res.reused ? 'dipakai ulang' : 'siap dikirim ke WA'}.`);
      setInvAddonAmt('');
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membuat invoice.');
    }
  };

  const closeSendWAModal = useCallback(() => {
    setSendWAModal((prev) => {
      if (prev) {
        prev.previews.forEach((p) => URL.revokeObjectURL(p.url));
      }
      return null;
    });
    setDragOverSS(false);
  }, []);

  const appendPreviewFiles = useCallback(async (rawFiles: File[], sourceLabel: string) => {
    const imgs = rawFiles.filter((f) => f.type.startsWith('image/'));
    if (imgs.length === 0) {
      toast.error('File harus berupa gambar (PNG/JPG/WebP).');
      return;
    }
    const normalized = await Promise.all(imgs.map((f) => normalizeImageFileForUpload(f)));
    let added = 0;
    let skippedLimit = false;
    setSendWAModal((prev) => {
      if (!prev) return prev;
      const remaining = Math.max(0, MAX_PREVIEW_IMAGES - prev.previews.length);
      if (remaining === 0) {
        skippedLimit = true;
        return prev;
      }
      const picked = normalized.slice(0, remaining);
      if (normalized.length > remaining) skippedLimit = true;
      added = picked.length;
      const nextItems = picked.map((f) => ({
        id: `${Date.now()}-${Math.random().toString(36).slice(2, 8)}`,
        file: f,
        url: URL.createObjectURL(f),
        name: f.name || 'screenshot.png',
        size: f.size,
      }));
      return { ...prev, previews: [...prev.previews, ...nextItems] };
    });
    if (added > 0) {
      toast.success(`${added} gambar SS ditambahkan (${sourceLabel}).`);
    }
    if (skippedLimit) {
      toast.info(`Maksimal ${MAX_PREVIEW_IMAGES} gambar SS per pengiriman.`);
    }
  }, [toast]);

  const removePreviewImage = (id: string) => {
    setSendWAModal((prev) => {
      if (!prev) return prev;
      const found = prev.previews.find((p) => p.id === id);
      if (found) URL.revokeObjectURL(found.url);
      return { ...prev, previews: prev.previews.filter((p) => p.id !== id) };
    });
  };

  useEffect(() => {
    if (!sendWAModal) return;
    const onPaste = (e: ClipboardEvent) => {
      const items = Array.from(e.clipboardData?.items || []);
      const imgFiles: File[] = [];
      for (const item of items) {
        if (item.type.startsWith('image/')) {
          const f = item.getAsFile();
          if (f) imgFiles.push(f);
        }
      }
      if (imgFiles.length > 0) {
        e.preventDefault();
        void appendPreviewFiles(imgFiles, 'Ctrl+V');
      }
    };
    window.addEventListener('paste', onPaste);
    return () => window.removeEventListener('paste', onPaste);
  }, [Boolean(sendWAModal), appendPreviewFiles]);

  const openSendWAModal = (inv: InvoiceRow) => {
    if (!data) return;
    const invTypeLow = (inv.invoice_type || '').toLowerCase();
    const isSettlement = invTypeLow === 'settlement' || invTypeLow === 'addon';
    const msg = isSettlement
      ? `Silakan Kak payment sisanya sebesar ${formatRupiah(inv.amount)} ya 😊 Setelah terkonfirmasi, file hasilnya akan otomatis terkirim.`
      : invTypeLow === 'dp'
        ? `Silakan Kak untuk DP sebesar ${formatRupiah(inv.amount)} ya 😊 Kalau sudah transfer, kabari kami saja.`
        : `Silakan Kak untuk pembayaran sebesar ${formatRupiah(inv.amount)} ya 😊 Kalau sudah transfer, kabari kami saja.`;
    const previewCaption = isSettlement
      ? 'Tugasnya sudah selesai ya Kak 😊 Ini cuplikan/SS hasilnya.'
      : 'Berikut cuplikan hasilnya ya Kak 😊';
    setSendWAModal((prev) => {
      if (prev) prev.previews.forEach((p) => URL.revokeObjectURL(p.url));
      return { inv, message: msg, previewCaption, sendQris: qrisEnabled, previews: [] };
    });
  };

  const sendInvoiceDirect = async (inv: InvoiceRow) => {
    openSendWAModal(inv);
  };

  const createAndSendInvoice = async (type: 'dp' | 'full' | 'settlement' | 'addon', addonAmt?: number) => {
    setSendingInv(type);
    try {
      const payload: Record<string, unknown> = { invoice_type: type };
      if (type === 'addon') payload.amount = addonAmt || 0;
      const res = await apiFetch<{ id: string; invoice_code: string; amount: number; reused: boolean }>(`/api/v1/orders/${orderId}/invoices`, {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      setInvAddonAmt('');
      await refresh();
      openSendWAModal({
        id: res.id,
        invoice_code: res.invoice_code,
        invoice_type: type,
        amount: res.amount,
        status: 'pending',
        payment_url: '',
        expires_at: null,
        paid_at: null,
      });
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyiapkan tagihan pelunasan.');
    } finally {
      setSendingInv(null);
    }
  };

  const handleConfirmSendWA = async () => {
    if (!sendWAModal || sendingInv) return;
    setSendingInv(sendWAModal.inv.id);
    try {
      let res: { preview_count?: number; with_qris?: boolean };
      if (sendWAModal.previews.length > 0) {
        const fd = new FormData();
        fd.append('message', sendWAModal.message);
        fd.append('preview_caption', sendWAModal.previewCaption);
        fd.append('send_qris', sendWAModal.sendQris ? 'true' : 'false');
        if (deviceId) fd.append('device_id', deviceId);
        sendWAModal.previews.forEach((p) => fd.append('preview_images', p.file, p.name));
        res = await apiFetch<{ preview_count?: number; with_qris?: boolean }>(
          `/api/v1/orders/${orderId}/invoices/${sendWAModal.inv.id}/send-wa`,
          { method: 'POST', body: fd }
        );
      } else {
        res = await apiFetch<{ preview_count?: number; with_qris?: boolean }>(
          `/api/v1/orders/${orderId}/invoices/${sendWAModal.inv.id}/send-wa`,
          {
            method: 'POST',
            body: JSON.stringify({
              message: sendWAModal.message,
              send_qris: sendWAModal.sendQris,
              device_id: deviceId,
            }),
          }
        );
      }
      const ssTxt = res.preview_count ? `${res.preview_count} gambar SS + ` : '';
      toast.success(
        sendWAModal.sendQris
          ? `${ssTxt}QRIS ${sendWAModal.inv.invoice_code} (${formatRupiah(sendWAModal.inv.amount)}) terkirim ke WA!`
          : `${ssTxt}Invoice ${sendWAModal.inv.invoice_code} terkirim ke WhatsApp pelanggan.`
      );
      closeSendWAModal();
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mengirim invoice ke WhatsApp.');
    } finally {
      setSendingInv(null);
    }
  };

  const handleConfirmManualPayment = async () => {
    if (!confirmPayModal) return;
    try {
      const res = await apiFetch<{ status: string; payment_status?: string; delivery?: { sent_count?: number } }>(
        `/api/v1/orders/${orderId}/invoices/${confirmPayModal.inv.id}/confirm-manual`,
        {
          method: 'POST',
          body: JSON.stringify({
            amount: Number(confirmPayModal.amount) || confirmPayModal.inv.amount,
            transfer_ref: confirmPayModal.ref.trim(),
            notes: confirmPayModal.notes.trim(),
          }),
        }
      );
      if (res.status === 'verified') {
        toast.success(
          `Pembayaran diverifikasi (${PAY_STATUS_LABEL[res.payment_status || ''] || res.payment_status})${res.delivery?.sent_count ? ` · ${res.delivery.sent_count} file hasil langsung dikirim ke WA!` : '.'}`
        );
      } else {
        toast.info(`Pembayaran tercatat dengan status ${res.status} (masuk antrean rekonsiliasi).`);
      }
      setConfirmPayModal(null);
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mengonfirmasi pembayaran.');
    }
  };

  const handlePublishJob = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      await apiFetch(`/api/v1/orders/${orderId}/publish-job`, {
        method: 'POST',
        body: JSON.stringify({
          worker_fee: Number(jobFee) || 0,
          category: jobCat,
          required_skill: jobSkill,
          public_summary: jobSummary,
          deadline_at: jobDeadline ? new Date(jobDeadline).toISOString() : undefined,
        }),
      });
      toast.success('Tugas berhasil diterbitkan ke bursa worker.');
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menerbitkan tugas.');
    }
  };

  const handleUploadFiles = async (e: React.ChangeEvent<HTMLInputElement>, kind: 'worker_result' | 'customer_input', workerVisible = true) => {
    const files = Array.from(e.target.files || []);
    if (!files.length) return;
    setUploading(true);
    try {
      const addedIds: string[] = [];
      for (const file of files) {
        const fd = new FormData();
        fd.append('file', file);
        fd.append('kind', kind);
        fd.append('is_worker_visible', String(workerVisible));
        const resp = await fetch(`/api/v1/orders/${orderId}/assets`, { method: 'POST', credentials: 'include', body: fd });
        if (!resp.ok) throw new Error(`Unggah "${file.name}" gagal (HTTP ${resp.status})`);
        const created = (await resp.json()) as { id: string };
        if (kind === 'worker_result' && created.id) addedIds.push(created.id);
      }
      if (addedIds.length > 0) {
        setSelectedAssets((prev) => {
          const next = { ...prev };
          addedIds.forEach((aid) => {
            next[aid] = { checked: true, caption: '', send_as: 'document' };
          });
          return next;
        });
      }
      toast.success(`${files.length} file berhasil diunggah.`);
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof Error ? e2.message : 'Gagal mengunggah file.');
    } finally {
      setUploading(false);
      e.target.value = '';
    }
  };

  const handleOwnerComplete = async () => {
    const files = Object.entries(selectedAssets)
      .filter(([, v]) => v.checked)
      .map(([asset_id, v], idx) => ({
        asset_id,
        sort_order: idx + 1,
        caption: v.caption,
        send_as: v.send_as,
      }));
    if (files.length === 0) {
      toast.error('Unggah atau centang minimal 1 file hasil terlebih dahulu.');
      setOwnerCompleteModalOpen(false);
      return;
    }
    try {
      const res = await apiFetch<{
        version: number;
        delivery_locked: boolean;
        settlement_invoice?: string;
        delivery?: { sent_count?: number; order_closed?: boolean };
      }>(`/api/v1/orders/${orderId}/owner-complete`, {
        method: 'POST',
        body: JSON.stringify({ files, notes: ownerDoneNotes || 'Diselesaikan langsung oleh owner' }),
      });
      setSelectedAssets({});
      setOwnerDoneNotes('');
      setOwnerCompleteModalOpen(false);
      if (res.delivery_locked) {
        toast.info(`Hasil v${res.version} selesai! File terkunci sampai pelunasan (${res.settlement_invoice || 'tagihan sisa'} siap dikirim ke WA).`);
      } else {
        toast.success(`Hasil v${res.version} selesai & ${res.delivery?.sent_count ?? 0} file langsung dikirim ke WhatsApp${res.delivery?.order_closed ? ' · Pesanan selesai!' : '.'}`);
      }
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyelesaikan hasil final.');
    }
  };

  const handleConfirmQC = async () => {
    if (!qcModal) return;
    try {
      const res = await apiFetch<{
        decision: string;
        delivery_locked?: boolean;
        settlement_invoice?: string;
        delivery?: { sent_count?: number };
      }>(`/api/v1/orders/${orderId}/reviews`, {
        method: 'POST',
        body: JSON.stringify({
          submission_id: qcModal.sub.id,
          decision: qcModal.decision,
          notes: qcModal.notes,
        }),
      });
      if (qcModal.decision === 'revision_requested') {
        toast.info(`Permintaan revisi dikirim untuk v${qcModal.sub.version}.`);
      } else if (res.delivery_locked) {
        toast.info(`Hasil v${qcModal.sub.version} disetujui! Pengiriman terkunci sampai pelunasan (${res.settlement_invoice || 'tagihan pelunasan'}).`);
      } else {
        toast.success(`Hasil v${qcModal.sub.version} disetujui & ${res.delivery?.sent_count ?? 0} file dikirim ke WhatsApp.`);
      }
      setQcModal(null);
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal menyimpan keputusan QC.');
    }
  };

  const handleRequestRevision = async (e: React.FormEvent) => {
    e.preventDefault();
    try {
      const feeNum = Math.max(0, Number(revAddon) || 0);
      const res = await apiFetch<{ order_status: string; addon_invoice?: string }>(`/api/v1/orders/${orderId}/revisions`, {
        method: 'POST',
        body: JSON.stringify({ notes: revNotes.trim(), addon_fee: feeNum }),
      });
      setRevOpen(false); setRevNotes(''); setRevAddon('0');
      toast.success(
        feeNum > 0
          ? `Revisi berbayar dibuka kembali! Invoice ${res.addon_invoice || 'revisi'} (${formatRupiah(feeNum)}) dibuat — file revisi akan terkunci sampai dilunasi.`
          : 'Revisi gratis dibuka kembali! Unggah file revisi lalu klik Selesaikan & Kirim Revisi agar langsung terkirim ke WA.'
      );
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mencatat revisi.');
    }
  };

  const handleTriggerDeliver = async () => {
    try {
      const res = await apiFetch<{ sent_count: number; total_files: number; order_closed: boolean }>(`/api/v1/orders/${orderId}/deliver`, { method: 'POST' });
      toast.success(`Pengiriman diproses: ${res.sent_count}/${res.total_files} file terkirim${res.order_closed ? ' · Pesanan selesai!' : '.'}`);
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Syarat pengiriman belum terpenuhi.');
    }
  };

  const handleReconcileDelivery = async (delId: string, action: 'mark_sent' | 'retry') => {
    try {
      await apiFetch(`/api/v1/deliveries/${delId}/reconcile`, {
        method: 'POST',
        body: JSON.stringify({ action }),
      });
      toast.success(`Rekonsiliasi pengiriman (${action}) berhasil dijalankan.`);
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal merekonsiliasi pengiriman.');
    }
  };

  const handleRefund = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!refundPayId) return;
    try {
      await apiFetch(`/api/v1/orders/${orderId}/refunds`, {
        method: 'POST',
        body: JSON.stringify({ payment_id: refundPayId, amount: Number(refundAmt) || 0, reason: refundReason }),
      });
      setRefundOpen(false); setRefundAmt(''); setRefundReason('');
      toast.success('Refund dicatat & penyesuaian komisi diproses.');
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal mencatat refund.');
    }
  };

  const handleCancelOrder = async (e: React.FormEvent) => {
    e.preventDefault();
    if (cancelling) return;
    setCancelling(true);
    try {
      const res = await apiFetch<{
        status: string;
        notified?: boolean;
        notify_error?: string;
      }>(`/api/v1/orders/${orderId}/cancel`, {
        method: 'POST',
        body: JSON.stringify({
          reason: cancelReason.trim(),
          device_id: deviceId || undefined,
          notify_customer: cancelNotifyWA,
          custom_message: cancelNotifyWA ? cancelMessage.trim() : '',
        }),
      });
      setCancelOpen(false);
      setCancelModalOpen(false);
      setCancelReason('');
      setCancelMessageDirty(false);
      if (cancelNotifyWA && res.notified) {
        toast.success('Pesanan dibatalkan & pemberitahuan terkirim ke WhatsApp klien.');
      } else if (cancelNotifyWA && !res.notified) {
        toast.error(`Pesanan dibatalkan, tetapi pesan WA gagal dikirim: ${res.notify_error || 'koneksi WA terputus'}`);
      } else {
        toast.success('Pesanan dibatalkan & jadwal pengingat terkait dihentikan.');
      }
      await refresh();
    } catch (e2) {
      toast.error(e2 instanceof ApiError ? e2.message : 'Gagal membatalkan pesanan.');
    } finally {
      setCancelling(false);
    }
  };

  if (loading) {
    return <div className="pop-card h-36 animate-pulse bg-paper-muted" />;
  }
  if (!data) {
    return <div className="pop-card bg-danger-bg p-4 text-xs font-black text-danger">{err || 'Pesanan tidak ditemukan.'}</div>;
  }

  const { order, quotes, invoices, payments, assignment, brief, assets, submissions, deliveries } = data;
  const approvedSub = submissions.find((s) => s.id === order.approved_submission_id);
  const latestSub = submissions[0];
  const isDeliveryUnlocked = order.status !== 'cancelled' && order.payment_status === 'paid_full' && order.remaining_amount === 0 && Boolean(order.approved_submission_id);
  const pendingInitialInv = invoices.find((i) => i.status !== 'paid' && (i.invoice_type === 'dp' || i.invoice_type === 'full'));
  const pendingSettlementInv =
    invoices.find((i) => i.status !== 'paid' && (i.invoice_type === 'addon' || i.invoice_type === 'settlement')) ||
    invoices.find((i) => i.status !== 'paid');
  const resultAssets = assets.filter((a) => a.kind === 'worker_result');
  const checkedCount = Object.values(selectedAssets).filter((v) => v.checked).length;
  const isRevisionMode = assignment?.status === 'revision_requested';
  const revAddonNum = Number(revAddon) || 0;

  // 5-step stepper state
  const step1Done = order.payment_status === 'dp_paid' || order.payment_status === 'paid_full';
  const step2Done = Boolean(order.approved_submission_id);
  const step3Done = Boolean(order.approved_submission_id);
  const step4Done = Boolean(order.approved_submission_id) && order.payment_status === 'paid_full';
  const step5Done = order.status === 'closed';
  const isCancelled = order.status === 'cancelled';

  const steps = [
    { num: 1, label: compact ? 'Bayar Awal' : 'Pembayaran Awal', done: step1Done, active: !step1Done && !isCancelled },
    { num: 2, label: 'Pengerjaan', done: step2Done, active: step1Done && !step2Done && !isCancelled },
    { num: 3, label: compact ? 'Tugas Selesai' : 'Tugas Selesai (Terkunci)', done: step3Done, active: (assignment?.status === 'awaiting_review' || (step3Done && order.remaining_amount > 0)) && !step4Done && !isCancelled },
    { num: 4, label: compact ? 'Hasil & Lunas' : 'Hasil & Pelunasan', done: step4Done, active: step3Done && !step4Done && !isCancelled },
    { num: 5, label: 'Selesai', done: step5Done, active: step4Done && !step5Done && !isCancelled },
  ];

  const renderRevisionForm = (onCancel?: () => void) => (
    <form onSubmit={handleRequestRevision} className="mt-2.5 space-y-2 rounded-[10px] border-2 border-ink bg-paper p-3 text-left">
      <label className="block text-[11px] font-black uppercase text-ink">
        Instruksi / Catatan Revisi
        <textarea
          required
          rows={2}
          placeholder="Contoh: Ubah warna background halaman 1 & perbaiki typo judul…"
          value={revNotes}
          onChange={(e) => setRevNotes(e.target.value)}
          className="pop-focus mt-0.5 w-full rounded-[8px] border-2 border-ink bg-paper p-2 text-xs font-bold"
        />
      </label>
      <label className="block text-[11px] font-black uppercase text-ink">
        Biaya Tambahan Revisi (Rp) — isi 0 jika gratis
        <input
          type="number"
          min={0}
          value={revAddon}
          onChange={(e) => setRevAddon(e.target.value)}
          className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
        />
      </label>
      <div className={cn('rounded-[8px] border border-ink px-2.5 py-1.5 text-[11px] font-bold', revAddonNum > 0 ? 'bg-lemon-soft' : 'bg-success-bg text-success')}>
        {revAddonNum > 0
          ? `Berbayar: otomatis buat Invoice Revisi ${formatRupiah(revAddonNum)}. File revisi akan terkunci sampai lunas baru terkirim ke WA.`
          : 'Gratis (Rp0): setelah Anda unggah file revisi & klik Selesaikan, file otomatis langsung terkirim ke WA.'}
      </div>
      <div className="flex justify-end gap-2">
        {onCancel && (
          <button type="button" onClick={onCancel} className="pop-btn bg-paper px-3 py-1.5 text-xs">Batal</button>
        )}
        <button type="submit" className="pop-btn bg-lemon px-3.5 py-1.5 text-xs">
          {revAddonNum > 0 ? 'Buka Revisi Berbayar' : 'Buka Revisi Gratis'}
        </button>
      </div>
    </form>
  );

  return (
    <div className={cn('space-y-3', !compact && 'mx-auto max-w-5xl space-y-4')}>
      {/* Header Card (hidden inside Chat accordion to prevent duplication) */}
      {hideHeader ? (
        <div className="flex flex-wrap items-center justify-between gap-2 rounded-[10px] border border-ink/40 bg-paper px-2.5 py-1.5 text-[11px] font-bold">
          <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-0.5 text-ink/80">
            <span>Total <strong className="font-black text-ink">{formatRupiah(order.net_amount)}</strong></span>
            <span>· Sisa <strong className={cn('font-black', order.remaining_amount > 0 ? 'text-danger' : 'text-success')}>{formatRupiah(order.remaining_amount)}</strong></span>
          </div>
          <div className="flex shrink-0 items-center gap-1.5">
            {order.status !== 'closed' && order.status !== 'cancelled' && (
              <button
                type="button"
                onClick={openCancelModal}
                className="inline-flex shrink-0 items-center gap-1 rounded-full border border-ink bg-danger-bg px-2 py-0.5 text-[10px] font-black text-danger transition-colors hover:bg-danger hover:text-paper"
              >
                <XCircle className="h-3 w-3" /> Batalkan
              </button>
            )}
            <button
              type="button"
              onClick={() => navigate(`/orders/${order.id}`)}
              className="inline-flex shrink-0 items-center gap-0.5 rounded-full border border-ink bg-paper-muted px-2 py-0.5 text-[10px] font-black text-ink hover:bg-mint-soft"
            >
              Detail Penuh <ExternalLink className="h-2.5 w-2.5" />
            </button>
          </div>
        </div>
      ) : (
        <div className={cn('rounded-[12px] border-2 border-ink bg-paper', compact ? 'p-3' : 'pop-card p-4')}>
          <div className={cn('flex flex-wrap items-start justify-between gap-2')}>
            <div className="min-w-0 flex-1">
              {!compact && (
                <button type="button" onClick={() => navigate('/orders')} className="mb-1.5 inline-flex items-center gap-1 text-xs font-black text-ink/70 hover:text-ink">
                  <ArrowLeft className="h-3.5 w-3.5" /> Daftar Pesanan
                </button>
              )}
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="rounded-full border-2 border-ink bg-lemon px-2 py-0.5 text-[10px] font-black">{order.order_code}</span>
                {order.is_repeat_order && <span className="rounded-full border border-ink bg-lilac-soft px-1.5 py-0.5 text-[9px] font-black">REPEAT</span>}
                {order.needs_owner_price && <span className="rounded-full border border-ink bg-danger-bg px-1.5 py-0.5 text-[9px] font-black text-danger">BUTUH HARGA</span>}
                {order.agent_stage && (
                  <span className="rounded-full border border-ink bg-mint-soft px-2 py-0.5 text-[9px] font-black">
                    TAHAP 1: {order.agent_stage.replace(/_/g, ' ')}
                  </span>
                )}
                {compact && (
                  <button
                    type="button"
                    onClick={() => navigate(`/orders/${order.id}`)}
                    className="ml-auto inline-flex items-center gap-0.5 rounded-full border border-ink bg-paper-muted px-2 py-0.5 text-[10px] font-black hover:bg-mint-soft"
                  >
                    Detail Penuh <ExternalLink className="h-2.5 w-2.5" />
                  </button>
                )}
              </div>
              <h2 className={cn('mt-1 font-black text-ink', compact ? 'truncate text-sm' : 'text-2xl')}>{order.title}</h2>
              <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-[11px] font-bold text-ink/70">
                {!compact && <span>{order.customer_name} ({order.customer_phone}) ·</span>}
                <span>Total {formatRupiah(order.net_amount)}</span>
                <span>· Sisa {formatRupiah(order.remaining_amount)}</span>
                {!compact && order.deadline_at && <span>· Tenggat {formatDateTimeID(order.deadline_at, timezone)} WIB</span>}
              </div>
            </div>

            {!compact && (
              <div className="flex flex-wrap items-center gap-2">
                {order.status !== 'closed' && order.status !== 'cancelled' && (
                  <button
                    type="button"
                    onClick={openCancelModal}
                    className="pop-btn inline-flex items-center gap-1.5 bg-danger-bg px-3 py-1.5 text-xs text-danger hover:bg-danger hover:text-paper"
                  >
                    <XCircle className="h-3.5 w-3.5" /> Batalkan Order
                  </button>
                )}
                <button
                  type="button"
                  onClick={() => navigate(`/inbox?jid=${encodeURIComponent(order.customer_wa_jid)}`)}
                  className="pop-btn inline-flex items-center gap-1.5 bg-mint px-3 py-1.5 text-xs"
                >
                  <MessageSquare className="h-3.5 w-3.5" /> Buka Chat WA
                </button>
              </div>
            )}
          </div>

          <div className="mt-2 flex flex-wrap gap-1">
            <span className="rounded-full border border-ink bg-paper-muted px-2 py-0.5 text-[10px] font-black">
              Order: {ORDER_STATUS_LABEL[order.status] || order.status}
            </span>
            <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', order.payment_status === 'paid_full' ? 'bg-success-bg text-success' : order.payment_status === 'dp_paid' ? 'bg-lemon-soft' : 'bg-danger-bg text-danger')}>
              Bayar: {PAY_STATUS_LABEL[order.payment_status] || order.payment_status}
            </span>
            <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[10px] font-black">
              Kerja: {JOB_STATUS_LABEL[assignment?.status || 'pending_assignment'] || assignment?.status}
            </span>
          </div>
        </div>
      )}

      {/* 4-Step Horizontal Circular Dot-Flow Tracker */}
      <div
        className={cn(
          'rounded-[12px] border-2 border-ink bg-paper shadow-pop-sm',
          compact ? 'px-2 py-2.5' : 'px-4 py-3.5'
        )}
        role="list"
        aria-label="Alur status pesanan"
      >
        <div className="flex items-start">
          {steps.map((st, idx) => {
            const isCancelled = order.status === 'cancelled';
            const lineDone = st.done && !isCancelled;
            return (
              <div key={st.num} role="listitem" className="relative flex flex-1 flex-col items-center">
                {/* Left connector line */}
                {idx > 0 && (
                  <span
                    aria-hidden="true"
                    className={cn(
                      'absolute right-1/2 w-1/2 -translate-y-1/2',
                      compact ? 'top-[14px]' : 'top-[16px]',
                      steps[idx - 1].done && !isCancelled
                        ? 'h-[3px] bg-ink'
                        : 'border-t-2 border-dashed border-ink/30'
                    )}
                  />
                )}
                {/* Right connector line */}
                {idx < steps.length - 1 && (
                  <span
                    aria-hidden="true"
                    className={cn(
                      'absolute left-1/2 w-1/2 -translate-y-1/2',
                      compact ? 'top-[14px]' : 'top-[16px]',
                      lineDone ? 'h-[3px] bg-ink' : 'border-t-2 border-dashed border-ink/30'
                    )}
                  />
                )}

                {/* Circle node */}
                <span
                  aria-current={st.active ? 'step' : undefined}
                  className={cn(
                    'relative z-10 flex items-center justify-center rounded-full border-2 border-ink transition-all',
                    compact ? 'h-7 w-7' : 'h-8 w-8',
                    isCancelled
                      ? 'bg-danger-bg text-danger'
                      : st.done
                      ? 'bg-mint text-ink shadow-pop-sm'
                      : st.active
                      ? 'bg-lemon text-ink ring-4 ring-lemon/60 shadow-pop-sm'
                      : 'bg-paper text-ink/40'
                  )}
                >
                  {isCancelled ? (
                    <span className="h-2 w-2 rounded-full bg-danger" />
                  ) : st.done ? (
                    <Check className={compact ? 'h-3.5 w-3.5' : 'h-4 w-4'} strokeWidth={3} />
                  ) : st.active ? (
                    <span className="h-2.5 w-2.5 rounded-full bg-ink" />
                  ) : (
                    <span className="h-2 w-2 rounded-full bg-ink/25" />
                  )}
                </span>

                {/* Label */}
                <span
                  className={cn(
                    'mt-1.5 px-0.5 text-center font-black leading-tight',
                    compact ? 'text-[10px]' : 'text-[11px]',
                    isCancelled
                      ? 'text-danger/80'
                      : st.done
                      ? 'text-success'
                      : st.active
                      ? 'text-ink'
                      : 'text-ink/50'
                  )}
                >
                  {st.label}
                </span>
              </div>
            );
          })}
        </div>
      </div>

      {/* === STAGE 3: NOMOR KLIEN, GRUP, DETAIL TERSTRUKTUR & RIWAYAT === */}
      <div className={cn('rounded-[12px] border-2 border-ink bg-paper p-3 space-y-2', compact ? 'text-[11px]' : 'text-xs')}>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-1.5">
            {order.client_order_label && (
              <span className="rounded border border-ink bg-lemon px-2 py-0.5 text-[10px] font-black text-ink">
                {order.client_order_label}
              </span>
            )}
            <span className="rounded border border-ink/40 bg-paper-muted px-1.5 py-0.5 text-[10px] font-bold text-ink/75">
              ID: {order.order_code}
            </span>
            {order.group_code && (
              <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[10px] font-black text-ink">
                {order.group_code} (#{order.group_position || 1})
              </span>
            )}
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={() => {
                setEditTopic(order.topic || '');
                setEditPages(order.page_count ? String(order.page_count) : '');
                setEditSpec(order.special_instructions || '');
                setEditStage3Open((v) => !v);
              }}
              className="rounded-[6px] border border-ink bg-mint-soft px-2 py-0.5 text-[10px] font-black hover:bg-mint"
            >
              {editStage3Open ? 'Tutup' : 'Ubah Detail'}
            </button>
            {Array.isArray(data.change_history) && data.change_history.length > 0 && (
              <button
                type="button"
                onClick={() => setShowChangeHist((v) => !v)}
                className="rounded-[6px] border border-ink bg-paper-muted px-2 py-0.5 text-[10px] font-black hover:bg-lemon-soft"
              >
                Riwayat ({data.change_history.length})
              </button>
            )}
          </div>
        </div>
        <div className="flex flex-wrap gap-x-4 gap-y-1 text-[11px] font-semibold text-ink/85">
          {order.topic && <span>Topik: <strong className="font-black text-ink">{order.topic}</strong></span>}
          {order.page_count ? <span>Halaman: <strong className="font-black text-ink">{order.page_count}</strong></span> : null}
          {order.special_instructions && <span>Ketentuan: <strong className="font-black text-ink">{order.special_instructions}</strong></span>}
          {Array.isArray(order.missing_fields) && order.missing_fields.length > 0 && (
            <span className="text-danger font-black">Belum lengkap: {order.missing_fields.join(', ')}</span>
          )}
        </div>
        {editStage3Open && (
          <form
            className="grid grid-cols-1 gap-2 rounded-[8px] border border-ink bg-paper-muted p-2 sm:grid-cols-3"
            onSubmit={async (e) => {
              e.preventDefault();
              setSavingStage3(true);
              try {
                await apiFetch(`/api/v1/orders/${orderId}`, {
                  method: 'PATCH',
                  body: JSON.stringify({
                    expected_version: order.version,
                    topic: editTopic,
                    page_count: editPages.trim() ? Number(editPages) : 0,
                    special_instructions: editSpec,
                  }),
                });
                setEditStage3Open(false);
                toast.success('Detail pesanan diperbarui.');
                await refresh();
              } catch (e2) {
                toast.error(e2 instanceof ApiError ? e2.message : 'Gagal memperbarui detail pesanan.');
              } finally {
                setSavingStage3(false);
              }
            }}
          >
            <input
              placeholder="Topik / Judul"
              value={editTopic}
              onChange={(e) => setEditTopic(e.target.value)}
              className="h-8 rounded-[6px] border border-ink bg-paper px-2 text-xs font-bold"
            />
            <input
              type="number"
              min={0}
              placeholder="Jumlah halaman"
              value={editPages}
              onChange={(e) => setEditPages(e.target.value)}
              className="h-8 rounded-[6px] border border-ink bg-paper px-2 text-xs font-bold"
            />
            <div className="flex gap-1.5">
              <input
                placeholder="Ketentuan khusus"
                value={editSpec}
                onChange={(e) => setEditSpec(e.target.value)}
                className="h-8 min-w-0 flex-1 rounded-[6px] border border-ink bg-paper px-2 text-xs font-bold"
              />
              <button type="submit" disabled={savingStage3} className="pop-btn h-8 bg-lemon px-2.5 text-[10px]">
                {savingStage3 ? '…' : 'Simpan'}
              </button>
            </div>
          </form>
        )}
        {showChangeHist && Array.isArray(data.change_history) && data.change_history.length > 0 && (
          <div className="max-h-36 space-y-1 overflow-y-auto rounded-[8px] border border-ink bg-paper-muted p-2">
            {data.change_history.map((ch) => (
              <div key={ch.id} className="flex items-start justify-between gap-2 text-[10px] font-semibold">
                <span>
                  <strong className="font-black text-ink">{ch.action_type}</strong>
                  {ch.note ? ` — ${ch.note}` : ''}
                </span>
                <span className="shrink-0 text-ink/55">{formatDateTimeID(ch.created_at, timezone)}</span>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* === WORKER-READY NOTES: CATATAN ORDER & CATATAN REVISI === */}
      {(() => {
        const orderNotesText = (order.summary_text || brief?.worker_visible_summary || brief?.specs || '').trim();
        const clientInputAssets = assets.filter((a) => a.kind === 'customer_input');
        const latestRevApproval = (data.revision_approvals || []).find((r) => r.status === 'pending' || r.status === 'approved');
        let latestReviewRevText = '';
        for (const sub of submissions) {
          const hit = (sub.reviews || []).find((rv) => rv.decision === 'revision_requested' && rv.notes?.trim());
          if (hit?.notes?.trim()) {
            latestReviewRevText = hit.notes.trim();
            break;
          }
        }
        const revisionNotesText = (
          (assignment?.status === 'revision_requested' && assignment.hold_reason?.trim()) ||
          latestRevApproval?.revision_summary?.trim() ||
          latestReviewRevText ||
          ''
        );
        const revisionBadge = assignment?.status === 'revision_requested'
          ? { label: 'Revisi Aktif', cls: 'bg-lemon text-ink' }
          : latestRevApproval?.status === 'pending'
          ? { label: 'Menunggu ACC Owner', cls: 'bg-lilac-soft text-ink' }
          : { label: 'Tercatat', cls: 'bg-mint-soft text-ink' };

        const orderCopyParts = [
          `[ORDER ${order.order_code}]`,
          `Layanan: ${order.title}`,
          '',
          'Catatan Order:',
          orderNotesText || '(Belum dirangkum)',
        ];
        if (clientInputAssets.length > 0) {
          orderCopyParts.push('', 'File Lampiran Klien:', ...clientInputAssets.map((a) => `- ${a.filename}`));
        }
        const orderCopyText = orderCopyParts.join('\n');
        const revisionCopyText = `[REVISI ${order.order_code}]\nLayanan: ${order.title}\n\nCatatan Revisi:\n${revisionNotesText}`;

        return (
          <div className="space-y-2">
            {/* Card 1: Catatan Order */}
            <section className="rounded-[12px] border-2 border-ink bg-mint-soft/40 p-3 shadow-pop-sm">
              <div className="flex flex-wrap items-center justify-between gap-1.5">
                <div className="flex flex-wrap items-center gap-1.5">
                  <FileText className="h-3.5 w-3.5 text-ink" strokeWidth={2.5} />
                  <h4 className="text-[11px] font-black uppercase tracking-wide text-ink">Catatan Order</h4>
                  {order.summary_version ? (
                    <span className="rounded-full border border-ink bg-paper px-1.5 py-0.5 text-[9px] font-black text-ink">
                      v{order.summary_version}
                    </span>
                  ) : null}
                </div>
                <div className="flex items-center gap-1">
                  <button
                    type="button"
                    disabled={summarizingNotes}
                    onClick={() => void handleRefreshSummaryFromChat()}
                    className="pop-btn inline-flex items-center gap-1 bg-paper px-2 py-1 text-[10px] font-black text-ink hover:bg-lemon-soft disabled:opacity-60"
                    title="Rangkum ulang catatan order dari seluruh riwayat chat"
                  >
                    <RefreshCw className={cn('h-3 w-3', summarizingNotes && 'animate-spin')} />
                    {summarizingNotes ? 'Merangkum…' : 'Perbarui dari Chat'}
                  </button>
                  <button
                    type="button"
                    disabled={!orderNotesText && clientInputAssets.length === 0}
                    onClick={() => void copyToClipboard(orderCopyText, 'order')}
                    className="pop-btn inline-flex items-center gap-1 bg-lemon px-2 py-1 text-[10px] font-black text-ink hover:brightness-95 disabled:opacity-50"
                    title="Salin format siap-tempel untuk worker (tanpa nama/nomor/harga klien)"
                  >
                    {copiedCard === 'order' ? <Check className="h-3 w-3" strokeWidth={3} /> : <Copy className="h-3 w-3" />}
                    {copiedCard === 'order' ? 'Tersalin' : 'Salin'}
                  </button>
                </div>
              </div>

              {orderNotesText ? (
                <div className="mt-2 whitespace-pre-wrap rounded-[8px] border border-ink/25 bg-paper px-2.5 py-2 text-xs font-semibold leading-relaxed text-ink">
                  {orderNotesText}
                </div>
              ) : (
                <div className="mt-2 rounded-[8px] border border-dashed border-ink/30 bg-paper/70 px-2.5 py-2 text-[11px] font-bold text-ink/60">
                  Belum ada ringkasan catatan order. Klik <strong>Perbarui dari Chat</strong> agar AI menyimpulkan kebutuhan order untuk worker.
                </div>
              )}

              {clientInputAssets.length > 0 && (
                <div className="mt-2 flex flex-wrap gap-1">
                  {clientInputAssets.map((a) => (
                    <span
                      key={a.id}
                      className="inline-flex max-w-full items-center gap-1 truncate rounded-full border border-ink bg-paper px-2 py-0.5 text-[10px] font-bold text-ink"
                      title={a.filename}
                    >
                      <Paperclip className="h-2.5 w-2.5 shrink-0" />
                      <span className="truncate">{a.filename}</span>
                    </span>
                  ))}
                </div>
              )}
            </section>

            {/* Card 2: Catatan Revisi (shown when active, pending, or recorded revision exists) */}
            {revisionNotesText && (
              <section className="rounded-[12px] border-2 border-ink bg-lemon-soft/75 p-3 shadow-pop-sm">
                <div className="flex flex-wrap items-center justify-between gap-1.5">
                  <div className="flex flex-wrap items-center gap-1.5">
                    <RotateCcw className="h-3.5 w-3.5 text-ink" strokeWidth={2.5} />
                    <h4 className="text-[11px] font-black uppercase tracking-wide text-ink">Catatan Revisi</h4>
                    <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[9px] font-black', revisionBadge.cls)}>
                      {revisionBadge.label}
                    </span>
                  </div>
                  <button
                    type="button"
                    onClick={() => void copyToClipboard(revisionCopyText, 'revision')}
                    className="pop-btn inline-flex items-center gap-1 bg-mint px-2 py-1 text-[10px] font-black text-ink hover:brightness-95"
                    title="Salin catatan revisi siap-tempel untuk worker"
                  >
                    {copiedCard === 'revision' ? <Check className="h-3 w-3" strokeWidth={3} /> : <Copy className="h-3 w-3" />}
                    {copiedCard === 'revision' ? 'Tersalin' : 'Salin'}
                  </button>
                </div>
                <div className="mt-2 whitespace-pre-wrap rounded-[8px] border border-ink/25 bg-paper px-2.5 py-2 text-xs font-semibold leading-relaxed text-ink">
                  {revisionNotesText}
                </div>
              </section>
            )}
          </div>
        );
      })()}

      {/* === SINGLE PROMINENT "AKSI BERIKUTNYA" CARD === */}
      {order.status === 'cancelled' ? (
        <section className="rounded-[12px] border-2 border-ink bg-danger-bg p-3.5 text-xs font-black text-danger">
          Pesanan ini telah dibatalkan. Jadwal pengingat & pengiriman file dinonaktifkan.
        </section>
      ) : order.status === 'closed' ? (
        <section className={cn('rounded-[12px] border-2 border-ink bg-success-bg', compact ? 'p-3' : 'pop-card p-5')}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <CheckCircle2 className={cn('shrink-0 text-success', compact ? 'h-5 w-5' : 'h-8 w-8')} />
              <div>
                <h3 className={cn('font-black text-success', compact ? 'text-sm' : 'text-lg')}>Pesanan Selesai!</h3>
                <p className="text-[11px] font-bold text-ink/80">
                  Lunas ({formatRupiah(order.paid_amount)}) & file final terkirim ke WA.
                </p>
              </div>
            </div>
            <button type="button" onClick={() => setRevOpen((v) => !v)} className="pop-btn inline-flex items-center gap-1 bg-paper px-3 py-1.5 text-[11px]">
              <RotateCcw className="h-3.5 w-3.5" /> {revOpen ? 'Tutup Form' : 'Catat Revisi'}
            </button>
          </div>
          {revOpen && renderRevisionForm(() => setRevOpen(false))}
        </section>
      ) : order.needs_owner_price ? (
        <section className={cn('rounded-[12px] border-2 border-ink bg-lemon-soft', compact ? 'p-3' : 'pop-card p-5')}>
          <div className="flex items-center gap-1.5 text-[10px] font-black uppercase text-ink/75"><Sparkles className="h-3.5 w-3.5" /> Persetujuan Harga Khusus</div>
          <div className="mt-2 grid grid-cols-1 gap-2 sm:grid-cols-3">
            <label className="text-[10px] font-black uppercase">
              Subtotal (Rp)
              <input type="number" value={qSubtotal} onChange={(e) => setQSubtotal(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
            </label>
            <label className="text-[10px] font-black uppercase">
              Diskon (Rp)
              <input type="number" value={qDiscount} onChange={(e) => setQDiscount(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
            </label>
            <label className="text-[10px] font-black uppercase">
              DP (%)
              <input type="number" min={0} max={100} value={qDPPct} onChange={(e) => setQDPPct(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
            </label>
          </div>
          <label className="mt-2 block text-[10px] font-black uppercase">
            Ruang Lingkup
            <input value={qScope} onChange={(e) => setQScope(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
          </label>
          <div className="mt-2.5 flex flex-wrap gap-2">
            <button type="button" onClick={() => handleApprovePrice(false)} className="pop-btn bg-mint px-3 py-1.5 text-xs">Setujui Harga</button>
            <button type="button" onClick={() => handleApprovePrice(true)} className="pop-btn bg-danger-bg px-3 py-1.5 text-xs text-danger">Tolak</button>
          </div>
        </section>
      ) : order.payment_status === 'unpaid' ? (
        <section className={cn('rounded-[12px] border-2 border-ink bg-lemon-soft', compact ? 'p-3' : 'pop-card p-5')}>
          <div className="text-[10px] font-black uppercase text-ink/75">Langkah 1 · Aksi Berikutnya</div>
          <h3 className={cn('mt-0.5 font-black', compact ? 'text-sm' : 'text-xl')}>Menunggu Pembayaran Awal</h3>
          {pendingInitialInv ? (
            <div className="mt-2 space-y-2 rounded-[10px] border-2 border-ink bg-paper p-2.5">
              <div className="flex items-center justify-between text-xs">
                <span className="font-black">{pendingInitialInv.invoice_code} ({pendingInitialInv.invoice_type.toUpperCase()})</span>
                <span className="font-black text-success">{formatRupiah(pendingInitialInv.amount)}</span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                <button
                  type="button"
                  disabled={sendingInv === pendingInitialInv.id}
                  onClick={() => sendInvoiceDirect(pendingInitialInv)}
                  className="pop-btn inline-flex flex-1 items-center justify-center gap-1 bg-mint px-3 py-1.5 text-[11px] disabled:opacity-60"
                >
                  {qrisEnabled ? <QrCode className="h-3.5 w-3.5" /> : <Send className="h-3.5 w-3.5" />}
                  {sendingInv === pendingInitialInv.id ? 'Mengirim…' : qrisEnabled ? 'Kirim QRIS WA' : 'Kirim ke WA'}
                </button>
                <button
                  type="button"
                  onClick={() => openSendWAModal(pendingInitialInv)}
                  title="Edit pesan sebelum kirim"
                  aria-label="Edit pesan tagihan"
                  className="pop-btn inline-flex items-center justify-center bg-paper px-2 py-1.5 text-[11px]"
                >
                  <Edit3 className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmPayModal({ inv: pendingInitialInv, amount: String(pendingInitialInv.amount), ref: '', notes: '' })}
                  className="pop-btn flex-1 bg-lemon px-3 py-1.5 text-[11px]"
                >
                  Tandai Bayar
                </button>
              </div>
            </div>
          ) : (
            <div className="mt-2 flex flex-wrap gap-1.5">
              <button
                type="button"
                disabled={sendingInv === 'dp'}
                onClick={() => (qrisEnabled ? createAndSendInvoice('dp') : createQuickInvoice('dp'))}
                className="pop-btn inline-flex flex-1 items-center justify-center gap-1 bg-mint px-3 py-1.5 text-[11px] disabled:opacity-60"
              >
                {qrisEnabled && <QrCode className="h-3.5 w-3.5" />}
                {sendingInv === 'dp' ? 'Mengirim…' : qrisEnabled ? `Tagih DP + QRIS (${formatRupiah(order.dp_amount)})` : `Tagihan DP (${formatRupiah(order.dp_amount)})`}
              </button>
              <button
                type="button"
                disabled={sendingInv === 'full'}
                onClick={() => (qrisEnabled ? createAndSendInvoice('full') : createQuickInvoice('full'))}
                className="pop-btn inline-flex flex-1 items-center justify-center gap-1 bg-lemon px-3 py-1.5 text-[11px] disabled:opacity-60"
              >
                {qrisEnabled && <QrCode className="h-3.5 w-3.5" />}
                {sendingInv === 'full' ? 'Mengirim…' : qrisEnabled ? `Tagih Lunas + QRIS (${formatRupiah(order.net_amount)})` : `Tagihan Lunas (${formatRupiah(order.net_amount)})`}
              </button>
            </div>
          )}
        </section>
      ) : assignment?.status === 'awaiting_review' && latestSub?.status === 'submitted' ? (
        <section className={cn('rounded-[12px] border-2 border-ink bg-lilac-soft', compact ? 'p-3' : 'pop-card p-5')}>
          <div className="text-[10px] font-black uppercase text-ink/75">Langkah 3 · QC Hasil Worker</div>
          <h3 className={cn('mt-0.5 font-black', compact ? 'text-sm' : 'text-xl')}>Versi v{latestSub.version} Menunggu Persetujuan</h3>
          {latestSub.notes && <p className="mt-1 text-[11px] font-bold text-ink/80">{latestSub.notes}</p>}
          <div className="mt-2 space-y-1.5">
            {latestSub.files.map((f) => (
              <FileAttachmentCard
                key={f.id}
                compact
                filename={`#${f.sort_order} ${f.filename}`}
                mimeType={f.mime_type}
                sizeBytes={f.size_bytes}
                href={`/api/v1/assets/${f.asset_id}/download`}
              />
            ))}
          </div>
          <div className="mt-2.5 flex flex-wrap gap-1.5">
            <button type="button" onClick={() => setQcModal({ sub: latestSub, decision: 'approved', notes: '' })} className="pop-btn inline-flex flex-1 items-center justify-center gap-1 bg-mint px-3 py-1.5 text-[11px]">
              <CheckCircle2 className="h-3.5 w-3.5" /> Setujui Final
            </button>
            <button type="button" onClick={() => setQcModal({ sub: latestSub, decision: 'revision_requested', notes: '' })} className="pop-btn flex-1 bg-danger-bg px-3 py-1.5 text-[11px] text-danger">
              Minta Revisi
            </button>
          </div>
        </section>
      ) : !order.approved_submission_id ? (
        <section className={cn('rounded-[12px] border-2 border-ink bg-mint-soft/50', compact ? 'p-3' : 'pop-card p-5')}>
          {isRevisionMode && (
            <div className={cn('mb-2.5 rounded-[10px] border-2 border-ink p-2.5 text-[11px] font-bold', order.remaining_amount > 0 ? 'bg-lemon-soft' : 'bg-success-bg text-success')}>
              <div className="flex items-center gap-1 font-black uppercase">
                <RotateCcw className="h-3.5 w-3.5" />
                {order.remaining_amount > 0 ? `Revisi Berbayar · Sisa ${formatRupiah(order.remaining_amount)}` : 'Revisi Gratis · Siap Langsung Kirim'}
              </div>
              {assignment?.hold_reason && <div className="mt-0.5 text-ink">Instruksi: {assignment.hold_reason}</div>}
              <div className="mt-0.5 text-ink/80">
                {order.remaining_amount > 0
                  ? 'Unggah file revisi lalu Selesaikan — file terkunci otomatis sampai tagihan revisi lunas.'
                  : 'Unggah file revisi lalu klik Selesaikan & Kirim Revisi — file langsung meluncur ke WA.'}
              </div>
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="text-[10px] font-black uppercase text-ink/75">{isRevisionMode ? 'Kerjakan Revisi' : 'Langkah 2 · Aksi Berikutnya'}</div>
              <h3 className={cn('font-black', compact ? 'text-sm' : 'text-xl')}>{isRevisionMode ? 'Unggah Hasil Revisi' : 'Selesaikan Pekerjaan'}</h3>
            </div>
            <div className="flex gap-1">
              <button type="button" onClick={() => setExecMode('owner')} className={cn('pop-btn px-2.5 py-1 text-[10px]', execMode === 'owner' ? 'bg-lemon' : 'bg-paper')}>
                Sendiri
              </button>
              <button type="button" onClick={() => setExecMode('worker')} className={cn('pop-btn px-2.5 py-1 text-[10px]', execMode === 'worker' ? 'bg-lilac' : 'bg-paper')}>
                Worker
              </button>
            </div>
          </div>

          {execMode === 'owner' ? (
            <div className="mt-2.5 space-y-2.5 rounded-[10px] border-2 border-ink bg-paper p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <label className="pop-btn inline-flex cursor-pointer items-center gap-1.5 bg-mint px-3 py-1.5 text-[11px]">
                  <Upload className="h-3.5 w-3.5" /> {uploading ? 'Mengunggah…' : 'Pilih File Hasil'}
                  <input type="file" multiple disabled={uploading} onChange={(e) => handleUploadFiles(e, 'worker_result', true)} className="hidden" />
                </label>
                <span className="text-[10px] font-bold text-ink/60">{checkedCount} file dipilih</span>
              </div>

              {resultAssets.length > 0 && (
                <div className="max-h-40 space-y-1.5 overflow-y-auto no-scrollbar">
                  {resultAssets.map((a) => {
                    const sel = selectedAssets[a.id];
                    return (
                      <div key={a.id} className="space-y-1 rounded-[8px] border border-ink/40 bg-paper-muted px-2 py-1.5 text-[11px]">
                        <label className="flex min-w-0 items-center gap-1.5 font-bold">
                          <input
                            type="checkbox"
                            checked={Boolean(sel?.checked)}
                            onChange={(e) =>
                              setSelectedAssets((prev) => ({
                                ...prev,
                                [a.id]: { checked: e.target.checked, caption: prev[a.id]?.caption || '', send_as: prev[a.id]?.send_as || 'document' },
                              }))
                            }
                          />
                          <span className="truncate">{a.filename}</span>
                        </label>
                        {sel?.checked && (
                          <div className="grid grid-cols-2 gap-1.5 pl-4">
                            <label className="text-[9px] font-black uppercase">
                              Caption (opsional)
                              <input
                                value={sel.caption}
                                onChange={(e) => setSelectedAssets((prev) => ({ ...prev, [a.id]: { ...prev[a.id], caption: e.target.value } }))}
                                className="mt-0.5 h-6 w-full rounded border border-ink bg-paper px-1.5 text-[10px] font-bold"
                              />
                            </label>
                            <label className="block text-[9px] font-black uppercase">
                              Format Kirim
                              <PopSelect
                                value={sel.send_as}
                                onChange={(v) => setSelectedAssets((prev) => ({ ...prev, [a.id]: { ...prev[a.id], send_as: v as 'document' | 'media' } }))}
                                size="xs"
                                className="mt-0.5"
                                buttonClassName="h-6 rounded-[6px] px-1.5 text-[10px]"
                                ariaLabel="Format kirim file"
                                options={[
                                  { value: 'document', label: 'Dokumen' },
                                  { value: 'media', label: 'Media' },
                                ]}
                              />
                            </label>
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}

              <label className="block text-[10px] font-black uppercase">
                Catatan Hasil Final (opsional)
                <input
                  value={ownerDoneNotes}
                  onChange={(e) => setOwnerDoneNotes(e.target.value)}
                  placeholder="Contoh: File final sudah dicek…"
                  className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
                />
              </label>

              <button
                type="button"
                disabled={checkedCount === 0}
                onClick={() => setOwnerCompleteModalOpen(true)}
                className="pop-btn inline-flex h-9 w-full items-center justify-center gap-1.5 bg-lemon px-4 text-xs disabled:opacity-50"
              >
                <CheckCircle2 className="h-4 w-4" />
                {isRevisionMode && order.remaining_amount === 0
                  ? 'Selesaikan & Kirim Revisi ke WA'
                  : order.remaining_amount === 0
                    ? 'Selesaikan & Kirim ke WA'
                    : 'Selesaikan & Kunci File'}
              </button>
            </div>
          ) : (
            <form onSubmit={handlePublishJob} className="mt-2.5 space-y-2 rounded-[10px] border-2 border-ink bg-paper p-3">
              {assignment?.executor_type === 'worker' && (
                <div className="rounded border border-ink bg-lilac-soft/60 px-2 py-1 text-[10px] font-bold">
                  Status Bursa: <span className="font-black uppercase">{JOB_STATUS_LABEL[assignment.status] || assignment.status}</span> · {formatRupiah(assignment.worker_fee)}
                </div>
              )}
              <div className="grid grid-cols-2 gap-2">
                <label className="text-[10px] font-black uppercase">
                  Fee Worker (Rp)
                  <input required type="number" min={1} value={jobFee} onChange={(e) => setJobFee(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <label className="block text-[10px] font-black uppercase">
                  Kategori
                  <PopSelect
                    value={jobCat}
                    onChange={setJobCat}
                    size="sm"
                    className="mt-0.5"
                    buttonClassName="rounded-[8px]"
                    ariaLabel="Kategori tugas"
                    options={[
                      { value: 'umum', label: 'Umum' },
                      { value: 'video', label: 'Video' },
                      { value: 'khusus', label: 'Khusus' },
                    ]}
                  />
                </label>
                <label className="text-[10px] font-black uppercase">
                  Skill Wajib
                  <input required value={jobSkill} onChange={(e) => setJobSkill(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <label className="text-[10px] font-black uppercase">
                  Tenggat (opsional)
                  <input type="datetime-local" value={jobDeadline} onChange={(e) => setJobDeadline(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-[10px] font-bold" />
                </label>
              </div>
              <label className="block text-[10px] font-black uppercase">
                Ringkasan Publik (Tanpa Identitas Klien)
                <input required value={jobSummary} onChange={(e) => setJobSummary(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <button type="submit" className="pop-btn w-full bg-lilac py-1.5 text-xs">
                {assignment?.executor_type === 'worker' ? 'Perbarui Tugas Bursa' : 'Terbitkan ke Bursa Worker'}
              </button>
            </form>
          )}
        </section>
      ) : order.remaining_amount > 0 ? (
        <section className={cn('rounded-[12px] border-2 border-ink bg-lemon-soft', compact ? 'p-3' : 'pop-card p-5')}>
          <div className="flex items-center gap-1.5 text-[10px] font-black uppercase text-ink/75"><Lock className="h-3.5 w-3.5" /> File Terkunci · Menunggu Pelunasan</div>
          <h3 className={cn('mt-0.5 font-black', compact ? 'text-sm' : 'text-xl')}>
            Hasil v{approvedSub?.version || latestSub?.version} Siap · Sisa {formatRupiah(order.remaining_amount)}
          </h3>
          <p className="mt-1 text-[11px] font-bold text-ink/80">
            File otomatis dikirim ke WA begitu tagihan {pendingSettlementInv?.invoice_code || 'pelunasan'} ditandai lunas.
          </p>
          <div className="mt-2.5 flex flex-wrap gap-1.5">
            {pendingSettlementInv ? (
              <>
                <button
                  type="button"
                  disabled={sendingInv === pendingSettlementInv.id}
                  onClick={() => sendInvoiceDirect(pendingSettlementInv)}
                  className="pop-btn inline-flex flex-1 items-center justify-center gap-1 bg-mint px-3 py-1.5 text-[11px] disabled:opacity-60"
                >
                  {qrisEnabled ? <QrCode className="h-3.5 w-3.5" /> : <Send className="h-3.5 w-3.5" />}
                  {sendingInv === pendingSettlementInv.id ? 'Mengirim…' : qrisEnabled ? 'Kirim QRIS Pelunasan' : 'Kirim Tagihan WA'}
                </button>
                <button
                  type="button"
                  onClick={() => openSendWAModal(pendingSettlementInv)}
                  title="Edit pesan sebelum kirim"
                  aria-label="Edit pesan pelunasan"
                  className="pop-btn inline-flex items-center justify-center bg-paper px-2 py-1.5 text-[11px]"
                >
                  <Edit3 className="h-3.5 w-3.5" />
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmPayModal({ inv: pendingSettlementInv, amount: String(order.remaining_amount), ref: '', notes: '' })}
                  className="pop-btn flex-1 bg-lemon px-3 py-1.5 text-[11px]"
                >
                  Lunas & Kirim File
                </button>
              </>
            ) : (
              <button
                type="button"
                disabled={sendingInv === 'settlement'}
                onClick={() => (qrisEnabled ? createAndSendInvoice('settlement') : createQuickInvoice('settlement'))}
                className="pop-btn inline-flex w-full items-center justify-center gap-1 bg-mint px-3 py-1.5 text-[11px] disabled:opacity-60"
              >
                {qrisEnabled && <QrCode className="h-3.5 w-3.5" />}
                {sendingInv === 'settlement' ? 'Mengirim…' : qrisEnabled ? `Tagih Pelunasan + QRIS (${formatRupiah(order.remaining_amount)})` : `Buat Invoice Pelunasan (${formatRupiah(order.remaining_amount)})`}
              </button>
            )}
          </div>
        </section>
      ) : (
        <section className={cn('rounded-[12px] border-2 border-ink bg-mint-soft', compact ? 'p-3' : 'pop-card p-5')}>
          <div className="text-[10px] font-black uppercase text-ink/75">Langkah 4 · Siap Kirim WA</div>
          <h3 className={cn('mt-0.5 font-black', compact ? 'text-sm' : 'text-xl')}>Pengiriman File Final</h3>
          <button type="button" disabled={!isDeliveryUnlocked} onClick={handleTriggerDeliver} className="pop-btn mt-2 inline-flex w-full items-center justify-center gap-1.5 bg-mint px-3 py-1.5 text-xs">
            <RefreshCw className="h-3.5 w-3.5" /> Kirim / Lanjutkan ke WA
          </button>
        </section>
      )}

      {/* === COMPACT 3-TAB DETAIL AREA === */}
      <div className="flex flex-wrap gap-1.5">
        <button type="button" onClick={() => setActiveTab('payments')} className={cn('pop-btn inline-flex items-center gap-1 px-2.5 py-1.5 text-[11px]', activeTab === 'payments' ? 'bg-mint' : 'bg-paper')}>
          <CreditCard className="h-3.5 w-3.5" /> Bayar ({invoices.length})
        </button>
        <button type="button" onClick={() => setActiveTab('files')} className={cn('pop-btn inline-flex items-center gap-1 px-2.5 py-1.5 text-[11px]', activeTab === 'files' ? 'bg-lemon' : 'bg-paper')}>
          <Paperclip className="h-3.5 w-3.5" /> File ({assets.length})
        </button>
        <button type="button" onClick={() => setActiveTab('brief')} className={cn('pop-btn inline-flex items-center gap-1 px-2.5 py-1.5 text-[11px]', activeTab === 'brief' ? 'bg-lilac' : 'bg-paper')}>
          <Settings2 className="h-3.5 w-3.5" /> Brief & Lain
        </button>
      </div>

      {/* TAB 1: Payments & Invoices */}
      {activeTab === 'payments' && (
        <div className="space-y-3 rounded-[12px] border-2 border-ink bg-paper p-3 text-xs">
          <div className="grid grid-cols-2 gap-1.5">
            <div className="rounded-[8px] border border-ink bg-paper-muted p-2">
              <div className="text-[9px] font-black uppercase text-ink/60">Subtotal</div>
              <div className="font-black">{formatRupiah(order.total_amount)}</div>
            </div>
            <div className="rounded-[8px] border border-ink bg-paper-muted p-2">
              <div className="text-[9px] font-black uppercase text-ink/60">Diskon</div>
              <div className="font-black">{formatRupiah(order.discount_amount)}</div>
            </div>
            <div className="rounded-[8px] border border-ink bg-success-bg p-2 text-success">
              <div className="text-[9px] font-black uppercase">Terbayar</div>
              <div className="font-black">{formatRupiah(order.paid_amount)}</div>
            </div>
            <div className={cn('rounded-[8px] border border-ink p-2', order.remaining_amount > 0 ? 'bg-danger-bg text-danger' : 'bg-success-bg text-success')}>
              <div className="text-[9px] font-black uppercase">Sisa Tagihan</div>
              <div className="font-black">{formatRupiah(order.remaining_amount)}</div>
            </div>
          </div>

          {order.status !== 'cancelled' && order.net_amount > 0 && (
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (qrisEnabled) {
                  void createAndSendInvoice(invType, Number(invAddonAmt) || 0);
                } else {
                  void createQuickInvoice(invType, Number(invAddonAmt) || 0);
                }
              }}
              className="space-y-2 rounded-[8px] border border-dashed border-ink/50 bg-paper-muted p-2.5"
            >
              <label className="block text-[10px] font-black uppercase">
                Jenis Invoice Baru
                <PopSelect
                  value={invType}
                  onChange={(v) => setInvType(v as typeof invType)}
                  size="sm"
                  className="mt-0.5"
                  buttonClassName="rounded-[8px]"
                  ariaLabel="Jenis invoice baru"
                  options={[
                    { value: 'dp', label: `Invoice DP (${order.dp_percent}%)` },
                    { value: 'full', label: 'Invoice Lunas (100%)' },
                    { value: 'settlement', label: 'Invoice Pelunasan Sisa' },
                    { value: 'addon', label: 'Invoice Biaya Tambahan' },
                  ]}
                />
              </label>
              {invType === 'addon' && (
                <label className="block text-[10px] font-black uppercase">
                  Nominal Biaya Tambahan (Rp)
                  <input required type="number" min={1} value={invAddonAmt} onChange={(e) => setInvAddonAmt(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
              )}
              <button
                type="submit"
                disabled={sendingInv === invType}
                className="pop-btn inline-flex w-full items-center justify-center gap-1 bg-mint py-1.5 text-[11px] disabled:opacity-60"
              >
                {qrisEnabled && <QrCode className="h-3.5 w-3.5" />}
                {sendingInv === invType ? 'Mengirim…' : qrisEnabled ? 'Buat & Kirim QRIS' : 'Buat Invoice'}
              </button>
            </form>
          )}

          <div className="space-y-1.5">
            {invoices.map((inv) => (
              <div key={inv.id} className="rounded-[8px] border border-ink bg-paper-muted p-2">
                <div className="flex items-center justify-between gap-1">
                  <span className="truncate font-black">{inv.invoice_code} ({inv.invoice_type.toUpperCase()})</span>
                  <span className={cn('shrink-0 rounded-full border border-ink px-1.5 py-0.5 text-[9px] font-black uppercase', inv.status === 'paid' ? 'bg-success-bg text-success' : 'bg-lemon-soft')}>{inv.status}</span>
                </div>
                <div className="mt-0.5 font-extrabold">{formatRupiah(inv.amount)}</div>
                {inv.status !== 'paid' && order.status !== 'cancelled' && (
                  <div className="mt-1.5 flex gap-1">
                    <button
                      type="button"
                      disabled={sendingInv === inv.id}
                      onClick={() => sendInvoiceDirect(inv)}
                      className="pop-btn inline-flex flex-1 items-center justify-center gap-1 bg-mint py-1 text-[10px] disabled:opacity-60"
                    >
                      {qrisEnabled && <QrCode className="h-3 w-3" />}
                      {sendingInv === inv.id ? 'Mengirim…' : qrisEnabled ? 'Kirim QRIS' : 'Kirim WA'}
                    </button>
                    <button
                      type="button"
                      onClick={() => openSendWAModal(inv)}
                      title="Edit pesan sebelum kirim"
                      aria-label={`Edit pesan ${inv.invoice_code}`}
                      className="pop-btn inline-flex items-center justify-center bg-paper px-2 py-1 text-[10px]"
                    >
                      <Edit3 className="h-3 w-3" />
                    </button>
                    <button type="button" onClick={() => setConfirmPayModal({ inv, amount: String(inv.amount), ref: '', notes: '' })} className="pop-btn flex-1 bg-lemon py-1 text-[10px]">Konfirmasi Bayar</button>
                  </div>
                )}
              </div>
            ))}
          </div>

          {payments.length > 0 && (
            <div className="border-t border-warm-line pt-2">
              <div className="mb-1 text-[10px] font-black uppercase text-ink/70">Riwayat Pembayaran ({payments.length})</div>
              {payments.map((p) => (
                <div key={p.id} className="flex justify-between gap-2 py-0.5 text-[11px] font-bold">
                  <span className="truncate">{p.provider} · {p.provider_tx_ref}</span>
                  <span className="shrink-0 font-black text-success">{formatRupiah(p.amount)}</span>
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* TAB 2: Files, Submissions, Revisions & WA Deliveries */}
      {activeTab === 'files' && (
        <div className="space-y-3 rounded-[12px] border-2 border-ink bg-paper p-3 text-xs">
          {order.status !== 'cancelled' && (
            <div>
              <button type="button" onClick={() => setRevOpen((v) => !v)} className="pop-btn inline-flex w-full items-center justify-center gap-1.5 bg-lilac-soft py-1.5 text-[11px]">
                <RotateCcw className="h-3.5 w-3.5" /> {revOpen ? 'Tutup Form Revisi' : 'Catat Revisi Baru'}
              </button>
              {revOpen && renderRevisionForm(() => setRevOpen(false))}
            </div>
          )}

          <div className="flex flex-wrap items-center justify-between gap-2 rounded-[8px] border border-ink bg-paper-muted p-2">
            <label className="inline-flex items-center gap-1 text-[10px] font-bold">
              <input type="checkbox" checked={refWorkerVisible} onChange={(e) => setRefWorkerVisible(e.target.checked)} />
              Bahan terlihat worker
            </label>
            <label className="pop-btn inline-flex cursor-pointer items-center gap-1 bg-mint px-2.5 py-1 text-[10px]">
              <Upload className="h-3 w-3" /> Unggah Bahan
              <input type="file" multiple disabled={uploading} onChange={(e) => handleUploadFiles(e, 'customer_input', refWorkerVisible)} className="hidden" />
            </label>
          </div>

          <div className="space-y-1.5">
            <div className="text-[10px] font-black uppercase text-ink/70">Semua File ({assets.length})</div>
            {assets.length === 0 ? (
              <div className="text-[11px] font-bold text-ink/60">Belum ada file.</div>
            ) : (
              assets.map((a) => (
                <FileAttachmentCard
                  key={a.id}
                  compact
                  filename={a.filename}
                  mimeType={a.mime_type}
                  sizeBytes={a.size_bytes}
                  href={`/api/v1/assets/${a.id}/download`}
                />
              ))
            )}
          </div>

          {submissions.length > 0 && (
            <div className="space-y-1.5 border-t border-warm-line pt-2">
              <div className="text-[10px] font-black uppercase text-ink/70">Riwayat Versi Hasil ({submissions.length})</div>
              {submissions.map((sub) => (
                <div key={sub.id} className="rounded-[8px] border border-ink bg-paper-muted p-2 text-[11px]">
                  <div className="flex justify-between font-black">
                    <span>v{sub.version} · {sub.files.length} file</span>
                    <span className="uppercase">{sub.status}</span>
                  </div>
                  {sub.notes && <div className="text-ink/75">{sub.notes}</div>}
                </div>
              ))}
            </div>
          )}

          {deliveries.length > 0 && (
            <div className="space-y-1 border-t border-warm-line pt-2">
              <div className="text-[10px] font-black uppercase text-ink/70">Log Pengiriman WA ({deliveries.length})</div>
              {deliveries.map((d) => (
                <div key={d.id} className="flex flex-wrap items-center justify-between gap-1 rounded border border-ink/50 bg-paper-muted p-1.5 text-[10px]">
                  <span className="truncate font-bold">#{d.sort_order} {d.filename} · {d.status}</span>
                  {(d.status === 'failed' || d.status === 'needs_reconciliation') && (
                    <div className="flex gap-1">
                      <button type="button" onClick={() => handleReconcileDelivery(d.id, 'mark_sent')} className="rounded border border-ink bg-mint px-1.5 py-0.5 font-black">Terkirim</button>
                      <button type="button" onClick={() => handleReconcileDelivery(d.id, 'retry')} className="rounded border border-ink bg-lemon px-1.5 py-0.5 font-black">Ulangi</button>
                    </div>
                  )}
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* TAB 3: Brief, Price Revision, Refund & Cancel */}
      {activeTab === 'brief' && (
        <div className="space-y-3 text-xs">
          <form onSubmit={handleSaveBrief} className="space-y-2 rounded-[12px] border-2 border-ink bg-paper p-3">
            <h4 className="flex items-center gap-1.5 text-sm font-black"><FileText className="h-4 w-4" /> Brief Pekerjaan (v{brief?.version || 1})</h4>
            <label className="block text-[10px] font-black uppercase">
              Keluaran / Deliverables
              <input value={bDeliv} onChange={(e) => setBDeliv(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
            </label>
            <label className="block text-[10px] font-black uppercase">
              Spesifikasi Lengkap
              <textarea rows={2} value={bSpecs} onChange={(e) => setBSpecs(e.target.value)} className="pop-focus mt-0.5 w-full rounded-[8px] border-2 border-ink bg-paper p-2 text-xs font-bold" />
            </label>
            <label className="block text-[10px] font-black uppercase">
              Ringkasan untuk Worker (Tanpa PII Klien)
              <textarea rows={2} value={bWorkerSum} onChange={(e) => setBWorkerSum(e.target.value)} className="pop-focus mt-0.5 w-full rounded-[8px] border-2 border-ink bg-paper p-2 text-xs font-bold" />
            </label>
            <label className="block text-[10px] font-black uppercase">
              Catatan Internal Owner
              <input value={bOwnerNotes} onChange={(e) => setBOwnerNotes(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
            </label>
            <button type="submit" className="pop-btn w-full bg-mint py-1.5 text-[11px]">Simpan Brief Baru</button>
          </form>

          {order.status !== 'closed' && order.status !== 'cancelled' && (
            <div className="space-y-2 rounded-[12px] border-2 border-ink bg-paper p-3">
              <h4 className="text-sm font-black">Revisi Harga ({quotes.length} versi)</h4>
              <div className="grid grid-cols-3 gap-1.5">
                <label className="text-[10px] font-black uppercase">
                  Subtotal (Rp)
                  <input type="number" value={qSubtotal} onChange={(e) => setQSubtotal(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <label className="text-[10px] font-black uppercase">
                  Diskon (Rp)
                  <input type="number" value={qDiscount} onChange={(e) => setQDiscount(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <label className="text-[10px] font-black uppercase">
                  DP (%)
                  <input type="number" min={0} max={100} value={qDPPct} onChange={(e) => setQDPPct(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                </label>
              </div>
              <label className="block text-[10px] font-black uppercase">
                Ruang Lingkup
                <input value={qScope} onChange={(e) => setQScope(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <label className="block text-[10px] font-black uppercase">
                Catatan Perubahan (opsional)
                <input value={qNotes} onChange={(e) => setQNotes(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
              </label>
              <button type="button" onClick={() => handleApprovePrice(false)} className="pop-btn w-full bg-lemon py-1.5 text-[11px]">Simpan Revisi Harga</button>
            </div>
          )}

          <div className="space-y-2 rounded-[12px] border-2 border-ink bg-paper p-3">
            <h4 className="text-sm font-black text-danger">Refund & Pembatalan</h4>
            <div className="flex gap-1.5">
              {payments.length > 0 && (
                <button type="button" onClick={() => setRefundOpen((v) => !v)} className="pop-btn flex-1 bg-paper py-1.5 text-[11px]">Catat Refund</button>
              )}
              {order.status !== 'closed' && order.status !== 'cancelled' && (
                <button type="button" onClick={openCancelModal} className="pop-btn flex-1 bg-danger-bg py-1.5 text-[11px] text-danger">Batalkan Order</button>
              )}
            </div>
            {refundOpen && (
              <form onSubmit={handleRefund} className="space-y-2 rounded-[8px] border border-ink bg-danger-bg/40 p-2.5">
                <label className="block text-[10px] font-black uppercase">
                  Pilih Pembayaran
                  <PopSelect
                    value={refundPayId}
                    onChange={setRefundPayId}
                    size="sm"
                    className="mt-0.5"
                    buttonClassName="rounded-[8px]"
                    ariaLabel="Pilih pembayaran untuk refund"
                    options={payments.map((p) => ({ value: p.id, label: `${p.provider_tx_ref} (${formatRupiah(p.amount)})` }))}
                  />
                </label>
                <label className="block text-[10px] font-black uppercase">
                  Nominal Refund (Rp)
                  <input required type="number" min={1} value={refundAmt} onChange={(e) => setRefundAmt(e.target.value)} className="mt-0.5 h-8 w-full rounded border border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <label className="block text-[10px] font-black uppercase">
                  Alasan Refund
                  <input required value={refundReason} onChange={(e) => setRefundReason(e.target.value)} className="mt-0.5 h-8 w-full rounded border border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <button type="submit" className="pop-btn w-full bg-danger py-1.5 text-xs text-paper">Simpan Refund</button>
              </form>
            )}
            {cancelOpen && (
              <form onSubmit={handleCancelOrder} className="space-y-2 rounded-[8px] border border-ink bg-danger-bg/40 p-2.5">
                <label className="block text-[10px] font-black uppercase">
                  Alasan Pembatalan
                  <input required value={cancelReason} onChange={(e) => setCancelReason(e.target.value)} className="mt-0.5 h-8 w-full rounded border border-ink bg-paper px-2 text-xs font-bold" />
                </label>
                <button type="submit" className="pop-btn w-full bg-danger py-1.5 text-xs text-paper">Konfirmasi Batalkan</button>
              </form>
            )}
          </div>
        </div>
      )}

      {/* Modal: Send Invoice to WA (supports Ctrl+V paste multi-SS screenshots!) */}
      {sendWAModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card max-h-[92vh] w-full max-w-lg overflow-y-auto p-5">
            <h3 className="text-lg font-black">Pratinjau Kirim Tagihan ke WhatsApp</h3>
            <p className="mt-1 text-xs font-bold text-ink/70">
              Penerima: {order.customer_name} ({maskPhone(order.customer_phone)}) · {sendWAModal.inv.invoice_code} ({formatRupiah(sendWAModal.inv.amount)})
            </p>

            {/* Lampiran Gambar SS Hasil (Multi + Paste Ctrl+V + Drag-Drop) */}
            <div
              onDragOver={(e) => {
                e.preventDefault();
                setDragOverSS(true);
              }}
              onDragLeave={() => setDragOverSS(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragOverSS(false);
                void appendPreviewFiles(Array.from(e.dataTransfer?.files || []), 'drop');
              }}
              className={cn(
                'mt-3 space-y-2.5 rounded-[12px] border-2 border-dashed p-3 transition-colors',
                dragOverSS ? 'border-ink bg-mint-soft' : 'border-ink/70 bg-paper-muted/70'
              )}
            >
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 text-xs font-black text-ink">
                  <ImagePlus className="h-4 w-4" />
                  <span>Gambar SS Hasil (Opsional · {sendWAModal.previews.length}/{MAX_PREVIEW_IMAGES})</span>
                </div>
                <div className="flex items-center gap-1.5">
                  <span className="rounded-full border border-ink bg-lemon-soft px-2 py-0.5 text-[10px] font-black text-ink">
                    Ctrl+V untuk paste SS
                  </span>
                  <button
                    type="button"
                    disabled={sendWAModal.previews.length >= MAX_PREVIEW_IMAGES}
                    onClick={() => previewInputRef.current?.click()}
                    className="pop-btn bg-paper px-2.5 py-1 text-[10px] disabled:opacity-50"
                  >
                    Pilih Gambar SS
                  </button>
                  <input
                    ref={previewInputRef}
                    type="file"
                    accept="image/png,image/jpeg,image/webp"
                    multiple
                    className="hidden"
                    onChange={(e) => {
                      const list = Array.from(e.target.files || []);
                      if (list.length > 0) void appendPreviewFiles(list, 'file');
                      e.target.value = '';
                    }}
                  />
                </div>
              </div>

              {sendWAModal.previews.length === 0 ? (
                <p className="text-[11px] font-semibold text-ink/65">
                  Ambil screenshot hasil tugas lalu tekan <strong>Ctrl+V</strong> di mana saja pada jendela ini, seret gambar ke kotak ini, atau klik <strong>Pilih Gambar SS</strong>.
                </p>
              ) : (
                <>
                  <div className="grid grid-cols-3 gap-2 sm:grid-cols-5">
                    {sendWAModal.previews.map((p, idx) => (
                      <div key={p.id} className="group relative overflow-hidden rounded-[8px] border-2 border-ink bg-white" title={`${p.name} (${Math.max(1, Math.round(p.size / 1024))} KB)`}>
                        <img src={p.url} alt={`SS ${idx + 1}`} className="h-16 w-full object-cover" />
                        <span className="absolute left-1 top-1 rounded border border-ink bg-lemon px-1 text-[9px] font-black">#{idx + 1}</span>
                        <button
                          type="button"
                          onClick={() => removePreviewImage(p.id)}
                          aria-label={`Hapus SS ${idx + 1}`}
                          className="absolute right-1 top-1 flex h-5 w-5 items-center justify-center rounded-full border border-ink bg-danger text-paper shadow-sm"
                        >
                          <X className="h-3 w-3" />
                        </button>
                      </div>
                    ))}
                  </div>
                  <label className="block text-[10px] font-black uppercase">
                    Pesan Pengantar SS (dikirim pada gambar SS #1)
                    <input
                      type="text"
                      value={sendWAModal.previewCaption}
                      onChange={(e) => setSendWAModal({ ...sendWAModal, previewCaption: e.target.value })}
                      className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold"
                    />
                  </label>
                  <div className="rounded-[8px] border border-ink bg-mint-soft/70 px-2.5 py-1 text-[10px] font-black text-ink">
                    Urutan kirim: 1) {sendWAModal.previews.length} gambar SS hasil → 2) {sendWAModal.sendQris ? 'QRIS + Pesan Pelunasan' : 'Pesan Tagihan WA'}
                  </div>
                </>
              )}
            </div>

            {qrisEnabled && (
              <div className="mt-3 space-y-2 rounded-[12px] border-2 border-ink bg-mint-soft/60 p-3">
                <label className="flex cursor-pointer items-center gap-2 text-xs font-black">
                  <input
                    type="checkbox"
                    checked={sendWAModal.sendQris}
                    onChange={(e) => setSendWAModal({ ...sendWAModal, sendQris: e.target.checked })}
                    className="h-4 w-4 rounded border-2 border-ink accent-mint"
                  />
                  Lampirkan QRIS Dinamis GoPay ({formatRupiah(sendWAModal.inv.amount)} otomatis)
                </label>
                {sendWAModal.sendQris && (
                  <div className="flex justify-center rounded-[10px] border-2 border-ink bg-white p-2">
                    <img
                      src={`/api/v1/orders/${orderId}/invoices/${sendWAModal.inv.id}/qris`}
                      alt={`QRIS ${sendWAModal.inv.invoice_code}`}
                      className="max-h-56 w-auto object-contain"
                    />
                  </div>
                )}
              </div>
            )}
            <label className="mt-3 block text-[11px] font-black uppercase">
              Isi Pesan {sendWAModal.sendQris ? 'QRIS / Pelunasan' : 'WhatsApp'}
              <textarea rows={4} value={sendWAModal.message} onChange={(e) => setSendWAModal({ ...sendWAModal, message: e.target.value })} className="pop-focus mt-0.5 w-full rounded-[10px] border-2 border-ink bg-paper p-3 text-xs font-bold" />
            </label>
            <div className="mt-4 flex justify-end gap-2">
              <button type="button" disabled={sendingInv !== null} onClick={closeSendWAModal} className="pop-btn bg-paper px-4 py-1.5 text-xs disabled:opacity-50">Batal</button>
              <button type="button" disabled={sendingInv !== null} onClick={handleConfirmSendWA} className="pop-btn bg-mint px-4 py-1.5 text-xs disabled:opacity-60">
                {sendingInv !== null
                  ? 'Mengirim…'
                  : sendWAModal.previews.length > 0
                    ? `Kirim ${sendWAModal.previews.length} SS + ${sendWAModal.sendQris ? 'QRIS' : 'Pesan'}`
                    : sendWAModal.sendQris
                      ? 'Kirim QRIS + Pesan'
                      : 'Kirim Sekarang'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Confirm Manual Payment */}
      {confirmPayModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md p-5">
            <h3 className="text-lg font-black">Konfirmasi Pembayaran Manual</h3>
            <p className="mt-1 text-xs font-bold text-ink/70">Invoice {confirmPayModal.inv.invoice_code} · Tagihan {formatRupiah(confirmPayModal.inv.amount)}</p>
            {order.approved_submission_id && Number(confirmPayModal.amount || 0) >= order.remaining_amount && (
              <div className="mt-2 flex items-start gap-2 rounded-[10px] border-2 border-ink bg-lemon-soft p-2.5 text-[11px] font-bold">
                <AlertTriangle className="h-4 w-4 shrink-0" />
                <span>Hasil sudah siap! Begitu pelunasan diverifikasi, file otomatis terkirim ke WhatsApp pelanggan.</span>
              </div>
            )}
            <div className="mt-3 space-y-2">
              <label className="block text-[11px] font-black uppercase">
                Nominal Diterima (Rp)
                <input type="number" value={confirmPayModal.amount} onChange={(e) => setConfirmPayModal({ ...confirmPayModal, amount: e.target.value })} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
              <label className="block text-[11px] font-black uppercase">
                Ref Bukti Transfer (opsional)
                <input placeholder="Mis. TRF-BCA-1234" value={confirmPayModal.ref} onChange={(e) => setConfirmPayModal({ ...confirmPayModal, ref: e.target.value })} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
              <label className="block text-[11px] font-black uppercase">
                Catatan (opsional)
                <input placeholder="Mis. BCA a.n. Budi" value={confirmPayModal.notes} onChange={(e) => setConfirmPayModal({ ...confirmPayModal, notes: e.target.value })} className="pop-focus mt-0.5 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
            </div>
            <div className="mt-4 flex justify-end gap-2">
              <button type="button" onClick={() => setConfirmPayModal(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="button" onClick={handleConfirmManualPayment} className="pop-btn bg-lemon px-4 py-1.5 text-xs">Verifikasi Pembayaran</button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Owner 1-Click Complete */}
      {ownerCompleteModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md p-5">
            <h3 className="flex items-center gap-2 text-lg font-black"><CheckCircle2 className="h-5 w-5 text-success" /> Konfirmasi Selesaikan Hasil Final</h3>
            <div className="mt-2.5 space-y-1 rounded-[10px] border-2 border-ink bg-paper-muted p-3 text-xs font-bold">
              <div>Order: <span className="font-black">{order.order_code}</span> · {checkedCount} file</div>
              <div className="pt-1 text-ink/85">
                {order.payment_status === 'paid_full' && order.remaining_amount === 0
                  ? 'Pembayaran sudah LUNAS. File akan langsung dikirim ke WhatsApp pelanggan dan pesanan ditutup.'
                  : `Masih ada sisa ${formatRupiah(order.remaining_amount)}. File akan terkunci sampai pelunasan selesai.`}
              </div>
            </div>
            <div className="mt-4 flex justify-end gap-2">
              <button type="button" onClick={() => setOwnerCompleteModalOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="button" onClick={handleOwnerComplete} className="pop-btn bg-lemon px-4 py-1.5 text-xs">
                {order.remaining_amount === 0 ? 'Selesaikan & Kirim WA' : 'Selesaikan & Kunci File'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Worker QC */}
      {qcModal && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md p-5">
            <h3 className="flex items-center gap-2 text-lg font-black">
              {qcModal.decision === 'approved' ? <CheckCircle2 className="h-5 w-5 text-success" /> : <ShieldAlert className="h-5 w-5 text-danger" />}
              {qcModal.decision === 'approved' ? 'Setujui Hasil Worker' : 'Minta Revisi Worker'}
            </h3>
            <div className="mt-2.5 space-y-1 rounded-[10px] border-2 border-ink bg-paper-muted p-3 text-xs font-bold">
              <div>Order: <span className="font-black">{order.order_code}</span> · v{qcModal.sub.version} ({qcModal.sub.files.length} file)</div>
            </div>
            <label className="mt-3 block text-[11px] font-black uppercase">
              {qcModal.decision === 'approved' ? 'Catatan QC (opsional)' : 'Catatan Revisi untuk Worker'}
              <textarea
                rows={3}
                value={qcModal.notes}
                onChange={(e) => setQcModal({ ...qcModal, notes: e.target.value })}
                className="pop-focus mt-0.5 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 text-xs font-bold"
              />
            </label>
            <div className="mt-4 flex justify-end gap-2">
              <button type="button" onClick={() => setQcModal(null)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="button" onClick={handleConfirmQC} className={cn('pop-btn px-4 py-1.5 text-xs', qcModal.decision === 'approved' ? 'bg-mint' : 'bg-danger-bg text-danger')}>
                {qcModal.decision === 'approved' ? 'Ya, Setujui' : 'Kirim Permintaan Revisi'}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Modal: Konfirmasi Pembatalan Pesanan & Pesan WA */}
      {cancelModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleCancelOrder} className="pop-card max-h-[92vh] w-full max-w-lg overflow-y-auto p-5">
            <h3 className="flex items-center gap-2 text-lg font-black text-danger">
              <XCircle className="h-5 w-5" /> Konfirmasi Pembatalan Pesanan
            </h3>
            <div className="mt-2.5 space-y-0.5 rounded-[10px] border-2 border-ink bg-danger-bg/40 p-3 text-xs font-bold text-ink">
              <div>
                Pesanan:{' '}
                <span className="font-black">
                  {order.client_order_label ? `${order.client_order_label} — ` : ''}
                  {order.title}
                </span>
              </div>
              <div className="text-[11px] text-ink/75">
                Klien: {order.customer_name} ({maskPhone(order.customer_phone)}) · Tagihan belum dibayar & jadwal pengingat otomatis dibatalkan.
              </div>
            </div>

            <label className="mt-3 block text-[11px] font-black uppercase text-ink">
              Alasan Pembatalan (opsional)
              <input
                type="text"
                placeholder="Contoh: Atas permintaan klien / jadwal tidak mencukupi"
                value={cancelReason}
                onChange={(e) => {
                  const next = e.target.value;
                  setCancelReason(next);
                  if (!cancelMessageDirty) {
                    setCancelMessage(buildDefaultCancelMessage(order, next));
                  }
                }}
                className="pop-focus mt-0.5 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>

            <label className="mt-3 flex cursor-pointer items-center gap-2 rounded-[10px] border-2 border-ink bg-paper-muted px-3 py-2 text-xs font-black text-ink">
              <input
                type="checkbox"
                checked={cancelNotifyWA}
                onChange={(e) => setCancelNotifyWA(e.target.checked)}
                className="h-4 w-4 accent-ink"
              />
              Kirim pesan pembatalan ke WhatsApp klien
            </label>

            {cancelNotifyWA && (
              <label className="mt-3 block text-[11px] font-black uppercase text-ink">
                Pesan yang akan dikirim ke klien
                <textarea
                  rows={5}
                  value={cancelMessage}
                  onChange={(e) => {
                    setCancelMessageDirty(true);
                    setCancelMessage(e.target.value);
                  }}
                  className="pop-focus mt-0.5 w-full rounded-[10px] border-2 border-ink bg-paper p-2.5 text-xs font-bold leading-relaxed"
                />
              </label>
            )}

            <div className="mt-4 flex justify-end gap-2">
              <button
                type="button"
                disabled={cancelling}
                onClick={() => setCancelModalOpen(false)}
                className="pop-btn bg-paper px-4 py-1.5 text-xs disabled:opacity-60"
              >
                Tutup
              </button>
              <button
                type="submit"
                disabled={cancelling}
                className="pop-btn inline-flex items-center gap-1.5 bg-danger px-4 py-1.5 text-xs text-paper disabled:opacity-60"
              >
                <XCircle className="h-3.5 w-3.5" />
                {cancelling
                  ? 'Membatalkan…'
                  : cancelNotifyWA
                    ? 'Ya, Batalkan & Kirim Pesan'
                    : 'Ya, Batalkan Pesanan'}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
