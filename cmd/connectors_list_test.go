package cmd

import (
	"net/http"
	"strings"
	"testing"
)

// TestConnectorRowDeletedAtIsNullNotEmptyString pins that deleted_at is
// untyped nil, not "", on a live connector — "" is truthy in jq and would
// make `jq 'select(.deleted_at)'` match every row. mcp servers delete
// cascades into a connector's toolsets/tools, so being able to tell a
// deleted connector from a live one in a listing matters for audit.
func TestConnectorRowDeletedAtIsNullNotEmptyString(t *testing.T) {
	tests := []struct {
		name      string
		deletedAt string
		want      any
	}{
		{name: "live connector", deletedAt: "", want: nil},
		{name: "deleted connector", deletedAt: "2026-01-02T03:04:05Z", want: "2026-01-02T03:04:05Z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			item := connectorListItem{}
			item.Connector.ID = "c1"
			item.Connector.DeletedAt = tt.deletedAt
			row := connectorRow(item)
			got, ok := row["deleted_at"]
			if !ok {
				t.Fatal("row has no deleted_at key")
			}
			if tt.want == nil {
				if got != nil {
					t.Fatalf("deleted_at = %#v, want untyped nil", got)
				}
				return
			}
			if got != tt.want {
				t.Errorf("deleted_at = %v, want %v", got, tt.want)
			}
		})
	}
}

// connectorsListServer builds a test server for connectors list fan-out tests.
// It serves /api/v1/apps (returning apps) and /api/v1/apps/{id}/connectors
// (returning connectors per app). route handles everything else.
func connectorsListServer(t *testing.T, apps []string, connectors map[string]string, route func(*http.Request, int) mutReply) *mutServer {
	t.Helper()
	return newMutServer(t, func(r *http.Request, n int) mutReply {
		p := r.URL.EscapedPath()
		if p == "/api/v1/apps" {
			parts := make([]string, len(apps))
			for i, id := range apps {
				parts[i] = `{"id":"` + id + `"}`
			}
			return mutReply{body: `{"list":[` + strings.Join(parts, ",") + `]}`}
		}
		for _, id := range apps {
			if p == "/api/v1/apps/"+id+"/connectors" {
				body, ok := connectors[id]
				if !ok {
					body = `{"list":[]}`
				}
				return mutReply{body: body}
			}
		}
		if route != nil {
			return route(r, n)
		}
		return mutReply{status: 404, body: `{}`}
	})
}

// stubListAndMut points both newClient and newListClient at srv.
func stubListAndMut(t *testing.T, srv *mutServer) {
	t.Helper()
	stubMutationClient(t, srv.srv, 0)
	orig := newListClient
	newListClient = newClient
	t.Cleanup(func() { newListClient = orig })
}

// TestConnectorsListFanOut verifies that omitting --app-id fans out over all
// apps and streams connectors from each one.
func TestConnectorsListFanOut(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1", "a2"},
		map[string]string{
			"a1": `{"list":[{"connector":{"id":"c1","appId":"a1","displayName":"Conn1"}}]}`,
			"a2": `{"list":[{"connector":{"id":"c2","appId":"a2","displayName":"Conn2"}}]}`,
		}, nil)
	r := runCLI(t, func() { stubListAndMut(t, srv) }, nil, "connectors", "list")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v), stderr: %s", r.exit, r.err, r.stderr)
	}
	if !strings.Contains(r.stdout, `"id":"c1"`) || !strings.Contains(r.stdout, `"app_id":"a1"`) {
		t.Errorf("missing c1 row: %s", r.stdout)
	}
	if !strings.Contains(r.stdout, `"id":"c2"`) || !strings.Contains(r.stdout, `"app_id":"a2"`) {
		t.Errorf("missing c2 row: %s", r.stdout)
	}
}

// TestConnectorsListFanOutHonorsLimit verifies that --limit stops the fan-out
// after N total rows across apps.
func TestConnectorsListFanOutHonorsLimit(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1", "a2"},
		map[string]string{
			"a1": `{"list":[{"connector":{"id":"c1","appId":"a1"}},{"connector":{"id":"c1b","appId":"a1"}}]}`,
			"a2": `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`,
		}, nil)
	r := runCLI(t, func() { stubListAndMut(t, srv) }, nil, "connectors", "list", "--limit", "1")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v)", r.exit, r.err)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if len(lines) != 1 {
		t.Errorf("got %d rows, want 1: %s", len(lines), r.stdout)
	}
	if !strings.Contains(r.stdout, `"id":"c1"`) {
		t.Errorf("first row should be c1: %s", r.stdout)
	}
}

// TestConnectorsListFanOutContinuesOnPerAppError verifies that a per-app error
// is reported on stderr and the listing continues with remaining apps.
func TestConnectorsListFanOutContinuesOnPerAppError(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		p := r.URL.EscapedPath()
		switch p {
		case "/api/v1/apps":
			return mutReply{body: `{"list":[{"id":"bad"},{"id":"a2"}]}`}
		case "/api/v1/apps/bad/connectors":
			return mutReply{status: 500, body: `{"message":"internal error"}`}
		case "/api/v1/apps/a2/connectors":
			return mutReply{body: `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv) }, nil, "connectors", "list")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v)", r.exit, r.err)
	}
	if !strings.Contains(r.stderr, "Warning:") {
		t.Errorf("expected warning on stderr for bad app, got: %s", r.stderr)
	}
	if !strings.Contains(r.stdout, `"id":"c2"`) {
		t.Errorf("expected c2 from healthy app a2: %s", r.stdout)
	}
}

// TestConnectorsListPageTokenRequiresAppID verifies that --page-token without
// --app-id exits 2.
func TestConnectorsListPageTokenRequiresAppID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	r := runCLI(t, nil, nil, "connectors", "list", "--page-token", "tok")
	if r.exit != exitUsage {
		t.Errorf("exit %d (%v), want %d", r.exit, r.err, exitUsage)
	}
	if !strings.Contains(r.stderr, "--page-token requires --app-id") {
		t.Errorf("stderr %q, want --page-token requires --app-id message", r.stderr)
	}
}

// TestConnectorsListWithAppIDUsesPerAppPath verifies that with --app-id the
// command only fetches the per-app endpoint and does not call /api/v1/apps.
func TestConnectorsListWithAppIDUsesPerAppPath(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		if r.URL.EscapedPath() == "/api/v1/apps/a1/connectors" {
			return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}]}`}
		}
		return mutReply{status: 500, body: `{"message":"unexpected request"}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv) }, nil, "connectors", "list", "--app-id", "a1")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v), stderr: %s", r.exit, r.err, r.stderr)
	}
	if !strings.Contains(r.stdout, `"id":"c1"`) {
		t.Errorf("missing c1: %s", r.stdout)
	}
	// Verify only one request was made (the per-app connectors endpoint).
	reqs := srv.requests()
	if len(reqs) != 1 || reqs[0].rawPath != "/api/v1/apps/a1/connectors" {
		t.Errorf("requests: %+v, want one GET /api/v1/apps/a1/connectors", reqs)
	}
}
