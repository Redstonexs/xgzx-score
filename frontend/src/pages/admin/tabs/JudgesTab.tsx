import { useCallback, useEffect, useMemo, useState } from "react";
import {
  Badge,
  Box,
  Button,
  Callout,
  Card,
  Checkbox,
  Dialog,
  Flex,
  Grid,
  Heading,
  IconButton,
  SegmentedControl,
  Spinner,
  Switch,
  Table,
  Text,
  TextArea,
  TextField,
} from "@radix-ui/themes";
import {
  CheckSquare,
  Copy,
  Download,
  Edit3,
  Plus,
  QrCode,
  Search,
  Shield,
  Trash2,
} from "lucide-react";
import { api, ApiError } from "../../../api/client";
import type { Category, Judge } from "../../../api/types";
import { useToast } from "../../../contexts/ToastContext";
import { DangerConfirmDialog } from "../../../components/DangerConfirmDialog";

interface Props {
  onUnauthorized: () => void;
}

const QR_PATTERN_KEY = "xgzx_qr_filename_pattern";

export function JudgesTab({ onUnauthorized }: Props) {
  const { showToast } = useToast();
  const [judges, setJudges] = useState<Judge[]>([]);
  const [categories, setCategories] = useState<Category[]>([]);
  const [loading, setLoading] = useState(true);
  const [searchQuery, setSearchQuery] = useState("");
  const [selectedIds, setSelectedIds] = useState<number[]>([]);

  // Batch create modal
  const [createOpen, setCreateOpen] = useState(false);
  const [createMode, setCreateMode] = useState<"count" | "names">("count");
  const [createCount, setCreateCount] = useState("5");
  const [createPrefix, setCreatePrefix] = useState("评委");
  const [createNamesText, setCreateNamesText] = useState("");
  const [creating, setCreating] = useState(false);

  // Edit judge modal
  const [editOpen, setEditOpen] = useState(false);
  const [editingJudge, setEditingJudge] = useState<Judge | null>(null);
  const [editName, setEditName] = useState("");
  const [editOrder, setEditOrder] = useState("1");
  const [editAllAllowed, setEditAllAllowed] = useState(true);
  const [editAllowedCatIds, setEditAllowedCatIds] = useState<number[]>([]);
  const [savingEdit, setSavingEdit] = useState(false);

  // Batch permissions modal
  const [permOpen, setPermOpen] = useState(false);
  const [permAllAllowed, setPermAllAllowed] = useState(true);
  const [permCatIds, setPermCatIds] = useState<number[]>([]);
  const [savingPerms, setSavingPerms] = useState(false);

  // Single QR preview modal
  const [qrJudge, setQrJudge] = useState<Judge | null>(null);

  // Batch QR ZIP export modal
  const [zipOpen, setZipOpen] = useState(false);
  const [qrPattern, setQrPattern] = useState(
    () => localStorage.getItem(QR_PATTERN_KEY) || "{order}_{judge_name}",
  );

  // Force delete dialog
  const [deleteTarget, setDeleteTarget] = useState<{
    judge: Judge;
    description: string;
    force: boolean;
  } | null>(null);
  const [deleting, setDeleting] = useState(false);

  // Confirm disable dialog (warns about historical score exclusion)
  const [disableConfirm, setDisableConfirm] = useState<{
    judgeIds: number[];
    title: string;
    description: string;
  } | null>(null);
  const [disabling, setDisabling] = useState(false);

  const loadAll = useCallback(async () => {
    try {
      const [jRes, cRes] = await Promise.all([api.listJudges(), api.listCategories()]);
      setJudges(jRes.judges);
      setCategories(cRes.categories);
      setSelectedIds((prev) =>
        prev.filter((id) => jRes.judges.some((j) => j.id === id)),
      );
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "加载评委失败", "error");
    } finally {
      setLoading(false);
    }
  }, [onUnauthorized, showToast]);

  useEffect(() => {
    void loadAll();
  }, [loadAll]);

  const filteredJudges = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return judges;
    return judges.filter(
      (j) =>
        j.name.toLowerCase().includes(q) ||
        j.allowed_category_names.some((n) => n.toLowerCase().includes(q)),
    );
  }, [judges, searchQuery]);

  const allVisibleSelected =
    filteredJudges.length > 0 &&
    filteredJudges.every((j) => selectedIds.includes(j.id));

  function toggleSelectAll() {
    if (allVisibleSelected) {
      const visibleSet = new Set(filteredJudges.map((j) => j.id));
      setSelectedIds((prev) => prev.filter((id) => !visibleSet.has(id)));
    } else {
      const merged = new Set([...selectedIds, ...filteredJudges.map((j) => j.id)]);
      setSelectedIds(Array.from(merged));
    }
  }

  function toggleOne(id: number) {
    setSelectedIds((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id],
    );
  }

  async function handleBatchCreate() {
    setCreating(true);
    try {
      if (createMode === "names") {
        const names = createNamesText
          .split(/\r?\n/)
          .map((s) => s.trim())
          .filter(Boolean);
        if (names.length === 0) {
          showToast("请输入至少一位评委姓名", "error");
          return;
        }
        const res = await api.createJudges({ names });
        showToast(res.message, "success");
        setCreateNamesText("");
      } else {
        const cnt = parseInt(createCount, 10);
        if (!Number.isFinite(cnt) || cnt <= 0 || cnt > 200) {
          showToast("请输入 1–200 之间的生成数量", "error");
          return;
        }
        const res = await api.createJudges({
          count: cnt,
          prefix: createPrefix.trim() || "评委",
        });
        showToast(res.message, "success");
      }
      setCreateOpen(false);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "创建评委失败", "error");
    } finally {
      setCreating(false);
    }
  }

  async function executeUpdateActive(judge: Judge, isActive: boolean) {
    try {
      const res = await api.updateJudge(judge.id, {
        is_active: isActive,
        expected_version: judge.version,
      });
      setJudges((prev) =>
        prev.map((j) => (j.id === judge.id ? res.judge : j)),
      );
      showToast(`${judge.name} 已${isActive ? "启用" : "禁用"}`, "success");
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409) {
        void loadAll();
      }
      showToast(err instanceof ApiError ? err.message : "切换状态失败", "error");
    }
  }

  function handleToggleActive(judge: Judge, isActive: boolean) {
    if (!isActive) {
      setDisableConfirm({
        judgeIds: [judge.id],
        title: `确认禁用评委「${judge.name}」？`,
        description:
          "禁用后，该评委将无法访问评分页面，且其已提交的历史评分与投票将暂停计入实时排名、总进度和导出报表（重新启用后立即恢复计入）。",
      });
      return;
    }
    void executeUpdateActive(judge, true);
  }

  function openEditModal(j: Judge) {
    setEditingJudge(j);
    setEditName(j.name);
    setEditOrder(String(j.order));
    setEditAllAllowed(j.all_categories_allowed);
    setEditAllowedCatIds(j.allowed_category_ids);
    setEditOpen(true);
  }

  async function handleSaveEdit() {
    if (!editingJudge) return;
    if (!editName.trim()) {
      showToast("评委姓名不能为空", "error");
      return;
    }
    const order = parseInt(editOrder, 10);
    if (!Number.isFinite(order) || order <= 0) {
      showToast("序号必须大于 0", "error");
      return;
    }
    const payload: Record<string, unknown> = {};
    if (editName.trim() !== editingJudge.name) {
      payload.name = editName.trim();
    }
    if (order !== editingJudge.order) {
      payload.order = order;
    }
    const previousIds = editingJudge.allowed_category_ids;
    const nextIds = editAllAllowed ? [] : editAllowedCatIds;
    const permsChanged =
      editAllAllowed !== editingJudge.all_categories_allowed ||
      previousIds.length !== nextIds.length ||
      previousIds.some((id) => !nextIds.includes(id));
    if (permsChanged) {
      if (!editAllAllowed && nextIds.length === 0) {
        showToast("请至少选择一个授权项目，或勾选全部项目", "error");
        return;
      }
      payload.all_categories_allowed = editAllAllowed;
      payload.allowed_category_ids = nextIds;
    }
    if (Object.keys(payload).length === 0) {
      setEditOpen(false);
      return;
    }
    setSavingEdit(true);
    try {
      await api.updateJudge(editingJudge.id, {
        ...payload,
        expected_version: editingJudge.version,
      });
      showToast("评委信息已更新", "success");
      setEditOpen(false);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409) {
        void loadAll();
      }
      showToast(err instanceof ApiError ? err.message : "更新评委失败", "error");
    } finally {
      setSavingEdit(false);
    }
  }

  async function handleSaveBatchPermissions() {
    if (!permAllAllowed && permCatIds.length === 0) {
      showToast("请至少选择一个授权项目，或勾选全部项目", "error");
      return;
    }
    setSavingPerms(true);
    try {
      const res = await api.batchJudgePermissions(
        selectedIds,
        permAllAllowed ? [] : permCatIds,
        permAllAllowed,
      );
      showToast(res.message, "success");
      setPermOpen(false);
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "批量授权失败", "error");
    } finally {
      setSavingPerms(false);
    }
  }

  async function executeBatchStatus(judgeIds: number[], isActive: boolean) {
    try {
      const res = await api.batchJudgeStatus(judgeIds, isActive);
      showToast(res.message, "success");
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "批量操作失败", "error");
    }
  }

  function handleBatchStatus(isActive: boolean) {
    if (!isActive) {
      setDisableConfirm({
        judgeIds: [...selectedIds],
        title: `确认批量禁用选中的 ${selectedIds.length} 名评委？`,
        description:
          "禁用后，这些评委将无法访问评分页面，且其已提交的历史评分与投票将暂停计入实时排名、总进度和导出报表（重新启用后恢复计入）。",
      });
      return;
    }
    void executeBatchStatus(selectedIds, true);
  }

  async function executeConfirmDisable() {
    if (!disableConfirm) return;
    setDisabling(true);
    try {
      if (disableConfirm.judgeIds.length === 1) {
        const target = judges.find((j) => j.id === disableConfirm.judgeIds[0]);
        if (target) {
          await executeUpdateActive(target, false);
        }
      } else {
        await executeBatchStatus(disableConfirm.judgeIds, false);
      }
      setDisableConfirm(null);
    } finally {
      setDisabling(false);
    }
  }

  async function handleDeleteRequest(judge: Judge) {
    try {
      await api.deleteJudge(judge.id, false);
      showToast(`评委「${judge.name}」已删除`, "success");
      await loadAll();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409 && err.data.requires_force) {
        setDeleteTarget({
          judge,
          description: `${err.message}。确认后将永久清除该评委及全部关联评分。`,
          force: true,
        });
        return;
      }
      showToast(err instanceof ApiError ? err.message : "删除失败", "error");
    }
  }

  async function executeForceDelete() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deleteJudge(deleteTarget.judge.id, deleteTarget.force);
      showToast(`评委「${deleteTarget.judge.name}」已删除`, "success");
      setDeleteTarget(null);
      await loadAll();
    } catch (err) {
      showToast(err instanceof ApiError ? err.message : "删除失败", "error");
    } finally {
      setDeleting(false);
    }
  }

  async function copyURL(url?: string) {
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
      showToast("评分链接已复制", "success");
    } catch {
      showToast("复制失败，请打开二维码弹窗手动复制", "error");
    }
  }

  function exportAllQRZip() {
    const clean = qrPattern.trim() || "{order}_{judge_name}";
    localStorage.setItem(QR_PATTERN_KEY, clean);
    window.open(
      `/api/admin/judges/qrcodes.zip?pattern=${encodeURIComponent(clean)}`,
      "_blank",
    );
    setZipOpen(false);
  }

  if (loading) {
    return (
      <Card size="4">
        <Flex direction="column" align="center" gap="3" py="6">
          <Spinner size="3" />
          <Text size="2" color="gray">
            正在加载评委列表...
          </Text>
        </Flex>
      </Card>
    );
  }

  return (
    <Flex direction="column" gap="4">
      <Card size="3" variant="surface">
        <Flex direction="column" gap="4">
          <Flex justify="between" align="center" wrap="wrap" gap="3">
            <Box>
              <Heading size="4">评委管理 ({judges.length})</Heading>
              <Text size="1" color="gray">
                管理评委账号、启停状态、项目授权及专属评分二维码（禁用评委将暂停把其成绩计入实时排名）
              </Text>
            </Box>
            <Flex gap="2" wrap="wrap">
              <Button
                variant="soft"
                color="gray"
                disabled={judges.length === 0}
                onClick={() => setZipOpen(true)}
              >
                <Download size={14} />
                批量导出二维码 (ZIP)
              </Button>
              <Button onClick={() => setCreateOpen(true)}>
                <Plus size={14} />
                批量创建评委
              </Button>
            </Flex>
          </Flex>

          <Flex justify="between" align="center" wrap="wrap" gap="3">
            <TextField.Root
              placeholder="搜索评委姓名或授权项目..."
              value={searchQuery}
              style={{ minWidth: 260, flex: 1, maxWidth: 360 }}
              onChange={(e) => setSearchQuery(e.target.value)}
            >
              <TextField.Slot>
                <Search size={15} />
              </TextField.Slot>
            </TextField.Root>

            {selectedIds.length > 0 && (
              <Flex align="center" gap="2" wrap="wrap">
                <Badge variant="soft" size="2" className="tabular-nums">
                  <CheckSquare size={13} />
                  已选 {selectedIds.length} 人
                </Badge>
                <Button size="2" variant="soft" onClick={() => setPermOpen(true)}>
                  <Shield size={14} />
                  批量授权项目
                </Button>
                <Button
                  size="2"
                  variant="soft"
                  color="green"
                  onClick={() => void handleBatchStatus(true)}
                >
                  批量启用
                </Button>
                <Button
                  size="2"
                  variant="soft"
                  color="amber"
                  onClick={() => void handleBatchStatus(false)}
                >
                  批量禁用
                </Button>
                <Button
                  size="2"
                  variant="ghost"
                  color="gray"
                  onClick={() => setSelectedIds([])}
                >
                  清空选择
                </Button>
              </Flex>
            )}
          </Flex>

          {filteredJudges.length === 0 ? (
            <Callout.Root color="gray" size="2">
              <Callout.Text>暂无评委记录，请点击右上角「批量创建评委」。</Callout.Text>
            </Callout.Root>
          ) : (
            <div
              className="table-scroll-region"
              role="region"
              tabIndex={0}
              aria-label="评委管理表"
            >
              <Table.Root size="2" variant="surface" className="sticky-header-table">
                <Table.Header>
                  <Table.Row>
                    <Table.ColumnHeaderCell width="40px">
                      <Checkbox
                        checked={allVisibleSelected}
                        onCheckedChange={toggleSelectAll}
                        aria-label="全选当前评委"
                      />
                    </Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell width="70px">序号</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>评委姓名</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell width="100px">状态</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell>授权项目</Table.ColumnHeaderCell>
                    <Table.ColumnHeaderCell align="right">操作</Table.ColumnHeaderCell>
                  </Table.Row>
                </Table.Header>
                <Table.Body>
                  {filteredJudges.map((j) => (
                    <Table.Row key={j.id}>
                      <Table.Cell>
                        <Checkbox
                          checked={selectedIds.includes(j.id)}
                          onCheckedChange={() => toggleOne(j.id)}
                          aria-label={`选择 ${j.name}`}
                        />
                      </Table.Cell>
                      <Table.RowHeaderCell className="tabular-nums">
                        {j.order}
                      </Table.RowHeaderCell>
                      <Table.Cell>
                        <Text weight="bold">{j.name}</Text>
                      </Table.Cell>
                      <Table.Cell>
                        <Flex align="center" gap="2">
                          <Switch
                            size="1"
                            checked={j.is_active}
                            aria-label={`启用或禁用 ${j.name}`}
                            onCheckedChange={(c) => void handleToggleActive(j, c)}
                          />
                          <Text size="1" color={j.is_active ? "green" : "gray"}>
                            {j.is_active ? "启用" : "禁用"}
                          </Text>
                        </Flex>
                      </Table.Cell>
                      <Table.Cell>
                        {j.all_categories_allowed ? (
                          <Badge variant="soft" color="green">
                            全部项目
                          </Badge>
                        ) : j.allowed_category_names.length === 0 ? (
                          <Badge variant="soft" color="gray">
                            无授权项目
                          </Badge>
                        ) : (
                          <Flex gap="1" wrap="wrap">
                            {j.allowed_category_names.map((n) => (
                              <Badge key={n} variant="surface" size="1">
                                {n}
                              </Badge>
                            ))}
                          </Flex>
                        )}
                      </Table.Cell>
                      <Table.Cell align="right">
                        <Flex justify="end" gap="2">
                          <IconButton
                            size="1"
                            variant="soft"
                            color="gray"
                            aria-label={`查看 ${j.name} 二维码`}
                            onClick={() => setQrJudge(j)}
                          >
                            <QrCode size={13} />
                          </IconButton>
                          <IconButton
                            size="1"
                            variant="soft"
                            color="gray"
                            aria-label={`复制 ${j.name} 链接`}
                            onClick={() => void copyURL(j.scoring_url)}
                          >
                            <Copy size={13} />
                          </IconButton>
                          <IconButton
                            size="1"
                            variant="soft"
                            color="gray"
                            aria-label={`编辑 ${j.name}`}
                            onClick={() => openEditModal(j)}
                          >
                            <Edit3 size={13} />
                          </IconButton>
                          <IconButton
                            size="1"
                            variant="soft"
                            color="red"
                            aria-label={`删除 ${j.name}`}
                            onClick={() => void handleDeleteRequest(j)}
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

      {/* Batch Create Dialog */}
      <Dialog.Root open={createOpen} onOpenChange={setCreateOpen}>
        <Dialog.Content maxWidth="460px">
          <Dialog.Title>批量创建评委</Dialog.Title>
          <Flex direction="column" gap="3" mt="4">
            <SegmentedControl.Root
              value={createMode}
              onValueChange={(v) => setCreateMode(v as "count" | "names")}
            >
              <SegmentedControl.Item value="count">按数量生成</SegmentedControl.Item>
              <SegmentedControl.Item value="names">按姓名列表导入</SegmentedControl.Item>
            </SegmentedControl.Root>

            {createMode === "count" ? (
              <Grid columns="2" gap="3">
                <Flex direction="column" gap="1">
                  <Text as="label" size="2" weight="medium">
                    创建数量
                  </Text>
                  <TextField.Root
                    type="number"
                    min={1}
                    max={200}
                    value={createCount}
                    onChange={(e) => setCreateCount(e.target.value)}
                  />
                </Flex>
                <Flex direction="column" gap="1">
                  <Text as="label" size="2" weight="medium">
                    名称前缀
                  </Text>
                  <TextField.Root
                    value={createPrefix}
                    placeholder="评委"
                    onChange={(e) => setCreatePrefix(e.target.value)}
                  />
                </Flex>
              </Grid>
            ) : (
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  评委姓名（每行一位）
                </Text>
                <TextArea
                  rows={7}
                  value={createNamesText}
                  placeholder={"张教授\n李副教授\n王老师"}
                  onChange={(e) => setCreateNamesText(e.target.value)}
                />
              </Flex>
            )}
          </Flex>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray" disabled={creating}>
                取消
              </Button>
            </Dialog.Close>
            <Button disabled={creating} onClick={() => void handleBatchCreate()}>
              {creating ? "创建中..." : "确认创建"}
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      {/* Edit Judge Dialog */}
      <Dialog.Root open={editOpen} onOpenChange={setEditOpen}>
        <Dialog.Content maxWidth="460px">
          <Dialog.Title>编辑评委</Dialog.Title>
          <Flex direction="column" gap="3" mt="4">
            <Grid columns="1fr 2fr" gap="3">
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  序号
                </Text>
                <TextField.Root
                  type="number"
                  min={1}
                  value={editOrder}
                  onChange={(e) => setEditOrder(e.target.value)}
                />
              </Flex>
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  评委姓名
                </Text>
                <TextField.Root
                  value={editName}
                  onChange={(e) => setEditName(e.target.value)}
                />
              </Flex>
            </Grid>

            <Flex direction="column" gap="2">
              <Text size="2" weight="medium">
                可参与项目
              </Text>
              <Text as="label" size="2">
                <Flex align="center" gap="2">
                  <Checkbox
                    checked={editAllAllowed}
                    onCheckedChange={(c) => setEditAllAllowed(Boolean(c))}
                  />
                  全部项目均可评分/投票
                </Flex>
              </Text>
              {!editAllAllowed && (
                <Card size="1" variant="surface">
                  <Flex direction="column" gap="2">
                    {categories.map((cat) => (
                      <Text key={cat.id} as="label" size="2">
                        <Flex align="center" gap="2">
                          <Checkbox
                            checked={editAllowedCatIds.includes(cat.id)}
                            onCheckedChange={(c) =>
                              setEditAllowedCatIds((prev) =>
                                c
                                  ? [...prev, cat.id]
                                  : prev.filter((id) => id !== cat.id),
                              )
                            }
                          />
                          {cat.name}
                        </Flex>
                      </Text>
                    ))}
                  </Flex>
                </Card>
              )}
            </Flex>
          </Flex>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray" disabled={savingEdit}>
                取消
              </Button>
            </Dialog.Close>
            <Button disabled={savingEdit} onClick={() => void handleSaveEdit()}>
              {savingEdit ? "保存中..." : "保存"}
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      {/* Batch Permissions Dialog */}
      <Dialog.Root open={permOpen} onOpenChange={setPermOpen}>
        <Dialog.Content maxWidth="440px">
          <Dialog.Title>批量设置授权项目 ({selectedIds.length} 名评委)</Dialog.Title>
          <Flex direction="column" gap="3" mt="4">
            <Text as="label" size="2">
              <Flex align="center" gap="2">
                <Checkbox
                  checked={permAllAllowed}
                  onCheckedChange={(c) => setPermAllAllowed(Boolean(c))}
                />
                全部项目均可评分/投票
              </Flex>
            </Text>
            {!permAllAllowed && (
              <Card size="1" variant="surface">
                <Flex direction="column" gap="2">
                  {categories.map((cat) => (
                    <Text key={cat.id} as="label" size="2">
                      <Flex align="center" gap="2">
                        <Checkbox
                          checked={permCatIds.includes(cat.id)}
                          onCheckedChange={(c) =>
                            setPermCatIds((prev) =>
                              c
                                ? [...prev, cat.id]
                                : prev.filter((id) => id !== cat.id),
                            )
                          }
                        />
                        {cat.name}
                      </Flex>
                    </Text>
                  ))}
                </Flex>
              </Card>
            )}
          </Flex>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray" disabled={savingPerms}>
                取消
              </Button>
            </Dialog.Close>
            <Button disabled={savingPerms} onClick={() => void handleSaveBatchPermissions()}>
              {savingPerms ? "保存中..." : "保存授权"}
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      {/* Single QR Modal */}
      <Dialog.Root open={Boolean(qrJudge)} onOpenChange={(o) => !o && setQrJudge(null)}>
        <Dialog.Content maxWidth="380px">
          <Dialog.Title>
            {qrJudge ? `${qrJudge.order}号 · ${qrJudge.name}` : "评委二维码"}
          </Dialog.Title>
          {qrJudge && (
            <Flex direction="column" align="center" gap="3" mt="3">
              <img
                src={qrJudge.qrcode_url}
                alt={`${qrJudge.name} 二维码`}
                style={{ width: 240, height: 240, borderRadius: 8 }}
              />
              <Text
                size="1"
                color="gray"
                style={{ wordBreak: "break-all", textAlign: "center" }}
              >
                {qrJudge.scoring_url}
              </Text>
              <Flex gap="2" width="100%" justify="center">
                <Button variant="soft" onClick={() => void copyURL(qrJudge.scoring_url)}>
                  <Copy size={14} />
                  复制链接
                </Button>
                <Button
                  asChild
                  variant="solid"
                >
                  <a
                    href={qrJudge.qrcode_url}
                    download={`${qrJudge.order}_${qrJudge.name}.png`}
                  >
                    <Download size={14} />
                    下载图片
                  </a>
                </Button>
              </Flex>
            </Flex>
          )}
        </Dialog.Content>
      </Dialog.Root>

      {/* Batch ZIP Pattern Modal */}
      <Dialog.Root open={zipOpen} onOpenChange={setZipOpen}>
        <Dialog.Content maxWidth="460px">
          <Dialog.Title>批量导出评委二维码 (ZIP)</Dialog.Title>
          <Flex direction="column" gap="3" mt="4">
            <Flex direction="column" gap="1">
              <Text as="label" size="2" weight="medium">
                文件命名规则
              </Text>
              <TextField.Root
                value={qrPattern}
                placeholder="{order}_{judge_name}"
                onChange={(e) => setQrPattern(e.target.value)}
              />
              <Text size="1" color="gray">
                可用占位符：<code>{"{index}"}</code> <code>{"{order}"}</code>{" "}
                <code>{"{judge_id}"}</code> <code>{"{judge_name}"}</code>{" "}
                <code>{"{site_name}"}</code>
              </Text>
            </Flex>

            <Flex gap="2" wrap="wrap">
              <Button
                size="1"
                variant="soft"
                color="gray"
                onClick={() => setQrPattern("{order}_{judge_name}")}
              >
                序号_姓名
              </Button>
              <Button
                size="1"
                variant="soft"
                color="gray"
                onClick={() => setQrPattern("{site_name}_{order}_{judge_name}")}
              >
                活动_序号_姓名
              </Button>
            </Flex>
          </Flex>

          <Flex gap="3" mt="5" justify="end">
            <Dialog.Close>
              <Button variant="soft" color="gray">
                取消
              </Button>
            </Dialog.Close>
            <Button onClick={exportAllQRZip}>
              <Download size={14} />
              下载 ZIP
            </Button>
          </Flex>
        </Dialog.Content>
      </Dialog.Root>

      <DangerConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={deleteTarget ? `确认删除评委「${deleteTarget.judge.name}」？` : ""}
        description={deleteTarget?.description ?? ""}
        confirmLabel="确认删除"
        loading={deleting}
        onConfirm={() => void executeForceDelete()}
      />

      <DangerConfirmDialog
        open={Boolean(disableConfirm)}
        onOpenChange={(open) => !open && setDisableConfirm(null)}
        title={disableConfirm?.title ?? ""}
        description={disableConfirm?.description ?? ""}
        confirmLabel="确认禁用"
        loading={disabling}
        onConfirm={() => void executeConfirmDisable()}
      />
    </Flex>
  );
}
