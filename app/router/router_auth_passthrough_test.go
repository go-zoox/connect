package router_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/connect/app/router"
	"github.com/go-zoox/zoox/defaults"
)

type proxiedRequest struct {
	path          string
	authorization string
	connectToken  string
}

func startPassthroughProxy(t *testing.T, cfg *config.Config, options ...func(*config.Config)) (string, <-chan proxiedRequest, *int32) {
	t.Helper()

	userCalls := int32(0)
	userService := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&userCalls, 1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(userService.Close)

	seen := make(chan proxiedRequest, 5)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- proxiedRequest{
			path:          r.URL.Path,
			authorization: r.Header.Get("Authorization"),
			connectToken:  r.Header.Get("X-Connect-Token"),
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("parse upstream url: %v", err)
	}
	port, err := strconv.ParseInt(target.Port(), 10, 64)
	if err != nil {
		t.Fatalf("parse upstream port: %v", err)
	}

	cfg.Upstream = config.UpstreamService{Protocol: target.Scheme, Host: target.Hostname(), Port: port}
	cfg.Services.User.Mode = "service"
	cfg.Services.User.Service = userService.URL
	for _, option := range options {
		option(cfg)
	}
	cfg.ApplyDefault()

	app := defaults.Application()
	router.New(app, cfg)
	server := httptest.NewServer(app)
	t.Cleanup(server.Close)

	return server.URL, seen, &userCalls
}

func TestUpstreamMode_PassthroughPathSkipsRouteSecretKeyInjection(t *testing.T) {
	routeSeen := make(chan proxiedRequest, 5)
	routeBackend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routeSeen <- proxiedRequest{
			path:          r.URL.Path,
			authorization: r.Header.Get("Authorization"),
			connectToken:  r.Header.Get("X-Connect-Token"),
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(routeBackend.Close)
	target, err := url.Parse(routeBackend.URL)
	if err != nil {
		t.Fatalf("parse route backend url: %v", err)
	}
	port, err := strconv.ParseInt(target.Port(), 10, 64)
	if err != nil {
		t.Fatalf("parse route backend port: %v", err)
	}

	cfg := &config.Config{
		SecretKey: testSecretKey,
		Auth: config.Auth{
			Mode:             "password",
			PassthroughPaths: []string{"^/api/mcp$"},
		},
	}
	connectURL, fallbackSeen, userCalls := startPassthroughProxy(t, cfg, func(cfg *config.Config) {
		cfg.Routes = []config.Route{
			{
				Path: "/api/mcp",
				Backend: config.RouteBackend{
					ServiceProtocol: target.Scheme,
					ServiceName:     target.Hostname(),
					ServicePort:     port,
					SecretKey:       "route-secret-key",
				},
			},
		}
	})
	req, err := http.NewRequest(http.MethodGet, connectURL+"/api/mcp", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer external-token")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("passthrough route request: want %d, got %d", http.StatusOK, res.StatusCode)
	}
	select {
	case proxied := <-routeSeen:
		if proxied.authorization != "Bearer external-token" {
			t.Fatalf("route backend Authorization = %q, want original header", proxied.authorization)
		}
		if proxied.connectToken != "" {
			t.Fatalf("route backend X-Connect-Token = %q, want empty", proxied.connectToken)
		}
	default:
		t.Fatal("route backend was not called")
	}
	select {
	case proxied := <-fallbackSeen:
		t.Fatalf("fallback should not be called for a configured route, got %+v", proxied)
	default:
	}
	if calls := atomic.LoadInt32(userCalls); calls != 0 {
		t.Fatalf("user service calls = %d, want 0", calls)
	}
}

func startPassthroughBackend(t *testing.T, cfg *config.Config) (string, <-chan proxiedRequest, *int32) {
	t.Helper()

	userCalls := int32(0)
	userService := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&userCalls, 1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(userService.Close)

	seen := make(chan proxiedRequest, 5)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- proxiedRequest{
			path:          r.URL.Path,
			authorization: r.Header.Get("Authorization"),
			connectToken:  r.Header.Get("X-Connect-Token"),
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(backend.Close)

	frontend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(frontend.Close)

	frontendURL, err := url.Parse(frontend.URL)
	if err != nil {
		t.Fatalf("parse frontend url: %v", err)
	}
	frontendPort, err := strconv.ParseInt(frontendURL.Port(), 10, 64)
	if err != nil {
		t.Fatalf("parse frontend port: %v", err)
	}
	backendURL, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatalf("parse backend url: %v", err)
	}
	backendPort, err := strconv.ParseInt(backendURL.Port(), 10, 64)
	if err != nil {
		t.Fatalf("parse backend port: %v", err)
	}

	cfg.Upstream = config.UpstreamService{}
	cfg.Frontend = config.FrontendService{
		Protocol: frontendURL.Scheme,
		Host:     frontendURL.Hostname(),
		Port:     frontendPort,
	}
	cfg.Backend = config.BackendService{
		Protocol: backendURL.Scheme,
		Host:     backendURL.Hostname(),
		Port:     backendPort,
		Prefix:   "/api",
	}
	cfg.Services.User.Mode = "service"
	cfg.Services.User.Service = userService.URL
	cfg.ApplyDefault()

	app := defaults.Application()
	router.New(app, cfg)
	server := httptest.NewServer(app)
	t.Cleanup(server.Close)

	return server.URL, seen, &userCalls
}

func TestUpstreamMode_PassthroughPathForwardsOwnAuthorization(t *testing.T) {
	cfg := &config.Config{
		SecretKey: testSecretKey,
		Auth: config.Auth{
			Mode:             "password",
			PassthroughPaths: []string{"^/api/mcp$"},
		},
	}

	connectURL, seen, userCalls := startPassthroughProxy(t, cfg)
	req, err := http.NewRequest(http.MethodGet, connectURL+"/api/mcp", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer external-token")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("passthrough request: want %d, got %d", http.StatusOK, res.StatusCode)
	}

	select {
	case proxied := <-seen:
		if proxied.path != "/api/mcp" {
			t.Fatalf("upstream path = %q, want %q", proxied.path, "/api/mcp")
		}
		if proxied.authorization != "Bearer external-token" {
			t.Fatalf("upstream Authorization = %q, want original header", proxied.authorization)
		}
		if proxied.connectToken != "" {
			t.Fatalf("upstream X-Connect-Token = %q, want empty", proxied.connectToken)
		}
	default:
		t.Fatal("upstream was not called")
	}
	if calls := atomic.LoadInt32(userCalls); calls != 0 {
		t.Fatalf("user service calls = %d, want 0", calls)
	}
}

func TestUpstreamMode_PassthroughIndependentOfIgnorePathsDisabled(t *testing.T) {
	cfg := &config.Config{
		SecretKey: testSecretKey,
		Auth: config.Auth{
			Mode:                  "password",
			IsIgnorePathsDisabled: true,
			PassthroughPaths:      []string{"^/api/mcp$"},
		},
	}

	connectURL, seen, userCalls := startPassthroughProxy(t, cfg)
	req, err := http.NewRequest(http.MethodGet, connectURL+"/api/mcp", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer external-token")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("passthrough request: want %d, got %d", http.StatusOK, res.StatusCode)
	}
	select {
	case proxied := <-seen:
		if proxied.authorization != "Bearer external-token" {
			t.Fatalf("upstream Authorization = %q, want original header", proxied.authorization)
		}
	default:
		t.Fatal("upstream was not called")
	}
	if calls := atomic.LoadInt32(userCalls); calls != 0 {
		t.Fatalf("user service calls = %d, want 0", calls)
	}
}

func TestUpstreamMode_IgnorePathStillAuthenticatesProvidedToken(t *testing.T) {
	cfg := &config.Config{
		SecretKey: testSecretKey,
		Auth: config.Auth{
			Mode:        "password",
			IgnorePaths: []string{"^/api/mcp$"},
		},
	}

	connectURL, seen, userCalls := startPassthroughProxy(t, cfg)
	req, err := http.NewRequest(http.MethodGet, connectURL+"/api/mcp", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer connect-token")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ignore path with Authorization: want %d, got %d", http.StatusUnauthorized, res.StatusCode)
	}
	select {
	case proxied := <-seen:
		t.Fatalf("upstream should not be called for invalid token, got %+v", proxied)
	default:
	}
	if calls := atomic.LoadInt32(userCalls); calls == 0 {
		t.Fatal("user service was not called; ignore path with Authorization should still authenticate")
	}

	req, err = http.NewRequest(http.MethodGet, connectURL+"/api/mcp", nil)
	if err != nil {
		t.Fatalf("build anonymous request: %v", err)
	}
	res, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("ignore path without Authorization: want %d, got %d", http.StatusOK, res.StatusCode)
	}
	select {
	case proxied := <-seen:
		if proxied.authorization != "" || proxied.connectToken != "" {
			t.Fatalf("anonymous ignore path should not carry auth headers, got %+v", proxied)
		}
	default:
		t.Fatal("upstream was not called for anonymous ignore path")
	}
}

func TestUpstreamMode_PassthroughPathRequiresMatch(t *testing.T) {
	cfg := &config.Config{
		SecretKey: testSecretKey,
		Auth: config.Auth{
			Mode:             "password",
			PassthroughPaths: []string{"^/api/mcp$"},
		},
	}

	connectURL, seen, _ := startPassthroughProxy(t, cfg)
	req, err := http.NewRequest(http.MethodGet, connectURL+"/api/mcp/overview", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer external-token")

	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	res, err := client.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		t.Fatal("non-matching path must not pass through")
	}
	select {
	case proxied := <-seen:
		t.Fatalf("upstream should not be called for non-matching path, got %+v", proxied)
	default:
	}
}

func TestBackendMode_PassthroughPathForwardsOwnAuthorization(t *testing.T) {
	cfg := &config.Config{
		SecretKey: testSecretKey,
		Auth: config.Auth{
			Mode:             "password",
			PassthroughPaths: []string{"^/api/mcp$"},
		},
	}

	connectURL, seen, userCalls := startPassthroughBackend(t, cfg)
	req, err := http.NewRequest(http.MethodGet, connectURL+"/api/mcp", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer external-token")

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request connect: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("passthrough request: want %d, got %d", http.StatusOK, res.StatusCode)
	}
	select {
	case proxied := <-seen:
		if proxied.authorization != "Bearer external-token" {
			t.Fatalf("backend Authorization = %q, want original header", proxied.authorization)
		}
		if proxied.connectToken != "" {
			t.Fatalf("backend X-Connect-Token = %q, want empty", proxied.connectToken)
		}
	default:
		t.Fatal("backend was not called")
	}
	if calls := atomic.LoadInt32(userCalls); calls != 0 {
		t.Fatalf("user service calls = %d, want 0", calls)
	}
}
