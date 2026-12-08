package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/ConductorOne/c1i/internal/config"
	"github.com/ConductorOne/c1i/internal/keychain"
)

func TestIsRevokedAtRejectsNonString(t *testing.T) {
	for _, raw := range []string{`0`, `1700000000`, `{}`, `{"seconds":1700000000}`, `true`, `[]`} {
		if isRevokedAt([]byte(raw)) {
			t.Errorf("isRevokedAt(%s) = true, want false for a non-string", raw)
		}
	}
}

func TestStatusEscapesServerSourcedExpiry(t *testing.T) {
	p0Clear(t)
	p0Store(t, "cid", "secret", &keychain.Meta{ClientID: "cid", ID: "pc-1", Kind: keychain.MetaKindPersonalClient, ExpiresTime: "2027-01-01\x1b[2J"})
	var out bytes.Buffer
	if err := writeCredentialMeta(&out, config.KeychainService(p0TestBase), "cid"); err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(out.String(), 0x1b) || !strings.Contains(out.String(), "2027-01-01") {
		t.Errorf("status = %q, want the expiry without control characters", out.String())
	}
}
