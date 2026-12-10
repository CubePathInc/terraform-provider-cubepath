package cubecli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const sampleConfig = `{
  "current_profile": "work",
  "profiles": {
    "work":     {"api_token": "work-token"},
    "staging":  {"api_token": "staging-token", "api_url": "https://api.staging.example"},
    "personal": {"oauth": {"resource": "https://api.cubepath.com", "access_token": "at", "access_expires_at": "2030-01-01T00:00:00Z"}},
    "empty":    {}
  }
}`

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func resolve(t *testing.T, opts Options) (*Credentials, error) {
	t.Helper()
	return Resolve(opts)
}

func TestExplicitTokenWinsOverEverything(t *testing.T) {
	c, err := resolve(t, Options{
		APIToken: "explicit", Profile: "work", EnvToken: "env", ConfigFile: writeConfig(t, sampleConfig),
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != "api_token" || mustToken(t, c) != "explicit" {
		t.Fatalf("got %+v", c)
	}
}

func TestExplicitProfileWinsOverEnvToken(t *testing.T) {
	c, err := resolve(t, Options{Profile: "staging", EnvToken: "env", ConfigFile: writeConfig(t, sampleConfig)})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != `profile "staging"` || mustToken(t, c) != "staging-token" {
		t.Fatalf("got %+v", c)
	}
	if c.APIURL != "https://api.staging.example" {
		t.Fatalf("api_url of the profile not used: %q", c.APIURL)
	}
}

func TestEnvTokenWinsOverEnvProfileAndCurrentProfile(t *testing.T) {
	c, err := resolve(t, Options{EnvToken: "env", EnvProfile: "staging", ConfigFile: writeConfig(t, sampleConfig)})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != "CUBE_API_TOKEN" || mustToken(t, c) != "env" {
		t.Fatalf("got %+v", c)
	}
}

func TestEnvProfileThenCurrentProfile(t *testing.T) {
	cfg := writeConfig(t, sampleConfig)

	c, err := resolve(t, Options{EnvProfile: "staging", ConfigFile: cfg})
	if err != nil || mustToken(t, c) != "staging-token" {
		t.Fatalf("CUBE_PROFILE: got %+v %v", c, err)
	}

	c, err = resolve(t, Options{ConfigFile: cfg})
	if err != nil || mustToken(t, c) != "work-token" {
		t.Fatalf("current profile: got %+v %v", c, err)
	}
}

func TestNoCredentialsAnywhere(t *testing.T) {
	_, err := resolve(t, Options{ConfigFile: filepath.Join(t.TempDir(), "missing.json")})
	if err == nil || !strings.Contains(err.Error(), "CUBE_API_TOKEN") {
		t.Fatalf("expected a hint about how to authenticate, got %v", err)
	}
}

func TestProfileErrors(t *testing.T) {
	cfg := writeConfig(t, sampleConfig)
	for name, opts := range map[string]Options{
		"unknown profile":  {Profile: "nope", ConfigFile: cfg},
		"logged out":       {Profile: "empty", ConfigFile: cfg},
		"missing file":     {Profile: "work", ConfigFile: filepath.Join(t.TempDir(), "missing.json")},
		"corrupted file":   {Profile: "work", ConfigFile: writeConfig(t, "{not json")},
		"oauth no cubecli": {Profile: "personal", ConfigFile: cfg, CubecliPath: filepath.Join(t.TempDir(), "no-such-cubecli")},
	} {
		if _, err := resolve(t, opts); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestOAuthProfileUsesCubecli(t *testing.T) {
	bin, calls := fakeCubecli(t, "at-from-cubecli", time.Now().Add(time.Hour))
	c, err := resolve(t, Options{Profile: "personal", ConfigFile: writeConfig(t, sampleConfig), CubecliPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	if c.Source != `profile "personal"` {
		t.Fatalf("source %q", c.Source)
	}
	for i := 0; i < 3; i++ {
		if got := mustToken(t, c); got != "at-from-cubecli" {
			t.Fatalf("got %q", got)
		}
	}
	if n := calls(); n != 1 {
		t.Fatalf("a valid token must be cached: cubecli ran %d times", n)
	}
	if args := lastArgs(t, bin); args != "auth token personal --json --min-validity 10m0s" {
		t.Fatalf("cubecli called with %q", args)
	}
}

func TestOAuthTokenIsFetchedAgainNearExpiry(t *testing.T) {
	bin, calls := fakeCubecli(t, "at-short", time.Now().Add(2*time.Minute))
	c, err := resolve(t, Options{Profile: "personal", ConfigFile: writeConfig(t, sampleConfig), CubecliPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	mustToken(t, c)
	mustToken(t, c)
	if n := calls(); n != 2 {
		t.Fatalf("a token expiring within the margin must be fetched again: cubecli ran %d times", n)
	}
}

func TestOAuthCubecliFailureIsReported(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "cubecli")
	script := "#!/bin/sh\necho 'Error: the session of profile \"personal\" expired' >&2\nexit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	c, err := resolve(t, Options{Profile: "personal", ConfigFile: writeConfig(t, sampleConfig), CubecliPath: bin})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Token(context.Background())
	if err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("expected cubecli's error, got %v", err)
	}
}

func mustToken(t *testing.T, c *Credentials) string {
	t.Helper()
	tok, err := c.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// fakeCubecli writes a script that answers `auth token --json` and counts its
// runs. It returns the script path and a counter.
func fakeCubecli(t *testing.T, token string, expires time.Time) (string, func() int) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "cubecli")
	script := `#!/bin/sh
echo "$*" > "` + dir + `/args"
echo x >> "` + dir + `/calls"
printf '{"profile":"personal","auth":"oauth","token":"` + token + `","expires_at":"` + expires.UTC().Format(time.RFC3339) + `"}\n'
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, func() int {
		b, _ := os.ReadFile(filepath.Join(dir, "calls"))
		return strings.Count(string(b), "x")
	}
}

func lastArgs(t *testing.T, bin string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(bin), "args"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}
