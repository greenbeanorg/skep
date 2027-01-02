package containers

import (
	"context"
	"sync"

	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeHA is the HA rule: refuse answers a call by its name and its number
// (1 for the first), nil lets everything pass.
type fakeHA struct {
	mu     sync.Mutex
	calls  []string
	refuse func(call string, n int) error
}

func (f *fakeHA) say(call string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
	n := 0
	for _, c := range f.calls {
		if c == call {
			n++
		}
	}
	if f.refuse == nil {
		return nil
	}
	return f.refuse(call, n)
}

func (f *fakeHA) set(refuse func(call string, n int) error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls, f.refuse = nil, refuse
}

func (f *fakeHA) AtSubmit(context.Context, string) error    { return f.say("submit") }
func (f *fakeHA) BeforeStart(context.Context, string) error { return f.say("start") }
func (f *fakeHA) NotOn(context.Context, string, string) error {
	return f.say("not_on")
}

var errNoLease = &models.Error{Code: models.CodeHANoLease, Message: "no lease"}
