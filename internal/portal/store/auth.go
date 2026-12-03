package store

// Logging in: users' passwords and the sessions of logged-in browsers
// (Users.Password_Hash, User_Sessions). Moved here from Squirrel 0.7, which
// had them for itself.
//
// Every user who is not virtual (Users.Is_Virtual) can log in. A user
// without a password yet chooses one the first time they log in
// (SetFirstPassword). Passwords have no rules beyond not being empty, and
// are stored as argon2id hashes. A session is a random token held in the
// browser's cookie; the database keeps only its SHA-256, and the session
// ends once unused for SessionIdle, or on logout. (A phone's sign-in is
// kept the same way, in devices.go.)

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
)

// SessionIdle is how long a session lasts unused; every use extends it.
const SessionIdle = 60 * 24 * time.Hour

// sessionTouchEvery bounds how often a session's last use is written back.
const sessionTouchEvery = time.Hour

// ErrBadLogin is a wrong password, an unknown or virtual user, or a user
// without a password yet logging in with one. Callers say nothing more
// specific to the client than "wrong password".
var ErrBadLogin = errors.New("wrong user or password")

// LoginUser is a user who can log in, as the login page lists them.
type LoginUser struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Color       *string `json:"color"`
	HasPassword bool    `json:"has_password"`
}

// LoginUsers lists the users who can log in (those that are not virtual), by name.
func (s *Store) LoginUsers(ctx context.Context) ([]LoginUser, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT ID, Name, Color, Password_Hash IS NOT NULL FROM Users
		 WHERE NOT Is_Virtual ORDER BY lower(Name), ID`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LoginUser, error) {
		var u LoginUser
		err := r.Scan(&u.ID, &u.Name, &u.Color, &u.HasPassword)
		return u, err
	})
}

// ---------------------------------------------------------------- passwords

// argon2id parameters for new hashes (OWASP's first recommendation). Hashes
// carry their own, so these can change without invalidating stored ones.
const (
	argonMemory  = 46 * 1024 // KiB
	argonTime    = 1
	argonThreads = 1
	argonKeyLen  = 32
)

func checkNewPassword(pw string) error {
	if pw == "" {
		return Invalid("the password cannot be empty")
	}
	return nil
}

// HashPassword returns the argon2id hash of pw in PHC string form.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword reports whether pw matches a hash made by HashPassword.
func VerifyPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	var memory, iterations uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &threads); err != nil || iterations == 0 || threads == 0 {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	key, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil || len(key) == 0 {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, iterations, memory, threads, uint32(len(key)))
	return subtle.ConstantTimeCompare(got, key) == 1
}

// dummyHash is verified against when the user does not exist, so that a
// wrong user name takes as long to refuse as a wrong password.
var dummyHash, _ = HashPassword("not a password")

// hashSlots bounds how many argon2 computations run at once. Each takes
// argonMemory (46 MiB) and a core for its while, and anyone who can reach
// the login page can ask for one: without a bound, a burst of logins is a
// burst of memory. Those beyond the bound wait their turn, or give up when
// their request does.
var hashSlots = make(chan struct{}, 4)

func acquireHash(ctx context.Context) error {
	select {
	case hashSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// hashPassword is HashPassword in its turn.
func hashPassword(ctx context.Context, pw string) (string, error) {
	if err := acquireHash(ctx); err != nil {
		return "", err
	}
	defer func() { <-hashSlots }()
	return HashPassword(pw)
}

// verifyPassword is VerifyPassword in its turn.
func verifyPassword(ctx context.Context, hash, pw string) (bool, error) {
	if err := acquireHash(ctx); err != nil {
		return false, err
	}
	defer func() { <-hashSlots }()
	return VerifyPassword(hash, pw), nil
}

// CheckPassword verifies a login. A missing, virtual or password-less user
// is ErrBadLogin like a wrong password.
func (s *Store) CheckPassword(ctx context.Context, userID int64, pw string) error {
	var hash *string
	err := s.Pool.QueryRow(ctx, `SELECT Password_Hash FROM Users WHERE ID = $1 AND NOT Is_Virtual`, clampID(userID)).Scan(&hash)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && hash == nil) {
		if _, err := verifyPassword(ctx, dummyHash, pw); err != nil {
			return err
		}
		return ErrBadLogin
	}
	if err != nil {
		return err
	}
	ok, err := verifyPassword(ctx, *hash, pw)
	if err != nil {
		return err
	}
	if !ok {
		return ErrBadLogin
	}
	return nil
}

// clampID keeps an id out of the smallint range from becoming an SQL error:
// it then matches no row.
func clampID(id int64) int64 {
	if id < 0 || id > 32767 {
		return 0
	}
	return id
}

// SetFirstPassword gives a user who has none their first password. A user
// who already has one is a conflict (they log in with it, or change it once
// logged in); a virtual or unknown user is not found. Whether the user may
// choose one is settled before anything is hashed: the endpoint is open to
// anyone, and must not be a way to have the server compute hashes for nothing.
func (s *Store) SetFirstPassword(ctx context.Context, userID int64, pw string) error {
	if err := checkNewPassword(pw); err != nil {
		return err
	}
	conflict := Conflict("this user already has a password: log in with it")
	var has bool
	err := s.Pool.QueryRow(ctx, `SELECT Password_Hash IS NOT NULL FROM Users WHERE ID = $1 AND NOT Is_Virtual`, clampID(userID)).Scan(&has)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if has {
		return conflict
	}
	hash, err := hashPassword(ctx, pw)
	if err != nil {
		return err
	}
	// Still only where there is none: someone else may have chosen meanwhile.
	tag, err := s.Pool.Exec(ctx, `UPDATE Users SET Password_Hash = $2 WHERE ID = $1 AND NOT Is_Virtual AND Password_Hash IS NULL`,
		clampID(userID), hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return conflict
	}
	return nil
}

// ChangePassword replaces a logged-in user's password after checking the
// current one, and ends their other sessions (keepToken's stays) and signs
// out every phone of theirs: whoever knew the old password, or holds a
// phone that was signed in with it, is out.
func (s *Store) ChangePassword(ctx context.Context, userID int64, current, next, keepToken string) error {
	if err := checkNewPassword(next); err != nil {
		return err
	}
	if err := s.CheckPassword(ctx, userID, current); err != nil {
		if errors.Is(err, ErrBadLogin) {
			return Invalid("the current password is wrong")
		}
		return err
	}
	hash, err := hashPassword(ctx, next)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE Users SET Password_Hash = $2 WHERE ID = $1 AND NOT Is_Virtual`, userID, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `DELETE FROM User_Sessions WHERE User_ID = $1 AND Token_Hash <> $2`, userID, tokenHash(keepToken)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM Devices WHERE User_ID = $1`, userID)
		return err
	})
}

// CreateFirstUser makes the first user who can log in, with a password, on
// a database that has none yet (a new installation), and makes them an
// admin. Once one exists it is a conflict: further users are added under
// Users by an admin.
func (s *Store) CreateFirstUser(ctx context.Context, name, pw string) (int64, error) {
	name, err := checkName(name)
	if err != nil {
		return 0, err
	}
	if err := checkNewPassword(pw); err != nil {
		return 0, err
	}
	// Asked before hashing (and again under the lock below): once there is
	// a user this endpoint, open to anyone, costs a query and no more.
	taken := Conflict("there are users already: log in as one of them")
	var n int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM Users WHERE NOT Is_Virtual`).Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		return 0, taken
	}
	hash, err := hashPassword(ctx, pw)
	if err != nil {
		return 0, err
	}
	var id int64
	err = pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		// Two first users at once: the second waits here and then finds the first.
		if _, err := tx.Exec(ctx, `LOCK TABLE Users IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM Users WHERE NOT Is_Virtual`).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return taken
		}
		err := tx.QueryRow(ctx, `INSERT INTO Users (Name, Password_Hash, Is_Admin) VALUES ($1, $2, true) RETURNING ID`, name, hash).Scan(&id)
		return translateErr(err, "user")
	})
	return id, err
}

// ---------------------------------------------------------------- sessions

// SessionUser is the user a session belongs to.
type SessionUser struct {
	ID      int64   `json:"id"`
	Name    string  `json:"name"`
	Color   *string `json:"color"`
	IsAdmin bool    `json:"is_admin"`
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// randomToken is 32 random bytes as URL-safe text: a session's cookie value,
// or an API token.
func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NewSession logs a user in: it returns the token for the browser's cookie.
// Sessions that have expired, anyone's, are cleared out on the way.
func (s *Store) NewSession(ctx context.Context, userID int64) (string, error) {
	token, err := randomToken()
	if err != nil {
		return "", err
	}
	if _, err := s.Pool.Exec(ctx, `DELETE FROM User_Sessions WHERE Last_Seen_UTC < UTC_Now() - make_interval(secs => $1)`,
		SessionIdle.Seconds()); err != nil {
		return "", err
	}
	tag, err := s.Pool.Exec(ctx, `
		INSERT INTO User_Sessions (Token_Hash, User_ID)
		SELECT $1, ID FROM Users WHERE ID = $2 AND NOT Is_Virtual`, tokenHash(token), clampID(userID))
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", ErrNotFound
	}
	return token, nil
}

// Session returns the user of a live session, or ErrNotFound. touched is
// true when the session's last use was written back (at most hourly), which
// is when the cookie's own lifetime is worth renewing too.
func (s *Store) Session(ctx context.Context, token string) (u SessionUser, touched bool, err error) {
	if token == "" {
		return u, false, ErrNotFound
	}
	h := tokenHash(token)
	var stale bool
	err = s.Pool.QueryRow(ctx, `
		SELECT u.ID, u.Name, u.Color, u.Is_Admin, s.Last_Seen_UTC < UTC_Now() - make_interval(secs => $3)
		  FROM User_Sessions s JOIN Users u ON u.ID = s.User_ID
		 WHERE s.Token_Hash = $1 AND NOT u.Is_Virtual
		   AND s.Last_Seen_UTC >= UTC_Now() - make_interval(secs => $2)`,
		h, SessionIdle.Seconds(), sessionTouchEvery.Seconds()).Scan(&u.ID, &u.Name, &u.Color, &u.IsAdmin, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, false, ErrNotFound
	}
	if err != nil {
		return u, false, err
	}
	if stale {
		if _, err := s.Pool.Exec(ctx, `UPDATE User_Sessions SET Last_Seen_UTC = UTC_Now() WHERE Token_Hash = $1`, h); err != nil {
			return u, false, err
		}
		touched = true
	}
	return u, touched, nil
}

// DeleteSession logs a session out (nothing happens when it does not exist).
func (s *Store) DeleteSession(ctx context.Context, token string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM User_Sessions WHERE Token_Hash = $1`, tokenHash(token))
	return err
}
