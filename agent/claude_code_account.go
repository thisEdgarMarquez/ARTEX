package agent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A claude.ai login lives in a Claude Code config directory. The directory of a
// subscription account is derived from its integer id under the base config
// directory and is never stored or accepted from a client:
//
//	base = $CLAUDE_CONFIG_DIR, or $HOME/.claude
//	dir  = base/accounts/<id>
//
// The default login (no account) uses base itself, as before.

// ClaudeConfigBase returns the base Claude Code config directory.
func ClaudeConfigBase() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Clean(dir), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("claude-code: locate home directory: %w", err)
	}
	return filepath.Join(home, ".claude"), nil
}

func claudeAccountsRoot() (string, error) {
	base, err := ClaudeConfigBase()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "accounts"), nil
}

// ClaudeAccountDir derives the config directory of account id without touching
// the filesystem.
func ClaudeAccountDir(id int64) (string, error) {
	if id <= 0 {
		return "", errors.New("claude-code: invalid account id")
	}
	root, err := claudeAccountsRoot()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, strconv.FormatInt(id, 10)), nil
}

// withinDir reports whether resolved is strictly below root (both already
// symlink-resolved).
func withinDir(root, resolved string) bool {
	rel, err := filepath.Rel(root, resolved)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// EnsureClaudeAccountDir creates the account's config directory with mode 0700
// (the CLI would create it 0755) and verifies that it still resolves under
// base/accounts, so a planted symlink cannot redirect the login elsewhere.
func EnsureClaudeAccountDir(id int64) (string, error) {
	dir, err := ClaudeAccountDir(id)
	if err != nil {
		return "", err
	}
	root := filepath.Dir(dir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("claude-code: create accounts directory: %w", err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("claude-code: create account directory: %w", err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("claude-code: resolve accounts directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !withinDir(resolvedRoot, resolved) {
		return "", errors.New("claude-code: account directory escapes the accounts directory")
	}
	if err := os.Chmod(resolved, 0o700); err != nil {
		return "", fmt.Errorf("claude-code: secure account directory: %w", err)
	}
	return dir, nil
}

// RemoveClaudeAccountDir deletes only base/accounts/<id>. A symlink in that
// slot is unlinked without following it; anything resolving outside
// base/accounts is refused.
func RemoveClaudeAccountDir(id int64) error {
	dir, err := ClaudeAccountDir(id)
	if err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("claude-code: inspect account directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(dir)
	}
	resolvedRoot, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		return fmt.Errorf("claude-code: resolve accounts directory: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !withinDir(resolvedRoot, resolved) {
		return errors.New("claude-code: account directory escapes the accounts directory")
	}
	return os.RemoveAll(resolved)
}
