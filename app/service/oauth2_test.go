package service_test

import (
	"strings"
	"testing"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/connect/app/service"
	"github.com/go-zoox/oauth2"
	"github.com/go-zoox/oauth2/doreamon"
)

const legacyDoreamonBaseURL = "https://login.zcorky.com"

func doreamonAuthConfig(baseURL string) *config.AuthOAuth2 {
	return &config.AuthOAuth2{
		Name:         "doreamon",
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "https://connect.example.com/login/doreamon/callback",
		BaseURL:      baseURL,
	}
}

// mustBuildOAuth2Config asserts BuildOAuth2Config succeeds and returns the effective config.
func mustBuildOAuth2Config(t *testing.T, cfg *config.AuthOAuth2) *oauth2.Config {
	t.Helper()

	clientCfg, err := service.BuildOAuth2Config(cfg)
	if err != nil {
		t.Fatalf("unexpected BuildOAuth2Config error: %v", err)
	}

	return clientCfg
}

// Default behavior must stay identical to the legacy hardcoded doreamon provider.
func TestBuildOAuth2Config_DoreamonDefaultKeepsLegacyEndpoints(t *testing.T) {
	cfg := mustBuildOAuth2Config(t, doreamonAuthConfig(""))

	if cfg.AuthURL != legacyDoreamonBaseURL+"/v2/authorize" {
		t.Fatalf("AuthURL = %q", cfg.AuthURL)
	}
	if cfg.TokenURL != legacyDoreamonBaseURL+"/token" {
		t.Fatalf("TokenURL = %q", cfg.TokenURL)
	}
	if cfg.UserInfoURL != legacyDoreamonBaseURL+"/user" {
		t.Fatalf("UserInfoURL = %q", cfg.UserInfoURL)
	}
	if cfg.LogoutURL != legacyDoreamonBaseURL+"/v2/logout" {
		t.Fatalf("LogoutURL = %q", cfg.LogoutURL)
	}
	if cfg.RegisterURL != legacyDoreamonBaseURL+"/register" {
		t.Fatalf("RegisterURL = %q", cfg.RegisterURL)
	}
	if cfg.Scope != "openid email profile" {
		t.Fatalf("Scope = %q", cfg.Scope)
	}
	if cfg.IDAttributeName != "email" {
		t.Fatalf("IDAttributeName = %q", cfg.IDAttributeName)
	}
}

func TestBuildOAuth2Config_DoreamonInvalidBaseURL(t *testing.T) {
	cfg, err := service.BuildOAuth2Config(doreamonAuthConfig("login.yss.example.com"))
	if err == nil {
		t.Fatalf("expected an error for an invalid base url, got config: %+v", cfg)
	}

	if !strings.Contains(err.Error(), "scheme must be http or https") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestBuildOAuth2Config_DoreamonCustomBaseURL(t *testing.T) {
	cfg := mustBuildOAuth2Config(t, doreamonAuthConfig("https://login.yss.example.com/"))

	want := map[string]string{
		"AuthURL":     "https://login.yss.example.com/v2/authorize",
		"TokenURL":    "https://login.yss.example.com/token",
		"UserInfoURL": "https://login.yss.example.com/user",
		"LogoutURL":   "https://login.yss.example.com/v2/logout",
		"RegisterURL": "https://login.yss.example.com/register",
	}
	got := map[string]string{
		"AuthURL":     cfg.AuthURL,
		"TokenURL":    cfg.TokenURL,
		"UserInfoURL": cfg.UserInfoURL,
		"LogoutURL":   cfg.LogoutURL,
		"RegisterURL": cfg.RegisterURL,
	}
	for key, wantURL := range want {
		if got[key] != wantURL {
			t.Fatalf("%s = %q, want %q", key, got[key], wantURL)
		}
	}
}

func TestCreateOAuth2Client_DoreamonURLs(t *testing.T) {
	client, err := service.CreateOAuth2Client(mustBuildOAuth2Config(t, doreamonAuthConfig("https://login.yss.example.com")))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var authorizeURL string
	client.Authorize("state-1", func(loginURL string) { authorizeURL = loginURL })
	for _, part := range []string{
		"https://login.yss.example.com/v2/authorize?",
		"client_id=client-id",
		"redirect_uri=https%3A%2F%2Fconnect.example.com%2Flogin%2Fdoreamon%2Fcallback",
		"response_type=code",
		"scope=openid+email+profile",
		"state=state-1",
	} {
		if !strings.Contains(authorizeURL, part) {
			t.Fatalf("authorize url %q missing %q", authorizeURL, part)
		}
	}

	var logoutURL string
	client.Logout("state-1", func(url string) { logoutURL = url })
	if !strings.HasPrefix(logoutURL, "https://login.yss.example.com/v2/logout?") {
		t.Fatalf("logout url = %q", logoutURL)
	}

	var registerURL string
	client.Register(func(url string) { registerURL = url })
	if !strings.HasPrefix(registerURL, "https://login.yss.example.com/register?") {
		t.Fatalf("register url = %q", registerURL)
	}
}

// The default (base url unset) client must produce exactly the same login/logout/register
// urls as the legacy oauth2/doreamon provider it replaces.
func TestCreateOAuth2Client_DoreamonDefaultMatchesLegacyProvider(t *testing.T) {
	legacy, err := doreamon.New(&doreamon.DoreamonConfig{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "https://connect.example.com/login/doreamon/callback",
		Version:      "v2",
	})
	if err != nil {
		t.Fatalf("legacy provider error: %v", err)
	}

	client, err := service.CreateOAuth2Client(mustBuildOAuth2Config(t, doreamonAuthConfig("")))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var legacyAuthorize, authorize string
	legacy.Authorize("state-1", func(url string) { legacyAuthorize = url })
	client.Authorize("state-1", func(url string) { authorize = url })
	if authorize != legacyAuthorize {
		t.Fatalf("authorize url mismatch:\n legacy = %q\n new    = %q", legacyAuthorize, authorize)
	}

	var legacyLogout, logout string
	legacy.Logout("state-1", func(url string) { legacyLogout = url })
	client.Logout("state-1", func(url string) { logout = url })
	if logout != legacyLogout {
		t.Fatalf("logout url mismatch:\n legacy = %q\n new    = %q", legacyLogout, logout)
	}

	var legacyRegister, register string
	legacy.Register(func(url string) { legacyRegister = url })
	client.Register(func(url string) { register = url })
	if register != legacyRegister {
		t.Fatalf("register url mismatch:\n legacy = %q\n new    = %q", legacyRegister, register)
	}
}

// Providers without explicit urls keep using the oauth2/create factory.
func TestCreateOAuth2Client_FallsBackToProviderFactory(t *testing.T) {
	client, err := service.CreateOAuth2Client(&oauth2.Config{
		Name:         "github",
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "https://connect.example.com/login/github/callback",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var authorizeURL string
	client.Authorize("state-1", func(url string) { authorizeURL = url })
	if !strings.HasPrefix(authorizeURL, "https://github.com/login/oauth/authorize?") {
		t.Fatalf("authorize url = %q", authorizeURL)
	}
}

func TestGetOAuth2Client_ByProvider(t *testing.T) {
	oauth2.Register("doreamon-custom-test", mustBuildOAuth2Config(t, doreamonAuthConfig("https://login.yss.example.com")))

	client, err := service.GetOAuth2Client("doreamon-custom-test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var authorizeURL string
	client.Authorize("state-1", func(url string) { authorizeURL = url })
	if !strings.HasPrefix(authorizeURL, "https://login.yss.example.com/v2/authorize?") {
		t.Fatalf("authorize url = %q", authorizeURL)
	}
}

// A later Connect.Setup in the same process (tests, embedded usage, config reload) must be
// able to replace a provider with a new base url: the upstream oauth2 registry is process
// global and refuses duplicates, connect's own registry is the source of truth.
func TestRegisterOAuth2Config_LastSetupWins(t *testing.T) {
	provider := "doreamon-registry-test"

	first := mustBuildOAuth2Config(t, doreamonAuthConfig("https://login-first.example.com"))
	first.Name = provider
	service.RegisterOAuth2Config(first)

	got, err := service.GetOAuth2Config(provider)
	if err != nil {
		t.Fatalf("GetOAuth2Config after first registration: %v", err)
	}
	if want := "https://login-first.example.com/v2/authorize"; got.AuthURL != want {
		t.Fatalf("auth url after first registration: want %q, got %q", want, got.AuthURL)
	}

	second := mustBuildOAuth2Config(t, doreamonAuthConfig("https://login-second.example.com"))
	second.Name = provider
	service.RegisterOAuth2Config(second)

	client, err := service.GetOAuth2Client(provider)
	if err != nil {
		t.Fatalf("GetOAuth2Client after second registration: %v", err)
	}

	var authorizeURL string
	client.Authorize("state-1", func(url string) { authorizeURL = url })
	if !strings.HasPrefix(authorizeURL, "https://login-second.example.com/v2/authorize?") {
		t.Fatalf("authorize url after second registration: %q", authorizeURL)
	}
}
