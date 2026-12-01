package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/lopezec007/burrow/testdb"
)

// fillHashSlots takes every slot there is, as that many logins being
// checked at once would, and returns the way to give them back.
func fillHashSlots(t *testing.T) func() {
	t.Helper()
	n := cap(hashSlots)
	for i := 0; i < n; i++ {
		hashSlots <- struct{}{}
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		for i := 0; i < n; i++ {
			<-hashSlots
		}
	}
	t.Cleanup(release)
	return release
}

// Only so many passwords are hashed at once; the rest wait, and stop
// waiting when their request is given up.
func TestHashingIsBounded(t *testing.T) {
	if cap(hashSlots) < 1 || cap(hashSlots) > 8 {
		t.Fatalf("hashSlots holds %d: each is 46 MiB, keep it small", cap(hashSlots))
	}
	release := fillHashSlots(t)

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := hashPassword(ctx, "pw"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("hashing with every slot taken: %v, want the context's error", err)
	}
	if _, err := verifyPassword(ctx, dummyHash, "pw"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("verifying with every slot taken: %v, want the context's error", err)
	}

	// A waiter gets its turn when a slot comes free.
	done := make(chan error, 1)
	go func() {
		ok, err := verifyPassword(context.Background(), dummyHash, "not a password")
		if err == nil && !ok {
			err = errors.New("the password did not verify")
		}
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("verified without a slot: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiter never got its turn")
	}
	if len(hashSlots) != 0 {
		t.Fatalf("%d slots still taken afterwards", len(hashSlots))
	}
}

// The endpoints anyone can reach settle whether there is anything to hash
// before hashing: with every slot taken they still answer at once.
func TestNothingIsHashedForNothing(t *testing.T) {
	st := New(testdb.New(t, testdb.Options{App: "burrow-test"}))
	ctx := context.Background()
	alice, err := st.CreateFirstUser(ctx, "Alice", "pw")
	if err != nil {
		t.Fatal(err)
	}
	joint, err := st.CreateUser(ctx, NewUser{Name: "Joint", IsVirtual: true})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser(ctx, NewUser{Name: "Bob"})
	if err != nil {
		t.Fatal(err)
	}

	fillHashSlots(t)
	short, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	var ce *ConflictError
	if err := st.SetFirstPassword(short, alice, "mine now"); !errors.As(err, &ce) {
		t.Errorf("a first password for someone who has one: %v, want a conflict", err)
	}
	if err := st.SetFirstPassword(short, joint.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a first password for a virtual user: %v, want not found", err)
	}
	if err := st.SetFirstPassword(short, 4242, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a first password for nobody: %v, want not found", err)
	}
	if _, err := st.CreateFirstUser(short, "Eve", "x"); !errors.As(err, &ce) {
		t.Errorf("a second first user: %v, want a conflict", err)
	}
	// Someone who may choose a password does wait for a slot.
	brief, cancel2 := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel2()
	if err := st.SetFirstPassword(brief, bob.ID, "b"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a first password with every slot taken: %v, want the context's error", err)
	}
	// So does a login, wrong user or right.
	brief2, cancel3 := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel3()
	if err := st.CheckPassword(brief2, 4242, "x"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a login with every slot taken: %v, want the context's error", err)
	}
}
