package db

import (
	"strings"
	"testing"
)

func TestCleanSubscriptionLabel(t *testing.T) {
	if got, err := cleanSubscriptionLabel("  Work  "); err != nil || got != "Work" {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "   ", "a\nb", strings.Repeat("x", 61)} {
		if _, err := cleanSubscriptionLabel(bad); err == nil {
			t.Errorf("label %q accepted", bad)
		}
	}
	if _, err := cleanSubscriptionLabel(strings.Repeat("é", 60)); err != nil {
		t.Errorf("60 runes rejected: %v", err)
	}
}
