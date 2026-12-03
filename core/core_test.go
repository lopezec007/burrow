package core_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lopezec007/burrow/core"
	"github.com/lopezec007/burrow/db"
	"github.com/lopezec007/burrow/testdb"
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func refused(t *testing.T, pool *pgxpool.Pool, what, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err == nil {
		t.Errorf("%s was accepted: %s", what, sql)
	}
}

func TestSchema(t *testing.T) {
	pool := testdb.New(t, testdb.Options{}) // Core migrated
	ctx := context.Background()

	var coreSchema string
	if err := pool.QueryRow(ctx, `SELECT (current_schemas(false))[2]`).Scan(&coreSchema); err != nil {
		t.Fatal(err)
	}
	// Migrating again, as the portal does on every start, changes nothing.
	corePool, err := db.Open(ctx, testdb.URL(t, testdb.Options{}), db.Options{SearchPath: coreSchema})
	if err != nil {
		t.Fatal(err)
	}
	defer corePool.Close()
	if applied, err := core.Migrate(ctx, corePool); err != nil || len(applied) != 0 {
		t.Fatalf("second migration: %v, %v", applied, err)
	}

	alex := testdb.AddUser(t, pool, "Alex")
	exec(t, pool, `UPDATE Users SET Color = '#4e79a7', Is_Admin = true, Password_Hash = 'hash' WHERE ID = $1`, alex)
	exec(t, pool, `INSERT INTO User_Sessions (Token_Hash, User_ID) VALUES ('\x01', $1), ('\x02', $1)`, alex)
	jordan := testdb.AddUser(t, pool, "Jordan")
	exec(t, pool, `INSERT INTO User_Sessions (Token_Hash, User_ID) VALUES ('\x03', $1)`, jordan)
	// Their phones, each with a token for an app or two.
	exec(t, pool, `INSERT INTO Devices (User_ID, Name, Token_Hash) VALUES ($1, 'Pixel', '\x11'), ($1, 'Tablet', '\x12'), ($2, 'Pixel', '\x13')`, alex, jordan)
	exec(t, pool, `INSERT INTO Device_App_Tokens (Device_ID, App, Token_Hash)
		SELECT ID, 'planner', Token_Hash || '\x01' FROM Devices UNION ALL
		SELECT ID, 'tracker', Token_Hash || '\x02' FROM Devices WHERE Name = 'Pixel'`)
	refused(t, pool, "a device without a name", `INSERT INTO Devices (User_ID, Name, Token_Hash) VALUES ($1, '', '\x14')`, alex)
	refused(t, pool, "a device of no user", `INSERT INTO Devices (User_ID, Name, Token_Hash) VALUES (9999, 'Pixel', '\x15')`)
	refused(t, pool, "the same device token twice", `INSERT INTO Devices (User_ID, Name, Token_Hash) VALUES ($1, 'Other', '\x11')`, alex)
	refused(t, pool, "a second token of a device for one app", `INSERT INTO Device_App_Tokens (Device_ID, App, Token_Hash) SELECT ID, 'planner', '\x16' FROM Devices LIMIT 1`)
	refused(t, pool, "the same app token twice", `INSERT INTO Device_App_Tokens (Device_ID, App, Token_Hash) SELECT ID, 'squirrel', '\x1101' FROM Devices LIMIT 1`)
	refused(t, pool, "an app token for a name the registry would not have", `INSERT INTO Device_App_Tokens (Device_ID, App, Token_Hash) SELECT ID, 'Planner', '\x17' FROM Devices LIMIT 1`)
	refused(t, pool, "an app token of no device", `INSERT INTO Device_App_Tokens (Device_ID, App, Token_Hash) VALUES (999999, 'planner', '\x18')`)

	refused(t, pool, "a second user of the same name", `INSERT INTO Users (Name) VALUES ('Alex')`)
	refused(t, pool, "a colour that is not #rrggbb", `UPDATE Users SET Color = 'red' WHERE ID = $1`, alex)
	refused(t, pool, "an upper-case colour", `UPDATE Users SET Color = '#4E79A7' WHERE ID = $1`, alex)
	refused(t, pool, "a session of no user", `INSERT INTO User_Sessions (Token_Hash, User_ID) VALUES ('\x09', 9999)`)

	// Making a user virtual takes the password, the admin flag and the
	// sessions away; from a session whose search path does not reach the
	// schema too (an administrator in psql).
	elsewhere, err := db.Open(ctx, testdb.URL(t, testdb.Options{}), db.Options{SearchPath: "pg_catalog"})
	if err != nil {
		t.Fatal(err)
	}
	defer elsewhere.Close()
	exec(t, elsewhere, `UPDATE `+coreSchema+`.Users SET Is_Virtual = true WHERE ID = $1`, alex)
	var hash *string
	var admin bool
	var sessions int
	if err := pool.QueryRow(ctx, `SELECT Password_Hash, Is_Admin, (SELECT count(*) FROM User_Sessions WHERE User_ID = u.ID) FROM Users u WHERE ID = $1`, alex).Scan(&hash, &admin, &sessions); err != nil {
		t.Fatal(err)
	}
	if hash != nil || admin || sessions != 0 {
		t.Errorf("a user made virtual keeps password %v, admin %v, %d sessions", hash, admin, sessions)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM User_Sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Errorf("the other user's sessions: %d, %v", sessions, err)
	}
	// ... and signs their phones out, app tokens and all; nobody else's.
	var devices, appTokens int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM Devices), (SELECT count(*) FROM Device_App_Tokens)`).Scan(&devices, &appTokens); err != nil || devices != 1 || appTokens != 2 {
		t.Errorf("after a user was made virtual: %d devices and %d app tokens left (want the other user's 1 and 2), %v", devices, appTokens, err)
	}
	// A virtual user is given neither while virtual (the trigger clears them
	// rather than refusing).
	exec(t, pool, `UPDATE Users SET Password_Hash = 'hash', Is_Admin = true WHERE ID = $1`, alex)
	if err := pool.QueryRow(ctx, `SELECT Password_Hash, Is_Admin FROM Users WHERE ID = $1`, alex).Scan(&hash, &admin); err != nil || hash != nil || admin {
		t.Errorf("a virtual user was given a password (%v) or the admin flag (%v): %v", hash, admin, err)
	}
	exec(t, pool, `INSERT INTO Users (Name, Is_Virtual, Is_Admin, Password_Hash) VALUES ('Joint', true, true, 'hash')`)
	if err := pool.QueryRow(ctx, `SELECT Password_Hash, Is_Admin FROM Users WHERE Name = 'Joint'`).Scan(&hash, &admin); err != nil || hash != nil || admin {
		t.Errorf("a user inserted virtual has a password (%v) or the admin flag (%v): %v", hash, admin, err)
	}

	// Deleting a user ends their sessions and signs their phones out.
	exec(t, pool, `DELETE FROM Users WHERE ID = $1`, jordan)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM User_Sessions`).Scan(&sessions); err != nil || sessions != 0 {
		t.Errorf("sessions after their user was deleted: %d, %v", sessions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM Devices), (SELECT count(*) FROM Device_App_Tokens)`).Scan(&devices, &appTokens); err != nil || devices != 0 || appTokens != 0 {
		t.Errorf("after their user was deleted: %d devices, %d app tokens, %v", devices, appTokens, err)
	}

	// API tokens: one name per app, one row per token, app names as the registry has them.
	exec(t, pool, `INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ('squirrel', 'magpie', '\x0a')`)
	exec(t, pool, `INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ('packrat', 'magpie', '\x0b')`)
	refused(t, pool, "a second token of the same name for an app", `INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ('squirrel', 'magpie', '\x0c')`)
	refused(t, pool, "the same token twice", `INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ('squirrel', 'other', '\x0a')`)
	refused(t, pool, "an app name the registry would not have", `INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ('Squirrel', 'x', '\x0d')`)
	refused(t, pool, "a token without a name", `INSERT INTO API_Tokens (App, Name, Token_Hash) VALUES ('squirrel', '', '\x0e')`)
	var created, used *string
	if err := pool.QueryRow(ctx, `SELECT Created_UTC::text, Last_Used_UTC::text FROM API_Tokens WHERE App = 'squirrel'`).Scan(&created, &used); err != nil || created == nil || used != nil {
		t.Errorf("a new token: created %v, last used %v, %v", created, used, err)
	}
}

func TestUsers(t *testing.T) {
	pool := testdb.New(t, testdb.Options{})
	ctx := context.Background()

	if users, err := core.Users(ctx, pool); err != nil || users == nil || len(users) != 0 {
		t.Fatalf("no users yet: %#v, %v (want an empty list, not nil)", users, err)
	}
	jordan := testdb.AddUser(t, pool, "jordan")
	alex := testdb.AddUser(t, pool, "Alex")
	joint := testdb.AddUser(t, pool, "Joint")
	exec(t, pool, `UPDATE Users SET Color = '#4e79a7', Is_Admin = true, Password_Hash = 'secret' WHERE ID = $1`, alex)
	exec(t, pool, `UPDATE Users SET Is_Virtual = true WHERE ID = $1`, joint)

	users, err := core.Users(ctx, pool)
	if err != nil || len(users) != 3 {
		t.Fatalf("Users: %v, %v", users, err)
	}
	if users[0].Name != "Alex" || users[1].Name != "Joint" || users[2].Name != "jordan" {
		t.Errorf("order: %v", users)
	}
	color := "#4e79a7"
	if u := users[0]; u.ID != alex || u.Color == nil || *u.Color != color || !u.IsAdmin || u.IsVirtual {
		t.Errorf("Alex: %+v", u)
	}
	if u := users[1]; u.ID != joint || u.Color != nil || u.IsAdmin || !u.IsVirtual {
		t.Errorf("Joint: %+v", u)
	}

	// The readers work inside a transaction too.
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		u, err := core.UserByID(ctx, tx, jordan)
		if err != nil || u.Name != "jordan" {
			t.Errorf("UserByID: %+v, %v", u, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.UserByID(ctx, pool, 9999); !errors.Is(err, core.ErrNoUser) {
		t.Errorf("UserByID of no one: %v", err)
	}

	// By name: case is ignored, unless two users differ by it alone.
	if u, err := core.UserByName(ctx, pool, "ALEX"); err != nil || u.ID != alex {
		t.Errorf("UserByName ALEX: %+v, %v", u, err)
	}
	upper := testdb.AddUser(t, pool, "JORDAN")
	if u, err := core.UserByName(ctx, pool, "JORDAN"); err != nil || u.ID != upper {
		t.Errorf("UserByName JORDAN: %+v, %v", u, err)
	}
	if u, err := core.UserByName(ctx, pool, "jordan"); err != nil || u.ID != jordan {
		t.Errorf("UserByName jordan: %+v, %v", u, err)
	}
	if _, err := core.UserByName(ctx, pool, "nobody"); !errors.Is(err, core.ErrNoUser) {
		t.Errorf("UserByName of no one: %v", err)
	}
}
