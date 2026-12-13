import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import {
  Badge,
  Box,
  Button,
  Container,
  Flex,
  Heading,
  Spinner,
  Tabs,
  Text,
} from "@radix-ui/themes";
import { Award, BarChart3, Layers, LogOut, Settings, Users } from "lucide-react";
import { api } from "../../api/client";
import { useSite } from "../../contexts/SiteContext";
import { useToast } from "../../contexts/ToastContext";
import { AppearanceToggle } from "../../components/AppearanceToggle";
import { ScoresTab } from "./tabs/ScoresTab";
import { CategoriesParticipantsTab } from "./tabs/CategoriesParticipantsTab";
import { JudgesTab } from "./tabs/JudgesTab";
import { SettingsTab } from "./tabs/SettingsTab";

type AdminTab = "scores" | "catalog" | "judges" | "settings";

export function AdminDashboardPage() {
  const navigate = useNavigate();
  const { config, refreshConfig } = useSite();
  const { showToast } = useToast();

  const [checkingAuth, setCheckingAuth] = useState(true);
  const [activeTab, setActiveTab] = useState<AdminTab>("scores");

  useEffect(() => {
    let cancelled = false;
    api
      .adminMe()
      .then((res) => {
        if (cancelled) return;
        if (!res.authenticated) {
          navigate("/manage", { replace: true });
        } else {
          setCheckingAuth(false);
        }
      })
      .catch(() => {
        if (!cancelled) navigate("/manage", { replace: true });
      });
    return () => {
      cancelled = true;
    };
  }, [navigate]);

  const handleUnauthorized = useCallback(() => {
    showToast("登录状态已失效，请重新登录", "error");
    navigate("/manage", { replace: true });
  }, [navigate, showToast]);

  async function handleLogout() {
    try {
      await api.adminLogout();
    } finally {
      navigate("/manage", { replace: true });
    }
  }

  if (checkingAuth) {
    return (
      <Container size="2" p="6">
        <Flex direction="column" align="center" gap="3" py="9">
          <Spinner size="3" />
          <Text size="2" color="gray">
            正在验证管理员会话...
          </Text>
        </Flex>
      </Container>
    );
  }

  return (
    <Box style={{ minHeight: "100vh", paddingBottom: 48 }}>
      <Box
        style={{
          borderBottom: "1px solid var(--gray-a4)",
          background: "var(--color-panel-solid)",
        }}
      >
        <Container size="4" px="4" py="3">
          <Flex justify="between" align="center" wrap="wrap" gap="3">
            <Flex align="center" gap="3">
              {config.logo_url ? (
                <img
                  src={config.logo_url}
                  alt={config.site_name}
                  style={{ height: 32, objectFit: "contain" }}
                />
              ) : (
                <Award size={26} color="var(--accent-9)" />
              )}
              <Box>
                <Flex align="center" gap="2">
                  <Heading size="4">{config.site_name}</Heading>
                  <Badge variant="soft" size="1">
                    管理控制台
                  </Badge>
                </Flex>
                <Text size="1" color="gray">
                  {config.site_subtitle}
                </Text>
              </Box>
            </Flex>

            <Flex align="center" gap="2">
              <AppearanceToggle />
              <Button variant="soft" color="gray" size="2" onClick={() => void handleLogout()}>
                <LogOut size={15} />
                退出登录
              </Button>
            </Flex>
          </Flex>
        </Container>
      </Box>

      <Container size="4" px="4" pt="4">
        <Tabs.Root
          value={activeTab}
          onValueChange={(v) => setActiveTab(v as AdminTab)}
        >
          <Tabs.List size="2">
            <Tabs.Trigger value="scores">
              <Flex align="center" gap="2">
                <BarChart3 size={15} />
                实时成绩
              </Flex>
            </Tabs.Trigger>
            <Tabs.Trigger value="catalog">
              <Flex align="center" gap="2">
                <Layers size={15} />
                项目与选手
              </Flex>
            </Tabs.Trigger>
            <Tabs.Trigger value="judges">
              <Flex align="center" gap="2">
                <Users size={15} />
                评委管理
              </Flex>
            </Tabs.Trigger>
            <Tabs.Trigger value="settings">
              <Flex align="center" gap="2">
                <Settings size={15} />
                系统设置
              </Flex>
            </Tabs.Trigger>
          </Tabs.List>

          <Box pt="4">
            <Tabs.Content value="scores">
              {activeTab === "scores" && (
                <ScoresTab
                  onUnauthorized={handleUnauthorized}
                  onConfigChanged={() => void refreshConfig()}
                />
              )}
            </Tabs.Content>

            <Tabs.Content value="catalog">
              {activeTab === "catalog" && (
                <CategoriesParticipantsTab onUnauthorized={handleUnauthorized} />
              )}
            </Tabs.Content>

            <Tabs.Content value="judges">
              {activeTab === "judges" && (
                <JudgesTab onUnauthorized={handleUnauthorized} />
              )}
            </Tabs.Content>

            <Tabs.Content value="settings">
              {activeTab === "settings" && (
                <SettingsTab
                  onUnauthorized={handleUnauthorized}
                  onConfigChanged={() => void refreshConfig()}
                />
              )}
            </Tabs.Content>
          </Box>
        </Tabs.Root>
      </Container>
    </Box>
  );
}
