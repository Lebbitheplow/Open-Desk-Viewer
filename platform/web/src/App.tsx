import { lazy, Suspense } from 'react';
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { AuthProvider } from 'react-oidc-context';

import { oidcConfig } from './auth/config';
import { RequireAuth } from './auth/RequireAuth';
import { ErrorBoundary } from './components/ErrorBoundary';
import { Layout } from './components/Layout';
import { ApiError } from './lib/api';

import Dashboard from './pages/Dashboard';
import Devices from './pages/Devices';
import DeviceDetail from './pages/DeviceDetail';
import Customers from './pages/Customers';
import DeviceGroups from './pages/DeviceGroups';
import SupportGroups from './pages/SupportGroups';
import Users from './pages/Users';
import EnrollmentTokens from './pages/EnrollmentTokens';
import ClaimDevice from './pages/ClaimDevice';
import AuditLog from './pages/AuditLog';
import Settings from './pages/Settings';
import Sessions from './pages/Sessions';
import Account from './pages/Account';
import Alerts from './pages/Alerts';
import Reports from './pages/Reports';

// Loaded when it is needed: it carries the device protocol and its cryptography,
// which no other page uses.
const Connect = lazy(() => import('./pages/Connect'));

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      // Retrying a 401 or a 403 cannot succeed and only delays the error the
      // user needs to see.
      retry: (failureCount, error) => {
        if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false;
        return failureCount < 2;
      },
    },
  },
});

/** AppRoutes is exported separately so tests can mount it without OIDC. */
export function AppRoutes() {
  return (
    <Routes>
      <Route element={<Layout />}>
        <Route path="/" element={<Dashboard />} />
        <Route path="/devices" element={<Devices />} />
        <Route path="/devices/:id" element={<DeviceDetail />} />
        <Route path="/customers" element={<Customers />} />
        <Route path="/device-groups" element={<DeviceGroups />} />
        <Route path="/support-groups" element={<SupportGroups />} />
        <Route path="/users" element={<Users />} />
        <Route path="/enrollment-tokens" element={<EnrollmentTokens />} />
        <Route path="/claim" element={<ClaimDevice />} />
        <Route path="/claim/:code" element={<ClaimDevice />} />
        <Route path="/sessions" element={<Sessions />} />
        <Route path="/account" element={<Account />} />
        <Route path="/alerts" element={<Alerts />} />
        <Route path="/reports" element={<Reports />} />
        <Route path="/audit" element={<AuditLog />} />
        <Route path="/settings" element={<Settings />} />
      </Route>
      <Route
        path="/connect/:deviceId"
        element={
          <ErrorBoundary where="remote screen">
            <Suspense fallback={<p className="p-8 text-sm text-gray-500">Loading...</p>}>
              <Connect />
            </Suspense>
          </ErrorBoundary>
        }
      />
      {/* The identity provider returns here, and the user is loaded a moment
          before onSigninCallback moves the URL to where sign-in started. Left
          to the catch-all, that moment redirected to "/" after the move and
          every deep link landed on the dashboard. */}
      <Route path="/callback" element={<p className="p-8 text-sm text-gray-500">Signing in...</p>} />
      <Route path="*" element={<Navigate to="/" replace />} />
    </Routes>
  );
}

export default function App() {
  return (
    // The outer boundary is the backstop for everything above the layout: a
    // failure in the OIDC provider, in RequireAuth, or in the layout's own
    // chrome. Layout has its own boundary around the routed page, which is
    // where an error is far more likely and where keeping the navigation
    // usable actually matters.
    <ErrorBoundary where="application root">
      <AuthProvider {...oidcConfig}>
        <QueryClientProvider client={queryClient}>
          <BrowserRouter>
            <RequireAuth>
              <AppRoutes />
            </RequireAuth>
          </BrowserRouter>
        </QueryClientProvider>
      </AuthProvider>
    </ErrorBoundary>
  );
}
