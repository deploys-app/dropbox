package main

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"

	"github.com/moonrhythm/parapet"
	"github.com/moonrhythm/parapet/pkg/header"
	"github.com/moonrhythm/parapet/pkg/logger"
)

// capabilityPathPrefixes are the routes whose next path segment is an HMAC
// capability: GET /files/{token}, PUT /uploads/{token}, and GET /_cdn/{token}.
// Download and CDN tokens stay valid for up to a year; upload tokens for up to
// an hour. None of them may be written to stdout.
var capabilityPathPrefixes = []string{
	"/files/",
	"/uploads/",
	"/_cdn/",
}

// tokenLogHashBytes is the SHA-256 prefix stored in place of a capability
// token. Eight hex chars are enough to correlate retries without being reversible
// to a token (download tokens carry ~143 bits of filename entropy before the MAC).
const tokenLogHashBytes = 4

// redactTokenAccessLog overwrites the access-log requestUrl for capability
// routes. parapet's logger copies RequestURI into the record before it calls
// the next handler, so this middleware has to run inside that logger and replace
// the field. The request passed to the handler is not modified: routing and
// token verification still see the raw path.
func redactTokenAccessLog() parapet.Middleware {
	return parapet.MiddlewareFunc(func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if redacted, ok := redactRequestURI(r.RequestURI); ok {
				proto := header.Get(r.Header, header.XForwardedProto)
				logger.Set(r.Context(), "requestUrl", proto+"://"+r.Host+redacted)
			}
			if ref := r.Referer(); ref != "" {
				if redacted, ok := redactRequestURI(ref); ok {
					logger.Set(r.Context(), "referer", redacted)
				}
			}
			h.ServeHTTP(w, r)
		})
	})
}

// redactRequestURI replaces a capability segment with the route pattern and a
// short hash: /files/{token:1a2b3c4d}. The segment does not have to be a strict
// prefix, so a raw target like //files/<token> or /x/../files/<token> cannot
// keep the token in the log. A percent-encoded slash is unescaped once and
// redacted the same way. The query string is preserved. Other targets are
// returned unchanged with ok false.
func redactRequestURI(requestURI string) (string, bool) {
	path, query, hasQuery := strings.Cut(requestURI, "?")
	redacted, ok := redactCapabilityPath(path)
	if !ok {
		unescaped, err := url.PathUnescape(path)
		if err == nil && unescaped != path {
			redacted, ok = redactCapabilityPath(unescaped)
		}
	}
	if !ok {
		return requestURI, false
	}
	if hasQuery {
		redacted += "?" + query
	}
	return redacted, true
}

func redactCapabilityPath(path string) (string, bool) {
	for _, prefix := range capabilityPathPrefixes {
		before, rest, ok := strings.Cut(path, prefix)
		if !ok || rest == "" {
			continue
		}
		return before + prefix + "{token:" + shortTokenHash(rest) + "}", true
	}
	return "", false
}

func shortTokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:tokenLogHashBytes])
}
