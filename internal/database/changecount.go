package database

import (
	"maps"
	"sync"
)

// changeCount counts, in memory and by guest, the transactions after which
// a state of the cluster read before them says nothing of the guest: a
// move's last one and a change of its HA flag. It is added to inside the
// transaction, and the agent's writing transactions run one at a time, so
// a later transaction sees every count of an earlier one. A transaction
// that fails after it counted costs one look, no more.
type changeCount struct {
	mu sync.Mutex
	n  map[string]uint64
}

func (c *changeCount) add(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n == nil {
		c.n = map[string]uint64{}
	}
	c.n[id]++
}

func (c *changeCount) of(id string) uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[id]
}

func (c *changeCount) all() map[string]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.n)
}
