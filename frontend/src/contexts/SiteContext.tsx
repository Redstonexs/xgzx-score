import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from "react";
import { api } from "../api/client";
import type { PublicSiteConfig } from "../api/types";

export type AppearancePref = "light" | "dark" | "inherit";

interface SiteContextValue {
  config: PublicSiteConfig;
  refreshConfig: () => Promise<void>;
  appearance: AppearancePref;
  setAppearance: (next: AppearancePref) => void;
  cycleAppearance: () => void;
}

const DEFAULT_CONFIG: PublicSiteConfig = {
  site_name: "评分系统",
  site_subtitle: "公平 · 公正 · 公开",
  accent_color: "indigo",
  logo_url: "",
  allow_scoring: true,
};

const APPEARANCE_KEY = "xgzx_appearance";

const SiteContext = createContext<SiteContextValue | null>(null);

export function SiteProvider({ children }: { children: ReactNode }) {
  const [config, setConfig] = useState<PublicSiteConfig>(DEFAULT_CONFIG);
  const [appearance, setAppearanceState] = useState<AppearancePref>(() => {
    const saved = localStorage.getItem(APPEARANCE_KEY);
    if (saved === "light" || saved === "dark" || saved === "inherit") return saved;
    return "light";
  });

  const refreshConfig = useCallback(async () => {
    try {
      const next = await api.getPublicConfig();
      setConfig(next);
      document.title = next.site_name || "评分系统";
    } catch {
      // keep defaults if offline
    }
  }, []);

  useEffect(() => {
    void refreshConfig();
  }, [refreshConfig]);

  const setAppearance = useCallback((next: AppearancePref) => {
    setAppearanceState(next);
    localStorage.setItem(APPEARANCE_KEY, next);
  }, []);

  const cycleAppearance = useCallback(() => {
    setAppearance(
      appearance === "light" ? "dark" : appearance === "dark" ? "inherit" : "light",
    );
  }, [appearance, setAppearance]);

  return (
    <SiteContext.Provider
      value={{ config, refreshConfig, appearance, setAppearance, cycleAppearance }}
    >
      {children}
    </SiteContext.Provider>
  );
}

export function useSite() {
  const ctx = useContext(SiteContext);
  if (!ctx) throw new Error("useSite must be used within SiteProvider");
  return ctx;
}
