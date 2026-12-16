package cmd

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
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
// exit 2 before any request is sent.
func TestFindingsBodyMutualExclusion(t *testing.T) {
	runInlineBody(t, func(t *testing.T, _ string, run func(string, ...string) (mutResult, []map[string]any)) {
		res, sent := run(`{}`, "--body-file", writeTempFile(t, `{}`))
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

// TestFindingsBodyPagingKeysRefused checks that a paging key in --body exits 2
// with an error naming --body, not --body-file.
func TestFindingsBodyPagingKeysRefused(t *testing.T) {
	cases := []struct {
		key, owner string
		val        any
	}{
		{"pageToken", "--page-token", "tok"},
		{"pageSize", "--page-size", 10},
		{"page_token", "--page-token", "tok"},
		{"page_size", "--page-size", 10},
	}
	runInlineBody(t, func(t *testing.T, _ string, run func(string, ...string) (mutResult, []map[string]any)) {
		for _, tc := range cases {
			t.Run(tc.key, func(t *testing.T) {
				b, _ := json.Marshal(map[string]any{tc.key: tc.val})
				res, sent := run(string(b))
				if res.exit != exitUsage {
					t.Fatalf("exit = %d, want %d, stderr = %q", res.exit, exitUsage, res.stderr)
				}
				if want := "--body must not contain " + tc.key + "; remove it and use " + tc.owner; !strings.Contains(res.stderr, want) {
					t.Errorf("stderr %q does not contain %q", res.stderr, want)
				}
				if len(sent) != 0 {
					t.Errorf("sent %d requests, want 0", len(sent))
				}
			})
		}
	})
}

// TestFindingsAuditsBodyFindingIdAllowed verifies that findingId is not an
// owned key on findings audits search (it is an optional filter, not set by
// the CLI) and passes through to the server.
func TestFindingsAuditsBodyFindingIdAllowed(t *testing.T) {
	srv, requests := onePageStub(t)
	t.Setenv("C1I_URL", mutTestURL)
	args := []string{"findings", "audits", "search", "--body", `{"findingId":"abcdefghijklmnopqrstuvwxyz1"}`}
	res := runCLI(t, func() { stubListClient(t, srv) }, nil, args...)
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
