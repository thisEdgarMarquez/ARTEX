"use client";

// Multiple Claude Code subscription logins. Each account is a separate claude.ai login (its own CLAUDE_CONFIG_DIR on the
// server); claude-code profiles pick one, or fall back to the default login. The server derives the directory, the client
// never sends a path.

import * as React from "react";

import { CheckIcon, Loader2Icon, PencilIcon, PlusIcon, RefreshCwIcon, Trash2Icon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/copy-button";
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
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import type { SubscriptionAccount } from "@/lib/types";

const MAX_LABEL = 60;
export const DEFAULT_ACCOUNT = "default";

export function ClaudeAccountsPanel({
  onChanged,
  profiles = [],
}: {
  onChanged?: () => void;
  /** Saved profiles, so deleting an account can name the ones it would orphan. */
  profiles?: { name: string; format: string; subscription_account_id?: number | null }[];
}) {
  const [accounts, setAccounts] = React.useState<SubscriptionAccount[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [newLabel, setNewLabel] = React.useState("");
  const [adding, setAdding] = React.useState(false);
  const [editId, setEditId] = React.useState<number | null>(null);
  const [editLabel, setEditLabel] = React.useState("");
  const [deleting, setDeleting] = React.useState<SubscriptionAccount | null>(null);
  const [busy, setBusy] = React.useState(false);

  const load = React.useCallback(async () => {
    setLoading(true);
    try {
      setAccounts(await api.subscriptionAccounts());
    } catch (e) {
      toast.error(t("Failed to load Claude accounts: {error}", { error: (e as Error).message }));
    } finally {
      setLoading(false);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function add() {
    const label = newLabel.trim();
    if (!label || label.length > MAX_LABEL || adding) return;
    setAdding(true);
    try {
      await api.createSubscriptionAccount(label);
      setNewLabel("");
      await load();
      onChanged?.();
    } catch (e) {
      toast.error(t("Failed to add account: {error}", { error: (e as Error).message }));
    } finally {
      setAdding(false);
    }
  }

  async function rename(a: SubscriptionAccount) {
    const label = editLabel.trim();
    if (!label || label.length > MAX_LABEL || busy) return;
    setBusy(true);
    try {
      await api.renameSubscriptionAccount(a.id, label);
      setEditId(null);
      await load();
      onChanged?.();
    } catch (e) {
      toast.error(t("Failed to rename account: {error}", { error: (e as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  const linkedProfiles = deleting
    ? profiles.filter((x) => x.format === "claude-code" && x.subscription_account_id === deleting.id)
    : [];

  async function confirmDelete() {
    if (!deleting || busy) return;
    setBusy(true);
    try {
      await api.deleteSubscriptionAccount(deleting.id);
      toast.success(t("Deleted: {name}", { name: deleting.label }));
      setDeleting(null);
      await load();
      onChanged?.();
    } catch (e) {
      toast.error(t("Delete failed: {error}", { error: (e as Error).message }));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Card className="mb-4">
      <CardContent className="grid gap-3 p-4">
        <div className="flex items-center gap-2">
          <div className="min-w-0 flex-1">
            <h3 className="font-medium text-sm">{t("Claude accounts")}</h3>
            <p className="text-muted-foreground text-xs">
              {t(
                "Each account is a separate claude.ai login. A Claude Code profile can use one of them; profiles without an account use the default login.",
              )}
            </p>
          </div>
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={loading}
            onClick={() => {
              void load().then(() => onChanged?.());
            }}
          >
            {loading ? <Loader2Icon className="animate-spin" /> : <RefreshCwIcon />}
            {t("Recheck")}
          </Button>
        </div>

        {accounts.map((a) => (
          <div key={a.id} className="grid gap-2 rounded-md border p-3">
            <div className="flex items-center gap-2">
              {editId === a.id ? (
                <>
                  <Input
                    value={editLabel}
                    maxLength={MAX_LABEL}
                    aria-label={t("Account label")}
                    onChange={(e) => setEditLabel(e.target.value)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter") void rename(a);
                      if (e.key === "Escape") setEditId(null);
                    }}
                  />
                  <Button
                    type="button"
                    size="icon"
                    variant="outline"
                    aria-label={t("Save")}
                    disabled={busy || !editLabel.trim()}
                    onClick={() => void rename(a)}
                  >
                    <CheckIcon />
                  </Button>
                  <Button
                    type="button"
                    size="icon"
                    variant="outline"
                    aria-label={t("Cancel")}
                    onClick={() => setEditId(null)}
                  >
                    <XIcon />
                  </Button>
                </>
              ) : (
                <>
                  <span className="min-w-0 flex-1 truncate font-medium text-sm">{a.label}</span>
                  <Badge variant="outline" className={a.logged_in ? "text-emerald-600" : "text-amber-600"}>
                    {a.logged_in ? t("Connected on this ARTEX server") : t("Sign-in required")}
                  </Badge>
                  <Button
                    type="button"
                    size="icon"
                    variant="outline"
                    aria-label={t("Rename account")}
                    onClick={() => {
                      setEditId(a.id);
                      setEditLabel(a.label);
                    }}
                  >
                    <PencilIcon />
                  </Button>
                  <Button
                    type="button"
                    size="icon"
                    variant="outline"
                    aria-label={t("Delete account")}
                    onClick={() => setDeleting(a)}
                  >
                    <Trash2Icon className="text-destructive" />
                  </Button>
                </>
              )}
            </div>
            {!a.logged_in && a.login_command && (
              <div className="flex items-center gap-2 text-xs">
                <code className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap rounded bg-muted px-2 py-1.5 font-mono">
                  {a.login_command}
                </code>
                <CopyButton text={a.login_command} />
              </div>
            )}
          </div>
        ))}
        {!loading && accounts.length === 0 && (
          <p className="text-muted-foreground text-xs">{t("No extra Claude accounts yet.")}</p>
        )}

        <div className="flex items-center gap-2">
          <Input
            value={newLabel}
            maxLength={MAX_LABEL}
            placeholder={t("Account label (e.g. Work)")}
            aria-label={t("Account label")}
            onChange={(e) => setNewLabel(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter") void add();
            }}
          />
          <Button type="button" size="sm" disabled={adding || !newLabel.trim()} onClick={() => void add()}>
            {adding ? <Loader2Icon className="animate-spin" /> : <PlusIcon />}
            {t("Add account")}
          </Button>
        </div>
        <p className="text-muted-foreground text-xs">
          {t("After adding an account, run its sign-in command on the host, then click Recheck.")}
        </p>
      </CardContent>

      <AlertDialog
        open={deleting !== null}
        onOpenChange={(o) => {
          if (!o && !busy) setDeleting(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Delete Claude account?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t(
                "This signs out and removes the stored login for {name}. Profiles using it fall back to the default login.",
                { name: deleting?.label ?? "" },
              )}
              {linkedProfiles.length > 0 && (
                <span className="mt-2 block font-medium text-amber-600 dark:text-amber-400">
                  {t(
                    "Used by: {names}. These profiles will lose their account and fall back to the default login, which may not be signed in.",
                    { names: linkedProfiles.map((x) => x.name).join(", ") },
                  )}
                </span>
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={busy}>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              disabled={busy}
              className="bg-destructive text-destructive-foreground hover:bg-destructive/90"
              onClick={(e) => {
                e.preventDefault();
                void confirmDelete();
              }}
            >
              {t("Delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
