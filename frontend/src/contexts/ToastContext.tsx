import { createContext, useCallback, useContext, useState, type ReactNode } from "react";
import { Callout, IconButton, Flex } from "@radix-ui/themes";
import { AlertCircle, CheckCircle2, Info, X } from "lucide-react";

type ToastKind = "success" | "error" | "info";

interface ToastItem {
  id: number;
  kind: ToastKind;
  message: string;
}

interface ToastContextValue {
  showToast: (message: string, kind?: ToastKind) => void;
}

const ToastContext = createContext<ToastContextValue | null>(null);

let nextToastId = 1;

export function ToastProvider({ children }: { children: ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);

  const dismiss = useCallback((id: number) => {
    setItems((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const showToast = useCallback(
    (message: string, kind: ToastKind = "info") => {
      const id = nextToastId++;
      setItems((prev) => [...prev, { id, kind, message }]);
      window.setTimeout(() => dismiss(id), 3800);
    },
    [dismiss],
  );

  return (
    <ToastContext.Provider value={{ showToast }}>
      {children}
      <div className="toast-viewport" aria-live="polite" aria-atomic="false">
        {items.map((item) => {
          const color =
            item.kind === "success"
              ? "green"
              : item.kind === "error"
                ? "red"
                : "blue";
          return (
            <Callout.Root
              key={item.id}
              color={color}
              variant="surface"
              size="2"
              className="toast-item"
              style={{ background: "var(--color-panel-solid)" }}
            >
              <Callout.Icon>
                {item.kind === "success" ? (
                  <CheckCircle2 size={16} />
                ) : item.kind === "error" ? (
                  <AlertCircle size={16} />
                ) : (
                  <Info size={16} />
                )}
              </Callout.Icon>
              <Flex align="center" justify="between" gap="3" width="100%">
                <Callout.Text>{item.message}</Callout.Text>
                <IconButton
                  size="1"
                  variant="ghost"
                  color="gray"
                  aria-label="关闭提示"
                  onClick={() => dismiss(item.id)}
                >
                  <X size={14} />
                </IconButton>
              </Flex>
            </Callout.Root>
          );
        })}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast() {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error("useToast must be used within ToastProvider");
  return ctx;
}
