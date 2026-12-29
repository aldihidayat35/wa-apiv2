import type { AppBranding } from './branding';

export interface User {
  id: string;
  email: string;
  full_name: string;
  phone: string;
  role: 'owner' | 'worker' | 'affiliate';
  avatar_seed: string;
  skills?: string[];
}

export interface GatewayStatus {
  mode: string;
  connected: boolean;
  device_id: string;
  device_label: string;
  phone_number: string;
  state: string;
  last_sync_at: string;
  last_error?: string;
  battery_pct?: number;
  supports_media: boolean;
}

export interface AuthMeResponse {
  user: User;
  workspace_name: string;
  app_name: string;
  branding?: AppBranding;
  timezone: string;
  simulation_mode: boolean;
  gateway: GatewayStatus;
}

export class ApiError extends Error {
  status: number;
  code: string;
  constructor(status: number, code: string, message: string) {
    super(message);
    this.status = status;
    this.code = code;
  }
}

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const activeBrand = typeof window !== 'undefined' ? window.localStorage.getItem('ping_active_brand') : null;
  const brandHeaders: Record<string, string> = {};
  if (activeBrand && activeBrand !== 'all') {
    brandHeaders['X-Brand-Id'] = activeBrand;
  } else if (activeBrand === 'all') {
    brandHeaders['X-Brand-Scope'] = 'all';
  }
  const isFormData = typeof FormData !== 'undefined' && init?.body instanceof FormData;
  const headers: Record<string, string> = {
    ...brandHeaders,
    ...(init?.headers as Record<string, string> | undefined ?? {}),
  };
  if (!isFormData && !headers['Content-Type']) {
    headers['Content-Type'] = 'application/json';
  }
  const res = await fetch(path, {
    credentials: 'include',
    ...init,
    headers,
  });
  const text = await res.text();
  const data = text ? JSON.parse(text) : {};
  if (!res.ok) {
    throw new ApiError(res.status, data.error || 'request_failed', data.message || `HTTP ${res.status}`);
  }
  return data as T;
}
