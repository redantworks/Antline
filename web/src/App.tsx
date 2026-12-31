import { BrowserRouter, Navigate, Route, Routes, useLocation } from "react-router-dom";
import { AppLayout } from "@/components/layout/AppLayout";
import { AuthProvider, ProtectedRoute, useAuth } from "@/lib/auth";
import { LoginPage } from "@/features/auth/pages/LoginPage";
import { ActivityPage } from "@/features/activity/ActivityPage";
import { AgentsPage } from "@/features/agents/AgentsPage";
import { BoardPage } from "@/features/board/BoardPage";
import { ItemModal } from "@/features/board/ItemModal";
import { splitLocation } from "@/features/board/modal";
import { DashboardPage } from "@/features/dashboard/DashboardPage";
import { ClisPage } from "@/features/clis/ClisPage";
import { OnboardingPage } from "@/features/onboarding/OnboardingPage";
import { ProjectPage } from "@/features/projects/ProjectPage";
import { SettingsPage } from "@/features/settings/SettingsPage";

/** The card modal sits beside the routes, so the page behind it stays mounted. */
function AppRoutes() {
  const { page, card } = splitLocation(useLocation());
  const { status } = useAuth();
  return (
    <>
      <Routes location={page}>
        <Route path="/login" element={<LoginPage />} />
        <Route
          element={
            <ProtectedRoute>
              <AppLayout />
            </ProtectedRoute>
          }
        >
          <Route index element={<DashboardPage />} />
          <Route path="board" element={<BoardPage />} />
          <Route path="onboarding" element={<OnboardingPage />} />
          <Route path="project" element={<ProjectPage />} />
          <Route path="agents" element={<AgentsPage />} />
          <Route path="clis" element={<ClisPage />} />
          <Route path="activity" element={<ActivityPage />} />
          <Route path="settings" element={<SettingsPage />} />
        </Route>
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
      {card !== null && status === "authed" && <ItemModal key={card} card={card} />}
    </>
  );
}

export function App() {
  return (
    <BrowserRouter>
      <AuthProvider>
        <AppRoutes />
      </AuthProvider>
    </BrowserRouter>
  );
}
