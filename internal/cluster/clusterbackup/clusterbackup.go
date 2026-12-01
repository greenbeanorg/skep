// Package clusterbackup is the document a backup of the cluster store is
// (ADR 0013 amendment 11, step 8f-1, D11 and D13): what the running
// service answers on its socket, what the offline stage prints, and what
// "skep-cluster db backup" checks and writes as cluster-store.json. It
// holds the state machine's snapshot: every user with its password hash,
// the members with their pins and API pins, pending admissions, guests and
// reservations, operation IDs and indexes. It holds no private key, no TLS
// key and no audit.
package clusterbackup

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/pkg/version"
)

const (
	// Format is the document's format.
	Format = 1
	// MaxState is the largest state a backup holds; a larger one is
	// refused, never cut.
	MaxState = 48 << 20
	// MaxDocument is the most of a document that is read.
	MaxDocument = 64 << 20
	// FileName is the backup file's name in its backup directory.
	FileName = "cluster-store.json"
	// EventTaken is the local audit event of a backup, with the details
	// applied_index and state_sha256.
	EventTaken = "backup.taken"
)

// Document is a backup of the cluster store.
type Document struct {
	Format    int    `json:"format"`
	ClusterID string `json:"cluster_id"`
	NodeID    string `json:"node_id"`
	NodeName  string `json:"node_name"`
	Build     string `json:"build"`
	// AppliedIndex is the index of the last entry in the state.
	AppliedIndex uint64 `json:"applied_index"`
	// TakenAt is UTC, RFC 3339.
	TakenAt string `json:"taken_at"`
	// StateFormat is the snapshot format of State.
	StateFormat int `json:"state_format"`
	// State is the state machine's snapshot (base64 in JSON), and
	// StateSHA256 its SHA-256 in lower-case hex.
	State       []byte `json:"state"`
	StateSHA256 string `json:"state_sha256"`
}

// TooLargeError is a state larger than MaxState.
type TooLargeError struct{ Size int }

func (e *TooLargeError) Error() string {
	return fmt.Sprintf("the cluster state is %d bytes; a backup holds at most %d", e.Size, MaxState)
}

// New makes the document of a machine's state. The machine's error
// (clusterstate.ErrSnapshotWhileStalled) is returned as it is.
func New(m *clusterstate.Machine, nodeID, nodeName string, now time.Time) (Document, error) {
	state, err := m.Snapshot()
	if err != nil {
		return Document{}, err
	}
	return fromState(state, nodeID, nodeName, now, MaxState)
}

func fromState(state []byte, nodeID, nodeName string, now time.Time, limit int) (Document, error) {
	if len(state) > limit {
		return Document{}, &TooLargeError{Size: len(state)}
	}
	info, err := clusterstate.ReadSnapshotInfo(state)
	if err != nil {
		return Document{}, err
	}
	sum := sha256.Sum256(state)
	v := version.Get()
	return Document{Format: Format, ClusterID: info.ClusterID, NodeID: nodeID, NodeName: nodeName, Build: v.Version + "+" + v.Commit,
		AppliedIndex: info.Applied, TakenAt: now.UTC().Format(time.RFC3339), StateFormat: info.Format,
		State: state, StateSHA256: hex.EncodeToString(sum[:])}, nil
}

// EventDetails are the details of EventTaken.
func (d Document) EventDetails() map[string]string {
	return map[string]string{"applied_index": fmt.Sprint(d.AppliedIndex), "state_sha256": d.StateSHA256}
}

// buildRE is a build ID: printable, without spaces.
var buildRE = regexp.MustCompile(`^[A-Za-z0-9._+~-]{1,128}$`)

// Parse decodes a document strictly and checks it (D12): the format, the
// IDs' shapes, the state's SHA-256, and that a new state machine restores
// the state and then has the document's cluster ID and index. It returns
// that machine too.
func Parse(b []byte) (Document, *clusterstate.Machine, error) {
	var d Document
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return Document{}, nil, fmt.Errorf("not a backup document: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return Document{}, nil, errors.New("not a backup document: something follows it")
	}
	m, err := d.check()
	if err != nil {
		return Document{}, nil, err
	}
	return d, m, nil
}

func (d Document) check() (*clusterstate.Machine, error) {
	taken, terr := time.Parse(time.RFC3339, d.TakenAt)
	switch {
	case d.Format != Format:
		return nil, fmt.Errorf("backup format %d is unknown to this build", d.Format)
	case !clusterstate.ValidNodeID(d.ClusterID):
		return nil, errors.New("the backup's cluster_id is not a valid ID")
	case !clusterstate.ValidNodeID(d.NodeID):
		return nil, errors.New("the backup's node_id is not a valid ID")
	case !clusterstate.ValidName(d.NodeName):
		return nil, errors.New("the backup's node_name is not a valid node name")
	case !buildRE.MatchString(d.Build):
		return nil, errors.New("the backup's build is not a build ID")
	case terr != nil || taken.UTC().Format(time.RFC3339) != d.TakenAt:
		return nil, errors.New("the backup's taken_at is not a UTC time")
	case len(d.State) > MaxState:
		return nil, &TooLargeError{Size: len(d.State)}
	}
	sum := sha256.Sum256(d.State)
	if hex.EncodeToString(sum[:]) != d.StateSHA256 {
		return nil, errors.New("the backup's state does not match its state_sha256")
	}
	info, err := clusterstate.ReadSnapshotInfo(d.State)
	if err != nil {
		return nil, err
	}
	m := clusterstate.New()
	if err := m.Restore(bytes.NewReader(d.State)); err != nil {
		return nil, err
	}
	v := m.View()
	if info.Format != d.StateFormat || v.ClusterID != d.ClusterID || v.AppliedIndex != d.AppliedIndex {
		return nil, errors.New("the backup's state_format, cluster_id or applied_index is not the state's")
	}
	return m, nil
}
