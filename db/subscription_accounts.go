package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

// SubscriptionAccount is one named claude.ai login for the Claude Code adapter.
// Its config directory is derived from ID by the agent package, never stored.
type SubscriptionAccount struct {
	ID        int64     `json:"id"`
	Provider  string    `json:"provider"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	ErrSubscriptionAccountLabel    = errors.New("account label must be 1-60 characters without control characters")
	ErrSubscriptionAccountProvider = errors.New("unsupported subscription provider")
	ErrSubscriptionAccountExists   = errors.New("an account with this label already exists")
	ErrSubscriptionAccountNotFound = errors.New("subscription account not found")
)

// cleanSubscriptionLabel trims the label and enforces the 1..60 rune bound.
func cleanSubscriptionLabel(label string) (string, error) {
	label = strings.TrimSpace(label)
	n := utf8.RuneCountInString(label)
	if n < 1 || n > 60 || strings.ContainsFunc(label, unicode.IsControl) {
		return "", ErrSubscriptionAccountLabel
	}
	return label, nil
}

func subscriptionAccountErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return ErrSubscriptionAccountExists
	}
	return err
}

func (d *DB) ListSubscriptionAccounts() ([]*SubscriptionAccount, error) {
	rows, err := d.Query(`SELECT id,provider,label,created_at FROM subscription_accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*SubscriptionAccount{}
	for rows.Next() {
		var a SubscriptionAccount
		if err := rows.Scan(&a.ID, &a.Provider, &a.Label, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, &a)
	}
	return out, rows.Err()
}

// SubscriptionAccountByID returns nil when the account does not exist.
func (d *DB) SubscriptionAccountByID(id int64) (*SubscriptionAccount, error) {
	var a SubscriptionAccount
	err := d.QueryRow(`SELECT id,provider,label,created_at FROM subscription_accounts WHERE id=$1`, id).
		Scan(&a.ID, &a.Provider, &a.Label, &a.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &a, err
}

func (d *DB) CreateSubscriptionAccount(provider, label string) (*SubscriptionAccount, error) {
	if provider != "claude-code" {
		return nil, ErrSubscriptionAccountProvider
	}
	label, err := cleanSubscriptionLabel(label)
	if err != nil {
		return nil, err
	}
	var a SubscriptionAccount
	err = d.QueryRow(`INSERT INTO subscription_accounts(provider,label) VALUES ($1,$2) RETURNING id,provider,label,created_at`, provider, label).
		Scan(&a.ID, &a.Provider, &a.Label, &a.CreatedAt)
	if err != nil {
		return nil, subscriptionAccountErr(err)
	}
	return &a, nil
}

func (d *DB) RenameSubscriptionAccount(id int64, label string) error {
	label, err := cleanSubscriptionLabel(label)
	if err != nil {
		return err
	}
	res, err := d.Exec(`UPDATE subscription_accounts SET label=$1 WHERE id=$2`, label, id)
	if err != nil {
		return subscriptionAccountErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSubscriptionAccountNotFound
	}
	return nil
}

// DeleteSubscriptionAccount removes the row; profiles fall back to NULL through
// the foreign key's ON DELETE SET NULL.
func (d *DB) DeleteSubscriptionAccount(id int64) error {
	res, err := d.Exec(`DELETE FROM subscription_accounts WHERE id=$1`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrSubscriptionAccountNotFound
	}
	return nil
}
