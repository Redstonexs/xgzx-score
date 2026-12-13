import { Theme } from "@radix-ui/themes";
import { Navigate, Route, Routes } from "react-router-dom";
import { useSite } from "./contexts/SiteContext";
import { LandingPage } from "./pages/LandingPage";
import { JudgeHomePage } from "./pages/JudgeHomePage";
import { JudgeScoringPage } from "./pages/JudgeScoringPage";
import { AdminLoginPage } from "./pages/AdminLoginPage";
import { AdminDashboardPage } from "./pages/admin/AdminDashboardPage";
import { NotFoundPage } from "./pages/NotFoundPage";

export default function App() {
  const { config, appearance } = useSite();

  return (
    <Theme
      accentColor={config.accent_color || "indigo"}
      grayColor="slate"
      radius="medium"
      scaling="100%"
      appearance={appearance}
    >
      <Routes>
        <Route path="/" element={<LandingPage />} />
        <Route path="/judge/:token" element={<JudgeHomePage />} />
        <Route path="/judge/:token/score/:categoryId" element={<JudgeScoringPage />} />
        <Route path="/judge/:token/categories/:categoryId" element={<JudgeScoringPage />} />
        <Route path="/manage" element={<AdminLoginPage />} />
        <Route path="/manage/dashboard" element={<AdminDashboardPage />} />
        <Route path="/manage/login" element={<Navigate to="/manage" replace />} />
        <Route path="*" element={<NotFoundPage />} />
      </Routes>
    </Theme>
  );
}
