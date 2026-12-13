package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"
)

type loggedResponseWriter struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (w *loggedResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *loggedResponseWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *loggedResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(data)
	w.bytes += n
	return n, err
}

// Logger records normalized route patterns, without query strings or credentials.
func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		var random [16]byte
		_, _ = rand.Read(random[:])
		id := hex.EncodeToString(random[:])
		w.Header().Set("X-Request-ID", id)
		response := &loggedResponseWriter{ResponseWriter: w}
		defer func() {
			failed := recover()
			if failed != nil && response.status == 0 {
				response.status = http.StatusInternalServerError
			}
			if response.status == 0 {
				response.status = http.StatusOK
			}
			route := r.Pattern
			if route == "" {
				route = "unmatched"
			}
			slog.Info("http request", "request_id", id, "method", r.Method, "route", route, "status", response.status, "bytes", response.bytes, "duration", time.Since(started))
			if failed != nil {
				panic(failed)
			}
		}()
		next.ServeHTTP(response, r)
	})
}
