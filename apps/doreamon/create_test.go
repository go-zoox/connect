package doreamon

import (
	"testing"
)

func TestCreate_DoreamonBaseURL(t *testing.T) {
	cfg, err := Create(&Config{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "http://127.0.0.1:8080/login/doreamon/callback",
		BaseURL:      "https://login.yss.example.com",
		Upstream:     "https://httpbin.zcorky.com",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(cfg.OAuth2) != 1 {
		t.Fatalf("expected 1 oauth2 provider, got %d", len(cfg.OAuth2))
	}
	if got := cfg.OAuth2[0].BaseURL; got != "https://login.yss.example.com" {
		t.Fatalf("oauth2 base_url = %q", got)
	}
	if got := cfg.DoreamonBaseURL(); got != "https://login.yss.example.com" {
		t.Fatalf("DoreamonBaseURL = %q", got)
	}

	// the doreamon backend services keep the legacy defaults, only the login site moves
	if got := cfg.Services.User.Service; got != "https://api.zcorky.com/user" {
		t.Fatalf("services.user.service = %q", got)
	}
}

func TestCreate_DoreamonBaseURLDefault(t *testing.T) {
	cfg, err := Create(&Config{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "http://127.0.0.1:8080/login/doreamon/callback",
		Upstream:     "https://httpbin.zcorky.com",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := cfg.OAuth2[0].BaseURL; got != "" {
		t.Fatalf("oauth2 base_url = %q, want empty", got)
	}
	if got := cfg.DoreamonBaseURL(); got != "https://login.zcorky.com" {
		t.Fatalf("DoreamonBaseURL = %q", got)
	}
}
