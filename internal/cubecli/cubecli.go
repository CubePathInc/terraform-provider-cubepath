// Package cubecli resolves CubePath API credentials the way the CubePath CLI
// (cubecli) does, so the provider can use the profiles in ~/.cubecli/config.json
// the same way the AWS provider uses ~/.aws profiles.
//
// Order: the provider's api_token, then its profile, then CUBE_API_TOKEN, then
// CUBE_PROFILE, then the active profile of the config file.
//
// API token profiles are read from the file. Browser login (OAuth) profiles are
// served by `cubecli auth token`: cubecli owns the refresh, the config lock and
// the refresh token rotation, so the provider never writes to its config.
package cubecli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultMinValidity is how long a browser session token must stay valid
	// when it is handed to the provider; cubecli refreshes it otherwise.
	DefaultMinValidity = 10 * time.Minute
	defaultCubecliPath = "cubecli"
	execTimeout        = 60 * time.Second
)

// Options are the inputs of Resolve. Env* hold the environment variables, so
// callers (and tests) decide where they come from.
type Options struct {
	APIToken    string // provider api_token
	Profile     string // provider profile
	EnvToken    string // CUBE_API_TOKEN
	EnvProfile  string // CUBE_PROFILE
	ConfigFile  string // default ~/.cubecli/config.json
	CubecliPath string // default "cubecli" from PATH
	MinValidity time.Duration
}

// Credentials authenticate API requests.
type Credentials struct {
	Source string // where the credentials came from, for diagnostics
	APIURL string // API URL of the profile, "" when not set

	static string
	exec   *execTokenSource
}

// Token returns a valid API token.
func (c *Credentials) Token(ctx context.Context) (string, error) {
	if c.exec != nil {
		return c.exec.Token(ctx)
	}
	return c.static, nil
}

type configFile struct {
	CurrentProfile string              `json:"current_profile"`
	Profiles       map[string]*profile `json:"profiles"`
}

type profile struct {
	APIToken string          `json:"api_token"`
	APIURL   string          `json:"api_url"`
	OAuth    json.RawMessage `json:"oauth"`
}

// Resolve picks the credentials to use.
func Resolve(opts Options) (*Credentials, error) {
	opts = withDefaults(opts)

	switch {
	case opts.APIToken != "":
		return &Credentials{Source: "api_token", static: opts.APIToken}, nil
	case opts.Profile != "":
		return fromProfile(opts, opts.Profile)
	case opts.EnvToken != "":
		return &Credentials{Source: "CUBE_API_TOKEN", static: opts.EnvToken}, nil
	case opts.EnvProfile != "":
		return fromProfile(opts, opts.EnvProfile)
	}

	cfg, err := loadConfig(opts.ConfigFile)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no CubePath credentials: set api_token or profile in the provider, " +
			"set CUBE_API_TOKEN or CUBE_PROFILE, or log in with 'cubecli login'")
	}
	if err != nil {
		return nil, err
	}
	if cfg.CurrentProfile == "" {
		return nil, fmt.Errorf("%s has no active profile: set profile in the provider or CUBE_PROFILE", opts.ConfigFile)
	}
	return profileCredentials(opts, cfg, cfg.CurrentProfile)
}

func withDefaults(opts Options) Options {
	if opts.ConfigFile == "" {
		if home, err := os.UserHomeDir(); err == nil {
			opts.ConfigFile = filepath.Join(home, ".cubecli", "config.json")
		}
	}
	if opts.CubecliPath == "" {
		opts.CubecliPath = defaultCubecliPath
	}
	if opts.MinValidity <= 0 {
		opts.MinValidity = DefaultMinValidity
	}
	return opts
}

func fromProfile(opts Options, name string) (*Credentials, error) {
	cfg, err := loadConfig(opts.ConfigFile)
	if err != nil {
		return nil, fmt.Errorf("cannot use profile %q: %w", name, err)
	}
	return profileCredentials(opts, cfg, name)
}

func profileCredentials(opts Options, cfg *configFile, name string) (*Credentials, error) {
	p, ok := cfg.Profiles[name]
	if !ok || p == nil {
		return nil, fmt.Errorf("profile %q not found in %s: run 'cubecli login %s'", name, opts.ConfigFile, name)
	}
	source := fmt.Sprintf("profile %q", name)

	switch {
	case len(p.OAuth) > 0 && string(p.OAuth) != "null":
		bin, err := exec.LookPath(opts.CubecliPath)
		if err != nil {
			return nil, fmt.Errorf("profile %q uses a browser login, which needs cubecli to refresh it: %w", name, err)
		}
		return &Credentials{Source: source, APIURL: p.APIURL, exec: &execTokenSource{
			bin: bin, profile: name, minValidity: opts.MinValidity,
		}}, nil
	case p.APIToken != "":
		return &Credentials{Source: source, APIURL: p.APIURL, static: p.APIToken}, nil
	default:
		return nil, fmt.Errorf("profile %q has no credentials: run 'cubecli login %s'", name, name)
	}
}

func loadConfig(path string) (*configFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cfg configFile
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("cannot parse %s: %w", path, err)
	}
	return &cfg, nil
}

// execTokenSource asks `cubecli auth token` for a browser session token and
// caches it while it stays valid for at least minValidity.
type execTokenSource struct {
	bin         string
	profile     string
	minValidity time.Duration

	mu      sync.Mutex
	token   string
	expires time.Time
}

func (s *execTokenSource) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" && time.Until(s.expires) >= s.minValidity {
		return s.token, nil
	}

	ctx, cancel := context.WithTimeout(ctx, execTimeout)
	defer cancel()
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, s.bin, "auth", "token", s.profile, "--json", "--min-validity", s.minValidity.String())
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("cubecli auth token %s failed: %s", s.profile, msg)
	}

	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil || out.Token == "" {
		return "", fmt.Errorf("unexpected output from cubecli auth token (is cubecli up to date?)")
	}
	s.token, s.expires = out.Token, out.ExpiresAt
	return s.token, nil
}
