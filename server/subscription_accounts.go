package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"sync"
	"time"

	"github.com/Autumn-27/artex/agent"
	"github.com/Autumn-27/artex/db"
)

// Claude Code subscription accounts: named claude.ai logins, each with its own
// CLAUDE_CONFIG_DIR derived from the account id (see agent.ClaudeAccountDir).
// No path ever comes from a client.

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// loginArg quotes a path for the login command only when it needs it.
func loginArg(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return shellQuote(s)
}

// claudeLoginCommand is the command an operator runs to sign an account in.
func claudeLoginCommand(dir string) string {
	return "docker compose exec artex env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN CLAUDE_CONFIG_DIR=" + loginArg(dir) + " claude auth login"
}

type subscriptionAccountDTO struct {
	ID           int64  `json:"id"`
	Provider     string `json:"provider"`
	Label        string `json:"label"`
	LoggedIn     bool   `json:"logged_in"`
	LoginCommand string `json:"login_command"`
}

func newSubscriptionAccountDTO(a *db.SubscriptionAccount, loggedIn bool) subscriptionAccountDTO {
	dto := subscriptionAccountDTO{ID: a.ID, Provider: a.Provider, Label: a.Label, LoggedIn: loggedIn}
	if dir, err := agent.ClaudeAccountDir(a.ID); err == nil {
		dto.LoginCommand = claudeLoginCommand(dir)
	}
	return dto
}

// claudeAccountLoggedIn asks the CLI, under the account's own config dir,
// whether a claude.ai login is active. Any failure reads as logged out.
func claudeAccountLoggedIn(ctx context.Context, id int64) bool {
	dir, err := agent.ClaudeAccountDir(id)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ok, err := agent.ClaudeCodeLoginStatus(ctx, dir)
	return err == nil && ok
}

// claudeConfigDirFor resolves a stored account id to its derived config dir.
// nil = the default login (empty dir). An unknown id is an error.
func claudeConfigDirFor(pg *db.DB, id *int64) (string, error) {
	if id == nil {
		return "", nil
	}
	a, err := pg.SubscriptionAccountByID(*id)
	if err != nil {
		return "", err
	}
	if a == nil {
		return "", db.ErrSubscriptionAccountNotFound
	}
	return agent.ClaudeAccountDir(a.ID)
}

// validateProfileAccount checks a profile's subscription_account_id: only the
// claude-code format may carry one, and it must name an existing account.
func validateProfileAccount(format string, id *int64, lookup func(int64) (*db.SubscriptionAccount, error)) (int, string) {
	if id == nil {
		return 0, ""
	}
	if format != "claude-code" {
		return 400, "subscription_account_id is only valid for the claude-code format"
	}
	if *id <= 0 {
		return 400, "unknown subscription account"
	}
	a, err := lookup(*id)
	if err != nil {
		return 500, err.Error()
	}
	if a == nil || a.Provider != "claude-code" {
		return 400, "unknown subscription account"
	}
	return 0, ""
}

func (s *Server) pgListSubscriptionAccounts(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	accounts, err := pg.ListSubscriptionAccounts()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]subscriptionAccountDTO, len(accounts))
	var wg sync.WaitGroup
	for i, a := range accounts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = newSubscriptionAccountDTO(a, claudeAccountLoggedIn(r.Context(), a.ID))
		}()
	}
	wg.Wait()
	writeJSON(w, 200, out)
}

// subscriptionAccountErr maps a store error to an HTTP response.
func subscriptionAccountErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrSubscriptionAccountLabel), errors.Is(err, db.ErrSubscriptionAccountProvider):
		writeErr(w, 400, err.Error())
	case errors.Is(err, db.ErrSubscriptionAccountExists):
		writeErr(w, 409, err.Error())
	case errors.Is(err, db.ErrSubscriptionAccountNotFound):
		writeErr(w, 404, err.Error())
	default:
		writeErr(w, 500, err.Error())
	}
}

func (s *Server) pgCreateSubscriptionAccount(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var body struct {
		Provider string `json:"provider"`
		Label    string `json:"label"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	a, err := pg.CreateSubscriptionAccount(body.Provider, body.Label)
	if err != nil {
		subscriptionAccountErr(w, err)
		return
	}
	if _, err := agent.EnsureClaudeAccountDir(a.ID); err != nil {
		_ = pg.DeleteSubscriptionAccount(a.ID)
		writeErr(w, 500, "could not create the account directory")
		return
	}
	writeJSON(w, 200, newSubscriptionAccountDTO(a, false))
}

func (s *Server) pgRenameSubscriptionAccount(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "invalid account id")
		return
	}
	var body struct {
		Label string `json:"label"`
	}
	if err := decode(w, r, &body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := pg.RenameSubscriptionAccount(id, body.Label); err != nil {
		subscriptionAccountErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) pgDeleteSubscriptionAccount(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok || id <= 0 {
		writeErr(w, 400, "invalid account id")
		return
	}
	if err := pg.DeleteSubscriptionAccount(id); err != nil {
		subscriptionAccountErr(w, err)
		return
	}
	// Profiles fell back to the default login through ON DELETE SET NULL.
	s.invalidateProfileAgents()
	s.reapplyActiveProfile()
	if err := agent.RemoveClaudeAccountDir(id); err != nil {
		writeJSON(w, 200, map[string]any{"ok": true, "warning": "account removed; its login directory could not be deleted"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
