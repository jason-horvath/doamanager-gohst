package storage

import (
	"context"
	"gohst/app/models"
	"io"
	"net/http"
	"strings"
	"testing"
)

type productionTransport func(*http.Request) (*http.Response, error)

func (f productionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestProductionBridgeBoundary(t *testing.T) {
	g := &ProductionBridge{URL: "https://printer-bridge.example.invalid/v1", Key: "test-only-private-key", PrinterID: 5939}
	if !g.Ready() || g.Accepts(1) {
		t.Fatal("printer scope")
	}
	calls := 0
	g.Client = &http.Client{Transport: productionTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "printer-bridge.example.invalid" || r.Header.Get("Authorization") != "Bearer test-only-private-key" || r.Header.Get("Idempotency-Key") != "native-order-1" || r.URL.Path != "/v1/orders" {
			t.Fatal("bridge request boundary")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"order_id":"PROVIDER-1"}`)), Header: http.Header{}}, nil
	})}
	id, e := g.Submit(context.Background(), models.ProductionOrder{Snapshot: models.ProductionSnapshot{PrinterID: 5939}}, "native-order-1")
	if e != nil || id != "PROVIDER-1" || calls != 1 {
		t.Fatal(e)
	}
	g.URL = "http://untrusted.example.invalid"
	if g.Ready() {
		t.Fatal("insecure provider configuration accepted")
	}
	g.URL = "https://user:password@printer-bridge.example.invalid"
	if g.Ready() {
		t.Fatal("embedded provider credentials accepted")
	}
}
