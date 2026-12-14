package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"strings"
	"testing"
)

type plannerGeminiFixture struct{ calls int }

func (g *plannerGeminiFixture) Configured() bool { return true }
func (g *plannerGeminiFixture) Rank(_ context.Context, r planner.GeminiRequest) planner.GeminiResult {
	g.calls++
	out := planner.GeminiResult{State: "ready", RequestedModel: "fixture-gemini", ModelVersion: "fixture-gemini-version", PromptVersion: planner.GeminiPromptVersion, RequestHash: planner.Hash(r), ShortlistCount: len(r.Candidates), Ranked: []planner.GeminiChoice{}, Attempts: []planner.GeminiAttempt{{Model: "fixture-gemini", Status: "ready", HTTPStatus: 200}}, TotalTokens: 150}
	for i := len(r.Candidates) - 1; i >= 0; i-- {
		out.Ranked = append(out.Ranked, planner.GeminiChoice{BoardID: r.Candidates[i].BoardID, Reason: "proximity"})
	}
	if r.Criteria.Objective == "fixture-invalid" {
		out.Ranked[0].BoardID = 99999999
	}
	return out
}
func verifyPlannerEngines(t *testing.T, db *sql.DB, a models.StaffProfile) {
	t.Helper()
	ctx := recordaudit.WithAccount(context.Background(), a)
	repo := NewPlanner(db)
	g := &plannerGeminiFixture{}
	svc := services.NewPlannerService(repo, plannerTestRanker{}, services.NewGeographyService(NewGeography(db))).WithGemini(g)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, e := db.Exec(q, args...); must(e) }
	run := func(engine, objective string) planner.Run {
		t.Helper()
		r, e := svc.Request(ctx, a, 101, planner.Request{RequestKey: fmt.Sprintf("advanced-fixture-%s-%s-command", engine, strings.ReplaceAll(objective, " ", "-")), Criteria: planner.Criteria{Engine: engine, Objective: objective, Budget: "1000.00", Periods: "1", Units: 3, AnchorMode: "auto", ZIPMode: "legacy", Strategy: "balanced"}})
		must(e)
		must(svc.ProcessOne(ctx))
		r, e = svc.Job(ctx, a, 101, r.ID)
		must(e)
		return r
	}
	dual := run("both", "valid")
	if dual.State != "ready" || dual.Summary.Gemini == nil || dual.Summary.Gemini.State != "ready" || dual.Summary.Gemini.Summary == nil || len(dual.Summary.Gemini.Summary.Recommended) != 3 || dual.Summary.ModelVersion != "fixture-trained" {
		t.Fatal(dual)
	}
	compared, e := svc.EngineComparison(ctx, a, 101, dual.ID, planner.ComparisonQuery{})
	must(e)
	if compared.Basis != "engines" || compared.Added == 0 || compared.After.Run.Summary.ModelVersion != "fixture-gemini-version" {
		t.Fatal(compared)
	}
	impact, e := svc.Coverage(ctx, a, 101, dual.ID, planner.CoverageQuery{Variant: "gemini"})
	must(e)
	if impact.Counts.Planned != 3 || impact.PlanTotals.TotalCost != dual.Summary.Gemini.Summary.TotalCost {
		t.Fatal("Gemini impact variant", impact)
	}
	cards, e := svc.Cards(ctx, a, 101, dual.ID, planner.CardQuery{Variant: "gemini", State: "recommended"})
	must(e)
	if len(cards.Items) != 3 || cards.Items[0].Ranked != nil || cards.Items[0].GeminiRank == nil {
		t.Fatal(cards)
	}
	valid := run("gemini", "valid")
	if valid.State != "ready" || valid.Summary.ModelVersion != "fixture-gemini-version" {
		t.Fatal(valid)
	}
	invalid := run("gemini", "fixture-invalid")
	if invalid.State != "failed" || !strings.Contains(invalid.Error, "ungrounded") {
		t.Fatal(invalid)
	}
	partial := run("both", "fixture-invalid")
	if partial.State != "ready" || partial.Summary.ModelVersion != "fixture-trained" || partial.Summary.Gemini.State != "failed" {
		t.Fatal(partial)
	}
	if _, e = svc.Cards(ctx, a, 101, partial.ID, planner.CardQuery{Variant: "gemini"}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Failed alternative advertised", e)
	}
	// A reclaimed request with an uncertain marker must never call the provider.
	queued, e := svc.Request(ctx, a, 101, planner.Request{RequestKey: "advanced-fixture-interrupted-command", Criteria: planner.Criteria{Engine: "gemini", Budget: "1000", Periods: "1", Units: 3, Strategy: "balanced"}})
	must(e)
	claimed, e := repo.Claim(ctx, "fixture-uncertain-call")
	must(e)
	var frozen planner.Snapshot
	must(json.Unmarshal(claimed.Payload, &frozen))
	must(planner.BuildFeatures(&frozen))
	frozen.Criteria.Engine = "solver"
	planner.Select(&frozen)
	frozen.Criteria.Engine = "gemini"
	_, e = repo.GeminiCall(ctx, claimed, planner.GeminiShortlist(frozen))
	must(e)
	exec(`UPDATE planner.runs SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, queued.ID)
	calls := g.calls
	must(svc.ProcessOne(ctx))
	interrupted, e := svc.Job(ctx, a, 101, queued.ID)
	must(e)
	if interrupted.State != "failed" || g.calls != calls {
		t.Fatal("Uncertain request repeated", interrupted, g.calls, calls)
	}
	// Complete demographic evidence, deterministic duplicates, fallback labels and stale capture.
	var audienceSnapshot int64
	must(db.QueryRow(`INSERT INTO grid_source.snapshots(digest,captured_at,metadata,counts)VALUES(repeat('a',64),clock_timestamp(),'{}','{}')RETURNING id`).Scan(&audienceSnapshot))
	exec(`INSERT INTO grid_source.import(singleton,snapshot_id)VALUES(true,$1)`, audienceSnapshot)
	put := func(table string, id int64, data any) {
		raw, e := json.Marshal(data)
		must(e)
		exec(`INSERT INTO grid_source.source(snapshot_id,source_table,source_id,data)VALUES($1,$2,$3,$4)`, audienceSnapshot, table, id, string(raw))
	}
	put("geopath_demo_category", 7, map[string]any{"id": 7, "title": "Fixture audience", "rowStatus": 1, "isCommon": 1, "demoNo": 1})
	for _, id := range []int64{1, 2} {
		put("billboard_tab_data", id, map[string]any{"id": id, "billboardId": 10001, "demoId": 7, "geopathRatingsBy": 1, "geopathRange": 1, "rowStatus": 1, "total": 60000 + id, "reach": 5000})
	}
	request := planner.Request{RequestKey: "advanced-fixture-audience-command", Criteria: planner.Criteria{Engine: "solver", Budget: "1000", Periods: "1", Units: 3, Strategy: "reach", DemographicID: 7, RequireDemographic: true, MinimumImpressions: 50000, MarketTargets: []planner.MarketTarget{{MarketID: 1, Percent: "100"}}, VendorCapPercent: "100"}}
	audience, e := svc.Request(ctx, a, 101, request)
	must(e)
	must(svc.ProcessOne(ctx))
	audience, e = svc.Job(ctx, a, 101, audience.ID)
	must(e)
	if audience.State != "ready" || audience.Summary.EligibleCount != 1 || audience.Summary.AudienceID != 7 || len(audience.Summary.Recommended) != 1 {
		t.Fatal(audience)
	}
	page, e := svc.Cards(ctx, a, 101, audience.ID, planner.CardQuery{State: "recommended"})
	must(e)
	if len(page.Items) != 1 || page.Items[0].Impressions == nil || *page.Items[0].Impressions != 60002 || page.Items[0].AudienceSource != "demographic" {
		t.Fatal(page)
	}
	// New complete source row changes the fresh input fingerprint, never frozen evidence.
	put("billboard_tab_data", 3, map[string]any{"id": 3, "billboardId": 10001, "demoId": 7, "geopathRatingsBy": 1, "geopathRange": 1, "rowStatus": 1, "total": 70000, "reach": 6000})
	_, e = svc.Apply(ctx, a, 101, audience.ID, planner.Command{RequestKey: "advanced-fixture-stale-audience-command", Fingerprint: audience.Fingerprint, Action: "synchronize", Reason: "Reject changed audience input", BoardIDs: []int64{10001}})
	if !errors.Is(e, services.ErrConflict) {
		t.Fatal("Changed audience capture accepted", e)
	}
	var persisted int
	must(db.QueryRow(`SELECT count(*) FROM record_audit.events WHERE relation='planner.provider_calls' AND requested_by=$1`, a.ID).Scan(&persisted))
	if persisted == 0 {
		t.Fatal("Provider attempt attribution absent")
	}
	t.Log("Verified Gemini-only, dual primary/alternative, invalid-provider handling, uncertain-call non-repetition, demographic provenance, strict matching and stale source rejection")
}
