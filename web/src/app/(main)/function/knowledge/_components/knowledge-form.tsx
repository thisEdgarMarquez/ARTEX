"use client";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";

import type { KnowledgeFormState } from "../_state/knowledge-page.reducer";
import { KNOWLEDGE_TYPE_META } from "./knowledge-table";

interface KnowledgeFormProps {
  state: KnowledgeFormState;
  saving: boolean;
  onChange: (patch: Partial<Omit<KnowledgeFormState, "open" | "editingId">>) => void;
  onClose: () => void;
  onSubmit: () => void;
}

export function KnowledgeForm({ state, saving, onChange, onClose, onSubmit }: KnowledgeFormProps) {
  const editing = state.editingId !== null;
  const valid = state.title.trim().length > 0 && state.content.trim().length > 0;
  return (
    <Dialog open={state.open} onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{editing ? t("Edit knowledge item") : t("New knowledge item")}</DialogTitle>
          <DialogDescription>
            {t("Markdown content is re-chunked and re-indexed for knowledge_base_search on every save.")}
          </DialogDescription>
        </DialogHeader>
        <FieldGroup>
          <Field>
            <FieldLabel htmlFor="knowledge-title">{t("Title")}</FieldLabel>
            <Input
              id="knowledge-title"
              value={state.title}
              onChange={(event) => onChange({ title: event.target.value })}
              maxLength={300}
              placeholder={t("e.g. SQL injection in the billing export endpoint")}
              disabled={saving}
            />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="knowledge-type">{t("Type")}</FieldLabel>
              <Select
                value={state.type}
                onValueChange={(value) => onChange({ type: value as KnowledgeFormState["type"] })}
              >
                <SelectTrigger id="knowledge-type" disabled={saving}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="vulnerability_report">{KNOWLEDGE_TYPE_META.vulnerability_report.label}</SelectItem>
                  <SelectItem value="technique">{KNOWLEDGE_TYPE_META.technique.label}</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="knowledge-source">{t("Source (optional)")}</FieldLabel>
              <Input
                id="knowledge-source"
                value={state.source}
                onChange={(event) => onChange({ source: event.target.value })}
                maxLength={200}
                placeholder={t("e.g. engagement or client reference")}
                disabled={saving}
              />
            </Field>
          </div>
          <Field>
            <FieldLabel htmlFor="knowledge-tags">{t("Tags")}</FieldLabel>
            <Input
              id="knowledge-tags"
              value={state.tagsText}
              onChange={(event) => onChange({ tagsText: event.target.value })}
              placeholder={t("Comma-separated, e.g. sqli, cwe-89, api")}
              disabled={saving}
            />
            <FieldDescription>{t("Comma-separated keywords used to filter the list.")}</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="knowledge-content">{t("Content (Markdown)")}</FieldLabel>
            <Textarea
              id="knowledge-content"
              value={state.content}
              onChange={(event) => onChange({ content: event.target.value })}
              className="min-h-[320px] font-mono text-sm"
              placeholder={t("## Summary\n...\n\n## Reproduction\n...\n\n## Impact\n...\n\n## Remediation\n...")}
              disabled={saving}
            />
            <FieldDescription>
              {t("Split the report by ## headings (Summary, Reproduction, Impact, Remediation…) for better retrieval.")}
            </FieldDescription>
          </Field>
        </FieldGroup>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={saving}>
            {t("Cancel")}
          </Button>
          <Button onClick={onSubmit} disabled={saving || !valid}>
            {saving && <Spinner data-icon="inline-start" />}
            {editing ? t("Save changes") : t("Create")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
