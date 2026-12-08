-- Global egress allowlist: domains and CIDRs every task's sandboxed worker
-- can reach over HTTP, independent of that task's own Task Scope. Meant for
-- an operator's own tool-backend infrastructure (e.g. a custom HTTP tool
-- that calls a fixed API the operator controls), not pentest targets --
-- those stay scoped per task via task_scope/task_scope_egress.
--
-- A stored domain already covers its subdomains (same suffix match as
-- task_scope/sandbox policy), so there is no separate root/subdomain kind.
CREATE TABLE IF NOT EXISTS global_egress_allowlist (
    id         BIGSERIAL PRIMARY KEY,
    enabled    BOOLEAN NOT NULL DEFAULT true,
    kind       TEXT NOT NULL CHECK (kind IN ('domain', 'cidr')),
    value      TEXT NOT NULL,
    note       TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (kind, value)
);
