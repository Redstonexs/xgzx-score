import { useCallback, useEffect, useState } from "react";
import { Link, useParams } from "react-router-dom";
import {
  Badge,
  Box,
  Button,
  Callout,
  Card,
  Container,
  Flex,
  Grid,
  Heading,
  Progress,
  Spinner,
  Text,
} from "@radix-ui/themes";
import {
  AlertCircle,
  ArrowRight,
  Award,
  CheckCircle2,
  ClipboardCheck,
  Lock,
  UserCheck,
  Users,
} from "lucide-react";
import { api, ApiError } from "../api/client";
import type { JudgeBootstrap } from "../api/types";
import { useSite } from "../contexts/SiteContext";
import { AppearanceToggle } from "../components/AppearanceToggle";

export function JudgeHomePage() {
  const { token = "" } = useParams();
  const { config } = useSite();
  const [data, setData] = useState<JudgeBootstrap | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const load = useCallback(async () => {
    if (!token) return;
    try {
      const res = await api.getJudgeBootstrap(token);
      setData(res);
      setError("");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "加载评委信息失败");
    } finally {
      setLoading(false);
    }
  }, [token]);

  useEffect(() => {
    setLoading(true);
    void load();
  }, [load]);

  useEffect(() => {
    const onFocus = () => {
      if (document.visibilityState === "visible") {
        void load();
      }
    };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, [load]);

  if (loading) {
    return (
      <Container size="2" p="6">
        <Card size="4">
          <Flex direction="column" align="center" gap="3" py="6">
            <Spinner size="3" />
            <Text size="2" color="gray">
              正在验证评委身份...
            </Text>
          </Flex>
        </Card>
      </Container>
    );
  }

  if (error || !data) {
    return (
      <Container size="1" p="6">
        <Card size="4">
          <Flex direction="column" align="center" gap="3" py="5" style={{ textAlign: "center" }}>
            <AlertCircle size={36} color="var(--red-9)" />
            <Heading size="5" color="red">
              无法进入评分
            </Heading>
            <Text size="2" color="gray">
              {error || "无效的评委链接"}
            </Text>
          </Flex>
        </Card>
      </Container>
    );
  }

  const submittedSet = new Set(data.submitted_categories);
  const actionableCategories = data.categories.filter(
    (c) => c.participant_count > 0 || submittedSet.has(c.id),
  );
  const completedCount = actionableCategories.filter((c) => submittedSet.has(c.id)).length;
  const totalCount = actionableCategories.length;
  const progressPercent = totalCount > 0 ? Math.round((completedCount / totalCount) * 100) : 0;
  const allDone = totalCount > 0 && completedCount === totalCount;

  return (
    <Box style={{ minHeight: "100vh", paddingBottom: 48 }}>
      <Container size="3" px="4" py="5">
        <Flex direction="column" gap="4">
          <Card size="3" variant="surface">
            <Flex direction="column" gap="3">
              <Flex justify="between" align="center" wrap="wrap" gap="3">
                <Flex align="center" gap="3">
                  {config.logo_url ? (
                    <img
                      src={config.logo_url}
                      alt={config.site_name}
                      style={{ height: 36, objectFit: "contain" }}
                    />
                  ) : (
                    <Award size={28} color="var(--accent-9)" />
                  )}
                  <Box>
                    <Heading size="5">{config.site_name}</Heading>
                    {config.site_subtitle && (
                      <Text size="2" color="gray">
                        {config.site_subtitle}
                      </Text>
                    )}
                  </Box>
                </Flex>

                <Flex align="center" gap="2">
                  <Badge size="2" variant="soft" radius="full">
                    <UserCheck size={14} />
                    {data.judge.name}
                  </Badge>
                  <AppearanceToggle />
                </Flex>
              </Flex>

              <Flex direction="column" gap="2">
                <Flex justify="between" align="center">
                  <Text size="2" color="gray">
                    评分进度
                  </Text>
                  <Text size="2" weight="bold" className="tabular-nums">
                    {completedCount} / {totalCount} ({progressPercent}%)
                  </Text>
                </Flex>
                <Progress value={progressPercent} size="2" />
              </Flex>
            </Flex>
          </Card>

          {!data.allow_scoring && (
            <Callout.Root color="amber" size="2">
              <Callout.Icon>
                <Lock size={16} />
              </Callout.Icon>
              <Callout.Text>
                管理员当前已暂停评分通道，您可以浏览选手信息或查看已提交记录，暂无法新提交。
              </Callout.Text>
            </Callout.Root>
          )}

          {allDone && (
            <Callout.Root color="green" size="2">
              <Callout.Icon>
                <CheckCircle2 size={16} />
              </Callout.Icon>
              <Callout.Text>
                您已完成全部授权项目的评分/投票，感谢您的辛勤评审！
              </Callout.Text>
            </Callout.Root>
          )}

          {data.categories.length === 0 ? (
            <Card size="4">
              <Flex direction="column" align="center" gap="2" py="6">
                <ClipboardCheck size={32} color="var(--gray-9)" />
                <Text size="3" weight="medium">
                  暂无已授权的比赛项目
                </Text>
                <Text size="2" color="gray">
                  请联系管理员确认比赛类别与评委权限分配。
                </Text>
              </Flex>
            </Card>
          ) : (
            <Grid columns={{ initial: "1", sm: "2", md: "3" }} gap="4">
              {data.categories.map((cat) => {
                const isSubmitted = submittedSet.has(cat.id);
                const isEmpty = cat.participant_count === 0 && !isSubmitted;
                const isVote = cat.effective_rule.mode === "vote";

                return (
                  <Card key={cat.id} size="3" variant="surface">
                    <Flex direction="column" gap="3" height="100%">
                      <Flex justify="between" align="center" gap="2">
                        <Badge color={isVote ? "cyan" : "indigo"} variant="soft">
                          {isVote ? "投票模式" : "分数模式"}
                        </Badge>
                        <Badge
                          color={isSubmitted ? "green" : isEmpty ? "gray" : "amber"}
                          variant="surface"
                          radius="full"
                        >
                          {isSubmitted
                            ? "已提交"
                            : isEmpty
                              ? "暂无选手"
                              : isVote
                                ? "待投票"
                                : "待评分"}
                        </Badge>
                      </Flex>

                      <Box>
                        <Heading size="4">{cat.name}</Heading>
                        {cat.description && (
                          <Text as="p" size="2" color="gray" mt="1">
                            {cat.description}
                          </Text>
                        )}
                      </Box>

                      <Flex direction="column" gap="1" style={{ marginTop: "auto" }}>
                        <Flex align="center" gap="1">
                          <Users size={14} color="var(--gray-10)" />
                          <Text size="2" color="gray" className="tabular-nums">
                            {cat.participant_count} 名选手
                          </Text>
                        </Flex>
                        <Text size="1" color="gray">
                          {cat.rule_text}
                        </Text>
                      </Flex>

                      <Button
                        asChild
                        variant={isSubmitted ? "soft" : "solid"}
                        color={isSubmitted ? "green" : undefined}
                        size="2"
                      >
                        <Link to={`/judge/${token}/score/${cat.id}`}>
                          {isSubmitted
                            ? "查看已提交记录"
                            : isVote
                              ? "开始投票"
                              : "开始评分"}
                          <ArrowRight size={15} />
                        </Link>
                      </Button>
                    </Flex>
                  </Card>
                );
              })}
            </Grid>
          )}
        </Flex>
      </Container>
    </Box>
  );
}
