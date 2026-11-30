package server

import (
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

func TestValidateProfileAccount(t *testing.T) {
	lookup := func(id int64) (*db.SubscriptionAccount, error) {
		if id == 7 {
			return &db.SubscriptionAccount{ID: 7, Provider: "claude-code"}, nil
		}
		return nil, nil
	}
	id := func(n int64) *int64 { return &n }
	for _, tc := range []struct {
		name   string
		format string
		id     *int64
		want   int
	}{
		{"no account", "claude-code", nil, 0},
		{"no account, other format", "openai", nil, 0},
		{"known account", "claude-code", id(7), 0},
		{"unknown account", "claude-code", id(8), 400},
		{"non-positive id", "claude-code", id(0), 400},
		{"wrong format", "openai", id(7), 400},
		{"chatgpt format", "chatgpt-plan", id(7), 400},
	} {
		if code, msg := validateProfileAccount(tc.format, tc.id, lookup); code != tc.want {
			t.Errorf("%s: code=%d (%s); want %d", tc.name, code, msg, tc.want)
		}
	}
}

func TestClaudeLoginCommandUsesDerivedDir(t *testing.T) {
	cmd := claudeLoginCommand("/home/u/.claude/accounts/3")
	want := "docker compose exec artex env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN CLAUDE_CONFIG_DIR=/home/u/.claude/accounts/3 claude auth login"
	if cmd != want {
		t.Fatalf("command = %q", cmd)
	}
	if q := claudeLoginCommand("/odd dir/$x"); !strings.Contains(q, "CLAUDE_CONFIG_DIR='/odd dir/$x' ") {
		t.Fatalf("unsafe path not quoted: %q", q)
	}
}
