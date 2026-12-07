package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

const featureLevelPath = Prefix + "/cluster/feature-level"

// D11 (step 8g-1): cluster:manage only, the level checked, one call with
// the user and the request ID, the answer and the audit entries, and the
// failures with existing codes only.
func TestClusterFeatureLevel(t *testing.T) {
	e := freshEnv(t)
	f := &fakeMembers{}
	h := e.clusterHandler(f)
	for _, role := range []string{auth.RoleOperator, auth.RoleViewer} {
		rec := e.serve(h, request{method: http.MethodPost, path: featureLevelPath, role: role, body: `{"level":2}`})
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), auth.PermClusterManage) {
			t.Errorf("as %s: %d %s", role, rec.Code, rec.Body)
		}
	}
	if rec := e.serve(h, request{method: http.MethodPost, path: featureLevelPath, body: `{"level":2}`}); rec.Code != http.StatusUnauthorized {
		t.Errorf("without a session: %d", rec.Code)
	}
	for _, body := range []string{"{}", `{"level":0}`, `{"level":-1}`, `{"level":"2"}`, `{"level":2,"x":1}`, " "} {
		rec := e.serve(h, request{method: http.MethodPost, path: featureLevelPath, role: auth.RoleAdmin, body: body})
		if eb := errorOf(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || eb.Code != "invalid_request" {
			t.Errorf("body %q: %d %s", body, rec.Code, rec.Body)
		}
	}
	if f.actor != "" {
		t.Fatalf("a refused request reached skep-cluster as %q", f.actor)
	}
	rec := e.serve(h, request{method: http.MethodPost, path: featureLevelPath, role: auth.RoleAdmin, body: `{"level":2}`})
	var got models.ClusterFeatureLevel
	want := models.ClusterFeatureLevel{Before: 1, After: 2, Index: 7, ClusterID: "c9", OpID: "featurelevel:2:x", Outcome: "applied"}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.level != 2 || !memberapi.ValidUserActor(f.actor) || !memberapi.ValidRequestID(f.request) {
		t.Fatalf("sent %d %q %q", f.level, f.actor, f.request)
	}
	en := lastAudit(t, e, ActionClusterFeatureLevelRaise)
	if en.Outcome != "success" || en.ResourceType != "cluster" || en.ResourceID != "c9" || en.Details["level"] != float64(2) ||
		en.Details["level_before"] != float64(1) || en.Details["level_after"] != float64(2) || en.Details["outcome"] != "applied" || en.Details["op_id"] != "featurelevel:2:x" {
		t.Fatalf("audit: %+v", en)
	}
	for _, x := range []struct {
		status  int
		code    string
		want    int
		wantC   string
		outcome string
	}{
		{503, "unavailable", 503, auth.CodeNoQuorum, "not_written"},
		{409, "invalid", 409, CodeClusterRefused, ""},
		{400, "invalid_request", 400, "invalid_request", ""},
		{503, "outcome_unknown", 503, auth.CodeNoQuorum, "unknown"},
	} {
		msg := "not every member supports feature level 2: star (id): its build supports up to 1; nothing was written"
		rec := e.serve(e.clusterHandler(&fakeMembers{err: &memberapi.Error{HTTPStatus: x.status, Code: x.code, Message: msg}}),
			request{method: http.MethodPost, path: featureLevelPath, role: auth.RoleAdmin, body: `{"level":2}`})
		eb := errorOf(t, rec.Body.Bytes())
		if rec.Code != x.want || eb.Code != x.wantC || !strings.Contains(eb.Message, "star (id)") || (x.outcome != "" && eb.Details["outcome"] != x.outcome) {
			t.Errorf("%s: %d %s", x.code, rec.Code, rec.Body)
		}
		if en := lastAudit(t, e, ActionClusterFeatureLevelRaise); en.Outcome != "failure" || en.Details["error_code"] != x.wantC || en.Details["level"] != float64(2) {
			t.Errorf("%s audit: %+v", x.code, en)
		}
	}
}

// D11 against a real one-node skep-cluster: GET /cluster carries the levels;
// a raise to 1 is unchanged and writes nothing; a raise to 2 is refused by
// this build (its highest level is 1).
func TestClusterFeatureLevelThroughARealSocket(t *testing.T) {
	e := freshEnv(t)
	h := e.clusterHandler(memberapi.NewClient(e.node.Socket))
	var rec = e.serve(h, request{method: http.MethodPost, path: featureLevelPath, role: auth.RoleAdmin, body: `{"level":1}`})
	// A new leader answers nothing until its barrier has succeeded.
	for end := time.Now().Add(20 * time.Second); rec.Code != http.StatusOK && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		rec = e.serve(h, request{method: http.MethodPost, path: featureLevelPath, role: auth.RoleAdmin, body: `{"level":1}`})
	}
	var got models.ClusterFeatureLevel
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Outcome != "unchanged" || got.Before != 1 || got.After != 1 || got.OpID != "" || got.Index != 0 {
		t.Fatalf("raise to 1: %d %s", rec.Code, rec.Body)
	}
	// Above this build's highest level (2 since step 9a-1): refused.
	rec = e.serve(h, request{method: http.MethodPost, path: featureLevelPath, role: auth.RoleAdmin, body: `{"level":3}`})
	if eb := errorOf(t, rec.Body.Bytes()); rec.Code != 409 || eb.Code != CodeClusterRefused || !strings.Contains(eb.Message, "supports feature levels up to 2") {
		t.Fatalf("raise to 3: %d %s", rec.Code, rec.Body)
	}
	rec = e.serve(h, request{method: http.MethodGet, path: Prefix + "/cluster", role: auth.RoleViewer})
	var view models.Cluster
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &view) != nil || view.FeatureLevel != 1 || view.MaxFeatureLevel != 2 ||
		!strings.Contains(rec.Body.String(), `"feature_level":1,"max_feature_level":2`) {
		t.Fatalf("view: %s", rec.Body)
	}
}
