package service

import (
	"sync"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/oauth2"
	oc "github.com/go-zoox/oauth2/create"
	"github.com/go-zoox/oauth2/doreamon"
)

// oauth2Configs is connect's own provider registry.
//
// github.com/go-zoox/oauth2 keeps a process global registry keyed by provider name and
// refuses duplicates, so a second Connect.Setup in the same process (tests, embedded
// usage, config reload) would keep the endpoints of the first registration, e.g. a stale
// doreamon login site base url. Registering here makes the last setup win, and the upstream
// registry is only used as a fallback.
var (
	oauth2ConfigsMu sync.RWMutex
	oauth2Configs   = map[string]*oauth2.Config{}
)

// RegisterOAuth2Config registers the effective oauth2 config of a provider in connect's registry.
func RegisterOAuth2Config(cfg *oauth2.Config) {
	if cfg == nil || cfg.Name == "" {
		return
	}

	oauth2ConfigsMu.Lock()
	defer oauth2ConfigsMu.Unlock()

	oauth2Configs[cfg.Name] = cfg
}

// GetOAuth2Config resolves the effective oauth2 config of a provider.
func GetOAuth2Config(provider string) (*oauth2.Config, error) {
	oauth2ConfigsMu.RLock()
	cfg, ok := oauth2Configs[provider]
	oauth2ConfigsMu.RUnlock()
	if ok {
		return cfg, nil
	}

	return oauth2.Get(provider)
}

// doreamonVersion is the doreamon api version connect talks to, it selects the
// /v2/authorize and /v2/logout endpoints of the login site.
const doreamonVersion = "v2"

// BuildOAuth2Config builds the effective oauth2 client config for a provider entry.
//
// For doreamon (哆啦A梦) the login site endpoints are derived from the base url
// (config.AuthOAuth2.BaseURL, default: config.DefaultDoreamonBaseURL) by
// github.com/go-zoox/oauth2/doreamon.NewConfig, so the upstream library stays the
// single source of truth for endpoints, attribute names and the default scope.
// For other providers the config is passed through as is, so the provider specific
// implementation of github.com/go-zoox/oauth2/create is still used.
func BuildOAuth2Config(cfg *config.AuthOAuth2) (*oauth2.Config, error) {
	if cfg.Name != "doreamon" {
		return &oauth2.Config{
			Name:         cfg.Name,
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			RedirectURI:  cfg.RedirectURI,
			Scope:        cfg.Scope,
		}, nil
	}

	clientCfg, err := doreamon.NewConfig(&doreamon.DoreamonConfig{
		BaseURL:      cfg.BaseURL,
		Version:      doreamonVersion,
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURI:  cfg.RedirectURI,
		Scope:        cfg.Scope,
	})
	if err != nil {
		return nil, err
	}

	// keep the provider name used as the registry key (the upstream config names the
	// provider "哆啦A梦", while connect resolves providers by their config name).
	clientCfg.Name = cfg.Name

	return clientCfg, nil
}

// CreateOAuth2Client creates an oauth2 client from an effective oauth2 config.
//
// When the config carries explicit endpoints (built by BuildOAuth2Config for doreamon),
// the generic oauth2 client is used, otherwise the provider specific implementation of
// github.com/go-zoox/oauth2/create is used.
func CreateOAuth2Client(cfg *oauth2.Config) (oauth2.Client, error) {
	if cfg.AuthURL != "" && cfg.TokenURL != "" && cfg.UserInfoURL != "" {
		return oauth2.New(*cfg)
	}

	return oc.Create(cfg.Name, cfg)
}

// GetOAuth2Client gets the registered oauth2 provider config and creates a client from it.
func GetOAuth2Client(provider string) (oauth2.Client, error) {
	clientCfg, err := GetOAuth2Config(provider)
	if err != nil {
		return nil, err
	}

	return CreateOAuth2Client(clientCfg)
}
