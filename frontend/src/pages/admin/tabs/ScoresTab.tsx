import { Fragment, useCallback, useEffect, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Callout,
  Card,
  DropdownMenu,
  Flex,
  Grid,
  Heading,
  IconButton,
  Progress,
  Spinner,
  Switch,
  Table,
  Text,
  Tooltip,
} from "@radix-ui/themes";
import {
  ChevronDown,
  ChevronRight,
  Download,
  Info,
  Radio,
  RefreshCw,
  RotateCcw,
} from "lucide-react";
import { api, ApiError } from "../../../api/client";
import type { CategoryScoreboard, ScoreboardSnapshot } from "../../../api/types";
import { useToast } from "../../../contexts/ToastContext";
import { SortableColumnHeader, type SortDirection } from "../../../components/SortableColumnHeader";
import { DangerConfirmDialog } from "../../../components/DangerConfirmDialog";

interface ScoresTabProps {
  onUnauthorized: () => void;
  onConfigChanged: () => void;
  readOnly?: boolean;
}

type SSEStatus = "connecting" | "connected" | "disconnected";
type SortKey = "rank" | "order" | "score";

interface SortState {
  key: SortKey;
  dir: SortDirection;
}

export function ScoresTab({ onUnauthorized, onConfigChanged, readOnly = false }: ScoresTabProps) {
  const { showToast } = useToast();
  const [snapshot, setSnapshot] = useState<ScoreboardSnapshot | null>(null);
  const [loading, setLoading] = useState(true);
  const [sseStatus, setSSEStatus] = useState<SSEStatus>("connecting");
  const [reconnectToken, setReconnectToken] = useState(0);
  const [togglingScoring, setTogglingScoring] = useState(false);

  const [anonymousExport, setAnonymousExport] = useState(false);
  const [expandedParticipants, setExpandedParticipants] = useState<Record<string, boolean>>({});
  const [sortByCat, setSortByCat] = useState<Record<number, SortState>>({});

  const [resetTarget, setResetTarget] = useState<{
    judgeId: number;
    judgeName: string;
    categoryId: number;
    categoryName: string;
  } | null>(null);
  const [resetting, setResetting] = useState(false);

  const applySnapshot = useCallback((next: ScoreboardSnapshot) => {
    setSnapshot((prev) => {
      if (!prev || next.epoch > prev.epoch) return next;
      if (next.epoch === prev.epoch && next.version > prev.version) return next;
      return prev;
    });
  }, []);

  const fetchSnapshot = useCallback(async () => {
    try {
      const data = await api.getScores();
      applySnapshot(data);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "刷新评分失败", "error");
    } finally {
      setLoading(false);
    }
  }, [applySnapshot, onUnauthorized, showToast]);

  useEffect(() => {
    void fetchSnapshot();
  }, [fetchSnapshot]);

  useEffect(() => {
    if (sseStatus === "connected") return;
    const timer = window.setInterval(() => {
      void fetchSnapshot();
    }, 5000);
    return () => {
      window.clearInterval(timer);
    };
  }, [sseStatus, fetchSnapshot]);

  useEffect(() => {
    let closed = false;
    setSSEStatus("connecting");
    const es = new EventSource("/api/admin/scores/stream", { withCredentials: true });

    es.addEventListener("init", (ev) => {
      if (closed) return;
      try {
        applySnapshot(JSON.parse((ev as MessageEvent).data) as ScoreboardSnapshot);
        setSSEStatus("connected");
        setLoading(false);
      } catch {
        // ignore malformed event
      }
    });

    es.addEventListener("update", (ev) => {
      if (closed) return;
      try {
        applySnapshot(JSON.parse((ev as MessageEvent).data) as ScoreboardSnapshot);
      } catch {
        // ignore
      }
    });

    es.addEventListener("unauthorized", () => {
      if (closed) return;
      closed = true;
      es.close();
      setSSEStatus("disconnected");
      onUnauthorized();
    });

    es.onerror = () => {
      if (closed) return;
      if (es.readyState === EventSource.CLOSED) {
        setSSEStatus("disconnected");
        setLoading(false);
      } else {
        setSSEStatus("connecting");
      }
    };

    return () => {
      closed = true;
      es.close();
    };
  }, [reconnectToken, onUnauthorized, applySnapshot]);

  async function handleToggleAllowScoring(checked: boolean) {
    setTogglingScoring(true);
    try {
      await api.updateAdminConfig({ allow_scoring: checked });
      onConfigChanged();
      showToast(checked ? "已开启评委提交通道" : "已暂停评委提交通道", "success");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "更新评分开关失败", "error");
    } finally {
      setTogglingScoring(false);
    }
  }

  async function handleConfirmReset() {
    if (!resetTarget) return;
    setResetting(true);
    try {
      const res = await api.resetSubmission(resetTarget.judgeId, resetTarget.categoryId);
      showToast(res.message, "success");
      setResetTarget(null);
      await fetchSnapshot();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "退回失败", "error");
    } finally {
      setResetting(false);
    }
  }

  function triggerExport(scope: "all" | "rankings" | "details") {
    const params = new URLSearchParams({ scope });
    if (anonymousExport) params.set("anonymous_judges", "1");
    window.open(`/api/admin/export?${params.toString()}`, "_blank");
  }

  function toggleSort(categoryId: number, key: SortKey) {
    setSortByCat((prev) => {
      const cur = prev[categoryId] ?? { key: "rank", dir: "asc" };
      if (cur.key === key) {
        return {
          ...prev,
          [categoryId]: { key, dir: cur.dir === "asc" ? "desc" : "asc" },
        };
      }
      return {
        ...prev,
        [categoryId]: { key, dir: key === "score" ? "desc" : "asc" },
      };
    });
  }

  function toggleExpand(catId: number, pid: number) {
    const k = `${catId}-${pid}`;
    setExpandedParticipants((prev) => ({ ...prev, [k]: !prev[k] }));
  }

  if (loading && !snapshot) {
    return (
      <Card size="4">
        <Flex direction="column" align="center" gap="3" py="6">
          <Spinner size="3" />
          <Text size="2" color="gray">
            正在连接实时成绩流...
          </Text>
        </Flex>
      </Card>
    );
  }

  const summary = snapshot?.summary;

  return (
    <Flex direction="column" gap="4">
      <Flex justify="between" align="center" wrap="wrap" gap="3">
        <Flex align="center" gap="2" wrap="wrap">
          <Badge
            color={
              sseStatus === "connected"
                ? "green"
                : sseStatus === "connecting"
                  ? "amber"
                  : "red"
            }
            variant="soft"
            size="2"
            radius="full"
          >
            <Radio size={13} />
            {sseStatus === "connected"
              ? "实时推送已连接"
              : sseStatus === "connecting"
                ? snapshot
                  ? "自动刷新中（连接推送...）"
                  : "正在连接推送..."
                : "自动刷新中（推送已断开）"}
          </Badge>
          {sseStatus === "disconnected" && (
            <Button
              size="1"
              variant="soft"
              onClick={() => setReconnectToken((n) => n + 1)}
            >
              重新连接
            </Button>
          )}

          {!readOnly ? (
            <Card size="1" variant="surface" style={{ padding: "4px 12px" }}>
              <Flex align="center" gap="2">
                <Text as="label" size="2" weight="medium">
                  允许评委提交
                </Text>
                <Switch
                  size="1"
                  checked={summary?.allow_scoring ?? true}
                  disabled={togglingScoring}
                  onCheckedChange={(c) => void handleToggleAllowScoring(c)}
                />
              </Flex>
            </Card>
          ) : (
            <Badge
              color={summary?.allow_scoring ?? true ? "green" : "gray"}
              variant="soft"
              size="2"
            >
              {summary?.allow_scoring ?? true ? "评分通道开启中" : "评分通道已暂停"}
            </Badge>
          )}
        </Flex>

        <Flex align="center" gap="2" wrap="wrap">
          <Button
            variant="soft"
            color="gray"
            size="2"
            onClick={() => void fetchSnapshot()}
          >
            <RefreshCw size={14} />
            手动刷新
          </Button>

          <DropdownMenu.Root>
            <DropdownMenu.Trigger>
              <Button size="2">
                <Download size={14} />
                导出 Excel 报表
                <ChevronDown size={14} />
              </Button>
            </DropdownMenu.Trigger>
            <DropdownMenu.Content>
              <DropdownMenu.Item onClick={() => triggerExport("all")}>
                完整报表（汇总 + 排名 + 明细）
              </DropdownMenu.Item>
              <DropdownMenu.Item onClick={() => triggerExport("rankings")}>
                仅导出排名统计
              </DropdownMenu.Item>
              <DropdownMenu.Item onClick={() => triggerExport("details")}>
                仅导出评分明细
              </DropdownMenu.Item>
              <DropdownMenu.Separator />
              <DropdownMenu.CheckboxItem
                checked={anonymousExport}
                onCheckedChange={setAnonymousExport}
              >
                明细中匿名评委姓名（评委1..N）
              </DropdownMenu.CheckboxItem>
            </DropdownMenu.Content>
          </DropdownMenu.Root>
        </Flex>
      </Flex>

      {summary && (
        <Grid columns={{ initial: "2", sm: "4" }} gap="3">
          <Card size="2" variant="surface">
            <Text size="1" color="gray">
              启用评委 / 总评委
            </Text>
            <Heading size="6" mt="1" className="tabular-nums">
              {summary.active_judges} / {summary.total_judges}
            </Heading>
          </Card>
          <Card size="2" variant="surface">
            <Text size="1" color="gray">
              比赛项目数
            </Text>
            <Heading size="6" mt="1" className="tabular-nums">
              {summary.total_categories}
            </Heading>
          </Card>
          <Card size="2" variant="surface">
            <Text size="1" color="gray">
              参赛选手数
            </Text>
            <Heading size="6" mt="1" className="tabular-nums">
              {summary.total_participants}
            </Heading>
          </Card>
          <Card size="2" variant="surface">
            <Text size="1" color="gray">
              总提交进度
            </Text>
            <Heading size="6" mt="1" className="tabular-nums">
              {summary.completed_submissions} / {summary.expected_submissions}
            </Heading>
          </Card>
        </Grid>
      )}

      {!snapshot || snapshot.categories.length === 0 ? (
        <Card size="4">
          <Flex direction="column" align="center" gap="2" py="6">
            <Text size="3" weight="medium">
              暂无比赛项目与成绩数据
            </Text>
            <Text size="2" color="gray">
              {readOnly
                ? "请联系管理员配置比赛项目和评委。"
                : "请先前往「项目与选手」导入选手，并在「评委管理」创建评委。"}
            </Text>
          </Flex>
        </Card>
      ) : (
        snapshot.categories.map((cat) => (
          <CategoryScoreCard
            key={cat.id}
            cat={cat}
            judges={snapshot.judges}
            readOnly={readOnly}
            sortState={sortByCat[cat.id] ?? { key: "rank", dir: "asc" }}
            onSort={(k) => toggleSort(cat.id, k)}
            expandedParticipants={expandedParticipants}
            onToggleExpand={(pid) => toggleExpand(cat.id, pid)}
            onRequestReset={(judgeId, judgeName) =>
              setResetTarget({
                judgeId,
                judgeName,
                categoryId: cat.id,
                categoryName: cat.name,
              })
            }
          />
        ))
      )}

      {!readOnly && (
        <DangerConfirmDialog
          open={Boolean(resetTarget)}
          onOpenChange={(open) => !open && setResetTarget(null)}
          title="退回评委提交？"
          description={
            resetTarget
              ? `将清除「${resetTarget.judgeName}」在「${resetTarget.categoryName}」的已提交记录，评委刷新页面后可重新打分/投票。`
              : ""
          }
          confirmLabel="确认退回"
          loading={resetting}
          onConfirm={() => void handleConfirmReset()}
        />
      )}
    </Flex>
  );
}

function CategoryScoreCard({
  cat,
  judges,
  readOnly,
  sortState,
  onSort,
  expandedParticipants,
  onToggleExpand,
  onRequestReset,
}: {
  cat: CategoryScoreboard;
  judges: ScoreboardSnapshot["judges"];
  readOnly: boolean;
  sortState: SortState;
  onSort: (key: SortKey) => void;
  expandedParticipants: Record<string, boolean>;
  onToggleExpand: (pid: number) => void;
  onRequestReset: (judgeId: number, judgeName: string) => void;
}) {
  const judgeNameById = new Map(judges.map((j) => [j.id, j.name]));

  const sortedScoreRows = [...(cat.score_rankings ?? [])].sort((a, b) => {
    const factor = sortState.dir === "asc" ? 1 : -1;
    if (sortState.key === "order") return factor * (a.participant_order - b.participant_order);
    if (sortState.key === "score") return factor * (a.total - b.total);
    return factor * (a.rank - b.rank);
  });

  const sortedVoteRows = [...(cat.vote_rankings ?? [])].sort((a, b) => {
    const factor = sortState.dir === "asc" ? 1 : -1;
    if (sortState.key === "order") return factor * (a.participant_order - b.participant_order);
    if (sortState.key === "score") return factor * (a.vote_count - b.vote_count);
    return factor * (a.rank - b.rank);
  });

  return (
    <Card size="3" variant="surface">
      <Flex direction="column" gap="4">
        <Flex justify="between" align="start" wrap="wrap" gap="2">
          <Box>
            <Flex align="center" gap="2">
              <Heading size="4">{cat.name}</Heading>
              <Badge color={cat.mode === "vote" ? "cyan" : "indigo"} variant="soft">
                {cat.mode === "vote" ? "投票模式" : "分数模式"}
              </Badge>
            </Flex>
            <Flex align="center" gap="1" mt="1">
              <Info size={13} color="var(--gray-9)" />
              <Text size="1" color="gray">
                {cat.rule_text}
              </Text>
            </Flex>
          </Box>
        </Flex>

        {/* Judge progress overview */}
        {cat.judge_progress.length > 0 && (
          <Box>
            <Text size="2" weight="medium" mb="2" as="div">
              评委提交进度
            </Text>
            <div
              className="table-scroll-region"
              role="region"
              tabIndex={0}
              aria-label={`${cat.name} 评委提交进度`}
            >
              <Table.Root size="1" variant="surface">
                <Table.Header>
                  <Table.Row>
                    <Table.ColumnHeaderCell>评委</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>状态</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell width="220px">完成度</Table.ColumnHeaderCell>
                    {!readOnly && <Table.ColumnHeaderCell align="right">操作</Table.ColumnHeaderCell>}
                  </Table.Row>
                </Table.Header>
                <Table.Body>
                  {cat.judge_progress.map((jp) => (
                    <Table.Row key={jp.judge_id}>
                      <Table.RowHeaderCell>
                        <Text weight="medium">{jp.judge_name}</Text>
                      </Table.RowHeaderCell>
                      <Table.Cell>
                        {!jp.judge_active ? (
                          <Badge color="gray" variant="soft">
                            已禁用（历史记录未计入）
                          </Badge>
                        ) : !jp.allowed && (jp.submitted || jp.completed_count > 0 || jp.has_records) ? (
                          <Badge color="orange" variant="soft">
                            已提交（已收回授权）
                          </Badge>
                        ) : !jp.allowed ? (
                          <Badge color="gray" variant="soft">
                            未授权参与
                          </Badge>
                        ) : jp.submitted ? (
                          <Badge color="green" variant="soft">
                            已提交
                          </Badge>
                        ) : jp.completed_count > 0 ? (
                          <Badge color="amber" variant="soft">
                            部分提交
                          </Badge>
                        ) : (
                          <Badge color="amber" variant="soft">
                            待提交
                          </Badge>
                        )}
                      </Table.Cell>
                      <Table.Cell>
                        {jp.allowed || jp.submitted || jp.completed_count > 0 || jp.has_records ? (
                          <Flex align="center" gap="2">
                            <Progress value={jp.percent} size="1" style={{ flex: 1 }} />
                            <Text size="1" color="gray" className="tabular-nums">
                              {jp.completed_count}/{jp.total_count}
                            </Text>
                          </Flex>
                        ) : (
                          <Text size="1" color="gray">
                            -
                          </Text>
                        )}
                      </Table.Cell>
                      {!readOnly && (
                        <Table.Cell align="right">
                          {(jp.submitted || jp.completed_count > 0 || jp.has_records) && (
                            <Tooltip content="退回该评委在本项目的提交，允许其重新评分">
                              <Button
                                size="1"
                                variant="ghost"
                                color="red"
                                onClick={() => onRequestReset(jp.judge_id, jp.judge_name)}
                              >
                                <RotateCcw size={12} />
                                退回重评
                              </Button>
                            </Tooltip>
                          )}
                        </Table.Cell>
                      )}
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Root>
            </div>
          </Box>
        )}

        {/* Rankings table */}
        {cat.participants.length === 0 ? (
          <Callout.Root size="1" color="gray">
            <Callout.Text>该类别暂无选手。</Callout.Text>
          </Callout.Root>
        ) : cat.mode === "vote" ? (
          <div
            className="table-scroll-region"
            role="region"
            tabIndex={0}
            aria-label={`${cat.name} 投票排名`}
          >
            <Table.Root size="2" variant="surface" className="sticky-header-table">
              <Table.Header>
                <Table.Row>
                  <SortableColumnHeader
                    label="排名"
                    active={sortState.key === "rank"}
                    direction={sortState.dir}
                    onSort={() => onSort("rank")}
                  />
                  <SortableColumnHeader
                    label="序号"
                    active={sortState.key === "order"}
                    direction={sortState.dir}
                    onSort={() => onSort("order")}
                  />
                  <Table.ColumnHeaderCell>选手</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>后台备注</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>单位/学院</Table.ColumnHeaderCell>
                  <SortableColumnHeader
                    label="票数"
                    active={sortState.key === "score"}
                    direction={sortState.dir}
                    onSort={() => onSort("score")}
                    align="right"
                  />
                  <Table.ColumnHeaderCell align="right">得票率</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>投票评委</Table.ColumnHeaderCell>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {sortedVoteRows.map((row) => (
                  <Table.Row key={row.participant_id}>
                    <Table.RowHeaderCell>
                      <RankBadge rank={row.rank} />
                    </Table.RowHeaderCell>
                    <Table.Cell className="tabular-nums">{row.participant_order}</Table.Cell>
                    <Table.Cell>
                      <Text weight="bold">{row.participant_name}</Text>
                    </Table.Cell>
                    <Table.Cell>
                      {row.remark ? (
                        <Badge color="indigo" variant="soft">
                          {row.remark}
                        </Badge>
                      ) : (
                        "-"
                      )}
                    </Table.Cell>
                    <Table.Cell>{row.unit || "-"}</Table.Cell>
                    <Table.Cell align="right" className="tabular-nums">
                      <Text weight="bold" color="indigo">
                        {row.vote_count}
                      </Text>
                    </Table.Cell>
                    <Table.Cell align="right" className="tabular-nums">
                      {row.vote_rate}
                    </Table.Cell>
                    <Table.Cell>
                      <Flex gap="1" wrap="wrap">
                        {row.voted_judge_ids.length === 0 ? (
                          <Text size="1" color="gray">
                            暂无
                          </Text>
                        ) : (
                          row.voted_judge_ids.map((jid) => (
                            <Badge key={jid} size="1" variant="soft">
                              {judgeNameById.get(jid) ?? `评委#${jid}`}
                            </Badge>
                          ))
                        )}
                      </Flex>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Root>
          </div>
        ) : sortedScoreRows.length === 0 ? (
          <Flex direction="column" gap="3">
            <Callout.Root size="1" color="gray">
              <Callout.Text>尚无评委提交分数，实时排名将在首份评分提交后显示。</Callout.Text>
            </Callout.Root>
            <div
              className="table-scroll-region"
              role="region"
              tabIndex={0}
              aria-label={`${cat.name} 选手名单`}
            >
              <Table.Root size="1" variant="surface">
                <Table.Header>
                  <Table.Row>
                    <Table.ColumnHeaderCell width="72px">序号</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>选手</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>后台备注</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>单位/学院</Table.ColumnHeaderCell>
                  </Table.Row>
                </Table.Header>
                <Table.Body>
                  {cat.participants.map((p) => (
                    <Table.Row key={p.id}>
                      <Table.RowHeaderCell className="tabular-nums">{p.order}</Table.RowHeaderCell>
                      <Table.Cell>
                        <Text weight="medium">{p.name}</Text>
                      </Table.Cell>
                      <Table.Cell>
                        {p.remark ? (
                          <Badge color="indigo" variant="soft">
                            {p.remark}
                          </Badge>
                        ) : (
                          "-"
                        )}
                      </Table.Cell>
                      <Table.Cell>{p.unit || "-"}</Table.Cell>
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Root>
            </div>
          </Flex>
        ) : (
          <div
            className="table-scroll-region"
            role="region"
            tabIndex={0}
            aria-label={`${cat.name} 成绩排名`}
          >
            <Table.Root size="2" variant="surface" className="sticky-header-table">
              <Table.Header>
                <Table.Row>
                  <Table.ColumnHeaderCell width="36px" />
                  <SortableColumnHeader
                    label="排名"
                    active={sortState.key === "rank"}
                    direction={sortState.dir}
                    onSort={() => onSort("rank")}
                  />
                  <SortableColumnHeader
                    label="序号"
                    active={sortState.key === "order"}
                    direction={sortState.dir}
                    onSort={() => onSort("order")}
                  />
                  <Table.ColumnHeaderCell>选手</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>后台备注</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>单位/学院</Table.ColumnHeaderCell>
                  <SortableColumnHeader
                    label="统计总分"
                    active={sortState.key === "score"}
                    direction={sortState.dir}
                    onSort={() => onSort("score")}
                    align="right"
                  />
                  <Table.ColumnHeaderCell align="right">统计均分</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell align="right">原始总分</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell align="right">去掉最低</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell align="right">去掉最高</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell align="right">计分/总数</Table.ColumnHeaderCell>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {sortedScoreRows.map((row) => {
                  const isExpanded = Boolean(expandedParticipants[`${cat.id}-${row.participant_id}`]);
                  return (
                    <Fragment key={row.participant_id}>
                      <Table.Row>
                        <Table.Cell>
                          <IconButton
                            size="1"
                            variant="ghost"
                            color="gray"
                            aria-label={`展开 ${row.participant_name} 各评委打分`}
                            aria-expanded={isExpanded}
                            onClick={() => onToggleExpand(row.participant_id)}
                          >
                            {isExpanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                          </IconButton>
                        </Table.Cell>
                        <Table.RowHeaderCell>
                          <RankBadge rank={row.rank} />
                        </Table.RowHeaderCell>
                        <Table.Cell className="tabular-nums">{row.participant_order}</Table.Cell>
                        <Table.Cell>
                          <Text weight="bold">{row.participant_name}</Text>
                        </Table.Cell>
                        <Table.Cell>
                          {row.remark ? (
                            <Badge color="indigo" variant="soft">
                              {row.remark}
                            </Badge>
                          ) : (
                            "-"
                          )}
                        </Table.Cell>
                        <Table.Cell>{row.unit || "-"}</Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          <Text weight="bold" color="indigo">
                            {row.total}
                          </Text>
                        </Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          {row.average}
                        </Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          {row.raw_total}
                        </Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          {row.dropped_lows.length > 0 ? row.dropped_lows.join("、") : "-"}
                        </Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          {row.dropped_highs.length > 0 ? row.dropped_highs.join("、") : "-"}
                        </Table.Cell>
                        <Table.Cell align="right" className="tabular-nums">
                          {row.effective_count}/{row.count}
                        </Table.Cell>
                      </Table.Row>
                      {isExpanded && (
                        <Table.Row>
                          <Table.Cell colSpan={12} style={{ background: "var(--gray-a2)" }}>
                            <Flex gap="2" wrap="wrap" align="center" py="1">
                              <Text size="1" color="gray" weight="medium">
                                各评委打分明细：
                              </Text>
                              {Object.entries(row.judge_scores).map(([jidStr, score]) => (
                                <Badge key={jidStr} variant="surface" className="tabular-nums">
                                  {judgeNameById.get(Number(jidStr)) ?? `评委#${jidStr}`}：{score} 分
                                </Badge>
                              ))}
                            </Flex>
                          </Table.Cell>
                        </Table.Row>
                      )}
                    </Fragment>
                  );
                })}
              </Table.Body>
            </Table.Root>
          </div>
        )}
      </Flex>
    </Card>
  );
}

function RankBadge({ rank }: { rank: number }) {
  const color = rank === 1 ? "amber" : rank === 2 ? "gray" : rank === 3 ? "orange" : "gray";
  const variant = rank <= 3 ? "solid" : "soft";
  return (
    <Badge color={color} variant={variant} radius="full" className="tabular-nums">
      {rank}
    </Badge>
  );
}
