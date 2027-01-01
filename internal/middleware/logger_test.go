package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoggerUsesRoutePatternWithoutQueryOrResourceID(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	mux := http.NewServeMux()
	mux.HandleFunc("GET /companies/{companyID}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("Denied"))
	})
	response := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/companies/private-company-id?token=secret-login-token", nil)
	request.Header.Set("X-Request-ID", "untrusted-client-id")
	Logger(mux).ServeHTTP(response, request)
	if strings.Contains(logs.String(), "private-company-id") || strings.Contains(logs.String(), "secret-login-token") {
		t.Fatalf("private request data was logged")
	}
	var record map[string]any
	if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
		t.Fatal(err)
	}
	if record["route"] != "GET /companies/{companyID}" || record["status"] != float64(http.StatusForbidden) || record["bytes"] != float64(6) {
		t.Fatalf("unexpected request record: %v", record)
	}
	id := response.Header().Get("X-Request-ID")
	if len(id) != 32 || id == "untrusted-client-id" || record["request_id"] != id {
		t.Fatal("missing or untrusted request correlation ID")
	}
}
