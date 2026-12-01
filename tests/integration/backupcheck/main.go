// Command backupcheck checks a backup of the cluster store on a lab VM
// (step 8f-1): the .sha256 file, the document and its state_sha256, and
// that a new state machine restores the state. It prints what the copy
// holds and never a password hash. It is not shipped.
//
//	backupcheck FILE
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: backupcheck FILE")
		os.Exit(2)
	}
	if err := check(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "backupcheck:", err)
		os.Exit(1)
	}
}

func check(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	line, err := os.ReadFile(path + ".sha256")
	if err != nil {
		return err
	}
	sum := sha256.Sum256(b)
	if f := strings.Fields(string(line)); len(f) != 2 || f[0] != hex.EncodeToString(sum[:]) || f[1] != clusterbackup.FileName {
		return fmt.Errorf("the .sha256 file does not match")
	}
	fmt.Println(".sha256 file:   matches")
	d, m, err := clusterbackup.Parse(b)
	if err != nil {
		return err
	}
	fmt.Println("state_sha256:   matches, restored into a new state machine")
	fmt.Printf("taken:          %s by %s (%s), build %s\n", d.TakenAt, d.NodeName, d.NodeID, d.Build)
	fmt.Printf("cluster ID:     %s\napplied index:  %d\nstate:          format %d, %d bytes\n", d.ClusterID, d.AppliedIndex, d.StateFormat, len(d.State))
	for _, mem := range m.View().Members {
		api := mem.APIPin
		if api == "" {
			api = "none"
		}
		fmt.Printf("member:         %s pin %s API pin %s\n", mem.Name, mem.Pin, api)
	}
	users, argon := m.Users().Users, 0
	for _, u := range users {
		if strings.HasPrefix(u.PasswordHash, "$argon2id$") {
			argon++
		}
	}
	g := m.Guests()
	fmt.Printf("users:          %d, with an argon2id hash %d\nguests:         %d\nreservations:   %d\n", len(users), argon, len(g.Guests), len(g.Reservations))
	fmt.Printf("\"PRIVATE KEY\":  %v\n", bytes.Contains(b, []byte("PRIVATE KEY")) || bytes.Contains(d.State, []byte("PRIVATE KEY")))
	return nil
}
