package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/ConductorOne/c1i/internal/tokensource"
	"github.com/spf13/cobra"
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
// (returning connectors per app); anything else is a 404.
func connectorsListServer(t *testing.T, apps []string, connectors map[string]string) *mutServer {
	t.Helper()
	return newMutServer(t, func(r *http.Request, _ int) mutReply {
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
		return mutReply{status: 404, body: `{}`}
	})
}

// stubListAndMut points both newClient and newListClient at srv.
func stubListAndMut(t *testing.T, srv *httptest.Server) {
	t.Helper()
	stubMutationClient(t, srv, 0)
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
		})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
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
		})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--limit", "1")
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
	for _, req := range srv.requests() {
		if req.rawPath == "/api/v1/apps/a2/connectors" {
			t.Errorf("fetched a2 after --limit was met")
		}
	}
}

// TestConnectorsListFanOutContinuesOnPerAppError verifies that a per-app error
// is reported on stderr, the listing continues with remaining apps, and the
// run still exits with the failure's class.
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
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d", r.exit, r.err, exitServer)
	}
	if !strings.Contains(r.stderr, "Warning:") || !strings.Contains(r.stderr, "1 of 2 apps failed") {
		t.Errorf("expected warning and failure count on stderr, got: %s", r.stderr)
	}
	if !strings.Contains(r.stdout, `"id":"c2"`) {
		t.Errorf("expected c2 from healthy app a2: %s", r.stdout)
	}
}

// TestConnectorsListFanOutNoticeCarriesAppID pins app_id as a field of the
// per-app JSON notice, not only inside its text.
func TestConnectorsListFanOutNoticeCarriesAppID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields", "error_format")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			return mutReply{body: `{"list":[{"id":"bad"}]}`}
		case "/api/v1/apps/bad/connectors":
			return mutReply{status: 500, body: `{"message":"internal error"}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--error-format", "json")
	var found bool
	for _, line := range strings.Split(strings.TrimSpace(r.stderr), "\n") {
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) == nil && obj["notice"] != nil && obj["app_id"] == "bad" {
			found = true
		}
	}
	if !found {
		t.Errorf("no notice with app_id field on stderr: %s", r.stderr)
	}
}

// TestConnectorsListFanOutAllAppsFail pins that a fan-out where every app
// fails exits with the API's class, not 0.
func TestConnectorsListFanOutAllAppsFail(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		if r.URL.EscapedPath() == "/api/v1/apps" {
			return mutReply{body: `{"list":[{"id":"a1"},{"id":"a2"}]}`}
		}
		return mutReply{status: 403, body: `{"message":"forbidden"}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitAuth {
		t.Fatalf("exit %d (%v), want %d", r.exit, r.err, exitAuth)
	}
	if r.stdout != "" {
		t.Errorf("stdout = %q, want empty", r.stdout)
	}
	if !strings.Contains(r.stderr, "2 of 2 apps failed") {
		t.Errorf("stderr lacks failure count: %s", r.stderr)
	}
}

// TestConnectorsListFanOutStopsOn401 pins that a 401 ends the fan-out: later
// apps would fail the same way.
func TestConnectorsListFanOutStopsOn401(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		if r.URL.EscapedPath() == "/api/v1/apps" {
			return mutReply{body: `{"list":[{"id":"a1"},{"id":"a2"},{"id":"a3"}]}`}
		}
		return mutReply{status: 401, body: `{"message":"unauthenticated"}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitAuth {
		t.Fatalf("exit %d (%v), want %d", r.exit, r.err, exitAuth)
	}
	if reqs := srv.requests(); len(reqs) != 2 {
		t.Errorf("requests: %+v, want apps list plus one per-app call", reqs)
	}
}

// TestConnectorsListFanOutStopsOnWriteError pins that a stdout write error
// ends the fan-out instead of fetching every remaining app.
func TestConnectorsListFanOutStopsOnWriteError(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1", "a2"},
		map[string]string{
			"a1": `{"list":[{"connector":{"id":"c1","appId":"a1"}}]}`,
			"a2": `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`,
		})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, failingWriter{}, "connectors", "list")
	if r.exit == 0 {
		t.Fatalf("exit 0, want a failure")
	}
	if reqs := srv.requests(); len(reqs) != 2 {
		t.Errorf("requests: %+v, want apps list plus one per-app call", reqs)
	}
}

// TestConnectorsListFanOutFillsMissingAppID pins that a connector without
// appId still names the app it was listed under.
func TestConnectorsListFanOutFillsMissingAppID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1"},
		map[string]string{"a1": `{"list":[{"connector":{"id":"c1"}},{"connector":{"id":"c2","appId":"other"}}]}`})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v)", r.exit, r.err)
	}
	if !strings.Contains(r.stdout, `"app_id":"a1","deleted_at":null,"display_name":null,"id":"c1"`) {
		t.Errorf("c1 row lacks app_id a1: %s", r.stdout)
	}
	if !strings.Contains(r.stdout, `"app_id":"other"`) {
		t.Errorf("c2 row should keep its own appId: %s", r.stdout)
	}
}

// TestConnectorsListFanOutPagesAppsList pins that every page of the apps list
// is fanned out over, not only the first.
func TestConnectorsListFanOutPagesAppsList(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			if r.URL.Query().Get("page_token") == "p2" {
				return mutReply{body: `{"list":[{"id":"a2"}]}`}
			}
			return mutReply{body: `{"list":[{"id":"a1"}],"nextPageToken":"p2"}`}
		case "/api/v1/apps/a1/connectors":
			return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}]}`}
		case "/api/v1/apps/a2/connectors":
			return mutReply{body: `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v)", r.exit, r.err)
	}
	if !strings.Contains(r.stdout, `"id":"c1"`) || !strings.Contains(r.stdout, `"id":"c2"`) {
		t.Errorf("want rows from both apps pages: %s", r.stdout)
	}
}

// TestConnectorsListFanOutDedupesRepeatedAppID pins that an app id returned on
// two apps pages is listed once, so its connectors are not printed twice.
func TestConnectorsListFanOutDedupesRepeatedAppID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			if r.URL.Query().Get("page_token") == "p2" {
				return mutReply{body: `{"list":[{"id":"a1"},{"id":"a2"}]}`}
			}
			return mutReply{body: `{"list":[{"id":"a1"}],"nextPageToken":"p2"}`}
		case "/api/v1/apps/a1/connectors":
			return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}]}`}
		case "/api/v1/apps/a2/connectors":
			return mutReply{status: 500, body: `{"message":"internal error"}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d", r.exit, r.err, exitServer)
	}
	if n := strings.Count(r.stdout, `"id":"c1"`); n != 1 {
		t.Errorf("c1 row printed %d times, want 1: %s", n, r.stdout)
	}
	var a1Calls int
	for _, req := range srv.requests() {
		if req.rawPath == "/api/v1/apps/a1/connectors" {
			a1Calls++
		}
	}
	if a1Calls != 1 {
		t.Errorf("a1 connectors requested %d times, want 1", a1Calls)
	}
	if !strings.Contains(r.stderr, "1 of 2 apps failed") {
		t.Errorf("failure count should count distinct apps: %s", r.stderr)
	}
}

// TestConnectorsListFanOutAppsListFailure pins that a failed apps list exits
// with its class and fans out over nothing.
func TestConnectorsListFanOutAppsListFailure(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, fixedReply(500, `{"message":"internal error"}`))
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d", r.exit, r.err, exitServer)
	}
	for _, req := range srv.requests() {
		if req.rawPath != "/api/v1/apps" {
			t.Errorf("unexpected request %s after apps list failed", req.rawPath)
		}
	}
}

// TestConnectorsListFanOutPagesPerApp pins per-app pagination and that
// --page-size is sent as page_size on every per-app request.
func TestConnectorsListFanOutPagesPerApp(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	var mu sync.Mutex
	var sizes []string
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		q := r.URL.Query()
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			return mutReply{body: `{"list":[{"id":"a1"},{"id":"a2"}]}`}
		case "/api/v1/apps/a1/connectors":
			mu.Lock()
			sizes = append(sizes, q.Get("page_size"))
			mu.Unlock()
			if q.Get("page_token") == "t2" {
				return mutReply{body: `{"list":[{"connector":{"id":"c1b","appId":"a1"}}]}`}
			}
			return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}],"nextPageToken":"t2"}`}
		case "/api/v1/apps/a2/connectors":
			mu.Lock()
			sizes = append(sizes, q.Get("page_size"))
			mu.Unlock()
			return mutReply{body: `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--page-size", "7")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v)", r.exit, r.err)
	}
	for _, id := range []string{"c1", "c1b", "c2"} {
		if !strings.Contains(r.stdout, `"id":"`+id+`"`) {
			t.Errorf("missing %s: %s", id, r.stdout)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(sizes) != 3 {
		t.Fatalf("per-app requests = %d, want 3", len(sizes))
	}
	for _, s := range sizes {
		if s != "7" {
			t.Errorf("page_size = %q, want 7 on every per-app request", s)
		}
	}
}

// TestConnectorsListFanOutProjectsFields pins --fields across the fan-out.
func TestConnectorsListFanOutProjectsFields(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1", "a2"},
		map[string]string{
			"a1": `{"list":[{"connector":{"id":"c1","appId":"a1","displayName":"Conn1"}}]}`,
			"a2": `{"list":[{"connector":{"id":"c2","appId":"a2","displayName":"Conn2"}}]}`,
		})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--fields", "id,app_id")
	if r.exit != 0 {
		t.Fatalf("exit %d (%v)", r.exit, r.err)
	}
	want := `{"app_id":"a1","id":"c1"}` + "\n" + `{"app_id":"a2","id":"c2"}` + "\n"
	if r.stdout != want {
		t.Errorf("stdout = %q, want %q", r.stdout, want)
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
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--app-id", "a1")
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

// TestConnectorsListFanOutIDlessAppFails pins that an app row without an id
// fails the run (exit 6) instead of silently dropping that app's connectors.
func TestConnectorsListFanOutIDlessAppFails(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			return mutReply{body: `{"list":[{"id":"a1"},{"displayName":"no id"}]}`}
		case "/api/v1/apps/a1/connectors":
			return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}]}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d; stderr: %s", r.exit, r.err, exitServer, r.stderr)
	}
	if !strings.Contains(r.stderr, "has no id") || !strings.Contains(r.stderr, "1 of 2 apps failed") {
		t.Errorf("stderr should name the id-less app and the failure count: %s", r.stderr)
	}
	if !strings.Contains(r.stdout, `"id":"c1"`) {
		t.Errorf("expected c1 from a1: %s", r.stdout)
	}
}

// stubFailPath points newClient and newListClient at srv, failing requests to
// failPath with err and never retrying.
func stubFailPath(t *testing.T, srv *httptest.Server, failPath string, err error) func() {
	return func() {
		build := func(_ *cobra.Command, _ string) (*client.Client, error) {
			hc := &http.Client{Transport: stubRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.EscapedPath() == failPath {
					return nil, err
				}
				return srv.Client().Transport.RoundTrip(r)
			})}
			return client.NewForTesting(srv.URL, hc, client.WithMaxRetries(0)), nil
		}
		origC, origL := newClient, newListClient
		newClient, newListClient = build, build
		t.Cleanup(func() { newClient, newListClient = origC, origL })
	}
}

// TestConnectorsListFanOutContinuesPastPerAppTimeout pins that one app's
// request timeout fails only that app; it is not a canceled run.
func TestConnectorsListFanOutContinuesPastPerAppTimeout(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1", "a2"},
		map[string]string{"a2": `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`})
	// Matches context.DeadlineExceeded, as net/http's Client.Timeout does.
	timeout := fmt.Errorf("Client.Timeout exceeded while awaiting headers: %w", context.DeadlineExceeded)
	r := runCLI(t, stubFailPath(t, srv.srv, "/api/v1/apps/a1/connectors", timeout), nil, "connectors", "list")
	if r.exit == 0 {
		t.Fatalf("exit 0, want a failure; stderr: %s", r.stderr)
	}
	if !strings.Contains(r.stdout, `"id":"c2"`) {
		t.Errorf("a2 not listed after a1 timed out: stdout %q, stderr %s", r.stdout, r.stderr)
	}
	if !strings.Contains(r.stderr, "1 of 2 apps failed") {
		t.Errorf("stderr lacks failure count: %s", r.stderr)
	}
}

// TestConnectorsListFanOutStopsOnCancel pins that canceling the run stops the
// fan-out: no request goes to a later app.
func TestConnectorsListFanOutStopsOnCancel(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			return mutReply{body: `{"list":[{"id":"a1"},{"id":"a2"}]}`}
		case "/api/v1/apps/a1/connectors":
			cancel()
			return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}]}`}
		}
		return mutReply{body: `{"list":[{"connector":{"id":"c2","appId":"a2"}}]}`}
	})
	r := runCLICtx(t, ctx, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if !errors.Is(r.err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", r.err)
	}
	for _, req := range srv.requests() {
		if req.rawPath == "/api/v1/apps/a2/connectors" {
			t.Errorf("fetched a2 after the run was canceled")
		}
	}
}

// TestConnectorsListFanOutWarnsOnceForStuckCursor pins one stderr warning for
// an app whose pagination already reported itself INCOMPLETE.
func TestConnectorsListFanOutWarnsOnceForStuckCursor(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t,
		[]string{"a1"},
		map[string]string{"a1": `{"list":[{"connector":{"id":"c1","appId":"a1"}}],"nextPageToken":"same"}`})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d; stderr: %s", r.exit, r.err, exitServer, r.stderr)
	}
	if n := strings.Count(r.stderr, "Warning:"); n != 1 {
		t.Errorf("got %d warnings, want 1: %s", n, r.stderr)
	}
}

// TestConnectorsListFanOutStopsOnAuthError pins that a per-app call failing
// to obtain a token (*client.AuthError) ends the fan-out with exit 3.
func TestConnectorsListFanOutStopsOnAuthError(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := connectorsListServer(t, []string{"a1", "a2"}, nil)
	tokErr := fmt.Errorf("oauth2: %w", &tokensource.TokenError{StatusCode: 401})
	r := runCLI(t, stubFailPath(t, srv.srv, "/api/v1/apps/a1/connectors", tokErr), nil, "connectors", "list")
	var authErr *client.AuthError
	if !errors.As(r.err, &authErr) {
		t.Errorf("err = %v, want a *client.AuthError", r.err)
	}
	if r.exit != exitAuth {
		t.Fatalf("exit %d (%v), want %d; stderr: %s", r.exit, r.err, exitAuth, r.stderr)
	}
	for _, req := range srv.requests() {
		if req.rawPath == "/api/v1/apps/a2/connectors" {
			t.Errorf("fetched a2 after an authentication failure")
		}
	}
}

// pagedShapeErrorServer serves one app whose connectors page 1 is valid with
// a next page and page 2 has rows without the id c1i reads.
func pagedShapeErrorServer(t *testing.T) *mutServer {
	return newMutServer(t, func(r *http.Request, _ int) mutReply {
		switch r.URL.EscapedPath() {
		case "/api/v1/apps":
			return mutReply{body: `{"list":[{"id":"a1"}]}`}
		case "/api/v1/apps/a1/connectors":
			if r.URL.Query().Get("page_token") == "" {
				return mutReply{body: `{"list":[{"connector":{"id":"c1","appId":"a1"}}],"nextPageToken":"p2"}`}
			}
			return mutReply{body: `{"list":[{"x":{"id":"c2"}}]}`}
		}
		return mutReply{status: 404, body: `{}`}
	})
}

// TestConnectorsListFanOutWarnsOnceForShapeError pins one stderr warning for
// a later-page shape error, which pagination already reports as INCOMPLETE.
func TestConnectorsListFanOutWarnsOnceForShapeError(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := pagedShapeErrorServer(t)
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d; stderr: %s", r.exit, r.err, exitServer, r.stderr)
	}
	if n := strings.Count(r.stderr, "Warning:"); n != 1 {
		t.Errorf("got %d warnings, want 1: %s", n, r.stderr)
	}
}

// TestConnectorsListFanOutWarnedNoticeCarriesAppID pins app_id on the JSON
// notice for failures pagination itself reports (stuck cursor, later-page
// shape error), where the fan-out prints no notice of its own.
func TestConnectorsListFanOutWarnedNoticeCarriesAppID(t *testing.T) {
	cases := map[string]func(t *testing.T) *mutServer{
		"stuck cursor": func(t *testing.T) *mutServer {
			return connectorsListServer(t, []string{"a1"},
				map[string]string{"a1": `{"list":[{"connector":{"id":"c1","appId":"a1"}}],"nextPageToken":"same"}`})
		},
		"shape error": pagedShapeErrorServer,
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("C1I_URL", mutTestURL)
			clearViperOverrides(t, "fields", "error_format")
			srv := mk(t)
			r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--error-format", "json")
			if r.exit != exitServer {
				t.Fatalf("exit %d (%v), want %d; stderr: %s", r.exit, r.err, exitServer, r.stderr)
			}
			var found bool
			for _, line := range strings.Split(strings.TrimSpace(r.stderr), "\n") {
				var obj map[string]any
				if json.Unmarshal([]byte(line), &obj) == nil && obj["notice"] != nil && obj["app_id"] == "a1" {
					found = true
				}
			}
			if !found {
				t.Errorf("no notice with app_id field on stderr: %s", r.stderr)
			}
		})
	}
}

// TestConnectorsListFanOutStopsOn429 pins that a 429 outlasting its retries
// ends the fan-out: later apps would be rate-limited too.
func TestConnectorsListFanOutStopsOn429(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		if r.URL.EscapedPath() == "/api/v1/apps" {
			return mutReply{body: `{"list":[{"id":"a1"},{"id":"a2"},{"id":"a3"}]}`}
		}
		return mutReply{status: 429, body: `{"message":"rate limited"}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitRateLimited {
		t.Fatalf("exit %d (%v), want %d", r.exit, r.err, exitRateLimited)
	}
	if reqs := srv.requests(); len(reqs) != 2 {
		t.Errorf("requests: %+v, want apps list plus one per-app call", reqs)
	}
}

// TestConnectorsListFanOutAllIDlessAppsPageStops pins the documented case of
// an apps page where no row has an id: exit 6 before any connectors request.
func TestConnectorsListFanOutAllIDlessAppsPageStops(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		if r.URL.EscapedPath() == "/api/v1/apps" {
			return mutReply{body: `{"list":[{"displayName":"x"}]}`}
		}
		return mutReply{body: `{"list":[]}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list")
	if r.exit != exitServer {
		t.Fatalf("exit %d (%v), want %d; stderr: %s", r.exit, r.err, exitServer, r.stderr)
	}
	for _, req := range srv.requests() {
		if req.rawPath != "/api/v1/apps" {
			t.Errorf("unexpected request %s after an id-less apps page", req.rawPath)
		}
	}
}

// TestConnectorsListFanOutIDlessNoticeHasNullAppID pins an app_id key (null)
// on the id-less app's JSON notice, so every per-app notice has the key.
func TestConnectorsListFanOutIDlessNoticeHasNullAppID(t *testing.T) {
	t.Setenv("C1I_URL", mutTestURL)
	clearViperOverrides(t, "fields", "error_format")
	srv := newMutServer(t, func(r *http.Request, _ int) mutReply {
		if r.URL.EscapedPath() == "/api/v1/apps" {
			return mutReply{body: `{"list":[{"id":"a1"},{"displayName":"no id"}]}`}
		}
		return mutReply{body: `{"list":[]}`}
	})
	r := runCLI(t, func() { stubListAndMut(t, srv.srv) }, nil, "connectors", "list", "--error-format", "json")
	var found bool
	for _, line := range strings.Split(strings.TrimSpace(r.stderr), "\n") {
		var obj map[string]any
		if json.Unmarshal([]byte(line), &obj) != nil {
			continue
		}
		text, _ := obj["notice"].(string)
		if v, ok := obj["app_id"]; ok && v == nil && strings.Contains(text, "has no id") {
			found = true
		}
	}
	if !found {
		t.Errorf("no id-less notice with a null app_id key: %s", r.stderr)
	}
}
