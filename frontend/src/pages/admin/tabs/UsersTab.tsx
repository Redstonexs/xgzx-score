import { useCallback, useEffect, useState, type FormEvent } from "react";
import {
  Badge,
  Box,
  Button,
  Callout,
  Card,
  Dialog,
  Flex,
  Heading,
  Select,
  Spinner,
  Switch,
  Table,
  Text,
  TextField,
} from "@radix-ui/themes";
import { Edit3, Info, Plus, ShieldCheck, Trash2, UserPlus } from "lucide-react";
import { api, ApiError } from "../../../api/client";
import type { AdminUser, UserRole } from "../../../api/types";
import { useToast } from "../../../contexts/ToastContext";
import { DangerConfirmDialog } from "../../../components/DangerConfirmDialog";

interface UsersTabProps {
  currentUserId: number;
  onUnauthorized: () => void;
}

type EditableRole = Exclude<UserRole, "super_admin">;

function roleMeta(role: UserRole): {
  label: string;
  color: "crimson" | "indigo" | "cyan";
} {
  switch (role) {
    case "super_admin":
      return { label: "超级管理员", color: "crimson" };
    case "admin":
      return { label: "管理员", color: "indigo" };
    case "viewer":
      return { label: "仅查看", color: "cyan" };
  }
}

export function UsersTab({ currentUserId, onUnauthorized }: UsersTabProps) {
  const { showToast } = useToast();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [loading, setLoading] = useState(true);

  // Create dialog
  const [createOpen, setCreateOpen] = useState(false);
  const [newUsername, setNewUsername] = useState("");
  const [newDisplayName, setNewDisplayName] = useState("");
  const [newRole, setNewRole] = useState<EditableRole>("viewer");
  const [newPassword, setNewPassword] = useState("");
  const [creating, setCreating] = useState(false);
  const [createError, setCreateError] = useState("");

  // Edit dialog
  const [editTarget, setEditTarget] = useState<AdminUser | null>(null);
  const [editDisplayName, setEditDisplayName] = useState("");
  const [editRole, setEditRole] = useState<EditableRole>("viewer");
  const [editPassword, setEditPassword] = useState("");
  const [savingEdit, setSavingEdit] = useState(false);
  const [editError, setEditError] = useState("");

  // Delete dialog
  const [deleteTarget, setDeleteTarget] = useState<AdminUser | null>(null);
  const [deleting, setDeleting] = useState(false);

  const loadUsers = useCallback(async () => {
    try {
      const res = await api.listAdminUsers();
      setUsers(res.users);
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "加载用户列表失败", "error");
    } finally {
      setLoading(false);
    }
  }, [onUnauthorized, showToast]);

  useEffect(() => {
    void loadUsers();
  }, [loadUsers]);

  function openCreateDialog() {
    setNewUsername("");
    setNewDisplayName("");
    setNewRole("viewer");
    setNewPassword("");
    setCreateError("");
    setCreateOpen(true);
  }

  async function handleCreateSubmit(e: FormEvent) {
    e.preventDefault();
    const uname = newUsername.trim();
    if (!/^[a-zA-Z0-9._-]{2,64}$/.test(uname)) {
      setCreateError("用户名需为 2–64 位字母、数字、点、下划线或连字符");
      return;
    }
    if (newPassword.trim().length < 4) {
      setCreateError("密码长度至少为 4 位");
      return;
    }
    setCreating(true);
    setCreateError("");
    try {
      const res = await api.createAdminUser({
        username: uname,
        display_name: newDisplayName.trim(),
        role: newRole,
        password: newPassword,
      });
      showToast(res.message, "success");
      setCreateOpen(false);
      await loadUsers();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      setCreateError(err instanceof ApiError ? err.message : "创建用户失败");
    } finally {
      setCreating(false);
    }
  }

  function openEditDialog(user: AdminUser) {
    setEditTarget(user);
    setEditDisplayName(user.display_name);
    setEditRole(user.role === "admin" ? "admin" : "viewer");
    setEditPassword("");
    setEditError("");
  }

  async function handleEditSubmit(e: FormEvent) {
    e.preventDefault();
    if (!editTarget) return;
    if (editPassword.trim() !== "" && editPassword.trim().length < 4) {
      setEditError("新密码长度至少为 4 位");
      return;
    }

    setSavingEdit(true);
    setEditError("");
    try {
      const payload: {
        display_name?: string;
        role?: EditableRole;
        password?: string;
      } = {};
      const displayName = editDisplayName.trim();
      if (displayName !== editTarget.display_name) {
        payload.display_name = displayName;
      }
      if (editTarget.id !== currentUserId && editTarget.role !== "super_admin" && editRole !== editTarget.role) {
        payload.role = editRole;
      }
      if (editPassword.trim() !== "") {
        payload.password = editPassword;
      }
      if (Object.keys(payload).length === 0) {
        setEditTarget(null);
        return;
      }
      const res = await api.updateAdminUser(editTarget.id, {
        ...payload,
        expected_version: editTarget.version,
      });
      showToast(res.message, "success");
      setEditTarget(null);
      await loadUsers();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409) {
        void loadUsers();
      }
      setEditError(err instanceof ApiError ? err.message : "保存修改失败");
    } finally {
      setSavingEdit(false);
    }
  }

  async function handleToggleActive(user: AdminUser, active: boolean) {
    try {
      const res = await api.updateAdminUser(user.id, {
        is_active: active,
        expected_version: user.version,
      });
      showToast(res.message, "success");
      await loadUsers();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      if (err instanceof ApiError && err.status === 409) {
        void loadUsers();
      }
      showToast(err instanceof ApiError ? err.message : "更新账号状态失败", "error");
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      const res = await api.deleteAdminUser(deleteTarget.id);
      showToast(res.message, "success");
      setDeleteTarget(null);
      await loadUsers();
    } catch (err) {
      if (err instanceof ApiError && err.status === 401) {
        onUnauthorized();
        return;
      }
      showToast(err instanceof ApiError ? err.message : "删除账号失败", "error");
    } finally {
      setDeleting(false);
    }
  }

  if (loading) {
    return (
      <Flex justify="center" py="9">
        <Spinner size="3" />
      </Flex>
    );
  }

  return (
    <Flex direction="column" gap="4">
      <Card size="3" variant="surface">
        <Flex direction="column" gap="4">
          <Flex justify="between" align="center" wrap="wrap" gap="3">
            <Box>
              <Flex align="center" gap="2">
                <ShieldCheck size={18} />
                <Heading size="4">后台账号与权限</Heading>
              </Flex>
              <Text size="2" color="gray" mt="1" as="div">
                「仅查看」账号只能浏览实时成绩与导出 Excel 报表；「管理员」拥有完整后台管理权限；「超级管理员」永久保留，不可删除。
              </Text>
            </Box>
            <Button onClick={openCreateDialog}>
              <Plus size={15} />
              新增账号
            </Button>
          </Flex>

          <Callout.Root color="blue" size="1" variant="surface">
            <Callout.Icon>
              <Info size={15} />
            </Callout.Icon>
            <Callout.Text>
              禁用账号、修改角色或重置密码后，该用户已登录的会话及实时成绩推送连接会立即失效。
            </Callout.Text>
          </Callout.Root>

          <div className="table-scroll-region" role="region" tabIndex={0} aria-label="后台账号列表">
            <Table.Root size="2" variant="surface">
              <Table.Header>
                <Table.Row>
                  <Table.ColumnHeaderCell>用户名</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>显示名称</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>角色</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell>状态</Table.ColumnHeaderCell>
                  <Table.ColumnHeaderCell align="right">操作</Table.ColumnHeaderCell>
                </Table.Row>
              </Table.Header>
              <Table.Body>
                {users.map((u) => {
                  const meta = roleMeta(u.role);
                  const isSuper = u.role === "super_admin";
                  const isSelf = u.id === currentUserId;
                  return (
                    <Table.Row key={u.id}>
                      <Table.RowHeaderCell>
                        <Flex align="center" gap="2">
                          <Text weight="medium">{u.username}</Text>
                          {isSelf && (
                            <Badge color="gray" variant="outline" size="1">
                              当前登录
                            </Badge>
                          )}
                        </Flex>
                      </Table.RowHeaderCell>
                      <Table.Cell>{u.display_name || "-"}</Table.Cell>
                      <Table.Cell>
                        <Badge color={meta.color} variant="soft">
                          {meta.label}
                        </Badge>
                      </Table.Cell>
                      <Table.Cell>
                        {isSuper ? (
                          <Badge color="green" variant="soft">
                            永久启用
                          </Badge>
                        ) : (
                          <Flex align="center" gap="2">
                            <Switch
                              size="1"
                              checked={u.is_active}
                              disabled={isSelf}
                              onCheckedChange={(c) => void handleToggleActive(u, c)}
                            />
                            <Text size="1" color={u.is_active ? "green" : "gray"}>
                              {u.is_active ? "启用" : "已禁用"}
                            </Text>
                          </Flex>
                        )}
                      </Table.Cell>
                      <Table.Cell align="right">
                        {isSuper ? (
                          <Text size="1" color="gray">
                            不可删除或降级
                          </Text>
                        ) : (
                          <Flex justify="end" gap="2">
                            <Button
                              size="1"
                              variant="soft"
                              color="gray"
                              onClick={() => openEditDialog(u)}
                            >
                              <Edit3 size={12} />
                              编辑
                            </Button>
                            <Button
                              size="1"
                              variant="soft"
                              color="red"
                              disabled={isSelf}
                              onClick={() => setDeleteTarget(u)}
                            >
                              <Trash2 size={12} />
                              删除
                            </Button>
                          </Flex>
                        )}
                      </Table.Cell>
                    </Table.Row>
                  );
                })}
              </Table.Body>
            </Table.Root>
          </div>
        </Flex>
      </Card>

      {/* Create User Dialog */}
      <Dialog.Root open={createOpen} onOpenChange={setCreateOpen}>
        <Dialog.Content maxWidth="440px">
          <Dialog.Title>
            <Flex align="center" gap="2">
              <UserPlus size={18} />
              新增后台账号
            </Flex>
          </Dialog.Title>
          <Dialog.Description size="2" color="gray" mb="3">
            创建用于查看成绩或共同管理比赛的后台账号。
          </Dialog.Description>

          <form onSubmit={(e) => void handleCreateSubmit(e)}>
            <Flex direction="column" gap="3">
              <Flex direction="column" gap="1">
                <Text as="label" htmlFor="create-user-username" size="2" weight="medium">
                  用户名（唯一，建议英文或数字）
                </Text>
                <TextField.Root
                  id="create-user-username"
                  value={newUsername}
                  placeholder="例如：teach"
                  onChange={(e) => setNewUsername(e.target.value)}
                />
              </Flex>

              <Flex direction="column" gap="1">
                <Text as="label" htmlFor="create-user-displayname" size="2" weight="medium">
                  显示名称（选填）
                </Text>
                <TextField.Root
                  id="create-user-displayname"
                  value={newDisplayName}
                  placeholder="例如：指导教师查看账号"
                  onChange={(e) => setNewDisplayName(e.target.value)}
                />
              </Flex>

              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  角色权限
                </Text>
                <Select.Root
                  value={newRole}
                  onValueChange={(v) => setNewRole(v as EditableRole)}
                >
                  <Select.Trigger />
                  <Select.Content>
                    <Select.Item value="viewer">仅查看（仅可看成绩与导出 Excel）</Select.Item>
                    <Select.Item value="admin">管理员（完整管理权限）</Select.Item>
                  </Select.Content>
                </Select.Root>
              </Flex>

              <Flex direction="column" gap="1">
                <Text as="label" htmlFor="create-user-password" size="2" weight="medium">
                  初始密码（至少 4 位）
                </Text>
                <TextField.Root
                  id="create-user-password"
                  type="password"
                  value={newPassword}
                  placeholder="请输入初始密码"
                  onChange={(e) => setNewPassword(e.target.value)}
                />
              </Flex>

              {createError && (
                <Callout.Root color="red" size="1">
                  <Callout.Text>{createError}</Callout.Text>
                </Callout.Root>
              )}

              <Flex justify="end" gap="2" mt="2">
                <Dialog.Close>
                  <Button type="button" variant="soft" color="gray">
                    取消
                  </Button>
                </Dialog.Close>
                <Button type="submit" disabled={creating}>
                  {creating ? "创建中..." : "确认创建"}
                </Button>
              </Flex>
            </Flex>
          </form>
        </Dialog.Content>
      </Dialog.Root>

      {/* Edit User Dialog */}
      <Dialog.Root open={Boolean(editTarget)} onOpenChange={(o) => !o && setEditTarget(null)}>
        <Dialog.Content maxWidth="440px">
          <Dialog.Title>编辑账号：{editTarget?.username}</Dialog.Title>
          <Dialog.Description size="2" color="gray" mb="3">
            密码留空则保持原密码不变。
          </Dialog.Description>

          <form onSubmit={(e) => void handleEditSubmit(e)}>
            <Flex direction="column" gap="3">
              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  显示名称
                </Text>
                <TextField.Root
                  value={editDisplayName}
                  onChange={(e) => setEditDisplayName(e.target.value)}
                />
              </Flex>

              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  角色权限
                </Text>
                <Select.Root
                  value={editRole}
                  disabled={editTarget?.id === currentUserId}
                  onValueChange={(v) => setEditRole(v as EditableRole)}
                >
                  <Select.Trigger />
                  <Select.Content>
                    <Select.Item value="viewer">仅查看（仅可看成绩与导出 Excel）</Select.Item>
                    <Select.Item value="admin">管理员（完整管理权限）</Select.Item>
                  </Select.Content>
                </Select.Root>
                {editTarget?.id === currentUserId && (
                  <Text size="1" color="gray">
                    不能修改当前登录账号的角色。
                  </Text>
                )}
              </Flex>

              <Flex direction="column" gap="1">
                <Text as="label" size="2" weight="medium">
                  重置密码（留空则不修改）
                </Text>
                <TextField.Root
                  type="password"
                  value={editPassword}
                  placeholder="至少 4 位"
                  onChange={(e) => setEditPassword(e.target.value)}
                />
              </Flex>

              {editError && (
                <Callout.Root color="red" size="1">
                  <Callout.Text>{editError}</Callout.Text>
                </Callout.Root>
              )}

              <Flex justify="end" gap="2" mt="2">
                <Dialog.Close>
                  <Button type="button" variant="soft" color="gray">
                    取消
                  </Button>
                </Dialog.Close>
                <Button type="submit" disabled={savingEdit}>
                  {savingEdit ? "保存中..." : "保存修改"}
                </Button>
              </Flex>
            </Flex>
          </form>
        </Dialog.Content>
      </Dialog.Root>

      {/* Delete Confirm Dialog */}
      <DangerConfirmDialog
        open={Boolean(deleteTarget)}
        onOpenChange={(o) => !o && setDeleteTarget(null)}
        title={`删除账号「${deleteTarget?.username ?? ""}」？`}
        description="删除后该账号将无法继续登录后台，且当前登录会话会立即失效。"
        confirmLabel="确认删除"
        loading={deleting}
        onConfirm={() => void handleConfirmDelete()}
      />
    </Flex>
  );
}
