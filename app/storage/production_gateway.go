package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ProductionBridge is an opt-in, server-configured integration boundary. It is
// not the deprecated Circle credentials/URL format and never takes browser URLs.
type ProductionBridge struct {
	URL, Key  string
	PrinterID int64
	Client    *http.Client
}

func (g *ProductionBridge) Ready() bool {
	u, e := url.Parse(g.URL)
	return e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && g.Key != "" && g.PrinterID > 0
}
func (g *ProductionBridge) Accepts(id int64) bool { return g.Ready() && g.PrinterID == id }
func (g *ProductionBridge) request(ctx context.Context, method, path, key string, data any, out any) error {
	if !g.Ready() {
		return errors.New("production bridge unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	var body io.Reader
	if data != nil {
		raw, e := json.Marshal(data)
		if e != nil {
			return e
		}
		body = bytes.NewReader(raw)
	}
	r, e := http.NewRequestWithContext(ctx, method, strings.TrimRight(g.URL, "/")+path, body)
	if e != nil {
		return e
	}
	r.Header.Set("Authorization", "Bearer "+g.Key)
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Content-Type", "application/json")
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	client := http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if g.Client != nil {
		client = *g.Client
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	response, e := client.Do(r)
	if e != nil {
		return errors.New("production provider request interrupted")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("production provider returned status %d", response.StatusCode)
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, (2<<20)+1))
	decoder.DisallowUnknownFields()
	if e = decoder.Decode(out); e != nil {
		return errors.New("production provider returned an invalid response")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("production provider returned trailing data")
	}
	return nil
}
func (g *ProductionBridge) Submit(ctx context.Context, o models.ProductionOrder, key string) (string, error) {
	if !g.Accepts(o.Snapshot.PrinterID) {
		return "", errors.New("printer is not configured for this bridge")
	}
	var response struct {
		OrderID string `json:"order_id"`
	}
	e := g.request(ctx, "POST", "/orders", key, struct {
		ID       int64           `json:"id"`
		Digest   string          `json:"digest"`
		Snapshot json.RawMessage `json:"snapshot"`
	}{o.ID, o.Digest, o.CapturedJSON()}, &response)
	return response.OrderID, e
}
func (g *ProductionBridge) Updates(ctx context.Context, o models.ProductionOrder) (models.ProductionReport, error) {
	var r models.ProductionReport
	if !g.Accepts(o.Snapshot.PrinterID) {
		return r, errors.New("printer is not configured for this bridge")
	}
	e := g.request(ctx, "GET", "/orders/"+url.PathEscape(o.ProviderID)+"/status?native_id="+strconv.FormatInt(o.ID, 10), "", nil, &r)
	return r, e
}
