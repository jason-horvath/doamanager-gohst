package checks

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestProviderDraftChecks(t *testing.T) {
	const key = "fixture-private-key-never-in-results"
	var mutex sync.Mutex
	calls := map[string]int{}
	var fixture *httptest.Server
	fixture = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mutex.Lock()
		calls[r.URL.Path]++
		mutex.Unlock()
		switch r.URL.Path {
		case "/health":
			json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": "doa-signal"})
		case "/rank/boards":
			var v struct {
				Proposal   int64  `json:"proposalId"`
				Model      string `json:"modelKey"`
				Candidates []struct {
					ID int64 `json:"billboardId"`
				} `json:"candidates"`
			}
			json.NewDecoder(r.Body).Decode(&v)
			ranked := []map[string]any{}
			for i, b := range v.Candidates {
				ranked = append(ranked, map[string]any{"billboardId": b.ID, "score": 1.0, "displayScore": 80, "rank": i + 1, "modelUsed": "trained-fixture"})
			}
			json.NewEncoder(w).Encode(map[string]any{"proposalId": v.Proposal, "modelKey": v.Model, "modelVersion": "trained-fixture", "ranked": ranked, "selected": []any{}})
		case "/v1beta/models/draft-model":
			if r.Header.Get("x-goog-api-key") != key {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"name": "models/draft-model", "supportedGenerationMethods": []string{"generateContent"}})
		case "/v1beta/models/drop":
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
		case "/v1beta/models/rejected":
			w.WriteHeader(403)
			io.WriteString(w, key)
		case "/v1beta/models/redirect":
			w.Header().Set("Location", fixture.URL+"/unexpected")
			w.WriteHeader(302)
		case "/v1beta/models/oversize":
			w.WriteHeader(200)
			io.WriteString(w, strings.Repeat("x", (1<<20)+1))
		case "/v3/mail/send":
			var v struct {
				Settings struct {
					Sandbox struct {
						Enable bool `json:"enable"`
					} `json:"sandbox_mode"`
				} `json:"mail_settings"`
			}
			json.NewDecoder(r.Body).Decode(&v)
			if !v.Settings.Sandbox.Enable || r.Header.Get("Authorization") != "Bearer "+key {
				t.Error("Sandbox or credential missing")
			}
			w.WriteHeader(200)
		case "/maps/api/staticmap":
			if r.URL.Query().Get("key") != key {
				t.Error("Static key missing")
			}
			w.Header().Set("Content-Type", "image/png")
			png.Encode(w, image.NewRGBA(image.Rect(0, 0, 100, 100)))
		case "/maps/api/streetview/metadata":
			json.NewEncoder(w).Encode(map[string]string{"status": "OK"})
		case "/v1/places:searchText":
			if r.Header.Get("X-Goog-Api-Key") != key || r.Header.Get("X-Goog-FieldMask") != "places.id" {
				t.Error("Places scope/key invalid")
			}
			json.NewEncoder(w).Encode(map[string]any{"places": []any{map[string]string{"id": "fixture-place"}}})
		case "/v2.2/geocode":
			if r.Header.Get("Authorization") != "Bearer "+key {
				t.Error("Geocoding credential missing")
			}
			var queries map[string]any
			json.NewDecoder(r.Body).Decode(&queries)
			results := map[string]any{}
			for id := range queries {
				results[id] = map[string]any{"response": map[string]any{"results": []any{}}}
			}
			json.NewEncoder(w).Encode(map[string]any{"results": results})
		default:
			t.Error("Unexpected request", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer fixture.Close()
	client := Client{Fixture: true, FixtureURL: fixture.URL, Development: true, AppURL: "https://manager.example.invalid"}
	values := map[string]string{"signal_url": fixture.URL, "signal_model": "board-ranker-v1", "gemini_model": "draft-model", "gemini_api_key": key, "mail_sendgrid_api_key": key, "mail_sendgrid_region": "us", "mail_from": "sender@example.invalid", "maps_static_key": key, "maps_streetview_key": key, "maps_places_key": key, "maps_browser_key": key, "geocodio_api_key": key, "geocoding_daily_limit": "1000", "quickbooks_client_id": "fixture-client", "quickbooks_client_secret": key, "quickbooks_environment": "sandbox"}
	for _, id := range []string{"signal", "gemini", "sendgrid", "maps_static", "maps_streetview", "maps_places", "geocodio", "quickbooks", "maps_browser"} {
		t.Run(id, func(t *testing.T) {
			if e := client.Validate(id, values); e != nil {
				t.Fatal(e)
			}
			result := client.Run(context.Background(), id, values)
			expected := "passed"
			if id == "quickbooks" || id == "maps_browser" {
				expected = "incomplete"
			}
			raw, _ := json.Marshal(result)
			if result.State != expected || bytes.Contains(raw, []byte(key)) {
				t.Fatal("Invalid or leaking result", result)
			}
		})
	}
	for _, model := range []string{"rejected", "redirect", "oversize", "drop"} {
		values["gemini_model"] = model
		r := client.Run(context.Background(), "gemini", values)
		raw, _ := json.Marshal(r)
		if r.State == "passed" || bytes.Contains(raw, []byte(key)) {
			t.Fatal("Invalid model passed or error exposed credential")
		}
	}
	mutex.Lock()
	if calls["/unexpected"] > 0 || calls["/v1beta/models/drop"] != 1 || calls["/v3/mail/send"] != 1 || calls["/rank/boards"] != 1 {
		t.Fatal("Unexpected retransmission", calls)
	}
	mutex.Unlock()
	if _, e := (&Client{Fixture: true, FixtureURL: "http://example.invalid"}).endpoint("https://maps.googleapis.com", "/"); e == nil {
		t.Fatal("External fixture override accepted")
	}
	if e := client.Validate("smtp", map[string]string{"mail_security": "none"}); e == nil {
		t.Fatal("Insecure SMTP check accepted")
	}
}
func TestSMTPCheckNeverSends(t *testing.T) {
	tlsSource := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer tlsSource.Close()
	listener, e := tls.Listen("tcp", "127.0.0.1:0", tlsSource.TLS.Clone())
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	done := make(chan []string, 1)
	go func() {
		conn, e := listener.Accept()
		if e != nil {
			done <- nil
			return
		}
		defer conn.Close()
		io.WriteString(conn, "220 fixture ESMTP\r\n")
		reader := bufio.NewReader(conn)
		verbs := []string{}
		for {
			line, e := reader.ReadString('\n')
			if e != nil {
				done <- verbs
				return
			}
			verb := strings.Fields(line)[0]
			verbs = append(verbs, verb)
			switch verb {
			case "EHLO":
				io.WriteString(conn, "250-fixture\r\n250 AUTH PLAIN\r\n")
			case "AUTH":
				io.WriteString(conn, "235 fixture accepted\r\n")
			case "QUIT":
				io.WriteString(conn, "221 Bye\r\n")
				done <- verbs
				return
			default:
				io.WriteString(conn, "500 unexpected\r\n")
			}
		}
	}()
	pool := x509.NewCertPool()
	pool.AddCert(tlsSource.Certificate())
	host, port, _ := net.SplitHostPort(listener.Addr().String())
	c := Client{Roots: pool}
	v := map[string]string{"mail_host": host, "mail_port": port, "mail_security": "tls", "mail_username": "fixture", "mail_password": "private"}
	if e = c.Validate("smtp", v); e != nil {
		t.Fatal(e)
	}
	out := c.Run(context.Background(), "smtp", v)
	if out.State != "passed" {
		t.Fatal(out)
	}
	for _, verb := range <-done {
		if verb != "EHLO" && verb != "AUTH" && verb != "QUIT" {
			t.Fatal("SMTP check sent mail command", verb)
		}
	}
}
