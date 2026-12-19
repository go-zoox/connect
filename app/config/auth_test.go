package config

import (
	"strings"
	"testing"
)

func TestDoreamonBaseURLDefault(t *testing.T) {
	c := &Config{}
	c.ApplyDefault()

	if got := c.DoreamonBaseURL(); got != DefaultDoreamonBaseURL {
		t.Fatalf("expected default doreamon base url %q, got %q", DefaultDoreamonBaseURL, got)
	}
}

func TestDoreamonBaseURLFromEnv(t *testing.T) {
	t.Setenv("DOREAMON_BASE_URL", " https://login.yss.example.com/ ")

	c := &Config{
		OAuth2: []AuthOAuth2{
			{Name: "feishu", BaseURL: "https://feishu.example.com/"},
			{Name: "doreamon", BaseURL: "https://yaml.example.com/"},
		},
	}
	c.ApplyDefault()

	if got := c.OAuth2[0].BaseURL; got != "https://feishu.example.com" {
		t.Fatalf("expected non-doreamon base_url to be trimmed only, got %q", got)
	}

	// env wins over yaml for the doreamon provider
	if got := c.OAuth2[1].BaseURL; got != "https://login.yss.example.com" {
		t.Fatalf("expected env DOREAMON_BASE_URL to override yaml, got %q", got)
	}

	if got := c.DoreamonBaseURL(); got != "https://login.yss.example.com" {
		t.Fatalf("expected DoreamonBaseURL to read the env value, got %q", got)
	}
}

func TestDoreamonBaseURLFromYAML(t *testing.T) {
	t.Setenv("DOREAMON_BASE_URL", "")

	c := &Config{
		OAuth2: []AuthOAuth2{
			{Name: "doreamon", BaseURL: "https://login.yss.example.com/"},
		},
	}
	c.ApplyDefault()

	if got := c.OAuth2[0].BaseURL; got != "https://login.yss.example.com" {
		t.Fatalf("expected yaml base_url to be trimmed, got %q", got)
	}

	if got := c.DoreamonBaseURL(); got != "https://login.yss.example.com" {
		t.Fatalf("expected DoreamonBaseURL to read the yaml value, got %q", got)
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	valid := map[string]string{
		"https://login.zcorky.com":           "https://login.zcorky.com",
		"https://login.zcorky.com/":          "https://login.zcorky.com",
		"https://login.yss.example.com/sso/": "https://login.yss.example.com/sso",
		"http://127.0.0.1:8080":              "http://127.0.0.1:8080",
		"  https://login.zcorky.com/  ":      "https://login.zcorky.com",
	}
	for raw, want := range valid {
		got, err := NormalizeBaseURL(raw)
		if err != nil {
			t.Fatalf("NormalizeBaseURL(%q) unexpected error: %v", raw, err)
		}
		if got != want {
			t.Fatalf("NormalizeBaseURL(%q) = %q, want %q", raw, got, want)
		}
	}

	invalid := map[string]string{
		"":                                       "base url is empty",
		"login.yss.example.com":                  "scheme must be http or https",
		"ftp://login.yss.example.com":            "scheme must be http or https",
		"https://":                               "host is required",
		"https://login.yss.example.com?tenant=1": "query or fragment",
		"https://login.yss.example.com#top":      "query or fragment",
		"https://user:pass@login.yss.example.com": "user info",
	}
	for raw, wantErr := range invalid {
		_, err := NormalizeBaseURL(raw)
		if err == nil {
			t.Fatalf("NormalizeBaseURL(%q) expected error, got nil", raw)
		}
		if !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("NormalizeBaseURL(%q) error = %q, want contains %q", raw, err.Error(), wantErr)
		}
	}
}

func TestValidateAuthOAuth2(t *testing.T) {
	cases := []struct {
		name    string
		oauth2  []AuthOAuth2
		wantErr string
	}{
		{
			name: "no oauth2 providers",
		},
		{
			name:   "doreamon without base url keeps legacy default",
			oauth2: []AuthOAuth2{{Name: "doreamon"}},
		},
		{
			name:   "doreamon https base url",
			oauth2: []AuthOAuth2{{Name: "doreamon", BaseURL: "https://login.yss.example.com"}},
		},
		{
			name:   "doreamon http base url",
			oauth2: []AuthOAuth2{{Name: "doreamon", BaseURL: "http://login.yss.example.com"}},
		},
		{
			name:   "doreamon trailing slash base url",
			oauth2: []AuthOAuth2{{Name: "doreamon", BaseURL: "https://login.yss.example.com/"}},
		},
		{
			name:    "doreamon base url without scheme",
			oauth2:  []AuthOAuth2{{Name: "doreamon", BaseURL: "login.yss.example.com"}},
			wantErr: "invalid base_url(login.yss.example.com): base url scheme must be http or https",
		},
		{
			name:    "doreamon base url with query",
			oauth2:  []AuthOAuth2{{Name: "doreamon", BaseURL: "https://login.yss.example.com?tenant=1"}},
			wantErr: "query or fragment",
		},
		{
			name:    "base url on non-doreamon provider",
			oauth2:  []AuthOAuth2{{Name: "feishu", BaseURL: "https://feishu.example.com"}},
			wantErr: "base_url is only supported for provider doreamon",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{OAuth2: tc.oauth2}
			err := c.ValidateAuthOAuth2()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("expected no error, got: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %q, want contains %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestAuthPassthroughPathsFromEnv(t *testing.T) {
	t.Setenv("AUTH_PASSTHROUGH_PATHS", "^/api/mcp$,^/custom/auth$")

	c := &Config{}
	c.ApplyDefault()

	if len(c.Auth.PassthroughPaths) != 2 {
		t.Fatalf("passthrough paths = %v, want 2 entries", c.Auth.PassthroughPaths)
	}
	if c.Auth.PassthroughPaths[0] != "^/api/mcp$" || c.Auth.PassthroughPaths[1] != "^/custom/auth$" {
		t.Fatalf("passthrough paths = %v", c.Auth.PassthroughPaths)
	}
}
