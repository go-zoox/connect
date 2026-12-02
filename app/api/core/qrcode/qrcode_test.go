package user

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/zoox/defaults"
)

type loginServerRequest struct {
	method string
	path   string
	query  url.Values
	body   string
}

// The qrcode device endpoints must follow the configured doreamon login site base url.
func TestQRCodeEndpointsFollowDoreamonBaseURL(t *testing.T) {
	var got []loginServerRequest

	login := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, loginServerRequest{
			method: r.Method,
			path:   r.URL.Path,
			query:  r.URL.Query(),
			body:   string(body),
		})

		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"uuid":"uuid-1","url":"`+r.Host+`/qr/confirm?uuid=uuid-1","access_token":"token-1"}`)
	}))
	defer login.Close()

	cfg := &config.Config{
		OAuth2: []config.AuthOAuth2{
			{Name: "doreamon", BaseURL: login.URL},
		},
	}

	app := defaults.Application()
	app.Get("/qrcode/uuid", GenerateDeviceUUID(cfg))
	app.Get("/qrcode/status", GetDeviceStatus(cfg))
	app.Post("/qrcode/token", GetDeviceToken(cfg))
	server := httptest.NewServer(app)
	defer server.Close()

	get := func(path string) {
		res, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", path, res.StatusCode, string(body))
		}
	}

	get("/qrcode/uuid?client_id=client-id&redirect_uri=https%3A%2F%2Fconnect.example.com%2Fcb")
	get("/qrcode/status?uuid=uuid-1")

	res, err := http.Post(
		server.URL+"/qrcode/token",
		"application/json",
		bytes.NewBufferString(`{"uuid":"uuid-1","code":"code-1"}`),
	)
	if err != nil {
		t.Fatalf("POST /qrcode/token: %v", err)
	}
	tokenBody, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("POST /qrcode/token status = %d, body = %s", res.StatusCode, string(tokenBody))
	}
	if !strings.Contains(string(tokenBody), "uuid-1") {
		t.Fatalf("POST /qrcode/token body = %s", string(tokenBody))
	}

	if len(got) != 3 {
		t.Fatalf("expected 3 requests to the configured login site, got %d", len(got))
	}

	wantPaths := []string{
		"/api/qrcode/device/uuid",
		"/api/qrcode/device/status",
		"/api/qrcode/device/token",
	}
	for i, wantPath := range wantPaths {
		if got[i].path != wantPath {
			t.Fatalf("request %d path = %q, want %q", i, got[i].path, wantPath)
		}
	}

	if clientID := got[0].query.Get("client_id"); clientID != "client-id" {
		t.Fatalf("uuid client_id = %q", clientID)
	}
	if responseType := got[0].query.Get("response_type"); responseType != "code" {
		t.Fatalf("uuid response_type = %q", responseType)
	}
	if uuid := got[1].query.Get("uuid"); uuid != "uuid-1" {
		t.Fatalf("status uuid = %q", uuid)
	}
	if got[2].method != http.MethodPost {
		t.Fatalf("token method = %q", got[2].method)
	}
	if !strings.Contains(got[2].body, "code-1") {
		t.Fatalf("token body = %q", got[2].body)
	}
}
