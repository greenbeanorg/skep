package clusterstate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
)

// Levels is this build's feature level table (ADR 0013 B5, step 8g-1,
// D2): Levels[N-1] is, per entry type, the highest version a writer may
// produce at feature level N. Each level includes everything of the level
// before it. This build has level 1 only: every entry type and version it
// knows (D1). A machine keeps the table it was created with (New).
var Levels = []map[string]int{Supported}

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
