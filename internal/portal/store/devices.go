package store

// Devices: phones signed in through the Burrow app (Devices,
// Device_App_Tokens).
//
// The Burrow app signs a user in once, with their password, and is given
// the device's token: random, shown that once, kept here only as its
// SHA-256. That token is good for the portal's /api/device routes and
// nothing else. With it the phone mints a token per app of the suite it
// uses (Planner's app gets one for "planner"), and it is those the apps
// send: an app token presented on any path of its app is the device's user
// asking, as a browser's session cookie is.
//
// A device lasts as a session does: until it has gone unused for
// SessionIdle (using the device's token or any of its app tokens is a use,
// written back at most hourly), until it is signed out (by the phone, or
// from the Account page), and until the user's password is changed or
// reset or the user is made virtual. Its app tokens go with it.
//
// The two kinds of token are told apart, from each other and from a
// session's or an API token, by how they begin.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	// DeviceTokenPrefix begins a device's own token.
	DeviceTokenPrefix = "bd_"
	// AppTokenPrefix begins a token a device minted for one app.
	AppTokenPrefix = "ba_"
)

// Device is a signed-in phone as its user sees it: everything but the tokens.
type Device struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	CreatedUTC  string `json:"created_utc"`
	LastSeenUTC string `json:"last_seen_utc"`
	// Apps are the apps the device holds a token for, by name.
	Apps []string `json:"apps"`
}

func checkDeviceName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", Invalid("the device needs a name (what the phone is called)")
	}
	if len([]rune(name)) > 63 {
		return "", Invalid("the device's name is too long (at most 63 characters)")
	}
	return name, nil
}

// CheckDeviceName returns a device name as it would be kept (trimmed), or
// says what is wrong with it: for callers that want to know before they
// check a password.
func CheckDeviceName(name string) (string, error) { return checkDeviceName(name) }

// NewDevice signs a phone in as a user (whose password the caller has
// checked) and returns the device with its token, which is not kept and
// cannot be shown again. Devices that have expired, anyone's, are cleared
// out on the way.
func (s *Store) NewDevice(ctx context.Context, userID int64, name string) (Device, string, error) {
	name, err := checkDeviceName(name)
	if err != nil {
		return Device{}, "", err
	}
	value, err := randomToken()
	if err != nil {
		return Device{}, "", err
	}
	value = DeviceTokenPrefix + value
	if _, err := s.Pool.Exec(ctx, `DELETE FROM Devices WHERE Last_Seen_UTC < UTC_Now() - make_interval(secs => $1)`,
		SessionIdle.Seconds()); err != nil {
		return Device{}, "", err
	}
	d := Device{Name: name, Apps: []string{}}
	var created, seen time.Time
	err = s.Pool.QueryRow(ctx, `
		INSERT INTO Devices (User_ID, Name, Token_Hash)
		SELECT ID, $2, $3 FROM Users WHERE ID = $1 AND NOT Is_Virtual
		RETURNING ID, Created_UTC, Last_Seen_UTC`, clampID(userID), name, tokenHash(value)).Scan(&d.ID, &created, &seen)
	if errors.Is(err, pgx.ErrNoRows) {
		return Device{}, "", ErrNotFound
	}
	if err != nil {
		return Device{}, "", translateErr(err, "device")
	}
	d.CreatedUTC, d.LastSeenUTC = utc(created), utc(seen)
	return d, value, nil
}

// DeviceByToken returns the live device a device token names, and its user,
// or ErrNotFound. The use is recorded, at most hourly.
func (s *Store) DeviceByToken(ctx context.Context, token string) (Device, SessionUser, error) {
	var d Device
	var u SessionUser
	if !strings.HasPrefix(token, DeviceTokenPrefix) {
		return d, u, ErrNotFound
	}
	var created, seen time.Time
	var stale bool
	err := s.Pool.QueryRow(ctx, `
		SELECT d.ID, d.Name, d.Created_UTC, d.Last_Seen_UTC, u.ID, u.Name, u.Color, u.Is_Admin,
		       d.Last_Seen_UTC < UTC_Now() - make_interval(secs => $3)
		  FROM Devices d JOIN Users u ON u.ID = d.User_ID
		 WHERE d.Token_Hash = $1 AND NOT u.Is_Virtual
		   AND d.Last_Seen_UTC >= UTC_Now() - make_interval(secs => $2)`,
		tokenHash(token), SessionIdle.Seconds(), sessionTouchEvery.Seconds()).
		Scan(&d.ID, &d.Name, &created, &seen, &u.ID, &u.Name, &u.Color, &u.IsAdmin, &stale)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, u, ErrNotFound
	}
	if err != nil {
		return d, u, err
	}
	if stale {
		if err := s.Pool.QueryRow(ctx, `UPDATE Devices SET Last_Seen_UTC = UTC_Now() WHERE ID = $1 RETURNING Last_Seen_UTC`, d.ID).Scan(&seen); err != nil {
			if errors.Is(err, pgx.ErrNoRows) { // signed out meanwhile
				return d, u, ErrNotFound
			}
			return d, u, err
		}
	}
	d.CreatedUTC, d.LastSeenUTC = utc(created), utc(seen)
	if d.Apps, err = s.deviceApps(ctx, d.ID); err != nil {
		return d, u, err
	}
	return d, u, nil
}

func (s *Store) deviceApps(ctx context.Context, deviceID int64) ([]string, error) {
	rows, err := s.Pool.Query(ctx, `SELECT App FROM Device_App_Tokens WHERE Device_ID = $1 ORDER BY App`, deviceID)
	if err != nil {
		return nil, err
	}
	apps, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if apps == nil {
		apps = []string{}
	}
	return apps, err
}

// ListDevices returns a user's live devices, by name and then newest first.
func (s *Store) ListDevices(ctx context.Context, userID int64) ([]Device, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT d.ID, d.Name, d.Created_UTC, d.Last_Seen_UTC,
		       COALESCE((SELECT array_agg(t.App ORDER BY t.App) FROM Device_App_Tokens t WHERE t.Device_ID = d.ID), '{}')::text[]
		  FROM Devices d
		 WHERE d.User_ID = $1 AND d.Last_Seen_UTC >= UTC_Now() - make_interval(secs => $2)
		 ORDER BY lower(d.Name), d.ID DESC`, clampID(userID), SessionIdle.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Device, error) {
		var d Device
		var created, seen time.Time
		err := r.Scan(&d.ID, &d.Name, &created, &seen, &d.Apps)
		d.CreatedUTC, d.LastSeenUTC = utc(created), utc(seen)
		if d.Apps == nil {
			d.Apps = []string{}
		}
		return d, err
	})
}

// DeleteDevice signs one of a user's devices out: the device and its app
// tokens stop working at once. ErrNotFound when the user has no such device
// (another user's is not theirs to sign out).
func (s *Store) DeleteDevice(ctx context.Context, userID, id int64) error {
	// (The id is compared as a bigint: one beyond the column's range is then
	// no device, rather than an error.)
	tag, err := s.Pool.Exec(ctx, `DELETE FROM Devices WHERE ID = $1::bigint AND User_ID = $2`, id, clampID(userID))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// MintAppToken gives a device a token for an app and returns it: shown
// this once, kept as its hash. A token the device already had for the app
// is replaced, and stops working. ErrNotFound when the device is gone.
func (s *Store) MintAppToken(ctx context.Context, deviceID int64, app string) (string, error) {
	if !tokenAppRE.MatchString(app) {
		return "", Invalid("choose the app the token is for")
	}
	value, err := randomToken()
	if err != nil {
		return "", err
	}
	value = AppTokenPrefix + value
	_, err = s.Pool.Exec(ctx, `
		INSERT INTO Device_App_Tokens (Device_ID, App, Token_Hash) VALUES ($1, $2, $3)
		ON CONFLICT (Device_ID, App)
		DO UPDATE SET Token_Hash = EXCLUDED.Token_Hash, Created_UTC = UTC_Now(), Last_Used_UTC = NULL`,
		deviceID, app, tokenHash(value))
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == pgForeignKeyViolation {
		return "", ErrNotFound
	}
	if err != nil {
		return "", translateErr(err, "app token")
	}
	return value, nil
}

// DeleteAppToken takes a device's token for an app away (nothing happens
// when it has none).
func (s *Store) DeleteAppToken(ctx context.Context, deviceID int64, app string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM Device_App_Tokens WHERE Device_ID = $1 AND App = $2`, deviceID, app)
	return err
}

// AppTokenUser looks a presented app token up for an app: the id of the
// user of the live device it belongs to, or ErrNotFound (no such token,
// a token for another app, a device that has expired or been signed out).
// The use is recorded: on the token at most once a minute, on its device at
// most hourly.
func (s *Store) AppTokenUser(ctx context.Context, app, token string) (int64, error) {
	if !strings.HasPrefix(token, AppTokenPrefix) {
		return 0, ErrNotFound
	}
	h := tokenHash(token)
	var userID, deviceID int64
	var deviceStale, tokenStale bool
	err := s.Pool.QueryRow(ctx, `
		SELECT u.ID, d.ID,
		       d.Last_Seen_UTC < UTC_Now() - make_interval(secs => $4),
		       t.Last_Used_UTC IS NULL OR t.Last_Used_UTC < UTC_Now() - make_interval(secs => $5)
		  FROM Device_App_Tokens t
		  JOIN Devices d ON d.ID = t.Device_ID
		  JOIN Users u ON u.ID = d.User_ID
		 WHERE t.Token_Hash = $1 AND t.App = $2 AND NOT u.Is_Virtual
		   AND d.Last_Seen_UTC >= UTC_Now() - make_interval(secs => $3)`,
		h, app, SessionIdle.Seconds(), sessionTouchEvery.Seconds(), tokenTouchEvery.Seconds()).
		Scan(&userID, &deviceID, &deviceStale, &tokenStale)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	if tokenStale {
		if _, err := s.Pool.Exec(ctx, `UPDATE Device_App_Tokens SET Last_Used_UTC = UTC_Now() WHERE Token_Hash = $1`, h); err != nil {
			return 0, err
		}
	}
	if deviceStale {
		if _, err := s.Pool.Exec(ctx, `UPDATE Devices SET Last_Seen_UTC = UTC_Now() WHERE ID = $1`, deviceID); err != nil {
			return 0, err
		}
	}
	return userID, nil
}
