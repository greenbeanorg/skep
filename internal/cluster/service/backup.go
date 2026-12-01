package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
)

// Backup implements localapi.Backend (ADR 0013 amendment 11, D11): the
// state machine's snapshot at its applied index. It takes no Raft
// snapshot and writes nothing in state/; the local audit event is written
// once the answer is built, and a failed write blocks nothing.
func (s *Service) Backup(ctx context.Context) (clusterbackup.Document, error) {
	if s.isRemoved() {
		return clusterbackup.Document{}, s.removedError()
	}
	if s.joinState() != nil {
		return clusterbackup.Document{}, &localapi.OpError{HTTPStatus: http.StatusConflict, Code: "joining",
			Message: "this node is joining a cluster; its store is no backup of a cluster yet; take the backup on a member"}
	}
	s.waitApplied(ctx, backupWait)
	d, err := clusterbackup.New(s.machine, s.cfg.NodeID, s.cfg.NodeName, s.now())
	var large *clusterbackup.TooLargeError
	switch {
	case errors.Is(err, clusterstate.ErrSnapshotWhileStalled):
		msg := "its state machine is stopped"
		if v := s.machine.View(); v.Stalled != nil {
			msg = fmt.Sprintf("its state machine is stopped at index %d", v.Stalled.Index)
		}
		return clusterbackup.Document{}, &localapi.OpError{HTTPStatus: http.StatusConflict, Code: "stalled", Message: msg}
	case errors.As(err, &large):
		return clusterbackup.Document{}, &localapi.OpError{HTTPStatus: http.StatusInternalServerError, Code: "too_large", Message: large.Error()}
	case err != nil:
		return clusterbackup.Document{}, err
	}
	if d.ClusterID == "" {
		return clusterbackup.Document{}, errors.New("the state machine has applied nothing since skep_cluster started (it needs the cluster's quorum); try again when skep-cluster status shows members")
	}
	s.event(clusterbackup.EventTaken, d.EventDetails())
	return d, nil
}

// backupWait bounds the wait of a backup for this node's own log.
const backupWait = 30 * time.Second

// waitApplied waits, for at most limit, until the state machine has applied
// every entry this node had stored when the call came. Right after a start
// it has not: the library replays the stored log only once a leader has
// told it what is committed, and until then the machine is empty, or at
// the last Raft snapshot (found on the lab, step 8f-1). A node that has
// caught up and lost its quorum may have stored entries that never commit:
// after the wait its state is taken as it is.
func (s *Service) waitApplied(ctx context.Context, limit time.Duration) {
	st := s.getStore()
	if st == nil {
		return
	}
	target := st.Stats().LastIndex
	deadline := time.Now().Add(limit)
	for {
		v := s.machine.View()
		stats := st.Stats()
		want := min(target, stats.LastIndex) // a leader may have cut the log's tail
		if v.Stalled != nil || v.AppliedIndex >= want || (stats.AppliedIndex >= want && st.LibraryEntriesOnly(v.AppliedIndex, want)) {
			return
		}
		if time.Now().After(deadline) {
			s.log.Warn("cluster backup: the state machine has not applied every stored entry; the copy is as of its applied index",
				"applied_index", v.AppliedIndex, "stored_index", want)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}
