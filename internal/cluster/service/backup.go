package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
)

// Backup implements localapi.Backend (ADR 0013 amendment 11, D11): the
// state machine's snapshot at its applied index. It takes no Raft
// snapshot and writes nothing in state/; the local audit event is written
// once the answer is built, and a failed write blocks nothing.
func (s *Service) Backup(context.Context) (clusterbackup.Document, error) {
	if s.isRemoved() {
		return clusterbackup.Document{}, s.removedError()
	}
	if s.joinState() != nil {
		return clusterbackup.Document{}, &localapi.OpError{HTTPStatus: http.StatusConflict, Code: "joining",
			Message: "this node is joining a cluster; its store is no backup of a cluster yet; take the backup on a member"}
	}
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
	s.event(clusterbackup.EventTaken, d.EventDetails())
	return d, nil
}
