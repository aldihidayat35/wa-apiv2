import React, { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react';
import { apiFetch, ApiError, type AuthMeResponse, type GatewayStatus, type User } from '../lib/api';
import { applyDocumentBranding, DEFAULT_BRANDING, type AppBranding } from '../lib/branding';

export interface GowaWSEvent {
  event: string;
  device_id?: string;
  chat_jid?: string;
  message_id?: string;
  auto_ai_enabled?: boolean;
  ts: number;
}

interface AuthContextValue {
  user: User | null;
  workspaceName: string;
  appName: string;
  branding: AppBranding;
  timezone: string;
  simulationMode: boolean;
  gateway: GatewayStatus | null;
  lastGowaEvent: GowaWSEvent | null;
  dndVersion: number;
  loading: boolean;
  refreshSession: () => Promise<void>;
  refreshBranding: () => Promise<void>;
  login: (email: string, password: string) => Promise<User>;
  logout: () => Promise<void>;
  setGateway: (g: GatewayStatus) => void;
}

const AuthContext = createContext<AuthContextValue | null>(null);

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [workspaceName, setWorkspaceName] = useState('Bisnis Jasa WA');
  const [appName, setAppName] = useState('Ping!');
  const [branding, setBranding] = useState<AppBranding>(DEFAULT_BRANDING);
  const [timezone, setTimezone] = useState('Asia/Jakarta');
  const [simulationMode, setSimulationMode] = useState(false);
  const [gateway, setGateway] = useState<GatewayStatus | null>(null);
  const [lastGowaEvent, setLastGowaEvent] = useState<GowaWSEvent | null>(null);
  const [dndVersion, setDndVersion] = useState(0);
  const [loading, setLoading] = useState(true);
  const wsRef = useRef<WebSocket | null>(null);

  const applyBrandingState = useCallback((b: AppBranding) => {
    setBranding(b);
    setAppName(b.app_name || 'Ping!');
    setWorkspaceName(b.workspace_name || 'Bisnis Jasa WA');
    applyDocumentBranding(b);
  }, []);

  const refreshBranding = useCallback(async () => {
    try {
      const b = await apiFetch<AppBranding>('/api/v1/branding');
      if (b && b.app_name) {
        applyBrandingState(b);
      }
    } catch {
      // ignore
    }
  }, [applyBrandingState]);

  useEffect(() => {
    applyDocumentBranding(branding);
  }, [branding]);

  const loadPublicHealth = useCallback(async () => {
    try {
      const h = await apiFetch<{
        app_name: string;
        workspace_name: string;
        branding?: AppBranding;
        timezone: string;
        simulation_mode: boolean;
        gateway: GatewayStatus;
      }>('/api/v1/system/health');
      if (h.branding && h.branding.app_name) {
        applyBrandingState(h.branding);
      } else {
        setAppName(h.app_name || 'Ping!');
        setWorkspaceName(h.workspace_name || 'Bisnis Jasa WA');
      }
      setTimezone(h.timezone || 'Asia/Jakarta');
      setSimulationMode(Boolean(h.simulation_mode));
      setGateway(h.gateway);
    } catch {
      // ignore
    }
  }, [applyBrandingState]);

  const refreshSession = useCallback(async () => {
    try {
      const me = await apiFetch<AuthMeResponse>('/api/v1/auth/me');
      setUser(me.user);
      if (me.branding && me.branding.app_name) {
        applyBrandingState(me.branding);
      } else {
        setWorkspaceName(me.workspace_name);
        setAppName(me.app_name);
      }
      setTimezone(me.timezone);
      setSimulationMode(me.simulation_mode);
      setGateway(me.gateway);
    } catch (e) {
      if (e instanceof ApiError && e.status === 401) {
        setUser(null);
      }
      await loadPublicHealth();
    } finally {
      setLoading(false);
    }
  }, [loadPublicHealth, applyBrandingState]);

  useEffect(() => {
    void refreshSession();
  }, [refreshSession]);

  // Authenticated role-scoped WebSocket
  useEffect(() => {
    if (!user) {
      wsRef.current?.close();
      wsRef.current = null;
      return;
    }
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${window.location.host}/ws`);
    wsRef.current = ws;
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.type === 'gateway.status' && msg.payload) {
          setGateway(msg.payload as GatewayStatus);
        } else if (msg.type === 'branding.updated' && msg.payload) {
          applyBrandingState(msg.payload as AppBranding);
        } else if (msg.type === 'dnd.updated') {
          setDndVersion((v) => v + 1);
        } else if ((msg.type === 'gowa.event' || msg.type === 'gowa.device') && msg.payload) {
          setLastGowaEvent({ ...msg.payload, ts: Date.now() });
        }
      } catch {
        // ignore malformed frames
      }
    };
    ws.onclose = () => {
      if (wsRef.current === ws) wsRef.current = null;
    };
    return () => {
      ws.close();
      if (wsRef.current === ws) wsRef.current = null;
    };
  }, [user, applyBrandingState]);

  const login = useCallback(async (email: string, password: string) => {
    const res = await apiFetch<{ user: User }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ email, password }),
    });
    await refreshSession();
    return res.user;
  }, [refreshSession]);

  const logout = useCallback(async () => {
    try {
      await apiFetch('/api/v1/auth/logout', { method: 'POST' });
    } finally {
      wsRef.current?.close();
      wsRef.current = null;
      setUser(null);
      // Ensure client-side caches clear on account switch
      sessionStorage.clear();
    }
  }, []);

  return (
    <AuthContext.Provider
      value={{
        user,
        workspaceName,
        appName,
        branding,
        timezone,
        simulationMode,
        gateway,
        lastGowaEvent,
        dndVersion,
        loading,
        refreshSession,
        refreshBranding,
        login,
        logout,
        setGateway,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider');
  return ctx;
}
