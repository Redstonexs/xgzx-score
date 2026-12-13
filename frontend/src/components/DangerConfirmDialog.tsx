import { useEffect, useState } from "react";
import { AlertDialog, Button, Callout, Flex, Text, TextField } from "@radix-ui/themes";
import { AlertTriangle } from "lucide-react";

interface DangerConfirmDialogProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  confirmLabel?: string;
  requirePassword?: boolean;
  loading?: boolean;
  onConfirm: (password: string) => Promise<void> | void;
}

export function DangerConfirmDialog({
  open,
  onOpenChange,
  title,
  description,
  confirmLabel = "确认执行",
  requirePassword = false,
  loading = false,
  onConfirm,
}: DangerConfirmDialogProps) {
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    if (!open) {
      setPassword("");
      setError("");
    }
  }, [open]);

  async function handleConfirm() {
    if (requirePassword && !password.trim()) {
      setError("请输入当前管理员密码");
      return;
    }
    setError("");
    await onConfirm(password);
  }

  return (
    <AlertDialog.Root open={open} onOpenChange={onOpenChange}>
      <AlertDialog.Content maxWidth="440px">
        <AlertDialog.Title>{title}</AlertDialog.Title>
        <AlertDialog.Description size="2" color="gray">
          {description}
        </AlertDialog.Description>

        {requirePassword && (
          <Flex direction="column" gap="2" mt="4">
            <Callout.Root color="red" size="1">
              <Callout.Icon>
                <AlertTriangle size={15} />
              </Callout.Icon>
              <Callout.Text>此操作不可撤销，请输入管理员密码确认。</Callout.Text>
            </Callout.Root>

            <Text as="label" size="2" weight="medium">
              管理员密码
            </Text>
            <TextField.Root
              type="password"
              value={password}
              placeholder="请输入当前管理员密码"
              onChange={(e) => {
                setPassword(e.target.value);
                if (error) setError("");
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  void handleConfirm();
                }
              }}
            />
            {error && (
              <Text size="1" color="red">
                {error}
              </Text>
            )}
          </Flex>
        )}

        <Flex gap="3" mt="5" justify="end">
          <AlertDialog.Cancel>
            <Button variant="soft" color="gray" disabled={loading}>
              取消
            </Button>
          </AlertDialog.Cancel>
          <Button
            variant="solid"
            color="red"
            disabled={loading || (requirePassword && !password.trim())}
            onClick={() => void handleConfirm()}
          >
            {loading ? "处理中..." : confirmLabel}
          </Button>
        </Flex>
      </AlertDialog.Content>
    </AlertDialog.Root>
  );
}
