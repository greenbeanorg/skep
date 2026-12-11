package dailybackup

import (
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// The review's F6 (ADR 0014 amendment 7): a daily backup interrupted by a
// restart of the agent is not the day's, as a cancelled one is not: the
// scheduler's next pass starts another the same day, and it is no failure.
func TestInterruptedDailyIsNotTheDays(t *testing.T) {
	r := newRig(t)
	r.at(2 * time.Hour)
	r.want("at the hour", guestA, 1)
	r.agent.finish(guestA, models.TaskInterrupted, "")
	r.at(2*time.Hour + time.Minute)
	r.want("the pass after an interrupted daily backup", guestA, 2)
	v, err := r.svc.View(ctxUser(), "container", guestA)
	if err != nil || v.Schedule.FailuresInARow != 0 || v.Schedule.LastDaily != nil {
		t.Fatalf("view %+v %v", v.Schedule, err)
	}
	r.agent.finish(guestA, models.TaskSucceeded, "")
	r.at(2*time.Hour + 2*time.Minute)
	r.at(23 * time.Hour)
	r.want("the same day after it succeeded", guestA, 2)
}
