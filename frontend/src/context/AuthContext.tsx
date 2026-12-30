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

export interface AITraceStepEvent {
  key: string;
  phase: string;
  label: string;
  status: 'running' | 'done' | 'skipped' | 'failed' | 'cancelled';
  detail?: string;
  started_at: string;
  ended_at?: string | null;
  duration_ms: number;
}

export interface AITraceAnalysisEvent {
  client_goal?: string;
  topic_order_state?: string;
  verified_facts?: string[];
  assumptions_blocked?: string[];
  decision?: string;
}

export interface AITraceLiveEvent {
  id: string;
  brand_id?: string;
  brand_name?: string;
  device_id?: string;
  conversation_id?: string;
  customer_name?: string;
  customer_phone?: string;
  wa_jid?: string;
  kind: 'chat_reply' | 'stage1_order' | 'vision_image' | 'vision_payment' | 'file_extract' | 'admin_copilot' | string;
  title: string;
  status: 'running' | 'completed' | 'failed' | 'cancelled' | 'escalated' | 'silent' | string;
  intent?: string;
  model_id?: string;
  input_preview?: string;
  output_preview?: string;
  error_reason?: string;
  reasoning_text?: string;
  analysis?: AITraceAnalysisEvent | null;
  steps: AITraceStepEvent[];
  tokens_in: number;
  tokens_out: number;
  cost_idr: number;
  duration_ms: number;
  started_at: string;
  ended_at?: string | null;
  updated_at: string;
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
  wsConnected: boolean;
  subscribeAITrace: (listener: (trace: AITraceLiveEvent) => void) => () => void;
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
  const [wsConnected, setWsConnected] = useState(false);
  const [loading, setLoading] = useState(true);
  const wsRef = useRef<WebSocket | null>(null);
  const aiTraceListenersRef = useRef<Set<(trace: AITraceLiveEvent) => void>>(new Set());

  const subscribeAITrace = useCallback((listener: (trace: AITraceLiveEvent) => void) => {
    aiTraceListenersRef.current.add(listener);
    return () => {
      aiTraceListenersRef.current.delete(listener);
    };
  }, []);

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

  // Authenticated role-scoped WebSocket with automatic reconnect
  useEffect(() => {
    if (!user) {
      wsRef.current?.close();
      wsRef.current = null;
      setWsConnected(false);
      return;
    }
    let stopped = false;
    let reconnectTimer: number | null = null;
    let attempt = 0;

    const connect = () => {
      if (stopped) return;
      const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const ws = new WebSocket(`${proto}//${window.location.host}/ws`);
      wsRef.current = ws;
      ws.onopen = () => {
        attempt = 0;
        if (!stopped) setWsConnected(true);
      };
      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data);
          if (msg.type === 'gateway.status' && msg.payload) {
            setGateway(msg.payload as GatewayStatus);
          } else if (msg.type === 'branding.updated' && msg.payload) {
            applyBrandingState(msg.payload as AppBranding);
          } else if (msg.type === 'dnd.updated') {
            setDndVersion((v) => v + 1);
          } else if (msg.type === 'ai.trace' && msg.payload) {
            const payload = msg.payload as AITraceLiveEvent;
            aiTraceListenersRef.current.forEach((fn) => fn(payload));
          } else if ((msg.type === 'gowa.event' || msg.type === 'gowa.device') && msg.payload) {
            setLastGowaEvent({ ...msg.payload, ts: Date.now() });
          }
        } catch {
          // ignore malformed frames
        }
      };
      ws.onclose = () => {
        if (wsRef.current === ws) wsRef.current = null;
        if (!stopped) {
          setWsConnected(false);
          attempt += 1;
          const delay = Math.min(5000, 1500 + attempt * 1000);
          reconnectTimer = window.setTimeout(connect, delay);
        }
      };
      ws.onerror = () => {
        ws.close();
      };
    };

    connect();
    return () => {
      stopped = true;
      if (reconnectTimer !== null) window.clearTimeout(reconnectTimer);
      setWsConnected(false);
      wsRef.current?.close();
      wsRef.current = null;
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
        wsConnected,
        subscribeAITrace,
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
