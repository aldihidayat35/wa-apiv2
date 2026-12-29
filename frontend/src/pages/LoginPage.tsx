import React, { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Eye, EyeOff, Lock, Mail, Sparkles } from 'lucide-react';
import { useAuth } from '../context/AuthContext';
import { BrandMark } from '../components/mint/BrandMark';
import { apiFetch, ApiError } from '../lib/api';

const DEMO_ACCOUNTS = [
  { label: 'Owner · Vera', email: 'vera@ping.local', role: 'Owner' },
  { label: 'Worker · Rani', email: 'rani@ping.local', role: 'Makalah/PPT' },
  { label: 'Worker · Sari', email: 'sari@ping.local', role: 'Video' },
  { label: 'Afiliasi · A (Nadia)', email: 'afilia.a@ping.local', role: 'Affiliate' },
];

export function LoginPage() {
  const { branding, workspaceName, simulationMode, login } = useAuth();
  const navigate = useNavigate();

  const [mode, setMode] = useState<'login' | 'recover' | 'reset'>('login');
  const [email, setEmail] = useState('vera@ping.local');
  const [password, setPassword] = useState('');
  const [showPw, setShowPw] = useState(false);
  const [resetToken, setResetToken] = useState('');
  const [newPassword, setNewPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const [info, setInfo] = useState('');

  const handleSubmitLogin = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setBusy(true);
    try {
      const u = await login(email, password);
      navigate(u.role === 'worker' ? '/worker' : u.role === 'affiliate' ? '/affiliate' : '/dashboard');
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Gagal masuk. Periksa koneksi server.');
    } finally {
      setBusy(false);
    }
  };

  const handleRecover = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setInfo('');
    setBusy(true);
    try {
      const res = await apiFetch<{ message: string; dev_reset_token?: string }>('/api/v1/auth/recover', {
        method: 'POST',
        body: JSON.stringify({ email }),
      });
      setInfo(res.message);
      if (res.dev_reset_token) {
        setResetToken(res.dev_reset_token);
        setMode('reset');
      }
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Gagal memproses permintaan pemulihan.');
    } finally {
      setBusy(false);
    }
  };

  const handleReset = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setInfo('');
    setBusy(true);
    try {
      const res = await apiFetch<{ message: string }>('/api/v1/auth/reset-password', {
        method: 'POST',
        body: JSON.stringify({ token: resetToken, new_password: newPassword }),
      });
      setInfo(res.message);
      setMode('login');
      setPassword('');
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Token tidak valid.');
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="relative flex min-h-screen items-center justify-center overflow-hidden bg-mint p-4">
      {/* Subtle decorative halftone corner */}
      <div className="pointer-events-none absolute -left-8 -top-8 h-56 w-56 rounded-full border-2 border-ink bg-lemon halftone-lemon opacity-80" aria-hidden="true" />
      <div className="pointer-events-none absolute -bottom-10 -right-10 h-64 w-64 rounded-full border-2 border-ink bg-lilac opacity-80" aria-hidden="true" />

      <div className="relative z-10 w-full max-w-md">
        <div className="mb-5 text-center">
          <BrandMark branding={branding} variant="login" />
          <p className="mt-2 inline-flex items-center gap-1.5 rounded-full border-2 border-ink bg-paper px-3.5 py-1 text-xs font-extrabold shadow-pop-sm">
            {workspaceName} · WhatsApp Business Workspace
          </p>
        </div>

        <div className="pop-card p-6 sm:p-7">
          {mode === 'login' && (
            <>
              <h1 className="text-2xl font-black text-ink">Masuk ke Dashboard</h1>
              <p className="mt-1 text-sm font-semibold text-ink/70">Akses sesuai peran: Owner, Worker, atau Afiliasi.</p>

              <form onSubmit={handleSubmitLogin} className="mt-5 space-y-4">
                <div>
                  <label htmlFor="login-email" className="mb-1 block text-xs font-black uppercase tracking-wide text-ink">
                    Email
                  </label>
                  <div className="relative">
                    <Mail className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/60" />
                    <input
                      id="login-email"
                      type="email"
                      required
                      autoComplete="email"
                      value={email}
                      onChange={(e) => setEmail(e.target.value)}
                      placeholder="nama@domain.com"
                      className="pop-focus h-11 w-full rounded-[12px] border-2 border-ink bg-paper pl-10 pr-3 text-sm font-bold text-ink"
                    />
                  </div>
                </div>

                <div>
                  <label htmlFor="login-password" className="mb-1 block text-xs font-black uppercase tracking-wide text-ink">
                    Kata Sandi
                  </label>
                  <div className="relative">
                    <Lock className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-ink/60" />
                    <input
                      id="login-password"
                      type={showPw ? 'text' : 'password'}
                      required
                      autoComplete="current-password"
                      value={password}
                      onChange={(e) => setPassword(e.target.value)}
                      placeholder="Masukkan kata sandi"
                      className="pop-focus h-11 w-full rounded-[12px] border-2 border-ink bg-paper pl-10 pr-11 text-sm font-bold text-ink"
                    />
                    <button
                      type="button"
                      onClick={() => setShowPw((s) => !s)}
                      aria-label={showPw ? 'Sembunyikan sandi' : 'Lihat sandi'}
                      className="pop-focus absolute right-2 top-1/2 flex h-8 w-8 -translate-y-1/2 items-center justify-center rounded-lg text-ink/70 hover:bg-paper-muted hover:text-ink"
                    >
                      {showPw ? <EyeOff className="h-4 w-4" /> : <Eye className="h-4 w-4" />}
                    </button>
                  </div>
                </div>

                {error && (
                  <div role="alert" className="rounded-[10px] border-2 border-ink bg-danger-bg px-3 py-2 text-xs font-extrabold text-danger">
                    {error}
                  </div>
                )}
                {info && (
                  <div className="rounded-[10px] border-2 border-ink bg-success-bg px-3 py-2 text-xs font-extrabold text-success">
                    {info}
                  </div>
                )}

                <button
                  type="submit"
                  disabled={busy}
                  className="pop-btn pop-focus flex h-11 w-full items-center justify-center bg-lemon text-sm font-black text-ink disabled:opacity-60"
                >
                  {busy ? 'Memeriksa akun…' : 'Masuk Sekarang'}
                </button>

                <div className="text-center">
                  <button
                    type="button"
                    onClick={() => {
                      setError('');
                      setInfo('');
                      setMode('recover');
                    }}
                    className="pop-focus text-xs font-extrabold text-ink underline decoration-2 underline-offset-2"
                  >
                    Lupa kata sandi?
                  </button>
                </div>
              </form>

              {simulationMode && (
                <div className="mt-5 rounded-[12px] border-2 border-dashed border-ink/60 bg-paper-muted p-3">
                  <div className="mb-2 flex items-center gap-1.5 text-[11px] font-black uppercase tracking-wide text-ink">
                    <Sparkles className="h-3.5 w-3.5" />
                    Akun Simulasi Lokal (Password: DemoPassword123!)
                  </div>
                  <div className="grid grid-cols-2 gap-1.5">
                    {DEMO_ACCOUNTS.map((acc) => (
                      <button
                        key={acc.email}
                        type="button"
                        onClick={() => {
                          setEmail(acc.email);
                          setPassword('DemoPassword123!');
                        }}
                        className="pop-focus rounded-[8px] border-2 border-ink bg-paper px-2 py-1.5 text-left text-[11px] font-extrabold hover:bg-mint-soft"
                      >
                        <span className="block truncate">{acc.label}</span>
                        <span className="block text-[10px] font-bold text-ink/60">{acc.role}</span>
                      </button>
                    ))}
                  </div>
                </div>
              )}
            </>
          )}

          {mode === 'recover' && (
            <>
              <h1 className="text-xl font-black text-ink">Pemulihan Kata Sandi</h1>
              <p className="mt-1 text-sm font-semibold text-ink/70">Masukkan email terdaftar untuk membuat token pemulihan.</p>
              <form onSubmit={handleRecover} className="mt-4 space-y-4">
                <input
                  type="email"
                  required
                  value={email}
                  onChange={(e) => setEmail(e.target.value)}
                  className="pop-focus h-11 w-full rounded-[12px] border-2 border-ink bg-paper px-3 text-sm font-bold"
                />
                {error && <div className="rounded-[10px] border-2 border-ink bg-danger-bg px-3 py-2 text-xs font-extrabold text-danger">{error}</div>}
                {info && <div className="rounded-[10px] border-2 border-ink bg-success-bg px-3 py-2 text-xs font-extrabold text-success">{info}</div>}
                <button type="submit" disabled={busy} className="pop-btn h-11 w-full bg-lilac text-sm">
                  {busy ? 'Mengirim…' : 'Buat Token Pemulihan'}
                </button>
                <button type="button" onClick={() => setMode('login')} className="w-full text-center text-xs font-extrabold underline">
                  Kembali ke halaman masuk
                </button>
              </form>
            </>
          )}

          {mode === 'reset' && (
            <>
              <h1 className="text-xl font-black text-ink">Atur Kata Sandi Baru</h1>
              <p className="mt-1 text-xs font-bold text-ink/70">Token simulasi sudah terisi otomatis.</p>
              <form onSubmit={handleReset} className="mt-4 space-y-3">
                <input
                  type="text"
                  required
                  value={resetToken}
                  onChange={(e) => setResetToken(e.target.value)}
                  placeholder="Token pemulihan"
                  className="pop-focus h-10 w-full rounded-[10px] border-2 border-ink bg-paper-muted px-3 text-xs font-bold"
                />
                <input
                  type="password"
                  required
                  minLength={8}
                  value={newPassword}
                  onChange={(e) => setNewPassword(e.target.value)}
                  placeholder="Kata sandi baru (minimal 8 karakter)"
                  className="pop-focus h-11 w-full rounded-[12px] border-2 border-ink bg-paper px-3 text-sm font-bold"
                />
                {error && <div className="rounded-[10px] border-2 border-ink bg-danger-bg px-3 py-2 text-xs font-extrabold text-danger">{error}</div>}
                <button type="submit" disabled={busy} className="pop-btn h-11 w-full bg-lemon text-sm">
                  {busy ? 'Menyimpan…' : 'Simpan Kata Sandi Baru'}
                </button>
                <button type="button" onClick={() => setMode('login')} className="w-full text-center text-xs font-extrabold underline">
                  Batal
                </button>
              </form>
            </>
          )}
        </div>
      </div>
    </div>
  );
}
