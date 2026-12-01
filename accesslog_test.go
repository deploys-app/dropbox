package main

import (
	"bytes"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/moonrhythm/parapet/pkg/logger"
)

func TestRedactRequestURI(t *testing.T) {
	t.Parallel()

	download := "ZZZZZZZZZZZZZZZZZZZZZZZZ-0123456789abcdefabcd"
	upload := "eyJmbCI6InNlY3JldCJ9.0123456789abcdef0123456789abcdef"
	cdn := download

	cases := []struct {
		name    string
		in      string
		want    string
		changed bool
	}{
		{
			name:    "download token",
			in:      "/files/" + download,
			want:    "/files/{token:" + shortTokenHash(download) + "}",
			changed: true,
		},
		{
			name:    "download token keeps query",
			in:      "/files/" + download + "?x=1",
			want:    "/files/{token:" + shortTokenHash(download) + "}?x=1",
			changed: true,
		},
		{
			name:    "upload token",
			in:      "/uploads/" + upload,
			want:    "/uploads/{token:" + shortTokenHash(upload) + "}",
			changed: true,
		},
		{
			name:    "cdn token",
			in:      "/_cdn/" + cdn,
			want:    "/_cdn/{token:" + shortTokenHash(cdn) + "}",
			changed: true,
		},
		{
			name:    "extra path is part of the secret",
			in:      "/files/" + download + "/extra",
			want:    "/files/{token:" + shortTokenHash(download+"/extra") + "}",
			changed: true,
		},
		{
			name:    "percent-encoded segment",
			in:      "/files/tok%2Fen",
			want:    "/files/{token:" + shortTokenHash("tok%2Fen") + "}",
			changed: true,
		},
		{
			name:    "double slash still redacts",
			in:      "//files/" + download,
			want:    "//files/{token:" + shortTokenHash(download) + "}",
			changed: true,
		},
		{
			name:    "dotdot before the route still redacts",
			in:      "/x/../files/" + download + "?x=1",
			want:    "/x/../files/{token:" + shortTokenHash(download) + "}?x=1",
			changed: true,
		},
		{
			name:    "encoded slash before the token",
			in:      "/files%2F" + download,
			want:    "/files/{token:" + shortTokenHash(download) + "}",
			changed: true,
		},
		{
			name: "mint upload url",
			in:   "/uploads?project=acme",
		},
		{
			name: "root upload",
			in:   "/",
		},
		{
			name: "files collection",
			in:   "/files",
		},
		{
			name: "empty token segment",
			in:   "/files/?x=1",
		},
		{
			name: "internal gc",
			in:   "/internal/gc",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := redactRequestURI(tc.in)
			if ok != tc.changed {
				t.Fatalf("redactRequestURI(%q) ok = %v, want %v", tc.in, ok, tc.changed)
			}
			want := tc.want
			if !tc.changed {
				want = tc.in
			}
			if got != want {
				t.Fatalf("redactRequestURI(%q) = %q, want %q", tc.in, got, want)
			}
			if tc.changed {
				if secret := capabilitySegment(tc.in); secret != "" && strings.Contains(got, secret) {
					t.Fatalf("redacted %q still contains segment %q", got, secret)
				}
			}
		})
	}

	if shortTokenHash(download) == shortTokenHash(upload) {
		t.Fatal("distinct tokens hashed equal")
	}
	if shortTokenHash(download) != shortTokenHash(cdn) {
		t.Fatal("same token hashed differently")
	}
	if len(shortTokenHash(download)) != tokenLogHashBytes*2 {
		t.Fatalf("hash length = %d, want %d", len(shortTokenHash(download)), tokenLogHashBytes*2)
	}
}

func requestURLFromLog(t *testing.T, line string) string {
	t.Helper()
	var rec map[string]any
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("access log is not json: %v\n%s", err, line)
	}
	got, _ := rec["requestUrl"].(string)
	return got
}

func capabilitySegment(requestURI string) string {
	path, _, _ := strings.Cut(requestURI, "?")
	if rest, ok := segmentAfterCapabilityPrefix(path); ok {
		return rest
	}
	unescaped, err := url.PathUnescape(path)
	if err != nil || unescaped == path {
		return ""
	}
	rest, _ := segmentAfterCapabilityPrefix(unescaped)
	return rest
}

func segmentAfterCapabilityPrefix(path string) (string, bool) {
	for _, prefix := range capabilityPathPrefixes {
		_, rest, ok := strings.Cut(path, prefix)
		if ok && rest != "" {
			return rest, true
		}
	}
	return "", false
}

func TestRedactTokenAccessLog(t *testing.T) {
	t.Parallel()

	token := "ZZZZZZZZZZZZZZZZZZZZZZZZ-0123456789abcdefabcd"
	target := "/files/" + token + "?x=1"

	var seen string
	buf := &bytes.Buffer{}
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.RequestURI
		w.WriteHeader(http.StatusNoContent)
	})
	h = redactTokenAccessLog().ServeHandler(h)
	h = (&logger.Logger{Writer: buf, OmitEmpty: true}).ServeHandler(h)

	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.Host = "dropbox.example"
	r.Header.Set("X-Forwarded-Proto", "https")
	h.ServeHTTP(httptest.NewRecorder(), r)

	if seen != target {
		t.Fatalf("handler RequestURI = %q, want %q", seen, target)
	}
	line := buf.String()
	if strings.Contains(line, token) {
		t.Fatalf("access log contains raw token: %s", line)
	}
	wantURL := "https://dropbox.example/files/{token:" + shortTokenHash(token) + "}?x=1"
	if got := requestURLFromLog(t, line); got != wantURL {
		t.Fatalf("requestUrl = %q, want %q", got, wantURL)
	}
}

func TestRedactTokenAccessLogReferer(t *testing.T) {
	t.Parallel()

	token := "ZZZZZZZZZZZZZZZZZZZZZZZZ-0123456789abcdefabcd"
	buf := &bytes.Buffer{}
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	h = redactTokenAccessLog().ServeHandler(h)
	h = (&logger.Logger{Writer: buf, OmitEmpty: true}).ServeHandler(h)

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "dropbox.example"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("Referer", "https://dropbox.example/files/"+token)
	h.ServeHTTP(httptest.NewRecorder(), r)

	line := buf.String()
	if strings.Contains(line, token) {
		t.Fatalf("access log contains raw token: %s", line)
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("access log is not json: %v\n%s", err, line)
	}
	if got, _ := rec["requestUrl"].(string); got != "https://dropbox.example/" {
		t.Fatalf("requestUrl = %q", got)
	}
	wantRef := "https://dropbox.example/files/{token:" + shortTokenHash(token) + "}"
	if got, _ := rec["referer"].(string); got != wantRef {
		t.Fatalf("referer = %q, want %q", got, wantRef)
	}
}

func TestRedactTokenAccessLogLeavesOtherRoutes(t *testing.T) {
	t.Parallel()

	target := "/uploads?project=acme&ttl=7"
	buf := &bytes.Buffer{}
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	h = redactTokenAccessLog().ServeHandler(h)
	h = (&logger.Logger{Writer: buf, OmitEmpty: true}).ServeHandler(h)

	r := httptest.NewRequest(http.MethodPost, target, nil)
	r.Host = "dropbox.example"
	r.Header.Set("X-Forwarded-Proto", "https")
	h.ServeHTTP(httptest.NewRecorder(), r)

	line := buf.String()
	wantURL := "https://dropbox.example" + target
	if got := requestURLFromLog(t, line); got != wantURL {
		t.Fatalf("requestUrl = %q, want %q", got, wantURL)
	}
	if strings.Contains(line, "{token:") {
		t.Fatalf("non-capability route was redacted: %s", line)
	}
}

func TestRedactTokenAccessLogUploadAndCDN(t *testing.T) {
	t.Parallel()

	cases := []string{
		"/uploads/eyJmbCI6InNlY3JldCJ9.0123456789abcdef0123456789abcdef",
		"/_cdn/ZZZZZZZZZZZZZZZZZZZZZZZZ-0123456789abcdefabcd",
	}
	for _, target := range cases {
		t.Run(target, func(t *testing.T) {
			t.Parallel()
			path, _, _ := strings.Cut(target, "?")
			var prefix, token string
			for _, p := range capabilityPathPrefixes {
				rest, ok := strings.CutPrefix(path, p)
				if ok {
					prefix, token = p, rest
					break
				}
			}

			buf := &bytes.Buffer{}
			var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != path {
					t.Errorf("handler path = %q, want %q", r.URL.Path, path)
				}
				w.WriteHeader(http.StatusNoContent)
			})
			h = redactTokenAccessLog().ServeHandler(h)
			h = (&logger.Logger{Writer: buf, OmitEmpty: true}).ServeHandler(h)

			r := httptest.NewRequest(http.MethodPut, target, nil)
			r.Host = "dropbox.example"
			r.Header.Set("X-Forwarded-Proto", "https")
			h.ServeHTTP(httptest.NewRecorder(), r)

			line := buf.String()
			if strings.Contains(line, token) {
				t.Fatalf("access log contains raw token: %s", line)
			}
			wantURL := "https://dropbox.example" + prefix + "{token:" + shortTokenHash(token) + "}"
			if got := requestURLFromLog(t, line); got != wantURL {
				t.Fatalf("requestUrl = %q, want %q", got, wantURL)
			}
		})
	}
}
