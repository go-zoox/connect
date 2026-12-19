package config

import (
	"fmt"
	"net/url"
	"strings"
)

// DefaultDoreamonBaseURL is the default base url of the doreamon (哆啦A梦) login site.
const DefaultDoreamonBaseURL = "https://login.zcorky.com"

// Auth ...
type Auth struct {
	// Mode is the auth connect mode
	//	1. oauth2
	//	2. password
	//	3. none
	//  4. openid
	Mode     string `config:"mode"`
	Provider string `config:"provider"`

	//
	IgnorePaths []string `config:"ignore_paths"`
	// IsIgnorePathsDisabled disables ignore paths, which means all need auth
	//	this is for maybe user use path like /public/index.html as route
	//
	IsIgnorePathsDisabled bool `config:"is_ignore_paths_disabled"`

	// PassthroughPaths are regex patterns for paths that must bypass Connect
	// authentication completely while preserving the original request headers.
	// The matching request is forwarded without login, session lookup, Connect
	// token extraction or X-Connect-Token injection. The upstream is responsible
	// for authenticating the request, for example an MCP endpoint with its own
	// Authorization bearer token.
	//
	// Unlike IgnorePaths, a matching path is not authenticated even when the
	// request carries a Connect token. This is independent of IsIgnorePathsDisabled.
	PassthroughPaths []string `config:"passthrough_paths"`

	// IsIgnoreWhenHeaderAuthorizationFound ignores auth when header authorization found
	IsIgnoreWhenHeaderAuthorizationFound bool `config:"is_ignore_when_header_authorization_found"`

	//
	AllowUsernames []string `config:"allow_usernames"`
}

// AuthPassword ...
type AuthPassword struct {
	// Mode is the auth password mode
	//	1. local
	//	2. service
	Mode string `config:"mode"`

	// Local is the local password
	Local []AuthPasswordLocal `config:"local"`

	// Service is the service password
	Service string `config:"service"`
}

// AuthPasswordLocal ...
type AuthPasswordLocal struct {
	Username string `config:"username"`
	Password string `config:"password"`
}

// AuthOAuth2 ...
type AuthOAuth2 struct {
	Name         string `config:"name"`
	ClientID     string `config:"client_id"`
	ClientSecret string `config:"client_secret"`
	RedirectURI  string `config:"redirect_uri"`
	Scope        string `config:"scope"`
	// BaseURL is the base url of the oauth2 provider.
	//
	// It is only supported for provider doreamon (哆啦A梦), where it is the base url of the
	// login site, e.g. https://login.zcorky.com or https://login.yss.example.com.
	// It changes the login site endpoints only, the doreamon backend services are not affected.
	//
	// Default: https://login.zcorky.com, env: DOREAMON_BASE_URL
	BaseURL string `config:"base_url"`
}

// NormalizeBaseURL validates an absolute http(s) base url and returns it without trailing slash.
func NormalizeBaseURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("base url is empty")
	}

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("cannot parse base url: %s", err)
	}

	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("base url scheme must be http or https, got %q", u.Scheme)
	}

	if u.Host == "" {
		return "", fmt.Errorf("base url host is required")
	}

	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("base url must not contain query or fragment")
	}

	if u.User != nil {
		return "", fmt.Errorf("base url must not contain user info")
	}

	return strings.TrimRight(u.String(), "/"), nil
}

// ValidateAuthOAuth2 validates oauth2 provider configs, it fails fast at startup.
func (c *Config) ValidateAuthOAuth2() error {
	for _, provider := range c.OAuth2 {
		baseURL := strings.TrimSpace(provider.BaseURL)
		if baseURL == "" {
			continue
		}

		if provider.Name != "doreamon" {
			return fmt.Errorf("oauth2 provider(%s): base_url is only supported for provider doreamon", provider.Name)
		}

		if _, err := NormalizeBaseURL(baseURL); err != nil {
			return fmt.Errorf("oauth2 provider(%s): invalid base_url(%s): %s", provider.Name, baseURL, err)
		}
	}

	return nil
}

// DoreamonBaseURL returns the effective base url of the doreamon (哆啦A梦) login site.
//
// It falls back to DefaultDoreamonBaseURL when neither oauth2[].base_url nor
// DOREAMON_BASE_URL (applied by ApplyDefault) is configured.
func (c *Config) DoreamonBaseURL() string {
	for _, provider := range c.OAuth2 {
		if provider.Name != "doreamon" {
			continue
		}

		if baseURL := strings.TrimSpace(provider.BaseURL); baseURL != "" {
			return strings.TrimRight(baseURL, "/")
		}
	}

	return DefaultDoreamonBaseURL
}
