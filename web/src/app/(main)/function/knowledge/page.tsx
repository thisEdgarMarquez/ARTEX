"use client";

import * as React from "react";

import { PlusIcon, SearchIcon } from "lucide-react";
import { toast } from "sonner";

import { TablePagination } from "@/components/table-pagination";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { KnowledgeItem, KnowledgeItemInput } from "@/lib/types";

import { KnowledgeForm } from "./_components/knowledge-form";
import { KNOWLEDGE_TYPE_META, KnowledgeTable } from "./_components/knowledge-table";
import { createInitialKnowledgePageState, knowledgePageReducer } from "./_state/knowledge-page.reducer";

// parseTags turns the form's free-text "sqli, cwe-89, api" buffer into a deduplicated tag list.
function parseTags(tagsText: string): string[] {
  const seen = new Set<string>();
  for (const raw of tagsText.split(",")) {
    const tag = raw.trim();
    if (tag) seen.add(tag);
  }
  return [...seen];
}

export default function KnowledgePage() {
  const [state, dispatch] = React.useReducer(knowledgePageReducer, undefined, createInitialKnowledgePageState);
  const { filters, list, pagination, requests, form, deleteTarget } = state;
  const { type, tag, search, query } = filters;
  const { page, size: pageSize } = pagination;
  const saving = requests.save.pending;
  const deleting = requests.delete.pending;

  // biome-ignore lint/correctness/useExhaustiveDependencies: the reducer reads the latest search; re-arm on every keystroke.
  React.useEffect(() => {
    const timer = window.setTimeout(() => dispatch({ type: "searchDebounced" }), 300);
    return () => window.clearTimeout(timer);
  }, [search]);

  const loadRequest = React.useRef(0);
  const load = React.useCallback(async () => {
    const request = ++loadRequest.current;
    dispatch({ type: "list/loadStarted" });
    try {
      const result = await api.knowledgeList({ page, pageSize, type, tag: tag.trim() || undefined, query });
      if (request !== loadRequest.current) return;
      dispatch({ type: "list/loaded", items: result.items, total: result.total });
      dispatch({ type: "list/loadFinished" });
    } catch (error) {
      if (request !== loadRequest.current) return;
      dispatch({ type: "list/loadFailed" });
      toast.error(t("Failed to load the knowledge base: {error}", { error: (error as Error).message }));
    }
  }, [page, pageSize, type, tag, query]);

  React.useEffect(() => {
    void load();
  }, [load]);

  function openCreate() {
    dispatch({ type: "formOpened" });
  }

  function openEdit(item: KnowledgeItem) {
    dispatch({ type: "formOpened", item });
  }

  async function submitForm() {
    const title = form.title.trim();
    const content = form.content.trim();
    if (!title || !content) {
      toast.error(t("Title and content are required"));
      return;
    }
    const fields: KnowledgeItemInput = {
      type: form.type,
      title,
      content,
      tags: parseTags(form.tagsText),
      source: form.source.trim() || undefined,
    };
    dispatch({ type: "request/started", key: "save" });
    try {
      if (form.editingId !== null) {
        await api.updateKnowledge(form.editingId, fields);
        toast.success(t("Knowledge item saved"));
      } else {
        await api.createKnowledge(fields);
        toast.success(t("Knowledge item created"));
      }
      dispatch({ type: "formClosed" });
      void load();
    } catch (error) {
      toast.error(t("Save failed: {error}", { error: (error as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "save" });
    }
  }

  async function confirmDelete() {
    if (!deleteTarget) return;
    dispatch({ type: "request/started", key: "delete" });
    try {
      await api.deleteKnowledge(deleteTarget.id);
      toast.success(t("Knowledge item deleted"));
      dispatch({ type: "deleteTargetChanged", item: null });
      void load();
    } catch (error) {
      toast.error(t("Delete failed: {error}", { error: (error as Error).message }));
    } finally {
      dispatch({ type: "request/finished", key: "delete" });
    }
  }

  return (
    <div className="flex flex-1 flex-col gap-4 md:gap-6">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">{t("Knowledge Base")}</h1>
          <p className="text-muted-foreground text-sm">
            {t("Vulnerability reports and techniques searchable by agents via knowledge_base_search.")}
          </p>
        </div>
        <Button size="sm" onClick={openCreate}>
          <PlusIcon /> {t("New")}
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <InputGroup className="w-full sm:w-72">
          <InputGroupInput
            type="search"
            value={search}
            onChange={(event) => dispatch({ type: "filterChanged", patch: { search: event.target.value } })}
            placeholder={t("Search knowledge base")}
            aria-label={t("Search knowledge base")}
          />
          <InputGroupAddon>
            <SearchIcon aria-hidden="true" />
          </InputGroupAddon>
        </InputGroup>

        <Select
          value={type}
          onValueChange={(value) => dispatch({ type: "filterChanged", patch: { type: value as typeof type } })}
        >
          <SelectTrigger size="sm" className="w-48">
            <SelectValue placeholder={t("Type")} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("All types")}</SelectItem>
            <SelectItem value="vulnerability_report">{KNOWLEDGE_TYPE_META.vulnerability_report.label}</SelectItem>
            <SelectItem value="technique">{KNOWLEDGE_TYPE_META.technique.label}</SelectItem>
          </SelectContent>
        </Select>

        <InputGroup className="w-full sm:w-48">
          <InputGroupInput
            value={tag}
            onChange={(event) => dispatch({ type: "filterChanged", patch: { tag: event.target.value } })}
            placeholder={t("Filter by tag")}
            aria-label={t("Filter by tag")}
          />
        </InputGroup>
      </div>

      <Card className="gap-0 py-0">
        <CardContent className="px-0">
          {list.loading && !list.loaded ? (
            <div className="flex min-h-36 items-center justify-center">
              <Spinner />
            </div>
          ) : (
            <>
              <KnowledgeTable
                items={list.items}
                onEdit={openEdit}
                onDelete={(item) => dispatch({ type: "deleteTargetChanged", item })}
              />
              <TablePagination
                page={page}
                pageSize={pageSize}
                total={list.total}
                onPageChange={(nextPage) => dispatch({ type: "pagination/pageChanged", page: nextPage })}
                onPageSizeChange={(nextSize) => dispatch({ type: "pagination/sizeChanged", size: nextSize })}
                pageSizeOptions={[10, 20, 50, 100]}
              />
            </>
          )}
        </CardContent>
      </Card>

      <KnowledgeForm
        state={form}
        saving={saving}
        onChange={(patch) => dispatch({ type: "formChanged", patch })}
        onClose={() => dispatch({ type: "formClosed" })}
        onSubmit={() => void submitForm()}
      />

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && !deleting && dispatch({ type: "deleteTargetChanged", item: null })}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Delete knowledge item?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('"{title}" will be removed from the knowledge base and from agent search results.', {
                title: deleteTarget?.title ?? "",
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={(event) => {
                event.preventDefault();
                void confirmDelete();
              }}
              disabled={deleting}
            >
              {deleting && <Spinner data-icon="inline-start" />}
              {t("Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
