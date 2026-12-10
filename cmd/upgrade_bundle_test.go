package cmd

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/selfupdate"
	"github.com/ConductorOne/c1i/internal/transport"
)

func TestUpgradeBundleOnlyBothEncodings(t *testing.T) {
	for _, modern := range []bool{false, true} {
		for _, preview := range []bool{false, true} {
			for _, pair := range []bool{false, true} {
				t.Run(fmt.Sprintf("modern=%t/preview=%t/pair=%t", modern, preview, pair), func(t *testing.T) {
					sig, d := newFakeSigstore(t), newFakeDist(t)
					sig.modern = modern
					d.publish(t, sig, release{target: "v0.7.0", manifestSemver: "v0.7.0", archive: tarGz(t, []byte("NEW BINARY")), bundleOnly: !pair})
					// Even stale, invalid detached files cannot affect verification.
					d.files["manifest.json.sig"] = []byte("invalid")
					d.files["manifest.json.cert"] = []byte("invalid")
					exe := useDist(t, d, sig.root, "v0.6.0")
					args := []string{"-y"}
					if preview {
						args = append(args, "--dry-run")
					}
					out, err := runUpgrade(t, args...)
					if err != nil {
						t.Fatalf("%v\n%s", err, out)
					}
					want := "NEW BINARY"
					if preview {
						want = "OLD BINARY"
						if !strings.Contains(out, "sha256") || !strings.Contains(out, "v0.7.0") {
							t.Fatal(out)
						}
					}
					if readFile(t, exe) != want {
						t.Fatal("unexpected installed binary")
					}
					if d.requested("manifest.json.sig") || d.requested("manifest.json.cert") {
						t.Fatal("downloaded detached material")
					}
					if !d.requested("manifest.json.sigstore.json") {
						t.Fatal("did not verify the bundle")
					}
					if preview && d.requested("c1i.tar.gz") {
						t.Fatal("dry run downloaded archive")
					}
				})
			}
		}
	}
}

func TestUpgradeBundleFailures(t *testing.T) {
	for _, preview := range []bool{false, true} {
		for _, tc := range []struct {
			name                       string
			status, want               int
			redirect, missing, invalid bool
		}{
			{name: "not found", status: 404, want: exitNotFound},
			{name: "rate limited", status: 429, want: exitRateLimited},
			{name: "server error", status: 500, want: exitServer},
			{name: "refused redirect", redirect: true, want: exitUpstream},
			{name: "bundle not listed", missing: true, want: exitUpstream},
			{name: "invalid bundle", invalid: true, want: exitUpstream},
		} {
			t.Run(fmt.Sprintf("%s/preview=%t", tc.name, preview), func(t *testing.T) {
				sig, d := newFakeSigstore(t), newFakeDist(t)
				d.publish(t, sig, release{target: "v0.7.0", manifestSemver: "v0.7.0", archive: tarGz(t, []byte("NEW BINARY")), unsigned: tc.missing})
				if tc.invalid {
					d.files["manifest.json.sigstore.json"] = []byte("invalid")
				}
				d.handler = func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "manifest.json.sigstore.json") {
						if tc.redirect {
							http.Redirect(w, r, "/elsewhere", http.StatusFound)
							return
						}
						if tc.status != 0 {
							w.WriteHeader(tc.status)
							return
						}
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write(d.files[strings.TrimPrefix(r.URL.Path, "/c1i/")])
				}
				exe := useDist(t, d, sig.root, "v0.6.0")
				args := []string{"-y"}
				if preview {
					args = append(args, "--dry-run")
				}
				_, err := runUpgrade(t, args...)
				if exitCode(err) != tc.want {
					t.Fatalf("exit %d: %v", exitCode(err), err)
				}
				msg := displayError(err).Error()
				if tc.missing || tc.invalid {
					if !strings.Contains(msg, "reinstall") || !strings.Contains(msg, "this copy cannot verify") {
						t.Fatal(msg)
					}
				} else {
					if !strings.Contains(msg, "download failed") || !strings.Contains(msg, "try again") {
						t.Fatal(msg)
					}
					if tc.status != 0 && !strings.Contains(msg, fmt.Sprint(tc.status)) {
						t.Fatal(msg)
					}
				}
				if tc.missing && !strings.Contains(msg, "bundle not listed") {
					t.Fatal(msg)
				}
				if readFile(t, exe) != "OLD BINARY" || d.requested("c1i.tar.gz") {
					t.Fatal("failed verification touched archive/binary")
				}
			})
		}
	}
}

func TestUpgradeVerificationUsesProductionIdentity(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "upgrade.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "VerifyManifest" {
			return true
		}
		count++
		if len(call.Args) != 6 {
			t.Fatalf("VerifyManifest has %d arguments", len(call.Args))
		}
		for index, expected := range map[int][2]string{
			3: {"selfupdate", "ReleaseSourceRepositoryURI"},
			4: {"manifest", "Semver"},
			5: {"selfupdate", "ReleaseSANPattern"},
		} {
			arg, ok := call.Args[index].(*ast.SelectorExpr)
			if !ok {
				t.Fatalf("identity argument %d is not a fixed selector", index)
			}
			base, ok := arg.X.(*ast.Ident)
			if !ok || base.Name != expected[0] || arg.Sel.Name != expected[1] {
				t.Fatalf("identity argument %d is not %s.%s", index, expected[0], expected[1])
			}
		}
		return true
	})
	if count != 1 {
		t.Fatalf("found %d manifest verifier calls", count)
	}
}

type upgradeDoerFunc func(*http.Request) (*transport.Response, error)

func (f upgradeDoerFunc) Do(r *http.Request) (*transport.Response, error) { return f(r) }

func TestUpgradeTrustRootDownloadFailures(t *testing.T) {
	for _, preview := range []bool{false, true} {
		for _, status := range []int{404, 429, 500} {
			t.Run(fmt.Sprintf("status=%d/preview=%t", status, preview), func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				sig, d := newFakeSigstore(t), newFakeDist(t)
				d.publish(t, sig, release{target: "v0.7.0", manifestSemver: "v0.7.0", archive: tarGz(t, []byte("NEW BINARY"))})
				exe := useDist(t, d, sig.root, "v0.6.0")
				distDoer := transport.New(d.srv.Client().Transport, transport.WithMaxRetries(0))
				newUpgradeClient = func() *selfupdate.Client {
					return &selfupdate.Client{BaseURL: d.srv.URL + "/c1i", HTTP: upgradeDoerFunc(func(req *http.Request) (*transport.Response, error) {
						if strings.HasPrefix(req.URL.String(), d.srv.URL+"/") {
							return distDoer.Do(req)
						}
						if !strings.HasPrefix(req.URL.String(), "https://tuf-repo-cdn.sigstore.dev/") {
							t.Errorf("unexpected host: %s", req.URL)
						}
						return &transport.Response{StatusCode: status, Body: []byte("unavailable")}, nil
					})}
				}
				args := []string{"-y"}
				if preview {
					args = append(args, "--dry-run")
				}
				_, err := runUpgrade(t, args...)
				want := map[int]int{404: exitNotFound, 429: exitRateLimited, 500: exitServer}[status]
				if exitCode(err) != want {
					t.Fatalf("exit %d: %v", exitCode(err), err)
				}
				msg := displayError(err).Error()
				if !strings.Contains(msg, "trust root unavailable") || !strings.Contains(msg, "try again") || !strings.Contains(msg, fmt.Sprint(status)) {
					t.Fatal(msg)
				}
				if readFile(t, exe) != "OLD BINARY" || d.requested("c1i.tar.gz") {
					t.Fatal("trust failure touched binary/archive")
				}
			})
		}
	}
}
