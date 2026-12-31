import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import {
  BookOpen,
  Bot,
  Brain,
  CheckCircle2,
  Database,
  Download,
  Edit3,
  Eye,
  FileText,
  FileUp,
  GraduationCap,
  Layers,
  MessageSquareText,
  Plus,
  Power,
  RotateCcw,
  Search,
  Smartphone,
  Sparkles,
  Trash2,
  Upload,
  Wand2,
  Workflow,
  X,
} from 'lucide-react';
import { SimChatComposer, SimDraftFile } from '../components/mint/SimChatComposer';
import { PageHeader } from '../components/mint/PageHeader';
import { apiFetch, ApiError } from '../lib/api';
import { cn, formatDateTimeID } from '../lib/utils';
import { useAuth } from '../context/AuthContext';
import { useBrand } from '../context/BrandContext';
import { useToast } from '../context/ToastContext';
import { PopSelect } from '../components/mint/PopSelect';

interface AIAgent {
  id: string;
  slug: string;
  name: string;
  brand_label: string;
  description: string;
  personality: string;
  model_override: string;
  temperature: number;
  max_tokens: number;
  is_default: boolean;
  is_active: boolean;
  skills_count: number;
  knowledge_count: number;
  memories_count: number;
  examples_count: number;
  assigned_devices: string[];
  updated_at: string;
}

interface SampleQA {
  user: string;
  assistant: string;
}

interface AISkill {
  id: string;
  agent_id: string;
  name: string;
  category: string;
  activation_mode: 'always' | 'triggered';
  priority: number;
  trigger_keywords: string[];
  instructions: string;
  sample_qa: SampleQA[];
  is_active: boolean;
  updated_at: string;
}

interface AIKnowledgeItem {
  id: string;
  agent_id: string;
  title: string;
  category: string;
  tags: string[];
  content: string;
  source_type: string;
  source_filename: string;
  is_active: boolean;
  updated_at: string;
}

interface AIMemory {
  id: string;
  agent_id: string;
  customer_wa_jid: string;
  customer_name: string;
  memory_key: string;
  memory_value: string;
  source: 'manual' | 'auto';
  updated_at: string;
}

interface AIExample {
  id: string;
  agent_id: string;
  skill_id: string | null;
  user_message: string;
  ideal_reply: string;
  notes: string;
  source: string;
  is_active: boolean;
  updated_at: string;
}

interface GowaSession {
  id: string;
  display_name: string;
  phone_number: string;
  state: string;
  ai_agent_id?: string;
  ai_agent_name?: string;
  auto_ai_enabled?: boolean;
}

interface SimTurn {
  id: string;
  role: 'user' | 'assistant';
  content: string;
  userPrompt?: string;
  attachments?: Array<{
    filename: string;
    is_image: boolean;
    inferred_role: string;
    thumbnail_data_url?: string;
  }>;
  meta?: {
    intent?: string;
    detected_zone?: string;
    model_id?: string;
    latency_ms?: number;
    tokens?: number;
    cost_idr?: number;
    image_gate_report?: {
      action: string;
      summary: string;
      tokens_saved?: boolean;
    } | null;
    matched_skills?: Array<{ id: string; name: string; activation_mode: string; reason: string }>;
    matched_knowledge?: Array<{ id: string; title: string; category: string; score: number }>;
    matched_memories?: Array<{ id: string; key: string; value: string }>;
    matched_examples?: Array<{ id: string; user_message: string }>;
  };
}

const FALLBACK_MODEL_OVERRIDE_OPTIONS = [
  { value: '', label: 'Ikut Pengaturan Fitur Chat (/ai-models)' },
  { value: 'glm-5.3-flash', label: 'glm-5.3-flash (Hemat · 50% Off)' },
  { value: 'glm-5.3-flash:fast', label: 'glm-5.3-flash:fast' },
  { value: 'glm-5.3', label: 'glm-5.3' },
  { value: 'glm-5.2', label: 'glm-5.2' },
];

type TabKey = 'personality' | 'skills' | 'knowledge' | 'memory' | 'simulator';

export function AITrainingPage() {
  const { toast } = useToast();
  const { timezone } = useAuth();
  const { activeBrandId, brands } = useBrand();

  const [agents, setAgents] = useState<AIAgent[]>([]);
  const [sessions, setSessions] = useState<GowaSession[]>([]);
  const [savedModels, setSavedModels] = useState<Array<{ id: string; name: string; model_id: string; provider: string; is_active: boolean; is_default: boolean; supports_vision: boolean }>>([]);
  const [selectedAgentId, setSelectedAgentId] = useState('');
  const [activeTab, setActiveTab] = useState<TabKey>('personality');
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);

  // Per-agent data
  const [skills, setSkills] = useState<AISkill[]>([]);
  const [knowledge, setKnowledge] = useState<AIKnowledgeItem[]>([]);
  const [memories, setMemories] = useState<AIMemory[]>([]);
  const [examples, setExamples] = useState<AIExample[]>([]);

  // Personality draft
  const [pName, setPName] = useState('');
  const [pLabel, setPLabel] = useState('');
  const [pDesc, setPDesc] = useState('');
  const [pText, setPText] = useState('');
  const [pModel, setPModel] = useState('');
  const [pTemp, setPTemp] = useState('0.4');
  const [pMaxTok, setPMaxTok] = useState('1024');

  // New Agent modal
  const [newAgentOpen, setNewAgentOpen] = useState(false);
  const [naName, setNaName] = useState('');
  const [naLabel, setNaLabel] = useState('');
  const [naDesc, setNaDesc] = useState('');

  // Skills filter & modal
  const [skillSearch, setSkillSearch] = useState('');
  const [skillModalOpen, setSkillModalOpen] = useState(false);
  const [editingSkill, setEditingSkill] = useState<AISkill | null>(null);
  const [skName, setSkName] = useState('');
  const [skCat, setSkCat] = useState('umum');
  const [skMode, setSkMode] = useState<'always' | 'triggered'>('triggered');
  const [skPrio, setSkPrio] = useState('60');
  const [skKeywords, setSkKeywords] = useState('');
  const [skInstr, setSkInstr] = useState('');
  const [skQA, setSkQA] = useState<SampleQA[]>([]);

  // Knowledge filter & modal
  const [kbSearch, setKbSearch] = useState('');
  const [kbCatFilter, setKbCatFilter] = useState('all');
  const [kbModalOpen, setKbModalOpen] = useState(false);
  const [editingKB, setEditingKB] = useState<AIKnowledgeItem | null>(null);
  const [kbTitle, setKbTitle] = useState('');
  const [kbCat, setKbCat] = useState('faq');
  const [kbTags, setKbTags] = useState('');
  const [kbContent, setKbContent] = useState('');
  const uploadDocRef = useRef<HTMLInputElement | null>(null);
  const importBackupRef = useRef<HTMLInputElement | null>(null);

  // Memory filter & modal
  const [memSearch, setMemSearch] = useState('');
  const [memModalOpen, setMemModalOpen] = useState(false);
  const [memJID, setMemJID] = useState('');
  const [memCustName, setMemCustName] = useState('');
  const [memKey, setMemKey] = useState('');
  const [memVal, setMemVal] = useState('');

  // Examples modal (manual or 1-click correction from simulator)
  const [exModalOpen, setExModalOpen] = useState(false);
  const [editingEx, setEditingEx] = useState<AIExample | null>(null);
  const [exUser, setExUser] = useState('');
  const [exReply, setExReply] = useState('');
  const [exNotes, setExNotes] = useState('');
  const [exSkillId, setExSkillId] = useState('');

  // Simulator state
  const [simName, setSimName] = useState('Aldi');
  const [simJID, setSimJID] = useState('6289529537100@s.whatsapp.net');
  const [simInput, setSimInput] = useState('');
  const [simFiles, setSimFiles] = useState<SimDraftFile[]>([]);
  const [simTurns, setSimTurns] = useState<SimTurn[]>([]);
  const [simSending, setSimSending] = useState(false);
  const [simSaveMem, setSimSaveMem] = useState(false);
  const [togglingSessionId, setTogglingSessionId] = useState<string | null>(null);

  const selectedAgent = useMemo(
    () => agents.find((a) => a.id === selectedAgentId) || agents[0] || null,
    [agents, selectedAgentId]
  );

  const modelOverrideOptions = useMemo(() => {
    const base: Array<{ value: string; label: string }> = [
      { value: '', label: 'Ikut Pengaturan Fitur Chat (/ai-models)' },
    ];
    const activeSaved = savedModels.filter((m) => m.is_active);
    if (activeSaved.length > 0) {
      for (const m of activeSaved) {
        base.push({
          value: m.id,
          label: `${m.name} · ${m.model_id}${m.is_default ? ' (Default)' : ''}`,
        });
      }
    } else {
      for (const opt of FALLBACK_MODEL_OVERRIDE_OPTIONS.slice(1)) {
        base.push(opt);
      }
    }
    if (pModel && !base.some((o) => o.value === pModel)) {
      base.push({ value: pModel, label: `${pModel} (Override lama)` });
    }
    return base;
  }, [savedModels, pModel]);

  const loadTopLevel = useCallback(async () => {
    setLoading(true);
    try {
      const [agRes, devRes, mdlRes] = await Promise.all([
        apiFetch<{ items: AIAgent[] }>('/api/v1/ai/agents'),
        apiFetch<{ items: GowaSession[] }>('/api/v1/gowa/devices').catch(() => ({ items: [] as GowaSession[] })),
        apiFetch<{ models: typeof savedModels }>('/api/v1/ai/models').catch(() => ({ models: [] as typeof savedModels })),
      ]);
      const list = agRes.items || [];
      setAgents(list);
      setSessions(devRes.items || []);
      setSavedModels(mdlRes.models || []);
      setSelectedAgentId((prev) => {
        if (activeBrandId !== 'all' && list.some((a) => a.id === activeBrandId)) {
          return activeBrandId;
        }
        return prev && list.some((a) => a.id === prev) ? prev : list[0]?.id || '';
      });
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat daftar Brand AI Agent.');
    } finally {
      setLoading(false);
    }
  }, [toast, activeBrandId]);

  useEffect(() => {
    if (activeBrandId !== 'all' && agents.some((a) => a.id === activeBrandId)) {
      setSelectedAgentId(activeBrandId);
    }
  }, [activeBrandId, agents, brands]);

  const loadAgentDetails = useCallback(async (agentId: string) => {
    if (!agentId) return;
    try {
      const [sk, kb, mm, ex] = await Promise.all([
        apiFetch<{ items: AISkill[] }>(`/api/v1/ai/agents/${agentId}/skills`),
        apiFetch<{ items: AIKnowledgeItem[] }>(`/api/v1/ai/agents/${agentId}/knowledge`),
        apiFetch<{ items: AIMemory[] }>(`/api/v1/ai/agents/${agentId}/memories`),
        apiFetch<{ items: AIExample[] }>(`/api/v1/ai/agents/${agentId}/examples`),
      ]);
      setSkills(sk.items || []);
      setKnowledge(kb.items || []);
      setMemories(mm.items || []);
      setExamples(ex.items || []);
    } catch (e) {
      toast.error(e instanceof ApiError ? e.message : 'Gagal memuat data pelatihan brand.');
    }
  }, [toast]);

  useEffect(() => {
    void loadTopLevel();
  }, [loadTopLevel]);

  useEffect(() => {
    if (!selectedAgent) return;
    setPName(selectedAgent.name);
    setPLabel(selectedAgent.brand_label);
    setPDesc(selectedAgent.description);
    setPText(selectedAgent.personality);
    setPModel(selectedAgent.model_override || '');
    setPTemp(String(selectedAgent.temperature ?? 0.2));
    setPMaxTok(String(selectedAgent.max_tokens ?? 1024));
    setSimTurns([]);
    void loadAgentDetails(selectedAgent.id);
  }, [selectedAgent?.id]);

  const refreshCountsAndDetails = async () => {
    await loadTopLevel();
    if (selectedAgent?.id) await loadAgentDetails(selectedAgent.id);
  };

  // --- Agent Manager Actions ---
  const handleCreateAgent = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!naName.trim()) return;
    setBusy(true);
    try {
      const created = await apiFetch<AIAgent>('/api/v1/ai/agents', {
        method: 'POST',
        body: JSON.stringify({ name: naName.trim(), brand_label: naLabel.trim(), description: naDesc.trim() }),
      });
      toast.success(`Brand AI Agent "${created.name}" berhasil dibuat.`);
      setNewAgentOpen(false);
      setNaName(''); setNaLabel(''); setNaDesc('');
      await loadTopLevel();
      setSelectedAgentId(created.id);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal membuat Brand AI Agent.');
    } finally {
      setBusy(false);
    }
  };

  const handleSavePersonality = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedAgent) return;
    setBusy(true);
    try {
      await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          name: pName.trim(),
          brand_label: pLabel.trim(),
          description: pDesc.trim(),
          personality: pText.trim(),
          model_override: pModel,
          temperature: Number(pTemp) || 0.2,
          max_tokens: Number(pMaxTok) || 1024,
        }),
      });
      toast.success(`Personality & setelan "${pName.trim()}" disimpan.`);
      await loadTopLevel();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan personality.');
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteAgent = async () => {
    if (!selectedAgent || selectedAgent.is_default) return;
    if (!window.confirm(`Hapus permanen Brand AI Agent "${selectedAgent.name}" beserta seluruh skill, data KB, memori, dan contoh pelatihannya?`)) return;
    setBusy(true);
    try {
      await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}`, { method: 'DELETE' });
      toast.success(`Brand "${selectedAgent.name}" dihapus.`);
      setSelectedAgentId('');
      await loadTopLevel();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menghapus brand.');
    } finally {
      setBusy(false);
    }
  };

  const handleAssignSessionAgent = async (deviceId: string, agentId: string) => {
    try {
      const res = await apiFetch<{ ai_agent_name: string }>(
        `/api/v1/gowa/devices/${encodeURIComponent(deviceId)}/ai-agent`,
        { method: 'PUT', body: JSON.stringify({ agent_id: agentId }) }
      );
      toast.success(`Sesi "${deviceId}" kini dirutekan ke AI Agent "${res.ai_agent_name}".`);
      await loadTopLevel();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menetapkan AI Agent ke sesi.');
    }
  };

  const handleToggleSessionAutoAI = async (session: GowaSession) => {
    if (togglingSessionId) return;
    const nextEnabled = !session.auto_ai_enabled;
    setTogglingSessionId(session.id);
    try {
      const res = await apiFetch<{
        device_id: string;
        auto_ai_enabled: boolean;
        updated_conversations: number;
        group_chats_protected: number;
      }>(`/api/v1/gowa/devices/${encodeURIComponent(session.id)}/auto-ai`, {
        method: 'POST',
        body: JSON.stringify({ enabled: nextEnabled }),
      });
      setSessions((prev) =>
        prev.map((s) => (s.id === session.id ? { ...s, auto_ai_enabled: Boolean(res.auto_ai_enabled) } : s))
      );
      if (res.auto_ai_enabled) {
        toast.success(
          `Auto AI sesi "${session.display_name || session.id}" AKTIF — ${res.updated_conversations} chat personal otomatis, ${res.group_chats_protected} grup tetap nonaktif.`
        );
      } else {
        toast.info(
          `Auto AI sesi "${session.display_name || session.id}" NONAKTIF — ${res.updated_conversations} chat personal kembali ke Manual.`
        );
      }
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal mengubah Auto AI sesi.');
    } finally {
      setTogglingSessionId(null);
    }
  };

  const handleExportAgent = () => {
    if (!selectedAgent) return;
    const a = document.createElement('a');
    a.href = `/api/v1/ai/agents/${selectedAgent.id}/export`;
    a.rel = 'noopener';
    document.body.appendChild(a);
    a.click();
    a.remove();
    toast.info(`Mengunduh backup JSON untuk "${selectedAgent.name}"…`);
  };

  const handleImportAgent = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file || !selectedAgent) return;
    setBusy(true);
    try {
      const fd = new FormData();
      fd.append('file', file);
      const resp = await fetch(`/api/v1/ai/agents/${selectedAgent.id}/import`, {
        method: 'POST', credentials: 'include', body: fd,
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) throw new Error(data.message || 'Gagal mengimpor backup JSON.');
      toast.success(`Impor selesai: ${data.skills_synced ?? 0} skill, ${data.knowledge_saved ?? 0} data KB, ${data.examples_added ?? 0} contoh.`);
      await refreshCountsAndDetails();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal mengimpor backup.');
    } finally {
      setBusy(false);
      if (importBackupRef.current) importBackupRef.current.value = '';
    }
  };

  // --- Skill Actions ---
  const openCreateSkill = () => {
    setEditingSkill(null);
    setSkName(''); setSkCat('layanan'); setSkMode('triggered'); setSkPrio('60'); setSkKeywords(''); setSkInstr(''); setSkQA([]);
    setSkillModalOpen(true);
  };

  const openEditSkill = (sk: AISkill) => {
    setEditingSkill(sk);
    setSkName(sk.name);
    setSkCat(sk.category);
    setSkMode(sk.activation_mode);
    setSkPrio(String(sk.priority));
    setSkKeywords((sk.trigger_keywords || []).join(', '));
    setSkInstr(sk.instructions);
    setSkQA(Array.isArray(sk.sample_qa) ? sk.sample_qa : []);
    setSkillModalOpen(true);
  };

  const handleSaveSkill = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedAgent) return;
    setBusy(true);
    try {
      const body = JSON.stringify({
        name: skName.trim(),
        category: skCat.trim() || 'umum',
        activation_mode: skMode,
        priority: Number(skPrio) || 50,
        trigger_keywords: skKeywords.split(',').map((s) => s.trim()).filter(Boolean),
        instructions: skInstr.trim(),
        sample_qa: skQA.filter((q) => q.user.trim() || q.assistant.trim()),
        is_active: editingSkill ? editingSkill.is_active : true,
      });
      if (editingSkill) {
        await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/skills/${editingSkill.id}`, { method: 'PUT', body });
        toast.success(`Skill "${skName.trim()}" diperbarui.`);
      } else {
        await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/skills`, { method: 'POST', body });
        toast.success(`Skill "${skName.trim()}" ditambahkan.`);
      }
      setSkillModalOpen(false);
      await refreshCountsAndDetails();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan skill.');
    } finally {
      setBusy(false);
    }
  };

  const handleToggleSkill = async (sk: AISkill) => {
    if (!selectedAgent) return;
    await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/skills/${sk.id}/status`, {
      method: 'PATCH', body: JSON.stringify({ is_active: !sk.is_active }),
    });
    await refreshCountsAndDetails();
  };

  const handleDeleteSkill = async (sk: AISkill) => {
    if (!selectedAgent || !window.confirm(`Hapus skill "${sk.name}"?`)) return;
    await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/skills/${sk.id}`, { method: 'DELETE' });
    toast.success(`Skill "${sk.name}" dihapus.`);
    await refreshCountsAndDetails();
  };

  // --- Knowledge Actions ---
  const handleSaveKB = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedAgent) return;
    setBusy(true);
    try {
      const body = JSON.stringify({
        title: kbTitle.trim(),
        category: kbCat.trim() || 'faq',
        tags: kbTags.split(',').map((s) => s.trim()).filter(Boolean),
        content: kbContent.trim(),
        is_active: editingKB ? editingKB.is_active : true,
      });
      if (editingKB) {
        await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/knowledge/${editingKB.id}`, { method: 'PUT', body });
        toast.success('Data pengetahuan diperbarui.');
      } else {
        await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/knowledge`, { method: 'POST', body });
        toast.success('Data pengetahuan ditambahkan.');
      }
      setKbModalOpen(false);
      await refreshCountsAndDetails();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan data pengetahuan.');
    } finally {
      setBusy(false);
    }
  };

  const handleUploadKnowledgeDoc = async (e: React.ChangeEvent<HTMLInputElement>) => {
    const file = e.target.files?.[0];
    if (!file || !selectedAgent) return;
    setBusy(true);
    try {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('category', 'dokumen');
      const resp = await fetch(`/api/v1/ai/agents/${selectedAgent.id}/knowledge/upload`, {
        method: 'POST', credentials: 'include', body: fd,
      });
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok) throw new Error(data.message || 'Gagal memproses dokumen.');
      toast.success(`Dokumen "${file.name}" diekstrak menjadi ${data.chunks_created} potongan pengetahuan!`);
      await refreshCountsAndDetails();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal mengunggah dokumen.');
    } finally {
      setBusy(false);
      if (uploadDocRef.current) uploadDocRef.current.value = '';
    }
  };

  const handleDeleteKB = async (it: AIKnowledgeItem) => {
    if (!selectedAgent || !window.confirm(`Hapus data "${it.title}"?`)) return;
    await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/knowledge/${it.id}`, { method: 'DELETE' });
    await refreshCountsAndDetails();
  };

  // --- Memory Actions ---
  const handleSaveMemory = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedAgent) return;
    setBusy(true);
    try {
      await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/memories`, {
        method: 'POST',
        body: JSON.stringify({
          customer_wa_jid: memJID.trim(),
          customer_name: memCustName.trim(),
          memory_key: memKey.trim(),
          memory_value: memVal.trim(),
        }),
      });
      toast.success('Memori pelanggan disimpan.');
      setMemModalOpen(false);
      setMemJID(''); setMemCustName(''); setMemKey(''); setMemVal('');
      await refreshCountsAndDetails();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan memori.');
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteMemory = async (m: AIMemory) => {
    if (!selectedAgent || !window.confirm(`Hapus memori "${m.memory_key}" milik ${m.customer_name || m.customer_wa_jid}?`)) return;
    await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/memories/${m.id}`, { method: 'DELETE' });
    await refreshCountsAndDetails();
  };

  // --- Training Example Actions ---
  const handleSaveExample = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!selectedAgent) return;
    setBusy(true);
    try {
      const body = JSON.stringify({
        skill_id: exSkillId || null,
        user_message: exUser.trim(),
        ideal_reply: exReply.trim(),
        notes: exNotes.trim(),
        source: editingEx ? editingEx.source : 'simulator',
        is_active: true,
      });
      if (editingEx) {
        await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/examples/${editingEx.id}`, { method: 'PUT', body });
        toast.success('Contoh pelatihan diperbarui.');
      } else {
        await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/examples`, { method: 'POST', body });
        toast.success('Disimpan ke Hasil Pelatihan permanen!');
      }
      setExModalOpen(false);
      await refreshCountsAndDetails();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Gagal menyimpan contoh pelatihan.');
    } finally {
      setBusy(false);
    }
  };

  const handleDeleteExample = async (ex: AIExample) => {
    if (!selectedAgent || !window.confirm('Hapus contoh pelatihan ini?')) return;
    await apiFetch(`/api/v1/ai/agents/${selectedAgent.id}/examples/${ex.id}`, { method: 'DELETE' });
    await refreshCountsAndDetails();
  };

  // --- Simulator Action ---
  const handleSimulateSend = async () => {
    if (!selectedAgent || (!simInput.trim() && simFiles.length === 0) || simSending) return;
    const userMsg = simInput.trim();
    const attachedNow = [...simFiles];
    const priorHistory = simTurns.map((t) => ({ role: t.role, content: t.content }));
    setSimInput('');
    setSimFiles([]);
    setSimTurns((prev) => [
      ...prev,
      {
        id: `u-${Date.now()}`,
        role: 'user',
        content: userMsg,
        attachments: attachedNow.map((f) => ({
          filename: f.file.name,
          is_image: f.isImage,
          inferred_role: f.isImage ? 'image' : 'document',
          thumbnail_data_url: f.previewUrl,
        })),
      },
    ]);
    setSimSending(true);
    try {
      let resp: Response;
      if (attachedNow.length > 0) {
        const fd = new FormData();
        fd.append('customer_name', simName.trim() || 'Kakak');
        fd.append('customer_wa_jid', simJID.trim());
        fd.append('message_text', userMsg);
        fd.append('save_auto_memory', simSaveMem ? 'true' : 'false');
        fd.append('history', JSON.stringify(priorHistory));
        for (const af of attachedNow) {
          fd.append('files', af.file);
        }
        resp = await fetch(`/api/v1/ai/agents/${selectedAgent.id}/simulate`, {
          method: 'POST',
          credentials: 'include',
          body: fd,
        });
      } else {
        resp = await fetch(`/api/v1/ai/agents/${selectedAgent.id}/simulate`, {
          method: 'POST',
          credentials: 'include',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            customer_name: simName.trim() || 'Kakak',
            customer_wa_jid: simJID.trim(),
            message_text: userMsg,
            history: priorHistory,
            save_auto_memory: simSaveMem,
          }),
        });
      }
      const data = await resp.json().catch(() => ({}));
      if (!resp.ok || !data.ok) {
        throw new Error(data.message || data.error || 'Simulator AI gagal merespons.');
      }
      setSimTurns((prev) => [
        ...prev,
        {
          id: `a-${Date.now()}`,
          role: 'assistant',
          content: data.draft_reply,
          userPrompt: userMsg,
          meta: {
            intent: data.intent,
            detected_zone: data.detected_zone,
            model_id: data.model_id,
            latency_ms: data.latency_ms,
            tokens: (data.tokens_in || 0) + (data.tokens_out || 0),
            cost_idr: data.cost_idr,
            image_gate_report: data.image_gate_report || null,
            matched_skills: data.matched_skills || [],
            matched_knowledge: data.matched_knowledge || [],
            matched_memories: data.matched_memories || [],
            matched_examples: data.matched_examples || [],
          },
        },
      ]);
      if (data.saved_memories?.length) {
        toast.info(`${data.saved_memories.length} fakta memori otomatis dicatat ke tab Memory.`);
        void refreshCountsAndDetails();
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Gagal menjalankan simulasi.');
    } finally {
      setSimSending(false);
    }
  };

  const filteredSkills = useMemo(() => {
    const q = skillSearch.trim().toLowerCase();
    return skills.filter((s) => !q || `${s.name} ${s.category} ${(s.trigger_keywords || []).join(' ')} ${s.instructions}`.toLowerCase().includes(q));
  }, [skills, skillSearch]);

  const kbCategories = useMemo(() => Array.from(new Set(knowledge.map((k) => k.category))).sort(), [knowledge]);
  const filteredKB = useMemo(() => {
    const q = kbSearch.trim().toLowerCase();
    return knowledge.filter((k) => {
      if (kbCatFilter !== 'all' && k.category.toLowerCase() !== kbCatFilter.toLowerCase()) return false;
      if (!q) return true;
      return `${k.title} ${k.category} ${(k.tags || []).join(' ')} ${k.content} ${k.source_filename}`.toLowerCase().includes(q);
    });
  }, [knowledge, kbSearch, kbCatFilter]);

  const filteredMemories = useMemo(() => {
    const q = memSearch.trim().toLowerCase();
    return memories.filter((m) => !q || `${m.customer_name} ${m.customer_wa_jid} ${m.memory_key} ${m.memory_value}`.toLowerCase().includes(q));
  }, [memories, memSearch]);

  return (
    <div className="mx-auto max-w-6xl space-y-5">
      {/* Header */}
      <PageHeader
        icon={<GraduationCap className="h-6 w-6 sm:h-7 sm:w-7" strokeWidth={2.4} />}
        iconTone="lilac"
        title="Pelatihan AI Multi-Brand"
        subtitle="Latih kepribadian, skill, dan bank data AI per brand."
        actions={
          <div className="flex w-full flex-wrap gap-2 sm:w-auto">
            <input ref={importBackupRef} type="file" accept=".json,application/json" onChange={handleImportAgent} className="hidden" />
            <button type="button" disabled={!selectedAgent || busy} onClick={() => importBackupRef.current?.click()} className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-paper px-3 py-2 text-xs sm:flex-none">
              <Upload className="h-4 w-4" /> Impor Backup
            </button>
            <button type="button" disabled={!selectedAgent} onClick={handleExportAgent} className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-paper px-3 py-2 text-xs sm:flex-none">
              <Download className="h-4 w-4" /> Ekspor Backup
            </button>
            <button type="button" onClick={() => setNewAgentOpen(true)} className="pop-btn inline-flex flex-auto items-center justify-center gap-1.5 bg-lemon px-3.5 py-2 text-xs sm:flex-none">
              <Plus className="h-4 w-4" strokeWidth={2.8} /> Tambah Brand Agent
            </button>
          </div>
        }
      />

      {/* Brand Agent Manager & Session Routing */}
      <div className="pop-card space-y-3 p-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="flex items-center gap-1.5 text-xs font-black uppercase tracking-wide text-ink">
            <Bot className="h-4 w-4" /> Daftar Brand AI Agent ({agents.length})
          </h2>
          <span className="text-[11px] font-bold text-ink/60">Pilih brand untuk mengedit data pelatihan permanennya</span>
        </div>

        {loading ? (
          <div className="text-xs font-bold text-ink/60">Memuat daftar AI Agent…</div>
        ) : (
          <div className="grid grid-cols-1 gap-3 md:grid-cols-2 lg:grid-cols-3">
            {agents.map((a, idx) => {
              const active = a.id === selectedAgent?.id;
              const tone = idx % 2 === 0 ? 'bg-mint-soft' : 'bg-lilac-soft';
              return (
                <button
                  key={a.id}
                  type="button"
                  onClick={() => setSelectedAgentId(a.id)}
                  className={cn(
                    'flex flex-col rounded-[14px] border-2 border-ink p-3.5 text-left transition-all',
                    active ? `${tone} shadow-pop-sm` : 'bg-paper hover:bg-paper-muted'
                  )}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="truncate text-sm font-black text-ink">{a.name}</span>
                        {a.is_default && <span className="rounded-full border border-ink bg-lemon px-1.5 py-0.5 text-[9px] font-black">UTAMA</span>}
                      </div>
                      <div className="truncate text-[11px] font-bold text-ink/65">{a.brand_label || a.slug}</div>
                    </div>
                    <span className={cn('shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', a.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger')}>
                      {a.is_active ? 'Aktif' : 'Nonaktif'}
                    </span>
                  </div>
                  <div className="mt-2.5 flex flex-wrap gap-1 text-[10px] font-black">
                    <span className="rounded border border-ink/30 bg-paper px-1.5 py-0.5">{a.skills_count} Skill</span>
                    <span className="rounded border border-ink/30 bg-paper px-1.5 py-0.5">{a.knowledge_count} KB</span>
                    <span className="rounded border border-ink/30 bg-paper px-1.5 py-0.5">{a.memories_count} Memori</span>
                    <span className="rounded border border-ink/30 bg-paper px-1.5 py-0.5">{a.examples_count} Latihan</span>
                  </div>
                </button>
              );
            })}
          </div>
        )}

        {/* Session -> Brand Routing */}
        {sessions.length > 0 && (
          <div className="border-t-2 border-dashed border-ink/15 pt-3">
            <div className="mb-2 flex items-center gap-1.5 text-[11px] font-black uppercase text-ink/75">
              <Smartphone className="h-3.5 w-3.5" /> Routing Sesi WhatsApp → Brand AI Agent
            </div>
            <div className="grid grid-cols-1 gap-2 md:grid-cols-2 lg:grid-cols-3">
              {sessions.map((s) => {
                const autoOn = Boolean(s.auto_ai_enabled);
                const busyToggle = togglingSessionId === s.id;
                return (
                  <div key={s.id} className="flex flex-col gap-2 rounded-[10px] border-2 border-ink bg-paper-muted px-3 py-2.5">
                    <div className="flex items-center justify-between gap-2">
                      <div className="min-w-0">
                        <div className="truncate text-xs font-black">{s.display_name || s.id}</div>
                        <div className="truncate text-[10px] font-bold text-ink/60">{s.id}</div>
                      </div>
                      <div className="w-40 shrink-0">
                        <PopSelect
                          value={s.ai_agent_id || agents[0]?.id || ''}
                          onChange={(aid) => handleAssignSessionAgent(s.id, aid)}
                          size="sm"
                          ariaLabel={`Brand AI Agent untuk sesi ${s.display_name || s.id}`}
                          options={agents.map((a) => ({ value: a.id, label: a.name }))}
                        />
                      </div>
                    </div>
                    <div className="flex items-center justify-between gap-2 border-t border-dashed border-ink/15 pt-2">
                      <span className="text-[10px] font-bold text-ink/65">
                        Semua chat personal • Grup nonaktif
                      </span>
                      <button
                        type="button"
                        disabled={busyToggle}
                        onClick={() => void handleToggleSessionAutoAI(s)}
                        className={cn(
                          'pop-btn inline-flex shrink-0 items-center gap-1 rounded-full px-2.5 py-1 text-[10px] font-black disabled:opacity-60',
                          autoOn ? 'bg-mint text-ink hover:bg-mint-soft' : 'bg-paper text-ink hover:bg-lemon'
                        )}
                      >
                        <Bot className="h-3 w-3" />
                        {busyToggle ? 'Memproses…' : autoOn ? 'Auto AI: AKTIF' : 'Auto AI: OFF'}
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        )}
      </div>

      {/* Selected Brand Tabs */}
      {selectedAgent && (
        <div className="space-y-4">
          <div className="flex flex-wrap gap-2">
            {([
              ['personality', 'Personality', Sparkles, ''],
              ['skills', `Skills (${skills.length})`, Layers, ''],
              ['knowledge', `Knowledge Base (${knowledge.length})`, BookOpen, ''],
              ['memory', `Memory (${memories.length})`, Brain, ''],
              ['simulator', `Hasil Pelatihan & Simulator (${examples.length})`, MessageSquareText, ''],
            ] as const).map(([key, label, Icon]) => (
              <button
                key={key}
                type="button"
                onClick={() => setActiveTab(key)}
                className={cn(
                  'pop-btn inline-flex items-center gap-1.5 px-3.5 py-2 text-xs',
                  activeTab === key ? 'bg-mint' : 'bg-paper hover:bg-mint-soft/40'
                )}
              >
                <Icon className="h-4 w-4" /> {label}
              </button>
            ))}
          </div>

          {/* TAB 1: Personality */}
          {activeTab === 'personality' && (
            <form onSubmit={handleSavePersonality} className="pop-card space-y-4 p-5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h2 className="text-lg font-black">Personality & Guardrail — {selectedAgent.name}</h2>
                  <p className="text-xs font-semibold text-ink/65">Identitas brand, gaya bicara, dan aturan inti permanen untuk AI Agent ini.</p>
                </div>
                <div className="flex gap-2">
                  {!selectedAgent.is_default && (
                    <button type="button" onClick={handleDeleteAgent} className="pop-btn inline-flex items-center gap-1 bg-danger-bg px-3 py-1.5 text-xs text-danger">
                      <Trash2 className="h-3.5 w-3.5" /> Hapus Brand
                    </button>
                  )}
                  <button type="submit" disabled={busy} className="pop-btn bg-lemon px-4 py-1.5 text-xs">
                    Simpan Personality
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                <label className="text-[11px] font-black uppercase">
                  Nama Brand Agent
                  <input required value={pName} onChange={(e) => setPName(e.target.value)} className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
                </label>
                <label className="text-[11px] font-black uppercase">
                  Label Brand
                  <input value={pLabel} onChange={(e) => setPLabel(e.target.value)} placeholder="Mis. Brand B · Undangan" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
                </label>
                <div className="text-[11px] font-black uppercase">
                  <span className="mb-1 block">Override Model (Opsional)</span>
                  <PopSelect value={pModel} onChange={setPModel} size="sm" ariaLabel="Override model" options={modelOverrideOptions} />
                </div>
                <div className="grid grid-cols-2 gap-2">
                  <label className="text-[11px] font-black uppercase">
                    Temp
                    <input type="number" step="0.1" min="0.1" max="1.2" value={pTemp} onChange={(e) => setPTemp(e.target.value)} className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                  </label>
                  <label className="text-[11px] font-black uppercase">
                    Max Tok
                    <input type="number" min="256" max="4096" value={pMaxTok} onChange={(e) => setPMaxTok(e.target.value)} className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-2 text-xs font-bold" />
                  </label>
                </div>
              </div>

              <label className="block text-[11px] font-black uppercase">
                Deskripsi Singkat
                <input value={pDesc} onChange={(e) => setPDesc(e.target.value)} placeholder="Penjelasan singkat bisnis / brand ini…" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>

              <label className="block text-[11px] font-black uppercase">
                Instruksi Personality & Aturan Keamanan Inti
                <textarea rows={9} value={pText} onChange={(e) => setPText(e.target.value)} className="pop-focus mt-1 w-full rounded-[10px] border-2 border-ink bg-paper p-3 text-xs font-semibold leading-relaxed" />
              </label>
            </form>
          )}

          {/* TAB 2: Skills */}
          {activeTab === 'skills' && (
            <div className="space-y-4">
              <div className="pop-card flex flex-wrap items-center gap-2 p-3.5">
                <div className="relative min-w-[200px] flex-1">
                  <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" />
                  <input value={skillSearch} onChange={(e) => setSkillSearch(e.target.value)} placeholder="Cari nama skill, kategori, atau kata kunci pemicu…" className="pop-focus h-9 w-full rounded-[10px] border-2 border-ink bg-paper pl-9 pr-3 text-xs font-bold" />
                </div>
                <button type="button" onClick={openCreateSkill} className="pop-btn inline-flex h-9 items-center gap-1.5 bg-lemon px-3.5 text-xs">
                  <Plus className="h-4 w-4" /> Tambah Skill
                </button>
              </div>

              {filteredSkills.length === 0 ? (
                <div className="pop-card p-8 text-center text-sm font-bold text-ink/60">Belum ada skill pada brand ini. Klik <strong>+ Tambah Skill</strong> untuk mulai melatih.</div>
              ) : (
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {filteredSkills.map((sk) => (
                    <div key={sk.id} className={cn('pop-card flex flex-col p-4', !sk.is_active && 'opacity-70')}>
                      <div className="flex items-start justify-between gap-2">
                        <div>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <h3 className="text-sm font-black">{sk.name}</h3>
                            <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[9px] font-black', sk.activation_mode === 'always' ? 'bg-mint' : 'bg-lilac-soft')}>
                              {sk.activation_mode === 'always' ? 'SELALU AKTIF' : 'SESUAI PEMICU'}
                            </span>
                            <span className="rounded-full border border-ink/30 bg-paper-muted px-2 py-0.5 text-[9px] font-black uppercase">{sk.category} · P{sk.priority}</span>
                          </div>
                          {sk.trigger_keywords?.length > 0 && (
                            <div className="mt-1.5 flex flex-wrap gap-1">
                              {sk.trigger_keywords.map((kw) => (
                                <span key={kw} className="rounded border border-ink/30 bg-lemon-soft px-1.5 py-0.5 text-[10px] font-bold">{kw}</span>
                              ))}
                            </div>
                          )}
                        </div>
                        <span className={cn('shrink-0 rounded-full border border-ink px-2 py-0.5 text-[10px] font-black', sk.is_active ? 'bg-success-bg text-success' : 'bg-danger-bg text-danger')}>
                          {sk.is_active ? 'Aktif' : 'Off'}
                        </span>
                      </div>
                      <p className="mt-2.5 line-clamp-3 flex-1 whitespace-pre-wrap text-xs font-semibold text-ink/80">{sk.instructions}</p>
                      <div className="mt-3 flex items-center gap-1.5 border-t border-dashed border-ink/20 pt-2.5 text-[10px] font-black">
                        <span className="text-ink/60">{Array.isArray(sk.sample_qa) ? sk.sample_qa.length : 0} contoh Q&A</span>
                        <button type="button" onClick={() => openEditSkill(sk)} className="pop-btn ml-auto inline-flex items-center gap-1 bg-lemon-soft px-2.5 py-1 text-[10px]">
                          <Edit3 className="h-3 w-3" /> Edit
                        </button>
                        <button type="button" onClick={() => handleToggleSkill(sk)} className="pop-btn inline-flex items-center gap-1 bg-paper px-2.5 py-1 text-[10px]">
                          <Power className="h-3 w-3" /> {sk.is_active ? 'Off' : 'On'}
                        </button>
                        <button type="button" onClick={() => handleDeleteSkill(sk)} className="pop-btn bg-danger-bg p-1 text-danger" aria-label={`Hapus skill ${sk.name}`}>
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {/* TAB 3: Knowledge Base */}
          {activeTab === 'knowledge' && (
            <div className="space-y-4">
              <div className="pop-card flex flex-wrap items-center gap-2 p-3.5">
                <div className="relative min-w-[200px] flex-1">
                  <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" />
                  <input value={kbSearch} onChange={(e) => setKbSearch(e.target.value)} placeholder="Cari judul, tag, atau isi bank data…" className="pop-focus h-9 w-full rounded-[10px] border-2 border-ink bg-paper pl-9 pr-3 text-xs font-bold" />
                </div>
                <div className="w-40">
                  <PopSelect
                    value={kbCatFilter}
                    onChange={setKbCatFilter}
                    size="sm"
                    ariaLabel="Filter kategori KB"
                    options={[{ value: 'all', label: 'Semua Kategori' }, ...kbCategories.map((c) => ({ value: c, label: c }))]}
                  />
                </div>
                <input ref={uploadDocRef} type="file" accept=".txt,.md,.csv,.json,.docx,.pdf" onChange={handleUploadKnowledgeDoc} className="hidden" />
                <button type="button" disabled={busy} onClick={() => uploadDocRef.current?.click()} className="pop-btn inline-flex h-9 items-center gap-1.5 bg-lilac px-3 text-xs">
                  <FileUp className="h-4 w-4" /> Upload Dokumen
                </button>
                <button type="button" onClick={() => { setEditingKB(null); setKbTitle(''); setKbCat('faq'); setKbTags(''); setKbContent(''); setKbModalOpen(true); }} className="pop-btn inline-flex h-9 items-center gap-1.5 bg-lemon px-3.5 text-xs">
                  <Plus className="h-4 w-4" /> Tambah Data
                </button>
              </div>
              <p className="text-[11px] font-bold text-ink/60">
                Format dokumen didukung: <code>.txt</code>, <code>.md</code>, <code>.csv</code>, <code>.json</code>, <code>.docx</code>, dan <code>.pdf</code> (maks 10 MB — otomatis dipotong per ~1.200 karakter agar Smart Retrieval hemat token).
              </p>

              {filteredKB.length === 0 ? (
                <div className="pop-card p-8 text-center text-sm font-bold text-ink/60">Belum ada data di Bank Pengetahuan brand ini.</div>
              ) : (
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {filteredKB.map((it) => (
                    <div key={it.id} className="pop-card flex flex-col p-4">
                      <div className="flex items-start justify-between gap-2">
                        <div className="min-w-0">
                          <h3 className="truncate text-sm font-black">{it.title}</h3>
                          <div className="mt-1 flex flex-wrap gap-1 text-[9px] font-black uppercase">
                            <span className="rounded border border-ink/30 bg-mint-soft px-1.5 py-0.5">{it.category}</span>
                            <span className="rounded border border-ink/30 bg-paper-muted px-1.5 py-0.5">{it.source_type}{it.source_filename ? ` · ${it.source_filename}` : ''}</span>
                          </div>
                        </div>
                        <Database className="h-4 w-4 shrink-0 text-ink/40" />
                      </div>
                      <p className="mt-2 line-clamp-4 flex-1 whitespace-pre-wrap text-xs font-semibold text-ink/80">{it.content}</p>
                      {it.tags?.length > 0 && (
                        <div className="mt-2 flex flex-wrap gap-1">
                          {it.tags.map((tg) => (
                            <span key={tg} className="rounded bg-lilac-soft px-1.5 py-0.5 text-[10px] font-bold">#{tg}</span>
                          ))}
                        </div>
                      )}
                      <div className="mt-3 flex items-center justify-end gap-1.5 border-t border-dashed border-ink/20 pt-2">
                        <button type="button" onClick={() => { setEditingKB(it); setKbTitle(it.title); setKbCat(it.category); setKbTags((it.tags || []).join(', ')); setKbContent(it.content); setKbModalOpen(true); }} className="pop-btn inline-flex items-center gap-1 bg-lemon-soft px-2.5 py-1 text-[10px]">
                          <Edit3 className="h-3 w-3" /> Edit
                        </button>
                        <button type="button" onClick={() => handleDeleteKB(it)} className="pop-btn bg-danger-bg p-1 text-danger" aria-label={`Hapus data ${it.title}`}>
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {/* TAB 4: Memory */}
          {activeTab === 'memory' && (
            <div className="space-y-4">
              <div className="pop-card flex flex-wrap items-center gap-2 p-3.5">
                <div className="relative min-w-[200px] flex-1">
                  <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/50" />
                  <input value={memSearch} onChange={(e) => setMemSearch(e.target.value)} placeholder="Cari nama pelanggan, nomor WA, key, atau nilai memori…" className="pop-focus h-9 w-full rounded-[10px] border-2 border-ink bg-paper pl-9 pr-3 text-xs font-bold" />
                </div>
                <button type="button" onClick={() => setMemModalOpen(true)} className="pop-btn inline-flex h-9 items-center gap-1.5 bg-lemon px-3.5 text-xs">
                  <Plus className="h-4 w-4" /> Tambah Memori
                </button>
              </div>
              <p className="text-[11px] font-bold text-ink/60">
                Memori terisolasi total untuk brand <strong>{selectedAgent.name}</strong>. AI hanya boleh mencatat preferensi ringan (mis. <code>nama_panggilan</code>, <code>minat_layanan</code>) — dilarang menyimpan data pembayaran, saldo, atau harga.
              </p>

              {filteredMemories.length === 0 ? (
                <div className="pop-card p-8 text-center text-sm font-bold text-ink/60">Belum ada memori pelanggan tersimpan untuk brand ini.</div>
              ) : (
                <div className="space-y-2">
                  {filteredMemories.map((m) => (
                    <div key={m.id} className="pop-card flex flex-wrap items-center justify-between gap-2 p-3.5 text-xs">
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="font-black text-ink">{m.customer_name || m.customer_wa_jid}</span>
                          <span className="text-[10px] font-bold text-ink/55">{m.customer_wa_jid}</span>
                          <span className={cn('rounded-full border border-ink px-2 py-0.5 text-[9px] font-black uppercase', m.source === 'auto' ? 'bg-lilac-soft' : 'bg-mint-soft')}>
                            {m.source}
                          </span>
                        </div>
                        <div className="mt-1 font-bold">
                          <code className="rounded bg-lemon-soft px-1.5 py-0.5 text-[11px]">{m.memory_key}</code>
                          <span className="ml-2 text-ink/85">{m.memory_value}</span>
                        </div>
                      </div>
                      <div className="flex items-center gap-2">
                        <span className="text-[10px] font-bold text-ink/50">{formatDateTimeID(m.updated_at, timezone)}</span>
                        <button type="button" onClick={() => handleDeleteMemory(m)} className="pop-btn bg-danger-bg p-1.5 text-danger" aria-label={`Hapus memori ${m.memory_key}`}>
                          <Trash2 className="h-3.5 w-3.5" />
                        </button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </div>
          )}

          {/* TAB 5: Hasil Pelatihan & Simulator Multi-Turn */}
          {activeTab === 'simulator' && (
            <div className="grid grid-cols-1 gap-4 lg:grid-cols-12">
              {/* Multi-Turn Simulator */}
              <div className="pop-card flex flex-col p-4 lg:col-span-7">
                <div className="flex flex-wrap items-center justify-between gap-2 border-b-2 border-ink/15 pb-2.5">
                  <div>
                    <h3 className="flex items-center gap-1.5 text-sm font-black"><Wand2 className="h-4 w-4" /> Simulator Multi-Turn — {selectedAgent.name}</h3>
                    <p className="text-[10px] font-bold text-ink/60">Tidak mengirim WhatsApp nyata. Menampilkan Skill, KB, dan Memori yang terpanggil.</p>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Link to="/ai-lab" className="pop-btn inline-flex items-center gap-1 bg-lemon px-2.5 py-1 text-[10px]">
                      <Workflow className="h-3 w-3" /> Buka AI Lab (Flow Chart)
                    </Link>
                    <button type="button" onClick={() => { simFiles.forEach((f) => f.previewUrl && URL.revokeObjectURL(f.previewUrl)); setSimFiles([]); setSimTurns([]); }} className="pop-btn inline-flex items-center gap-1 bg-paper px-2.5 py-1 text-[10px]">
                      <RotateCcw className="h-3 w-3" /> Reset Chat
                    </button>
                  </div>
                </div>

                <div className="mt-2.5 grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <label className="text-[10px] font-black uppercase">
                    Nama Pelanggan Uji
                    <input value={simName} onChange={(e) => setSimName(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold" />
                  </label>
                  <label className="text-[10px] font-black uppercase">
                    JID Pelanggan (untuk tes Memori)
                    <input value={simJID} onChange={(e) => setSimJID(e.target.value)} className="pop-focus mt-0.5 h-8 w-full rounded-[8px] border-2 border-ink bg-paper px-2.5 text-xs font-bold" />
                  </label>
                </div>
                <label className="mt-1.5 inline-flex cursor-pointer items-center gap-1.5 text-[10px] font-bold text-ink/75">
                  <input type="checkbox" checked={simSaveMem} onChange={(e) => setSimSaveMem(e.target.checked)} className="h-3.5 w-3.5 accent-mint" />
                  Simpan otomatis preferensi ringan ke tab Memory selama simulasi
                </label>

                <div className="my-3 h-72 space-y-2.5 overflow-y-auto rounded-[12px] border-2 border-ink bg-paper-muted p-3">
                  {simTurns.length === 0 ? (
                    <div className="flex h-full items-center justify-center text-center text-xs font-bold text-ink/50">
                      Kirim pesan simulasi di bawah untuk menguji {selectedAgent.name}.
                    </div>
                  ) : (
                    simTurns.map((t) => (
                      <div key={t.id} className={cn('flex flex-col', t.role === 'user' ? 'items-end' : 'items-start')}>
                        <div className={cn('max-w-[88%] rounded-[12px] border-2 border-ink px-3 py-2 text-xs font-semibold shadow-pop-sm', t.role === 'user' ? 'bg-lemon' : 'bg-mint-soft')}>
                          {t.attachments && t.attachments.length > 0 && (
                            <div className="mb-1.5 flex flex-wrap gap-1.5">
                              {t.attachments.map((att, ai) => (
                                <div key={ai} className="flex items-center gap-1 rounded border border-ink bg-paper px-1.5 py-0.5 text-[9px] font-bold">
                                  {att.thumbnail_data_url ? (
                                    <img src={att.thumbnail_data_url} alt={att.filename} className="h-6 w-6 rounded border border-ink object-cover" />
                                  ) : (
                                    <FileText className="h-3 w-3" />
                                  )}
                                  <span className="max-w-[120px] truncate">{att.filename}</span>
                                </div>
                              ))}
                            </div>
                          )}
                          <div className="whitespace-pre-wrap">{t.content}</div>
                        </div>
                        {t.role === 'assistant' && t.meta && (
                          <div className="mt-1 max-w-[92%] space-y-1 rounded-[8px] border border-ink/25 bg-paper px-2 py-1.5 text-[10px] font-bold">
                            <div className="flex flex-wrap items-center gap-1.5 text-ink/65">
                              {t.meta.detected_zone && (
                                <span className="rounded border border-ink bg-mint px-1.5 py-0.5 text-[9px] font-black text-ink">
                                  Zona: {t.meta.detected_zone}
                                </span>
                              )}
                              {t.meta.image_gate_report && t.meta.image_gate_report.action !== 'none' && (
                                <span className={cn('rounded border border-ink px-1.5 py-0.5 text-[9px] font-black text-ink', t.meta.image_gate_report.tokens_saved ? 'bg-lemon' : 'bg-lilac-soft')}>
                                  <Eye className="mr-0.5 inline h-2.5 w-2.5" /> {t.meta.image_gate_report.summary}
                                </span>
                              )}
                              <span>{t.meta.intent}</span>
                              <span>· {t.meta.model_id}</span>
                              <span>· {t.meta.latency_ms} ms</span>
                              <span>· {t.meta.tokens} tok (Rp{t.meta.cost_idr})</span>
                            </div>
                            <div className="flex flex-wrap gap-1">
                              {(t.meta.matched_skills || []).map((sk) => (
                                <span key={sk.id} className="rounded bg-mint px-1.5 py-0.5 text-[9px] font-black">Skill: {sk.name}</span>
                              ))}
                              {(t.meta.matched_knowledge || []).map((kb) => (
                                <span key={kb.id} className="rounded bg-lilac-soft px-1.5 py-0.5 text-[9px] font-black">KB: {kb.title}</span>
                              ))}
                              {(t.meta.matched_memories || []).map((mm) => (
                                <span key={mm.id} className="rounded bg-lemon-soft px-1.5 py-0.5 text-[9px] font-black">Mem: {mm.key}</span>
                              ))}
                            </div>
                            <button
                              type="button"
                              onClick={() => {
                                setEditingEx(null);
                                setExUser(t.userPrompt || '');
                                setExReply(t.content);
                                setExNotes('Koreksi dari Simulator');
                                setExSkillId(t.meta?.matched_skills?.[0]?.id || '');
                                setExModalOpen(true);
                              }}
                              className="inline-flex items-center gap-1 rounded border border-ink bg-lemon px-2 py-0.5 text-[9px] font-black hover:bg-lemon-soft"
                            >
                              <CheckCircle2 className="h-2.5 w-2.5" /> Koreksi → Simpan ke Hasil Pelatihan
                            </button>
                          </div>
                        )}
                      </div>
                    ))
                  )}
                </div>

                <SimChatComposer
                  value={simInput}
                  onChange={setSimInput}
                  files={simFiles}
                  onFilesChange={setSimFiles}
                  onSubmit={() => void handleSimulateSend()}
                  sending={simSending}
                  placeholder={`Uji pesan ke ${selectedAgent.name} (Enter = baris baru untuk tulis list, Ctrl+Enter = kirim)…`}
                />
              </div>

              {/* Permanent Training Examples List */}
              <div className="pop-card flex flex-col p-4 lg:col-span-5">
                <div className="mb-3 flex items-center justify-between gap-2">
                  <h3 className="text-sm font-black">Hasil Pelatihan ({examples.length})</h3>
                  <button type="button" onClick={() => { setEditingEx(null); setExUser(''); setExReply(''); setExNotes(''); setExSkillId(''); setExModalOpen(true); }} className="pop-btn inline-flex items-center gap-1 bg-lemon px-2.5 py-1 text-[10px]">
                    <Plus className="h-3 w-3" /> Tambah Q&A
                  </button>
                </div>
                <div className="max-h-[420px] space-y-2 overflow-y-auto">
                  {examples.length === 0 ? (
                    <div className="rounded-[10px] border-2 border-dashed border-ink/25 p-5 text-center text-xs font-bold text-ink/55">
                      Belum ada contoh hasil pelatihan. Klik <strong>Koreksi → Simpan ke Hasil Pelatihan</strong> di simulator atau tambah manual.
                    </div>
                  ) : (
                    examples.map((ex) => (
                      <div key={ex.id} className="rounded-[10px] border-2 border-ink bg-paper-muted p-3 text-xs">
                        <div className="flex items-center justify-between gap-2">
                          <div className="text-[10px] font-black uppercase text-ink/55">Pelanggan:</div>
                          {ex.source === 'inbox_correction' ? (
                            <span className="rounded-full border border-ink bg-lilac-soft px-2 py-0.5 text-[9px] font-black text-ink">
                              Koreksi Chat
                            </span>
                          ) : ex.source === 'tahap1_tahap2' ? (
                            <span className="rounded-full border border-ink bg-mint-soft px-2 py-0.5 text-[9px] font-black text-ink">
                              Panduan Tahap 1–2
                            </span>
                          ) : null}
                        </div>
                        <div className="font-bold">{ex.user_message}</div>
                        <div className="mt-1.5 text-[10px] font-black uppercase text-success">Jawaban Ideal:</div>
                        <div className="whitespace-pre-wrap font-semibold text-ink/85">{ex.ideal_reply}</div>
                        {ex.notes && (
                          <div className="mt-1 text-[10px] font-semibold italic text-ink/55">{ex.notes}</div>
                        )}
                        <div className="mt-2 flex items-center justify-end gap-1.5">
                          <button type="button" onClick={() => { setEditingEx(ex); setExUser(ex.user_message); setExReply(ex.ideal_reply); setExNotes(ex.notes || ''); setExSkillId(ex.skill_id || ''); setExModalOpen(true); }} className="pop-btn bg-lemon-soft p-1">
                            <Edit3 className="h-3 w-3" />
                          </button>
                          <button type="button" onClick={() => handleDeleteExample(ex)} className="pop-btn bg-danger-bg p-1 text-danger">
                            <Trash2 className="h-3 w-3" />
                          </button>
                        </div>
                      </div>
                    ))
                  )}
                </div>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Modal: New Brand Agent */}
      {newAgentOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleCreateAgent} className="pop-card w-full max-w-md space-y-3 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">Tambah Brand AI Agent Baru</h3>
              <button type="button" onClick={() => setNewAgentOpen(false)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <label className="block text-xs font-black">
              Nama Brand Agent
              <input required value={naName} onChange={(e) => setNaName(e.target.value)} placeholder="Mis. Undangan Digital" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Label Brand (Opsional)
              <input value={naLabel} onChange={(e) => setNaLabel(e.target.value)} placeholder="Mis. Brand B · Undangan Digital" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Deskripsi
              <textarea rows={2} value={naDesc} onChange={(e) => setNaDesc(e.target.value)} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink bg-paper p-2.5 text-xs font-bold" />
            </label>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setNewAgentOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" disabled={busy} className="pop-btn bg-lemon px-4 py-1.5 text-xs">Buat Brand Agent</button>
            </div>
          </form>
        </div>
      )}

      {/* Modal: Create/Edit Skill */}
      {skillModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleSaveSkill} className="pop-card max-h-[90vh] w-full max-w-xl space-y-3 overflow-y-auto p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">{editingSkill ? 'Edit Skill' : 'Tambah Skill Baru'}</h3>
              <button type="button" onClick={() => setSkillModalOpen(false)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <label className="text-xs font-black">
                Nama Skill
                <input required value={skName} onChange={(e) => setSkName(e.target.value)} placeholder="Mis. Negosiasi Harga" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
              <label className="text-xs font-black">
                Kategori
                <input value={skCat} onChange={(e) => setSkCat(e.target.value)} placeholder="Mis. sapaan / harga / order" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
              <div className="text-xs font-black">
                <span className="mb-1 block">Mode Aktivasi</span>
                <PopSelect
                  value={skMode}
                  onChange={(v) => setSkMode(v as 'always' | 'triggered')}
                  size="sm"
                  ariaLabel="Mode aktivasi skill"
                  options={[
                    { value: 'triggered', label: 'Otomatis Sesuai Pemicu' },
                    { value: 'always', label: 'Selalu Aktif (Core)' },
                  ]}
                />
              </div>
              <label className="text-xs font-black">
                Prioritas (1–100)
                <input type="number" min={1} max={100} value={skPrio} onChange={(e) => setSkPrio(e.target.value)} className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
            </div>
            <label className="block text-xs font-black">
              Kata Kunci Pemicu (pisahkan dengan koma)
              <input value={skKeywords} onChange={(e) => setSkKeywords(e.target.value)} placeholder="Mis. harga, biaya, pricelist, nego, diskon" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Instruksi Lengkap Skill
              <textarea required rows={4} value={skInstr} onChange={(e) => setSkInstr(e.target.value)} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold" />
            </label>
            <div className="space-y-2 rounded-[10px] border-2 border-ink/20 bg-paper-muted p-3">
              <div className="flex items-center justify-between">
                <span className="text-xs font-black">Contoh Q&A Khusus Skill ({skQA.length})</span>
                <button type="button" onClick={() => setSkQA((prev) => [...prev, { user: '', assistant: '' }])} className="pop-btn bg-mint px-2 py-0.5 text-[10px]">+ Contoh</button>
              </div>
              {skQA.map((q, idx) => (
                <div key={idx} className="grid grid-cols-1 gap-1.5 rounded-[8px] border border-ink/25 bg-paper p-2">
                  <input value={q.user} onChange={(e) => setSkQA((prev) => prev.map((it, i) => (i === idx ? { ...it, user: e.target.value } : it)))} placeholder="Pesan pelanggan…" className="h-8 rounded border border-ink px-2 text-xs font-bold" />
                  <div className="flex gap-1.5">
                    <input value={q.assistant} onChange={(e) => setSkQA((prev) => prev.map((it, i) => (i === idx ? { ...it, assistant: e.target.value } : it)))} placeholder="Jawaban admin ideal…" className="h-8 flex-1 rounded border border-ink px-2 text-xs font-bold" />
                    <button type="button" onClick={() => setSkQA((prev) => prev.filter((_, i) => i !== idx))} className="pop-btn bg-danger-bg px-2 text-danger"><Trash2 className="h-3.5 w-3.5" /></button>
                  </div>
                </div>
              ))}
            </div>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setSkillModalOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" disabled={busy} className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Skill</button>
            </div>
          </form>
        </div>
      )}

      {/* Modal: Create/Edit Knowledge */}
      {kbModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleSaveKB} className="pop-card w-full max-w-lg space-y-3 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">{editingKB ? 'Edit Data Pengetahuan' : 'Tambah Data Pengetahuan'}</h3>
              <button type="button" onClick={() => setKbModalOpen(false)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <label className="block text-xs font-black">
              Judul Data
              <input required value={kbTitle} onChange={(e) => setKbTitle(e.target.value)} placeholder="Mis. Pricelist Makalah 2026" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <div className="grid grid-cols-2 gap-2.5">
              <label className="text-xs font-black">
                Kategori
                <input value={kbCat} onChange={(e) => setKbCat(e.target.value)} placeholder="faq / pricelist / sop" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
              <label className="text-xs font-black">
                Tag (pisah koma)
                <input value={kbTags} onChange={(e) => setKbTags(e.target.value)} placeholder="makalah, harga, revisi" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
            </div>
            <label className="block text-xs font-black">
              Isi Informasi
              <textarea required rows={6} value={kbContent} onChange={(e) => setKbContent(e.target.value)} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold" />
            </label>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setKbModalOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" disabled={busy} className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Data</button>
            </div>
          </form>
        </div>
      )}

      {/* Modal: Add Memory */}
      {memModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleSaveMemory} className="pop-card w-full max-w-md space-y-3 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">Tambah Memori Pelanggan</h3>
              <button type="button" onClick={() => setMemModalOpen(false)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <label className="block text-xs font-black">
              JID / Nomor WhatsApp
              <input required value={memJID} onChange={(e) => setMemJID(e.target.value)} placeholder="6289529537100@s.whatsapp.net" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Nama Pelanggan
              <input value={memCustName} onChange={(e) => setMemCustName(e.target.value)} placeholder="Aldi Hidayat" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Key Memori (tanpa data pembayaran/saldo)
              <input required value={memKey} onChange={(e) => setMemKey(e.target.value)} placeholder="minat_layanan / nama_panggilan" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Nilai Memori
              <input required value={memVal} onChange={(e) => setMemVal(e.target.value)} placeholder="Suka penjelasan ringkas, minat Makalah" className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
            </label>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setMemModalOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" disabled={busy} className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Memori</button>
            </div>
          </form>
        </div>
      )}

      {/* Modal: Save Training Example */}
      {exModalOpen && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-ink/55 p-4" role="dialog" aria-modal="true">
          <form onSubmit={handleSaveExample} className="pop-card w-full max-w-lg space-y-3 p-5">
            <div className="flex items-center justify-between">
              <h3 className="text-lg font-black">{editingEx ? 'Edit Hasil Pelatihan' : 'Simpan ke Hasil Pelatihan Permanen'}</h3>
              <button type="button" onClick={() => setExModalOpen(false)} className="pop-btn flex h-8 w-8 items-center justify-center bg-paper"><X className="h-4 w-4" /></button>
            </div>
            <label className="block text-xs font-black">
              Pertanyaan / Pesan Pelanggan
              <textarea required rows={2} value={exUser} onChange={(e) => setExUser(e.target.value)} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink bg-paper p-2.5 text-xs font-bold" />
            </label>
            <label className="block text-xs font-black">
              Jawaban Ideal Admin
              <textarea required rows={4} value={exReply} onChange={(e) => setExReply(e.target.value)} className="pop-focus mt-1 w-full rounded-[8px] border-2 border-ink bg-paper p-2.5 text-xs font-semibold" />
            </label>
            <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
              <div className="text-xs font-black">
                <span className="mb-1 block">Tautkan ke Skill (Opsional)</span>
                <PopSelect value={exSkillId} onChange={setExSkillId} size="sm" ariaLabel="Tautkan ke skill" options={[{ value: '', label: '— Umum —' }, ...skills.map((s) => ({ value: s.id, label: s.name }))]} />
              </div>
              <label className="text-xs font-black">
                Catatan (Opsional)
                <input value={exNotes} onChange={(e) => setExNotes(e.target.value)} className="pop-focus mt-1 h-9 w-full rounded-[8px] border-2 border-ink bg-paper px-3 text-xs font-bold" />
              </label>
            </div>
            <div className="flex justify-end gap-2">
              <button type="button" onClick={() => setExModalOpen(false)} className="pop-btn bg-paper px-4 py-1.5 text-xs">Batal</button>
              <button type="submit" disabled={busy} className="pop-btn bg-lemon px-4 py-1.5 text-xs">Simpan Contoh</button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
