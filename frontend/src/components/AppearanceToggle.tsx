import { IconButton, Tooltip } from "@radix-ui/themes";
import { Monitor, Moon, Sun } from "lucide-react";
import { useSite } from "../contexts/SiteContext";

export function AppearanceToggle() {
  const { appearance, cycleAppearance } = useSite();

  const label =
    appearance === "light"
      ? "外观：浅色（点击切换）"
      : appearance === "dark"
        ? "外观：深色（点击切换）"
        : "外观：跟随系统（点击切换）";

  return (
    <Tooltip content={label}>
      <IconButton
        variant="soft"
        color="gray"
        size="2"
        aria-label={label}
        onClick={cycleAppearance}
      >
        {appearance === "light" ? (
          <Sun size={16} />
        ) : appearance === "dark" ? (
          <Moon size={16} />
        ) : (
          <Monitor size={16} />
        )}
      </IconButton>
    </Tooltip>
  );
}
