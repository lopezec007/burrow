package store

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/lopezec007/burrow/testdb"
)

func TestDevices(t *testing.T) {
	st := New(testdb.New(t, testdb.Options{App: "burrow-test"}))
	ctx := context.Background()
	alice, err := st.CreateFirstUser(ctx, "Alice", "pw")
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(ctx, NewUser{Name: "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	joint, err := st.CreateUser(ctx, NewUser{Name: "Joint", IsVirtual: true})
	if err != nil {
		t.Fatal(err)
	}
	count := func(sql string, args ...any) int {
		t.Helper()
		var n int
		if err := st.Pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// Signing in: a named device of a person, and its token.
	var ve *ValidationError
	if _, _, err := st.NewDevice(ctx, alice, "  "); !errors.As(err, &ve) {
		t.Errorf("a device without a name: %v", err)
	}
	if _, _, err := st.NewDevice(ctx, alice, strings.Repeat("x", 64)); !errors.As(err, &ve) {
		t.Errorf("a device with too long a name: %v", err)
	}
	if _, _, err := st.NewDevice(ctx, joint.ID, "Phone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a virtual user's device: %v", err)
	}
	if _, _, err := st.NewDevice(ctx, 4242, "Phone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("nobody's device: %v", err)
	}
	pixel, pixelTok, err := st.NewDevice(ctx, alice, "  Pixel 9 ")
	if err != nil {
		t.Fatal(err)
	}
	if pixel.Name != "Pixel 9" || pixel.ID == 0 || pixel.CreatedUTC == "" || pixel.LastSeenUTC == "" || pixel.Apps == nil || len(pixel.Apps) != 0 {
		t.Errorf("new device: %+v", pixel)
	}
	if !strings.HasPrefix(pixelTok, DeviceTokenPrefix) || len(pixelTok) != len(DeviceTokenPrefix)+43 {
		t.Errorf("device token %q", pixelTok)
	}
	if n := count(`SELECT count(*) FROM Devices WHERE Token_Hash = $1`, tokenHash(pixelTok)); n != 1 {
		t.Errorf("the token is kept as its hash: %d rows", n)
	}
	// The token names the device and its user; nothing else does.
	d, u, err := st.DeviceByToken(ctx, pixelTok)
	if err != nil || d.ID != pixel.ID || d.Name != "Pixel 9" || u.ID != alice || u.Name != "Alice" || !u.IsAdmin {
		t.Fatalf("DeviceByToken: %+v %+v %v", d, u, err)
	}
	for _, bad := range []string{"", "bd_", "bd_nonsense", strings.TrimPrefix(pixelTok, DeviceTokenPrefix), AppTokenPrefix + strings.TrimPrefix(pixelTok, DeviceTokenPrefix)} {
		if _, _, err := st.DeviceByToken(ctx, bad); !errors.Is(err, ErrNotFound) {
			t.Errorf("DeviceByToken(%q): %v", bad, err)
		}
	}

	// App tokens: one per app, replaced when minted again, good for their app only.
	if _, err := st.MintAppToken(ctx, pixel.ID, "Not An App"); !errors.As(err, &ve) {
		t.Errorf("a token for a name no app has: %v", err)
	}
	if _, err := st.MintAppToken(ctx, 999999, "planner"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a token for no device: %v", err)
	}
	planner1, err := st.MintAppToken(ctx, pixel.ID, "planner")
	if err != nil || !strings.HasPrefix(planner1, AppTokenPrefix) || len(planner1) != len(AppTokenPrefix)+43 {
		t.Fatalf("MintAppToken: %q %v", planner1, err)
	}
	if id, err := st.AppTokenUser(ctx, "planner", planner1); err != nil || id != alice {
		t.Errorf("AppTokenUser: %d %v", id, err)
	}
	if n := count(`SELECT count(*) FROM Device_App_Tokens WHERE Last_Used_UTC IS NOT NULL`); n != 1 {
		t.Errorf("the use is recorded: %d", n)
	}
	if _, err := st.AppTokenUser(ctx, "tracker", planner1); !errors.Is(err, ErrNotFound) {
		t.Errorf("planner's token on tracker: %v", err)
	}
	if _, err := st.AppTokenUser(ctx, "planner", pixelTok); !errors.Is(err, ErrNotFound) {
		t.Errorf("the device's own token as an app's: %v", err)
	}
	if _, _, err := st.DeviceByToken(ctx, planner1); !errors.Is(err, ErrNotFound) {
		t.Errorf("an app token as the device's: %v", err)
	}
	planner2, err := st.MintAppToken(ctx, pixel.ID, "planner")
	if err != nil || planner2 == planner1 {
		t.Fatalf("minting again: %v", err)
	}
	if _, err := st.AppTokenUser(ctx, "planner", planner1); !errors.Is(err, ErrNotFound) {
		t.Errorf("the replaced token still works: %v", err)
	}
	if id, err := st.AppTokenUser(ctx, "planner", planner2); err != nil || id != alice {
		t.Errorf("the new token: %d %v", id, err)
	}
	tracker, err := st.MintAppToken(ctx, pixel.ID, "tracker")
	if err != nil {
		t.Fatal(err)
	}
	if d, _, err := st.DeviceByToken(ctx, pixelTok); err != nil || strings.Join(d.Apps, ",") != "planner,tracker" {
		t.Errorf("the device's apps: %v %v", d.Apps, err)
	}
	// One app's token taken away; the other stays.
	if err := st.DeleteAppToken(ctx, pixel.ID, "planner"); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteAppToken(ctx, pixel.ID, "planner"); err != nil {
		t.Errorf("taking away a token that is gone: %v", err)
	}
	if _, err := st.AppTokenUser(ctx, "planner", planner2); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted app token still works: %v", err)
	}
	if _, err := st.AppTokenUser(ctx, "tracker", tracker); err != nil {
		t.Errorf("the other app's token: %v", err)
	}

	// Listing is the user's own, by name; signing out is too.
	tablet, tabletTok, err := st.NewDevice(ctx, alice, "A tablet")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetFirstPassword(ctx, bob.ID, "b"); err != nil {
		t.Fatal(err)
	}
	bobs, bobsTok, err := st.NewDevice(ctx, bob.ID, "Pixel 9")
	if err != nil {
		t.Fatal(err)
	}
	list, err := st.ListDevices(ctx, alice)
	if err != nil || len(list) != 2 || list[0].ID != tablet.ID || list[1].ID != pixel.ID || strings.Join(list[1].Apps, ",") != "tracker" || list[0].Apps == nil {
		t.Fatalf("Alice's devices: %+v %v", list, err)
	}
	if list, err := st.ListDevices(ctx, joint.ID); err != nil || len(list) != 0 {
		t.Errorf("a virtual user's devices: %+v %v", list, err)
	}
	if err := st.DeleteDevice(ctx, bob.ID, pixel.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Bob signing out Alice's phone: %v", err)
	}
	if err := st.DeleteDevice(ctx, alice, tablet.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeviceByToken(ctx, tabletTok); !errors.Is(err, ErrNotFound) {
		t.Errorf("a signed-out device: %v", err)
	}
	if err := st.DeleteDevice(ctx, alice, tablet.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("signing out twice: %v", err)
	}

	// Unused for the idle limit: dead, though the row is there until the
	// next sign-in clears it out. A use within the limit is written back at
	// most hourly, the device's own token's and an app token's alike.
	age := func(id int64, d string) {
		t.Helper()
		if _, err := st.Pool.Exec(ctx, `UPDATE Devices SET Last_Seen_UTC = UTC_Now() - $2::interval WHERE ID = $1`, id, d); err != nil {
			t.Fatal(err)
		}
	}
	fresh := func(id int64) bool {
		t.Helper()
		return count(`SELECT count(*) FROM Devices WHERE ID = $1 AND Last_Seen_UTC > UTC_Now() - interval '1 minute'`, id) == 1
	}
	age(pixel.ID, "30 minutes")
	if _, err := st.AppTokenUser(ctx, "tracker", tracker); err != nil || fresh(pixel.ID) {
		t.Errorf("a use within the hour is not written back: %v", err)
	}
	age(pixel.ID, "2 hours")
	if _, err := st.AppTokenUser(ctx, "tracker", tracker); err != nil || !fresh(pixel.ID) {
		t.Errorf("an app token's use keeps its device alive: %v", err)
	}
	age(pixel.ID, "59 days")
	if d, _, err := st.DeviceByToken(ctx, pixelTok); err != nil || !fresh(pixel.ID) || d.LastSeenUTC < d.CreatedUTC {
		t.Errorf("the device token's use keeps it alive: %+v %v", d, err)
	}
	age(pixel.ID, "61 days")
	if _, _, err := st.DeviceByToken(ctx, pixelTok); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired device: %v", err)
	}
	if _, err := st.AppTokenUser(ctx, "tracker", tracker); !errors.Is(err, ErrNotFound) {
		t.Errorf("an expired device's app token: %v", err)
	}
	if list, err := st.ListDevices(ctx, alice); err != nil || len(list) != 0 {
		t.Errorf("expired devices are not listed: %+v %v", list, err)
	}
	if n := count(`SELECT count(*) FROM Devices WHERE ID = $1`, pixel.ID); n != 1 {
		t.Fatalf("the expired row before the next sign-in: %d", n)
	}
	pixel, pixelTok, err = st.NewDevice(ctx, alice, "Pixel 9")
	if err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM Devices`); n != 2 { // Alice's new one and Bob's
		t.Errorf("devices after the expired one was cleared out: %d", n)
	}
	if n := count(`SELECT count(*) FROM Device_App_Tokens`); n != 0 {
		t.Errorf("app tokens of a cleared-out device: %d", n)
	}

	// A password event signs the user's phones out, and only theirs.
	if _, err := st.MintAppToken(ctx, pixel.ID, "planner"); err != nil {
		t.Fatal(err)
	}
	if err := st.ChangePassword(ctx, alice, "wrong", "new", ""); err == nil {
		t.Fatal("a wrong current password was accepted")
	}
	if _, _, err := st.DeviceByToken(ctx, pixelTok); err != nil {
		t.Errorf("a refused password change signed the phone out: %v", err)
	}
	if err := st.ChangePassword(ctx, alice, "pw", "new", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeviceByToken(ctx, pixelTok); !errors.Is(err, ErrNotFound) {
		t.Errorf("a phone after its user's password changed: %v", err)
	}
	if _, _, err := st.DeviceByToken(ctx, bobsTok); err != nil {
		t.Errorf("someone else's phone after a password change: %v", err)
	}
	if _, err := st.ResetPassword(ctx, bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeviceByToken(ctx, bobsTok); !errors.Is(err, ErrNotFound) {
		t.Errorf("a phone after its user's password was reset: %v", err)
	}
	_ = bobs

	// Made virtual, or deleted: the phones go with the user.
	if err := st.SetFirstPassword(ctx, bob.ID, "b2"); err != nil {
		t.Fatal(err)
	}
	_, bobsTok, err = st.NewDevice(ctx, bob.ID, "Phone")
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	if _, err := st.UpdateUser(ctx, bob.ID, UserPatch{IsVirtual: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeviceByToken(ctx, bobsTok); !errors.Is(err, ErrNotFound) || count(`SELECT count(*) FROM Devices WHERE User_ID = $1`, bob.ID) != 0 {
		t.Errorf("a phone after its user was made virtual: %v", err)
	}
	carol, err := st.CreateUser(ctx, NewUser{Name: "Carol"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetFirstPassword(ctx, carol.ID, "c"); err != nil {
		t.Fatal(err)
	}
	cd, carolTok, err := st.NewDevice(ctx, carol.ID, "Phone")
	if err != nil {
		t.Fatal(err)
	}
	carolApp, err := st.MintAppToken(ctx, cd.ID, "planner")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUser(ctx, carol.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.DeviceByToken(ctx, carolTok); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted user's phone: %v", err)
	}
	if _, err := st.AppTokenUser(ctx, "planner", carolApp); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted user's app token: %v", err)
	}
}
