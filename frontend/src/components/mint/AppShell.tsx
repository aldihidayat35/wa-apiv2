import React, { useEffect, useRef, useState } from 'react';
import { NavLink, useLocation, useNavigate } from 'react-router-dom';
import {
  AlertTriangle,
  Bell,
  Briefcase,
  CheckCircle2,
  ChevronDown,
  CircleAlert,
  GraduationCap,
  HardDrive,
  Workflow,
  HelpCircle,
  LayoutDashboard,
  Link2,
  LogOut,
  Megaphone,
  Menu,
  MessageSquare,
  Moon,
  Package,
  PanelLeftClose,
  PanelLeftOpen,
  Plug,
  Settings,
  ShoppingBag,
  Sparkles,
  Store,
  FileText,
  Users,
  Wallet,
  BarChart2,
  Layers,
  X,
} from 'lucide-react';
import { useAuth } from '../../context/AuthContext';
import { BrandBadge, brandDotClass, useBrand } from '../../context/BrandContext';
import { useToast } from '../../context/ToastContext';
import { apiFetch } from '../../lib/api';
import { cn } from '../../lib/utils';
import { CartoonAvatar } from './CartoonAvatar';
import { PopSelect } from './PopSelect';
import { BrandMark } from './BrandMark';
import { PullToRefresh } from './PullToRefresh';

interface NavItem {
  to: string;
  label: string;
  icon: React.ReactNode;
}

interface NavGroup {
  key: string;
  label: string;
  items: NavItem[];
}

const OWNER_NAV_GROUPS: NavGroup[] = [
  {
    key: 'dashboard',
    label: 'Dashboard',
    items: [
      { to: '/dashboard', label: 'Dashboard', icon: <LayoutDashboard className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
    ],
  },
  {
    key: 'crm',
    label: 'CRM',
    items: [
      { to: '/inbox', label: 'Chat', icon: <MessageSquare className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/broadcast', label: 'Broadcast', icon: <Megaphone className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/customers', label: 'Pelanggan', icon: <Users className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/templates', label: 'Template', icon: <Layers className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/ai-training', label: 'Pelatihan AI', icon: <GraduationCap className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/ai-lab', label: 'AI Lab & Tracker', icon: <Workflow className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/automation', label: 'AI & Otomasi', icon: <Sparkles className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
    ],
  },
  {
    key: 'bisnis',
    label: 'Bisnis',
    items: [
      { to: '/actions', label: 'Perlu Tindakan', icon: <CircleAlert className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/orders', label: 'Pesanan', icon: <ShoppingBag className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/catalog', label: 'Katalog', icon: <Package className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/workers', label: 'Worker & Tim', icon: <Briefcase className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/affiliates', label: 'Afiliasi', icon: <Link2 className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/finance', label: 'Keuangan', icon: <Wallet className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/reports', label: 'Laporan', icon: <BarChart2 className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
    ],
  },
  {
    key: 'konfigurasi',
    label: 'Konfigurasi',
    items: [
      { to: '/brands', label: 'Manajemen Brand', icon: <Store className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/storage', label: 'Manajemen Storage', icon: <HardDrive className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/integrations', label: 'Integrasi API', icon: <Plug className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/settings', label: 'Pengaturan', icon: <Settings className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
    ],
  },
];

const WORKER_NAV_GROUPS: NavGroup[] = [
  {
    key: 'worker',
    label: 'Worker',
    items: [
      { to: '/worker', label: 'Bursa Tugas', icon: <Briefcase className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/worker/my-jobs', label: 'Pekerjaan Saya', icon: <FileText className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
    ],
  },
];

const AFFILIATE_NAV_GROUPS: NavGroup[] = [
  {
    key: 'affiliate',
    label: 'Afiliasi',
    items: [
      { to: '/affiliate', label: 'Dashboard Afiliasi', icon: <LayoutDashboard className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
      { to: '/affiliate/payout', label: 'Rekening Tujuan', icon: <Wallet className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
    ],
  },
];

interface OwnerDNDStatus {
  enabled: boolean;
  active_now: boolean;
  scheduled: boolean;
  start_at?: string;
  end_at?: string;
  wakeup_at?: string;
  reason?: string;
  wakeup_minutes: number;
  wakeup_call_sent: boolean;
  timezone: string;
  active_orders_count: number;
}

function formatDNDClock(iso?: string, tz = 'Asia/Jakarta'): string {
  if (!iso) return '-';
  try {
    return new Intl.DateTimeFormat('id-ID', {
      hour: '2-digit',
      minute: '2-digit',
      hour12: false,
      timeZone: tz,
    })
      .format(new Date(iso))
      .replace('.', ':');
  } catch {
    return iso;
  }
}

export function AppShell({ children }: { children: React.ReactNode }) {
  const { user, appName, branding, timezone, gateway, dndVersion, logout } = useAuth();
  const { brands, activeBrandId, activeBrand, setBrandId, hasBrandAccess, loadingBrands, brandQueryParam } = useBrand();
  const { toast } = useToast();
  const navigate = useNavigate();
  const location = useLocation();
  const isInbox = location.pathname.startsWith('/inbox');
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [preferredCollapsed, setPreferredCollapsed] = useState(false);
  const [inboxCollapsedOverride, setInboxCollapsedOverride] = useState<boolean | null>(null);
  const [hoverTip, setHoverTip] = useState<{ label: string; top: number } | null>(null);
  const prevIsInboxRef = useRef(isInbox);
  const [profileOpen, setProfileOpen] = useState(false);
  const [notifOpen, setNotifOpen] = useState(false);
  const profileRef = useRef<HTMLDivElement | null>(null);
  const notifRef = useRef<HTMLDivElement | null>(null);
  const [helpOpen, setHelpOpen] = useState(false);
  const [dndState, setDndState] = useState<OwnerDNDStatus | null>(null);
  const [dndBusy, setDndBusy] = useState(false);
  const [dndStartTime, setDndStartTime] = useState('01:00');
  const [dndEndTime, setDndEndTime] = useState('06:00');

  useEffect(() => {
    if (!user || user.role !== 'owner') {
      setDndState(null);
      return;
    }
    apiFetch<OwnerDNDStatus>('/api/v1/settings/dnd')
      .then((res) => setDndState(res))
      .catch(() => {});
  }, [user, dndVersion]);

  const applyDND = async (payload: Record<string, unknown>, okMsg: string) => {
    setDndBusy(true);
    try {
      const res = await apiFetch<OwnerDNDStatus>('/api/v1/settings/dnd', {
        method: 'PUT',
        body: JSON.stringify(payload),
      });
      setDndState(res);
      toast.success(okMsg);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal memperbarui mode DND.');
    } finally {
      setDndBusy(false);
    }
  };

  useEffect(() => {
    if (!profileOpen && !notifOpen) return;
    const onOutside = (e: MouseEvent) => {
      const target = e.target as Node;
      if (profileOpen && profileRef.current && !profileRef.current.contains(target)) {
        setProfileOpen(false);
      }
      if (notifOpen && notifRef.current && !notifRef.current.contains(target)) {
        setNotifOpen(false);
      }
    };
    document.addEventListener('mousedown', onOutside);
    return () => document.removeEventListener('mousedown', onOutside);
  }, [profileOpen, notifOpen]);
  const [unreadCount, setUnreadCount] = useState(0);
  const [notifs, setNotifs] = useState<Array<{ id: string; brand_name?: string; brand_color?: string; title: string; body: string; is_read: boolean }>>([]);

  useEffect(() => {
    if (isInbox && !prevIsInboxRef.current) {
      setInboxCollapsedOverride(null);
    }
    if (!isInbox) {
      setInboxCollapsedOverride(null);
    }
    prevIsInboxRef.current = isInbox;
    setHoverTip(null);
  }, [isInbox]);

  const isCollapsed = isInbox ? (inboxCollapsedOverride ?? true) : preferredCollapsed;

  const toggleDesktopSidebar = () => {
    setHoverTip(null);
    if (isInbox) {
      setInboxCollapsedOverride(!isCollapsed);
    } else {
      setPreferredCollapsed((c) => !c);
    }
  };

  useEffect(() => {
    if (!user) return;
    apiFetch<{ items: Array<{ id: string; brand_name?: string; brand_color?: string; title: string; body: string; is_read: boolean }>; unread_count: number }>(
      `/api/v1/notifications${brandQueryParam('?')}`
    )
      .then((res) => {
        setNotifs(res.items || []);
        setUnreadCount(res.unread_count || 0);
      })
      .catch(() => {});
  }, [user, activeBrandId, brandQueryParam]);

  const hasCSAccess = user?.role === 'worker' && brands.some((b) => b.can_cs);
  const navGroups =
    user?.role === 'worker'
      ? hasCSAccess
        ? [
            {
              key: 'worker',
              label: 'Worker',
              items: [
                ...WORKER_NAV_GROUPS[0].items,
                { to: '/inbox', label: 'Chat CS', icon: <MessageSquare className="h-5 w-5 shrink-0" strokeWidth={2.3} /> },
              ],
            },
          ]
        : WORKER_NAV_GROUPS
      : user?.role === 'affiliate'
        ? AFFILIATE_NAV_GROUPS
        : OWNER_NAV_GROUPS;
  const roleLabel = user?.role === 'owner' ? 'Admin / Owner' : user?.role === 'worker' ? 'Worker' : 'Afiliasi';
  const gwOnline = gateway?.connected ?? false;

  const handleLogout = async () => {
    await logout();
    navigate('/login');
  };

  const handleMarkRead = async (id: string) => {
    await apiFetch(`/api/v1/notifications/${id}/read`, { method: 'POST' }).catch(() => {});
    setNotifs((prev) => prev.map((n) => (n.id === id ? { ...n, is_read: true } : n)));
    setUnreadCount((c) => Math.max(0, c - 1));
  };

  const showTip = (label: string, el: HTMLElement | null) => {
    if (!el) return;
    const rect = el.getBoundingClientRect();
    setHoverTip({ label, top: rect.top + rect.height / 2 });
  };

  const renderSidebarBody = (collapsed: boolean) => (
    <div className="flex h-full flex-col bg-paper">
      <nav
        className={cn('no-scrollbar flex-1 overflow-y-auto py-3', collapsed ? 'px-2' : 'px-3')}
        aria-label="Navigasi utama"
        onScroll={() => setHoverTip(null)}
      >
        {navGroups.map((group, groupIdx) => (
          <div key={group.key} className={cn(groupIdx > 0 && (collapsed ? 'mt-2' : 'mt-3'))}>
            {collapsed ? (
              groupIdx > 0 ? (
                <div className="mx-auto my-2 h-[2px] w-7 rounded-full bg-warm-line" aria-hidden="true" />
              ) : null
            ) : (
              <div className="px-3 pb-1 pt-1 text-[10px] font-black uppercase tracking-[0.08em] text-ink/55">
                {group.label}
              </div>
            )}
            <div className="space-y-1">
              {group.items.map((item) => (
                <NavLink
                  key={item.to}
                  to={item.to}
                  end={item.to === '/dashboard' || item.to === '/worker' || item.to === '/affiliate'}
                  aria-label={item.label}
                  onClick={() => {
                    setDrawerOpen(false);
                    setHoverTip(null);
                  }}
                  onMouseEnter={(e) => collapsed && showTip(item.label, e.currentTarget)}
                  onMouseLeave={() => collapsed && setHoverTip(null)}
                  onFocus={(e) => collapsed && showTip(item.label, e.currentTarget)}
                  onBlur={() => collapsed && setHoverTip(null)}
                  className={({ isActive }) =>
                    cn(
                      'pop-focus flex items-center rounded-[12px] text-[15px] font-extrabold transition-all',
                      collapsed ? 'mx-auto h-11 w-11 justify-center' : 'min-h-[42px] gap-3 px-3.5 py-2',
                      isActive
                        ? 'border-2 border-ink bg-mint text-ink shadow-pop-sm'
                        : 'border-2 border-transparent text-ink hover:border-ink/40 hover:bg-paper-muted'
                    )
                  }
                >
                  {item.icon}
                  {!collapsed && <span className="truncate">{item.label}</span>}
                </NavLink>
              ))}
            </div>
          </div>
        ))}
      </nav>

      {/* Bottom connection card (Owner only) */}
      {user?.role === 'owner' && (
        <div className={cn('border-t-2 border-warm-line', collapsed ? 'p-2' : 'p-3')}>
          {collapsed ? (
            <button
              type="button"
              aria-label={`WhatsApp API · ${gwOnline ? 'Terhubung' : 'Terputus'}`}
              onClick={() => {
                setDrawerOpen(false);
                setHoverTip(null);
                navigate('/integrations');
              }}
              onMouseEnter={(e) => showTip(`WhatsApp API · ${gwOnline ? 'Terhubung' : 'Terputus'}`, e.currentTarget)}
              onMouseLeave={() => setHoverTip(null)}
              onFocus={(e) => showTip(`WhatsApp API · ${gwOnline ? 'Terhubung' : 'Terputus'}`, e.currentTarget)}
              onBlur={() => setHoverTip(null)}
              className="pop-focus relative mx-auto flex h-11 w-11 items-center justify-center rounded-[12px] border-2 border-ink bg-paper shadow-pop-sm transition-transform hover:-translate-y-0.5"
            >
              <span className="flex h-7 w-7 items-center justify-center rounded-full border-2 border-ink bg-mint text-[10px] font-black text-ink">
                WA
              </span>
              <span
                className={cn(
                  'absolute -right-1 -top-1 h-3.5 w-3.5 rounded-full border-2 border-ink',
                  gwOnline ? 'bg-[#16A34A]' : 'bg-danger'
                )}
              />
            </button>
          ) : (
            <div className="rounded-[14px] border-2 border-ink bg-paper p-3 shadow-pop-sm">
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="flex h-7 w-7 shrink-0 items-center justify-center rounded-full border-2 border-ink bg-mint text-xs font-black">
                    WA
                  </span>
                  <div>
                    <div className="text-[13px] font-black leading-tight text-ink">WhatsApp API</div>
                    <div className={cn('text-[11px] font-bold', gwOnline ? 'text-success' : 'text-danger')}>
                      {gwOnline ? 'Terhubung & siap pakai' : 'Koneksi terputus'}
                    </div>
                  </div>
                </div>
                {gwOnline ? (
                  <CheckCircle2 className="h-4 w-4 shrink-0 text-success" strokeWidth={2.6} />
                ) : (
                  <AlertTriangle className="h-4 w-4 shrink-0 text-danger" strokeWidth={2.6} />
                )}
              </div>
              <button
                type="button"
                onClick={() => {
                  setDrawerOpen(false);
                  navigate('/integrations');
                }}
                className="pop-btn pop-focus mt-3 flex min-h-[38px] w-full items-center justify-center gap-1.5 bg-lilac px-3 py-1.5 text-[13px] text-ink"
              >
                Kelola Koneksi →
              </button>
            </div>
          )}
        </div>
      )}
    </div>
  );

  return (
    <div className={cn('flex flex-col bg-paper text-ink', isInbox ? 'h-[100dvh] overflow-hidden' : 'min-h-screen')}>
      <PullToRefresh isInbox={isInbox} disabled={drawerOpen || helpOpen} />
      {/* Floating Header (rounded all 4 corners, spaced from top & sides, transparent backdrop behind it) */}
      <header className="fixed left-2.5 right-2.5 top-[calc(0.5rem+env(safe-area-inset-top))] z-40 flex h-[64px] items-center justify-between gap-2 rounded-[18px] border-2 border-ink bg-mint px-2.5 shadow-pop sm:px-4 lg:left-3.5 lg:right-3.5 lg:top-3 lg:h-[74px] lg:px-5">
        <div className="flex min-w-0 items-center gap-2 sm:gap-3">
          <button
            type="button"
            onClick={() => setDrawerOpen(true)}
            aria-label="Buka menu navigasi"
            className="pop-btn pop-focus flex h-10 w-10 shrink-0 items-center justify-center bg-paper lg:hidden"
          >
            <Menu className="h-5 w-5" strokeWidth={2.6} />
          </button>

          <button
            type="button"
            onClick={() => navigate(user?.role === 'worker' ? '/worker' : user?.role === 'affiliate' ? '/affiliate' : '/dashboard')}
            className="pop-focus flex min-w-0 shrink items-center gap-2"
          >
            <BrandMark branding={branding} variant="header" />
          </button>

          <button
            type="button"
            onClick={toggleDesktopSidebar}
            aria-label={isCollapsed ? 'Perluas sidebar' : 'Ciutkan sidebar'}
            title={isCollapsed ? 'Perluas sidebar' : 'Ciutkan sidebar'}
            aria-pressed={isCollapsed}
            className="pop-btn pop-focus hidden h-10 w-10 shrink-0 items-center justify-center bg-paper lg:flex"
          >
            {isCollapsed ? (
              <PanelLeftOpen className="h-5 w-5" strokeWidth={2.4} />
            ) : (
              <PanelLeftClose className="h-5 w-5" strokeWidth={2.4} />
            )}
          </button>

          <span className="hidden items-center gap-1.5 rounded-full border-2 border-ink bg-mint-soft px-3 py-1 text-[12px] font-extrabold text-ink lg:inline-flex">
            <span className="inline-block h-2.5 w-2.5 rounded-full bg-success" />
            WhatsApp API
          </span>

          <span className="hidden h-7 w-[2px] bg-ink/40 lg:inline-block" aria-hidden="true" />

          {/* Global Multi-Brand Switcher (desktop header; moved inside profile dropdown on mobile) */}
          <div className="hidden min-w-[164px] max-w-[235px] lg:block">
            <PopSelect
              ariaLabel="Pilih brand aktif"
              value={activeBrandId}
              onChange={(val) => setBrandId(val)}
              size="lg"
              prefixIcon={
                activeBrand ? (
                  <span
                    className={cn(
                      'h-2.5 w-2.5 rounded-full border-[1.5px] border-ink',
                      brandDotClass(activeBrand.color_token)
                    )}
                  />
                ) : (
                  <Store className="h-3.5 w-3.5 text-ink" strokeWidth={2.5} />
                )
              }
              options={[
                ...(user?.role === 'owner' || brands.length > 1
                  ? [
                      {
                        value: 'all',
                        label: 'Semua Brand',
                        prefix: <Store className="h-3.5 w-3.5 text-ink" strokeWidth={2.4} />,
                      },
                    ]
                  : []),
                ...brands.map((b) => ({
                  value: b.id,
                  label: b.name,
                  prefix: (
                    <span
                      className={cn(
                        'h-2.5 w-2.5 rounded-full border-[1.5px] border-ink',
                        brandDotClass(b.color_token)
                      )}
                    />
                  ),
                })),
              ]}
              buttonClassName="h-10 rounded-full border-2 border-ink bg-paper px-3.5 text-[13px] font-black shadow-pop-sm hover:bg-paper-muted"
              menuClassName="min-w-[210px]"
            />
          </div>
        </div>

        <div className="flex shrink-0 items-center gap-2 sm:gap-3">
          {/* Live API Status Pill (desktop header; inside profile dropdown on mobile) */}
          <span
            className={cn(
              'hidden items-center gap-1.5 rounded-full border-2 border-ink px-3 py-1.5 text-[13px] font-extrabold shadow-pop-sm lg:inline-flex',
              gwOnline ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
            )}
          >
            <span className={cn('h-2.5 w-2.5 rounded-full border border-ink', gwOnline ? 'bg-[#16A34A]' : 'bg-danger')} />
            {gwOnline ? 'API Aktif' : 'Gateway Terputus'}
          </span>

          {/* Notifications */}
          <div ref={notifRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setNotifOpen((o) => !o);
                setProfileOpen(false);
              }}
              aria-label={`Notifikasi (${unreadCount} belum dibaca)`}
              className="pop-btn pop-focus relative flex h-10 w-10 items-center justify-center bg-paper lg:h-11 lg:w-11"
            >
              <Bell className="h-5 w-5" strokeWidth={2.4} />
              {unreadCount > 0 && (
                <span className="absolute -right-1.5 -top-1.5 flex min-h-[20px] min-w-[20px] items-center justify-center rounded-full border-2 border-ink bg-lemon px-1 text-[10px] font-black text-ink">
                  {unreadCount > 99 ? '99+' : unreadCount}
                </span>
              )}
            </button>
            {notifOpen && (
              <div className="pop-card fixed left-2.5 right-2.5 top-[calc(78px+env(safe-area-inset-top))] z-50 p-3 sm:absolute sm:left-auto sm:right-0 sm:top-full sm:mt-2 sm:w-80">
                <div className="mb-2 flex items-center justify-between border-b border-warm-line pb-2">
                  <span className="text-sm font-black">Notifikasi</span>
                  <button
                    type="button"
                    onClick={() => setNotifOpen(false)}
                    className="pop-focus rounded p-0.5 hover:bg-paper-muted"
                    aria-label="Tutup notifikasi"
                  >
                    <X className="h-4 w-4" />
                  </button>
                </div>
                <div className="max-h-72 space-y-2 overflow-y-auto">
                  {notifs.length === 0 ? (
                    <p className="py-4 text-center text-xs font-bold text-ink/60">Tidak ada notifikasi.</p>
                  ) : (
                    notifs.map((n) => (
                      <button
                        key={n.id}
                        type="button"
                        onClick={() => handleMarkRead(n.id)}
                        className={cn(
                          'w-full rounded-[10px] border-2 border-ink/20 p-2.5 text-left transition-colors',
                          n.is_read ? 'bg-paper' : 'border-ink bg-mint-soft/50'
                        )}
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="min-w-0 break-words text-xs font-black text-ink">{n.title}</span>
                          {n.brand_name && <BrandBadge name={n.brand_name} color={n.brand_color} />}
                        </div>
                        <div className="mt-0.5 break-words text-xs font-semibold text-ink/80">{n.body}</div>
                      </button>
                    ))
                  )}
                </div>
              </div>
            )}
          </div>

          {/* Help button (desktop header; inside profile dropdown on mobile) */}
          <button
            type="button"
            onClick={() => setHelpOpen(true)}
            aria-label="Bantuan"
            className="pop-btn pop-focus hidden h-11 w-11 items-center justify-center bg-paper lg:flex"
          >
            <HelpCircle className="h-5 w-5" strokeWidth={2.4} />
          </button>

          {/* Profile dropdown */}
          <div ref={profileRef} className="relative">
            <button
              type="button"
              onClick={() => {
                setProfileOpen((o) => !o);
                setNotifOpen(false);
              }}
              aria-label="Menu profil"
              className="pop-btn pop-focus flex h-10 items-center gap-1.5 bg-paper pl-1 pr-2 lg:h-11 lg:gap-2 lg:pl-1.5 lg:pr-3"
            >
              <CartoonAvatar seed={user?.avatar_seed} name={user?.full_name} size={30} />
              <span className="hidden text-left leading-tight lg:block">
                <span className="block max-w-[110px] truncate text-[13px] font-black text-ink">{user?.full_name}</span>
                <span className="block text-[11px] font-bold text-ink/70">{roleLabel}</span>
              </span>
              {user?.role === 'owner' && dndState?.enabled && (dndState.active_now || dndState.scheduled) && (
                <span
                  className={cn(
                    'inline-flex items-center gap-1 rounded-full border border-ink px-1.5 py-0.5 text-[10px] font-black leading-none',
                    dndState.active_now ? 'bg-lilac text-ink' : 'bg-lemon text-ink'
                  )}
                  title={dndState.active_now ? 'Mode DND aktif' : 'Mode DND terjadwal'}
                >
                  <Moon className="h-2.5 w-2.5" strokeWidth={2.6} />
                  DND
                </span>
              )}
              <ChevronDown className="h-4 w-4 text-ink" strokeWidth={2.5} />
            </button>
            {profileOpen && (
              <div className="pop-card no-scrollbar absolute right-0 z-50 mt-2 max-h-[82vh] w-72 max-w-[calc(100vw-1.25rem)] overflow-y-auto p-2.5">
                <div className="border-b border-warm-line px-2.5 pb-2 pt-1">
                  <div className="truncate text-sm font-black">{user?.full_name}</div>
                  <div className="truncate text-xs font-semibold text-ink/70">{user?.email}</div>
                </div>

                {user?.role === 'owner' && (
                  <div className="space-y-2 border-b border-warm-line py-2.5 px-1">
                    <div className="flex items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1.5 text-[11px] font-black uppercase tracking-wide text-ink/75">
                        <Moon className="h-3.5 w-3.5" strokeWidth={2.5} />
                        Masa Kerja / DND
                      </span>
                      <span
                        className={cn(
                          'rounded-full border border-ink px-2 py-0.5 text-[10px] font-black',
                          dndState?.active_now
                            ? 'bg-lilac text-ink'
                            : dndState?.scheduled
                              ? 'bg-lemon text-ink'
                              : 'bg-paper-muted text-ink/60'
                        )}
                      >
                        {dndState?.active_now ? 'Aktif' : dndState?.scheduled ? 'Terjadwal' : 'Nonaktif'}
                      </span>
                    </div>

                    {dndState?.enabled && (dndState.active_now || dndState.scheduled) ? (
                      <div className="space-y-2 rounded-[12px] border-2 border-ink bg-lilac/30 p-2.5">
                        <div className="text-xs font-black text-ink">
                          {formatDNDClock(dndState.start_at, timezone)} – {formatDNDClock(dndState.end_at, timezone)}{' '}
                          {dndState.timezone || 'WIB'}
                        </div>
                        {dndState.wakeup_at && (
                          <div className="text-[11px] font-bold text-ink/80">
                            Telepon bangun: {formatDNDClock(dndState.wakeup_at, timezone)} {dndState.timezone || 'WIB'}
                            {dndState.wakeup_call_sent ? ' (terkirim)' : ''}
                          </div>
                        )}
                        <button
                          type="button"
                          disabled={dndBusy}
                          onClick={() => void applyDND({ enabled: false }, 'Mode DND dimatikan.')}
                          className="pop-btn w-full bg-paper px-2.5 py-1.5 text-xs font-black text-danger hover:bg-danger-bg disabled:opacity-60"
                        >
                          {dndBusy ? 'Memproses…' : 'Matikan DND'}
                        </button>
                      </div>
                    ) : (
                      <div className="space-y-2">
                        <div className="flex flex-wrap gap-1.5">
                          {[
                            { label: '2 Jam', payload: { enabled: true, duration_minutes: 120 }, msg: 'DND aktif 2 jam ke depan.' },
                            { label: '4 Jam', payload: { enabled: true, duration_minutes: 240 }, msg: 'DND aktif 4 jam ke depan.' },
                            { label: '6 Jam', payload: { enabled: true, duration_minutes: 360 }, msg: 'DND aktif 6 jam ke depan.' },
                            {
                              label: '01:00–06:00',
                              payload: { enabled: true, start_time: '01:00', end_time: '06:00', wakeup_minutes: 30 },
                              msg: 'Mode DND 01:00–06:00 diaktifkan.',
                            },
                          ].map((p) => (
                            <button
                              key={p.label}
                              type="button"
                              disabled={dndBusy}
                              onClick={() => void applyDND(p.payload, p.msg)}
                              className="flex-auto rounded-[9px] border-[1.5px] border-ink bg-paper-muted px-2 py-1 text-[11px] font-extrabold text-ink hover:bg-lemon disabled:opacity-60"
                            >
                              {p.label}
                            </button>
                          ))}
                        </div>
                        <div className="grid grid-cols-2 gap-1.5">
                          <label className="block">
                            <span className="mb-0.5 block text-[10px] font-black text-ink/60">Mulai</span>
                            <input
                              type="time"
                              value={dndStartTime}
                              onChange={(e) => setDndStartTime(e.target.value)}
                              className="w-full rounded-[9px] border-[1.5px] border-ink bg-paper px-2 py-1 text-xs font-extrabold text-ink"
                            />
                          </label>
                          <label className="block">
                            <span className="mb-0.5 block text-[10px] font-black text-ink/60">Sampai</span>
                            <input
                              type="time"
                              value={dndEndTime}
                              onChange={(e) => setDndEndTime(e.target.value)}
                              className="w-full rounded-[9px] border-[1.5px] border-ink bg-paper px-2 py-1 text-xs font-extrabold text-ink"
                            />
                          </label>
                        </div>
                        <button
                          type="button"
                          disabled={dndBusy || !dndEndTime}
                          onClick={() =>
                            void applyDND(
                              { enabled: true, start_time: dndStartTime, end_time: dndEndTime, wakeup_minutes: 30 },
                              `Mode DND ${dndStartTime}–${dndEndTime} diaktifkan.`
                            )
                          }
                          className="pop-btn w-full bg-mint px-2.5 py-1.5 text-xs font-black text-ink disabled:opacity-60"
                        >
                          {dndBusy ? 'Menyimpan…' : 'Aktifkan DND'}
                        </button>
                        <p className="text-[10px] font-bold leading-snug text-ink/60">
                          AI tolak deadline di jam DND &amp; telepon 30 mnt sebelum selesai.
                        </p>
                      </div>
                    )}
                  </div>
                )}

                {/* Mobile-only controls moved out of header to prevent overlap */}
                <div className="space-y-2 border-b border-warm-line py-2.5 lg:hidden">
                  <div className="flex items-center justify-between gap-2 px-1">
                    <span className="text-[11px] font-black uppercase tracking-wide text-ink/60">Status API</span>
                    <span
                      className={cn(
                        'inline-flex items-center gap-1.5 rounded-full border border-ink px-2.5 py-0.5 text-[11px] font-extrabold',
                        gwOnline ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger'
                      )}
                    >
                      <span className={cn('h-2 w-2 rounded-full border border-ink', gwOnline ? 'bg-[#16A34A]' : 'bg-danger')} />
                      {gwOnline ? 'API Aktif' : 'Terputus'}
                    </span>
                  </div>

                  {brands.length > 0 && (
                    <div className="space-y-1 px-1">
                      <div className="text-[11px] font-black uppercase tracking-wide text-ink/60">Pilih Brand</div>
                      <div className="max-h-36 space-y-1 overflow-y-auto">
                        {(user?.role === 'owner' || brands.length > 1) && (
                          <button
                            type="button"
                            onClick={() => {
                              setBrandId('all');
                              setProfileOpen(false);
                            }}
                            className={cn(
                              'flex w-full items-center gap-2 rounded-[9px] border px-2.5 py-1.5 text-left text-xs font-black transition-colors',
                              activeBrandId === 'all'
                                ? 'border-ink bg-mint-soft'
                                : 'border-transparent hover:border-ink/30 hover:bg-paper-muted'
                            )}
                          >
                            <Store className="h-3.5 w-3.5 shrink-0" strokeWidth={2.4} />
                            <span className="truncate">Semua Brand</span>
                          </button>
                        )}
                        {brands.map((b) => (
                          <button
                            key={b.id}
                            type="button"
                            onClick={() => {
                              setBrandId(b.id);
                              setProfileOpen(false);
                            }}
                            className={cn(
                              'flex w-full items-center gap-2 rounded-[9px] border px-2.5 py-1.5 text-left text-xs font-black transition-colors',
                              activeBrandId === b.id
                                ? 'border-ink bg-mint-soft'
                                : 'border-transparent hover:border-ink/30 hover:bg-paper-muted'
                            )}
                          >
                            <span
                              className={cn(
                                'h-2.5 w-2.5 shrink-0 rounded-full border-[1.5px] border-ink',
                                brandDotClass(b.color_token)
                              )}
                            />
                            <span className="truncate">{b.name}</span>
                          </button>
                        ))}
                      </div>
                    </div>
                  )}

                  <button
                    type="button"
                    onClick={() => {
                      setProfileOpen(false);
                      setHelpOpen(true);
                    }}
                    className="pop-focus flex w-full items-center gap-2 rounded-[10px] px-2.5 py-1.5 text-left text-xs font-extrabold text-ink hover:bg-paper-muted"
                  >
                    <HelpCircle className="h-4 w-4" strokeWidth={2.4} />
                    Bantuan &amp; Tentang
                  </button>
                </div>

                <button
                  type="button"
                  onClick={handleLogout}
                  className="pop-focus mt-1.5 flex w-full items-center gap-2 rounded-[10px] px-2.5 py-2 text-left text-sm font-extrabold text-danger hover:bg-danger-bg"
                >
                  <LogOut className="h-4 w-4" strokeWidth={2.4} />
                  Keluar
                </button>
              </div>
            )}
          </div>
        </div>
      </header>

      {/* Body layout */}
      <div
        className={cn(
          'flex min-h-0 flex-1 pt-[calc(82px+env(safe-area-inset-top))] transition-[padding] duration-200 lg:pt-[98px]',
          isCollapsed ? 'lg:pl-[76px]' : 'lg:pl-[246px]',
          isInbox && 'overflow-hidden'
        )}
      >
        {/* Desktop fixed sidebar (flush left & bottom, rounded top-right, clear gap under floating header) */}
        <aside
          className={cn(
            'fixed bottom-0 left-0 top-[98px] z-30 hidden flex-col overflow-hidden rounded-tr-[22px] border-r-2 border-t-2 border-ink bg-paper shadow-pop-sm transition-[width] duration-200 lg:flex',
            isCollapsed ? 'w-[76px]' : 'w-[246px]'
          )}
        >
          {renderSidebarBody(isCollapsed)}
        </aside>

        {/* Fixed hover tooltip for collapsed sidebar */}
        {isCollapsed && hoverTip && (
          <div
            role="tooltip"
            style={{ top: hoverTip.top, transform: 'translateY(-50%)' }}
            className="pointer-events-none fixed left-[84px] z-[60] hidden whitespace-nowrap rounded-[10px] border-2 border-ink bg-ink px-2.5 py-1.5 text-xs font-black text-paper shadow-pop-sm lg:block"
          >
            {hoverTip.label}
          </div>
        )}

        {/* Mobile/Tablet drawer */}
        {drawerOpen && (
          <div className="fixed inset-0 z-50 flex lg:hidden">
            <div className="fixed inset-0 bg-ink/45" onClick={() => setDrawerOpen(false)} />
            <div className="relative z-10 flex h-full w-[270px] max-w-[85vw] flex-col overflow-hidden rounded-r-[24px] border-r-2 border-ink bg-paper shadow-pop-lg">
              <div className="flex h-[72px] items-center justify-between border-b-2 border-ink bg-mint px-4">
                <BrandMark branding={branding} variant="drawer" />
                <button
                  type="button"
                  onClick={() => setDrawerOpen(false)}
                  aria-label="Tutup menu"
                  className="pop-btn flex h-10 w-10 items-center justify-center bg-paper"
                >
                  <X className="h-5 w-5" strokeWidth={2.6} />
                </button>
              </div>
              <div className="flex-1 min-h-0">{renderSidebarBody(false)}</div>
            </div>
          </div>
        )}

        {/* Main Content */}
        <main
          className={cn(
            'min-w-0 flex-1',
            isInbox ? 'flex h-full min-h-0 flex-col overflow-hidden px-2.5 py-2 sm:px-5 lg:py-3' : 'px-4 py-4 sm:px-6 sm:py-5'
          )}
        >
          {user && user.role !== 'owner' && !loadingBrands && !hasBrandAccess ? (
            <div className="mx-auto mt-10 max-w-md">
              <div className="pop-card bg-paper p-6 text-center">
                <div className="mx-auto flex h-14 w-14 items-center justify-center rounded-2xl border-2 border-ink bg-lemon">
                  <Store className="h-7 w-7" strokeWidth={2.4} />
                </div>
                <h2 className="mt-4 text-lg font-black">Belum Ada Penugasan Brand</h2>
                <p className="mt-1.5 text-sm font-semibold text-ink/75">
                  Akun Anda belum ditugaskan ke brand mana pun. Hubungi Owner untuk mendapatkan akses ke brand yang relevan.
                </p>
                <button
                  type="button"
                  onClick={() => void handleLogout()}
                  className="pop-btn mt-5 bg-paper-muted px-4 py-2 text-xs font-black"
                >
                  Keluar dari Akun
                </button>
              </div>
            </div>
          ) : (
            children
          )}
        </main>
      </div>

      {/* Help Modal */}
      {helpOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/45 p-4" role="dialog" aria-modal="true" aria-label="Bantuan Aplikasi">
          <div className="pop-card w-full max-w-md p-5">
            <div className="flex items-center justify-between">
              <h2 className="text-xl font-black">Bantuan · {appName}</h2>
              <button
                type="button"
                onClick={() => setHelpOpen(false)}
                className="pop-btn flex h-9 w-9 items-center justify-center bg-paper"
                aria-label="Tutup bantuan"
              >
                <X className="h-4 w-4" strokeWidth={2.6} />
              </button>
            </div>
            <p className="mt-3 text-sm font-semibold leading-relaxed text-ink/85">
              Aplikasi ini menggunakan arsitektur terpisah antara dashboard bisnis dan gateway WhatsApp (GOWA).
              Seluruh percakapan, manajemen sesi, pesanan, dan pengiriman file dikelola langsung dari dashboard ini tanpa perlu membuka antarmuka GOWA.
            </p>
            <div className="mt-4 flex justify-end">
              <button
                type="button"
                onClick={() => setHelpOpen(false)}
                className="pop-btn bg-lemon px-4 py-2 text-sm"
              >
                Mengerti
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
