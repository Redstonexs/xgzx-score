import { Table } from "@radix-ui/themes";
import { ArrowDown, ArrowUp, ArrowUpDown } from "lucide-react";

export type SortDirection = "asc" | "desc";

interface SortableColumnHeaderProps {
  label: string;
  active: boolean;
  direction: SortDirection;
  onSort: () => void;
  align?: "left" | "center" | "right";
}

export function SortableColumnHeader({
  label,
  active,
  direction,
  onSort,
  align = "left",
}: SortableColumnHeaderProps) {
  return (
    <Table.ColumnHeaderCell
      align={align}
      aria-sort={active ? (direction === "asc" ? "ascending" : "descending") : undefined}
    >
      <button
        type="button"
        className="sort-header-btn"
        aria-description="Sortable"
        onClick={onSort}
      >
        <span>{label}</span>
        {active ? (
          direction === "asc" ? (
            <ArrowUp size={14} aria-hidden="true" />
          ) : (
            <ArrowDown size={14} aria-hidden="true" />
          )
        ) : (
          <ArrowUpDown size={14} aria-hidden="true" style={{ opacity: 0.45 }} />
        )}
      </button>
    </Table.ColumnHeaderCell>
  );
}
