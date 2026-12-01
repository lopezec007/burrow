package store

// API tokens: what a program (Magpie, a script) sends as
// "Authorization: Bearer <token>" to the paths of one app that take one. A
// token is random, shown once when it is made, and stored only as its
// SHA-256; it belongs to an app, not to a user.

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Token is an API token as the admin sees it: everything but the token.
type Token struct {
	ID          int64   `json:"id"`
	App         string  `json:"app"`
	Name        string  `json:"name"`
	CreatedUTC  string  `json:"created_utc"`
	LastUsedUTC *string `json:"last_used_utc"`
}

const tokenCols = `ID, App, Name, Created_UTC, Last_Used_UTC`

func scanToken(r pgx.Row) (Token, error) {
	var t Token
	var created time.Time
	var used *time.Time
	err := r.Scan(&t.ID, &t.App, &t.Name, &created, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	t.CreatedUTC, t.LastUsedUTC = utc(created), utcPtr(used)
	return t, err
}

// ListTokens returns every token, by app and name.
func (s *Store) ListTokens(ctx context.Context) ([]Token, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+tokenCols+` FROM API_Tokens ORDER BY App, lower(Name), ID`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Token, error) { return scanToken(r) })
}

var tokenAppRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)

func checkToken(app, name string) (string, string, error) {
	app, name = strings.TrimSpace(app), strings.TrimSpace(name)
	if !tokenAppRE.MatchString(app) {
		return "", "", Invalid("choose the app the token is for")
	}
	if name == "" {
		return "", "", Invalid("the token needs a name (what will use it)")
	}
	if len([]rune(name)) > 63 {
		return "", "", Invalid("the name is too long (at most 63 characters)")
	}
	return app, name, nil
}

// CreateToken makes a token for an app and returns it with its value, which
// is not kept and cannot be shown again.
func (s *Store) CreateToken(ctx context.Context, app, name string) (Token, string, error) {
	value, err := randomToken()
	if err != nil {
		return Token{}, "", err
	}
	t, err := s.AddToken(ctx, app, name, value)
	return t, value, err
}

// AddToken stores a token whose value is given: an existing one being
// carried over from an app that used to keep its own.
func (s *Store) AddToken(ctx context.Context, app, name, value string) (Token, error) {
	app, name, err := checkToken(app, name)
	if err != nil {
		return Token{}, err
	}
	if len(value) < 8 {
		return Token{}, Invalid("the token is too short to be one (fewer than 8 characters)")
	}
	t, err := scanToken(s.Pool.QueryRow(ctx, `
		INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ($1, $2, $3) RETURNING `+tokenCols, app, name, tokenHash(value)))
	return t, translateErr(err, "API token")
}

// DeleteToken revokes a token.
func (s *Store) DeleteToken(ctx context.Context, id int64) error {
	tag, err := s.Pool.Exec(ctx, `DELETE FROM API_Tokens WHERE ID = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// tokenTouchEvery bounds how often a token's last use is written back.
const tokenTouchEvery = time.Minute

// TokenName looks a presented token up for an app: the token's name, or
// ErrNotFound when the app has no such token. The use is recorded, at most
// once a minute.
func (s *Store) TokenName(ctx context.Context, app, value string) (string, error) {
	if value == "" {
		return "", ErrNotFound
	}
	var id int64
	var name string
	var stale bool
	err := s.Pool.QueryRow(ctx, `
		SELECT ID, Name, Last_Used_UTC IS NULL OR Last_Used_UTC < UTC_Now() - make_interval(secs => $3)
		  FROM API_Tokens WHERE Token_Hash = $1 AND App = $2`,
		tokenHash(value), app, tokenTouchEvery.Seconds()).Scan(&id, &name, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if stale {
		if _, err := s.Pool.Exec(ctx, `UPDATE API_Tokens SET Last_Used_UTC = UTC_Now() WHERE ID = $1`, id); err != nil {
			return "", err
		}
	}
	return name, nil
}
