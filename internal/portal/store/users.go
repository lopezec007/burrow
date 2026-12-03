package store

// The users, as an admin manages them. They are every app's users too: the
// apps read this table and point foreign keys at it, which is why a user an
// app's rows refer to cannot be deleted.
//
// Rules beyond the columns' own:
//   - A virtual user (an owner that is not a person: a couple's "Joint")
//     cannot log in, has no password and is not an admin; making a user
//     virtual takes all three away (the table's trigger does it).
//   - There is always an admin who can log in: the last one cannot be
//     demoted, made virtual or deleted.

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// User is a user as the portal's API gives it.
type User struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Color       *string `json:"color"` // "#rrggbb"; null = an automatic colour
	IsVirtual   bool    `json:"is_virtual"`
	IsAdmin     bool    `json:"is_admin"`
	HasPassword bool    `json:"has_password"`
}

const userCols = `ID, Name, Color, Is_Virtual, Is_Admin, Password_Hash IS NOT NULL`

func scanUser(r pgx.Row) (User, error) {
	var u User
	err := r.Scan(&u.ID, &u.Name, &u.Color, &u.IsVirtual, &u.IsAdmin, &u.HasPassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// ListUsers returns every user, by name.
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.Pool.Query(ctx, `SELECT `+userCols+` FROM Users ORDER BY lower(Name), ID`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (User, error) { return scanUser(r) })
}

// GetUser returns one user.
func (s *Store) GetUser(ctx context.Context, id int64) (User, error) {
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM Users WHERE ID = $1`, clampID(id)))
}

func checkName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", Invalid("the name cannot be empty")
	}
	if len([]rune(name)) > 127 {
		return "", Invalid("the name is too long (at most 127 characters)")
	}
	return name, nil
}

var colorRE = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// checkColor accepts "#1a2b3c" in either case and returns it in lower case.
func checkColor(color *string) (*string, error) {
	if color == nil {
		return nil, nil
	}
	c := strings.ToLower(strings.TrimSpace(*color))
	if !colorRE.MatchString(c) {
		return nil, Invalid(`the colour must look like "#1a2b3c"`)
	}
	return &c, nil
}

// NewUser is what CreateUser takes.
type NewUser struct {
	Name      string
	Color     *string
	IsVirtual bool
	IsAdmin   bool
}

// CreateUser adds a user. A person starts without a password and chooses
// one the first time they log in.
func (s *Store) CreateUser(ctx context.Context, n NewUser) (User, error) {
	name, err := checkName(n.Name)
	if err != nil {
		return User{}, err
	}
	color, err := checkColor(n.Color)
	if err != nil {
		return User{}, err
	}
	if n.IsVirtual && n.IsAdmin {
		return User{}, Invalid("a virtual user cannot log in, so cannot be an admin")
	}
	u, err := scanUser(s.Pool.QueryRow(ctx, `
		INSERT INTO Users (Name, Color, Is_Virtual, Is_Admin) VALUES ($1, $2, $3, $4)
		RETURNING `+userCols, name, color, n.IsVirtual, n.IsAdmin))
	return u, translateErr(err, "user")
}

// UserPatch is a partial change to a user: nil fields are left alone.
// ClearColor sets the colour back to automatic.
type UserPatch struct {
	Name       *string
	Color      *string
	ClearColor bool
	IsVirtual  *bool
	IsAdmin    *bool
}

// lockUsers is taken by every change that could remove the last admin, so
// that two of them at once cannot each see the other's admin still there.
const lockUsers = `LOCK TABLE Users IN SHARE ROW EXCLUSIVE MODE`

// otherAdmins counts the admins who can log in, leaving out one user.
func otherAdmins(ctx context.Context, tx pgx.Tx, except int64) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM Users WHERE Is_Admin AND NOT Is_Virtual AND ID <> $1`, except).Scan(&n)
	return n, err
}

// UpdateUser changes a user and returns them as they then are.
func (s *Store) UpdateUser(ctx context.Context, id int64, p UserPatch) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockUsers); err != nil {
			return err
		}
		cur, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM Users WHERE ID = $1`, clampID(id)))
		if err != nil {
			return err
		}
		next := cur
		if p.Name != nil {
			if next.Name, err = checkName(*p.Name); err != nil {
				return err
			}
		}
		if p.ClearColor {
			next.Color = nil
		} else if p.Color != nil {
			if next.Color, err = checkColor(p.Color); err != nil {
				return err
			}
		}
		if p.IsVirtual != nil {
			next.IsVirtual = *p.IsVirtual
		}
		if p.IsAdmin != nil {
			next.IsAdmin = *p.IsAdmin
		}
		if next.IsVirtual && p.IsAdmin != nil && *p.IsAdmin {
			return Invalid("a virtual user cannot log in, so cannot be an admin")
		}
		if next.IsVirtual {
			next.IsAdmin = false
		}
		if cur.IsAdmin && !cur.IsVirtual && !next.IsAdmin {
			n, err := otherAdmins(ctx, tx, cur.ID)
			if err != nil {
				return err
			}
			if n == 0 {
				return Conflict("%s is the only admin: make someone else an admin first", cur.Name)
			}
		}
		u, err = scanUser(tx.QueryRow(ctx, `
			UPDATE Users SET Name = $2, Color = $3, Is_Virtual = $4, Is_Admin = $5 WHERE ID = $1
			RETURNING `+userCols, cur.ID, next.Name, next.Color, next.IsVirtual, next.IsAdmin))
		return translateErr(err, "user")
	})
	return u, err
}

// DeleteUser removes a user, their password, their sessions and their
// signed-in phones. A user an
// app's rows still refer to (the owner of an account in Squirrel, say)
// cannot be deleted: the conflict names the app.
func (s *Store) DeleteUser(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockUsers); err != nil {
			return err
		}
		cur, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM Users WHERE ID = $1`, clampID(id)))
		if err != nil {
			return err
		}
		if cur.IsAdmin && !cur.IsVirtual {
			n, err := otherAdmins(ctx, tx, cur.ID)
			if err != nil {
				return err
			}
			if n == 0 {
				return Conflict("%s is the only admin and cannot be deleted", cur.Name)
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM Users WHERE ID = $1`, cur.ID)
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == pgForeignKeyViolation {
			return Conflict("%s is in use in %s (%s) and cannot be deleted", cur.Name, appTitle(pe.SchemaName), strings.ReplaceAll(pe.TableName, "_", " "))
		}
		return err
	})
}

// appTitle names an app after its schema: "squirrel" -> "Squirrel".
func appTitle(schema string) string {
	if schema == "" {
		return "an app"
	}
	return strings.ToUpper(schema[:1]) + schema[1:]
}

// ResetPassword takes a user's password away and logs them out everywhere,
// their phones included: they choose a new one the next time they log in.
// Until they have, anyone who can reach the login page can choose it for
// them.
func (s *Store) ResetPassword(ctx context.Context, id int64) (User, error) {
	var u User
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		var err error
		u, err = scanUser(tx.QueryRow(ctx, `UPDATE Users SET Password_Hash = NULL WHERE ID = $1 RETURNING `+userCols, clampID(id)))
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM User_Sessions WHERE User_ID = $1`, u.ID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM Devices WHERE User_ID = $1`, u.ID)
		return err
	})
	return u, err
}
