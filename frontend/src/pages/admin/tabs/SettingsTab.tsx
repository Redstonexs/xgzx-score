import { useCallback, useEffect, useState } from "react";
import {
  Box,
  Button,
  Callout,
  Card,
  Flex,
  Grid,
  Heading,
  SegmentedControl,
  Spinner,
  Switch,
  Text,
  TextField,
  Tooltip,
} from "@radix-ui/themes";
import { AlertTriangle, Check, KeyRound, RefreshCw, Save, Trash2, Upload } from "lucide-react";
import { api, ApiError } from "../../../api/client";
import {
  ACCENT_SWATCHES,
  type AdminSiteConfig,
  type EffectiveScoringMode,
  type RadixAccentColor,
} from "../../../api/types";
import { useToast } from "../../../contexts/ToastContext";
import { ScoreRuleFields, type ScoreRuleFormValues } from "../../../components/ScoreRuleFields";
import { DangerConfirmDialog } from "../../../components/DangerConfirmDialog";

interface Props {
  onUnauthorized: () => void;
  onConfigChanged: () => void;
}

type ClearTarget = "submissions" | "participants" | "judges" | "categories";

export function SettingsTab({ onUnauthorized, onConfigChanged }: Props) {
  const { showToast } = useToast();
  const [cfg, setCfg] = useState<AdminSiteConfig | null>(null);
  const [loading, setLoading] = useState(true);

  const [siteName, setSiteName] = useState("");
  const [siteSubtitle, setSiteSubtitle] = useState("");
  const [accentColor, setAccentColor] = useState<RadixAccentColor>("indigo");
  const [baseURL, setBaseURL] = useState("");
  const [allowScoring, setAllowScoring] = useState(true);
  const [scoringMode, setScoringMode] = useState<EffectiveScoringMode>("score");
  const [voteSelectCount, setVoteSelectCount] = useState("3");
  const [ruleValues, setRuleValues] = useState<ScoreRuleFormValues>({
    score_value_type: "integer",
    score_min: "1",
    score_max: "100",
    allow_duplicate_scores: true,
    exclude_extreme_scores: false,
    exclude_lowest_count: 1,
    exclude_highest_count: 1,
  });

  const [savingBranding, setSavingBranding] = useState(false);
  const [savingRules, setSavingRules] = useState(false);
  const [togglingScoring, setTogglingScoring] = useState(false);
  const [syncingRules, setSyncingRules] = useState(false);
  const [uploadingLogo, setUploadingLogo] = useState(false);

  // Password form
  const [curPassword, setCurPassword] = useState("");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [changingPwd, setChangingPwd] = useState(false);

  // Danger clear dialog
  const [clearTarget, setClearTarget] = useState<ClearTarget | null>(null);
  const [clearing, setClearing] = useState(false);

  const loadConfig = useCallback(async () => {
    try {
      const data = await api.getAdminConfig();
      setCfg(data);
      setSiteName(data.site_name);
      setSiteSubtitle(data.site_subtitle);
      setAccentColor(data.accent_color);
      setBaseURL(data.base_url);
      setAllowScoring(data.allow_scoring);
      setScoringMode(data.scoring_mode);
      setVoteSelectCount(String(data.vote_select_count));
      setRuleValues({
        score_value_type: data.score_value_type,
        score_min: String(data.score_min),
        score_max: String(data.score_max),
        allow_duplicate_scores: data.allow_duplicate_scores,
        exclude_extreme_scores: data.exclude_extreme_scores,
        exclude_lowest_count: data.exclude_lowest_count,
        exclude_highest_count: data.exclude_highest_count,
      });
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "加载设置失败", "error");
    } finally {
      setLoading(false);
    }
  }, [onUnauthorized, showToast]);

  useEffect(() => {
    void loadConfig();
  }, [loadConfig]);

  async function handleSaveBranding() {
    if (!siteName.trim()) {
      showToast("活动标题不能为空", "error");
      return;
    }
    setSavingBranding(true);
    try {
      const res = await api.updateAdminConfig({
        site_name: siteName.trim(),
        site_subtitle: siteSubtitle.trim(),
        accent_color: accentColor,
        base_url: baseURL.trim(),
      });
      setCfg(res.config);
      onConfigChanged();
      showToast("活动信息与外观设置已保存", "success");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "保存失败", "error");
    } finally {
      setSavingBranding(false);
    }
  }

  async function handleToggleAllowScoring(checked: boolean) {
    setTogglingScoring(true);
    const prev = allowScoring;
    setAllowScoring(checked);
    try {
      const res = await api.updateAdminConfig({ allow_scoring: checked });
      setCfg(res.config);
      setAllowScoring(res.config.allow_scoring);
      onConfigChanged();
      showToast(checked ? "已开启评委提交通道" : "已暂停评委提交通道", "success");
    } catch (err) {
      setAllowScoring(prev);
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "更新评分开关失败", "error");
    } finally {
      setTogglingScoring(false);
    }
  }

  function buildValidatedRulePayload(): Partial<AdminSiteConfig> | null {
    const minVal = Number(ruleValues.score_min);
    const maxVal = Number(ruleValues.score_max);
    if (!Number.isFinite(minVal) || !Number.isFinite(maxVal) || minVal >= maxVal) {
      showToast("最高分必须大于最低分", "error");
      return null;
    }
    const voteSel = parseInt(voteSelectCount, 10);
    if (!Number.isFinite(voteSel) || voteSel < 1) {
      showToast("投票默认选择人数至少为 1", "error");
      return null;
    }
    return {
      scoring_mode: scoringMode,
      score_value_type: ruleValues.score_value_type,
      score_min: minVal,
      score_max: maxVal,
      allow_duplicate_scores: ruleValues.allow_duplicate_scores,
      exclude_extreme_scores: ruleValues.exclude_extreme_scores,
      exclude_lowest_count: ruleValues.exclude_lowest_count,
      exclude_highest_count: ruleValues.exclude_highest_count,
      vote_select_count: voteSel,
    };
  }

  async function handleSaveRules() {
    const payload = buildValidatedRulePayload();
    if (!payload) return;

    setSavingRules(true);
    try {
      const res = await api.updateAdminConfig(payload);
      setCfg(res.config);
      onConfigChanged();
      showToast("全局默认规则已保存", "success");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "保存失败", "error");
    } finally {
      setSavingRules(false);
    }
  }

  async function handleSyncRules() {
    const payload = buildValidatedRulePayload();
    if (!payload) return;

    setSyncingRules(true);
    try {
      const res = await api.syncGlobalRules(payload);
      setCfg(res.config);
      onConfigChanged();
      showToast(res.message, "success");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "同步失败", "error");
    } finally {
      setSyncingRules(false);
    }
  }

  async function handleLogoUpload(file: File | null) {
    if (!file) return;
    setUploadingLogo(true);
    try {
      const res = await api.uploadLogo(file);
      setCfg((prev) => (prev ? { ...prev, logo_url: res.logo_url } : prev));
      onConfigChanged();
      showToast("Logo 已上传", "success");
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : "Logo 上传失败", "error");
    } finally {
      setUploadingLogo(false);
    }
  }

  async function handleRemoveLogo() {
    setUploadingLogo(true);
    try {
      await api.deleteLogo();
      setCfg((prev) => (prev ? { ...prev, logo_url: "" } : prev));
      onConfigChanged();
      showToast("Logo 已移除", "success");
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : "移除 Logo 失败", "error");
    } finally {
      setUploadingLogo(false);
    }
  }

  async function handleChangePassword() {
    if (!curPassword || newPassword.length < 4) {
      showToast("请输入当前密码，且新密码不少于 4 位", "error");
      return;
    }
    if (newPassword !== confirmPassword) {
      showToast("两次输入的新密码不一致", "error");
      return;
    }
    setChangingPwd(true);
    try {
      const res = await api.changeAdminPassword(curPassword, newPassword);
      showToast(res.message, "success");
      setCurPassword("");
      setNewPassword("");
      setConfirmPassword("");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "修改密码失败", "error");
    } finally {
      setChangingPwd(false);
    }
  }

  async function handleDangerClear(password: string) {
    if (!clearTarget) return;
    setClearing(true);
    try {
      const res = await api.dangerClear(clearTarget, password);
      showToast(res.message, "success");
      setClearTarget(null);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "清空失败", "error");
    } finally {
      setClearing(false);
    }
  }

  if (loading || !cfg) {
    return (
      <Card size="4">
        <Flex direction="column" align="center" gap="3" py="6">
          <Spinner size="3" />
          <Text size="2" color="gray">
            正在加载系统设置...
          </Text>
        </Flex>
      </Card>
    );
  }

  const clearLabels: Record<ClearTarget, { title: string; desc: string }> = {
    submissions: {
      title: "清空所有评分与投票记录",
      desc: "将删除全部评委已提交的分数与投票，保留类别、选手和评委账号。",
    },
    participants: {
      title: "清空所有参赛选手",
      desc: "将删除全部选手及其关联的评分与投票记录。",
    },
    judges: {
      title: "清空所有评委账号",
      desc: "将删除全部评委账号、专属链接及关联的评分与投票记录。",
    },
    categories: {
      title: "清空所有比赛类别",
      desc: "将删除全部比赛类别以及名下所有选手、评分和投票记录。",
    },
  };

  return (
    <Flex direction="column" gap="4">
      {/* Card 1: Branding & URL */}
      <Card size="3" variant="surface">
        <Flex direction="column" gap="4">
          <Heading size="4">活动信息与主题外观</Heading>

          <Grid columns={{ initial: "1", sm: "2" }} gap="3">
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                活动标题
              </Text>
              <TextField.Root
                value={siteName}
                onChange={(e) => setSiteName(e.target.value)}
              />
            </Flex>
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                副标题 / 口号
              </Text>
              <TextField.Root
                value={siteSubtitle}
                placeholder="例如：公平 · 公正 · 公开"
                onChange={(e) => setSiteSubtitle(e.target.value)}
              />
            </Flex>
          </Grid>

          <Flex direction="column" gap="2">
            <Text size="2" weight="medium">
              主题强调色
            </Text>
            <Flex gap="2" wrap="wrap">
              {ACCENT_SWATCHES.map((sw) => {
                const selected = accentColor === sw.value;
                return (
                  <Tooltip key={sw.value} content={sw.label}>
                    <button
                      type="button"
                      className="swatch-btn"
                      data-selected={selected ? "true" : "false"}
                      aria-label={`选择主题色 ${sw.label}`}
                      style={{ backgroundColor: sw.hex }}
                      onClick={() => setAccentColor(sw.value)}
                    >
                      {selected && <Check size={14} color="#fff" />}
                    </button>
                  </Tooltip>
                );
              })}
            </Flex>
          </Flex>

          <Grid columns={{ initial: "1", sm: "2" }} gap="4" align="start">
            <Flex direction="column" gap="2">
              <Text size="2" weight="medium">
                活动 Logo（可选）
              </Text>
              <Flex align="center" gap="3" wrap="wrap">
                {cfg.logo_url && (
                  <img
                    src={cfg.logo_url}
                    alt="Logo 预览"
                    style={{
                      height: 44,
                      maxWidth: 140,
                      objectFit: "contain",
                      borderRadius: 6,
                      border: "1px solid var(--gray-a5)",
                      padding: 4,
                    }}
                  />
                )}
                <Button asChild variant="soft" size="2" disabled={uploadingLogo}>
                  <label style={{ cursor: "pointer" }}>
                    <Upload size={14} />
                    {uploadingLogo ? "上传中..." : "上传 Logo"}
                    <input
                      type="file"
                      accept="image/*"
                      hidden
                      onChange={(e) => void handleLogoUpload(e.target.files?.[0] ?? null)}
                    />
                  </label>
                </Button>
                {cfg.logo_url && (
                  <Button
                    variant="soft"
                    color="red"
                    size="2"
                    disabled={uploadingLogo}
                    onClick={() => void handleRemoveLogo()}
                  >
                    移除 Logo
                  </Button>
                )}
              </Flex>
            </Flex>

            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                自定义二维码域名（可选）
              </Text>
              <TextField.Root
                value={baseURL}
                placeholder={`留空自动识别：${cfg.detected_base_url}`}
                onChange={(e) => setBaseURL(e.target.value)}
              />
              <Text size="1" color="gray">
                当前生效地址：{baseURL.trim() || cfg.detected_base_url}
              </Text>
            </Flex>
          </Grid>

          <Flex>
            <Button disabled={savingBranding} onClick={() => void handleSaveBranding()}>
              <Save size={15} />
              {savingBranding ? "保存中..." : "保存外观与基础信息"}
            </Button>
          </Flex>
        </Flex>
      </Card>

      {/* Card 2: Global Default Rules */}
      <Card size="3" variant="surface">
        <Flex direction="column" gap="4">
          <Flex justify="between" align="center" wrap="wrap" gap="2">
            <Box>
              <Heading size="4">默认评分与投票规则</Heading>
              <Text size="1" color="gray">
                新建或选择「跟随全局默认」的类别将自动继承以下规则
              </Text>
            </Box>
            <Flex align="center" gap="2">
              <Text as="label" size="2" weight="medium">
                开放评委提交
              </Text>
              <Switch
                checked={allowScoring}
                disabled={togglingScoring}
                onCheckedChange={(c) => void handleToggleAllowScoring(c)}
              />
            </Flex>
          </Flex>

          <Flex direction="column" gap="2">
            <Text size="2" weight="medium">
              全局默认评审模式
            </Text>
            <SegmentedControl.Root
              value={scoringMode}
              onValueChange={(v) => setScoringMode(v as EffectiveScoringMode)}
            >
              <SegmentedControl.Item value="score">分数模式</SegmentedControl.Item>
              <SegmentedControl.Item value="vote">投票模式</SegmentedControl.Item>
            </SegmentedControl.Root>
          </Flex>

          <ScoreRuleFields value={ruleValues} onChange={setRuleValues} />

          <Flex direction="column" gap="1" style={{ maxWidth: 240 }}>
            <Text as="label" size="2" weight="medium">
              投票模式默认选择人数
            </Text>
            <TextField.Root
              type="number"
              min={1}
              value={voteSelectCount}
              onChange={(e) => setVoteSelectCount(e.target.value)}
            />
          </Flex>

          <Flex gap="3" wrap="wrap">
            <Button disabled={savingRules} onClick={() => void handleSaveRules()}>
              <Save size={15} />
              {savingRules ? "保存中..." : "保存默认规则"}
            </Button>
            <Button
              variant="soft"
              color="gray"
              disabled={syncingRules || savingRules}
              onClick={() => void handleSyncRules()}
            >
              <RefreshCw size={15} />
              {syncingRules ? "同步中..." : "保存并同步默认规则到所有未打分类别"}
            </Button>
          </Flex>
        </Flex>
      </Card>

      {/* Card 3: Admin Password */}
      <Card size="3" variant="surface">
        <Flex direction="column" gap="3">
          <Flex align="center" gap="2">
            <KeyRound size={18} />
            <Heading size="4">修改当前账号密码</Heading>
          </Flex>
          <Text size="1" color="gray">
            修改密码后，当前账号在其他已登录设备上的会话将立即失效。
          </Text>

          <Grid columns={{ initial: "1", sm: "3" }} gap="3">
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                当前密码
              </Text>
              <TextField.Root
                type="password"
                value={curPassword}
                onChange={(e) => setCurPassword(e.target.value)}
              />
            </Flex>
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                新密码（至少 4 位）
              </Text>
              <TextField.Root
                type="password"
                value={newPassword}
                onChange={(e) => setNewPassword(e.target.value)}
              />
            </Flex>
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                确认新密码
              </Text>
              <TextField.Root
                type="password"
                value={confirmPassword}
                onChange={(e) => setConfirmPassword(e.target.value)}
              />
            </Flex>
          </Grid>

          <Flex>
            <Button
              variant="soft"
              disabled={changingPwd}
              onClick={() => void handleChangePassword()}
            >
              {changingPwd ? "修改中..." : "更新管理员密码"}
            </Button>
          </Flex>
        </Flex>
      </Card>

      {/* Card 4: Danger Zone */}
      <Card size="3" variant="surface">
        <Flex direction="column" gap="3">
          <Flex align="center" gap="2">
            <AlertTriangle size={18} color="var(--red-9)" />
            <Heading size="4" color="red">
              危险操作（数据清空）
            </Heading>
          </Flex>

          <Callout.Root color="red" size="1">
            <Callout.Text>
              以下操作不可恢复，均需验证当前管理员密码后执行。
            </Callout.Text>
          </Callout.Root>

          <Flex gap="2" wrap="wrap">
            {(Object.keys(clearLabels) as ClearTarget[]).map((target) => (
              <Button
                key={target}
                variant="soft"
                color="red"
                onClick={() => setClearTarget(target)}
              >
                <Trash2 size={14} />
                {clearLabels[target].title}
              </Button>
            ))}
          </Flex>
        </Flex>
      </Card>

      <DangerConfirmDialog
        open={Boolean(clearTarget)}
        onOpenChange={(o) => !o && setClearTarget(null)}
        title={clearTarget ? clearLabels[clearTarget].title : ""}
        description={clearTarget ? clearLabels[clearTarget].desc : ""}
        confirmLabel="确认清空"
        requirePassword
        loading={clearing}
        onConfirm={(pwd) => handleDangerClear(pwd)}
      />
    </Flex>
  );
}
