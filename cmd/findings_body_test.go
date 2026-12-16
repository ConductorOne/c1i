package cmd

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// inlineBodyBodies holds, per --body list command path, a request object its
// endpoint accepts (FindingSearchRequest, FindingAuditServiceSearchRequest).
var inlineBodyBodies = map[string]string{
	"/api/v1/findings/search":       `{"query":"x","appIds":["a1"]}`,
	"/api/v1/search/finding_audits": `{"findingId":"abcdefghijklmnopqrstuvwxyz1"}`,
}

// runInlineBody runs each bodyFileListCommands row that takes --body with
// --body body plus extra args, against a one-page stub.
func runInlineBody(t *testing.T, test func(t *testing.T, path string, run func(body string, extra ...string) (mutResult, []map[string]any))) {
	t.Helper()
	n := 0
	for _, c := range bodyFileListCommands {
		if !c.inline {
			continue
		}
		n++
		t.Run(c.name, func(t *testing.T) {
			test(t, c.path, func(body string, extra ...string) (mutResult, []map[string]any) {
				srv, requests := onePageStub(t)
				t.Setenv("C1I_URL", mutTestURL)
				args := append(append(append([]string{}, c.args...), "--body", body), extra...)
				res := runCLI(t, func() { stubListClient(t, srv) }, nil, args...)
				return res, requests()
			})
		})
	}
	if n == 0 {
		t.Fatal("no bodyFileListCommands row takes --body")
	}
}

// TestFindingsBodyInlineJSON checks that --body sends exactly its object,
// plus the pageSize c1i sets.
func TestFindingsBodyInlineJSON(t *testing.T) {
	runInlineBody(t, func(t *testing.T, path string, run func(string, ...string) (mutResult, []map[string]any)) {
		body, ok := inlineBodyBodies[path]
		if !ok {
			t.Fatalf("no request body for %s in inlineBodyBodies", path)
		}
		res, sent := run(body)
		if res.exit != 0 {
			t.Fatalf("exit = %d, stderr = %q", res.exit, res.stderr)
		}
		if len(sent) != 1 {
			t.Fatalf("sent %d requests, want 1", len(sent))
		}
		var want map[string]any
		if err := json.Unmarshal([]byte(body), &want); err != nil {
			t.Fatal(err)
		}
		// pageSize is c1i's own (pagingBodyKeys); everything else is the input.
		if _, ok := sent[0]["pageSize"].(float64); !ok {
			t.Errorf("request body %v has no numeric pageSize", sent[0])
		}
		delete(sent[0], "pageSize")
		if !reflect.DeepEqual(sent[0], want) {
			t.Errorf("request body = %v, want %v", sent[0], want)
		}
	})
}

// TestFindingsBodyMutualExclusion checks that --body and --body-file together
// exit 2 before any I/O: the --body-file path does not exist, so reading it
// first would report a read error instead.
func TestFindingsBodyMutualExclusion(t *testing.T) {
	runInlineBody(t, func(t *testing.T, _ string, run func(string, ...string) (mutResult, []map[string]any)) {
		res, sent := run(`{}`, "--body-file", filepath.Join(t.TempDir(), "missing.json"))
		if res.exit != exitUsage {
			t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
		}
		if !strings.Contains(res.stderr, "--body and --body-file are mutually exclusive") {
			t.Errorf("stderr %q does not name exclusivity", res.stderr)
		}
		if len(sent) != 0 {
			t.Errorf("sent %d requests, want 0", len(sent))
		}
	})
}

// TestFindingsBodyRejectsNonObject checks that --body exits 2 with
// --body-file's wording for null, malformed JSON, and valid non-object JSON.
func TestFindingsBodyRejectsNonObject(t *testing.T) {
	cases := []struct{ body, want string }{
		{"null", "--body must contain a JSON object, not null"},
		{"{not json}", "parsing --body as JSON object: "},
		{"[]", "parsing --body as JSON object: "},
		{`"x"`, "parsing --body as JSON object: "},
	}
	runInlineBody(t, func(t *testing.T, _ string, run func(string, ...string) (mutResult, []map[string]any)) {
		for _, tc := range cases {
			t.Run(tc.body, func(t *testing.T) {
				res, sent := run(tc.body)
				if res.exit != exitUsage {
					t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
				}
				if !strings.Contains(res.stderr, tc.want) {
					t.Errorf("stderr %q does not contain %q", res.stderr, tc.want)
				}
				if len(sent) != 0 {
					t.Errorf("sent %d requests, want 0", len(sent))
				}
			})
		}
	})
}

// TestFindingsBodyUsageExampleFitsEndpoint checks that each --body usage
// example names a field of its own command's request message:
// FindingAuditServiceSearchRequest has findingId but no query.
func TestFindingsBodyUsageExampleFitsEndpoint(t *testing.T) {
	for _, tc := range []struct {
		cmd       *cobra.Command
		want, not string
	}{
		{findingsSearchCmd, `'{"query":"..."}'`, ""},
		{findingsAuditsSearchCmd, `'{"findingId":"..."}'`, `"query"`},
	} {
		usage := tc.cmd.Flags().Lookup("body").Usage
		if !strings.Contains(usage, tc.want) {
			t.Errorf("%s: --body usage %q does not contain %s", tc.cmd.CommandPath(), usage, tc.want)
		}
		if tc.not != "" && strings.Contains(usage, tc.not) {
			t.Errorf("%s: --body usage %q names %s, which its endpoint lacks", tc.cmd.CommandPath(), usage, tc.not)
		}
	}
}
