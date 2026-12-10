package provider

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func validateSSHKey(t *testing.T, key string) []string {
	t.Helper()
	req := validator.StringRequest{Path: path.Root("public_key"), ConfigValue: types.StringValue(key)}
	resp := &validator.StringResponse{}
	SSHKeyValidator().ValidateString(context.Background(), req, resp)
	var errs []string
	for _, d := range resp.Diagnostics.Errors() {
		errs = append(errs, d.Detail())
	}
	return errs
}

func readKey(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// The CubePath API accepts the post-quantum keys of OpenSSH 10 (ML-DSA-44
// composed with Ed25519); the provider must not reject them before the API
// sees them.
func TestSSHKeyValidatorAcceptsPostQuantumKeys(t *testing.T) {
	for _, name := range []string{"mldsa44_ed25519.pub", "ecdsa_p384.pub"} {
		if errs := validateSSHKey(t, readKey(t, name)); len(errs) > 0 {
			t.Errorf("%s rejected: %v", name, errs)
		}
	}
}

func TestSSHKeyValidatorRejectsGarbage(t *testing.T) {
	pq := readKey(t, "mldsa44_ed25519.pub")
	for name, key := range map[string]string{
		"not a key":        "hello world",
		"truncated pq key": pq[:200],
	} {
		if errs := validateSSHKey(t, key); len(errs) == 0 {
			t.Errorf("%s accepted", name)
		}
	}
}
