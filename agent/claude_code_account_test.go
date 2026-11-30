package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestClaudeAccountDirDerivation(t *testing.T) {
	base := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", base)
	got, err := ClaudeAccountDir(42)
	if err != nil || got != filepath.Join(base, "accounts", "42") {
		t.Fatalf("dir = %q, %v", got, err)
	}
	for _, id := range []int64{0, -1} {
		if _, err := ClaudeAccountDir(id); err == nil {
			t.Fatalf("id %d accepted", id)
		}
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HOME", "/home/x")
	if got, _ := ClaudeAccountDir(1); got != "/home/x/.claude/accounts/1" {
		t.Fatalf("default base dir = %q", got)
	}
}

func TestEnsureClaudeAccountDirIs0700(t *testing.T) {
	base := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", base)
	dir, err := EnsureClaudeAccountDir(2)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		// A CLI that created the dir 0755 is tightened on the next call.
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := EnsureClaudeAccountDir(2); err != nil {
			t.Fatal(err)
		}
		if info, _ := os.Stat(dir); info.Mode().Perm() != 0o700 {
			t.Fatalf("mode = %v", info.Mode().Perm())
		}
	}
}

func TestClaudeAccountDirRejectsSymlinkEscape(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", base)
	if err := os.MkdirAll(filepath.Join(base, "accounts"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(base, "accounts", "9")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := EnsureClaudeAccountDir(9); err == nil {
		t.Fatal("ensure followed a symlink out of the accounts directory")
	}
	// Removal unlinks the symlink itself and never touches its target.
	if err := RemoveClaudeAccountDir(9); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Fatalf("symlink target was deleted: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(base, "accounts", "9")); !os.IsNotExist(err) {
		t.Fatalf("symlink still present: %v", err)
	}
}

func TestRemoveClaudeAccountDirOnlyRemovesThatAccount(t *testing.T) {
	base := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", base)
	for _, id := range []int64{1, 2} {
		dir, err := EnsureClaudeAccountDir(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".credentials.json"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, "default-login"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveClaudeAccountDir(1); err != nil {
		t.Fatal(err)
	}
	if err := RemoveClaudeAccountDir(1); err != nil {
		t.Fatalf("second removal should be a no-op: %v", err)
	}
	if _, err := os.Stat(filepath.Join(base, "accounts", "1")); !os.IsNotExist(err) {
		t.Fatalf("account 1 still present: %v", err)
	}
	for _, keep := range []string{filepath.Join("accounts", "2", ".credentials.json"), "default-login"} {
		if _, err := os.Stat(filepath.Join(base, keep)); err != nil {
			t.Fatalf("%s was removed: %v", keep, err)
		}
	}
}
