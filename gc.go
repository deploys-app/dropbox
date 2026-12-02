package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"log/slog"
	"net/http"

	"github.com/acoshift/pgsql"
	"github.com/acoshift/pgsql/pgctx"
	"gocloud.dev/gcerrors"
)

func (a *App) gcHandler(w http.ResponseWriter, r *http.Request) {
	if a.InternalSecret == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if !bearerEqual(r.Header.Get("Authorization"), a.InternalSecret) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err := a.runGC(r.Context()); err != nil {
		slog.Error("gc", "error", err)
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// bearerEqual reports whether header is "Bearer " + secret.
// Both sides are hashed to a fixed-length digest first: hmac.Equal
// returns immediately when the slices differ in length, which would
// leak the secret's length.
func bearerEqual(header, secret string) bool {
	if secret == "" {
		return false
	}
	got := sha256.Sum256([]byte(header))
	want := sha256.Sum256([]byte("Bearer " + secret))
	return hmac.Equal(got[:], want[:])
}

func (a *App) runGC(ctx context.Context) error {
	var fns []string
	err := pgctx.Iter(ctx, func(scan pgsql.Scanner) error {
		var fn string
		if err := scan(&fn); err != nil {
			return err
		}
		fns = append(fns, fn)
		return nil
	}, `
		SELECT fn FROM files
		WHERE expires_at < now()
	`)
	if err != nil {
		return err
	}

	slog.Info("gc: found expired files", "count", len(fns))

	for _, fn := range fns {
		if err := a.Bucket.Delete(ctx, fn); err != nil && gcerrors.Code(err) != gcerrors.NotFound {
			slog.Error("gc: delete from storage", "fn", fn, "error", err)
			continue
		}
		if _, err := pgctx.Exec(ctx, `DELETE FROM files WHERE fn = $1`, fn); err != nil {
			slog.Error("gc: delete from db", "fn", fn, "error", err)
		}
	}
	return nil
}
