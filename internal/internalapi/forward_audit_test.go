package internalapi_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/containers"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/hostops/hostfake"
	"github.com/greenbeanorg/skep/internal/hypervisor/bhyve"
	"github.com/greenbeanorg/skep/internal/internalapi"
	"github.com/greenbeanorg/skep/internal/peercred"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/internal/templates"
	"github.com/greenbeanorg/skep/internal/vm"
	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

// auditRig is the agent's services (VMs, jails, templates) on a scratch
// agent.db, a real task engine and the fake host, behind the internal API.
type auditRig struct {
	t      *testing.T
	db     *sql.DB
	fake   *hostfake.Fake
	engine *tasks.Engine
	h      http.Handler
}

func newAuditRig(t *testing.T) *auditRig {
	ctx := context.Background()
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := database.Open(ctx, filepath.Join(dir, "agent", "agent.db"))
	must(err)
	t.Cleanup(func() { db.Close() })
	_, err = database.Migrate(ctx, db, migrations.Agent())
	must(err)
	node, err := database.EnsureLocalNode(ctx, db, "testnode")
	must(err)
	conf := hostops.Confinement{Pools: []string{"devpool"}, DatasetRoot: "skep", JailRunDir: "/var/run/skep/jails",
		MediaDir: filepath.Join(dir, "media"), Bridges: []string{"bridge0"}, ManagementInterfaces: []string{"vtnet0"},
		FirmwareDir: filepath.Join(dir, "firmware"), RunDir: filepath.Join(dir, "run", "vm"), StateDir: filepath.Join(dir, "agent", "vm")}
	must(os.MkdirAll(conf.MediaDir, 0o700))
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	fake := hostfake.New(conf, hostfake.Options{PoolBytes: 40 << 30, HostCPUs: 4, HostMemoryBytes: 6 << 30, Logger: quiet})
	t.Cleanup(fake.Close)
	engine, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: node, Logger: quiet})
	must(err)
	vms, err := vm.New(vm.Options{HA: noHA{}, NodeID: node, Store: database.NewVMStore(db), Snapshots: database.NewSnapshotStore(db), Engine: engine,
		Host: fake.Ops(), Logger: quiet, Hypervisor: bhyve.New(bhyve.Options{Host: fake.Ops(), HostMemoryReserveBytes: 1 << 30, Logger: quiet})})
	must(err)
	tpls, err := templates.New(templates.Options{NodeID: node, Store: database.NewTemplateStore(db), Engine: engine, Host: fake.Ops(),
		Packages: []string{"FreeBSD-set-minimal"}, Logger: quiet})
	must(err)
	cts, err := containers.New(containers.Options{HA: noHA{}, NodeID: node, Store: database.NewContainerStore(db), Templates: database.NewTemplateStore(db),
		Snapshots: database.NewSnapshotStore(db), MaxSnapshots: 10, Engine: engine, Host: fake.Ops(), Logger: quiet, PhysicalMemory: 16 << 30})
	must(err)
	for _, def := range append(append(vms.Definitions(), tpls.Definitions()...), cts.Definitions()...) {
		must(engine.Register(def))
	}
	must(engine.Start(ctx))
	t.Cleanup(func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.Shutdown(sctx)
	})
	return &auditRig{t: t, db: db, fake: fake, engine: engine,
		h: internalapi.NewHandler(&fakeBackend{}, internalapi.Options{VMs: vms, Templates: tpls, Containers: cts, Logger: quiet})}
}

const (
	auditOrigin = "a1a1a1a1-0000-4000-8000-00000000000a"
	auditEnv    = "v1.payload.sig"
)

// do sends one forwarded operation (with the origin node and the envelope)
// and checks that the one "requested" audit entry it wrote stores both. It
// returns the ID of the resource or snapshot made, and waits for the task.
func (r *auditRig) do(method, path, body string, wantCode int) string {
	r.t.Helper()
	rid := strings.NewReplacer("/", "-", " ", "").Replace(time.Now().Format("150405.000000000"))
	req := httptest.NewRequest(method, agentproto.Prefix+path, strings.NewReader(body))
	agentproto.Caller{ActorID: "u-1", ActorName: "andy", RequestID: rid, SourceIP: "192.0.2.7",
		OriginNode: auditOrigin, Envelope: auditEnv}.SetHeaders(req.Header)
	req = req.WithContext(internalapi.WithPeer(req.Context(), peercred.Cred{UID: 409}))
	rec := httptest.NewRecorder()
	r.h.ServeHTTP(rec, req)
	if rec.Code != wantCode {
		r.t.Fatalf("%s %s %s: %d %s", method, path, body, rec.Code, rec.Body)
	}
	var n int
	var outcome, details string
	if err := r.db.QueryRow(`SELECT COUNT(*), COALESCE(MAX(outcome), ''), COALESCE(MAX(details), '') FROM audit_log
		WHERE request_id = ? AND phase = 'requested'`, rid).Scan(&n, &outcome, &details); err != nil {
		r.t.Fatal(err)
	}
	var d map[string]any
	_ = json.Unmarshal([]byte(details), &d)
	if n != 1 || (outcome == "success") != (wantCode < 300) || d["origin_node"] != auditOrigin || d["envelope"] != auditEnv {
		r.t.Errorf("%s %s (%d): %d requested entries, %s %s", method, path, wantCode, n, outcome, details)
	}
	if wantCode >= 300 {
		return ""
	}
	var out struct {
		ID                                string
		Task                              models.Task
		VM, Container, Snapshot, Template struct{ ID string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		r.t.Fatal(err)
	}
	task := out.Task.ID
	if task == "" {
		task = out.ID
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		tk, err := r.engine.Get(context.Background(), task)
		if err != nil {
			r.t.Fatal(err)
		}
		if tk.Status.Terminal() {
			if tk.Status != models.TaskSucceeded {
				r.t.Fatalf("%s %s: %s %s", method, path, tk.ErrorCode, tk.ErrorMessage)
			}
			break
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s %s did not finish", method, path)
		}
	}
	return out.VM.ID + out.Container.ID + out.Snapshot.ID + out.Template.ID
}

// D13, D23 and V5 of step 8e-2a: for every operation that submits a task,
// the "requested" audit entry of an accepted and of a refused submission
// stores the origin node and the envelope, from the socket's headers to
// the database. (A cancellation's: TestForwardedCallerHeaders, and the
// engine's test of both values.)
func TestForwardedSubmissionsAreRecorded(t *testing.T) {
	r := newAuditRig(t)
	const bad = `{"name":"-bad"}`
	// The step table: each operation once accepted and once refused. The
	// order is the life of one template, two jails and two VMs.
	tpl := r.do("POST", "/storage/templates", `{"name":"minimal","pool":"devpool","source":"pkgbase"}`, 202)
	r.do("POST", "/storage/templates", `{"name":"other","pool":"devpool","source":"https://x"}`, 400)

	for _, k := range []struct{ path, create, refused, update, badUpdate string }{
		{"/containers", `{"name":"g1","template_id":"` + tpl + `"}`, `{"name":"-bad","template_id":"` + tpl + `"}`,
			`{"hostname":"h2"}`, `{"hostname":"-"}`},
		{"/vms", `{"name":"g1","cpu_count":1,"memory":1073741824,"disks":[{"pool":"devpool","size":2147483648,"thin":true}]}`,
			`{"name":"-bad","cpu_count":1,"memory":1073741824,"disks":[]}`, `{"cpu_count":2}`, `{"cpu_count":-1}`},
	} {
		id := r.do("POST", k.path, k.create, 202)
		r.do("POST", k.path, k.refused, 400)
		g := k.path + "/" + id
		r.do("PUT", g, k.update, 202)
		r.do("PUT", g, k.badUpdate, 400)
		if k.path == "/containers" {
			r.do("POST", g+"/actions", `{"action":"start"}`, 202)
			r.do("DELETE", g, "", 409) // running
			r.do("POST", g+"/actions", `{"action":"stop"}`, 202)
		} else {
			r.fake.SetInstance(id, true)
			r.do("DELETE", g, "", 409)
			r.fake.SetInstance(id, false)
		}
		r.do("POST", g+"/actions", `{"action":"explode"}`, 400)
		s1 := r.do("POST", g+"/snapshots", `{"name":"s1"}`, 202)
		r.do("POST", g+"/snapshots", bad, 400)
		s2 := r.do("POST", g+"/snapshots", `{"name":"s2"}`, 202)
		r.do("POST", g+"/snapshots/"+s1+"/rollback", `{}`, 409) // not the latest
		r.do("POST", g+"/snapshots/"+s2+"/rollback", `{}`, 202)
		clone := r.do("POST", g+"/clone", `{"name":"c1","snapshot_id":"`+s2+`"}`, 202)
		r.do("POST", g+"/clone", bad, 400)
		r.do("DELETE", g+"/snapshots/"+s2, "", 409) // a clone depends on it
		r.do("DELETE", k.path+"/"+clone, "", 202)
		r.do("DELETE", g+"/snapshots/"+s2, "", 202)
		r.do("DELETE", g, "", 202)
	}

	// The engine's own refusals (a drain), for the template delete too.
	ctx := context.Background()
	by := tasks.DrainActor{Actor: models.TaskActor{ID: "root", Name: "root"}}
	if _, _, err := r.engine.SetDrain(ctx, "upgrade", by); err != nil {
		t.Fatal(err)
	}
	r.do("DELETE", "/storage/templates/"+tpl, "", 503)
	r.do("POST", "/storage/templates", `{"name":"other","pool":"devpool","source":"pkgbase"}`, 503)
	if err := r.engine.ClearDrain(ctx, "upgrade", by); err != nil {
		t.Fatal(err)
	}
	r.do("DELETE", "/storage/templates/"+tpl, "", 202)

	// No forwarded submission of any type was stored without them.
	var n int
	if err := r.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE phase = 'requested' AND actor_id = 'u-1'
		AND (details IS NULL OR details NOT LIKE '%"envelope":"` + auditEnv + `"%' OR details NOT LIKE '%"origin_node":"` + auditOrigin + `"%')`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d requested entries without the origin node and the envelope (%v)", n, err)
	}
}

// noHA is the HA rule without an HA guest.
type noHA struct{}

func (noHA) AtSubmit(context.Context, string) error      { return nil }
func (noHA) BeforeStart(context.Context, string) error   { return nil }
func (noHA) NotOn(context.Context, string, string) error { return nil }
