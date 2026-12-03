"use client";

import { PencilIcon, Trash2Icon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { formatShortDateTime } from "@/lib/format";
import type { KnowledgeItem, KnowledgeType } from "@/lib/types";
import { cn } from "@/lib/utils";

export const KNOWLEDGE_TYPE_META: Record<KnowledgeType, { label: string; tone: string }> = {
  vulnerability_report: { label: t("Vulnerability report"), tone: "text-rose-600" },
  technique: { label: t("Technique"), tone: "text-sky-600" },
};

interface KnowledgeTableProps {
  items: KnowledgeItem[];
  onEdit: (item: KnowledgeItem) => void;
  onDelete: (item: KnowledgeItem) => void;
}

export function KnowledgeTable({ items, onEdit, onDelete }: KnowledgeTableProps) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>{t("Title")}</TableHead>
          <TableHead>{t("Type")}</TableHead>
          <TableHead>{t("Tags")}</TableHead>
          <TableHead>{t("Updated")}</TableHead>
          <TableHead className="w-20" />
        </TableRow>
      </TableHeader>
      <TableBody>
        {items.map((item) => {
          const meta = KNOWLEDGE_TYPE_META[item.type];
          return (
            <TableRow key={item.id}>
              <TableCell className="max-w-sm">
                <button
                  type="button"
                  className="truncate text-left font-medium hover:underline"
                  title={item.title}
                  onClick={() => onEdit(item)}
                >
                  {item.title}
                </button>
              </TableCell>
              <TableCell>
                <span className={cn("text-sm font-medium", meta.tone)}>{meta.label}</span>
              </TableCell>
              <TableCell>
                <div className="flex max-w-xs flex-wrap gap-1">
                  {item.tags.slice(0, 4).map((tag) => (
                    <Badge key={tag} variant="secondary">
                      {tag}
                    </Badge>
                  ))}
                  {item.tags.length > 4 && (
                    <span className="text-xs text-muted-foreground">
                      {t("+{count} more", { count: item.tags.length - 4 })}
                    </span>
                  )}
                </div>
              </TableCell>
              <TableCell className="text-sm text-muted-foreground tabular-nums">
                {formatShortDateTime(item.updated_at, { seconds: false })}
              </TableCell>
              <TableCell>
                <div className="flex items-center justify-end gap-1">
                  <Button size="icon-sm" variant="ghost" aria-label={t("Edit")} onClick={() => onEdit(item)}>
                    <PencilIcon />
                  </Button>
                  <Button size="icon-sm" variant="ghost" aria-label={t("Delete")} onClick={() => onDelete(item)}>
                    <Trash2Icon />
                  </Button>
                </div>
              </TableCell>
            </TableRow>
          );
        })}
        {items.length === 0 && (
          <TableRow>
            <TableCell colSpan={5} className="py-12 text-center text-sm text-muted-foreground">
              {t("No knowledge items match the current filters.")}
            </TableCell>
          </TableRow>
        )}
      </TableBody>
    </Table>
  );
}
