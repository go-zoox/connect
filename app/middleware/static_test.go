package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/connect/app/middleware"
	"github.com/go-zoox/zoox"
	"github.com/go-zoox/zoox/defaults"
)

// newStaticTestServer starts a zoox app which mounts the static cache
// middleware and the given routes.
func newStaticTestServer(t *testing.T, cfg *config.Config, setup func(app *zoox.Application)) string {
	t.Helper()

	app := defaults.Application()
	app.Use(middleware.Static(cfg))
	setup(app)

	server := httptest.NewServer(app)
	t.Cleanup(server.Close)

	return server.URL
}

// get performs a GET request and fails the test on transport errors.
func get(t *testing.T, url string) *http.Response {
	t.Helper()

	res, err := http.Get(url)
	if err != nil {
		t.Fatalf("request %s: %v", url, err)
	}
	t.Cleanup(func() {
		_ = res.Body.Close()
	})

	return res
}

// writeOK writes a 200 response with the given body.
func writeOK(ctx *zoox.Context, body string) {
	ctx.StatusOK()
	ctx.Write([]byte(body))
}

// TestStaticAddsDefaultCacheControl ensures the default static Cache-Control is
// added when the response has none.
func TestStaticAddsDefaultCacheControl(t *testing.T) {
	url := newStaticTestServer(t, &config.Config{}, func(app *zoox.Application) {
		app.Get("/umi.44547030.js", func(ctx *zoox.Context) {
			writeOK(ctx, "console.log(1)")
		})
	})

	res := get(t, url+"/umi.44547030.js")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusOK)
	}

	cacheControls := res.Header.Values("Cache-Control")
	if len(cacheControls) != 1 {
		t.Fatalf("Cache-Control = %v, want exactly one value", cacheControls)
	}
	if want := "public, max-age=604800"; cacheControls[0] != want {
		t.Fatalf("Cache-Control = %q, want %q", cacheControls[0], want)
	}
}

// TestStaticKeepsUpstreamCacheControl ensures the upstream's Cache-Control is
// kept as is and no default value is stacked on top of it.
func TestStaticKeepsUpstreamCacheControl(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("console.log(1)"))
	}))
	t.Cleanup(upstream.Close)

	url := newStaticTestServer(t, &config.Config{}, func(app *zoox.Application) {
		app.Get("/umi.44547030.js", func(ctx *zoox.Context) {
			ctx.Proxy(upstream.URL)
		})
	})

	res := get(t, url+"/umi.44547030.js")
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusOK)
	}

	cacheControls := res.Header.Values("Cache-Control")
	if len(cacheControls) != 1 {
		t.Fatalf("Cache-Control = %v, want exactly one value", cacheControls)
	}
	if want := "public, max-age=31536000, immutable"; cacheControls[0] != want {
		t.Fatalf("Cache-Control = %q, want %q", cacheControls[0], want)
	}
}

// TestStaticAddsDefaultCacheControlForUpstreamWithoutCacheControl ensures the
// default is added when the proxied upstream has no Cache-Control.
func TestStaticAddsDefaultCacheControlForUpstreamWithoutCacheControl(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("console.log(1)"))
	}))
	t.Cleanup(upstream.Close)

	url := newStaticTestServer(t, &config.Config{}, func(app *zoox.Application) {
		app.Get("/umi.44547030.js", func(ctx *zoox.Context) {
			ctx.Proxy(upstream.URL)
		})
	})

	res := get(t, url+"/umi.44547030.js")

	cacheControls := res.Header.Values("Cache-Control")
	if len(cacheControls) != 1 {
		t.Fatalf("Cache-Control = %v, want exactly one value", cacheControls)
	}
	if want := "public, max-age=604800"; cacheControls[0] != want {
		t.Fatalf("Cache-Control = %q, want %q", cacheControls[0], want)
	}
}

// TestStaticSkipsNonStaticPath ensures non static paths are left untouched.
func TestStaticSkipsNonStaticPath(t *testing.T) {
	url := newStaticTestServer(t, &config.Config{}, func(app *zoox.Application) {
		app.Get("/api/flows", func(ctx *zoox.Context) {
			writeOK(ctx, `{"ok":true}`)
		})
	})

	res := get(t, url+"/api/flows")
	if got := res.Header.Values("Cache-Control"); len(got) != 0 {
		t.Fatalf("Cache-Control = %v, want none", got)
	}
}

// TestStaticUsesConfiguredMaxAge ensures the configured max age is honored.
func TestStaticUsesConfiguredMaxAge(t *testing.T) {
	url := newStaticTestServer(t, &config.Config{StaticCacheControlMaxAge: 60}, func(app *zoox.Application) {
		app.Get("/app.css", func(ctx *zoox.Context) {
			writeOK(ctx, "body{}")
		})
	})

	res := get(t, url+"/app.css")
	cacheControls := res.Header.Values("Cache-Control")
	if len(cacheControls) != 1 {
		t.Fatalf("Cache-Control = %v, want exactly one value", cacheControls)
	}
	if want := "public, max-age=60"; cacheControls[0] != want {
		t.Fatalf("Cache-Control = %q, want %q", cacheControls[0], want)
	}
}
