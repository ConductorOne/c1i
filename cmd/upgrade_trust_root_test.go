package cmd

import (
	"net/http"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/selfupdate"
	"github.com/ConductorOne/c1i/internal/transport"
)

func TestUpgradeTrustRootValidationHasNoRetryAdvice(t *testing.T) {
	for _, preview := range []bool{false, true} {
		name := "apply"
		if preview {
			name = "preview"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			sig, d := newFakeSigstore(t), newFakeDist(t)
			d.publish(t, sig, release{target: "v0.7.0", manifestSemver: "v0.7.0", archive: tarGz(t, []byte("NEW BINARY"))})
			exe := useDist(t, d, sig.root, "v0.6.0")
			dist := newUpgradeClient()
			newUpgradeClient = func() *selfupdate.Client {
				return &selfupdate.Client{BaseURL: dist.BaseURL, HTTP: upgradeDoerFunc(func(req *http.Request) (*transport.Response, error) {
					if strings.HasPrefix(req.URL.String(), d.srv.URL+"/") {
						return dist.HTTP.Do(req)
					}
					return &transport.Response{StatusCode: http.StatusOK, Body: []byte("invalid signed TUF metadata")}, nil
				})}
			}
			args := []string{"-y"}
			if preview {
				args = append(args, "--dry-run")
			}
			_, err := runUpgrade(t, args...)
			if exitCode(err) != exitUpstream {
				t.Fatalf("exit=%d error=%v", exitCode(err), err)
			}
			msg := displayError(err).Error()
			if !strings.Contains(msg, "metadata validation failed") || !strings.Contains(msg, "reinstall") || strings.Contains(msg, "try again") {
				t.Fatal(msg)
			}
			if readFile(t, exe) != "OLD BINARY" || d.requested("c1i.tar.gz") {
				t.Fatal("validation failure touched archive/binary")
			}
		})
	}
}
