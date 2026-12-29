export interface AppBranding {
  app_name: string;
  short_name: string;
  workspace_name: string;
  theme_color: string;
  background_color: string;
  has_logo: boolean;
  logo_version: number;
  logo_url: string;
  favicon_url: string;
  apple_touch_icon_url: string;
  updated_at?: string;
}

export const DEFAULT_BRANDING: AppBranding = {
  app_name: 'Ping!',
  short_name: 'Ping!',
  workspace_name: 'Bisnis Jasa WA',
  theme_color: '#B8F2C6',
  background_color: '#FFFBF2',
  has_logo: false,
  logo_version: 1,
  logo_url: '',
  favicon_url: '/api/v1/branding/icon/32?v=1',
  apple_touch_icon_url: '/api/v1/branding/icon/180?v=1',
};

function upsertMeta(name: string, content: string) {
  let el = document.querySelector<HTMLMetaElement>(`meta[name="${name}"]`);
  if (!el) {
    el = document.createElement('meta');
    el.setAttribute('name', name);
    document.head.appendChild(el);
  }
  el.setAttribute('content', content);
}

function upsertLink(rel: string, href: string, extra?: Record<string, string>) {
  const selector = extra?.sizes
    ? `link[rel="${rel}"][sizes="${extra.sizes}"]`
    : `link[rel="${rel}"]`;
  let el = document.querySelector<HTMLLinkElement>(selector);
  if (!el) {
    el = document.createElement('link');
    el.setAttribute('rel', rel);
    if (extra) {
      for (const [k, v] of Object.entries(extra)) {
        el.setAttribute(k, v);
      }
    }
    document.head.appendChild(el);
  }
  el.setAttribute('href', href);
}

export function applyDocumentBranding(b: AppBranding) {
  if (typeof document === 'undefined') return;
  const ver = b.logo_version || 1;
  const title = `${b.app_name} · ${b.workspace_name}`;
  if (document.title !== title) {
    document.title = title;
  }
  upsertMeta('theme-color', b.background_color || '#FFFBF2');
  upsertMeta('apple-mobile-web-app-title', b.app_name || 'Ping!');
  upsertMeta('apple-mobile-web-app-capable', 'yes');
  upsertMeta('mobile-web-app-capable', 'yes');
  upsertLink('manifest', `/manifest.webmanifest?v=${ver}`);
  upsertLink('icon', b.favicon_url || `/api/v1/branding/icon/32?v=${ver}`, {
    type: 'image/png',
    sizes: '32x32',
  });
  upsertLink('icon', `/api/v1/branding/icon/64?v=${ver}`, {
    type: 'image/png',
    sizes: '64x64',
  });
  upsertLink('apple-touch-icon', b.apple_touch_icon_url || `/api/v1/branding/icon/180?v=${ver}`, {
    sizes: '180x180',
  });
}
