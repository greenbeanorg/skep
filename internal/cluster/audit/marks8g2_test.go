package audit

import (
	"testing"
	"time"
)

// Step 8g-2: node.recovered is a keyed mark that only raises the key (one
// at or below the highest is refused); node.restored is a reset mark that
// may go below it. A snapshot at the mark's key writes nothing; LastMark
// lets a stage run again write its mark once; Verify passes.
func TestRecoverAndRestoreMarks(t *testing.T) {
	dir := t.TempDir()
	c := &fakeClock{t: time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)}
	l := mustOpen(t, dir, c)
	defer l.Close()
	for i := uint64(1); i <= 5; i++ {
		if err := l.AuditEntry(entry(i, OutcomeApplied)); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Mark(EventRecovered, 1, 5, nil); err == nil {
		t.Fatal("a recover mark at the highest key")
	}
	if l.LastMark(EventRecovered, 2, 7) {
		t.Fatal("LastMark before the mark")
	}
	if err := l.Mark(EventRecovered, 2, 7, map[string]string{"fingerprint": "x"}); err != nil {
		t.Fatal(err)
	}
	if !l.LastMark(EventRecovered, 2, 7) {
		t.Fatal("LastMark after the mark")
	}
	if err := l.AuditSnapshot(2, 6, nil); err != nil {
		t.Fatal(err)
	}
	e := entry(8, OutcomeApplied)
	e.Epoch = 2
	if err := l.AuditEntry(e); err != nil {
		t.Fatal(err)
	}
	if err := l.Mark(EventRestored, 2, 3, nil); err != nil {
		t.Fatalf("a restore mark below the highest: %v", err)
	}
	e.Index = 4
	if err := l.AuditEntry(e); err != nil {
		t.Fatal(err)
	}
	if err := l.Event(EventRecoverStarted, map[string]string{"operator": "local:0"}); err != nil {
		t.Fatal(err)
	}
	rep, err := Verify(Dir(dir))
	if err != nil || rep.Break != nil || rep.Records != 10 {
		t.Fatalf("verify: %v %+v %d", err, rep.Break, rep.Records)
	}
}
