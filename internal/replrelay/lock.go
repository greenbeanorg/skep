package replrelay

import (
	"context"

	"github.com/greenbeanorg/skep/pkg/models"
)

// One change at a time per guest: its replication and its HA setting share
// a lock in skep-api (ADR 0014 amendment 13, D16).

// LockGuest waits for the guest's lock and returns its release.
func (s *Service) LockGuest(ctx context.Context, guestID string) (func(), error) {
	for {
		release, busy := s.lockOrWait(guestID)
		if release != nil {
			return release, nil
		}
		select {
		case <-ctx.Done():
			return nil, refused(models.ReasonBusy, "another change of the guest's HA or replication setting is under way")
		case <-busy:
		}
	}
}

// TryLockGuest takes the guest's lock when nobody holds it.
func (s *Service) TryLockGuest(guestID string) (func(), bool) {
	release, _ := s.lockOrWait(guestID)
	return release, release != nil
}

// lockOrWait takes the lock, or returns what is closed when it is free.
func (s *Service) lockOrWait(guestID string) (release func(), busy <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, held := s.locked[guestID]; held {
		return nil, ch
	}
	ch := make(chan struct{})
	s.locked[guestID] = ch
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.locked, guestID)
		close(ch)
	}, nil
}
