package clusterstate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// F1 of step 8f-1, measured: the largest snapshot under the limits (2000
// users, 10000 guests and reservations, 64 members, 100000 remembered
// operation IDs), once with the values Skep's own programs write (op IDs
// and keys are UUIDs) and once with every free text at its longest and of
// bytes JSON escapes (a bound the rules allow, not one a program writes).
// Restoring it gives an equal view.
func TestLargestSnapshot(t *testing.T) {
	uuid := func(kind, i int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", kind, i) }
	build := func(opID func(int) string, name func(int) string, key func(int) string, display string) []byte {
		s := snapshot{Format: snapshotFormat, ClusterID: uuid(1, 1), Epoch: 9, Applied: 1 << 40, MembershipIndex: 1 << 40, RemovedIndex: 1 << 40,
			UsersIndex: 1 << 40, GuestsIndex: 1 << 40, Forgot: true, Ops: map[string]uint64{}}
		pin := "sha256:" + strings.Repeat("a", 64)
		for i := range 64 {
			s.Members = append(s.Members, Member{ID: uuid(2, i), Name: fmt.Sprintf("%s%02d", strings.Repeat("n", 251), i), Address: "[2001:db8:1111:2222:3333:4444:5555:6666]:8444",
				Pin: pin, NextPin: pin, APIPin: pin, State: StateMember, JoinOp: opID(i)})
		}
		for i := range MaxUsers {
			s.Users = append(s.Users, User{ID: uuid(3, i), Username: fmt.Sprintf("u%031d", i), DisplayName: display, PasswordHash: "$argon2id$" + strings.Repeat("h", MaxHashLength-10),
				RoleID: "operator", Disabled: true, CredentialEpoch: 1 << 40, PasswordChangedAt: 1 << 40, CreatedAt: 1 << 40, UpdatedAt: 1 << 40})
		}
		// Guests are larger than reservations (an ID and a task ID).
		for i := range MaxGuests {
			s.Guests = append(s.Guests, Guest{ID: uuid(4, i), Kind: KindContainer, Name: name(i), Owner: uuid(2, i%64), Key: key(i), TaskID: uuid(5, i), AddedIndex: 1 << 40, At: 1 << 40})
		}
		for i := range ForgetAfter {
			s.Ops[opID(i)] = 1<<40 - uint64(i)
		}
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	for _, c := range []struct {
		what string
		b    []byte
	}{
		{"UUID operation IDs and keys, 63-byte names", build(func(i int) string { return uuid(6, i) }, func(i int) string { return fmt.Sprintf("%063d", i) }, func(i int) string { return uuid(7, i) }, strings.Repeat("d", MaxDisplayName))},
		{"every text at its longest", build(func(i int) string { return fmt.Sprintf("%0128d", i) }, func(i int) string { return strings.Repeat("<", 250) + fmt.Sprintf("%05d", i) },
			func(i int) string { return fmt.Sprintf("%0128d", i) }, strings.Repeat("<", MaxDisplayName))},
	} {
		m := New()
		if err := m.Restore(bytes.NewReader(c.b)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		snap, err := m.Snapshot()
		took := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d bytes (%.1f MiB), snapshot took %s", c.what, len(snap), float64(len(snap))/(1<<20), took.Round(time.Millisecond))
		if len(snap) >= 48<<20 {
			t.Errorf("%s: %d bytes do not fit a backup", c.what, len(snap))
		}
		back := New()
		if err := back.Restore(bytes.NewReader(snap)); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(m.View(), back.View()) || !reflect.DeepEqual(m.Users(), back.Users()) || !reflect.DeepEqual(m.Guests(), back.Guests()) || !reflect.DeepEqual(m.ops, back.ops) {
			t.Error("restoring the snapshot gave another state")
		}
	}
}
