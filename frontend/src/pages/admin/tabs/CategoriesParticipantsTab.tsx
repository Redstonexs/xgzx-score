import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Callout,
  Card,
  Dialog,
  Flex,
  Grid,
  Heading,
  IconButton,
  SegmentedControl,
  Select,
  Spinner,
  Table,
  Tabs,
  Text,
  TextArea,
  TextField,
} from "@radix-ui/themes";
import {
  Download,
  Edit3,
  FileSpreadsheet,
  Lock,
  Plus,
  Search,
  Trash2,
  Upload,
} from "lucide-react";
import { api, ApiError } from "../../../api/client";
import type { AdminSiteConfig, Category, Participant, ScoringMode } from "../../../api/types";
import { useToast } from "../../../contexts/ToastContext";
import { ScoreRuleFields, type ScoreRuleFormValues } from "../../../components/ScoreRuleFields";
import { SortableColumnHeader, type SortDirection } from "../../../components/SortableColumnHeader";
import { DangerConfirmDialog } from "../../../components/DangerConfirmDialog";

interface Props {
  onUnauthorized: () => void;
}

const zhCollator = new Intl.Collator("zh-CN", { numeric: true, sensitivity: "base" });

export function CategoriesParticipantsTab({ onUnauthorized }: Props) {
  const { showToast } = useToast();
  const [categories, setCategories] = useState<Category[]>([]);
  const [participants, setParticipants] = useState<Participant[]>([]);
  const [adminConfig, setAdminConfig] = useState<AdminSiteConfig | null>(null);
  const [loading, setLoading] = useState(true);

  const [selectedCategoryId, setSelectedCategoryId] = useState<number | "all">("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [sortDir, setSortDir] = useState<SortDirection>("asc");

  // Category modal
  const [catDialogOpen, setCatDialogOpen] = useState(false);
  const [editingCat, setEditingCat] = useState<Category | null>(null);
  const [catName, setCatName] = useState("");
  const [catOrder, setCatOrder] = useState("1");
  const [catDesc, setCatDesc] = useState("");
  const [catMode, setCatMode] = useState<ScoringMode>("default");
  const [catVoteSelect, setCatVoteSelect] = useState("3");
  const [catRuleValues, setCatRuleValues] = useState<ScoreRuleFormValues>({
    score_value_type: "integer",
    score_min: "1",
    score_max: "100",
    allow_duplicate_scores: true,
    exclude_extreme_scores: false,
    exclude_lowest_count: 1,
    exclude_highest_count: 1,
  });
  const [savingCat, setSavingCat] = useState(false);

  // Participant modal
  const [partDialogOpen, setPartDialogOpen] = useState(false);
  const [editingPart, setEditingPart] = useState<Participant | null>(null);
  const [partName, setPartName] = useState("");
  const [partCategoryId, setPartCategoryId] = useState<string>("");
  const [partOrder, setPartOrder] = useState("1");
  const [partUnit, setPartUnit] = useState("");
  const [partDesc, setPartDesc] = useState("");
  const [partRemark, setPartRemark] = useState("");
  const [savingPart, setSavingPart] = useState(false);

  // Import modal
  const [importDialogOpen, setImportDialogOpen] = useState(false);
  const [importTab, setImportTab] = useState<"excel" | "text">("excel");
  const [importFile, setImportFile] = useState<File | null>(null);
  const [importText, setImportText] = useState("");
  const [importing, setImporting] = useState(false);

  // Force delete dialog
  const [deleteConfirm, setDeleteConfirm] = useState<{
    kind: "category" | "participant";
    id: number;
    title: string;
    description: string;
    force: boolean;
  } | null>(null);
  const [deleting, setDeleting] = useState(false);

  const loadAll = useCallback(async () => {
    try {
      const [catRes, partRes, cfgRes] = await Promise.all([
        api.listCategories(),
        api.listParticipants(),
        api.getAdminConfig(),
      ]);
      setCategories(catRes.categories);
      setParticipants(partRes.participants);
      setAdminConfig(cfgRes);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "加载数据失败", "error");
    } finally {
      setLoading(false);
    }
  }, [onUnauthorized, showToast]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  function openCreateCategory() {
    const nextOrder = categories.reduce((m, c) => Math.max(m, c.order), 0) + 1;
    setEditingCat(null);
    setCatName("");
    setCatOrder(String(nextOrder));
    setCatDesc("");
    setCatMode("default");
    setCatVoteSelect(String(adminConfig?.vote_select_count ?? 3));
    setCatRuleValues({
      score_value_type: adminConfig?.score_value_type ?? "integer",
      score_min: String(adminConfig?.score_min ?? 1),
      score_max: String(adminConfig?.score_max ?? 100),
      allow_duplicate_scores: adminConfig?.allow_duplicate_scores ?? true,
      exclude_extreme_scores: adminConfig?.exclude_extreme_scores ?? false,
      exclude_lowest_count: adminConfig?.exclude_lowest_count ?? 1,
      exclude_highest_count: adminConfig?.exclude_highest_count ?? 1,
    });
    setCatDialogOpen(true);
  }

  function openEditCategory(cat: Category) {
    setEditingCat(cat);
    setCatName(cat.name);
    setCatOrder(String(cat.order));
    setCatDesc(cat.description);
    setCatMode(cat.scoring_mode);
    setCatVoteSelect(String(cat.vote_select_count ?? cat.effective_rule.vote_select_count));
    setCatRuleValues({
      score_value_type: cat.score_value_type ?? cat.effective_rule.score_value_type,
      score_min: String(cat.score_min ?? cat.effective_rule.score_min),
      score_max: String(cat.score_max ?? cat.effective_rule.score_max),
      allow_duplicate_scores:
        cat.allow_duplicate_scores ?? cat.effective_rule.allow_duplicate_scores,
      exclude_extreme_scores:
        cat.exclude_extreme_scores ?? cat.effective_rule.exclude_extreme_scores,
      exclude_lowest_count:
        cat.exclude_lowest_count ?? cat.effective_rule.exclude_lowest_count,
      exclude_highest_count:
        cat.exclude_highest_count ?? cat.effective_rule.exclude_highest_count,
    });
    setCatDialogOpen(true);
  }

  async function handleSaveCategory() {
    if (!catName.trim()) {
      showToast("请输入类别名称", "error");
      return;
    }
    const payload: Record<string, unknown> = {
      name: catName.trim(),
      order: parseInt(catOrder, 10) || 1,
      description: catDesc.trim(),
      scoring_mode: catMode,
    };

    if (catMode === "score") {
      const minVal = Number(catRuleValues.score_min);
      const maxVal = Number(catRuleValues.score_max);
      if (!Number.isFinite(minVal) || !Number.isFinite(maxVal) || minVal >= maxVal) {
        showToast("最高分必须大于最低分", "error");
        return;
      }
      payload.score_value_type = catRuleValues.score_value_type;
      payload.score_min = minVal;
      payload.score_max = maxVal;
      payload.allow_duplicate_scores = catRuleValues.allow_duplicate_scores;
      payload.exclude_extreme_scores = catRuleValues.exclude_extreme_scores;
      payload.exclude_lowest_count = catRuleValues.exclude_lowest_count;
      payload.exclude_highest_count = catRuleValues.exclude_highest_count;
    } else if (catMode === "vote") {
      const sel = parseInt(catVoteSelect, 10);
      if (!Number.isFinite(sel) || sel < 1) {
        showToast("投票选择人数至少为 1", "error");
        return;
      }
      payload.vote_select_count = sel;
    }

    setSavingCat(true);
    try {
      if (editingCat) {
        await api.updateCategory(editingCat.id, payload);
        showToast("类别已更新", "success");
      } else {
        await api.createCategory(payload);
        showToast("类别已创建", "success");
      }
      setCatDialogOpen(false);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "保存类别失败", "error");
    } finally {
      setSavingCat(false);
    }
  }

  async function handleDeleteCategoryRequest(cat: Category) {
    try {
      await api.deleteCategory(cat.id, false);
      showToast(`已删除类别「${cat.name}」`, "success");
      if (selectedCategoryId === cat.id) setSelectedCategoryId("all");
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409 && err.data.requires_force) {
        setDeleteConfirm({
          kind: "category",
          id: cat.id,
          title: `确认删除类别「${cat.name}」？`,
          description: `${err.message}。确认后将连同关联选手和评分一并删除。`,
          force: true,
        });
        return;
      }
      showToast(err instanceof ApiError ? err.message : "删除失败", "error");
    }
  }

  function openCreateParticipant() {
    const defaultCatId =
      selectedCategoryId !== "all"
        ? selectedCategoryId
        : categories[0]?.id ?? 0;
    const sameCat = participants.filter((p) => p.category_id === defaultCatId);
    const nextOrder = sameCat.reduce((m, p) => Math.max(m, p.order), 0) + 1;

    setEditingPart(null);
    setPartName("");
    setPartCategoryId(defaultCatId ? String(defaultCatId) : "");
    setPartOrder(String(nextOrder));
    setPartUnit("");
    setPartDesc("");
    setPartRemark("");
    setPartDialogOpen(true);
  }

  function openEditParticipant(p: Participant) {
    setEditingPart(p);
    setPartName(p.name);
    setPartCategoryId(String(p.category_id));
    setPartOrder(String(p.order));
    setPartUnit(p.unit);
    setPartDesc(p.description);
    setPartRemark(p.remark ?? "");
    setPartDialogOpen(true);
  }

  async function handleSaveParticipant() {
    if (!partName.trim()) {
      showToast("请输入选手姓名", "error");
      return;
    }
    const cid = Number(partCategoryId);
    if (!cid) {
      showToast("请先选择或创建所属类别", "error");
      return;
    }

    const payload = {
      name: partName.trim(),
      category_id: cid,
      order: parseInt(partOrder, 10) || 1,
      unit: partUnit.trim(),
      description: partDesc.trim(),
      remark: partRemark.trim(),
    };

    setSavingPart(true);
    try {
      if (editingPart) {
        await api.updateParticipant(editingPart.id, payload);
        showToast("选手信息已更新", "success");
      } else {
        await api.createParticipant(payload);
        showToast("选手已添加", "success");
      }
      setPartDialogOpen(false);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "保存选手失败", "error");
    } finally {
      setSavingPart(false);
    }
  }

  async function handleDeleteParticipantRequest(p: Participant) {
    try {
      await api.deleteParticipant(p.id, false);
      showToast(`已删除选手「${p.name}」`, "success");
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409 && err.data.requires_force) {
        setDeleteConfirm({
          kind: "participant",
          id: p.id,
          title: `确认删除选手「${p.name}」？`,
          description: `${err.message}。确认后将连同关联评分一并删除。`,
          force: true,
        });
        return;
      }
      showToast(err instanceof ApiError ? err.message : "删除失败", "error");
    }
  }

  async function executeForceDelete() {
    if (!deleteConfirm) return;
    setDeleting(true);
    try {
      if (deleteConfirm.kind === "category") {
        await api.deleteCategory(deleteConfirm.id, deleteConfirm.force);
        if (selectedCategoryId === deleteConfirm.id) setSelectedCategoryId("all");
        showToast("类别及关联数据已删除", "success");
      } else {
        await api.deleteParticipant(deleteConfirm.id, deleteConfirm.force);
        showToast("选手及关联数据已删除", "success");
      }
      setDeleteConfirm(null);
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : "删除失败", "error");
    } finally {
      setDeleting(false);
    }
  }

  async function handleImportSubmit() {
    setImporting(true);
    try {
      if (importTab === "excel") {
        if (!importFile) {
          showToast("请先选择 .xlsx 文件", "error");
          return;
        }
        const res = await api.importParticipantsExcel(importFile);
        showToast(res.message, "success");
        setImportFile(null);
      } else {
        const lines = importText
          .split(/\r?\n/)
          .map((l) => l.trim())
          .filter(Boolean);
        if (lines.length === 0) {
          showToast("请输入选手数据", "error");
          return;
        }
        const parsed: Array<{
          category: string;
          name: string;
          order?: number;
          unit?: string;
          description?: string;
          remark?: string;
        }> = [];
        for (let i = 0; i < lines.length; i++) {
          const delim = lines[i].includes("\t") ? "\t" : ",";
          const parts = lines[i].split(delim).map((s) => s.trim());
          if (parts.length < 2 || !parts[0] || !parts[1]) {
            showToast(`第 ${i + 1} 行至少需要「类别」和「选手姓名」`, "error");
            return;
          }
          parsed.push({
            category: parts[0],
            name: parts[1],
            order: parts[2] ? parseInt(parts[2], 10) || undefined : undefined,
            unit: parts[3] || undefined,
            description: parts[4] || undefined,
            remark: parts[5] || undefined,
          });
        }
        const res = await api.importParticipantsJSON(parsed);
        showToast(res.message, "success");
        setImportText("");
      }
      setImportDialogOpen(false);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "导入失败", "error");
    } finally {
      setImporting(false);
    }
  }

  const filteredParticipants = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    const list = participants.filter((p) => {
      if (selectedCategoryId !== "all" && p.category_id !== selectedCategoryId) {
        return false;
      }
      if (!q) return true;
      return (
        p.name.toLowerCase().includes(q) ||
        p.unit.toLowerCase().includes(q) ||
        p.category_name.toLowerCase().includes(q) ||
        p.description.toLowerCase().includes(q) ||
        (p.remark ?? "").toLowerCase().includes(q)
      );
    });
    return [...list].sort((a, b) => {
      const catCmp = zhCollator.compare(a.category_name, b.category_name);
      if (selectedCategoryId === "all" && catCmp !== 0) return catCmp;
      const diff = a.order - b.order;
      return sortDir === "asc" ? diff : -diff;
    });
  }, [participants, selectedCategoryId, searchQuery, sortDir]);

  if (loading) {
    return (
      <Card size="4">
        <Flex direction="column" align="center" gap="3" py="6">
          <Spinner size="3" />
          <Text size="2" color="gray">
            正在加载项目与选手...
          </Text>
        </Flex>
      </Card>
    );
  }

  return (
    <Grid columns={{ initial: "1", md: "300px 1fr" }} gap="4" align="start">
      {/* Left: Categories */}
      <Card size="3" variant="surface">
        <Flex direction="column" gap="3">
          <Flex justify="between" align="center">
            <Heading size="4">比赛类别 ({categories.length})</Heading>
            <Button size="1" onClick={openCreateCategory}>
              <Plus size={14} />
              新建
            </Button>
          </Flex>

          <Flex direction="column" gap="2">
            <Button
              variant={selectedCategoryId === "all" ? "soft" : "ghost"}
              color={selectedCategoryId === "all" ? undefined : "gray"}
              style={{ justifyContent: "space-between" }}
              onClick={() => setSelectedCategoryId("all")}
            >
              <span>全部项目</span>
              <Badge variant="surface" className="tabular-nums">
                {participants.length}
              </Badge>
            </Button>

            {categories.map((cat) => {
              const active = selectedCategoryId === cat.id;
              return (
                <Card
                  key={cat.id}
                  size="1"
                  variant="surface"
                  style={{
                    cursor: "pointer",
                    borderColor: active ? "var(--accent-8)" : undefined,
                    background: active ? "var(--accent-a2)" : undefined,
                  }}
                  onClick={() => setSelectedCategoryId(cat.id)}
                >
                  <Flex direction="column" gap="2">
                    <Flex justify="between" align="center" gap="2">
                      <Text weight="bold" size="2">
                        {cat.order}. {cat.name}
                      </Text>
                      <Badge
                        color={cat.effective_rule.mode === "vote" ? "cyan" : "indigo"}
                        variant="soft"
                        size="1"
                      >
                        {cat.effective_rule.mode === "vote" ? "投票" : "打分"}
                      </Badge>
                    </Flex>
                    <Flex align="center" gap="2" wrap="wrap">
                      <Text size="1" color="gray">
                        {cat.participant_count} 名选手 ·{" "}
                        {cat.scoring_mode === "default" ? "跟随全局" : "自定义规则"}
                      </Text>
                      {cat.effective_rule.mode === "vote" &&
                        cat.participant_count > 0 &&
                        cat.effective_rule.vote_select_count > cat.participant_count && (
                          <Badge color="amber" variant="soft" size="1">
                            投票人数超过选手数
                          </Badge>
                        )}
                    </Flex>
                    <Flex justify="end" gap="1" onClick={(e) => e.stopPropagation()}>
                      <IconButton
                        size="1"
                        variant="ghost"
                        color="gray"
                        aria-label={`编辑类别 ${cat.name}`}
                        onClick={() => openEditCategory(cat)}
                      >
                        <Edit3 size={13} />
                      </IconButton>
                      <IconButton
                        size="1"
                        variant="ghost"
                        color="red"
                        aria-label={`删除类别 ${cat.name}`}
                        onClick={() => void handleDeleteCategoryRequest(cat)}
                      >
                        <Trash2 size={13} />
                      </IconButton>
                    </Flex>
                  </Flex>
                </Card>
              );
            })}
          </Flex>
        </Flex>
      </Card>

      {/* Right: Participants */}
      <Card size="3" variant="surface">
        <Flex direction="column" gap="4">
          <Flex justify="between" align="center" wrap="wrap" gap="3">
            <Box>
              <Heading size="4">
                {selectedCategoryId === "all"
                  ? "全部参赛选手"
                  : categories.find((c) => c.id === selectedCategoryId)?.name ?? "参赛选手"}
              </Heading>
              <Text size="1" color="gray" className="tabular-nums">
                共 {filteredParticipants.length} 名选手
              </Text>
            </Box>

            <Flex gap="2" wrap="wrap">
              <Button variant="soft" color="gray" size="2" onClick={() => setImportDialogOpen(true)}>
                <Upload size={14} />
                批量导入
              </Button>
              <Button
                variant="soft"
                color="gray"
                size="2"
                onClick={() => window.open("/api/admin/participants/export", "_blank")}
              >
                <Download size={14} />
                导出选手
              </Button>
              <Button size="2" onClick={openCreateParticipant}>
                <Plus size={14} />
                添加选手
              </Button>
            </Flex>
          </Flex>

          <TextField.Root
            placeholder="搜索选手姓名、后台备注、单位/学院、简介..."
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
          >
            <TextField.Slot>
              <Search size={15} />
            </TextField.Slot>
          </TextField.Root>

          {filteredParticipants.length === 0 ? (
            <Callout.Root color="gray" size="2">
              <Callout.Text>暂无符合条件的选手，请点击「添加选手」或「批量导入」。</Callout.Text>
            </Callout.Root>
          ) : (
            <div
              className="table-scroll-region"
              role="region"
              tabIndex={0}
              aria-label="参赛选手表"
            >
              <Table.Root size="2" variant="surface" className="sticky-header-table">
                <Table.Header>
                  <Table.Row>
                    <SortableColumnHeader
                      label="序号"
                      active
                      direction={sortDir}
                      onSort={() => setSortDir((d) => (d === "asc" ? "desc" : "asc"))}
                    />
                    <Table.ColumnHeaderCell>姓名</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>所属类别</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>后台备注（仅后台可见）</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>单位/学院</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>简介</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell align="right">操作</Table.ColumnHeaderCell>
                  </Table.Row>
                </Table.Header>
                <Table.Body>
                  {filteredParticipants.map((p) => (
                    <Table.Row key={p.id}>
                      <Table.RowHeaderCell className="tabular-nums">
                        <Badge variant="soft" radius="full">
                          {p.order}
                        </Badge>
                      </Table.RowHeaderCell>
                      <Table.Cell>
                        <Text weight="bold">{p.name}</Text>
                      </Table.Cell>
                      <Table.Cell>
                        <Badge variant="surface">{p.category_name}</Badge>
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
                      <Table.Cell>{p.description || "-"}</Table.Cell>
                      <Table.Cell align="right">
                        <Flex justify="end" gap="2">
                          <IconButton
                            size="1"
                            variant="soft"
                            color="gray"
                            aria-label={`编辑 ${p.name}`}
                            onClick={() => openEditParticipant(p)}
                          >
                            <Edit3 size={13} />
                          </IconButton>
                          <IconButton
                            size="1"
                            variant="soft"
                            color="red"
                            aria-label={`删除 ${p.name}`}
                            onClick={() => void handleDeleteParticipantRequest(p)}
                          >
                            <Trash2 size={13} />
                          </IconButton>
                        </Flex>
                      </Table.Cell>
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Root>
            </div>
          )}
        </Flex>
      </Card>

      {/* Category + Rule Dialog */}
      <Dialog.Root open={catDialogOpen} onOpenChange={setCatDialogOpen}>
        <Dialog.Content maxWidth="540px">
          <Dialog.Title>{editingCat ? "编辑类别与规则" : "新建比赛类别"}</Dialog.Title>
          <Dialog.Description size="2" color="gray">
            配置类别基本信息及该类别专属的评分或投票规则。
          </Dialog.Description>

          <Flex direction="column" gap="3" mt="4">
            <Grid columns={{ initial: "1", sm: "3fr 1fr" }} gap="3">
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  类别名称
                </Text>
                <TextField.Root
                  value={catName}
                  placeholder="例如：才艺展示"
                  onChange={(e) => setCatName(e.target.value)}
                />
              </Flex>
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  排序序号
                </Text>
                <TextField.Root
                  type="number"
                  min={1}
                  value={catOrder}
                  onChange={(e) => setCatOrder(e.target.value)}
                />
              </Flex>
            </Grid>

            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                项目简介（可选）
              </Text>
              <TextField.Root
                value={catDesc}
                placeholder="评委界面展示的简短说明"
                onChange={(e) => setCatDesc(e.target.value)}
              />
            </Flex>

            <Flex direction="column" gap="2">
              <Text size="2" weight="medium">
                评审规则来源
              </Text>
              {editingCat?.has_submissions && (
                <Callout.Root color="amber" size="1">
                  <Callout.Icon>
                    <Lock size={14} />
                  </Callout.Icon>
                  <Callout.Text>
                    该类别已有评委提交记录，评审模式、评分尺度（范围/数值类型/重复限制）与投票名额已锁定，且不可退回「跟随全局默认」（仍可调整极值剔除）。
                  </Callout.Text>
                </Callout.Root>
              )}
              <SegmentedControl.Root
                value={catMode}
                style={
                  editingCat?.has_submissions
                    ? { opacity: 0.75, pointerEvents: "none" }
                    : undefined
                }
                onValueChange={(v) => {
                  if (editingCat?.has_submissions) return;
                  setCatMode(v as ScoringMode);
                }}
              >
                <SegmentedControl.Item value="default">跟随全局默认</SegmentedControl.Item>
                <SegmentedControl.Item value="score">独立分数模式</SegmentedControl.Item>
                <SegmentedControl.Item value="vote">独立投票模式</SegmentedControl.Item>
              </SegmentedControl.Root>
            </Flex>

            {catMode === "score" && (
              <Card size="2" variant="surface">
                <ScoreRuleFields
                  value={catRuleValues}
                  lockScale={Boolean(editingCat?.has_submissions)}
                  onChange={setCatRuleValues}
                />
              </Card>
            )}

            {catMode === "vote" && (
              <Card size="2" variant="surface">
                <Flex direction="column" gap="1">
                  <Text as="label" size="2" weight="medium">
                    每位评委选择人数
                  </Text>
                  <TextField.Root
                    type="number"
                    min={1}
                    disabled={Boolean(editingCat?.has_submissions)}
                    value={catVoteSelect}
                    onChange={(e) => setCatVoteSelect(e.target.value)}
                  />
                  <Text size="1" color="gray">
                    总候选人数自动取该类别实际选手数。
                  </Text>
                </Flex>
              </Card>
            )}
          </Flex>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray" disabled={savingCat}>
                取消
              </Button>
            </Dialog.Close>
            <Button disabled={savingCat} onClick={() => void handleSaveCategory()}>
              {savingCat ? "保存中..." : "保存"}
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      {/* Participant Dialog */}
      <Dialog.Root open={partDialogOpen} onOpenChange={setPartDialogOpen}>
        <Dialog.Content maxWidth="460px">
          <Dialog.Title>{editingPart ? "编辑选手" : "添加选手"}</Dialog.Title>
          <Flex direction="column" gap="3" mt="4">
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                选手姓名
              </Text>
              <TextField.Root
                value={partName}
                placeholder="请输入姓名或团队名称"
                onChange={(e) => setPartName(e.target.value)}
              />
            </Flex>

            <Grid columns="2" gap="3">
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  所属类别
                </Text>
                <Select.Root
                  value={partCategoryId}
                  onValueChange={setPartCategoryId}
                  disabled={Boolean(
                    editingPart &&
                      categories.find((c) => c.id === editingPart.category_id)?.has_submissions,
                  )}
                >
                  <Select.Trigger placeholder="选择类别" />
                  <Select.Content>
                    {categories.map((c) => (
                      <Select.Item key={c.id} value={String(c.id)}>
                        {c.name}
                      </Select.Item>
                    ))}
                  </Select.Content>
                </Select.Root>
                {editingPart &&
                  categories.find((c) => c.id === editingPart.category_id)?.has_submissions && (
                    <Text size="1" color="gray">
                      该类别已有提交记录，无法更改选手所属类别
                    </Text>
                  )}
              </Flex>

              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  出场序号
                </Text>
                <TextField.Root
                  type="number"
                  min={1}
                  value={partOrder}
                  onChange={(e) => setPartOrder(e.target.value)}
                />
              </Flex>
            </Grid>

            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                单位/学院（可选）
              </Text>
              <TextField.Root
                value={partUnit}
                placeholder="例如：计算机学院"
                onChange={(e) => setPartUnit(e.target.value)}
              />
            </Flex>

            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                后台备注（仅后台可见，可选）
              </Text>
              <TextField.Root
                value={partRemark}
                placeholder="例如：真实姓名或内部编号，评委端不可见"
                onChange={(e) => setPartRemark(e.target.value)}
              />
            </Flex>

            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                选手简介（评委可见，可选）
              </Text>
              <TextField.Root
                value={partDesc}
                placeholder="例如：节目名称或作品题目"
                onChange={(e) => setPartDesc(e.target.value)}
              />
            </Flex>
          </Flex>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray" disabled={savingPart}>
                取消
              </Button>
            </Dialog.Close>
            <Button disabled={savingPart} onClick={() => void handleSaveParticipant()}>
              {savingPart ? "保存中..." : "保存"}
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      {/* Unified Import Dialog */}
      <Dialog.Root open={importDialogOpen} onOpenChange={setImportDialogOpen}>
        <Dialog.Content maxWidth="540px">
          <Dialog.Title>批量导入选手</Dialog.Title>
          <Dialog.Description size="2" color="gray">
            支持自动识别常见中英文列名（类别/组别、选手/姓名、序号、单位/学院、简介、后台备注），不存在的类别会自动创建。
          </Dialog.Description>

          <Tabs.Root
            value={importTab}
            onValueChange={(v) => setImportTab(v as "excel" | "text")}
            style={{ marginTop: 12 }}
          >
            <Tabs.List>
              <Tabs.Trigger value="excel">
                <Flex align="center" gap="1">
                  <FileSpreadsheet size={14} />
                  Excel (.xlsx) 导入
                </Flex>
              </Tabs.Trigger>
              <Tabs.Trigger value="text">文本批量粘贴</Tabs.Trigger>
            </Tabs.List>

            <Box pt="3">
              <Tabs.Content value="excel">
                <Flex direction="column" gap="3">
                  <Flex justify="between" align="center" wrap="wrap" gap="2">
                    <Text size="2" color="gray">
                      请上传 .xlsx 表格文件：
                    </Text>
                    <Button
                      variant="soft"
                      size="1"
                      onClick={() => window.open("/api/admin/participants/template", "_blank")}
                    >
                      <Download size={13} />
                      下载导入模板
                    </Button>
                  </Flex>
                  <input
                    type="file"
                    accept=".xlsx"
                    onChange={(e) => setImportFile(e.target.files?.[0] ?? null)}
                  />
                  {importFile && (
                    <Badge variant="soft" color="green">
                      已选文件：{importFile.name}
                    </Badge>
                  )}
                </Flex>
              </Tabs.Content>

              <Tabs.Content value="text">
                <Flex direction="column" gap="2">
                  <Text size="2" color="gray">
                    每行一位选手，支持逗号或 Tab 分隔：<code>类别,选手姓名,序号,单位/学院,简介,后台备注</code>
                  </Text>
                  <TextArea
                    rows={8}
                    value={importText}
                    placeholder={"才艺组,1号选手,1,音乐学院,独唱,张三\n才艺组,2号选手,2,舞蹈学院,民族舞,李四"}
                    onChange={(e) => setImportText(e.target.value)}
                  />
                </Flex>
              </Tabs.Content>
            </Box>
          </Tabs.Root>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray" disabled={importing}>
                取消
              </Button>
            </Dialog.Close>
            <Button disabled={importing} onClick={() => void handleImportSubmit()}>
              {importing ? "导入中..." : "开始导入"}
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      <DangerConfirmDialog
        open={Boolean(deleteConfirm)}
        onOpenChange={(open) => !open && setDeleteConfirm(null)}
        title={deleteConfirm?.title ?? ""}
        description={deleteConfirm?.description ?? ""}
        confirmLabel="确认删除"
        loading={deleting}
        onConfirm={() => void executeForceDelete()}
      />
    </Grid>
  );
}
