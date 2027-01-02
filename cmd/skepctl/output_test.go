package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/client"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Step 8e-2a fix V1: for values without control and format characters,
// output prints the bytes of every command's printer unchanged, the
// table's alignment included. TestActionTexts has the printers that are
// not functions of their own; together they are every call of output.
func TestOutputKeepsPlainText(t *testing.T) {
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	pct, pid := 7, 4242
	id := "0b0b6f4e-5d0c-4a52-9a43-0d2f8a1f3c11"
	capab := models.Capability{Status: "unavailable", Reason: "vmm is not loaded – kldload vmm"}
	task := models.Task{ID: id, NodeID: "n-1", Type: "container.snapshot.rollback", Status: models.TaskFailed, ResourceType: "vm", ResourceID: id,
		Actor: models.TaskActor{Name: "Žofie Ångström"}, RequestID: "req-1", CreatedAt: at, StartedAt: &at, FinishedAt: &at, CancelRequestedAt: &at,
		Error: &models.TaskError{Code: "internal", Message: "zfs: größer als erlaubt 容量", Details: map[string]any{"a": 1, "long_key": "v  w"}}}
	short := models.Task{ID: "x", Type: "vm.start", Status: models.TaskRunning, CreatedAt: at}
	sys := models.System{NodeID: id, Hostname: "smith.greenbean.org", Platform: "freebsd", ProductionHost: true, StartedAt: at, UptimeSeconds: 99,
		API: &models.APIInfo{TLS: models.TLSInfo{Source: "self_signed", NotAfter: at, PublicKeySHA256: "sha256:ab"}}}
	sys.Capabilities.Bhyve, sys.Capabilities.ZFS = capab, models.Capability{Status: "available"}
	hw := models.Hardware{NodeID: id, Platform: "freebsd", Warnings: []string{"no SMBIOS", "two  spaces, trailing "}, CollectedAt: at}
	hw.Hypervisors.Bhyve.Capability = capab
	hw.Hypervisors.QEMU.Binaries = []models.QEMUBinary{{Name: "qemu-img", Path: "/usr/local/bin/qemu-img", Version: "9.1"}, {Name: "q", Path: "/q", Error: "exit 1"}}
	hw.Storage.ZFS.PoolsError = "partly"
	hw.Storage.ZFS.Pools = []models.ZFSPool{{Name: "zroot", Health: "ONLINE", SizeBytes: 1 << 40, CapacityPercent: &pct}, {Name: "p", Health: "DEGRADED"}}
	vm := models.VM{ID: id, Name: "web-größe", Engine: "bhyve", Firmware: "uefi", CPUCount: 2, MemoryBytes: 1 << 30, DesiredState: "running", Drift: true,
		Observed: models.VMObserved{State: "stopped", Detail: "exit 1", PID: &pid}, CreatedAt: at,
		Disks: []models.VMDisk{{Slot: 0, Bus: "virtio-blk", SizeBytes: 8 << 30, Thin: true, Dataset: "p/skep/vm/x/disk0"}, {Slot: 1, Bus: models.BusAHCICD, Media: "a.iso"}},
		NICs:  []models.VMNIC{{Slot: 0, Model: "virtio-net", MACAddress: "58:9c:fc:00:00:01", Bridge: "bridge0"}}}
	snaps := models.SnapshotList{Items: []models.Snapshot{{ID: id, Name: "s1", Consistency: "consistent", Provisioned: true, CreatedAt: at,
		Observed: &models.SnapshotObserved{Exists: true, UsedBytes: 4096}}, {ID: "y", Name: "before-upgrade", Consistency: "crash_consistent", CreatedAt: at}}}
	audit := models.AuditList{Items: []models.AuditEntry{{ID: 1, OccurredAt: at, ActorName: "admin", Action: "auth.login", Outcome: "success", SourceIP: "192.0.2.1",
		Details: map[string]any{"b": "x y", "a": true}}, {ID: 1234567, OccurredAt: at, Action: "x", Outcome: "failure"}}}
	guests := models.ClusterGuestList{ClusterID: id, GuestsIndex: 7, Items: []models.ClusterGuest{
		{ID: id, Name: "web1", Kind: "container", State: "present", Flagged: true, Owner: models.ClusterGuestOwner{NodeName: "star"}, Time: at}, {Name: "db", Kind: "vm"}}}
	cluster := models.Cluster{ClusterID: id, NodeID: id, NodeName: "smith", LeaderKnown: true, StateMachineStoppedAt: 4, Health: models.Health{Status: "ok"},
		Members:  []models.ClusterMember{{ID: id, Name: "smith", State: "member", Voter: true, Pin: "sha256:a", APIPin: "sha256:b", NextPin: "sha256:c"}, {Name: "star"}},
		Pendings: []models.ClusterPending{{Name: "wu", ExpiresAt: at}}, Removals: []string{"r"}, Rotations: []string{"q"}, UnappliedRemoval: []string{"a", "b"},
		Clocks:  []models.ClusterClock{{Name: "star", Known: true, OffsetMillis: -4781, UncertaintyMillis: 3}, {Name: "x", Note: "no answer"}},
		Joining: &models.ClusterJoining{ClusterID: id, Phase: "accepted", Message: "m"}}
	removed := models.Cluster{NodeName: "star", Removed: &models.ClusterRemovedAs{ClusterID: id, How: "seen", At: "2026-11-30"}}
	jail := models.Container{ID: id, Name: "jail-größe", Hostname: "j1", TemplateName: "lab-tpl", TemplateID: id, Release: "15.1-RELEASE", Pool: "zroot",
		Provisioned: true, DesiredState: "running", CreatedAt: at}
	for name, text := range map[string]func(io.Writer) error{
		"system":            func(w io.Writer) error { return printSystem(w, sys) },
		"hardware":          func(w io.Writer) error { return printHardware(w, hw) },
		"hardware, empty":   func(w io.Writer) error { return printHardware(w, models.Hardware{}) },
		"tasks list":        func(w io.Writer) error { return printTasks(w, models.TaskList{Items: []models.Task{task, short}}) },
		"tasks list, empty": func(w io.Writer) error { return printTasks(w, models.TaskList{}) },
		"tasks show": func(w io.Writer) error {
			return printTask(w, models.TaskDetail{Task: task, Events: []models.TaskEvent{{CreatedAt: at, Kind: "log", Level: "info", Message: "größer"}}})
		},
		"audit list":        func(w io.Writer) error { return printAudit(w, audit) },
		"audit list, empty": func(w io.Writer) error { return printAudit(w, models.AuditList{}) },
		"vm list": func(w io.Writer) error {
			return printVMs(w, models.VMList{Items: []models.VM{vm, {Name: "b", ID: id}}})
		},
		"vm list, empty":   func(w io.Writer) error { return printVMs(w, models.VMList{}) },
		"vm show":          func(w io.Writer) error { return printVM(w, vm) },
		"vm snapshot list": func(w io.Writer) error { return printSnapshots(w, snaps) },
		"jail list": func(w io.Writer) error {
			return printJails(w, models.ContainerList{Items: []models.Container{jail, {Name: "b", ID: id}}})
		},
		"jail list, empty":      func(w io.Writer) error { return printJails(w, models.ContainerList{}) },
		"jail show":             func(w io.Writer) error { return printJail(w, jail) },
		"cluster show":          func(w io.Writer) error { printCluster(w, cluster); return nil },
		"cluster show, removed": func(w io.Writer) error { printCluster(w, removed); return nil },
		"cluster guests":        func(w io.Writer) error { printGuests(w, guests); return nil },
		"feature level":         func(w io.Writer) error { printFeatureLevel(w, cluster); return nil },
		"feature level raise": func(w io.Writer) error {
			printFeatureLevelRaise(w, models.ClusterFeatureLevel{Before: 1, After: 2, Index: 9, ClusterID: id, OpID: "featurelevel:2:x", Outcome: "applied"})
			return nil
		},
		"feature level unchanged": func(w io.Writer) error {
			printFeatureLevelRaise(w, models.ClusterFeatureLevel{Before: 1, After: 1, ClusterID: id, Outcome: "unchanged"})
			return nil
		},
		"replication show": func(w io.Writer) error {
			return printReplication(w, guest{id, "web1"}, models.ReplicationView{Setting: &models.ReplicationSetting{Target: id, TargetName: "star", IntervalS: 900},
				Replica: &models.TargetReplica{State: "ready", Base: &models.ReplicaBase{Snapshot: "skep-repl-2"}, ReceivedAt: &at, MissingBridges: []string{"br1"}}, RunTaskID: "t-1"}, at)
		},
		"replication show, none": func(w io.Writer) error { return printReplication(w, guest{id, "web1"}, models.ReplicationView{}, at) },
		"replication set": func(w io.Writer) error {
			return printReplicationSet(w, guest{id, "web1"}, models.ReplicationSetResult{Outcome: "applied", TaskID: "t-2",
				Setting: &models.ReplicationSetting{Target: id, TargetName: "star", IntervalS: 60}, FirstRunRefused: &models.ErrorBody{Code: "x", Message: "y"}})
		},
		"replication run": func(w io.Writer) error {
			_, err := io.WriteString(w, "copying web1: task t-3 is pending\n")
			return err
		},
		"replica list": func(w io.Writer) error {
			return printReplicas(w, models.NodeReplicaList{Items: []models.NodeReplica{{GuestID: id, Kind: "vm", Name: "db1", Role: "left_over",
				State: "ready", Base: "skep-repl-9", Bytes: 9, OriginName: "langrishe", MissingBridges: []string{"br1"}}}})
		},
		"replica discard": func(w io.Writer) error {
			_, err := io.WriteString(w, "discarding the replica of x: task t-4\n")
			return err
		},
		"replication show, schedule": func(w io.Writer) error {
			age := int64(70)
			return printReplication(w, guest{id, "web1"}, models.ReplicationView{Setting: &models.ReplicationSetting{Target: id, TargetName: "star", IntervalS: 60},
				Replica: &models.TargetReplica{State: "ready"}, Schedule: &models.ReplicationSchedule{AgeS: &age, Waiting: "maintenance", NextMode: "full",
					LastRun: &models.ReplicationRun{TaskID: "t-5", Status: models.TaskFailed, ErrorCode: "x"}}}, at)
		},
		"backup list": func(w io.Writer) error {
			return printBackups(w, models.BackupList{Configured: true, Directory: &models.DirectoryCheck{Directory: "/var/bk", OK: false, Problem: "/var is writable"},
				Items: []models.BackupFile{{Path: "x.skepbak", BackupID: id, Name: "web1", Kind: "vm", Created: &at, SizeBytes: 9, NodeName: "smith", Duplicate: true},
					{Path: "junk.skepbak", Error: "this is not a Skep backup file"}},
				Unfinished: []models.UnfinishedBackup{{Path: "y.skepbak.partial", SizeBytes: 3}}})
		},
		"backup list, none": func(w io.Writer) error { return printBackups(w, models.BackupList{}) },
		"backup job show": func(w io.Writer) error {
			return printBackupJob(w, guest{id, "web1"}, models.BackupJobView{Job: &models.BackupJobSetting{Keep: 2}, DailyHour: 4,
				Schedule: &models.BackupJobSchedule{LastDaily: &models.BackupRun{TaskID: "t-6", Status: models.TaskFailed, StartedAt: &at, Reason: "directory_unsafe"},
					FailuresInARow: 1, Waiting: "busy", WaitingMessage: "the guest is busy with task t-7"}}, "show", at)
		},
		"ha show": func(w io.Writer) error {
			return printGuestHA(w, guest{id, "web1"}, models.HAView{On: true, NotProtected: []models.HAUnprotected{{Reason: "voters", Message: "too few"}},
				Host: &models.HAHostMark{State: "on", Since: at}, MarkLeft: &models.ErrorBody{Message: "x"}})
		},
		"backup create, keep": func(w io.Writer) error {
			printKeep(w, &models.BackupKeep{Keep: 1, Removed: []models.BackupKeepRemoved{{File: "x/web1-a.skepbak", BackupID: id, Bytes: 9}}, LeftAlone: 2})
			return nil
		},
		"set-aside list": func(w io.Writer) error {
			used := int64(7)
			return printSetAsides(w, models.SetAsideList{Items: []models.SetAsideCopy{{ID: id, GuestID: id, GuestName: "web1", Kind: "vm",
				Reason: "restore", SetAsideAt: at, UsedBytes: &used, Dataset: "tank/skep/setaside/x"}, {ID: id, GuestName: "gone"}},
				Unfinished: []models.SetAsideCopy{{ID: id, GuestName: "web1"}}})
		},
		"move show": func(w io.Writer) error {
			return printMove(w, guest{id, "web1"}, models.MoveView{Moving: true, MoveID: id, From: "n-a", To: "n-b", Step: "copying", Message: "copying it while it runs",
				Since: &at, LastMove: &models.LastMove{MoveID: id, From: "n-b", To: "n-a", Result: "aborted", Detail: "operator"}})
		},
		"move show, none": func(w io.Writer) error { return printMove(w, guest{id, "web1"}, models.MoveView{}) },
		"move start": func(w io.Writer) error {
			return printMoveStarted(w, guest{id, "web1"}, models.MoveStarted{MoveID: id, From: "n-a", To: "n-b", MediaDropped: []string{"a.iso"}, SnapshotsDiscarded: 2})
		},
		"move abort": func(w io.Writer) error {
			_, err := io.WriteString(w, "the move x of web1 aborts; skepctl jail move show web1 prints how it ends\n")
			return err
		},
		"backup list, empty":      func(w io.Writer) error { return printBackups(w, models.BackupList{Configured: true}) },
		"a last line without end": func(w io.Writer) error { _, err := io.WriteString(w, "a\n  b  "); return err },
		"nothing":                 func(io.Writer) error { return nil },
		"byte by byte": func(w io.Writer) error {
			for _, b := range []byte("größe  容量\n\nx") {
				if _, err := w.Write([]byte{b}); err != nil {
					return err
				}
			}
			return nil
		},
	} {
		var plain, out bytes.Buffer
		if err := text(&plain); err != nil {
			t.Fatal(err)
		}
		if err := output(env{stdout: &out}, false, nil, text); err != nil || !bytes.Equal(plain.Bytes(), out.Bytes()) {
			t.Errorf("%s: %v\nprinter:\n%s\noutput:\n%s", name, err, plain.String(), out.String())
		}
		if name != "nothing" && plain.Len() == 0 {
			t.Errorf("%s printed nothing", name)
		}
	}
	// What a printer leaves uncleaned is cleaned as a whole; a printer's
	// error is returned after what it printed.
	var out bytes.Buffer
	boom := errors.New("boom")
	err := output(env{stdout: &out}, false, nil, func(w io.Writer) error {
		_, _ = io.WriteString(w, "a\x1b[2Jb\u202ec\nd\x07")
		return boom
	})
	if !errors.Is(err, boom) || out.String() != "a [2Jbc\nd " {
		t.Errorf("%v %q", err, out.String())
	}
	// Every call of output in the program is covered here or below.
	calls := 0
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil && !strings.HasSuffix(f, "_test.go") {
			calls += len(regexp.MustCompile(`output\(e, `).FindAll(b, -1))
		}
	}
	if calls != 42 { // three replication printers (step 9a-2b), two replica printers (step 9a-2c), three backup printers (step 9a-3a), two set-aside printers, the backup job printer (step 9a-3c), three move printers (step 9b-1a), the HA printer (step 9c-1b1)
		t.Errorf("output is called %d times: add the new printer to these tests", calls)
	}
}

// The printers of the commands that change something, the exact text, and
// the order of a list and its next-page hint on one terminal.
func TestActionTexts(t *testing.T) {
	s := newStack(t)
	const id = "0f0f6f4e-5d0c-4a52-9a43-0d2f8a1f3c22"
	vm := models.VM{ID: id, Name: "größe"}
	task := models.Task{ID: "task-9", Type: "vm.x", Status: models.TaskPending}
	snap := models.Snapshot{ID: fakeSnapID, Name: "s1", Consistency: "crash_consistent"}
	jail := models.Container{ID: id, Name: "jäil"}
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s.other = func(w http.ResponseWriter, r *http.Request) bool {
		path := strings.TrimPrefix(r.URL.Path, client.Prefix)
		var v any
		code := 202
		switch r.Method + " " + path {
		case "GET /vms":
			code, v = 200, models.VMList{Items: []models.VM{vm}}
		case "POST /vms":
			v = models.VMCreated{VM: vm, Task: task}
		case "GET /vms/" + id + "/snapshots":
			code, v = 200, models.SnapshotList{Items: []models.Snapshot{snap}}
		case "POST /vms/" + id + "/snapshots":
			v = models.SnapshotCreated{Snapshot: snap, Task: task}
		case "POST /vms/" + id + "/clone":
			v = models.VMCreated{VM: models.VM{ID: fakeCloneID, Name: "c2"}, Task: task}
		case "POST /vms/" + id + "/actions", "DELETE /vms/" + id, "POST /vms/" + id + "/snapshots/" + fakeSnapID + "/rollback", "DELETE /vms/" + id + "/snapshots/" + fakeSnapID:
			v = task
		case "GET /containers":
			code, v = 200, models.ContainerList{Items: []models.Container{jail}}
		case "POST /containers":
			v = models.ContainerCreated{Container: jail, Task: task}
		case "GET /containers/" + id + "/snapshots":
			code, v = 200, models.SnapshotList{Items: []models.Snapshot{snap}}
		case "POST /containers/" + id + "/clone":
			v = models.ContainerCreated{Container: models.Container{ID: fakeCloneID, Name: "c2"}, Task: task}
		case "POST /containers/" + id + "/actions", "DELETE /containers/" + id:
			v = task
		case "GET /containers/" + id + "/console-log":
			code, v = 200, models.ContainerConsoleLog{Text: "boot\nok"}
		case "POST /cluster/admissions":
			code, v = 200, models.ClusterAdmission{Admission: "skep-adm1.x", NodeID: id, Name: "wu", Address: "192.0.2.9:8444", Pin: "sha256:a", ExpiresAt: at}
		case "DELETE /cluster/admissions/wu":
			code, v = 200, models.ClusterWithdrawal{NodeID: id, Name: "wu"}
		case "POST /cluster/members/wu/remove":
			code, v = 200, models.ClusterRemoval{NodeID: id, Name: "wu", ClusterID: "c-1", OpID: "op-1", HandedOver: true}
		case "GET /tasks":
			code, v = 200, models.TaskList{Items: []models.Task{{ID: "t1", Type: "vm.x", Status: "running", CreatedAt: at}}, NextCursor: "cur-9"}
		case "GET /audit":
			code, v = 200, models.AuditList{Items: []models.AuditEntry{{ID: 1, OccurredAt: at, Action: "a"}}, NextCursor: "cur-9"}
		default:
			return false
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
		return true
	}
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	for _, c := range []struct {
		args []string
		in   string
		want string
	}{
		{[]string{"vm", "create", "-f", "-"}, `{"name":"x","cpu_count":1,"memory":"1G","disks":[]}`, "VM größe (" + id + ") created; task task-9 is pending\n"},
		{[]string{"vm", "start", "größe"}, "", "vm.x größe: task task-9 is pending\n"},
		{[]string{"vm", "delete", "größe"}, "", "vm.x größe: task task-9 is pending\n"},
		{[]string{"vm", "snapshot", "create", "größe", "s1"}, "", "snapshot s1 (" + fakeSnapID + ") of größe, crash-consistent (taken while running); task task-9 is pending\n"},
		{[]string{"vm", "snapshot", "rollback", "größe", "s1"}, "", "vm.x s1 of größe: task task-9 is pending\n"},
		{[]string{"vm", "snapshot", "delete", "größe", "s1"}, "", "vm.x s1 of größe: task task-9 is pending\n"},
		{[]string{"vm", "clone", "größe", "c2", "--snapshot", "s1"}, "", "VM c2 (" + fakeCloneID + ") cloned from größe; task task-9 is pending\n" + cloneNote + "\n"},
		{[]string{"jail", "create", "-f", "-"}, `{"name":"x","template_id":"` + fakeTemplateID + `"}`, "jail jäil (" + id + ") created; task task-9 is pending\n"},
		{[]string{"jail", "start", "jäil"}, "", "vm.x jäil: task task-9 is pending\n"},
		{[]string{"jail", "delete", "jäil"}, "", "vm.x jäil: task task-9 is pending\n"},
		{[]string{"jail", "clone", "jäil", "c2", "--snapshot", "s1"}, "", "jail c2 (" + fakeCloneID + ") cloned from jäil; task task-9 is pending\n" + jailCloneNote + "\n"},
		{[]string{"jail", "console-log", "jäil"}, "", "boot\nok\n"},
		{[]string{"cluster", "admit", "line"}, "", "Admitted wu\n  Node ID:  " + id + "\n  Address:  192.0.2.9:8444\n  Key pin:  sha256:a\n  Until:    2026-11-30T12:00:00Z\n" +
			"Compare this pin with the one the host shows on its own console (skep-cluster status there) before you join.\n" +
			"If they differ, withdraw the admission: skepctl cluster withdraw wu\nThe admission, to paste on that host:\n  skep-adm1.x\n" +
			"Then, as root on that host:\n  skep-cluster join skep-adm1.x\n"},
		{[]string{"cluster", "withdraw", "wu"}, "", "Withdrew the admission of wu (" + id + ").\n"},
		{[]string{"cluster", "remove", "wu", "--cluster-id", "c-1"}, "", "Removing wu (" + id + ") from cluster c-1; the leader finishes the removal by itself (operation op-1).\n" +
			"It was the leader: it handed the leadership over first.\n"},
	} {
		out, _, err := skepctl(stateDir, nil, c.in, c.args...)
		if err != nil || out != c.want {
			t.Errorf("%v: %v\n%s\nwant:\n%s", c.args, err, out, c.want)
		}
	}
	for _, args := range [][]string{{"tasks", "list"}, {"audit", "list"}} {
		var both bytes.Buffer
		if err := run(t.Context(), args, (&terminal{}).env(stateDir, "", &both, &both)); err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(`\AID .*\n(t1|1) .*\nMore entries: skepctl .* --cursor cur-9\n\z`).MatchString(both.String()) {
			t.Errorf("%v: the table and its hint:\n%s", args, both.String())
		}
	}
}

// Step 8e-2a fix F3: an API error's text is cleaned, line by line, before
// it is printed.
func TestPrintErrorCleans(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	s.other = func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(models.ErrorResponse{Error: models.ErrorBody{Code: "node_unreachable\x1b[1m",
			Message: "node star\x1b[2J said\x07 \u202egpj.exe\nsecond\rline", RequestID: "r\x1b]0;t\x07"}})
		return true
	}
	_, _, err := skepctl(stateDir, nil, "", "system", "--node", "star")
	if err == nil || !strings.Contains(err.Error(), "\x1b") || !strings.Contains(err.Error(), "\u202e") {
		t.Fatalf("the test's error holds no control characters: %v", err)
	}
	var b bytes.Buffer
	printError(&b, err)
	got := b.String()
	if strings.ContainsAny(got, "\x1b\x07\r\u202e") || !strings.HasPrefix(got, "skepctl: ") || !strings.Contains(got, "node star [2J said  gpj.exe\nsecond line") || !strings.HasSuffix(got, "\n") {
		t.Errorf("%q", got)
	}
	b.Reset()
	printError(&b, errors.New("plain: größer\n  key: value"))
	if b.String() != "skepctl: plain: größer\n  key: value\n" {
		t.Errorf("%q", b.String())
	}
}
