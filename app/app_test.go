package app_test

import (
	"strings"
	"testing"

	"github.com/go-zoox/connect/app"
	"github.com/go-zoox/connect/app/config"
)

// Ensures Connect.Setup runs the same validation path as production (after ApplyDefault),
// not only direct unit tests on Config.ValidateAdmin.
func TestSetup_RejectsAdminEnabledWithoutCredentials(t *testing.T) {
	c := app.New()
	cfg := &config.Config{
		Admin: config.Admin{Enabled: true},
	}
	err := c.Setup(cfg)
	if err == nil {
		t.Fatal("expected startup to fail when admin is enabled without credentials")
	}
	if !strings.Contains(err.Error(), "config validation failed") {
		t.Fatalf("expected wrapped validation error, got: %v", err)
	}
}

// Ensures an invalid doreamon login site base url fails fast at startup instead of
// producing a broken redirect at login time.
func TestSetup_RejectsInvalidDoreamonBaseURL(t *testing.T) {
	c := app.New()
	cfg := &config.Config{
		Auth: config.Auth{Mode: "password"},
		OAuth2: []config.AuthOAuth2{
			{
				Name:         "doreamon",
				ClientID:     "client-id",
				ClientSecret: "client-secret",
				RedirectURI:  "http://localhost:8080/login/doreamon/callback",
				BaseURL:      "login.yss.example.com",
			},
		},
	}
	err := c.Setup(cfg)
	if err == nil {
		t.Fatal("expected startup to fail with an invalid doreamon base url")
	}
	if !strings.Contains(err.Error(), "invalid base_url") {
		t.Fatalf("expected base_url validation error, got: %v", err)
	}
}

// A valid custom doreamon login site base url must be accepted by the production setup path.
func TestSetup_AcceptsCustomDoreamonBaseURL(t *testing.T) {
	c := app.New()
	cfg := &config.Config{
		Auth: config.Auth{Mode: "password"},
		OAuth2: []config.AuthOAuth2{
			{
				Name:         "doreamon",
				ClientID:     "client-id",
				ClientSecret: "client-secret",
				RedirectURI:  "http://localhost:8080/login/doreamon/callback",
				BaseURL:      "https://login.yss.example.com/",
			},
		},
	}
	if err := c.Setup(cfg); err != nil {
		t.Fatalf("expected setup to succeed, got: %v", err)
	}
	if got := cfg.DoreamonBaseURL(); got != "https://login.yss.example.com" {
		t.Fatalf("DoreamonBaseURL = %q", got)
	}
}
