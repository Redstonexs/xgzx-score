import { useCallback, useEffect, useState, type FormEvent } from "react";
import { useNavigate } from "react-router-dom";
import {
  Badge,
  Box,
  Button,
  Callout,
  Container,
  Dialog,
  Flex,
  Heading,
  Spinner,
  Tabs,
  Text,
  TextField,
} from "@radix-ui/themes";
import {
  Award,
  BarChart3,
  KeyRound,
  Layers,
  LogOut,
  Settings,
  ShieldCheck,
  Users,
} from "lucide-react";
import { api, ApiError } from "../../api/client";
import type { AdminUser, UserRole } from "../../api/types";
import { useSite } from "../../contexts/SiteContext";
import { useToast } from "../../contexts/ToastContext";
import { AppearanceToggle } from "../../components/AppearanceToggle";
import { ScoresTab } from "./tabs/ScoresTab";
import { CategoriesParticipantsTab } from "./tabs/CategoriesParticipantsTab";
import { JudgesTab } from "./tabs/JudgesTab";
import { UsersTab } from "./tabs/UsersTab";
import { SettingsTab } from "./tabs/SettingsTab";

type AdminTab = "scores" | "catalog" | "judges" | "users" | "settings";

function roleBadgeInfo(role?: UserRole): {
  label: string;
  color: "crimson" | "indigo" | "cyan";
} {
  switch (role) {
    case "super_admin":
      return { label: "超级管理员", color: "crimson" };
    case "admin":
      return { label: "管理员", color: "indigo" };
    default:
      return { label: "仅查看", color: "cyan" };
  }
}

export function AdminDashboardPage() {
  const navigate = useNavigate();
  const { config, refreshConfig } = useSite();
  const { showToast } = useToast();

  const [checkingAuth, setCheckingAuth] = useState(true);
  const [currentUser, setCurrentUser] = useState<AdminUser | null>(null);
  const [activeTab, setActiveTab] = useState<AdminTab>("scores");

  // Self-service change password dialog
  const [pwOpen, setPwOpen] = useState(false);
  const [curPw, setCurPw] = useState("");
  const [newPw, setNewPw] = useState("");
  const [confirmPw, setConfirmPw] = useState("");
  const [pwError, setPwError] = useState("");
  const [savingPw, setSavingPw] = useState(false);

  useEffect(() => {
    let cancelled = false;
    api
      .adminMe()
      .then((res) => {
        if (cancelled) return;
        if (!res.authenticated || !res.user) {
          navigate("/manage", { replace: true });
        } else {
          setCurrentUser(res.user);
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

  function openPasswordDialog() {
    setCurPw("");
    setNewPw("");
    setConfirmPw("");
    setPwError("");
    setPwOpen(true);
  }

  async function handleChangeOwnPassword(e: FormEvent) {
    e.preventDefault();
    if (!curPw.trim()) {
      setPwError("请输入当前密码");
      return;
    }
    if (newPw.trim().length < 4) {
      setPwError("新密码长度至少为 4 位");
      return;
    }
    if (newPw !== confirmPw) {
      setPwError("两次输入的新密码不一致");
      return;
    }
    setSavingPw(true);
    setPwError("");
    try {
      const res = await api.changeAdminPassword(curPw, newPw);
      showToast(res.message, "success");
      setPwOpen(false);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        handleUnauthorized();
        return;
      }
      setPwError(err instanceof ApiError ? err.message : "修改密码失败");
    } finally {
      setSavingPw(false);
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

  const roleInfo = roleBadgeInfo(currentUser?.role);
  const isViewer = currentUser?.role === "viewer";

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
                <Flex align="center" gap="2" wrap="wrap">
                  <Heading size="4">{config.site_name}</Heading>
                  <Badge variant="soft" color={roleInfo.color} size="1">
                    {roleInfo.label}
                  </Badge>
                  {currentUser && (
                    <Text size="1" color="gray">
                      {currentUser.display_name || currentUser.username}（{currentUser.username}）
                    </Text>
                  )}
                </Flex>
                <Text size="1" color="gray">
                  {config.site_subtitle}
                </Text>
              </Box>
            </Flex>

            <Flex align="center" gap="2" wrap="wrap">
              <AppearanceToggle />
              <Button variant="soft" color="gray" size="2" onClick={openPasswordDialog}>
                <KeyRound size={15} />
                修改密码
              </Button>
              <Button variant="soft" color="gray" size="2" onClick={() => void handleLogout()}>
                <LogOut size={15} />
                退出登录
              </Button>
            </Flex>
          </Flex>
        </Container>
      </Box>

      <Container size="4" px="4" pt="4">
        {isViewer ? (
          <ScoresTab
            readOnly
            onUnauthorized={handleUnauthorized}
            onConfigChanged={() => void refreshConfig()}
          />
        ) : (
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
              <Tabs.Trigger value="users">
                <Flex align="center" gap="2">
                  <ShieldCheck size={15} />
                  用户管理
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

              <Tabs.Content value="users">
                {activeTab === "users" && (
                  <UsersTab
                    currentUserId={currentUser?.id ?? 0}
                    onUnauthorized={handleUnauthorized}
                  />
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
        )}
      </Container>

      <Dialog.Root open={pwOpen} onOpenChange={setPwOpen}>
        <Dialog.Content maxWidth="420px">
          <Dialog.Title>
            <Flex align="center" gap="2">
              <KeyRound size={18} />
              修改当前账号密码
            </Flex>
          </Dialog.Title>
          <Dialog.Description size="2" color="gray" mb="3">
            修改密码后，当前账号在其他已登录设备上的会话将立即失效。
          </Dialog.Description>
          <form onSubmit={(e) => void handleChangeOwnPassword(e)}>
            <Flex direction="column" gap="3">
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  当前密码
                </Text>
                <TextField.Root
                  type="password"
                  value={curPw}
                  onChange={(e) => setCurPw(e.target.value)}
                />
              </Flex>
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  新密码（至少 4 位）
                </Text>
                <TextField.Root
                  type="password"
                  value={newPw}
                  onChange={(e) => setNewPw(e.target.value)}
                />
              </Flex>
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  确认新密码
                </Text>
                <TextField.Root
                  type="password"
                  value={confirmPw}
                  onChange={(e) => setConfirmPw(e.target.value)}
                />
              </Flex>
              {pwError && (
                <Callout.Root color="red" size="1">
                  <Callout.Text>{pwError}</Callout.Text>
                </Callout.Root>
              )}
              <Flex justify="end" gap="2" mt="2">
                <Dialog.Close>
                  <Button type="button" variant="soft" color="gray">
                    取消
                  </Button>
                </Dialog.Close>
                <Button type="submit" disabled={savingPw}>
                  {savingPw ? "保存中..." : "确认修改"}
                </Button>
              </Flex>
            </Flex>
          </form>
        </Dialog.Content>
      </Dialog.Root>
    </Box>
  );
}
