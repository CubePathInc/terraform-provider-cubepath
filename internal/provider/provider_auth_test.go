package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

func authEnv(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func authConfigFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	body := `{"current_profile":"work","profiles":{
		"work":{"api_token":"work-token"},
		"staging":{"api_token":"staging-token","api_url":"https://api.staging.example"}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestProviderAuthUsesCubecliProfile(t *testing.T) {
	model := cubePathProviderModel{
		Profile:           types.StringValue("staging"),
		CubecliConfigFile: types.StringValue(authConfigFile(t)),
	}
	creds, baseURL, err := resolveAuth(model, authEnv(map[string]string{"CUBE_API_TOKEN": "env-token"}))
	if err != nil {
		t.Fatal(err)
	}
	tok, _ := creds.Token(context.Background())
	if tok != "staging-token" {
		t.Fatalf("token %q", tok)
	}
	if baseURL != "https://api.staging.example" {
		t.Fatalf("base URL %q", baseURL)
	}
}

func TestProviderAuthBaseURLPrecedence(t *testing.T) {
	cfg := authConfigFile(t)
	model := cubePathProviderModel{Profile: types.StringValue("staging"), CubecliConfigFile: types.StringValue(cfg)}

	_, baseURL, err := resolveAuth(model, authEnv(map[string]string{"CUBE_API_URL": "https://env.example"}))
	if err != nil || baseURL != "https://env.example" {
		t.Fatalf("CUBE_API_URL must beat the profile: %q %v", baseURL, err)
	}

	model.BaseURL = types.StringValue("https://config.example")
	_, baseURL, err = resolveAuth(model, authEnv(map[string]string{"CUBE_API_URL": "https://env.example"}))
	if err != nil || baseURL != "https://config.example" {
		t.Fatalf("base_url must beat everything: %q %v", baseURL, err)
	}

	_, baseURL, err = resolveAuth(cubePathProviderModel{APIToken: types.StringValue("t")}, authEnv(nil))
	if err != nil || baseURL != "https://api.cubepath.com" {
		t.Fatalf("default: %q %v", baseURL, err)
	}
}

func TestProviderAuthEnvironment(t *testing.T) {
	cfg := authConfigFile(t)
	model := cubePathProviderModel{CubecliConfigFile: types.StringValue(cfg)}

	creds, _, err := resolveAuth(model, authEnv(map[string]string{"CUBE_PROFILE": "staging"}))
	if err != nil {
		t.Fatal(err)
	}
	if tok, _ := creds.Token(context.Background()); tok != "staging-token" {
		t.Fatalf("CUBE_PROFILE: token %q", tok)
	}

	creds, _, err = resolveAuth(model, authEnv(nil))
	if err != nil {
		t.Fatal(err)
	}
	if tok, _ := creds.Token(context.Background()); tok != "work-token" {
		t.Fatalf("active profile: token %q", tok)
	}
}

func TestProviderAuthMissing(t *testing.T) {
	model := cubePathProviderModel{CubecliConfigFile: types.StringValue(filepath.Join(t.TempDir(), "none.json"))}
	if _, _, err := resolveAuth(model, authEnv(nil)); err == nil {
		t.Fatal("expected an error without credentials")
	}
}
