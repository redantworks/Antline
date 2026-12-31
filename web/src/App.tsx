import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { AppLayout } from "@/components/layout/AppLayout";
import { AuthProvider, ProtectedRoute } from "@/lib/auth";
import { LoginPage } from "@/features/auth/pages/LoginPage";
import { ActivityPage } from "@/features/activity/ActivityPage";
import { AgentsPage } from "@/features/agents/AgentsPage";
import { BoardPage } from "@/features/board/BoardPage";
import { ItemPage } from "@/features/board/ItemPage";
import { DashboardPage } from "@/features/dashboard/DashboardPage";
import { ClisPage } from "@/features/clis/ClisPage";
import { OnboardingPage } from "@/features/onboarding/OnboardingPage";
import { ProjectPage } from "@/features/projects/ProjectPage";
import { SettingsPage } from "@/features/settings/SettingsPage";

export function App() {
  return (
    <BrowserRouter>
      <AuthProvider>
        <Routes>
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
            <Route path="items/:id" element={<ItemPage />} />
            <Route path="onboarding" element={<OnboardingPage />} />
            <Route path="project" element={<ProjectPage />} />
            <Route path="agents" element={<AgentsPage />} />
            <Route path="clis" element={<ClisPage />} />
            <Route path="activity" element={<ActivityPage />} />
            <Route path="settings" element={<SettingsPage />} />
          </Route>
          <Route path="*" element={<Navigate to="/" replace />} />
        </Routes>
      </AuthProvider>
    </BrowserRouter>
  );
}
