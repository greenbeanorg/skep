// Package dailybackup is the daily backup job's scheduler in the owner's
// skep-api (ADR 0014 B12.3; step 9a-3c, D15 to D24). It follows ha-read as
// the replication scheduler does, keeps nothing on disk, and starts each
// guest's daily backup through the agent once per UTC day at the first
// pass at or after the agent's backup.daily_hour. The agent's guest.backup
// tasks by skep:backup, read with the status read, are the record; the
// loop's memory is rebuilt from them after a restart.
package dailybackup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// CheckName is skep-api's health check of the daily backups (D22).
const CheckName = models.CheckBackupJobs

// Times of the scheduler (D17 to D19).
const (
	// ReadEvery is the longest time between two status reads of a guest.
	ReadEvery = time.Minute
	// WaitBusy60 is the next try after the gate's or the agent's busy, a
	// drain or maintenance; WaitAgent15 after the agent did not answer.
	WaitBusy60  = 60 * time.Second
	WaitAgent15 = 15 * time.Second
	// RetryAfter is the first try after a failed daily backup the same
	// UTC day, doubled with each failure in a row, never later than
	// RetryCap after it ended.
	RetryAfter = 10 * time.Minute
	RetryCap   = 2 * time.Hour
	// RepeatFor and repeatPause bound a job write whose outcome is unknown
	// (D24): repeated with the same operation ID, as usercopy does.
	RepeatFor   = 10 * time.Second
	repeatPause = 500 * time.Millisecond
	// agentCall bounds one call to the agent.
	agentCall = 30 * time.Second
)

// Waiting reasons (D18): a daily backup that is due but not started,
// which is not a failure.
const (
	WaitBusy        = models.ReasonBusy
	WaitDraining    = models.CodeNodeDraining
	WaitMaintenance = models.ReasonMaintenance
	WaitAgent       = "agent_unreachable"
)

// Agent is this node's agent: agentclient.Client.
type Agent interface {
	Backup(ctx context.Context, req models.BackupRequest) (models.Task, error)
	BackupStatus(ctx context.Context, req models.BackupStatusRequest) (models.BackupStatus, error)
	Task(ctx context.Context, id string) (models.TaskDetail, error)
}

// HA is skep-cluster's ha-read and ha-write: haapi.Client.
type HA interface {
	Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error)
	Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error)
}

// Options are a Service's dependencies.
type Options struct {
	Agent Agent
	HA    HA
	// Quorum reports whether this node's copy of the users has quorum.
	Quorum func() bool
	Logger *slog.Logger
	// Now is the scheduler's clock; time.Now when nil.
	Now func() time.Time
}

// Service is the daily backups of one skep-api.
type Service struct {
	o   Options
	log *slog.Logger

	mu sync.Mutex
	// plan is the loop's memory by guest ID; seen says a current answer
	// was read since this process started, and level is its feature
	// level; quorumless is the last "without quorum" state logged.
	plan       map[string]*planned
	seen       bool
	level      int
	quorumless bool
	// run is the one daily backup going here (D20): its guest, "" when
	// none.
	run string
}

// New returns a service.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{o: o, log: o.Logger, plan: map[string]*planned{}}
}

func (s *Service) quorum() bool { return s.o.Quorum == nil || s.o.Quorum() }

// caller is the actor of the scheduler's calls (D15), with a request ID of
// its own per call.
func caller(ctx context.Context) context.Context {
	var b [12]byte
	_, _ = rand.Read(b[:])
	id := hex.EncodeToString(b[:])
	ctx = httpkit.WithRequestIDValue(ctx, id)
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: audit.ActorBackup, ActorName: audit.ActorBackup, RequestID: id})
}
