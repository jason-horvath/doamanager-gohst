package signal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/planner"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var ErrUnavailable = errors.New("DOA Signal is unavailable; retry this run or explicitly choose Solver only")
var ErrContract = errors.New("DOA Signal returned an invalid or incomplete ranking; no plan was applied")

type Client struct {
	url   string
	model string
	http  *http.Client
}

func New(base, model string) *Client {
	u, e := url.Parse(strings.TrimRight(base, "/"))
	if e != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		base = ""
	}
	if model == "" {
		model = "board-ranker-v1"
	}
	return &Client{strings.TrimRight(base, "/"), model, &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (c *Client) Configured() bool { return c != nil && c.url != "" }
func (c *Client) Health(ctx context.Context) bool {
	if !c.Configured() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	r, _ := http.NewRequestWithContext(ctx, "GET", c.url+"/health", nil)
	p, e := c.http.Do(r)
	if e != nil {
		return false
	}
	defer p.Body.Close()
	var health struct {
		Status  string `json:"status"`
		Service string `json:"service"`
	}
	return p.StatusCode == 200 && json.NewDecoder(io.LimitReader(p.Body, 4096)).Decode(&health) == nil && health.Status == "ok" && health.Service == "doa-signal"
}
func (c *Client) Rank(ctx context.Context, id int64, candidates []planner.RankCandidate) (planner.RankResponse, error) {
	out := planner.RankResponse{}
	if !c.Configured() {
		return out, ErrUnavailable
	}
	input := planner.RankRequest{ProposalID: id, ModelKey: c.model, Candidates: candidates}
	raw, e := json.Marshal(input)
	if e != nil {
		return out, ErrContract
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.url+"/rank/boards", bytes.NewReader(raw))
	if e != nil {
		return out, ErrUnavailable
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	p, e := c.http.Do(r)
	if e != nil {
		return out, ErrUnavailable
	}
	defer p.Body.Close()
	if p.StatusCode != 200 {
		return out, ErrUnavailable
	}
	data, e := io.ReadAll(io.LimitReader(p.Body, (8<<20)+1))
	if e != nil || len(data) > 8<<20 {
		return out, ErrContract
	}
	if json.Unmarshal(data, &out) != nil {
		return out, ErrContract
	}
	if e = Validate(input, out); e != nil {
		return planner.RankResponse{}, e
	}
	return out, nil
}
func Validate(input planner.RankRequest, out planner.RankResponse) error {
	if out.ProposalID != input.ProposalID || out.ModelKey != input.ModelKey || out.ModelVersion == "" || len(out.ModelVersion) > 180 || len(out.Ranked) != len(input.Candidates) {
		return ErrContract
	}
	allowed := map[int64]*int64{}
	for _, b := range input.Candidates {
		if b.BillboardID <= 0 {
			return ErrContract
		}
		if _, ok := allowed[b.BillboardID]; ok {
			return ErrContract
		}
		allowed[b.BillboardID] = b.AvailabilityID
	}
	seen := map[int64]bool{}
	ranks := map[int]bool{}
	for _, r := range out.Ranked {
		expected, ok := allowed[r.BillboardID]
		if !ok || seen[r.BillboardID] || r.Rank < 1 || r.Rank > len(input.Candidates) || ranks[r.Rank] || !finite(r.Score) || !finite(r.DisplayScore) || r.DisplayScore < 0 || r.DisplayScore > 100 || (r.ModelUsed != out.ModelVersion && !(r.ModelUsed == "deterministic-fallback" && out.ModelVersion == "fallback-v0")) || r.ModelUsed == "" || len(r.ModelUsed) > 180 || len(r.Explanation) > 100 || len(r.ExplanationSummary) > 4000 {
			return ErrContract
		}
		if (expected == nil) != (r.AvailabilityID == nil) || expected != nil && *expected != *r.AvailabilityID {
			return ErrContract
		}
		seen[r.BillboardID] = true
		ranks[r.Rank] = true
		for _, x := range r.Explanation {
			if !finite(x.Effect) || !validValue(x.Value) || len(x.Feature) > 150 || len(x.Label) > 500 || !one(x.Direction, "positive", "negative", "neutral") {
				return ErrContract
			}
		}
	}
	// Python-selected lists are advisory. Validate references, but Go selects the
	// final set under exact budget, vendor, market and spacing constraints.
	selected := map[int64]bool{}
	for _, r := range out.Selected {
		if !seen[r.BillboardID] || selected[r.BillboardID] {
			return ErrContract
		}
		selected[r.BillboardID] = true
	}
	return nil
}
func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func one(v string, allowed ...string) bool {
	for _, x := range allowed {
		if x == v {
			return true
		}
	}
	return false
}
func (c *Client) String() string { return fmt.Sprintf("DOA Signal (%s)", c.model) }

func validValue(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return false
	}
	switch v := value.(type) {
	case nil, bool:
		return true
	case float64:
		return finite(v)
	default:
		return false
	}
}
