package geocodio

import (
	"context"
	"encoding/json"
	"fmt"
	"gohst/app/locations"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type settings map[string]string

func (s settings) Value(_ context.Context, key string) (string, error) { return s[key], nil }
func query() locations.GeoQuery {
	a := locations.GeoAddress{Street: "11 Main St", City: "Town", Country: "US"}
	return locations.GeoQuery{Key: a.Key(), Address: a}
}
func TestConfiguredKeyAndBoundedFixtureTransport(t *testing.T) {
	q := query()
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "POST" || r.URL.Path != "/v2.2/geocode" || r.URL.Query().Get("limit") != "5" || r.URL.Query().Has("api_key") || r.Header.Get("Authorization") != "Bearer fixture-private-key" {
			t.Error("Provider request contract")
		}
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "fixture-private-key") {
			t.Error("Key in body")
		}
		var input map[string]locations.GeoAddress
		if json.Unmarshal(body, &input) != nil || input[q.Key].Street != q.Address.Street {
			t.Error("Input keys/address changed")
		}
		fmt.Fprintf(w, `{"results":{"%s":{"response":{"results":[{"formatted_address":"11 Main St","location":{"lat":0,"lng":12},"accuracy":1,"accuracy_type":"rooftop","source":"Fixture","address_components":{"country":"US"}}]}}}}`, q.Key)
	}))
	defer server.Close()
	client := &Client{Settings: settings{"geocodio_api_key": "fixture-private-key", "geocoding_daily_limit": "35"}, BaseURL: server.URL}
	cfg, e := client.Config(context.Background())
	if e != nil || !cfg.Ready || cfg.DailyLimit != 35 {
		t.Fatal(cfg, e)
	}
	raw, _ := json.Marshal(cfg)
	if strings.Contains(string(raw), "fixture-private-key") || strings.Contains(string(raw), cfg.Fingerprint) {
		t.Fatal("Configuration secret exposed")
	}
	out := client.Lookup(context.Background(), cfg, []locations.GeoQuery{q})
	if calls != 1 || len(out) != 1 || out[0].Status != "matched" || out[0].Candidates[0].Latitude != 0 {
		t.Fatal("Zero axis or keyed identity lost", out)
	}
	client.BaseURL = "https://example.invalid"
	out = client.Lookup(context.Background(), cfg, []locations.GeoQuery{q})
	if out[0].Status != "not_sent" || calls != 1 {
		t.Fatal("Unsafe fixture endpoint allowed")
	}
}
func TestMalformedAndPartialResults(t *testing.T) {
	q := query()
	for _, raw := range []string{`{}`, `{"results":{}}`, `{"results":[]}`, fmt.Sprintf(`{"results":{"%s":{}}}`, q.Key), fmt.Sprintf(`{"results":{"%s":{},"%s":{}}}`, q.Key, q.Key), fmt.Sprintf(`{"results":{"%s":{"response":{"results":[]}}}} trailing`, q.Key)} {
		if out := parse([]byte(raw), []locations.GeoQuery{q}); len(out) != 1 || out[0].Status != "uncertain" {
			t.Fatal("Malformed result became known empty", raw, out)
		}
	}
	result := func(body string) []locations.GeoAnswer {
		return parse([]byte(fmt.Sprintf(`{"results":{"%s":{"response":{"results":%s}}}}`, q.Key, body)), []locations.GeoQuery{q})
	}
	if out := result(`[]`); out[0].Status != "no_match" {
		t.Fatal(out)
	}
	if out := result(`[{"formatted_address":"Approximate","location":{"lat":40,"lng":-75},"accuracy":0.6,"accuracy_type":"street_center","source":"Fixture","address_components":{"country":"US"}}]`); out[0].Status != "matched" || !out[0].Candidates[0].Partial {
		t.Fatal("Approximation hidden", out)
	}
	for _, coords := range []string{`{"lat":0,"lng":0}`, `{"lat":91,"lng":-75}`, `{"lat":40}`, `{"lat":1e999,"lng":1}`} {
		out := result(`[{"location":` + coords + `,"accuracy":1,"accuracy_type":"rooftop"}]`)
		if out[0].Status == "matched" {
			t.Fatal("Invalid coordinates accepted", out)
		}
	}
}
func TestProviderRejectionsAndNoRedirect(t *testing.T) {
	q := query()
	for _, status := range []int{401, 429, 500, 302} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			calls := 0
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				w.Header().Set("Location", "/other")
				w.Header().Set("Retry-After", "2")
				w.WriteHeader(status)
				w.Write([]byte("fixture-private-key must never be returned"))
			}))
			defer s.Close()
			c := &Client{BaseURL: s.URL}
			out := c.Lookup(context.Background(), locations.GeoConfig{Ready: true, Key: "fixture-private-key"}, []locations.GeoQuery{q})
			if calls != 1 || strings.Contains(out[0].Message, "fixture-private-key") {
				t.Fatal("Request repeated or key leaked", calls, out)
			}
			if status == 500 && out[0].Status != "uncertain" || status == 429 && out[0].RetryAfter == nil {
				t.Fatal(out)
			}
		})
	}
}
