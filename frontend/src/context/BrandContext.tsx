import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { AlertTriangle, X } from 'lucide-react';
import { apiFetch } from '../lib/api';
import { useAuth } from './AuthContext';
import { cn } from '../lib/utils';

export interface Brand {
  id: string;
  slug: string;
  name: string;
  tagline: string;
  color_token: string;
  admin_contact_name?: string;
  admin_contact_phone?: string;
  working_hours?: Record<string, string>;
  order_settings?: Record<string, unknown>;
  payment_settings?: Record<string, unknown>;
  notification_settings?: Record<string, unknown>;
  is_default: boolean;
  is_active: boolean;
  can_cs?: boolean;
  device_count?: number;
  order_count?: number;
  template_count?: number;
  customer_count?: number;
  team_count?: number;
  ai_agent_id?: string;
}

const STORAGE_KEY = 'ping_active_brand';

export function brandDotClass(token?: string): string {
  switch (token) {
    case 'lilac':
      return 'bg-lilac';
    case 'lemon':
      return 'bg-lemon';
    case 'sky':
      return 'bg-[#8FD8FF]';
    case 'coral':
      return 'bg-[#FF9F8E]';
    default:
      return 'bg-mint';
  }
}

export function brandBgClass(token?: string): string {
  switch (token) {
    case 'lilac':
      return 'bg-lilac/40 text-ink';
    case 'lemon':
      return 'bg-lemon/70 text-ink';
    case 'sky':
      return 'bg-[#8FD8FF]/45 text-ink';
    case 'coral':
      return 'bg-[#FF9F8E]/45 text-ink';
    default:
      return 'bg-mint/55 text-ink';
  }
}

export function BrandBadge({ name, color, className }: { name?: string; color?: string; className?: string }) {
  if (!name) return null;
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black leading-tight whitespace-nowrap',
        brandBgClass(color),
        className
      )}
    >
      <span className={cn('h-1.5 w-1.5 rounded-full border border-ink/60', brandDotClass(color))} />
      {name}
    </span>
  );
}

interface UnsavedGuard {
  isDirty: () => boolean;
  onSave?: () => Promise<void> | void;
}

interface BrandContextValue {
  brands: Brand[];
  activeBrandId: string; // 'all' | brand UUID
  activeBrand: Brand | null;
  isAllBrands: boolean;
  hasBrandAccess: boolean;
  loadingBrands: boolean;
  setBrandId: (nextId: string) => void;
  refreshBrands: () => Promise<Brand[]>;
  registerUnsavedGuard: (guard: UnsavedGuard | null) => void;
  brandQueryParam: (prefix?: '?' | '&') => string;
  requireSingleBrand: (onPicked: (brandId: string) => void, title?: string) => void;
}

const BrandContext = createContext<BrandContextValue | null>(null);

export function BrandProvider({ children }: { children: React.ReactNode }) {
  const { user } = useAuth();
  const [brands, setBrands] = useState<Brand[]>([]);
  const [activeBrandId, setActiveBrandIdState] = useState<string>(() => localStorage.getItem(STORAGE_KEY) || 'all');
  const [hasBrandAccess, setHasBrandAccess] = useState(true);
  const [loadingBrands, setLoadingBrands] = useState(false);

  const guardRef = useRef<UnsavedGuard | null>(null);
  const [pendingSwitchId, setPendingSwitchId] = useState<string | null>(null);
  const [savingSwitch, setSavingSwitch] = useState(false);

  const [pickerState, setPickerState] = useState<{
    open: boolean;
    title: string;
    onPicked: (brandId: string) => void;
  } | null>(null);

  const applyBrandId = useCallback((nextId: string) => {
    setActiveBrandIdState(nextId);
    try {
      localStorage.setItem(STORAGE_KEY, nextId);
      localStorage.setItem('ping_brand_scope', nextId === 'all' ? 'all' : 'single');
    } catch {
      // ignore storage quota errors
    }
  }, []);

  const refreshBrands = useCallback(async () => {
    if (!user) {
      setBrands([]);
      setHasBrandAccess(true);
      return [];
    }
    setLoadingBrands(true);
    try {
      const res = await apiFetch<{ items: Brand[]; has_brand_access?: boolean }>('/api/v1/brands');
      const list = res.items || [];
      setBrands(list);
      setHasBrandAccess(user.role === 'owner' ? true : (res.has_brand_access ?? list.length > 0));

      const saved = localStorage.getItem(STORAGE_KEY) || 'all';
      if (user.role === 'owner') {
        if (saved !== 'all' && !list.some((b) => b.id === saved)) {
          applyBrandId('all');
        } else {
          applyBrandId(saved);
        }
      } else {
        if (list.length === 0) {
          applyBrandId('all');
        } else if (saved === 'all') {
          applyBrandId('all');
        } else if (!list.some((b) => b.id === saved)) {
          applyBrandId(list[0].id);
        }
      }
      return list;
    } catch {
      return [];
    } finally {
      setLoadingBrands(false);
    }
  }, [user, applyBrandId]);

  useEffect(() => {
    void refreshBrands();
  }, [refreshBrands]);

  const setBrandId = useCallback(
    (nextId: string) => {
      if (nextId === activeBrandId) return;
      if (guardRef.current?.isDirty()) {
        setPendingSwitchId(nextId);
        return;
      }
      applyBrandId(nextId);
    },
    [activeBrandId, applyBrandId]
  );

  const registerUnsavedGuard = useCallback((guard: UnsavedGuard | null) => {
    guardRef.current = guard;
  }, []);

  const activeBrand = activeBrandId === 'all' ? null : (brands.find((b) => b.id === activeBrandId) || null);
  const isAllBrands = activeBrandId === 'all';

  const brandQueryParam = useCallback(
    (prefix: '?' | '&' = '?') => {
      if (activeBrandId === 'all') return '';
      return `${prefix}brand_id=${encodeURIComponent(activeBrandId)}`;
    },
    [activeBrandId]
  );

  const requireSingleBrand = useCallback(
    (onPicked: (brandId: string) => void, title = 'Pilih Brand Tujuan') => {
      if (activeBrandId !== 'all' && brands.some((b) => b.id === activeBrandId)) {
        onPicked(activeBrandId);
        return;
      }
      if (brands.length === 1) {
        onPicked(brands[0].id);
        return;
      }
      setPickerState({ open: true, title, onPicked });
    },
    [activeBrandId, brands]
  );

  const handleConfirmDiscard = () => {
    const next = pendingSwitchId;
    setPendingSwitchId(null);
    guardRef.current = null;
    if (next) applyBrandId(next);
  };

  const handleConfirmSaveAndSwitch = async () => {
    if (!guardRef.current?.onSave) {
      handleConfirmDiscard();
      return;
    }
    setSavingSwitch(true);
    try {
      await guardRef.current.onSave();
      const next = pendingSwitchId;
      setPendingSwitchId(null);
      if (next) applyBrandId(next);
    } finally {
      setSavingSwitch(false);
    }
  };

  return (
    <BrandContext.Provider
      value={{
        brands,
        activeBrandId,
        activeBrand,
        isAllBrands,
        hasBrandAccess,
        loadingBrands,
        setBrandId,
        refreshBrands,
        registerUnsavedGuard,
        brandQueryParam,
        requireSingleBrand,
      }}
    >
      {children}

      {/* Unsaved Changes Modal when switching brand */}
      {pendingSwitchId && (
        <div className="fixed inset-0 z-[100] flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-md bg-paper p-5">
            <div className="flex items-start gap-3">
              <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border-2 border-ink bg-lemon">
                <AlertTriangle className="h-5 w-5" />
              </div>
              <div className="flex-1">
                <h3 className="text-base font-black">Perubahan Belum Disimpan</h3>
                <p className="mt-1 text-sm font-semibold text-ink/75">
                  Anda memiliki perubahan yang belum disimpan sebelum berpindah brand. Simpan terlebih dahulu atau batalkan perubahan?
                </p>
              </div>
            </div>
            <div className="mt-5 flex flex-wrap justify-end gap-2">
              <button type="button" onClick={() => setPendingSwitchId(null)} className="pop-btn bg-paper px-3 py-2 text-xs font-black">
                Batal
              </button>
              <button type="button" onClick={handleConfirmDiscard} className="pop-btn bg-paper-muted px-3 py-2 text-xs font-black text-danger">
                Buang Perubahan
              </button>
              {guardRef.current?.onSave && (
                <button
                  type="button"
                  disabled={savingSwitch}
                  onClick={() => void handleConfirmSaveAndSwitch()}
                  className="pop-btn bg-mint px-3.5 py-2 text-xs font-black disabled:opacity-60"
                >
                  {savingSwitch ? 'Menyimpan…' : 'Simpan & Pindah'}
                </button>
              )}
            </div>
          </div>
        </div>
      )}

      {/* Target Brand Picker Modal (when performing write action in "Semua Brand") */}
      {pickerState?.open && (
        <div className="fixed inset-0 z-[100] flex items-center justify-center bg-ink/40 p-4 backdrop-blur-[2px]" role="dialog" aria-modal="true">
          <div className="pop-card w-full max-w-sm bg-paper p-5">
            <div className="flex items-center justify-between gap-2">
              <h3 className="text-base font-black">{pickerState.title}</h3>
              <button type="button" onClick={() => setPickerState(null)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper p-0">
                <X className="h-4 w-4" />
              </button>
            </div>
            <p className="mt-1 text-xs font-semibold text-ink/70">
              Anda sedang melihat mode <strong>Semua Brand</strong>. Pilih satu brand tujuan untuk tindakan ini:
            </p>
            <div className="mt-4 space-y-2">
              {brands.map((b) => (
                <button
                  key={b.id}
                  type="button"
                  onClick={() => {
                    const cb = pickerState.onPicked;
                    setPickerState(null);
                    cb(b.id);
                  }}
                  className="pop-btn flex w-full items-center justify-between bg-paper px-3.5 py-2.5 text-left text-sm font-black hover:bg-mint/40"
                >
                  <span className="flex items-center gap-2">
                    <span className={cn('h-3 w-3 rounded-full border-2 border-ink', brandDotClass(b.color_token))} />
                    {b.name}
                  </span>
                  <span className="text-[11px] font-bold text-ink/60">Pilih →</span>
                </button>
              ))}
            </div>
          </div>
        </div>
      )}
    </BrandContext.Provider>
  );
}

export function useBrand() {
  const ctx = useContext(BrandContext);
  if (!ctx) throw new Error('useBrand must be used within BrandProvider');
  return ctx;
}
