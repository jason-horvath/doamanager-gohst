package signal

import (
	"context"
	"encoding/json"
	"gohst/app/planner"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestSignalContract(t *testing.T) {
	quote := int64(10)
	input := planner.RankRequest{ProposalID: 1, ModelKey: "board-ranker-v1", Candidates: []planner.RankCandidate{{BillboardID: 5, AvailabilityID: &quote}}}
	valid := func() planner.RankResponse {
		return planner.RankResponse{ProposalID: 1, ModelKey: input.ModelKey, ModelVersion: "fixture-model", Ranked: []planner.Ranked{{BillboardID: 5, AvailabilityID: &quote, Rank: 1, Score: 2, DisplayScore: 100, ModelUsed: "fixture-model", Explanation: []planner.Contribution{{Feature: "zipMatch", Value: json.RawMessage(`true`), Direction: "positive"}}}}}
	}
	if e := Validate(input, valid()); e != nil {
		t.Fatal(e)
	}
	for _, alter := range []func(*planner.RankResponse){func(r *planner.RankResponse) { r.ProposalID = 2 }, func(r *planner.RankResponse) { r.Ranked[0].BillboardID = 99 }, func(r *planner.RankResponse) { r.Ranked[0].Rank = 2 }, func(r *planner.RankResponse) { r.Ranked[0].AvailabilityID = nil }, func(r *planner.RankResponse) { r.Ranked = append(r.Ranked, r.Ranked[0]) }, func(r *planner.RankResponse) { r.Ranked[0].Explanation[0].Value = json.RawMessage(`"bad"`) }, func(r *planner.RankResponse) { r.Ranked[0].DisplayScore = 101 }} {
		r := valid()
		alter(&r)
		if Validate(input, r) == nil {
			t.Fatal("invalid provider result accepted")
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.Write([]byte(`{"status":"ok","service":"doa-signal"}`))
			return
		}
		var body planner.RankRequest
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.ProposalID != 1 {
			t.Error("request contract")
		}
		json.NewEncoder(w).Encode(valid())
	}))
	defer server.Close()
	client := New(server.URL, "")
	if !client.Health(context.Background()) {
		t.Fatal("health")
	}
	if _, e := client.Rank(context.Background(), 1, input.Candidates); e != nil {
		t.Fatal(e)
	}
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, server.URL+"/rank/boards", 302) }))
	defer redirect.Close()
	if _, e := New(redirect.URL, "").Rank(context.Background(), 1, input.Candidates); e == nil {
		t.Fatal("provider redirect followed")
	}
}
func TestLiveSignal(t *testing.T) {
	url := os.Getenv("DOA_SIGNAL_LIVE_URL")
	if url == "" {
		t.Skip("explicit local Signal contract check")
	}
	client := New(url, "")
	if !client.Health(context.Background()) {
		t.Fatal("service health")
	}
	q := int64(123)
	f := map[string]*float64{}
	for _, key := range []string{"cpm", "impressions", "price4Week"} {
		v := 50.0
		f[key] = &v
	}
	response, e := client.Rank(context.Background(), 999999, []planner.RankCandidate{{BillboardID: 1, AvailabilityID: &q, Features: f}})
	if e != nil {
		t.Fatal(e)
	}
	t.Log("Actual model version:", response.ModelVersion, "model used:", response.Ranked[0].ModelUsed)
}
