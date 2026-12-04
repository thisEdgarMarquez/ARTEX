package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
)

// Versioned migrations, applied by Open after schema.sql (rules in the package
// comment, db.go).
//
//go:embed migrations/*.sql
var embeddedMigrationFiles embed.FS

// Embedded migration files that EnsureLLMRecordsTable / EnsureLLMUsageTable
// re-run on demand.
const (
	llmRecordsMigration         = "0001_llm_records.sql"
	llmUsageMigration           = "0002_llm_usage.sql"
	legacySubscriptionMigration = "0016_subscription_profiles.sql"
	subscriptionMigration       = "0027_subscription_profiles.sql"
	accountsMigration           = "0028_subscription_accounts.sql"
	egressMigration             = "0024_task_scope_egress.sql"
	// Upstream migrations that claimed 0025/0026 out from under the fork's
	// second attempt at those numbers (see forkIntermediate* below).
	companyScopeApprovedMigration       = "0025_company_scope_approved.sql"
	assetInterceptDomainSuffixMigration = "0026_asset_intercept_domain_suffix.sql"

	// subscriptionVersion is where subscription profiles live now that upstream
	// owns 0024 (task_scope_egress), 0025 (company_scope_approved) and 0026
	// (asset_intercept_domain_suffix). Upstream has since also claimed 0028 and
	// 0029 (see below); subscriptionVersion, subscriptionMigration and
	// accountsMigration must NOT change — upgradeLegacySubscriptionMigration,
	// upgradeForkNumbering and upgradeForkNumbering2 still key off these exact
	// values to detect and finish their own (now historical) renumbering work on
	// any database that has not passed through them yet. Subscription profiles
	// itself keeps living at 0027 forever: upstream never claimed that number.
	subscriptionVersion = 27
	// Names under which fork databases recorded these files before the first
	// renumber (24/25, when upstream had only taken 0024).
	forkOldSubscriptionName = "0024_subscription_profiles.sql"
	forkOldAccountsName     = "0025_subscription_accounts.sql"
	// Names under which fork databases recorded these files after the first
	// renumber (25/26) and before the second one (27/28, this merge), once
	// upstream also took 0025 and 0026.
	forkIntermediateSubscriptionName = "0025_subscription_profiles.sql"
	forkIntermediateAccountsName     = "0026_subscription_accounts.sql"

	// Upstream claimed 0028 and 0029 too, for proxy_pool and users — the exact
	// numbers subscription accounts and the fork's own intercept_pending_summary
	// (unrelated to subscriptions; it just happened to land on 0029 next)
	// already used. See upgradeForkNumbering3.
	proxyPoolMigration                = "0028_proxy_pool.sql"
	usersMigration                    = "0029_users.sql"
	newAccountsVersion                = 30
	newAccountsMigration              = "0030_subscription_accounts.sql"
	interceptPendingSummaryVersion    = 31
	interceptPendingSummaryMigration  = "0031_intercept_pending_summary.sql"
	// forkInterceptPendingSummaryName is the name fork databases recorded this
	// migration under before this renumber. accountsMigration (unchanged, still
	// "0028_subscription_accounts.sql") doubles as the old name for accounts.
	forkInterceptPendingSummaryName = "0029_intercept_pending_summary.sql"
)

// migrationsFS is the embedded migrations directory, rooted so file names are
// the bare NNNN_slug.sql names.
func migrationsFS() fs.FS {
	sub, err := fs.Sub(embeddedMigrationFiles, "migrations")
	if err != nil {
		panic(err) // the embed pattern guarantees the directory exists
	}
	return sub
}

const schemaMigrationsTable = `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT,
    checksum   TEXT,
    applied_at TIMESTAMPTZ DEFAULT now()
);
`

var migrationNameRE = regexp.MustCompile(`^([0-9]{4})_[a-z0-9_]+\.sql$`)

type migration struct {
	version  int
	name     string // file name, e.g. 0001_llm_records.sql
	sql      string
	checksum string // hex SHA-256 of the file content
}

// loadMigrations reads every *.sql file at the root of fsys, sorted by version.
// A .sql file that does not follow NNNN_slug.sql, or a duplicated version, is
// an error so a typo cannot silently skip a migration.
func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	var out []migration
	seen := map[int]string{}
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".sql" {
			continue
		}
		m := migrationNameRE.FindStringSubmatch(e.Name())
		if m == nil {
			return nil, fmt.Errorf("migration file %s: name must be NNNN_slug.sql", e.Name())
		}
		version, _ := strconv.Atoi(m[1])
		if version == 0 {
			return nil, fmt.Errorf("migration file %s: version must be > 0", e.Name())
		}
		if prev, dup := seen[version]; dup {
			return nil, fmt.Errorf("migration version %04d is used by both %s and %s", version, prev, e.Name())
		}
		seen[version] = e.Name()
		content, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		sum := sha256.Sum256(content)
		out = append(out, migration{version: version, name: e.Name(), sql: string(content), checksum: hex.EncodeToString(sum[:])})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].version < out[j].version })
	return out, nil
}

// applyMigrations brings the database up to the migrations in fsys. conn must
// be the connection that holds the schema advisory lock (see Open); every
// statement runs on it, so nothing here waits on that lock again.
//
// It fails closed before applying anything when the database records a version
// this binary does not ship, or an applied migration whose name or checksum
// differs from the file, or a pending migration is older than the newest
// applied one. Each pending migration then runs in its own
// transaction together with its schema_migrations row; a failure rolls that one
// back and stops, leaving earlier migrations applied.
func applyMigrations(ctx context.Context, conn *sql.Conn, fsys fs.FS) error {
	migrations, err := loadMigrations(fsys)
	if err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, schemaMigrationsTable); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	if err := upgradeLegacySubscriptionMigration(ctx, conn, migrations); err != nil {
		return fmt.Errorf("upgrade legacy subscription migration: %w", err)
	}
	if err := upgradeForkNumbering(ctx, conn, migrations); err != nil {
		return fmt.Errorf("renumber fork subscription migrations: %w", err)
	}
	if err := upgradeForkNumbering2(ctx, conn, migrations); err != nil {
		return fmt.Errorf("renumber fork subscription migrations again: %w", err)
	}
	if err := upgradeForkNumbering3(ctx, conn, migrations); err != nil {
		return fmt.Errorf("renumber fork subscription accounts and intercept pending summary: %w", err)
	}

	type appliedRow struct{ name, checksum string }
	applied := map[int]appliedRow{}
	rows, err := conn.QueryContext(ctx, `SELECT version, COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	var appliedVersions []int
	for rows.Next() {
		var v int
		var r appliedRow
		if err := rows.Scan(&v, &r.name, &r.checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read schema_migrations: %w", err)
		}
		applied[v] = r
		appliedVersions = append(appliedVersions, v)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read schema_migrations: %w", err)
	}

	byVersion := map[int]migration{}
	for _, m := range migrations {
		byVersion[m.version] = m
	}
	for _, v := range appliedVersions {
		r := applied[v]
		m, ok := byVersion[v]
		if !ok {
			return fmt.Errorf("migration %04d (%s) is applied in the database but missing from this binary", v, r.name)
		}
		if r.name != m.name {
			return fmt.Errorf("migration %04d: database records file %s but this binary has %s", v, r.name, m.name)
		}
		if r.checksum != m.checksum {
			return fmt.Errorf("migration %04d (%s): checksum changed since it was applied (database %s, file %s); published migrations must not be edited", v, m.name, r.checksum, m.checksum)
		}
	}

	// A pending version below the newest applied one would run out of order on
	// this database: refuse it before writing anything.
	if len(appliedVersions) > 0 {
		maxVersion := appliedVersions[len(appliedVersions)-1]
		for _, m := range migrations {
			if _, done := applied[m.version]; !done && m.version < maxVersion {
				return fmt.Errorf("migration %s (%04d) is older than the applied migration %s (%04d); migrations must be appended, never inserted",
					m.name, m.version, applied[maxVersion].name, maxVersion)
			}
		}
	}

	for _, m := range migrations {
		if _, done := applied[m.version]; done {
			continue
		}
		if err := applyMigration(ctx, conn, m); err != nil {
			return fmt.Errorf("migration %04d (%s): %w", m.version, m.name, err)
		}
	}
	return nil
}

// The fork shipped subscription profiles as 0016 and later as 0018 before
// upstream assigned those versions to other changes (0020 to 0026 went to
// chat-bridge, planner, target-gate, scope-approval, task-scope-egress,
// company-scope-approval and asset-intercept migrations). Reconcile only the
// exact published SQL and complete history up to the subscription version.
// Moving that row to subscriptionVersion and applying the missing upstream
// migrations share one transaction, so a failure leaves the old fork record
// intact.
func upgradeLegacySubscriptionMigration(ctx context.Context, conn *sql.Conn, migrations []migration) error {
	byVersion := make(map[int]migration, len(migrations))
	for _, m := range migrations {
		byVersion[m.version] = m
	}
	subscription, ok := byVersion[subscriptionVersion]
	if !ok || subscription.name != subscriptionMigration {
		return nil // older/custom manifests, including the old fork manifest
	}
	legacyNames := map[int]string{
		16: legacySubscriptionMigration,
		18: "0018_subscription_profiles.sql",
	}
	upstreamNames := map[int]string{
		16: "0016_chat_bridge_access.sql",
		17: "0017_legacy_fact_capture_provenance.sql",
		18: "0018_chat_bridge_share_text.sql",
		19: "0019_chat_bridge_approvals.sql",
		20: "0020_chat_bridge_chat_type_backfill.sql",
		21: "0021_planner_progress.sql",
		22: "0022_target_gate_backfill.sql",
		23: "0023_task_scope_operator_approval.sql",
		24: egressMigration,
		25: companyScopeApprovedMigration,
		26: assetInterceptDomainSuffixMigration,
	}
	legacyVersion := 0
	var legacyChecksum string
	for _, version := range []int{16, 18} {
		var name, checksum string
		err := conn.QueryRowContext(ctx, `SELECT COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations WHERE version=$1`, version).Scan(&name, &checksum)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return fmt.Errorf("read version %d: %w", version, err)
		}
		if name == legacyNames[version] {
			legacyVersion, legacyChecksum = version, checksum
			break
		}
	}
	if legacyVersion == 0 {
		return nil
	}
	if legacyChecksum != subscription.checksum {
		return fmt.Errorf("legacy subscription migration checksum differs from %s", subscription.name)
	}
	for version := legacyVersion; version < subscription.version; version++ {
		m, ok := byVersion[version]
		if !ok || m.name != upstreamNames[version] {
			return fmt.Errorf("current migration manifest lacks upstream version %d", version)
		}
	}

	rows, err := conn.QueryContext(ctx, `SELECT version, COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	expected := 1
	for rows.Next() {
		var version int
		var appliedName, appliedChecksum string
		if err := rows.Scan(&version, &appliedName, &appliedChecksum); err != nil {
			rows.Close()
			return fmt.Errorf("read applied migrations: %w", err)
		}
		if version != expected || version > legacyVersion {
			rows.Close()
			return fmt.Errorf("legacy subscription migration requires applied versions 1 through %d in order", legacyVersion)
		}
		if version < legacyVersion {
			m, ok := byVersion[version]
			if !ok || appliedName != m.name || appliedChecksum != m.checksum {
				rows.Close()
				return fmt.Errorf("legacy subscription migration: applied version %04d name or checksum differs from this binary", version)
			}
		} else if appliedName != legacyNames[legacyVersion] || appliedChecksum != subscription.checksum {
			rows.Close()
			return fmt.Errorf("legacy subscription migration: version %d name or checksum changed", legacyVersion)
		}
		expected++
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if expected != legacyVersion+1 {
		return fmt.Errorf("legacy subscription migration requires applied versions 1 through %d in order", legacyVersion)
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	result, err := tx.ExecContext(ctx, `UPDATE schema_migrations SET version=$1, name=$2 WHERE version=$3 AND name=$4 AND checksum=$5`, subscription.version, subscription.name, legacyVersion, legacyNames[legacyVersion], legacyChecksum)
	if err != nil {
		return fmt.Errorf("move subscription record to version %d: %w", subscription.version, err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("move subscription record to version %d: expected one row, got %d (%v)", subscription.version, n, err)
	}
	for version := legacyVersion; version < subscription.version; version++ {
		m := byVersion[version]
		// No args lets pgx execute the migration's multiple SQL statements.
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("apply %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, checksum) VALUES ($1, $2, $3)`, m.version, m.name, m.checksum); err != nil {
			return fmt.Errorf("record %s: %w", m.name, err)
		}
	}
	return tx.Commit()
}

// The fork briefly numbered subscription profiles 0024 and subscription
// accounts 0025 before upstream took 0024 for task_scope_egress. Upstream's
// numbers never change, so fork databases recorded as 24/25 are moved to 25/26
// (25 first, to avoid the primary key clash) and upstream's 0024 is applied and
// recorded, all in one transaction. Any deviation from the exact published
// history is an error and nothing is changed.
//
// The rows land under forkIntermediateSubscriptionName/forkIntermediateAccountsName
// here, not under subscriptionMigration/accountsMigration: those constants now
// point at 0027/0028 (upstream has since also taken 0025/0026 — see
// upgradeForkNumbering2, which picks up exactly the 25/26 state this function
// leaves behind and finishes the job).
func upgradeForkNumbering(ctx context.Context, conn *sql.Conn, migrations []migration) error {
	var name string
	err := conn.QueryRowContext(ctx, `SELECT COALESCE(name,'') FROM schema_migrations WHERE version=24`).Scan(&name)
	if err == sql.ErrNoRows || (err == nil && name != forkOldSubscriptionName) {
		return nil // fresh, upstream-only or already renumbered
	}
	if err != nil {
		return fmt.Errorf("read version 24: %w", err)
	}
	byVersion := make(map[int]migration, len(migrations))
	for _, m := range migrations {
		byVersion[m.version] = m
	}
	egress, ok1 := byVersion[24]
	subscription, ok2 := byVersion[subscriptionVersion]
	// accountsMigration (0028) has since moved to newAccountsVersion (see
	// upgradeForkNumbering3); its checksum, needed below, now lives there.
	accounts, ok3 := byVersion[newAccountsVersion]
	if !ok1 || !ok2 || !ok3 || egress.name != egressMigration || subscription.name != subscriptionMigration || accounts.name != newAccountsMigration {
		return nil // manifest without the renumbered fork migrations
	}

	rows, err := conn.QueryContext(ctx, `SELECT version, COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	type row struct {
		version        int
		name, checksum string
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.version, &r.name, &r.checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read applied migrations: %w", err)
		}
		got = append(got, r)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if len(got) != 24 && len(got) != 25 {
		return fmt.Errorf("expected applied versions 1 through 24 (or 25) in order, found %d rows", len(got))
	}
	for i, r := range got {
		if r.version != i+1 {
			return fmt.Errorf("expected applied versions 1 through %d in order, found gap or extra at version %d", len(got), r.version)
		}
		var wantName, wantSum string
		switch r.version {
		case 24:
			wantName, wantSum = forkOldSubscriptionName, subscription.checksum
		case 25:
			wantName, wantSum = forkOldAccountsName, accounts.checksum
		default:
			m, ok := byVersion[r.version]
			if !ok {
				return fmt.Errorf("applied version %04d is missing from this binary", r.version)
			}
			wantName, wantSum = m.name, m.checksum
		}
		if r.name != wantName {
			return fmt.Errorf("applied version %04d: database records %s, expected %s", r.version, r.name, wantName)
		}
		if r.checksum != wantSum {
			return fmt.Errorf("applied version %04d (%s): checksum differs from this binary (database %s, file %s)", r.version, r.name, r.checksum, wantSum)
		}
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	move := func(from, to int, oldName, newName, checksum string) error {
		res, err := tx.ExecContext(ctx, `UPDATE schema_migrations SET version=$1, name=$2 WHERE version=$3 AND name=$4 AND checksum=$5`, to, newName, from, oldName, checksum)
		if err != nil {
			return fmt.Errorf("move version %d to %d: %w", from, to, err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("move version %d to %d: expected one row, got %d (%v)", from, to, n, err)
		}
		return nil
	}
	if len(got) == 25 {
		if err := move(25, 26, forkOldAccountsName, forkIntermediateAccountsName, accounts.checksum); err != nil {
			return err
		}
	}
	if err := move(24, 25, forkOldSubscriptionName, forkIntermediateSubscriptionName, subscription.checksum); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, egress.sql); err != nil {
		return fmt.Errorf("apply %s: %w", egress.name, err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, checksum) VALUES ($1, $2, $3)`, egress.version, egress.name, egress.checksum); err != nil {
		return fmt.Errorf("record %s: %w", egress.name, err)
	}
	return tx.Commit()
}

// Upstream advanced again and took 0025 and 0026 too — the exact numbers
// upgradeForkNumbering had just moved the fork's subscription profiles and
// subscription accounts migrations to. upgradeForkNumbering is atomic, so a
// database that ran it has both rows (or just the profiles row, if it never
// ran the accounts migration) under the intermediate names; nothing in
// between is possible. Fork databases recorded as 25/26 under those
// intermediate names are moved again, to 27/28 (28 first, to avoid the
// primary key clash), and upstream's 0025 and 0026 are applied and recorded,
// all in one transaction. Any deviation from the exact published history is
// an error and nothing is changed.
func upgradeForkNumbering2(ctx context.Context, conn *sql.Conn, migrations []migration) error {
	var name string
	err := conn.QueryRowContext(ctx, `SELECT COALESCE(name,'') FROM schema_migrations WHERE version=25`).Scan(&name)
	if err == sql.ErrNoRows || (err == nil && name != forkIntermediateSubscriptionName) {
		return nil // fresh, upstream-only or already renumbered
	}
	if err != nil {
		return fmt.Errorf("read version 25: %w", err)
	}
	byVersion := make(map[int]migration, len(migrations))
	for _, m := range migrations {
		byVersion[m.version] = m
	}
	companyScope, ok1 := byVersion[25]
	assetIntercept, ok2 := byVersion[26]
	subscription, ok3 := byVersion[subscriptionVersion]
	// accountsMigration (0028) has since moved to newAccountsVersion (see
	// upgradeForkNumbering3); its checksum, needed below, now lives there. This
	// function still lands the row at the literal version subscriptionVersion+1
	// under the name accountsMigration — upgradeForkNumbering3 picks it up from
	// exactly there.
	accounts, ok4 := byVersion[newAccountsVersion]
	if !ok1 || !ok2 || !ok3 || !ok4 ||
		companyScope.name != companyScopeApprovedMigration || assetIntercept.name != assetInterceptDomainSuffixMigration ||
		subscription.name != subscriptionMigration || accounts.name != newAccountsMigration {
		return nil // manifest without the renumbered fork migrations
	}

	rows, err := conn.QueryContext(ctx, `SELECT version, COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	type row struct {
		version        int
		name, checksum string
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.version, &r.name, &r.checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read applied migrations: %w", err)
		}
		got = append(got, r)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if len(got) != 25 && len(got) != 26 {
		return fmt.Errorf("expected applied versions 1 through 25 (or 26) in order, found %d rows", len(got))
	}
	for i, r := range got {
		if r.version != i+1 {
			return fmt.Errorf("expected applied versions 1 through %d in order, found gap or extra at version %d", len(got), r.version)
		}
		var wantName, wantSum string
		switch r.version {
		case 25:
			wantName, wantSum = forkIntermediateSubscriptionName, subscription.checksum
		case 26:
			wantName, wantSum = forkIntermediateAccountsName, accounts.checksum
		default:
			m, ok := byVersion[r.version]
			if !ok {
				return fmt.Errorf("applied version %04d is missing from this binary", r.version)
			}
			wantName, wantSum = m.name, m.checksum
		}
		if r.name != wantName {
			return fmt.Errorf("applied version %04d: database records %s, expected %s", r.version, r.name, wantName)
		}
		if r.checksum != wantSum {
			return fmt.Errorf("applied version %04d (%s): checksum differs from this binary (database %s, file %s)", r.version, r.name, r.checksum, wantSum)
		}
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	move := func(from, to int, oldName, newName, checksum string) error {
		res, err := tx.ExecContext(ctx, `UPDATE schema_migrations SET version=$1, name=$2 WHERE version=$3 AND name=$4 AND checksum=$5`, to, newName, from, oldName, checksum)
		if err != nil {
			return fmt.Errorf("move version %d to %d: %w", from, to, err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("move version %d to %d: expected one row, got %d (%v)", from, to, n, err)
		}
		return nil
	}
	apply := func(m migration) error {
		// No args lets pgx execute the migration's multiple SQL statements.
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("apply %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, checksum) VALUES ($1, $2, $3)`, m.version, m.name, m.checksum); err != nil {
			return fmt.Errorf("record %s: %w", m.name, err)
		}
		return nil
	}
	if len(got) == 26 {
		if err := move(26, subscriptionVersion+1, forkIntermediateAccountsName, accountsMigration, accounts.checksum); err != nil {
			return err
		}
	}
	if err := move(25, subscriptionVersion, forkIntermediateSubscriptionName, subscription.name, subscription.checksum); err != nil {
		return err
	}
	if err := apply(companyScope); err != nil {
		return err
	}
	if err := apply(assetIntercept); err != nil {
		return err
	}
	return tx.Commit()
}

// Upstream claimed 0028 and 0029 too, for proxy_pool and users — the exact
// numbers the fork's subscription accounts and its own (subscription-unrelated)
// intercept_pending_summary migration already used. Subscription profiles at
// 0027 is untouched: upstream never claimed that number, so a database there
// needs no change for it. Fork databases with subscription accounts applied at
// 0028 move it to 0030 (its own intercept_pending_summary, if also applied, at
// 0029 moves to 0031 first, to avoid the primary key clash), and upstream's
// 0028 (proxy_pool) and 0029 (users) — which the fork never had — are applied
// and recorded, all in one transaction. Any deviation from the exact published
// history is an error and nothing is changed.
func upgradeForkNumbering3(ctx context.Context, conn *sql.Conn, migrations []migration) error {
	var name string
	err := conn.QueryRowContext(ctx, `SELECT COALESCE(name,'') FROM schema_migrations WHERE version=$1`, subscriptionVersion+1).Scan(&name)
	if err == sql.ErrNoRows || (err == nil && name != accountsMigration) {
		return nil // fresh, upstream-only, never reached accounts, or already renumbered
	}
	if err != nil {
		return fmt.Errorf("read version %d: %w", subscriptionVersion+1, err)
	}
	byVersion := make(map[int]migration, len(migrations))
	for _, m := range migrations {
		byVersion[m.version] = m
	}
	proxyPool, ok1 := byVersion[subscriptionVersion+1]
	users, ok2 := byVersion[subscriptionVersion+2]
	newAccounts, ok3 := byVersion[newAccountsVersion]
	ips, ok4 := byVersion[interceptPendingSummaryVersion]
	if !ok1 || !ok2 || !ok3 || !ok4 ||
		proxyPool.name != proxyPoolMigration || users.name != usersMigration ||
		newAccounts.name != newAccountsMigration || ips.name != interceptPendingSummaryMigration {
		return nil // manifest without the renumbered fork migrations
	}

	rows, err := conn.QueryContext(ctx, `SELECT version, COALESCE(name,''), COALESCE(checksum,'') FROM schema_migrations ORDER BY version`)
	if err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	type row struct {
		version        int
		name, checksum string
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.version, &r.name, &r.checksum); err != nil {
			rows.Close()
			return fmt.Errorf("read applied migrations: %w", err)
		}
		got = append(got, r)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("read applied migrations: %w", err)
	}
	if len(got) != subscriptionVersion+1 && len(got) != subscriptionVersion+2 {
		return fmt.Errorf("expected applied versions 1 through %d or %d in order, found %d rows", subscriptionVersion+1, subscriptionVersion+2, len(got))
	}
	for i, r := range got {
		if r.version != i+1 {
			return fmt.Errorf("expected applied versions 1 through %d in order, found gap or extra at version %d", len(got), r.version)
		}
		var wantName, wantSum string
		switch r.version {
		case subscriptionVersion + 1:
			wantName, wantSum = accountsMigration, newAccounts.checksum
		case subscriptionVersion + 2:
			wantName, wantSum = forkInterceptPendingSummaryName, ips.checksum
		default:
			m, ok := byVersion[r.version]
			if !ok {
				return fmt.Errorf("applied version %04d is missing from this binary", r.version)
			}
			wantName, wantSum = m.name, m.checksum
		}
		if r.name != wantName {
			return fmt.Errorf("applied version %04d: database records %s, expected %s", r.version, r.name, wantName)
		}
		if r.checksum != wantSum {
			return fmt.Errorf("applied version %04d (%s): checksum differs from this binary (database %s, file %s)", r.version, r.name, r.checksum, wantSum)
		}
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	move := func(from, to int, oldName, newName, checksum string) error {
		res, err := tx.ExecContext(ctx, `UPDATE schema_migrations SET version=$1, name=$2 WHERE version=$3 AND name=$4 AND checksum=$5`, to, newName, from, oldName, checksum)
		if err != nil {
			return fmt.Errorf("move version %d to %d: %w", from, to, err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("move version %d to %d: expected one row, got %d (%v)", from, to, n, err)
		}
		return nil
	}
	apply := func(m migration) error {
		// No args lets pgx execute the migration's multiple SQL statements.
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("apply %s: %w", m.name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, checksum) VALUES ($1, $2, $3)`, m.version, m.name, m.checksum); err != nil {
			return fmt.Errorf("record %s: %w", m.name, err)
		}
		return nil
	}
	hasIPS := len(got) == subscriptionVersion+2
	if hasIPS {
		if err := move(subscriptionVersion+2, interceptPendingSummaryVersion, forkInterceptPendingSummaryName, ips.name, ips.checksum); err != nil {
			return err
		}
	}
	if err := move(subscriptionVersion+1, newAccountsVersion, accountsMigration, newAccounts.name, newAccounts.checksum); err != nil {
		return err
	}
	if err := apply(proxyPool); err != nil {
		return err
	}
	if err := apply(users); err != nil {
		return err
	}
	if !hasIPS {
		if err := apply(ips); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func applyMigration(ctx context.Context, conn *sql.Conn, m migration) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	// No args: pgx sends it over the simple protocol, which allows several statements.
	if _, err := tx.ExecContext(ctx, m.sql); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, name, checksum) VALUES ($1, $2, $3)`, m.version, m.name, m.checksum); err != nil {
		return fmt.Errorf("record: %w", err)
	}
	return tx.Commit()
}

// execEmbeddedMigration re-runs one embedded (idempotent) migration file in its
// own transaction under the schema lock. It does not touch schema_migrations.
// The lock is taken on a pooled connection, so this must never be called from
// inside Open's withSchemaMigrationLock callback: it would wait on the lock
// that callback's connection holds.
func (d *DB) execEmbeddedMigration(name string) error {
	content, err := fs.ReadFile(migrationsFS(), name)
	if err != nil {
		return err
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := coordinateWithSchemaMigration(tx); err != nil {
		return err
	}
	if _, err := tx.Exec(string(content)); err != nil {
		return err
	}
	return tx.Commit()
}
