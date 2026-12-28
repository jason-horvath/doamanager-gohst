package storage

import (
	"context"
	"encoding/json"
	"gohst/app/grid"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGridAdvisorBoundsAndTransport(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("Authorization") != "Bearer private-test-key" {
			t.Error("missing gateway authentication")
		}
		var p struct {
			Source      grid.Sheet `json:"source"`
			Destination grid.Sheet `json:"destination"`
		}
		if json.NewDecoder(r.Body).Decode(&p) != nil || len(p.Source.Rows) != 3 || len(p.Destination.Rows) != 3 {
			t.Error("sample bounds")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"mappings":[{"source":"Unit","destination":"Vendor ID","canonical":"unit_number","approved":true}],"aliases":[]}`))
	}))
	defer server.Close()
	a := &HTTPGridAdvisor{URL: server.URL, Key: "private-test-key"}
	src := grid.Sheet{Headers: []string{"Unit"}, Rows: [][]string{{"1"}, {"2"}, {"3"}, {"secret fourth row"}}}
	d := src
	v, e := a.Suggest(context.Background(), src, d)
	if e != nil || len(v.Mappings) != 1 || calls != 1 {
		t.Fatal(e)
	}
	if len(src.Rows) != 4 {
		t.Fatal("source sample mutated")
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, strings.Repeat("sensitive provider diagnostic", 3), 502)
	}))
	defer bad.Close()
	a.URL = bad.URL
	if _, e = a.Suggest(context.Background(), src, d); e == nil || strings.Contains(e.Error(), "sensitive") {
		t.Fatal("provider error leaked")
	}
}
