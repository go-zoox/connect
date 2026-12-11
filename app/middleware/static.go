package middleware

import (
	"fmt"
	"regexp"

	"github.com/go-zoox/connect/app/config"
	"github.com/go-zoox/zoox"
)

// DefaultStaticFileMaxAge ...
const DefaultStaticFileMaxAge = 7 * 24 * 60 * 60

// staticFileRegExp matches the static assets, keep in sync with
// zoox middleware.StaticCache's DefaultStaticCacheRegExp.
const staticFileRegExp = "\\.(css|js|ico|jpg|png|jpeg|webp|gif|socket|ws|map|webmanifest)$"

var staticFileRe = regexp.MustCompile(staticFileRegExp)

// Static is the middleware that adds a default "Cache-Control" header to
// static asset responses.
//
// It only takes effect when the response does not carry a "Cache-Control"
// header already (e.g. set by the proxied upstream), so that the default of
// connect does not stack on top of the upstream's own caching policy.
func Static(cfg *config.Config) zoox.HandlerFunc {
	var staticFileMaxAge int64 = DefaultStaticFileMaxAge
	if cfg.StaticCacheControlMaxAge != 0 {
		staticFileMaxAge = cfg.StaticCacheControlMaxAge
	}

	cacheControl := fmt.Sprintf("public, max-age=%d", staticFileMaxAge)

	return func(ctx *zoox.Context) {
		if !staticFileRe.MatchString(ctx.Path) {
			ctx.Next()
			return
		}

		writer := &staticCacheResponseWriter{
			ResponseWriter: ctx.Writer,
			cacheControl:   cacheControl,
		}
		ctx.Writer = writer
		ctx.Response = writer
		defer func() {
			ctx.Writer = writer.ResponseWriter
			ctx.Response = writer.ResponseWriter
		}()

		ctx.Next()
	}
}

// staticCacheResponseWriter sets the default Cache-Control header right before
// the response headers are written, only if no Cache-Control was set before
// (by the upstream or a handler).
type staticCacheResponseWriter struct {
	zoox.ResponseWriter
	cacheControl string
}

func (w *staticCacheResponseWriter) applyDefaultCacheControl() {
	header := w.ResponseWriter.Header()
	if header.Get("Cache-Control") == "" {
		header.Set("Cache-Control", w.cacheControl)
	}
}

// WriteHeader implements zoox.ResponseWriter.
func (w *staticCacheResponseWriter) WriteHeader(statusCode int) {
	w.applyDefaultCacheControl()
	w.ResponseWriter.WriteHeader(statusCode)
}

// WriteHeaderNow implements zoox.ResponseWriter.
func (w *staticCacheResponseWriter) WriteHeaderNow() {
	w.applyDefaultCacheControl()
	w.ResponseWriter.WriteHeaderNow()
}

// Write implements zoox.ResponseWriter.
func (w *staticCacheResponseWriter) Write(data []byte) (int, error) {
	w.applyDefaultCacheControl()
	return w.ResponseWriter.Write(data)
}

// WriteString implements zoox.ResponseWriter.
func (w *staticCacheResponseWriter) WriteString(s string) (int, error) {
	w.applyDefaultCacheControl()
	return w.ResponseWriter.WriteString(s)
}
