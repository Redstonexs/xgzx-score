import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link, useNavigate, useParams } from "react-router-dom";
import {
  AlertDialog,
  Badge,
  Box,
  Button,
  Callout,
  Card,
  Checkbox,
  Container,
  Flex,
  Heading,
  Spinner,
  Table,
  Text,
  TextField,
} from "@radix-ui/themes";
import {
  AlertCircle,
  ArrowLeft,
  CheckCircle2,
  Info,
  Lock,
  Send,
  UserCheck,
} from "lucide-react";
import { api, ApiError } from "../api/client";
import type { EffectiveRule, JudgeBootstrap } from "../api/types";
import { useToast } from "../contexts/ToastContext";
import { AppearanceToggle } from "../components/AppearanceToggle";

interface DraftStore {
  scores: Record<string, Record<string, string>>;
  votes: Record<string, number[]>;
  rule_keys: Record<string, string>;
}

function ruleScaleKey(rule: EffectiveRule): string {
  return JSON.stringify({
    mode: rule.mode,
    min: rule.score_min,
    max: rule.score_max,
    type: rule.score_value_type,
    dup: rule.allow_duplicate_scores,
    vote: rule.vote_select_count,
  });
}

function readDraftStore(token: string): DraftStore {
  try {
    const raw = localStorage.getItem(`xgzx_draft_${token}`);
    if (!raw) return { scores: {}, votes: {}, rule_keys: {} };
    const parsed = JSON.parse(raw) as Partial<DraftStore>;
    return {
      scores: parsed.scores ?? {},
      votes: parsed.votes ?? {},
      rule_keys: parsed.rule_keys ?? {},
    };
  } catch {
    return { scores: {}, votes: {}, rule_keys: {} };
  }
}

function writeDraftStore(token: string, store: DraftStore) {
  try {
    localStorage.setItem(`xgzx_draft_${token}`, JSON.stringify(store));
  } catch {
    // ignore storage quota errors
  }
}

function parseHundredths(raw: string): number | null {
  const s = raw.trim();
  if (!/^-?\d+(\.\d{1,2})?$/.test(s)) return null;
  const neg = s.startsWith("-");
  const clean = neg || s.startsWith("+") ? s.slice(1) : s;
  const [whole, frac = ""] = clean.split(".");
  const val =
    parseInt(whole, 10) * 100 +
    (frac.length === 1 ? parseInt(frac, 10) * 10 : frac.length === 2 ? parseInt(frac, 10) : 0);
  return neg ? -val : val;
}

function validateScoreDraft(
  raw: string,
  participantId: number,
  allDrafts: Record<string, string>,
  validParticipantIds: Set<number>,
  rule: EffectiveRule,
): string {
  const text = raw.trim();
  if (!text) return "请输入分数";

  const cents = parseHundredths(text);
  if (cents === null) {
    return "请输入有效数字（最多两位小数）";
  }

  if (rule.score_value_type === "integer" && cents % 100 !== 0) {
    return "当前规则只允许输入整数";
  }
  if (rule.score_value_type === "decimal" && cents % 100 === 0) {
    return "当前规则要求输入小数分（不能为纯整数）";
  }

  const minCents = Math.round(rule.score_min * 100);
  const maxCents = Math.round(rule.score_max * 100);
  if (cents < minCents || cents > maxCents) {
    return `分数必须在 ${rule.score_min} 至 ${rule.score_max} 之间`;
  }

  if (!rule.allow_duplicate_scores) {
    const hasDup = Object.entries(allDrafts).some(([pidStr, otherRaw]) => {
      const otherId = Number(pidStr);
      if (otherId === participantId || !validParticipantIds.has(otherId)) return false;
      const otherCents = parseHundredths(otherRaw);
      return otherCents !== null && otherCents === cents;
    });
    if (hasDup) {
      return "不允许与其他选手分数相同";
    }
  }

  return "";
}

function pruneScoresDraft(
  rawScores: Record<string, string>,
  validIds: Set<number>,
): { pruned: Record<string, string>; changed: boolean } {
  const pruned: Record<string, string> = {};
  let changed = false;
  for (const [k, v] of Object.entries(rawScores)) {
    if (validIds.has(Number(k))) {
      pruned[k] = v;
    } else {
      changed = true;
    }
  }
  return { pruned, changed };
}

function pruneVotesDraft(
  rawVotes: number[],
  validIds: Set<number>,
): { pruned: number[]; changed: boolean } {
  const seen = new Set<number>();
  const pruned: number[] = [];
  let changed = false;
  for (const id of rawVotes) {
    if (!validIds.has(id) || seen.has(id)) {
      changed = true;
      continue;
    }
    seen.add(id);
    pruned.push(id);
  }
  return { pruned, changed };
}

export function JudgeScoringPage() {
  const { token = "", categoryId = "" } = useParams();
  const navigate = useNavigate();
  const { showToast } = useToast();
  const catIdNum = Number(categoryId);

  const [data, setData] = useState<JudgeBootstrap | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  const [scoreDrafts, setScoreDrafts] = useState<Record<string, string>>({});
  const [touched, setTouched] = useState<Record<string, boolean>>({});
  const [voteDraft, setVoteDraft] = useState<number[]>([]);
  const [submitAttempted, setSubmitAttempted] = useState(false);

  const [confirmOpen, setConfirmOpen] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const [submitError, setSubmitError] = useState("");
  const initializedRef = useRef(false);
  const confirmSigRef = useRef("");

  const load = useCallback(
    async (silent = false) => {
      if (!token) return;
      try {
        const res = await api.getJudgeBootstrap(token);
        setData(res);
        setError("");

        const cat = res.categories.find((c) => c.id === catIdNum);
        const catKey = String(catIdNum);

        if (res.submitted_categories.includes(catIdNum)) {
          const store = readDraftStore(token);
          if (store.scores[catKey] || store.votes[catKey] || store.rule_keys[catKey]) {
            delete store.scores[catKey];
            delete store.votes[catKey];
            delete store.rule_keys[catKey];
            writeDraftStore(token, store);
          }
          setScoreDrafts({});
          setVoteDraft([]);
          initializedRef.current = true;
          return;
        }

        const curRuleKey = cat ? ruleScaleKey(cat.effective_rule) : "";
        const validIds = new Set((cat?.participants ?? []).map((p) => p.id));
        if (!silent || !initializedRef.current) {
          const saved = readDraftStore(token);
          if (cat && saved.rule_keys[catKey] && saved.rule_keys[catKey] !== curRuleKey) {
            saved.scores[catKey] = {};
            saved.votes[catKey] = [];
            saved.rule_keys[catKey] = curRuleKey;
            writeDraftStore(token, saved);
            setScoreDrafts({});
            setVoteDraft([]);
            setTouched({});
            showToast("评分规则已变更，已清空旧规则草稿，请重新填写", "info");
            initializedRef.current = true;
            return;
          }
          const sc = pruneScoresDraft(saved.scores[catKey] ?? {}, validIds);
          const vt = pruneVotesDraft(saved.votes[catKey] ?? [], validIds);
          if (sc.changed || vt.changed || (cat && !saved.rule_keys[catKey])) {
            saved.scores[catKey] = sc.pruned;
            saved.votes[catKey] = vt.pruned;
            if (cat) saved.rule_keys[catKey] = curRuleKey;
            writeDraftStore(token, saved);
          }
          setScoreDrafts(sc.pruned);
          setVoteDraft(vt.pruned);
          initializedRef.current = true;
        } else if (cat) {
          const store = readDraftStore(token);
          if (store.rule_keys[catKey] && store.rule_keys[catKey] !== curRuleKey) {
            store.scores[catKey] = {};
            store.votes[catKey] = [];
            store.rule_keys[catKey] = curRuleKey;
            writeDraftStore(token, store);
            setScoreDrafts({});
            setVoteDraft([]);
            setTouched({});
            showToast("评分规则已变更，已清空旧规则草稿，请重新填写", "info");
            return;
          }
          let storeDirty = false;
          if (!store.rule_keys[catKey]) {
            store.rule_keys[catKey] = curRuleKey;
            storeDirty = true;
          }
          setScoreDrafts((prev) => {
            const sc = pruneScoresDraft(prev, validIds);
            if (sc.changed) {
              store.scores[catKey] = sc.pruned;
              storeDirty = true;
            }
            return sc.changed ? sc.pruned : prev;
          });
          setVoteDraft((prev) => {
            const vt = pruneVotesDraft(prev, validIds);
            if (vt.changed) {
              store.votes[catKey] = vt.pruned;
              storeDirty = true;
            }
            return vt.changed ? vt.pruned : prev;
          });
          if (storeDirty) {
            writeDraftStore(token, store);
          }
        }
      } catch (err) {
        if (!silent) {
          setError(err instanceof ApiError ? err.message : "加载评分数据失败");
        }
      } finally {
        if (!silent) {
          setLoading(false);
        }
      }
    },
    [token, catIdNum, showToast],
  );

  useEffect(() => {
    initializedRef.current = false;
    setLoading(true);
    void load(false);
  }, [load]);

  useEffect(() => {
    const onFocus = () => {
      if (document.visibilityState === "visible") {
        void load(true);
      }
    };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, [load]);

  const category = useMemo(
    () => data?.categories.find((c) => c.id === catIdNum) ?? null,
    [data, catIdNum],
  );

  const validParticipantIds = useMemo(
    () => new Set((category?.participants ?? []).map((p) => p.id)),
    [category],
  );

  const isSubmitted = Boolean(data?.submitted_categories.includes(catIdNum));
  const isVoteMode = category?.effective_rule.mode === "vote";
  const voteQuotaInvalid = Boolean(
    category &&
      isVoteMode &&
      category.participants.length > 0 &&
      category.effective_rule.vote_select_count > category.participants.length,
  );

  const fieldErrors = useMemo(() => {
    if (!category || isVoteMode || isSubmitted) return {};
    const errs: Record<string, string> = {};
    for (const p of category.participants) {
      const key = String(p.id);
      const err = validateScoreDraft(
        scoreDrafts[key] ?? "",
        p.id,
        scoreDrafts,
        validParticipantIds,
        category.effective_rule,
      );
      if (err) errs[key] = err;
    }
    return errs;
  }, [category, isVoteMode, isSubmitted, scoreDrafts, validParticipantIds]);

  const canSubmit = useMemo(() => {
    if (!data || !category || isSubmitted || !data.allow_scoring) return false;
    if (category.participants.length === 0) return false;
    if (voteQuotaInvalid) return false;
    if (isVoteMode) {
      const validVotes = voteDraft.filter((id) => validParticipantIds.has(id));
      return validVotes.length === category.effective_rule.vote_select_count;
    }
    return Object.keys(fieldErrors).length === 0;
  }, [data, category, isSubmitted, isVoteMode, voteQuotaInvalid, voteDraft, validParticipantIds, fieldErrors]);

  const categorySnapshotSig = useMemo(() => {
    if (!category || !data) return "";
    return JSON.stringify({
      allow_scoring: data.allow_scoring,
      is_submitted: isSubmitted,
      version: category.version,
      participants: category.participants.map((p) => ({
        id: p.id,
        name: p.name,
        order: p.order,
        unit: p.unit,
      })),
      rule: category.effective_rule,
    });
  }, [category, data, isSubmitted]);

  useEffect(() => {
    if (!confirmOpen) return;
    if (confirmSigRef.current !== categorySnapshotSig || !canSubmit) {
      setConfirmOpen(false);
      setSubmitAttempted(true);
      showToast("选手名单或评分规则已更新，请重新核对后再提交", "info");
    }
  }, [confirmOpen, categorySnapshotSig, canSubmit, showToast]);

  function updateScoreDraft(participantId: number, value: string) {
    const key = String(participantId);
    const nextCat = { ...scoreDrafts, [key]: value };
    setScoreDrafts(nextCat);
    const store = readDraftStore(token);
    store.scores[String(catIdNum)] = nextCat;
    if (category) store.rule_keys[String(catIdNum)] = ruleScaleKey(category.effective_rule);
    writeDraftStore(token, store);
  }

  function handleBlur(participantId: number) {
    setTouched((prev) => ({ ...prev, [String(participantId)]: true }));
  }

  function toggleVoteParticipant(participantId: number) {
    if (!category || isSubmitted || !data?.allow_scoring) return;
    const exists = voteDraft.includes(participantId);
    if (!exists && voteDraft.length >= category.effective_rule.vote_select_count) {
      showToast(`最多只能选择 ${category.effective_rule.vote_select_count} 名选手`, "info");
      return;
    }
    const next = exists
      ? voteDraft.filter((id) => id !== participantId)
      : [...voteDraft, participantId];
    setVoteDraft(next);
    const store = readDraftStore(token);
    store.votes[String(catIdNum)] = next;
    store.rule_keys[String(catIdNum)] = ruleScaleKey(category.effective_rule);
    writeDraftStore(token, store);
  }

  function handlePreSubmit() {
    setSubmitAttempted(true);
    setSubmitError("");
    if (!canSubmit) {
      if (!data?.allow_scoring) {
        setSubmitError("管理员已暂停评分通道");
        return;
      }
      if (isVoteMode && category) {
        setSubmitError(`请选择 ${category.effective_rule.vote_select_count} 名选手后再提交`);
      } else {
        setSubmitError("请检查标红选手的分数是否填写完整并符合规则");
      }
      return;
    }
    confirmSigRef.current = categorySnapshotSig;
    setConfirmOpen(true);
  }

  async function handleConfirmSubmit() {
    if (!category || !data || !canSubmit) {
      setConfirmOpen(false);
      setSubmitAttempted(true);
      setSubmitError("当前状态已变化或填写不完整，请重新检查后再提交");
      return;
    }
    setSubmitting(true);
    setSubmitError("");
    try {
      if (isVoteMode) {
        const validVotes = voteDraft.filter((id) => validParticipantIds.has(id));
        if (validVotes.length !== category.effective_rule.vote_select_count) {
          setConfirmOpen(false);
          setSubmitAttempted(true);
          setSubmitError(`请选择 ${category.effective_rule.vote_select_count} 名有效选手后再提交`);
          return;
        }
        await api.submitJudgeVotes(token, category.id, validVotes, category.version);
      } else {
        const scores: Array<{ participant_id: number; score: number }> = [];
        for (const p of category.participants) {
          const raw = (scoreDrafts[String(p.id)] ?? "").trim();
          const cents = parseHundredths(raw);
          const fieldErr = validateScoreDraft(
            raw,
            p.id,
            scoreDrafts,
            validParticipantIds,
            category.effective_rule,
          );
          if (!raw || cents === null || fieldErr) {
            setConfirmOpen(false);
            setSubmitAttempted(true);
            setSubmitError(fieldErr || "请为全部选手填写有效分数后再提交");
            return;
          }
          scores.push({
            participant_id: p.id,
            score: cents / 100,
          });
        }
        await api.submitJudgeScores(token, category.id, scores, category.version);
      }

      // Clear local draft for this category after successful server persistence.
      const draft = readDraftStore(token);
      delete draft.scores[String(catIdNum)];
      delete draft.votes[String(catIdNum)];
      delete draft.rule_keys[String(catIdNum)];
      writeDraftStore(token, draft);

      setConfirmOpen(false);
      showToast("提交成功", "success");
      navigate(`/judge/${token}`);
    } catch (err) {
      setConfirmOpen(false);
      if (err instanceof ApiError && err.status === 409 && err.data.code === "RULE_OR_ROSTER_CHANGED") {
        setSubmitError(err.message);
        showToast("评分规则或选手名单已更新，已自动刷新，请重新核对后再提交", "info");
        void load(true);
      } else {
        setSubmitError(err instanceof ApiError ? err.message : "提交失败，请重试");
      }
    } finally {
      setSubmitting(false);
    }
  }

  if (loading) {
    return (
      <Container size="2" p="6">
        <Card size="4">
          <Flex direction="column" align="center" gap="3" py="6">
            <Spinner size="3" />
            <Text size="2" color="gray">
              正在加载评分表...
            </Text>
          </Flex>
        </Card>
      </Container>
    );
  }

  if (error || !data || !category) {
    return (
      <Container size="1" p="6">
        <Card size="4">
          <Flex direction="column" align="center" gap="3" py="5" style={{ textAlign: "center" }}>
            <AlertCircle size={36} color="var(--red-9)" />
            <Heading size="5">{error ? "访问失败" : "未找到该项目"}</Heading>
            <Text size="2" color="gray">
              {error || "您可能没有权限访问该项目，或该项目已被删除。"}
            </Text>
            <Button asChild variant="soft">
              <Link to={`/judge/${token}`}>返回项目列表</Link>
            </Button>
          </Flex>
        </Card>
      </Container>
    );
  }

  const submittedScores = data.submitted_scores[String(catIdNum)] ?? {};
  const submittedVotes = new Set(data.submitted_votes[String(catIdNum)] ?? []);
  const rule = category.effective_rule;
  const inputMode = rule.score_value_type === "integer" ? "numeric" : "decimal";

  return (
    <Box style={{ minHeight: "100vh", paddingBottom: 48 }}>
      <Container size="3" px="4" py="5">
        <Flex direction="column" gap="4">
          <Card size="2" variant="surface">
            <Flex justify="between" align="center" wrap="wrap" gap="3">
              <Button asChild variant="ghost" color="gray">
                <Link to={`/judge/${token}`}>
                  <ArrowLeft size={16} />
                  返回
                </Link>
              </Button>

              <Flex direction="column" align="center">
                <Heading size="5">{category.name}</Heading>
                {category.description && (
                  <Text size="1" color="gray">
                    {category.description}
                  </Text>
                )}
              </Flex>

              <Flex align="center" gap="2">
                <Badge size="2" variant="soft" radius="full">
                  <UserCheck size={14} />
                  {data.judge.name}
                </Badge>
                <AppearanceToggle />
              </Flex>
            </Flex>
          </Card>

          {isSubmitted ? (
            <Callout.Root color="green" size="2">
              <Callout.Icon>
                <CheckCircle2 size={16} />
              </Callout.Icon>
              <Callout.Text>
                您已完成「{category.name}」的{isVoteMode ? "投票" : "评分"}，以下为服务端保存的最终记录（不可修改）。
              </Callout.Text>
            </Callout.Root>
          ) : (
            <Callout.Root color={data.allow_scoring ? "blue" : "amber"} size="2">
              <Callout.Icon>
                {data.allow_scoring ? <Info size={16} /> : <Lock size={16} />}
              </Callout.Icon>
              <Flex justify="between" align="center" wrap="wrap" gap="2" width="100%">
                <Callout.Text>
                  {data.allow_scoring
                    ? category.rule_text
                    : "评分通道当前已关闭，暂时无法提交。"}
                </Callout.Text>
                {isVoteMode && (
                  <Badge variant="solid" size="2" className="tabular-nums">
                    已选 {voteDraft.length} / {rule.vote_select_count}
                  </Badge>
                )}
              </Flex>
            </Callout.Root>
          )}

          {!isSubmitted && voteQuotaInvalid && (
            <Callout.Root color="amber" size="2">
              <Callout.Icon>
                <AlertCircle size={16} />
              </Callout.Icon>
              <Callout.Text>
                当前投票规则要求选择 {rule.vote_select_count} 名选手，但该类别仅有{" "}
                {category.participants.length} 名选手，暂无法提交，请联系管理员调整投票人数。
              </Callout.Text>
            </Callout.Root>
          )}

          {category.participants.length === 0 ? (
            <Card size="4">
              <Flex direction="column" align="center" gap="2" py="6">
                <Text size="3" weight="medium">
                  该项目暂无参赛选手
                </Text>
                <Button asChild variant="soft" mt="2">
                  <Link to={`/judge/${token}`}>返回项目列表</Link>
                </Button>
              </Flex>
            </Card>
          ) : (
            <Card size="2" variant="surface">
              <div
                className="table-scroll-region"
                role="region"
                tabIndex={0}
                aria-label={`${category.name} 选手列表`}
              >
                <Table.Root variant="surface" size="3" className="sticky-header-table">
                  <Table.Header>
                    <Table.Row>
                      <Table.ColumnHeaderCell width="72px">序号</Table.ColumnHeaderCell>
                      <Table.ColumnHeaderCell>选手信息</Table.ColumnHeaderCell>
                      <Table.ColumnHeaderCell width="180px" align="right">
                        {isVoteMode ? "投票选择" : "打分"}
                      </Table.ColumnHeaderCell>
                    </Table.Row>
                  </Table.Header>
                  <Table.Body>
                    {category.participants.map((p) => {
                      const pKey = String(p.id);
                      const showErr =
                        !isSubmitted &&
                        !isVoteMode &&
                        (touched[pKey] || submitAttempted) &&
                        Boolean(fieldErrors[pKey]);
                      const errId = `score-err-${p.id}`;
                      const checked = isSubmitted
                        ? submittedVotes.has(p.id)
                        : voteDraft.includes(p.id);
                      const quotaReached =
                        !isSubmitted &&
                        isVoteMode &&
                        !checked &&
                        voteDraft.length >= rule.vote_select_count;

                      return (
                        <Table.Row
                          key={p.id}
                          className={!isSubmitted && isVoteMode ? "vote-row-interactive" : undefined}
                          data-disabled={quotaReached || !data.allow_scoring ? "true" : "false"}
                          onClick={() => {
                            if (!isSubmitted && isVoteMode) {
                              toggleVoteParticipant(p.id);
                            }
                          }}
                        >
                          <Table.RowHeaderCell>
                            <Badge variant="soft" radius="full" className="tabular-nums">
                              {p.order}
                            </Badge>
                          </Table.RowHeaderCell>
                          <Table.Cell>
                            <Flex direction="column" gap="1">
                              <Flex align="center" gap="2" wrap="wrap">
                                <Text weight="bold" size="3">
                                  {p.name}
                                </Text>
                                {p.unit && (
                                  <Badge variant="soft" color="gray" size="1">
                                    {p.unit}
                                  </Badge>
                                )}
                              </Flex>
                              {p.description && (
                                <Text size="1" color="gray">
                                  {p.description}
                                </Text>
                              )}
                            </Flex>
                          </Table.Cell>
                          <Table.Cell align="right">
                            {isSubmitted ? (
                              isVoteMode ? (
                                checked ? (
                                  <Badge color="green" variant="soft" size="2">
                                    ✓ 已投该选手
                                  </Badge>
                                ) : (
                                  <Text size="2" color="gray">
                                    未选
                                  </Text>
                                )
                              ) : (
                                <Badge color="green" variant="soft" size="3" className="tabular-nums">
                                  {submittedScores[pKey] ?? "-"} 分
                                </Badge>
                              )
                            ) : isVoteMode ? (
                              <Flex justify="end" align="center" gap="2">
                                <Checkbox
                                  size="3"
                                  checked={checked}
                                  disabled={!data.allow_scoring || quotaReached}
                                  onClick={(e) => e.stopPropagation()}
                                  onCheckedChange={() => toggleVoteParticipant(p.id)}
                                  aria-label={`选择 ${p.name}`}
                                />
                              </Flex>
                            ) : (
                              <Flex direction="column" align="end" gap="1">
                                <TextField.Root
                                  size="2"
                                  inputMode={inputMode}
                                  value={scoreDrafts[pKey] ?? ""}
                                  disabled={!data.allow_scoring}
                                  placeholder={`${rule.score_min}–${rule.score_max}`}
                                  aria-label={`${p.name} 分数`}
                                  aria-invalid={showErr ? "true" : "false"}
                                  aria-describedby={showErr ? errId : undefined}
                                  color={showErr ? "red" : undefined}
                                  style={{ width: 128 }}
                                  className="tabular-nums"
                                  onChange={(e) => updateScoreDraft(p.id, e.target.value)}
                                  onBlur={() => handleBlur(p.id)}
                                >
                                  <TextField.Slot side="right">
                                    <Text size="1" color="gray">
                                      分
                                    </Text>
                                  </TextField.Slot>
                                </TextField.Root>
                                {showErr && (
                                  <Text id={errId} size="1" color="red">
                                    {fieldErrors[pKey]}
                                  </Text>
                                )}
                              </Flex>
                            )}
                          </Table.Cell>
                        </Table.Row>
                      );
                    })}
                  </Table.Body>
                </Table.Root>
              </div>
            </Card>
          )}

          {submitError && (
            <Callout.Root color="red" size="2">
              <Callout.Icon>
                <AlertCircle size={16} />
              </Callout.Icon>
              <Callout.Text>{submitError}</Callout.Text>
            </Callout.Root>
          )}

          {!isSubmitted && category.participants.length > 0 && (
            <Flex justify="center" gap="3" pt="2">
              <Button
                size="3"
                disabled={!data.allow_scoring || submitting}
                onClick={handlePreSubmit}
              >
                <Send size={16} />
                {isVoteMode ? "确认并提交投票" : "确认并提交评分"}
              </Button>
            </Flex>
          )}
        </Flex>
      </Container>

      <AlertDialog.Root open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialog.Content maxWidth="480px">
          <AlertDialog.Title>
            确认提交「{category.name}」{isVoteMode ? "投票" : "评分"}？
          </AlertDialog.Title>
          <AlertDialog.Description size="2" color="gray">
            提交后将不可自行修改。请核对以下内容：
          </AlertDialog.Description>

          <Box mt="3" style={{ maxHeight: 260, overflowY: "auto" }}>
            <Table.Root size="1" variant="surface">
              <Table.Body>
                {isVoteMode
                  ? category.participants
                      .filter((p) => voteDraft.includes(p.id))
                      .map((p) => (
                        <Table.Row key={p.id}>
                          <Table.Cell className="tabular-nums">{p.order}号</Table.Cell>
                          <Table.Cell>{p.name}</Table.Cell>
                          <Table.Cell align="right">
                            <Badge color="green" variant="soft">
                              已选
                            </Badge>
                          </Table.Cell>
                        </Table.Row>
                      ))
                  : category.participants.map((p) => (
                      <Table.Row key={p.id}>
                        <Table.Cell className="tabular-nums">{p.order}号</Table.Cell>
                        <Table.Cell>{p.name}</Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          <Text weight="bold">{scoreDrafts[String(p.id)]} 分</Text>
                        </Table.Cell>
                      </Table.Row>
                    ))}
              </Table.Body>
            </Table.Root>
          </Box>

          <Flex gap="3" mt="4" justify="end">
            <AlertDialog.Cancel>
              <Button variant="soft" color="gray" disabled={submitting}>
                返回检查
              </Button>
            </AlertDialog.Cancel>
            <Button
              variant="solid"
              disabled={submitting || !canSubmit}
              onClick={() => void handleConfirmSubmit()}
            >
              {submitting ? "提交中..." : "确认提交"}
            </Button>
          </Flex>
        </AlertDialog.Content>
      </AlertDialog.Root>
    </Box>
  );
}
