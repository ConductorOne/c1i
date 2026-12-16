package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/client"
	"github.com/spf13/cobra"
)

// findingsBodyCommands are the two search commands that accept --body.
var findingsBodyCommands = []struct {
	name string
	args []string
	path string
}{
	{"findings search", []string{"findings", "search"}, "/api/v1/findings/search"},
	{"findings audits search", []string{"findings", "audits", "search"}, "/api/v1/search/finding_audits"},
}

// stubFindingsListClient replaces newListClient with one that uses srv.
func stubFindingsListClient(t *testing.T, srv *httptest.Server) {
	t.Helper()
	orig := newListClient
	newListClient = func(_ *cobra.Command, _ string) (*client.Client, error) {
		return client.NewForTesting(srv.URL, srv.Client()), nil
	}
	t.Cleanup(func() { newListClient = orig })
}

// findingsListStub serves a single empty page so list commands terminate.
func findingsListStub(t *testing.T) (*httptest.Server, func() []map[string]any) {
	t.Helper()
	var seen []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		body := map[string]any{}
		_ = json.Unmarshal(raw, &body)
		seen = append(seen, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"list":[],"nextPageToken":""}`)
	}))
	t.Cleanup(srv.Close)
	return srv, func() []map[string]any { return append([]map[string]any(nil), seen...) }
}

// TestFindingsBodyInlineJSON checks that --body sends the JSON object to the
// server just like --body-file, for both findings search and audits search.
func TestFindingsBodyInlineJSON(t *testing.T) {
	for _, cmd := range findingsBodyCommands {
		t.Run(cmd.name, func(t *testing.T) {
			srv, requests := findingsListStub(t)
			t.Setenv("C1I_URL", mutTestURL)
			args := append(append([]string{}, cmd.args...), "--body", `{"appId":"a1"}`)
			res := runCLI(t, func() { stubFindingsListClient(t, srv) }, nil, args...)
			if res.exit != 0 {
				t.Fatalf("exit = %d, stderr = %q", res.exit, res.stderr)
			}
			got := requests()
			if len(got) == 0 {
				t.Fatal("no requests sent")
			}
			if v, _ := got[0]["appId"].(string); v != "a1" {
				t.Errorf("request body appId = %q, want %q", v, "a1")
			}
		})
	}
}

// TestFindingsBodyMutualExclusion checks that --body and --body-file together
// exit 2 before any request is sent.
func TestFindingsBodyMutualExclusion(t *testing.T) {
	for _, cmd := range findingsBodyCommands {
		t.Run(cmd.name, func(t *testing.T) {
			srv, requests := findingsListStub(t)
			f := writeTempFile(t, `{}`)
			t.Setenv("C1I_URL", mutTestURL)
			args := append(append([]string{}, cmd.args...), "--body", `{"appId":"a1"}`, "--body-file", f)
			res := runCLI(t, func() { stubFindingsListClient(t, srv) }, nil, args...)
			if res.exit != exitUsage {
				t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
			}
			if !strings.Contains(res.stderr, "--body and --body-file are mutually exclusive") {
				t.Errorf("stderr %q does not name exclusivity", res.stderr)
			}
			if len(requests()) != 0 {
				t.Errorf("sent %d requests, want 0", len(requests()))
			}
		})
	}
}

// TestFindingsBodyNull checks that --body 'null' exits 2.
func TestFindingsBodyNull(t *testing.T) {
	for _, cmd := range findingsBodyCommands {
		t.Run(cmd.name, func(t *testing.T) {
			srv, requests := findingsListStub(t)
			t.Setenv("C1I_URL", mutTestURL)
			args := append(append([]string{}, cmd.args...), "--body", "null")
			res := runCLI(t, func() { stubFindingsListClient(t, srv) }, nil, args...)
			if res.exit != exitUsage {
				t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
			}
			if !strings.Contains(res.stderr, "--body must be a JSON object") {
				t.Errorf("stderr %q does not describe null rejection", res.stderr)
			}
			if len(requests()) != 0 {
				t.Errorf("sent %d requests, want 0", len(requests()))
			}
		})
	}
}

// TestFindingsBodyInvalidJSON checks that malformed --body exits 2.
func TestFindingsBodyInvalidJSON(t *testing.T) {
	for _, cmd := range findingsBodyCommands {
		t.Run(cmd.name, func(t *testing.T) {
			srv, requests := findingsListStub(t)
			t.Setenv("C1I_URL", mutTestURL)
			args := append(append([]string{}, cmd.args...), "--body", "{not json}")
			res := runCLI(t, func() { stubFindingsListClient(t, srv) }, nil, args...)
			if res.exit != exitUsage {
				t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
			}
			if !strings.Contains(res.stderr, "invalid JSON in --body") {
				t.Errorf("stderr %q does not describe JSON error", res.stderr)
			}
			if len(requests()) != 0 {
				t.Errorf("sent %d requests, want 0", len(requests()))
			}
		})
	}
}

// TestFindingsBodyPagingKeysRefused checks that --body with paging keys exits 2.
func TestFindingsBodyPagingKeysRefused(t *testing.T) {
	pagingCases := []struct {
		key string
		val any
	}{
		{"pageToken", "tok"},
		{"pageSize", 10},
		{"page_token", "tok"},
		{"page_size", 10},
	}
	for _, cmd := range findingsBodyCommands {
		for _, kv := range pagingCases {
			t.Run(cmd.name+"/"+kv.key, func(t *testing.T) {
				srv, requests := findingsListStub(t)
				b, _ := json.Marshal(map[string]any{kv.key: kv.val})
				t.Setenv("C1I_URL", mutTestURL)
				args := append(append([]string{}, cmd.args...), "--body", string(b))
				res := runCLI(t, func() { stubFindingsListClient(t, srv) }, nil, args...)
				if res.exit != exitUsage {
					t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
				}
				if !strings.Contains(res.stderr, kv.key) {
					t.Errorf("stderr %q does not name refused key %q", res.stderr, kv.key)
				}
				if len(requests()) != 0 {
					t.Errorf("sent %d requests, want 0", len(requests()))
				}
			})
		}
	}
}

// TestFindingsAuditsBodyFindingIdAllowed verifies that findingId is not an
// owned key on findings audits search (it is an optional filter, not set by
// the CLI) and passes through to the server.
func TestFindingsAuditsBodyFindingIdAllowed(t *testing.T) {
	srv, requests := findingsListStub(t)
	t.Setenv("C1I_URL", mutTestURL)
	args := []string{"findings", "audits", "search", "--body", `{"findingId":"abcdefghijklmnopqrstuvwxyz1"}`}
	res := runCLI(t, func() { stubFindingsListClient(t, srv) }, nil, args...)
	if res.exit != 0 {
		t.Fatalf("exit = %d, stderr = %q", res.exit, res.stderr)
	}
	got := requests()
	if len(got) == 0 {
		t.Fatal("no requests sent")
	}
	if v, _ := got[0]["findingId"].(string); v != "abcdefghijklmnopqrstuvwxyz1" {
		t.Errorf("findingId = %q, want %q", v, "abcdefghijklmnopqrstuvwxyz1")
	}
}
