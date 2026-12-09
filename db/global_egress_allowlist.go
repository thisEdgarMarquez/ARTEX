package db

import (
	"fmt"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// GlobalEgressEntry is one operator-registered domain or CIDR every task's
// sandboxed worker may reach over HTTP, independent of that task's own Task
// Scope. Meant for the operator's own tool-backend infrastructure (a custom
// HTTP tool calling a fixed API the operator controls), not pentest targets
// -- those stay scoped per task via task_scope/task_scope_egress.
type GlobalEgressEntry struct {
	ID        int64     `json:"id"`
	Enabled   bool      `json:"enabled"`
	Kind      string    `json:"kind"` // domain|cidr
	Value     string    `json:"value"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListGlobalEgressAllowlist returns every registered entry, newest first.
func (d *DB) ListGlobalEgressAllowlist() ([]GlobalEgressEntry, error) {
	rows, err := d.Query(`SELECT id, enabled, kind, value, note, created_at, updated_at FROM global_egress_allowlist ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GlobalEgressEntry
	for rows.Next() {
		var e GlobalEgressEntry
		if err := rows.Scan(&e.ID, &e.Enabled, &e.Kind, &e.Value, &e.Note, &e.CreatedAt, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// EnabledGlobalEgressEntries returns only the enabled entries, split by kind
// and normalized, for the egress policy builders (sandbox proxy + target
// gate) to merge into their per-task allowlist.
func (d *DB) EnabledGlobalEgressEntries() (domains, cidrs []string, err error) {
	entries, err := d.ListGlobalEgressAllowlist()
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if !e.Enabled {
			continue
		}
		switch e.Kind {
		case "domain":
			domains = append(domains, e.Value)
		case "cidr":
			cidrs = append(cidrs, e.Value)
		}
	}
	return domains, cidrs, nil
}

// ValidGlobalEgressEntry normalizes and validates kind/value the same way
// task scope / asset interception do: domains are lower-cased with any
// leading "*."/"." stripped (a stored domain already covers its subdomains,
// matching sandbox/policy.go's suffix match), CIDRs are parsed and masked.
func ValidGlobalEgressEntry(kind, value string) (string, string, error) {
	kind = strings.ToLower(strings.TrimSpace(kind))
	value = strings.TrimSpace(value)
	switch kind {
	case "domain":
		value = strings.ToLower(value)
		// A pasted full URL ("https://api.example.com/path") would otherwise be
		// stored verbatim and never match the bare host the policy compares
		// against (#jarvisapi incident): keep just the host.
		if strings.Contains(value, "://") {
			if u, err := url.Parse(value); err == nil && u.Hostname() != "" {
				value = u.Hostname()
			}
		} else if i := strings.IndexAny(value, "/?#"); i >= 0 {
			value = value[:i]
		}
		value = strings.TrimPrefix(value, "*.")
		value = strings.TrimPrefix(value, ".")
		if value == "" {
			return "", "", fmt.Errorf("domain cannot be empty")
		}
	case "cidr":
		p, err := netip.ParsePrefix(value)
		if err != nil {
			return "", "", fmt.Errorf("cidr is not a valid network (e.g. 203.0.113.0/24): %s", value)
		}
		value = p.Masked().String()
	default:
		return "", "", fmt.Errorf("kind must be %q or %q", "domain", "cidr")
	}
	return kind, value, nil
}

// AddGlobalEgressEntry registers (or updates, on a kind+value conflict) a
// domain or CIDR for every task's sandboxed worker to reach.
func (d *DB) AddGlobalEgressEntry(kind, value, note string, enabled bool) (GlobalEgressEntry, error) {
	kind, value, err := ValidGlobalEgressEntry(kind, value)
	if err != nil {
		return GlobalEgressEntry{}, err
	}
	var e GlobalEgressEntry
	err = d.QueryRow(`
INSERT INTO global_egress_allowlist (kind, value, note, enabled)
VALUES ($1, $2, $3, $4)
ON CONFLICT (kind, value) DO UPDATE SET note = EXCLUDED.note, enabled = EXCLUDED.enabled, updated_at = now()
RETURNING id, enabled, kind, value, note, created_at, updated_at`, kind, value, note, enabled).
		Scan(&e.ID, &e.Enabled, &e.Kind, &e.Value, &e.Note, &e.CreatedAt, &e.UpdatedAt)
	return e, err
}

// UpdateGlobalEgressEntry replaces an existing entry's fields by id.
func (d *DB) UpdateGlobalEgressEntry(id int64, kind, value, note string, enabled bool) (GlobalEgressEntry, error) {
	kind, value, err := ValidGlobalEgressEntry(kind, value)
	if err != nil {
		return GlobalEgressEntry{}, err
	}
	var e GlobalEgressEntry
	err = d.QueryRow(`
UPDATE global_egress_allowlist
SET kind = $2, value = $3, note = $4, enabled = $5, updated_at = now()
WHERE id = $1
RETURNING id, enabled, kind, value, note, created_at, updated_at`, id, kind, value, note, enabled).
		Scan(&e.ID, &e.Enabled, &e.Kind, &e.Value, &e.Note, &e.CreatedAt, &e.UpdatedAt)
	return e, err
}

// DeleteGlobalEgressEntry removes one entry by id.
func (d *DB) DeleteGlobalEgressEntry(id int64) error {
	_, err := d.Exec(`DELETE FROM global_egress_allowlist WHERE id = $1`, id)
	return err
}

// ToggleGlobalEgressEntry flips one entry's enabled flag without touching
// kind/value/note.
func (d *DB) ToggleGlobalEgressEntry(id int64, enabled bool) error {
	_, err := d.Exec(`UPDATE global_egress_allowlist SET enabled = $2, updated_at = now() WHERE id = $1`, id, enabled)
	return err
}
