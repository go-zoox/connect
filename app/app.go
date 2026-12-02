package app

import (
	"embed"
	stdfmt "fmt"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/go-zoox/chalk"
	"github.com/go-zoox/connect"
	"github.com/go-zoox/connect/app/admin/bootstrap"
	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/connect/app/router"
	"github.com/go-zoox/connect/app/service"
	"github.com/go-zoox/core-utils/fmt"
	"github.com/go-zoox/debug"
	"github.com/go-zoox/oauth2"

	"github.com/go-zoox/zoox"
	"github.com/go-zoox/zoox/defaults"
)

// StaticFS ...
//
//go:embed web
var StaticFS embed.FS

// Connect ...
type Connect struct {
	core *zoox.Application
	cfg  *config.Config
	//
	apiHandler    func(*zoox.Application)
	staticHandler func(*zoox.Application) string
}

// New creates a new Connect instance.
func New() *Connect {
	app := defaults.Application()

	return &Connect{
		core: app,
	}
}

// RegisterAPI registers the api handler.
func (e *Connect) RegisterAPI(fn func(*zoox.Application)) {
	e.apiHandler = fn
}

// RegisterStatic registers the static handler.
func (e *Connect) RegisterStatic(fn func(*zoox.Application) string) {
	e.staticHandler = fn
}

func (e *Connect) registerLoading() {
	loadingHTML, _ := StaticFS.ReadFile("web/loading.html")
	e.cfg.LoadingHTML = string(loadingHTML)
}

func (e *Connect) registerOauth2() {
	for _, cfg := range e.cfg.OAuth2 {
		// BuildOAuth2Config resolves the effective endpoints, e.g. the doreamon login site
		// base url (config.AuthOAuth2.BaseURL / DOREAMON_BASE_URL).
		clientCfg, err := service.BuildOAuth2Config(&cfg)
		if err != nil {
			e.core.Logger().Warnf("oauth2 provider(%s) config is invalid, skipped: %s", cfg.Name, err)
			continue
		}

		// connect resolves providers from its own registry (the last setup wins); the upstream
		// oauth2 registry is process global and refuses duplicates, so a second setup in the
		// same process would otherwise keep the stale endpoints. Registering there is best
		// effort only, kept for code paths outside connect that still read it.
		service.RegisterOAuth2Config(clientCfg)
		if err := oauth2.Register(cfg.Name, clientCfg); err != nil {
			e.core.Logger().Debugf("oauth2 provider(%s) already registered upstream, connect registry takes precedence: %s", cfg.Name, err)
		}
	}
}

func (e *Connect) handle(cfg *config.Config) error {
	// @TODO
	cfg.ApplyDefault()

	if err := cfg.ValidateAdmin(); err != nil {
		return stdfmt.Errorf("config validation failed: %w", err)
	}

	if err := cfg.ValidateAuthOAuth2(); err != nil {
		return stdfmt.Errorf("config validation failed: %w", err)
	}

	if err := bootstrap.Bootstrap(cfg); err != nil {
		return stdfmt.Errorf("admin bootstrap failed: %w", err)
	}

	if debug.IsDebugMode() {
		fmt.PrintJSON("connect config:", cfg)
	}

	e.cfg = cfg

	e.core.Config.Banner = fmt.Sprintf(`
  _____       ____                  _____                       __ 
 / ___/__    /_  / ___  ___ __ __  / ___/__  ___  ___  ___ ____/ /_
/ (_ / _ \    / /_/ _ \/ _ \\ \ / / /__/ _ \/ _ \/ _ \/ -_) __/ __/
\___/\___/   /___/\___/\___/_\_\  \___/\___/_//_/_//_/\__/\__/\__/ 
                                                               
The Lighweight, Powerful Auth Connect (Version: %s)

____________________________________O/_______
                                    O\
	`, chalk.Green(connect.Version))

	e.core.Config.LogLevel = cfg.LogLevel

	e.core.Config.SecretKey = cfg.SecretKey

	e.core.Config.Session.MaxAge = cfg.GetSessionMaxAgeDuration()
	// iframe
	if e.core.IsProd() {
		// Check if we should use secure cookies based on OAuth2 redirect URIs
		// If all redirect URIs use HTTP, don't set Secure=true (cookies won't work over HTTP)
		useSecure := true
		if len(cfg.OAuth2) > 0 {
			hasHTTPS := false
			for _, oauth2Cfg := range cfg.OAuth2 {
				if oauth2Cfg.RedirectURI != "" {
					u, err := url.Parse(oauth2Cfg.RedirectURI)
					if err == nil && strings.ToLower(u.Scheme) == "https" {
						hasHTTPS = true
						break
					}
				}
			}
			// Only use secure cookies if at least one redirect URI uses HTTPS
			useSecure = hasHTTPS
		}
		// Allow override via environment variable
		if os.Getenv("SESSION_SECURE") == "false" {
			useSecure = false
		} else if os.Getenv("SESSION_SECURE") == "true" {
			useSecure = true
		}
		e.core.Config.Session.Secure = useSecure
		// SameSite=None requires Secure=true, so use Lax for HTTP
		if useSecure {
			e.core.Config.Session.SameSite = http.SameSiteNoneMode
		} else {
			e.core.Config.Session.SameSite = http.SameSiteLaxMode
		}
	}

	// 1. register loading
	e.registerLoading()
	// 2. register oauth2
	e.registerOauth2()

	router.New(e.core, e.cfg)
	return nil
}

// Setup validates config, runs optional admin bootstrap, registers OAuth2 providers, and mounts
// routes. It does not listen on a port. Use for embedding or integration tests; production entry
// is usually Start.
func (e *Connect) Setup(cfg *config.Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}

	if os.Getenv("LOG_LEVEL") == "debug" {
		fmt.PrintJSON("config:", cfg)
	}

	return e.handle(cfg)
}

// Start starts the Connect server.
func (e *Connect) Start(cfg *config.Config) error {
	if err := e.Setup(cfg); err != nil {
		return err
	}

	return e.core.Run(fmt.Sprintf(":%d", e.cfg.Port))
}
