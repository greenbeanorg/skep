// Package internalapi is the agent's side of the internal API: HTTP and
// JSON under /internal/v1 on a Unix domain socket, for skep-api only
// (ADR 0004, ADR 0006 decision 1).
//
// It carries the agent's read operations, task cancellation, and the VM
// operations, each of which is a typed request that becomes a task. There
// is no operation that takes a command, a path, or a shell string.
//
// Two checks happen before any handler runs. The listener reads the peer's
// credentials from the kernel and drops everyone who is not on the
// allow-list. The handler then requires the actor headers on every request,
// reads included. The agent records the actor; it makes no authorization
// decision from it.
package internalapi

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// MaxRequestBody bounds the body of a request to the agent.
const MaxRequestBody = 1 << 20

// Backend is what the handlers need from the agent's service layer.
type Backend interface {
	Health(ctx context.Context) models.Health
	System(ctx context.Context) (models.System, error)
	Hardware(ctx context.Context, nodeID string) (models.Hardware, error)
	Tasks(ctx context.Context, opts models.TaskListOptions) (models.TaskList, error)
	Task(ctx context.Context, id string) (models.TaskDetail, error)
	// CancelTask is the one operation so far that changes something. The
	// request names the actor and the verified peer.
	CancelTask(ctx context.Context, id string, req tasks.CancelRequest) (models.Task, error)
}

// Options configures the handler.
type Options struct {
	// VMs is the VM service. Nil leaves the VM and storage routes out.
	VMs VMBackend
	// Console is the serial console broker. Nil leaves the console route
	// out.
	Console ConsoleBroker
	// Storage is the storage service. Nil leaves the inventory route out.
	Storage StorageBackend
	// Templates is the jail template service. Nil leaves the template
	// routes out.
	Templates TemplateBackend
	// Containers is the jail service. Nil leaves the container routes
	// out.
	Containers ContainerBackend
	// Metrics is the resource sampler. Nil leaves the metrics route out.
	Metrics MetricsBackend
	// Engine is the task engine's drain, maintenance mode and lookup by
	// idempotency key. Nil leaves their routes out.
	Engine EngineBackend
	// Replication is replication's agent half; nil leaves its routes out.
	Replication ReplicationBackend
	// Backups is guest backups; nil leaves their routes out.
	Backups BackupBackend
	// Moves is a planned move's agent side; nil leaves its routes out.
	Moves MovesBackend
	// HA is the keeper of the node's lease; nil leaves its route out.
	HA HABackend
	// HAGuests is the agent's HA flags and findings; nil leaves its routes
	// out.
	HAGuests HAGuestsBackend
	// APIUIDs are the UIDs of the API account, the caller of the
	// operations whose API column says yes. Nil: every peer the listener
	// admitted that is not root (the agent passes its allow-list without
	// root).
	APIUIDs []uint32
	// RequestTimeout bounds the time spent on one request.
	RequestTimeout time.Duration
	// Logger defaults to slog.Default().
	Logger *slog.Logger
}

var idRE = regexp.MustCompile(httpkit.IDPattern)

type handler struct {
	backend    Backend
	vms        VMBackend
	console    ConsoleBroker
	storage    StorageBackend
	templates  TemplateBackend
	containers ContainerBackend
	metrics    MetricsBackend
	engine     EngineBackend
	repl       ReplicationBackend
	backups    BackupBackend
	moves      MovesBackend
	ha         HABackend
	haGuests   HAGuestsBackend
	apiUIDs    []uint32
	log        *slog.Logger
}

// NewHandler returns the internal API as an http.Handler. It must be served
// by an http.Server whose ConnContext is ConnContext and whose listener is
// a Listener; a request that did not arrive that way is refused.
func NewHandler(backend Backend, opts Options) http.Handler {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	h := &handler{backend: backend, vms: opts.VMs, console: opts.Console, storage: opts.Storage, templates: opts.Templates,
		containers: opts.Containers, metrics: opts.Metrics, engine: opts.Engine, repl: opts.Replication, backups: opts.Backups, moves: opts.Moves, ha: opts.HA, haGuests: opts.HAGuests, apiUIDs: opts.APIUIDs, log: log}

	// The handlers by path; mount registers only what the operation
	// table names, each method behind its caller check (D2).
	byPath := map[string]http.HandlerFunc{
		"/health":              h.health,
		"/system":              h.system,
		"/nodes/{id}/hardware": h.nodeHardware,
		"/tasks":               h.tasks,
		"/tasks/{id}":          h.task,
		"/tasks/{id}/cancel":   h.cancelTask,
	}
	add := func(path string, fn http.HandlerFunc) { byPath[path] = fn }
	if h.engine != nil {
		add("/tasks/by-key/{key}", h.taskByKey)
		add("/drain", h.drain)
		add("/maintenance", h.maintenance)
	}
	if h.vms != nil {
		h.registerVMs(add)
	}
	if h.storage != nil {
		add("/storage/datasets", h.storageDatasets)
	}
	if h.templates != nil {
		h.registerTemplates(add)
	}
	if h.containers != nil {
		h.registerContainers(add)
	}
	if h.metrics != nil {
		add("/metrics", h.nodeMetrics)
	}
	if h.backups != nil {
		h.registerBackups(add)
	}
	if h.repl != nil {
		h.registerReplication(add)
	}
	if h.moves != nil {
		h.registerMoves(add)
	}
	if h.ha != nil {
		add("/ha", h.haState)
	}
	if h.haGuests != nil {
		add("/ha/guests", h.haGuestsRoute)
		add("/ha/clear", h.haTask(h.haGuests.Clear))
	}
	mux := h.mount(byPath)

	var root http.Handler = mux
	root = withCaller(root)
	root = withPeer(root)
	root = withLimits(opts.RequestTimeout, root)
	root = httpkit.WithRecovery(log, root)
	root = withRequestLog(log, root)
	root = withRequestID(root)
	root = withAgentVersion(root)
	return root
}

// withAgentVersion puts the agent's build ID on every response, errors
// and websocket upgrades included, so skep-api can refuse a mismatch.
func withAgentVersion(next http.Handler) http.Handler {
	id := agentproto.BuildID()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(agentproto.HeaderAgentVersion, id)
		next.ServeHTTP(w, r)
	})
}

// withRequestID uses the request ID skep-api sent, so both logs and both
// audit trails name the same request.
func withRequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if id := r.Header.Get(agentproto.HeaderRequestID); id != "" {
			r.Header.Set(httpkit.RequestIDHeader, id)
		}
		httpkit.WithRequestID(next).ServeHTTP(w, r)
	})
}

// withRequestLog logs one line per request at debug level: skep-api already
// writes the access log, and health checks would otherwise fill this one.
func withRequestLog(log *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		peer, _ := PeerFrom(r.Context())
		log.LogAttrs(r.Context(), slog.LevelDebug, "internal request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Duration("duration", time.Since(start)),
			slog.Uint64("peer_uid", uint64(peer.UID)),
			slog.String("actor_id", r.Header.Get(agentproto.HeaderActorID)),
			slog.String("request_id", httpkit.RequestID(r.Context())),
		)
	})
}

// withLimits bounds the body size and the time of every request.
func withLimits(timeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, MaxRequestBody)
		if timeout > 0 && !isConsole(r) && !isReplicationStream(r) {
			ctx, cancel := context.WithTimeout(r.Context(), timeout)
			defer cancel()
			r = r.WithContext(ctx)
		}
		next.ServeHTTP(w, r)
	})
}

// withPeer refuses a request whose connection has no verified peer. With
// the agent's own listener that cannot happen; it guards against the
// handler being mounted on anything else.
func withPeer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := PeerFrom(r.Context()); !ok {
			httpkit.WriteError(w, r, http.StatusForbidden, CodeForbidden, "the peer of this connection is not verified")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// CodeForbidden is the error code for a request without a verified peer.
const CodeForbidden = "forbidden"

// withCaller refuses any request without valid actor headers, before a
// handler runs, and puts the caller in the request context.
func withCaller(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		caller, err := agentproto.FromHeaders(r.Header)
		if err != nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, err.Error())
			return
		}
		next.ServeHTTP(w, r.WithContext(agentproto.WithCaller(r.Context(), caller)))
	})
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	// Always 200: the document says whether the agent is degraded, and the
	// transport status says only that the agent answered.
	httpkit.WriteJSON(w, r, http.StatusOK, h.backend.Health(r.Context()))
}

func (h *handler) system(w http.ResponseWriter, r *http.Request) {
	sys, err := h.backend.System(r.Context())
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, sys)
}

func (h *handler) nodeHardware(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid node ID")
		return
	}
	hw, err := h.backend.Hardware(r.Context(), id)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, hw)
}

func (h *handler) tasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	opts := models.TaskListOptions{
		Status: models.TaskStatus(q.Get("status")),
		Cursor: q.Get("cursor"),
	}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "limit must be a positive integer")
			return
		}
		opts.Limit = n
	}
	list, err := h.backend.Tasks(r.Context(), opts)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, list)
}

func (h *handler) task(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid task ID")
		return
	}
	detail, err := h.backend.Task(r.Context(), id)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, detail)
}

// cancelTask asks the engine to cancel a task. It validates the ID again:
// validation in skep-api is for good error messages, validation here is
// the security control. The actor comes from the request headers, as
// asserted by skep-api; the peer UID comes from the kernel.
func (h *handler) cancelTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid task ID")
		return
	}
	// Both were checked by the middleware before any handler ran.
	caller, _ := agentproto.CallerFrom(r.Context())
	peer, _ := PeerFrom(r.Context())
	task, err := h.backend.CancelTask(r.Context(), id, tasks.CancelRequest{
		Actor:     models.TaskActor{ID: caller.ActorID, Name: caller.ActorName},
		PeerUID:   peer.UID,
		RequestID: caller.RequestID,
		SourceIP:  caller.SourceIP,
		// A forwarded cancellation's origin and envelope (D40).
		OriginNode: caller.OriginNode,
		Envelope:   caller.Envelope,
	})
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, task)
}
