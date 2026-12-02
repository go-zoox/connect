package middleware_test

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/connect/app/middleware"
	"github.com/go-zoox/connect/app/service"
	"github.com/go-zoox/oauth2"
	"github.com/go-zoox/zoox"
	"github.com/go-zoox/zoox/defaults"
)

type fakeDoreamonLoginServer struct {
	*httptest.Server

	gotTokenForm url.Values
	gotUserAuthZ string
}

func newFakeDoreamonLoginServer(t *testing.T) *fakeDoreamonLoginServer {
	t.Helper()

	f := &fakeDoreamonLoginServer{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/token":
			r.ParseForm()
			f.gotTokenForm = r.PostForm
			io.WriteString(w, `{"access_token":"access-token-123","refresh_token":"refresh-token-123","expires_in":3600,"token_type":"bearer"}`)
		case "/user":
			f.gotUserAuthZ = r.Header.Get("Authorization")
			io.WriteString(w, `{"email":"zero@example.com","nickname":"Zero","avatar":"https://avatar.example.com/z.png","permissions":["global.system.permissions"]}`)
		case "/v2/authorize", "/v2/logout", "/register":
			io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected request to fake doreamon login server: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)

	return f
}

// A custom doreamon login site base url must drive the whole oauth2 flow:
// authorize redirect, token exchange, user info, logout and register.
func TestOAuth2_CustomDoreamonBaseURL(t *testing.T) {
	login := newFakeDoreamonLoginServer(t)

	loginConfig, err := service.BuildOAuth2Config(&config.AuthOAuth2{
		Name:         "doreamon",
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "https://connect.example.com/login/doreamon/callback",
		BaseURL:      login.URL,
	})
	if err != nil {
		t.Fatalf("unexpected BuildOAuth2Config error: %v", err)
	}
	oauth2.Register("doreamon", loginConfig)

	cfg := &config.Config{Auth: config.Auth{Mode: "oauth2", Provider: "doreamon"}}

	app := defaults.Application()
	app.Config.SecretKey = "test-secret-key-custom-doreamon-base-url"
	app.Use(middleware.OAuth2(cfg))
	app.Get("/__token", func(ctx *zoox.Context) {
		ctx.String(http.StatusOK, service.GetToken(ctx))
	})

	server := httptest.NewServer(app)
	defer server.Close()

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	get := func(path string) *http.Response {
		res, err := client.Get(server.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return res
	}

	// 1. /login/doreamon redirects to the configured login site, not login.zcorky.com
	res := get("/login/doreamon")
	if res.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want 302", res.StatusCode)
	}
	location := res.Header.Get("Location")
	if !strings.HasPrefix(location, login.URL+"/v2/authorize?") {
		t.Fatalf("login redirect = %q, want prefix %q", location, login.URL+"/v2/authorize?")
	}
	if strings.Contains(location, "login.zcorky.com") {
		t.Fatalf("login redirect still points to the default login site: %q", location)
	}
	authorizeURL, err := url.Parse(location)
	if err != nil {
		t.Fatalf("parse authorize url: %v", err)
	}
	state := authorizeURL.Query().Get("state")
	if state == "" {
		t.Fatalf("authorize url has no state: %q", location)
	}

	// 2. callback exchanges the code and the user info on the configured login site
	res = get("/login/doreamon/callback?code=code-1&state=" + url.QueryEscape(state))
	if res.StatusCode != http.StatusFound {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("callback status = %d, want 302 (body: %s)", res.StatusCode, string(body))
	}
	if got := res.Header.Get("Location"); got != "/" {
		t.Fatalf("callback redirect = %q, want %q", got, "/")
	}
	if got := login.gotTokenForm.Get("grant_type"); got != "authorization_code" {
		t.Fatalf("token grant_type = %q", got)
	}
	if got := login.gotTokenForm.Get("code"); got != "code-1" {
		t.Fatalf("token code = %q", got)
	}
	if got := login.gotTokenForm.Get("client_id"); got != "client-id" {
		t.Fatalf("token client_id = %q", got)
	}
	if got := login.gotTokenForm.Get("redirect_uri"); got != "https://connect.example.com/login/doreamon/callback" {
		t.Fatalf("token redirect_uri = %q", got)
	}
	if login.gotUserAuthZ != "Bearer access-token-123" {
		t.Fatalf("user info Authorization = %q", login.gotUserAuthZ)
	}

	// 3. session carries the issued token
	res = get("/__token")
	tokenBody, _ := io.ReadAll(res.Body)
	if string(tokenBody) != "access-token-123" {
		t.Fatalf("session token = %q, want %q", string(tokenBody), "access-token-123")
	}

	// 4. logout redirects to the configured login site and clears the token
	res = get("/logout/doreamon")
	if res.StatusCode != http.StatusFound {
		t.Fatalf("logout status = %d, want 302", res.StatusCode)
	}
	logoutLocation := res.Header.Get("Location")
	if !strings.HasPrefix(logoutLocation, login.URL+"/v2/logout?") {
		t.Fatalf("logout redirect = %q, want prefix %q", logoutLocation, login.URL+"/v2/logout?")
	}

	res = get("/__token")
	tokenBody, _ = io.ReadAll(res.Body)
	if len(tokenBody) != 0 {
		t.Fatalf("session token after logout = %q, want empty", string(tokenBody))
	}

	// 5. register redirects to the configured login site and keeps query params
	res = get("/register/doreamon?invitation_code=inv-1")
	if res.StatusCode != http.StatusFound {
		t.Fatalf("register status = %d, want 302", res.StatusCode)
	}
	registerLocation := res.Header.Get("Location")
	if !strings.HasPrefix(registerLocation, login.URL+"/register?") {
		t.Fatalf("register redirect = %q, want prefix %q", registerLocation, login.URL+"/register?")
	}
	if !strings.Contains(registerLocation, "client_id=client-id") || !strings.Contains(registerLocation, "invitation_code=inv-1") {
		t.Fatalf("register redirect missing params: %q", registerLocation)
	}
}
