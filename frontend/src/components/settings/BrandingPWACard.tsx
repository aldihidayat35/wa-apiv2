import React, { useEffect, useRef, useState } from 'react';
import { Download, Image as ImageIcon, RefreshCw, Share, Smartphone, Trash2, Upload, X } from 'lucide-react';
import { useAuth } from '../../context/AuthContext';
import { useToast } from '../../context/ToastContext';
import { type AppBranding } from '../../lib/branding';
import { checkAndForcePWAUpdate, usePWAInstall } from '../../lib/pwa';
import { cn } from '../../lib/utils';

export function BrandingPWACard() {
  const { branding, refreshBranding } = useAuth();
  const { toast } = useToast();
  const { canInstallPrompt, standalone, iosSafari, promptInstall } = usePWAInstall();

  const [appName, setAppName] = useState(branding.app_name || 'Ping!');
  const [shortName, setShortName] = useState(branding.short_name || 'Ping!');
  const [workspaceName, setWorkspaceName] = useState(branding.workspace_name || 'Bisnis Jasa WA');
  const [themeColor, setThemeColor] = useState(branding.theme_color || '#B8F2C6');
  const [bgColor, setBgColor] = useState(branding.background_color || '#FFFBF2');
  const [logoFile, setLogoFile] = useState<File | null>(null);
  const [logoPreview, setLogoPreview] = useState<string>('');
  const [removeLogo, setRemoveLogo] = useState(false);
  const [saving, setSaving] = useState(false);
  const [updatingPWA, setUpdatingPWA] = useState(false);
  const [iosHelpOpen, setIosHelpOpen] = useState(false);
  const fileRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    setAppName(branding.app_name || 'Ping!');
    setShortName(branding.short_name || 'Ping!');
    setWorkspaceName(branding.workspace_name || 'Bisnis Jasa WA');
    setThemeColor(branding.theme_color || '#B8F2C6');
    setBgColor(branding.background_color || '#FFFBF2');
  }, [branding]);

  useEffect(() => {
    if (!logoFile) {
      setLogoPreview('');
      return;
    }
    const url = URL.createObjectURL(logoFile);
    setLogoPreview(url);
    return () => URL.revokeObjectURL(url);
  }, [logoFile]);

  const effectivePreviewLogo = logoPreview || (!removeLogo && branding.has_logo ? branding.logo_url : '');

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!appName.trim()) {
      toast.error('Nama aplikasi wajib diisi.');
      return;
    }
    setSaving(true);
    try {
      const fd = new FormData();
      fd.append('app_name', appName.trim());
      fd.append('short_name', shortName.trim());
      fd.append('workspace_name', workspaceName.trim());
      fd.append('theme_color', themeColor.trim());
      fd.append('background_color', bgColor.trim());
      if (removeLogo && !logoFile) {
        fd.append('remove_logo', 'true');
      }
      if (logoFile) {
        fd.append('logo', logoFile);
      }
      const resp = await fetch('/api/v1/settings/branding', {
        method: 'PUT',
        credentials: 'include',
        body: fd,
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) {
        throw new Error(data.message || `Gagal menyimpan identitas (HTTP ${resp.status})`);
      }
      setLogoFile(null);
      setRemoveLogo(false);
      if (fileRef.current) fileRef.current.value = '';
      await refreshBranding();
      toast.success(`Branding "${(data as AppBranding).app_name}" tersimpan! Favicon, header, login & ikon PWA diperbarui.`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menyimpan identitas aplikasi.');
    } finally {
      setSaving(false);
    }
  };

  const handleInstallClick = async () => {
    if (canInstallPrompt) {
      const res = await promptInstall();
      if (res === 'accepted') {
        toast.success('Aplikasi sedang dipasang ke layar utama!');
      }
      return;
    }
    if (iosSafari) {
      setIosHelpOpen(true);
      return;
    }
    setIosHelpOpen(true);
  };

  const handleForceUpdate = async () => {
    setUpdatingPWA(true);
    toast.success('Memeriksa & memuat versi terbaru aplikasi…');
    await checkAndForcePWAUpdate();
  };

  return (
    <div className="pop-card space-y-4 p-5">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-black text-ink">
            <ImageIcon className="h-5 w-5" strokeWidth={2.5} />
            Identitas Aplikasi &amp; PWA (Logo, Nama, Favicon)
          </h2>
          <p className="text-xs font-semibold text-ink/70">
            Mengatur nama &amp; logo secara dinamis untuk header dashboard, halaman login, favicon tab browser, serta ikon instalasi Android &amp; iOS.
          </p>
        </div>
        <span
          className={cn(
            'inline-flex items-center gap-1 rounded-full border-2 border-ink px-2.5 py-0.5 text-[10px] font-black',
            standalone ? 'bg-success-bg text-success' : 'bg-paper-muted text-ink/80'
          )}
        >
          <Smartphone className="h-3 w-3" strokeWidth={2.5} />
          {standalone ? 'Mode Aplikasi (PWA)' : 'Mode Browser'}
        </span>
      </div>

      <form onSubmit={handleSave} className="grid grid-cols-1 gap-5 lg:grid-cols-12">
        <div className="space-y-3 lg:col-span-7">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="block text-xs font-black">
              Nama Aplikasi
              <input
                required
                maxLength={40}
                value={appName}
                onChange={(e) => setAppName(e.target.value)}
                placeholder="Mis. Ping! / Jokiin"
                className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>
            <label className="block text-xs font-black">
              Nama Singkat (Ikon HP)
              <input
                maxLength={16}
                value={shortName}
                onChange={(e) => setShortName(e.target.value)}
                placeholder="Maks. 12–16 karakter"
                className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
              />
            </label>
          </div>

          <label className="block text-xs font-black">
            Subjudul / Nama Workspace
            <input
              maxLength={80}
              value={workspaceName}
              onChange={(e) => setWorkspaceName(e.target.value)}
              placeholder="Mis. Bisnis Jasa WA"
              className="pop-focus mt-1 h-9 w-full rounded-[10px] border-2 border-ink bg-paper px-3 text-xs font-bold"
            />
          </label>

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="block text-xs font-black">
              Warna Tema (Status Bar &amp; Ikon iOS)
              <div className="mt-1 flex items-center gap-2">
                <input
                  type="color"
                  value={/^#[0-9A-Fa-f]{6}$/.test(themeColor) ? themeColor : '#B8F2C6'}
                  onChange={(e) => setThemeColor(e.target.value.toUpperCase())}
                  className="h-9 w-11 shrink-0 cursor-pointer rounded-[8px] border-2 border-ink bg-paper p-0.5"
                />
                <input
                  value={themeColor}
                  onChange={(e) => setThemeColor(e.target.value.toUpperCase())}
                  placeholder="#B8F2C6"
                  className="pop-focus h-9 flex-1 rounded-[10px] border-2 border-ink bg-paper px-2.5 text-xs font-bold uppercase"
                />
              </div>
            </label>
            <label className="block text-xs font-black">
              Warna Latar (Splash Screen)
              <div className="mt-1 flex items-center gap-2">
                <input
                  type="color"
                  value={/^#[0-9A-Fa-f]{6}$/.test(bgColor) ? bgColor : '#FFFBF2'}
                  onChange={(e) => setBgColor(e.target.value.toUpperCase())}
                  className="h-9 w-11 shrink-0 cursor-pointer rounded-[8px] border-2 border-ink bg-paper p-0.5"
                />
                <input
                  value={bgColor}
                  onChange={(e) => setBgColor(e.target.value.toUpperCase())}
                  placeholder="#FFFBF2"
                  className="pop-focus h-9 flex-1 rounded-[10px] border-2 border-ink bg-paper px-2.5 text-xs font-bold uppercase"
                />
              </div>
            </label>
          </div>

          <div className="space-y-1.5">
            <span className="block text-xs font-black">Logo Aplikasi (PNG / JPG / WebP, disarankan kotak 512×512)</span>
            <div className="flex flex-wrap items-center gap-2">
              <input
                ref={fileRef}
                type="file"
                accept="image/png,image/jpeg,image/webp,image/gif"
                onChange={(e) => {
                  const f = e.target.files?.[0] || null;
                  setLogoFile(f);
                  if (f) setRemoveLogo(false);
                }}
                className="hidden"
              />
              <button
                type="button"
                onClick={() => fileRef.current?.click()}
                className="pop-btn inline-flex h-9 items-center gap-1.5 bg-paper px-3.5 text-xs font-black hover:bg-lemon-soft"
              >
                <Upload className="h-3.5 w-3.5" strokeWidth={2.5} />
                {logoFile ? logoFile.name : 'Pilih File Logo'}
              </button>
              {(branding.has_logo || logoFile) && !removeLogo && (
                <button
                  type="button"
                  onClick={() => {
                    setLogoFile(null);
                    setRemoveLogo(true);
                    if (fileRef.current) fileRef.current.value = '';
                  }}
                  className="inline-flex h-9 items-center gap-1 rounded-[10px] border-2 border-ink/40 bg-paper px-3 text-xs font-black text-danger hover:bg-danger-bg"
                >
                  <Trash2 className="h-3.5 w-3.5" strokeWidth={2.4} />
                  Hapus Logo
                </button>
              )}
              {removeLogo && (
                <span className="text-[11px] font-bold text-ink/70">Logo akan kembali ke ikon bawaan saat disimpan.</span>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2 pt-1">
            <button type="submit" disabled={saving} className="pop-btn bg-mint px-5 py-2 text-xs font-black disabled:opacity-60">
              {saving ? 'Menyimpan & Membuat Ikon…' : 'Simpan Identitas Aplikasi'}
            </button>
          </div>
        </div>

        {/* Live 4-Preview Panel */}
        <div className="grid grid-cols-2 gap-2.5 lg:col-span-5">
          {/* Header Preview */}
          <div className="flex flex-col items-center justify-center gap-2 rounded-[12px] border-2 border-ink p-3" style={{ backgroundColor: /^#[0-9A-Fa-f]{6}$/.test(themeColor) ? themeColor : '#B8F2C6' }}>
            <span className="text-[9px] font-black uppercase tracking-wide text-ink/70">Header</span>
            <div className="flex max-w-full items-center gap-1.5">
              {effectivePreviewLogo && (
                <img src={effectivePreviewLogo} alt="preview" className="h-7 w-7 rounded-[7px] border-2 border-ink bg-paper p-0.5 object-contain" />
              )}
              <span className="pop-wordmark truncate text-lg leading-none">{appName || 'Ping!'}</span>
            </div>
          </div>

          {/* Login Preview */}
          <div className="flex flex-col items-center justify-center gap-1.5 rounded-[12px] border-2 border-ink p-3" style={{ backgroundColor: /^#[0-9A-Fa-f]{6}$/.test(themeColor) ? themeColor : '#B8F2C6' }}>
            <span className="text-[9px] font-black uppercase tracking-wide text-ink/70">Login</span>
            {effectivePreviewLogo && (
              <img src={effectivePreviewLogo} alt="preview" className="h-9 w-9 rounded-[10px] border-2 border-ink bg-paper p-1 object-contain shadow-pop-sm" />
            )}
            <span className="pop-wordmark max-w-full truncate text-sm leading-none">{appName || 'Ping!'}</span>
          </div>

          {/* Favicon Preview */}
          <div className="flex flex-col items-center justify-center gap-2 rounded-[12px] border-2 border-ink bg-paper-muted p-3">
            <span className="text-[9px] font-black uppercase tracking-wide text-ink/70">Favicon Tab</span>
            <div className="flex items-center gap-1.5 rounded-[8px] border border-ink/40 bg-paper px-2.5 py-1">
              <img
                src={logoPreview || branding.favicon_url}
                alt="favicon"
                className="h-4 w-4 rounded-[3px] object-contain"
              />
              <span className="max-w-[70px] truncate text-[10px] font-bold">{appName || 'Ping!'}</span>
            </div>
          </div>

          {/* Home Screen Icon Preview */}
          <div className="flex flex-col items-center justify-center gap-1.5 rounded-[12px] border-2 border-ink bg-paper-muted p-3">
            <span className="text-[9px] font-black uppercase tracking-wide text-ink/70">Ikon HP</span>
            <div
              className="flex h-11 w-11 items-center justify-center overflow-hidden rounded-[12px] border-2 border-ink shadow-pop-sm"
              style={{ backgroundColor: /^#[0-9A-Fa-f]{6}$/.test(themeColor) ? themeColor : '#B8F2C6' }}
            >
              <img
                src={logoPreview || branding.apple_touch_icon_url}
                alt="pwa icon"
                className="h-full w-full object-contain"
              />
            </div>
            <span className="max-w-[85px] truncate text-[10px] font-extrabold text-ink">{shortName || appName || 'Ping!'}</span>
          </div>
        </div>
      </form>

      {/* PWA Install & Update Strip */}
      <div className="flex flex-wrap items-center justify-between gap-2.5 rounded-[12px] border-2 border-ink bg-lemon-soft/70 p-3">
        <div className="min-w-0">
          <div className="text-xs font-black text-ink">Aplikasi Mobile (PWA · Android &amp; iOS)</div>
          <div className="text-[11px] font-semibold text-ink/75">
            Update otomatis aktif setiap kali aplikasi dibuka atau kembali dari background.
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {!standalone && (
            <button
              type="button"
              onClick={() => void handleInstallClick()}
              className="pop-btn inline-flex h-8 items-center gap-1.5 bg-mint px-3 text-[11px] font-black"
            >
              <Download className="h-3.5 w-3.5" strokeWidth={2.5} />
              Install di HP
            </button>
          )}
          <button
            type="button"
            disabled={updatingPWA}
            onClick={() => void handleForceUpdate()}
            className="pop-btn inline-flex h-8 items-center gap-1.5 bg-paper px-3 text-[11px] font-black disabled:opacity-60"
          >
            <RefreshCw className={cn('h-3.5 w-3.5', updatingPWA && 'animate-spin')} strokeWidth={2.5} />
            Cek Update Terbaru
          </button>
        </div>
      </div>

      {/* iOS / Manual Install Guide Modal */}
      {iosHelpOpen && (
        <div
          className="fixed inset-0 z-[90] flex items-center justify-center bg-ink/55 p-4"
          role="dialog"
          aria-modal="true"
          onClick={() => setIosHelpOpen(false)}
        >
          <div className="pop-card w-full max-w-sm space-y-3 p-5" onClick={(e) => e.stopPropagation()}>
            <div className="flex items-start justify-between gap-2">
              <h3 className="text-base font-black text-ink">Cara Install {appName} di HP</h3>
              <button
                type="button"
                onClick={() => setIosHelpOpen(false)}
                className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"
              >
                <X className="h-4 w-4" strokeWidth={2.6} />
              </button>
            </div>
            <div className="space-y-2.5 text-xs font-semibold leading-relaxed text-ink/85">
              <div className="rounded-[10px] border border-ink/30 bg-mint-soft/60 p-2.5">
                <div className="flex items-center gap-1.5 font-black text-ink">
                  <Share className="h-3.5 w-3.5" /> iPhone / iPad (Safari)
                </div>
                <p className="mt-1">1. Tekan ikon <strong>Bagikan (Share)</strong> di bagian bawah Safari.</p>
                <p>2. Geser lalu pilih <strong>Tambah ke Layar Utama (Add to Home Screen)</strong>.</p>
              </div>
              <div className="rounded-[10px] border border-ink/30 bg-lemon-soft/70 p-2.5">
                <div className="font-black text-ink">Android (Chrome)</div>
                <p className="mt-1">1. Tekan menu <strong>⋮</strong> di pojok kanan atas Chrome.</p>
                <p>2. Pilih <strong>Tambahkan ke Layar Utama / Instal Aplikasi</strong>.</p>
              </div>
              <p className="text-[11px] text-ink/70">
                Tip: Setelah Anda mengganti logo di sini, hapus &amp; pasang ulang ikon di layar utama iOS bila cache ikon Home Screen masih menampilkan gambar lama.
              </p>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
