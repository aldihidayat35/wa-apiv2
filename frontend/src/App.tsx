import React from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { AuthProvider, useAuth } from './context/AuthContext';
import { BrandProvider } from './context/BrandContext';
import { ToastProvider } from './context/ToastContext';
import { AppShell } from './components/mint/AppShell';
import { LoginPage } from './pages/LoginPage';
import { OwnerDashboard } from './pages/OwnerDashboard';
import { WorkerDashboard } from './pages/WorkerDashboard';
import { AffiliateDashboard } from './pages/AffiliateDashboard';
import { SettingsPage } from './pages/SettingsPage';
import { ActionsPage } from './pages/ActionsPage';
import { AffiliatesAdminPage } from './pages/AffiliatesAdminPage';
import { ReportsPage } from './pages/ReportsPage';
import { IntegrationsPage } from './pages/IntegrationsPage';
import { InboxPage } from './pages/InboxPage';
import { OrdersPage } from './pages/OrdersPage';
import { CatalogPage } from './pages/CatalogPage';
import { OrderDetailPage } from './pages/OrderDetailPage';
import { CustomersPage } from './pages/CustomersPage';
import { WorkersPage } from './pages/WorkersPage';
import { FinancePage } from './pages/FinancePage';
import { AutomationPage } from './pages/AutomationPage';
import { AIModelsPage } from './pages/AIModelsPage';
import { AIUsagePage } from './pages/AIUsagePage';
import { AITrackingPage } from './pages/AITrackingPage';
import { AITrainingPage } from './pages/AITrainingPage';
import { AILabPage } from './pages/AILabPage';
import { TemplatesPage } from './pages/TemplatesPage';
import { WorkerJobDetailPage } from './pages/WorkerJobDetailPage';
import { BrandsPage } from './pages/BrandsPage';
import { BroadcastPage } from './pages/BroadcastPage';
import { StoragePage } from './pages/StoragePage';

function Protected({
  roles,
  children,
}: {
  roles: Array<'owner' | 'worker' | 'affiliate'>;
  children: React.ReactNode;
}) {
  const { user, loading } = useAuth();
  if (loading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-mint">
        <div className="pop-card px-6 py-4 text-sm font-black">Memuat ruang kerja…</div>
      </div>
    );
  }
  if (!user) return <Navigate to="/login" replace />;
  if (!roles.includes(user.role)) {
    const fallback = user.role === 'worker' ? '/worker' : user.role === 'affiliate' ? '/affiliate' : '/dashboard';
    return <Navigate to={fallback} replace />;
  }
  return <AppShell>{children}</AppShell>;
}

function HomeRedirect() {
  const { user, loading } = useAuth();
  if (loading) return null;
  if (!user) return <Navigate to="/login" replace />;
  return <Navigate to={user.role === 'worker' ? '/worker' : user.role === 'affiliate' ? '/affiliate' : '/dashboard'} replace />;
}

export function App() {
  return (
    <ToastProvider>
      <AuthProvider>
        <BrandProvider>
          <BrowserRouter>
            <Routes>
              <Route path="/login" element={<LoginPage />} />
              <Route path="/" element={<HomeRedirect />} />

              {/* Owner Routes */}
              <Route path="/dashboard" element={<Protected roles={['owner']}><OwnerDashboard /></Protected>} />
              <Route path="/actions" element={<Protected roles={['owner']}><ActionsPage /></Protected>} />
              <Route path="/inbox" element={<Protected roles={['owner', 'worker']}><InboxPage /></Protected>} />
              <Route path="/broadcast" element={<Protected roles={['owner']}><BroadcastPage /></Protected>} />
              <Route path="/orders" element={<Protected roles={['owner']}><OrdersPage /></Protected>} />
              <Route path="/catalog" element={<Protected roles={['owner']}><CatalogPage /></Protected>} />
              <Route path="/orders/:id" element={<Protected roles={['owner']}><OrderDetailPage /></Protected>} />
              <Route path="/customers" element={<Protected roles={['owner']}><CustomersPage /></Protected>} />
              <Route path="/workers" element={<Protected roles={['owner']}><WorkersPage /></Protected>} />
              <Route path="/affiliates" element={<Protected roles={['owner']}><AffiliatesAdminPage /></Protected>} />
              <Route path="/finance" element={<Protected roles={['owner']}><FinancePage /></Protected>} />
              <Route path="/ai-training" element={<Protected roles={['owner']}><AITrainingPage /></Protected>} />
              <Route path="/ai-lab" element={<Protected roles={['owner']}><AILabPage /></Protected>} />
              <Route path="/automation" element={<Protected roles={['owner']}><AutomationPage /></Protected>} />
              <Route path="/ai-models" element={<Protected roles={['owner']}><AIModelsPage /></Protected>} />
              <Route path="/ai-usage" element={<Protected roles={['owner']}><AIUsagePage /></Protected>} />
              <Route path="/ai-tracking" element={<Protected roles={['owner']}><AITrackingPage /></Protected>} />
              <Route path="/templates" element={<Protected roles={['owner']}><TemplatesPage /></Protected>} />
              <Route path="/reports" element={<Protected roles={['owner']}><ReportsPage /></Protected>} />
              <Route path="/brands" element={<Protected roles={['owner']}><BrandsPage /></Protected>} />
              <Route path="/storage" element={<Protected roles={['owner']}><StoragePage /></Protected>} />
              <Route path="/integrations" element={<Protected roles={['owner']}><IntegrationsPage /></Protected>} />
              <Route path="/settings" element={<Protected roles={['owner']}><SettingsPage /></Protected>} />

              {/* Worker Routes */}
              <Route path="/worker" element={<Protected roles={['worker', 'owner']}><WorkerDashboard /></Protected>} />
              <Route path="/worker/my-jobs" element={<Protected roles={['worker', 'owner']}><WorkerDashboard /></Protected>} />
              <Route path="/worker/jobs/:id" element={<Protected roles={['worker', 'owner']}><WorkerJobDetailPage /></Protected>} />

              {/* Affiliate Routes */}
              <Route path="/affiliate" element={<Protected roles={['affiliate', 'owner']}><AffiliateDashboard /></Protected>} />
              <Route path="/affiliate/payout" element={<Protected roles={['affiliate', 'owner']}><AffiliateDashboard /></Protected>} />

              <Route path="*" element={<HomeRedirect />} />
            </Routes>
          </BrowserRouter>
        </BrandProvider>
      </AuthProvider>
    </ToastProvider>
  );
}

export default App;
