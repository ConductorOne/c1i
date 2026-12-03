package cmd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

// TestFindingsListIsHiddenAlias checks that "findings list" is a hidden command
// (not shown in "findings --help") that routes to the same search endpoint as
// "findings search".
func TestFindingsListIsHiddenAlias(t *testing.T) {
	if !findingsListCmd.Hidden {
		t.Error("findingsListCmd.Hidden must be true: 'list' should not appear in 'findings --help'")
	}
	if findingsListCmd.Use != "list" {
		t.Errorf("findingsListCmd.Use = %q, want %q", findingsListCmd.Use, "list")
	}
}

// TestFindingsListRoutesToSearch verifies that "findings list" POSTs to the same
// /api/v1/findings/search endpoint as "findings search" and emits NDJSON rows.
func TestFindingsListRoutesToSearch(t *testing.T) {
	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPaths = append(gotPaths, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"list":[{"id":"f1","severity":"HIGH","state":"OPEN"}],"nextPageToken":""}`)
	}))
	defer srv.Close()

	t.Setenv("C1I_URL", "https://example.invalid")
	orig := newListClient
	newListClient = func(_ *cobra.Command, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client()), nil
	}
	t.Cleanup(func() { newListClient = orig })

	res := runCLI(t, nil, nil, "findings", "list")
	if res.exit != 0 {
		t.Fatalf("exit = %d, stderr = %q", res.exit, res.stderr)
	}
	if len(gotPaths) != 1 || gotPaths[0] != "POST /api/v1/findings/search" {
		t.Errorf("requests = %v, want [POST /api/v1/findings/search]", gotPaths)
	}
	if !strings.Contains(res.stdout, `"id":"f1"`) {
		t.Errorf("stdout does not contain expected row: %q", res.stdout)
	}
}
