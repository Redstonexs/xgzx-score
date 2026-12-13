import { useEffect, useState, type FormEvent } from "react";
import { Link, useNavigate } from "react-router-dom";
import {
  Avatar,
  Box,
  Button,
  Callout,
  Card,
  Container,
  Flex,
  Heading,
  IconButton,
  Text,
  TextField,
} from "@radix-ui/themes";
import { AlertCircle, ArrowLeft, Eye, EyeOff, Lock, LogIn, User } from "lucide-react";
import { api, ApiError } from "../api/client";
import { useSite } from "../contexts/SiteContext";
import { AppearanceToggle } from "../components/AppearanceToggle";

export function AdminLoginPage() {
  const navigate = useNavigate();
  const { config } = useSite();
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");

  useEffect(() => {
    let cancelled = false;
    api
      .adminMe()
      .then((res) => {
        if (!cancelled && res.authenticated) {
          navigate("/manage/dashboard", { replace: true });
        }
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [navigate]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    if (!password.trim()) {
      setError("请输入登录密码");
      return;
    }
    setLoading(true);
    setError("");
    try {
      await api.adminLogin(username.trim(), password);
      navigate("/manage/dashboard", { replace: true });
    } catch (err) {
      if (err instanceof ApiError) {
        setError(err.message);
      } else {
        setError("登录失败，请稍后重试");
      }
    } finally {
      setLoading(false);
    }
  }

  return (
    <Box style={{ minHeight: "100vh", display: "flex", flexDirection: "column" }}>
      <Flex justify="between" align="center" p="4">
        <Button asChild variant="ghost" color="gray" size="2">
          <Link to="/">
            <ArrowLeft size={16} />
            返回首页
          </Link>
        </Button>
        <AppearanceToggle />
      </Flex>

      <Container size="1" px="4" style={{ flex: 1, display: "flex", alignItems: "center" }}>
        <Card size="4" variant="surface" style={{ width: "100%" }}>
          <Flex direction="column" gap="4">
            <Flex direction="column" align="center" gap="2" style={{ textAlign: "center" }}>
              <Avatar
                size="5"
                radius="large"
                variant="soft"
                fallback={<Lock size={24} />}
              />
              <Heading size="6">{config.site_name} · 后台登录</Heading>
              <Text size="2" color="gray">
                请输入用户名和密码进入控制台
              </Text>
            </Flex>

            <form onSubmit={(e) => void handleSubmit(e)}>
              <Flex direction="column" gap="3">
                <Flex direction="column" gap="1">
                  <Text as="label" htmlFor="admin-username" size="2" weight="medium">
                    用户名（默认超级管理员可留空或填 admin）
                  </Text>
                  <TextField.Root
                    id="admin-username"
                    size="3"
                    value={username}
                    placeholder="admin"
                    autoComplete="username"
                    onChange={(e) => {
                      setUsername(e.target.value);
                      if (error) setError("");
                    }}
                  >
                    <TextField.Slot side="left">
                      <User size={15} />
                    </TextField.Slot>
                  </TextField.Root>
                </Flex>

                <Flex direction="column" gap="1">
                  <Text as="label" htmlFor="admin-password" size="2" weight="medium">
                    登录密码
                  </Text>
                  <TextField.Root
                    id="admin-password"
                    type={showPassword ? "text" : "password"}
                    size="3"
                    value={password}
                    placeholder="请输入登录密码"
                    autoComplete="current-password"
                    autoFocus
                    aria-invalid={error ? "true" : "false"}
                    aria-describedby={error ? "admin-login-error" : undefined}
                    onChange={(e) => {
                      setPassword(e.target.value);
                      if (error) setError("");
                    }}
                  >
                    <TextField.Slot side="right">
                      <IconButton
                        type="button"
                        size="1"
                        variant="ghost"
                        color="gray"
                        aria-label={showPassword ? "隐藏密码" : "显示密码"}
                        onClick={() => setShowPassword((v) => !v)}
                      >
                        {showPassword ? <EyeOff size={15} /> : <Eye size={15} />}
                      </IconButton>
                    </TextField.Slot>
                  </TextField.Root>
                </Flex>

                {error && (
                  <Callout.Root id="admin-login-error" color="red" size="1">
                    <Callout.Icon>
                      <AlertCircle size={15} />
                    </Callout.Icon>
                    <Callout.Text>{error}</Callout.Text>
                  </Callout.Root>
                )}

                <Button type="submit" size="3" disabled={loading}>
                  <LogIn size={16} />
                  {loading ? "登录中..." : "登录管理后台"}
                </Button>
              </Flex>
            </form>
          </Flex>
        </Card>
      </Container>
    </Box>
  );
}
