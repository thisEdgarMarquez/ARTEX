package db

import "testing"

func TestGlobalEgressAllowlistCRUDAndNormalization(t *testing.T) {
	dsn := scratchDSN(t, "global_egress_allowlist")
	d, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()

	e, err := d.AddGlobalEgressEntry("domain", "*.Jarvis.Example.com", "email backend", true)
	if err != nil {
		t.Fatalf("AddGlobalEgressEntry: %v", err)
	}
	if e.Value != "jarvis.example.com" {
		t.Errorf("value = %q, want normalized lowercase domain without wildcard", e.Value)
	}

	if _, err := d.AddGlobalEgressEntry("cidr", "not-a-cidr", "", true); err == nil {
		t.Error("AddGlobalEgressEntry with invalid cidr: want error, got nil")
	}

	// A pasted full URL must collapse to its bare host (the jarvisapi incident:
	// a stored "https://host" never matches the policy's host-only comparison).
	urlEntry, err := d.AddGlobalEgressEntry("domain", "https://Jarvisfront-jtaxl.ondigitalocean.app/api?x=1", "", true)
	if err != nil {
		t.Fatalf("AddGlobalEgressEntry with a pasted URL: %v", err)
	}
	if urlEntry.Value != "jarvisfront-jtaxl.ondigitalocean.app" {
		t.Errorf("value = %q, want bare host with scheme/path/query stripped", urlEntry.Value)
	}
	if err := d.DeleteGlobalEgressEntry(urlEntry.ID); err != nil {
		t.Fatalf("DeleteGlobalEgressEntry(urlEntry): %v", err)
	}

	c, err := d.AddGlobalEgressEntry("cidr", "203.0.113.0/24", "oob server", true)
	if err != nil {
		t.Fatalf("AddGlobalEgressEntry cidr: %v", err)
	}

	entries, err := d.ListGlobalEgressAllowlist()
	if err != nil {
		t.Fatalf("ListGlobalEgressAllowlist: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}

	if err := d.ToggleGlobalEgressEntry(c.ID, false); err != nil {
		t.Fatalf("ToggleGlobalEgressEntry: %v", err)
	}

	domains, cidrs, err := d.EnabledGlobalEgressEntries()
	if err != nil {
		t.Fatalf("EnabledGlobalEgressEntries: %v", err)
	}
	if len(domains) != 1 || domains[0] != "jarvis.example.com" {
		t.Errorf("domains = %v, want [jarvis.example.com]", domains)
	}
	if len(cidrs) != 0 {
		t.Errorf("cidrs = %v, want none (disabled)", cidrs)
	}

	if err := d.DeleteGlobalEgressEntry(e.ID); err != nil {
		t.Fatalf("DeleteGlobalEgressEntry: %v", err)
	}
	entries, err = d.ListGlobalEgressAllowlist()
	if err != nil {
		t.Fatalf("ListGlobalEgressAllowlist after delete: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries after delete = %d, want 1", len(entries))
	}
}

func TestTaskEgressGrantsIncludesGlobalAllowlist(t *testing.T) {
	dsn := scratchDSN(t, "egress_grants_global")
	d, err := Open(dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer d.Close()

	var expID, taskID int64
	if err := d.QueryRow(`INSERT INTO explorations(goal) VALUES ('global grant fixture') RETURNING id`).Scan(&expID); err != nil {
		t.Fatalf("insert exploration: %v", err)
	}
	if err := d.QueryRow(`INSERT INTO tasks(name, description, goal, exploration_id) VALUES ('global-grants', 'global-grants', 'global-grants', $1) RETURNING id`, expID).Scan(&taskID); err != nil {
		t.Fatalf("insert task: %v", err)
	}

	if _, err := d.AddGlobalEgressEntry("domain", "*.jarvisapi.example", "email backend", true); err != nil {
		t.Fatalf("AddGlobalEgressEntry: %v", err)
	}
	disabled, err := d.AddGlobalEgressEntry("domain", "disabled.example", "", false)
	if err != nil {
		t.Fatalf("AddGlobalEgressEntry disabled: %v", err)
	}
	_ = disabled

	grants, err := d.TaskEgressGrants(taskID)
	if err != nil {
		t.Fatalf("TaskEgressGrants: %v", err)
	}
	var sawGlobal, sawDisabled bool
	for _, g := range grants {
		if g.Kind == "domain" && g.Value == "jarvisapi.example" {
			sawGlobal = true
		}
		if g.Kind == "domain" && g.Value == "disabled.example" {
			sawDisabled = true
		}
	}
	if !sawGlobal {
		t.Errorf("grants %v missing the enabled global allowlist domain", grants)
	}
	if sawDisabled {
		t.Errorf("grants %v must not include the disabled global allowlist domain", grants)
	}
}
