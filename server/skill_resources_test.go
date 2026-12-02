package server

import (
	"os"
	"path/filepath"
	"testing"
)

// buildFixtureSkill lays out a skill directory with a SKILL.md, a resource
// script, an excluded node_modules file, and a symlink pointing outside the
// skill — exactly the cases syncSkillResources must handle.
func buildFixtureSkill(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	skillDir := filepath.Join(dir, "api-recon")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(skillDir, "scripts"), 0o755))
	must(os.MkdirAll(filepath.Join(skillDir, "wordlists"), 0o755))
	must(os.MkdirAll(filepath.Join(skillDir, "scripts", "node_modules"), 0o755))
	must(os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# instructions"), 0o644))
	must(os.WriteFile(filepath.Join(skillDir, "scripts", "harvest.py"), []byte("print('hi')"), 0o644))
	must(os.WriteFile(filepath.Join(skillDir, "wordlists", "api.txt"), []byte("admin\n"), 0o644))
	must(os.WriteFile(filepath.Join(skillDir, "scripts", "node_modules", "pkg.js"), []byte("module.exports={}"), 0o644))
	outsideTarget := filepath.Join(dir, "outside-secret.txt")
	must(os.WriteFile(outsideTarget, []byte("should never be copied"), 0o644))
	must(os.Symlink(outsideTarget, filepath.Join(skillDir, "scripts", "escape-link")))
	return skillDir
}

func TestSyncSkillResourcesCopiesExcludesAndSkipsSymlinks(t *testing.T) {
	skillDir := buildFixtureSkill(t)
	workDir := t.TempDir()

	if err := syncSkillResources(skillDir, workDir); err != nil {
		t.Fatalf("syncSkillResources: %v", err)
	}
	dest := filepath.Join(workDir, "skills", "api-recon")

	readFile := func(rel string) string {
		b, err := os.ReadFile(filepath.Join(dest, rel))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}
	if got := readFile("scripts/harvest.py"); got != "print('hi')" {
		t.Fatalf("scripts/harvest.py = %q", got)
	}
	if got := readFile("wordlists/api.txt"); got != "admin\n" {
		t.Fatalf("wordlists/api.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dest, "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("SKILL.md must not be copied, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "scripts", "node_modules")); !os.IsNotExist(err) {
		t.Fatalf("node_modules must not be copied, stat err = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dest, "scripts", "escape-link")); !os.IsNotExist(err) {
		t.Fatalf("symlink must not be copied, lstat err = %v", err)
	}
}

func TestSyncSkillResourcesIsIdempotent(t *testing.T) {
	skillDir := buildFixtureSkill(t)
	workDir := t.TempDir()

	if err := syncSkillResources(skillDir, workDir); err != nil {
		t.Fatalf("first sync: %v", err)
	}
	dest := filepath.Join(workDir, "skills", "api-recon", "scripts", "harvest.py")
	// Mutate the destination so a real second copy would be detectable, then
	// confirm the second call is a no-op (does not restore/overwrite it).
	if err := os.WriteFile(dest, []byte("mutated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := syncSkillResources(skillDir, workDir); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "mutated" {
		t.Fatalf("second sync re-copied the tree; got %q, want the untouched mutation", got)
	}
}

func TestSyncSkillResourcesEmptyArgsIsNoop(t *testing.T) {
	if err := syncSkillResources("", t.TempDir()); err != nil {
		t.Fatalf("empty skillDir: %v", err)
	}
	if err := syncSkillResources(buildFixtureSkill(t), ""); err != nil {
		t.Fatalf("empty workDir: %v", err)
	}
}
