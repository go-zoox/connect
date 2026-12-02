//go:build integration

package app_test

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-zoox/connect/app"
	"github.com/go-zoox/connect/app/config"
)

// These tests cover the DOREAMON_BASE_URL / oauth2[].base_url feature end to end:
//
//  1. in-process: YAML config -> env override -> Connect.Setup -> router -> real HTTP
//     login/callback/session flow against a fake doreamon login site (token + userinfo
//     exchange included), plus logout, register and the qrcode device API.
//  2. process level: build ./cmd/connect and run it, asserting the env var, the
//     `--base-url` flag and the untouched legacy default all reach the real redirect Location.

// fakeDoreamonLoginSite is a minimal doreamon (哆啦A梦) login site: it serves the oauth2
// endpoints (/v2/authorize, /token, /user, /v2/logout, /register) and the qrcode device APIs,
// recording what connect asked for.
type fakeDoreamonLoginSite struct {
	*httptest.Server

	mu             sync.Mutex
	tokenForm      url.Values
	userAuthHeader string
	paths          []string
}

func newFakeDoreamonLoginSite(t *testing.T) *fakeDoreamonLoginSite {
	t.Helper()

	site := &fakeDoreamonLoginSite{}
	site.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		site.mu.Lock()
		site.paths = append(site.paths, r.URL.Path)
		site.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/token":
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			site.mu.Lock()
			site.tokenForm = r.PostForm
			site.mu.Unlock()
			fmt.Fprint(w, `{"access_token":"e2e-access-token","refresh_token":"e2e-refresh-token","expires_in":3600,"token_type":"bearer"}`)
		case "/user":
			site.mu.Lock()
			site.userAuthHeader = r.Header.Get("Authorization")
			site.mu.Unlock()
			fmt.Fprint(w, `{"email":"zero@example.com","nickname":"Zero","avatar":"https://example.com/avatar.png","permissions":["global.system.permissions"]}`)
		case "/api/qrcode/device/uuid":
			fmt.Fprintf(w, `{"uuid":"uuid-123","url":"%s/qr/confirm?uuid=uuid-123"}`, site.Server.URL)
		case "/api/qrcode/device/status":
			fmt.Fprint(w, `{"status":"INIT"}`)
		case "/api/qrcode/device/token":
			fmt.Fprint(w, `{"token":"qr-token-123"}`)
		default:
			fmt.Fprint(w, `{"ok":true}`)
		}
	}))
	t.Cleanup(site.Server.Close)

	return site
}

func (s *fakeDoreamonLoginSite) recordedPaths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.paths...)
}

func (s *fakeDoreamonLoginSite) recordedTokenForm() url.Values {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tokenForm
}

func (s *fakeDoreamonLoginSite) recordedUserAuthHeader() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.userAuthHeader
}

// e2eGateway is a real HTTP server in front of app.Connect: it exists before Setup because the
// oauth2 redirect_uri must point at the gateway itself.
type e2eGateway struct {
	*httptest.Server

	mu      sync.Mutex
	handler http.Handler
}

func newE2EGateway(t *testing.T) *e2eGateway {
	t.Helper()

	g := &e2eGateway{}
	g.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		h := g.handler
		g.mu.Unlock()

		if h == nil {
			http.Error(w, "gateway is not set up yet", http.StatusServiceUnavailable)
			return
		}

		h.ServeHTTP(w, r)
	}))
	t.Cleanup(g.Server.Close)

	return g
}

func (g *e2eGateway) setup(t *testing.T, cfg *config.Config) {
	t.Helper()

	if len(cfg.OAuth2) == 0 {
		t.Fatal("setup: config has no oauth2 provider")
	}
	cfg.OAuth2[0].RedirectURI = g.Server.URL + "/login/doreamon/callback"

	c := app.New()
	if err := c.Setup(cfg); err != nil {
		t.Fatalf("Setup: %v", err)
	}

	h := c.TestHTTPHandler()
	if h == nil {
		t.Fatal("Setup: TestHTTPHandler is nil")
	}

	g.mu.Lock()
	g.handler = h
	g.mu.Unlock()
}

func newE2EClient(t *testing.T) *http.Client {
	t.Helper()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar: %v", err)
	}

	return &http.Client{
		Jar: jar,
		// assertions need the first hop, not the followed page
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Timeout: 10 * time.Second,
	}
}

func e2eGet(t *testing.T, client *http.Client, rawURL string) *http.Response {
	t.Helper()

	resp, err := client.Get(rawURL)
	if err != nil {
		t.Fatalf("GET %s: %v", rawURL, err)
	}
	t.Cleanup(func() { resp.Body.Close() })

	return resp
}

func e2eReadBody(t *testing.T, resp *http.Response) string {
	t.Helper()

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	return string(b)
}

func e2eLocation(t *testing.T, resp *http.Response) *url.URL {
	t.Helper()

	location := resp.Header.Get("Location")
	if location == "" {
		t.Fatalf("expected a redirect Location, got status %d body %q", resp.StatusCode, e2eReadBody(t, resp))
	}

	u, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse Location(%s): %v", location, err)
	}

	return u
}

// TestIntegration_DoreamonBaseURL_LoginFlow loads a real YAML config, lets the env var override
// the YAML base url, then runs the complete doreamon login lifecycle against a fake login site.
func TestIntegration_DoreamonBaseURL_LoginFlow(t *testing.T) {
	loginSite := newFakeDoreamonLoginSite(t)
	// make sure an ambient value cannot interfere with the yaml-only assertion below
	t.Setenv("DOREAMON_BASE_URL", "")

	cfgFile := filepath.Join(t.TempDir(), "config.yml")
	cfgYAML := `
secret_key: e2e-yaml-secret-key
auth:
  mode: oauth2
  provider: doreamon
oauth2:
  - name: doreamon
    client_id: e2e-client-id
    client_secret: e2e-client-secret
    redirect_uri: https://gateway.example.com/login/doreamon/callback
    base_url: https://login-yaml.example.com
`
	if err := os.WriteFile(cfgFile, []byte(cfgYAML), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := config.Load(cfgFile)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	// local services keep the test offline and let us assert the session end to end
	cfg.Services.App.Mode = "local"
	cfg.Services.User.Mode = "local"
	cfg.Services.User.Local.ID = "e2e-user-1"
	cfg.Services.User.Local.Username = "zero"
	cfg.Services.User.Local.Nickname = "Zero E2E"
	cfg.Services.User.Local.Email = "zero@example.com"
	cfg.Services.User.Local.Permissions = []string{"global.system.permissions"}
	cfg.Services.Menus.Mode = "local"
	cfg.Services.Permissions.Mode = "local"
	cfg.Services.Users.Mode = "local"
	cfg.Services.OpenID.Mode = "local"

	cfg.ApplyDefault()
	if len(cfg.OAuth2) != 1 {
		t.Fatalf("oauth2 providers: want 1, got %d", len(cfg.OAuth2))
	}
	if got := cfg.OAuth2[0].ClientID; got != "e2e-client-id" {
		t.Fatalf("oauth2 client_id from yaml: want e2e-client-id, got %q", got)
	}
	if got, want := cfg.DoreamonBaseURL(), "https://login-yaml.example.com"; got != want {
		t.Fatalf("DoreamonBaseURL from yaml: want %q, got %q", want, got)
	}

	// the env var must win over oauth2[].base_url (ApplyDefault is what serve/Setup does)
	t.Setenv("DOREAMON_BASE_URL", loginSite.URL)
	cfg.ApplyDefault()
	if got, want := cfg.DoreamonBaseURL(), loginSite.URL; got != want {
		t.Fatalf("DoreamonBaseURL (env over yaml): want %q, got %q", want, got)
	}
	if err := cfg.ValidateAuthOAuth2(); err != nil {
		t.Fatalf("ValidateAuthOAuth2: %v", err)
	}

	gateway := newE2EGateway(t)
	gateway.setup(t, cfg)

	client := newE2EClient(t)

	// 1. login: connect must send the browser to the configured login site.
	resp := e2eGet(t, client, gateway.Server.URL+"/login/doreamon")
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("GET /login/doreamon: want 302, got %d body %q", resp.StatusCode, e2eReadBody(t, resp))
	}

	authorizeURL := e2eLocation(t, resp)
	if !strings.HasPrefix(authorizeURL.String(), loginSite.URL+"/v2/authorize?") {
		t.Fatalf("authorize url must use the configured base url(%s), got %s", loginSite.URL, authorizeURL)
	}
	if strings.Contains(authorizeURL.String(), "login.zcorky.com") {
		t.Fatalf("authorize url must not use the legacy login site, got %s", authorizeURL)
	}

	authorizeQuery := authorizeURL.Query()
	if got := authorizeQuery.Get("client_id"); got != "e2e-client-id" {
		t.Fatalf("authorize client_id: want e2e-client-id, got %q", got)
	}
	if got, want := authorizeQuery.Get("redirect_uri"), gateway.Server.URL+"/login/doreamon/callback"; got != want {
		t.Fatalf("authorize redirect_uri: want %q, got %q", want, got)
	}
	if got := authorizeQuery.Get("response_type"); got != "code" {
		t.Fatalf("authorize response_type: want code, got %q", got)
	}
	if got := authorizeQuery.Get("scope"); got != "openid email profile" {
		t.Fatalf("authorize scope: want %q, got %q", "openid email profile", got)
	}
	state := authorizeQuery.Get("state")
	if state == "" {
		t.Fatal("authorize state is empty")
	}

	// 2. callback: connect must exchange the code and the userinfo at the configured login site,
	//    then store the session and redirect to the app.
	callbackURL := gateway.Server.URL + "/login/doreamon/callback?code=e2e-code&state=" + url.QueryEscape(state)
	resp = e2eGet(t, client, callbackURL)
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("GET callback: want 302, got %d body %q", resp.StatusCode, e2eReadBody(t, resp))
	}
	if got := e2eLocation(t, resp).Path; got != "/" {
		t.Fatalf("callback redirect: want /, got %q", got)
	}

	tokenForm := loginSite.recordedTokenForm()
	if tokenForm == nil {
		t.Fatal("the configured login site never received the token exchange")
	}
	if got := tokenForm.Get("grant_type"); got != "authorization_code" {
		t.Fatalf("token grant_type: want authorization_code, got %q", got)
	}
	if got := tokenForm.Get("code"); got != "e2e-code" {
		t.Fatalf("token code: want e2e-code, got %q", got)
	}
	if got := tokenForm.Get("client_id"); got != "e2e-client-id" {
		t.Fatalf("token client_id: want e2e-client-id, got %q", got)
	}
	if got, want := tokenForm.Get("redirect_uri"), gateway.Server.URL+"/login/doreamon/callback"; got != want {
		t.Fatalf("token redirect_uri: want %q, got %q", want, got)
	}
	if got := loginSite.recordedUserAuthHeader(); got != "Bearer e2e-access-token" {
		t.Fatalf("userinfo Authorization: want %q, got %q", "Bearer e2e-access-token", got)
	}

	// 3. the session created by the callback must authenticate built-in APIs.
	userResp := e2eGet(t, client, gateway.Server.URL+"/api/user")
	if userResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/user: want 200, got %d body %q", userResp.StatusCode, e2eReadBody(t, userResp))
	}
	userBody := e2eReadBody(t, userResp)
	for _, want := range []string{`"nickname":"Zero E2E"`, `"email":"zero@example.com"`, `"id":"e2e-user-1"`} {
		if !strings.Contains(userBody, want) {
			t.Fatalf("GET /api/user body must contain %s, got %q", want, userBody)
		}
	}

	// 4. qrcode device login follows the same base url (public prefix, no session needed).
	qrResp := e2eGet(t, client, gateway.Server.URL+"/api/_/qrcode/device/uuid?client_id=e2e-client-id")
	if qrResp.StatusCode != http.StatusOK || !strings.Contains(e2eReadBody(t, qrResp), "uuid-123") {
		t.Fatalf("GET /api/_/qrcode/device/uuid: want 200 with uuid-123, got %d", qrResp.StatusCode)
	}

	// 5. logout and register continue on the configured login site.
	logoutResp := e2eGet(t, client, gateway.Server.URL+"/logout/doreamon")
	if logoutResp.StatusCode != http.StatusFound {
		t.Fatalf("GET /logout/doreamon: want 302, got %d", logoutResp.StatusCode)
	}
	logoutURL := e2eLocation(t, logoutResp)
	if !strings.HasPrefix(logoutURL.String(), loginSite.URL) || logoutURL.Path != "/v2/logout" {
		t.Fatalf("logout url must be %s/v2/logout, got %s", loginSite.URL, logoutURL)
	}

	registerResp := e2eGet(t, client, gateway.Server.URL+"/register/doreamon?invitation_code=inv-1")
	if registerResp.StatusCode != http.StatusFound {
		t.Fatalf("GET /register/doreamon: want 302, got %d", registerResp.StatusCode)
	}
	registerURL := e2eLocation(t, registerResp)
	if !strings.HasPrefix(registerURL.String(), loginSite.URL) || registerURL.Path != "/register" {
		t.Fatalf("register url must be %s/register, got %s", loginSite.URL, registerURL)
	}
	if got := registerURL.Query().Get("client_id"); got != "e2e-client-id" {
		t.Fatalf("register client_id: want e2e-client-id, got %q", got)
	}
	if got := registerURL.Query().Get("invitation_code"); got != "inv-1" {
		t.Fatalf("register invitation_code: want inv-1, got %q", got)
	}

	// /v2/logout and /register are browser hops (connect only builds the redirect), so the login
	// site itself receives the token exchange, the userinfo call and the qrcode device call.
	paths := strings.Join(loginSite.recordedPaths(), ",")
	for _, want := range []string{"/token", "/user", "/api/qrcode/device/uuid"} {
		if !strings.Contains(paths, want) {
			t.Fatalf("configured login site must receive %s, got %s", want, paths)
		}
	}
}

// ---- process level ----

func freePort(t *testing.T) int {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer listener.Close()

	return listener.Addr().(*net.TCPAddr).Port
}

func buildConnectBinary(t *testing.T) string {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "connect")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/connect")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/connect: %v\n%s", err, out)
	}

	return bin
}

// envForConnect builds the child environment, dropping variables that would leak the test
// environment into the started server (port/mode/base url/debug).
func envForConnect(extra map[string]string) []string {
	dropped := map[string]bool{
		"PORT": true, "MODE": true, "DEBUG": true, "SECRET_KEY": true, "SESSION_KEY": true,
		"DOREAMON_BASE_URL": true, "CLIENT_ID": true, "CLIENT_SECRET": true, "REDIRECT_URI": true,
		"UPSTREAM": true, "FRONTEND": true, "BACKEND": true,
	}

	env := []string{}
	for _, kv := range os.Environ() {
		key := kv
		if i := strings.Index(kv, "="); i >= 0 {
			key = kv[:i]
		}
		if dropped[key] {
			continue
		}
		env = append(env, kv)
	}

	env = append(env, "MODE=development")
	for k, v := range extra {
		env = append(env, k+"="+v)
	}

	return env
}

// startConnectProcess starts `connect doreamon` against a fake upstream and returns the base url
// of the started gateway plus a stop function.
func startConnectProcess(t *testing.T, bin string, extraEnv map[string]string, extraArgs []string) (string, func()) {
	t.Helper()

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(upstream.Close)

	port := freePort(t)
	baseURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	args := append([]string{
		"doreamon",
		"--port", fmt.Sprintf("%d", port),
		"--client-id", "e2e-client-id",
		"--client-secret", "e2e-client-secret",
		"--redirect-uri", baseURL + "/login/doreamon/callback",
		"--upstream", upstream.URL,
		"--secret-key", "e2e-process-secret-key",
	}, extraArgs...)

	cmd := exec.Command(bin, args...)
	cmd.Env = envForConnect(extraEnv)

	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start connect: %v", err)
	}

	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	t.Cleanup(stop)

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       2 * time.Second,
	}

	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := client.Get(baseURL + "/login/doreamon")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode != http.StatusFound {
				t.Fatalf("GET /login/doreamon: want 302, got %d (output: %s)", resp.StatusCode, output.String())
			}
			return baseURL, stop
		}

		if time.Now().After(deadline) {
			t.Fatalf("connect did not start in time: %v (output: %s)", err, output.String())
		}
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			t.Fatalf("connect exited early: %s (output: %s)", cmd.ProcessState, output.String())
		}

		time.Sleep(100 * time.Millisecond)
	}
}

func assertLoginRedirectBase(t *testing.T, gatewayURL string, loginSite *fakeDoreamonLoginSite) {
	t.Helper()

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       5 * time.Second,
	}

	resp, err := client.Get(gatewayURL + "/login/doreamon")
	if err != nil {
		t.Fatalf("GET %s/login/doreamon: %v", gatewayURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("GET /login/doreamon: want 302, got %d", resp.StatusCode)
	}

	if location := resp.Header.Get("Location"); !strings.HasPrefix(location, loginSite.URL+"/v2/authorize?") {
		t.Fatalf("login redirect must use %s/v2/authorize, got %s", loginSite.URL, location)
	}
}

// TestIntegration_DoreamonBaseURL_Process runs the real binary and asserts the three deployment
// stories: env var, --base-url flag, and the untouched legacy default.
func TestIntegration_DoreamonBaseURL_Process(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping process level e2e in -short mode")
	}

	bin := buildConnectBinary(t)
	loginSite := newFakeDoreamonLoginSite(t)

	t.Run("env", func(t *testing.T) {
		gatewayURL, stop := startConnectProcess(t, bin, map[string]string{"DOREAMON_BASE_URL": loginSite.URL}, nil)
		defer stop()
		assertLoginRedirectBase(t, gatewayURL, loginSite)
	})

	t.Run("flag", func(t *testing.T) {
		gatewayURL, stop := startConnectProcess(t, bin, nil, []string{"--base-url", loginSite.URL})
		defer stop()
		assertLoginRedirectBase(t, gatewayURL, loginSite)
	})

	t.Run("default", func(t *testing.T) {
		gatewayURL, stop := startConnectProcess(t, bin, nil, nil)
		defer stop()

		client := &http.Client{
			CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
			Timeout:       5 * time.Second,
		}
		resp, err := client.Get(gatewayURL + "/login/doreamon")
		if err != nil {
			t.Fatalf("GET /login/doreamon: %v", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusFound {
			t.Fatalf("GET /login/doreamon: want 302, got %d", resp.StatusCode)
		}
		if location := resp.Header.Get("Location"); !strings.HasPrefix(location, config.DefaultDoreamonBaseURL+"/v2/authorize?") {
			t.Fatalf("default login redirect must stay on %s, got %s", config.DefaultDoreamonBaseURL, location)
		}
	})
}
