import { useCallback, useEffect, useState } from 'react';

interface BeforeInstallPromptEvent extends Event {
  prompt: () => Promise<void>;
  userChoice: Promise<{ outcome: 'accepted' | 'dismissed'; platform: string }>;
}

const RELOAD_GUARD_KEY = 'ping_pwa_last_reload';
let pwaInitialized = false;
let activeReg: ServiceWorkerRegistration | null = null;
let deferredPrompt: BeforeInstallPromptEvent | null = null;
const promptListeners = new Set<() => void>();

function notifyPromptListeners() {
  for (const fn of promptListeners) {
    fn();
  }
}

function safeReloadForUpdate() {
  try {
    const last = Number(sessionStorage.getItem(RELOAD_GUARD_KEY) || '0');
    if (Date.now() - last < 15000) return;
    sessionStorage.setItem(RELOAD_GUARD_KEY, String(Date.now()));
  } catch {
    // ignore storage errors
  }
  window.location.reload();
}

export function isStandalonePWA(): boolean {
  if (typeof window === 'undefined') return false;
  const mq = window.matchMedia?.('(display-mode: standalone)')?.matches;
  const iosStandalone = Boolean((window.navigator as { standalone?: boolean }).standalone);
  return Boolean(mq || iosStandalone);
}

export function isIOSSafari(): boolean {
  if (typeof navigator === 'undefined') return false;
  const ua = navigator.userAgent || '';
  const isIOS = /iPad|iPhone|iPod/.test(ua) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const isOtherBrowser = /CriOS|FxiOS|OPiOS|EdgiOS/.test(ua);
  return isIOS && !isOtherBrowser;
}

export function initPWA() {
  if (typeof window === 'undefined' || pwaInitialized) return;
  pwaInitialized = true;

  // Capture Android/Chromium install prompt early
  window.addEventListener('beforeinstallprompt', (e) => {
    e.preventDefault();
    deferredPrompt = e as BeforeInstallPromptEvent;
    notifyPromptListeners();
  });

  window.addEventListener('appinstalled', () => {
    deferredPrompt = null;
    notifyPromptListeners();
  });

  if (!('serviceWorker' in navigator)) return;
  const isSecure =
    window.location.protocol === 'https:' ||
    window.location.hostname === 'localhost' ||
    window.location.hostname === '127.0.0.1';
  if (!isSecure) return;

  const checkForUpdate = () => {
    if (!activeReg) return;
    activeReg.update().catch(() => {});
  };

  let hadController = Boolean(navigator.serviceWorker.controller);

  navigator.serviceWorker.addEventListener('controllerchange', () => {
    if (!hadController) {
      hadController = true;
      return;
    }
    safeReloadForUpdate();
  });

  window.addEventListener('load', () => {
    navigator.serviceWorker
      .register('/sw.js', { scope: '/', updateViaCache: 'none' })
      .then((reg) => {
        activeReg = reg;
        if (reg.waiting) {
          reg.waiting.postMessage({ type: 'SKIP_WAITING' });
        }
        reg.addEventListener('updatefound', () => {
          const nw = reg.installing;
          if (!nw) return;
          nw.addEventListener('statechange', () => {
            if (nw.state === 'installed' && navigator.serviceWorker.controller) {
              nw.postMessage({ type: 'SKIP_WAITING' });
            }
          });
        });
        checkForUpdate();
      })
      .catch(() => {});
  });

  // Check for new deploys whenever mobile app returns to foreground or reconnects
  document.addEventListener('visibilitychange', () => {
    if (document.visibilityState === 'visible') {
      checkForUpdate();
    }
  });
  window.addEventListener('pageshow', checkForUpdate);
  window.addEventListener('online', checkForUpdate);
  window.setInterval(checkForUpdate, 3 * 60 * 1000);
}

export async function pullReloadApp(): Promise<void> {
  if (typeof window === 'undefined') return;
  try {
    if ('serviceWorker' in navigator) {
      const reg = activeReg || (await navigator.serviceWorker.getRegistration());
      if (reg) {
        await Promise.race([
          reg.update().catch(() => {}),
          new Promise<void>((resolve) => window.setTimeout(resolve, 600)),
        ]);
        if (reg.waiting) {
          reg.waiting.postMessage({ type: 'SKIP_WAITING' });
          await new Promise<void>((resolve) => window.setTimeout(resolve, 150));
        }
      }
    }
  } catch {
    // ignore update check errors and reload anyway
  }
  window.location.reload();
}

export async function checkAndForcePWAUpdate(): Promise<'updated' | 'latest' | 'unsupported'> {
  if (typeof window === 'undefined') return 'unsupported';
  try {
    if ('caches' in window) {
      const keys = await caches.keys();
      await Promise.all(keys.map((k) => caches.delete(k)));
    }
    if ('serviceWorker' in navigator) {
      const reg = activeReg || (await navigator.serviceWorker.getRegistration());
      if (reg) {
        await reg.update();
        if (reg.waiting) {
          reg.waiting.postMessage({ type: 'SKIP_WAITING' });
          window.setTimeout(() => safeReloadForUpdate(), 250);
          return 'updated';
        }
      }
    }
    window.location.reload();
    return 'updated';
  } catch {
    window.location.reload();
    return 'updated';
  }
}

export function usePWAInstall() {
  const [canInstallPrompt, setCanInstallPrompt] = useState(Boolean(deferredPrompt));
  const [standalone, setStandalone] = useState(isStandalonePWA());
  const iosSafari = isIOSSafari();

  useEffect(() => {
    const sync = () => {
      setCanInstallPrompt(Boolean(deferredPrompt));
      setStandalone(isStandalonePWA());
    };
    promptListeners.add(sync);
    const mq = window.matchMedia?.('(display-mode: standalone)');
    mq?.addEventListener?.('change', sync);
    return () => {
      promptListeners.delete(sync);
      mq?.removeEventListener?.('change', sync);
    };
  }, []);

  const promptInstall = useCallback(async (): Promise<'accepted' | 'dismissed' | 'unavailable'> => {
    if (!deferredPrompt) return 'unavailable';
    await deferredPrompt.prompt();
    const res = await deferredPrompt.userChoice;
    if (res.outcome === 'accepted') {
      deferredPrompt = null;
      notifyPromptListeners();
    }
    return res.outcome;
  }, []);

  return {
    canInstallPrompt,
    standalone,
    iosSafari,
    promptInstall,
  };
}
