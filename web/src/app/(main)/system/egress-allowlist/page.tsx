"use client";

import * as React from "react";

import { GlobeIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { GlobalEgressEntry, GlobalEgressKind } from "@/lib/types";

import {
  egressAllowlistPageReducer,
  type EntryForm,
  initialEgressAllowlistPageState,
} from "./_state/egress-allowlist-page.reducer";

const KIND_OPTIONS: { value: GlobalEgressKind; label: string; placeholder: string }[] = [
  { value: "domain", label: t("Domain (and subdomains)"), placeholder: "jarvisapi.example.com" },
  { value: "cidr", label: t("CIDR network"), placeholder: "203.0.113.0/24" },
];

const KIND_LABEL: Record<GlobalEgressKind, string> = Object.fromEntries(
  KIND_OPTIONS.map((o) => [o.value, o.label]),
) as Record<GlobalEgressKind, string>;

function KindBadge({ kind }: { kind: GlobalEgressKind }) {
  return (
    <Badge variant="outline" className={kind === "cidr" ? "border-sky-400 text-sky-600" : "border-emerald-400 text-emerald-600"}>
      {KIND_LABEL[kind]}
    </Badge>
  );
}

function Field({ label, hint, children }: { label: string; hint?: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1.5">
      <Label className="text-xs font-medium text-muted-foreground uppercase tracking-wide">{label}</Label>
      {children}
      {hint && <p className="text-[11px] text-muted-foreground">{hint}</p>}
    </div>
  );
}

function frontValidate(form: EntryForm): string | null {
  const v = form.value.trim();
  if (!v) return t("Value cannot be empty");
  if (form.kind === "cidr" && !/^[0-9a-fA-F:.]+\/\d{1,3}$/.test(v)) {
    return t("Invalid CIDR format, e.g. 203.0.113.0/24");
  }
  return null;
}

export default function EgressAllowlistPage() {
  const [state, dispatch] = React.useReducer(egressAllowlistPageReducer, initialEgressAllowlistPageState);
  const { items: entries } = state.list;
  const loading = !state.list.loaded;
  const { open, editing, form } = state.editor;
  const saving = state.requests.save.pending;

  const load = React.useCallback(async () => {
    try {
      dispatch({ type: "list/loaded", items: await api.egressAllowlist() });
    } catch {
      toast.error(t("Failed to load the global egress allowlist"));
    } finally {
      dispatch({ type: "list/loadFinished" });
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  function set(patch: Partial<EntryForm>) {
    dispatch({ type: "formFieldChanged", patch });
  }

  function openNew() {
    dispatch({ type: "newEntryOpened" });
  }

  function openEdit(entry: GlobalEgressEntry) {
    dispatch({ type: "editEntryOpened", entry });
  }

  async function handleSave() {
    const err = frontValidate(form);
    if (err) {
      toast.error(err);
      return;
    }
    const payload = { ...form, value: form.value.trim() };
    dispatch({ type: "request/started", key: "save" });
    try {
      if (editing) {
        await api.updateEgressAllowlistEntry(editing.id, payload);
        toast.success(t("Entry updated"));
      } else {
        await api.createEgressAllowlistEntry(payload);
        toast.success(t("Entry created"));
      }
      dispatch({ type: "editorOpenChanged", open: false });
      void load();
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      dispatch({ type: "request/finished", key: "save" });
    }
  }

  async function handleDelete(entry: GlobalEgressEntry) {
    if (!window.confirm(t('Are you sure you want to delete egress allowlist entry "{value}"?', { value: entry.value })))
      return;
    try {
      await api.deleteEgressAllowlistEntry(entry.id);
      toast.success(t("Entry deleted"));
      void load();
    } catch (e) {
      toast.error((e as Error).message);
    }
  }

  async function handleToggle(entry: GlobalEgressEntry) {
    try {
      await api.toggleEgressAllowlistEntry(entry.id, !entry.enabled);
      void load();
    } catch (e) {
      toast.error((e as Error).message);
    }
  }

  const placeholder = KIND_OPTIONS.find((o) => o.value === form.kind)?.placeholder ?? "";

  return (
    <div className="flex flex-1 flex-col gap-5 p-6">
      {/* header */}
      <div className="flex items-center gap-2.5">
        <GlobeIcon className="h-5 w-5 shrink-0" />
        <div>
          <h1 className="text-lg font-semibold leading-tight">{t("Global egress allowlist")}</h1>
          <p className="text-sm text-muted-foreground mt-0.5">
            {t(
              "Domains and CIDRs every task's sandboxed worker can reach over HTTP, regardless of that task's own Task Scope",
            )}
          </p>
        </div>
      </div>

      <div className="flex items-center justify-between gap-3">
        <p className="text-xs text-muted-foreground">
          {t(
            "Use this for your own tool-backend infrastructure (e.g. a custom HTTP tool's API, an OOB/Interactsh listener) that every task should be able to reach — not for pentest targets, which stay scoped per task in Task Scope.",
          )}
        </p>
        <Button onClick={openNew} size="sm" className="shrink-0">
          <PlusIcon className="h-4 w-4" />
          {t("Add domain / CIDR")}
        </Button>
      </div>

      <Card>
        <CardContent className="p-0">
          {loading ? (
            <p className="p-6 text-sm text-muted-foreground">{t("Loading…")}</p>
          ) : entries.length === 0 ? (
            <div className="flex flex-col items-center justify-center gap-2 py-16 text-center">
              <GlobeIcon className="h-8 w-8 text-muted-foreground/40" />
              <p className="text-sm text-muted-foreground">{t("No entries in the global egress allowlist yet")}</p>
              <Button size="sm" variant="outline" onClick={openNew}>
                <PlusIcon className="h-4 w-4" />
                {t("Add the first entry")}
              </Button>
            </div>
          ) : (
            <Table>
              <TableHeader>
                <TableRow className="hover:bg-transparent">
                  <TableHead className="w-[150px]">{t("Type")}</TableHead>
                  <TableHead>{t("Domain / CIDR")}</TableHead>
                  <TableHead>{t("Note")}</TableHead>
                  <TableHead className="w-[64px] text-center">{t("Enabled")}</TableHead>
                  <TableHead className="w-[80px]" />
                </TableRow>
              </TableHeader>
              <TableBody>
                {entries.map((entry) => (
                  <TableRow key={entry.id} className={!entry.enabled ? "opacity-40" : ""}>
                    <TableCell>
                      <KindBadge kind={entry.kind} />
                    </TableCell>
                    <TableCell className="max-w-[280px]">
                      <code className="block truncate rounded bg-muted px-1.5 py-0.5 text-xs font-mono">
                        {entry.value}
                      </code>
                    </TableCell>
                    <TableCell className="text-sm text-muted-foreground">
                      <span className="truncate">{entry.note}</span>
                    </TableCell>
                    <TableCell className="text-center">
                      <Switch checked={entry.enabled} onCheckedChange={() => handleToggle(entry)} />
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center justify-end gap-0.5">
                        <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => openEdit(entry)}>
                          <PencilIcon className="h-3.5 w-3.5" />
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          className="h-7 w-7 text-destructive hover:text-destructive"
                          onClick={() => handleDelete(entry)}
                        >
                          <Trash2Icon className="h-3.5 w-3.5" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      {/* editor sheet */}
      <Sheet open={open} onOpenChange={(next) => dispatch({ type: "editorOpenChanged", open: next })}>
        <SheetContent side="right" className="flex flex-col gap-0 p-0 sm:max-w-md">
          <SheetHeader className="border-b px-6 py-4">
            <SheetTitle>{editing ? t("Edit allowlist entry") : t("Add allowlist entry")}</SheetTitle>
            <SheetDescription className="text-xs">
              {t("Reachable from every task's sandboxed worker, independent of Task Scope")}
            </SheetDescription>
          </SheetHeader>

          <div className="flex-1 min-h-0 overflow-y-auto px-6 py-5 space-y-5">
            <Field label={t("Type")}>
              <Select value={form.kind} onValueChange={(v) => set({ kind: v as GlobalEgressKind })}>
                <SelectTrigger>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {KIND_OPTIONS.map((o) => (
                    <SelectItem key={o.value} value={o.value}>
                      {o.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>

            <Field
              label={t("Domain / CIDR")}
              hint={
                form.kind === "cidr"
                  ? t("CIDR network, e.g. 203.0.113.0/24")
                  : t(
                      "Bare host only, no scheme or path (e.g. api.example.com, not https://api.example.com/path). A domain already covers its subdomains, same as Task Scope",
                    )
              }
            >
              <Input placeholder={placeholder} value={form.value} onChange={(e) => set({ value: e.target.value })} />
            </Field>

            <Field label={t("Note (optional)")}>
              <Textarea
                placeholder={t("What tool/system is this for?")}
                value={form.note}
                onChange={(e) => set({ note: e.target.value })}
                rows={2}
                className="resize-none"
              />
            </Field>

            <Separator />

            <div className="flex items-center gap-3">
              <Switch id="egress-entry-enabled" checked={form.enabled} onCheckedChange={(v) => set({ enabled: v })} />
              <Label htmlFor="egress-entry-enabled" className="cursor-pointer">
                {t("Enable this entry")}
              </Label>
            </div>
          </div>

          <SheetFooter className="border-t px-6 py-4 flex-row justify-end gap-2">
            <Button variant="outline" onClick={() => dispatch({ type: "editorOpenChanged", open: false })}>
              {t("Cancel")}
            </Button>
            <Button onClick={handleSave} disabled={saving}>
              {saving ? t("Saving…") : t("Save")}
            </Button>
          </SheetFooter>
        </SheetContent>
      </Sheet>
    </div>
  );
}
