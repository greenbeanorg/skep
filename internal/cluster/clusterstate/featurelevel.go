package clusterstate

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"strconv"
)

// levelOne is feature level 1's table (step 8g-1, D1): every entry type
// and version of the builds before feature levels existed. It never
// changes: level 1 means these types and versions in every build, for
// ever. A later level adds to it in a table of its own.
var levelOne = map[string]int{
	TypeClusterInit:         1,
	TypeMemberAddress:       1,
	TypePendingCreate:       1,
	TypePendingWithdraw:     1,
	TypePendingExpire:       1,
	TypeMemberJoin:          2,
	TypeMemberPromoted:      1,
	TypeMemberRemoving:      2,
	TypeMemberRemoved:       1,
	TypeMemberKeyAdd:        1,
	TypeMemberKeyDone:       1,
	TypeMemberAPIKey:        1,
	TypeUserCreate:          1,
	TypeUserUpdate:          1,
	TypeUserPassword:        1,
	TypeUserRehash:          1,
	TypeUserDelete:          1,
	TypeUsersImport:         1,
	TypeGuestReserve:        1,
	TypeGuestRelease:        1,
	TypeGuestAdd:            1,
	TypeGuestRemove:         1,
	TypeMemberMaintenance:   1,
	TypeClusterFeatureLevel: 1,
}

// levelTwo is feature level 2's table (ADR 0014 B9, B17.2; step 9a-1, D1):
// level 1 and the types of HA and backup. Steps of Milestone 9 add their
// types to it until the 0.3 release, where it is fixed as level 1 is.
var levelTwo = withTypes(levelOne, map[string]int{
	TypeGuestReplication:  1,
	TypeGuestReplicaReady: 1,
	TypeGuestBackupJob:    1,
	// A planned move (step 9b-1a, D6).
	TypeGuestMoving:    1,
	TypeGuestOwner:     1,
	TypeGuestActivated: 1,
	// HA of a guest (ADR 0014 amendment 13).
	TypeGuestHA: 1,
})

// withTypes is a new table: base and the given types.
func withTypes(base, add map[string]int) map[string]int {
	out := maps.Clone(base)
	maps.Copy(out, add)
	return out
}

// Levels is this build's feature level table (ADR 0013 B5, step 8g-1,
// D2): Levels[N-1] is, per entry type, the highest version a writer may
// produce at feature level N. Each level includes everything of the level
// before it. This build has levels 1 and 2 (step 9a-1, D1). A machine
// keeps the table it was created with (New).
var Levels = []map[string]int{levelOne, levelTwo}

// highestLevel is a new map of the highest level's types and versions:
// each level includes the one before, so it is their union at the highest
// version any level gives.
func highestLevel(levels []map[string]int) map[string]int {
	out := map[string]int{}
	for _, l := range levels {
		for typ, v := range l {
			out[typ] = max(out[typ], v)
		}
	}
	return out
}

// MaxFeatureLevel is the highest feature level of this build's table.
func MaxFeatureLevel() int { return len(Levels) }

// levelAllows reports whether level's table allows the type and version.
func levelAllows(levels []map[string]int, level int, typ string, version int) bool {
	if level < 1 || level > len(levels) || version < 1 {
		return false
	}
	max, ok := levels[level-1][typ]
	return ok && version <= max
}

// level is the state's feature level: 0 (never raised) is level 1.
func (s state) level() int {
	if s.featureLevel < 1 {
		return 1
	}
	return s.featureLevel
}

// MaxFeatureLevel is the highest feature level of the table this machine
// was created with.
func (m *Machine) MaxFeatureLevel() int { return len(m.levels) }

// MayWrite reports whether the cluster's current feature level allows a
// writer to produce this entry type and version (D4).
func (m *Machine) MayWrite(typ string, version int) bool {
	return m.WriteRefusal(typ, version) == nil
}

// WriteRefusal is nil when MayWrite is true, and otherwise the refusal a
// writer answers without writing: ErrRefused with code invalid, the same
// text as the refusal at apply.
func (m *Machine) WriteRefusal(typ string, version int) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := m.levelRefusal(typ, version); err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return nil
}

// levelRefusal is the refusal of an entry the current level does not
// allow; m.mu is held.
func (m *Machine) levelRefusal(typ string, version int) error {
	level := m.st.level()
	if levelAllows(m.levels, level, typ, version) {
		return nil
	}
	return refuse(CodeInvalid, "this cluster's feature level %d does not allow %s version %d; raise it first", level, typ, version)
}

// levelRE is a feature level as written: a positive integer.
var levelRE = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)

// featureLevelOf reads the level of a cluster.feature_level entry, or 0
// when it is not an integer of at least 1.
func featureLevelOf(e Entry) int {
	var d struct {
		Level json.RawMessage `json:"level"`
	}
	if json.Unmarshal(e.Data, &d) != nil || !levelRE.Match(d.Level) {
		return 0
	}
	n, _ := strconv.Atoi(string(d.Level))
	return n
}

// applyFeatureLevel applies cluster.feature_level version 1 (D3), in this
// order: a level that is not an integer of at least 1 is refused, a lower
// one is refused, the current one changes nothing, one above max (this
// build's highest) stops the machine, and any other becomes the level. It
// is not a membership change.
func (s *state) applyFeatureLevel(e Entry, max int) (change, error) {
	if s.clusterID == "" {
		return change{}, fmt.Errorf("the cluster does not exist yet")
	}
	var d struct {
		Level json.RawMessage `json:"level"`
		At    int64           `json:"at"`
	}
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	n := featureLevelOf(e)
	switch {
	case n < 1:
		return change{}, refuse(CodeInvalid, "feature level %s is not an integer of at least 1", string(d.Level))
	case n < s.level():
		return change{}, refuse(CodeInvalid, "feature levels only go up: this cluster is at level %d, not lowered to %d", s.level(), n)
	case n == s.level():
		return change{unchanged: true}, nil
	case n > max:
		// ADR 0013 B5: stop, never skip; a build that cannot honour a
		// level must not go on as if it could.
		return change{}, &malformedError{fmt.Errorf("the cluster's feature level becomes %d; this build supports feature levels up to %d", n, max)}
	}
	s.featureLevel = n
	return change{}, nil
}
