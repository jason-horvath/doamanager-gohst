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
	"time"
)

func verifyPlannerMapWorkbench(t *testing.T, db *sql.DB, a models.StaffProfile, run int64) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx := recordaudit.WithAccount(context.Background(), a)
	svc := services.NewPlannerService(NewPlanner(db), plannerTestRanker{}, services.NewGeographyService(NewGeography(db)))
	count := func() string {
		var value string
		must(db.QueryRow(`SELECT jsonb_build_array((SELECT count(*) FROM planner.reviews),(SELECT count(*) FROM planner.provider_calls),(SELECT count(*) FROM campaign_media.entries),(SELECT count(*) FROM record_audit.events))::text`).Scan(&value))
		return value
	}
	before := count()
	start := time.Now()
	m, e := svc.MapWorkbench(ctx, a, 102, run, "primary")
	must(e)
	elapsed := time.Since(start)
	if m.CandidateTotal != 2000 || m.ContextTotal != 0 || len(m.Boards) != 2000 || m.Unmapped == 2000 {
		t.Fatal("Map scalar projection counts", m.CandidateTotal, m.ContextTotal, m.Unmapped)
	}
	wire, _ := json.Marshal(m)
	if strings.Contains(string(wire), "fixture_49") || strings.Contains(string(wire), "explanation") || strings.Contains(string(wire), "quote") {
		t.Fatal("Full scored payload leaked into map")
	}
	var oldBytes int
	must(db.QueryRow(`SELECT octet_length(jsonb_agg(data)::text) FROM planner.cards WHERE run_id=$1`, run).Scan(&oldBytes))
	if len(wire) >= oldBytes {
		t.Fatal("Compact map was not smaller", len(wire), oldBytes)
	}
	t.Logf("2,000-board compact map service: %s; JSON bytes %d versus prior full-card array %d", elapsed, len(wire), oldBytes)
	var ids planner.Cards
	ids, e = svc.Cards(ctx, a, 102, run, planner.CardQuery{IncludeIDs: true, ZIP: "inside", History: "either"})
	must(e)
	if len(ids.MatchingIDs) != ids.Total || ids.Total <= 40 {
		t.Fatal("Map matches were page-truncated", ids.Total, len(ids.MatchingIDs))
	}
	focused, e := svc.Cards(ctx, a, 102, run, planner.CardQuery{IncludeIDs: true, FocusID: 82101})
	must(e)
	if focused.Total != 1 || len(focused.Items) != 1 || focused.Items[0].Board.ID != 82101 {
		t.Fatal("Exact identity focus failed")
	}
	if count() != before {
		t.Fatal("Map and matching reads mutated business records")
	}
	// Persist all map controls through the existing actor/revision/audit contract.
	review, e := svc.Review(ctx, a, 102, run)
	must(e)
	view := review.View
	view.FocusID = 82101
	view.Map = &planner.MapPreferences{Scope: "filtered", Layers: []string{"candidate", "active"}, Anchors: true, Rings: true, Selection: "replace", Eligibility: "eligible", History: true}
	receipt, e := svc.SaveReview(ctx, a, 102, run, planner.ReviewCommand{RequestKey: "map-workbench-fixture-save-view", Fingerprint: review.Fingerprint, Revision: review.Revision, BoardIDs: []int64{82000}, View: view})
	must(e)
	restored, e := svc.Review(ctx, a, 102, run)
	must(e)
	if restored.Revision != receipt.Revision || restored.View.Map == nil || restored.View.Map.Selection != "replace" || restored.View.FocusID != 82101 {
		t.Fatal("Map review preferences lost", restored.View)
	}
	// Tiny dateline run with frozen baseline-only context and duplicate unit labels.
	var raw []byte
	must(db.QueryRow(`SELECT payload FROM planner.runs WHERE id=$1`, run).Scan(&raw))
	var input planner.Snapshot
	must(json.Unmarshal(raw, &input))
	input.Criteria.Objective = "Map workbench dateline fixture"
	input.Criteria.Engine = "solver"
	input.Criteria.RadiusMiles = 1
	input.Current = []planner.Entry{{ID: 5001, UnitID: 99001, Status: 1}, {ID: 5002, UnitID: 99002, Status: 2}, {ID: 5003, UnitID: 99002, Status: 1}, {ID: 5004, UnitID: 99003, Status: 2}}
	input.BaselineVersion = 1
	lat, lon := 10.0, -179.99
	input.BaselineBoards = []planner.BaselineBoard{{Board: models.MediaBoard{ID: 99001, Number: "Context one", Latitude: &lat, Longitude: &lon, Found: true}}, {Board: models.MediaBoard{ID: 99002, Number: "Context duplicate status", Latitude: &lat, Longitude: &lon, Found: true}}, {Board: models.MediaBoard{ID: 99003, Number: "Context without coordinates"}}}
	input.Anchors = []planner.Anchor{{ID: 1, Kind: "location", Name: "Dateline anchor", Latitude: 10, Longitude: 179.99}}
	input.Fingerprint = ""
	input.Fingerprint = planner.Hash(input)
	body, _ := json.Marshal(input)
	criteria, _ := json.Marshal(input.Criteria)
	tinySummary, _ := json.Marshal(planner.Summary{Engine: "solver", CandidateCount: 3, EligibleCount: 2, Recommended: []int64{99100}, TotalCost: "100.00", Warnings: []string{}, ModelVersion: "map-fixture"})
	var other int64
	must(db.QueryRow(`INSERT INTO planner.runs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,payload,fingerprint,state,summary)VALUES(102,$1,$2,'map-workbench-dateline-run',repeat('b',64),$3,$4,$5,'running',$6)RETURNING id`, a.ID, a.AuthVersion, string(criteria), string(body), input.Fingerprint, string(tinySummary)).Scan(&other))
	for i := 0; i < 3; i++ {
		x := 179.99
		if i > 0 {
			x = -179.99
		}
		bid := int64(99100 + i)
		rank := i + 1
		b := planner.Candidate{Board: models.MediaBoard{ID: bid, Number: "DUPLICATE", Name: fmt.Sprintf("Dateline board %d", i), Latitude: &lat, Longitude: &x, Vendor: "Map vendor", Market: "Dateline"}, Eligible: i != 2, TotalCost: "100.00", PriorityRank: rank, Recommended: i == 0, Quote: models.MediaQuote{Rate: "100", Spots: 1}, Features: map[string]*float64{}}
		data, _ := json.Marshal(b)
		_, e = db.Exec(`INSERT INTO planner.cards(run_id,board_id,market_id,vendor_id,rank,eligible,recommended,current,data)VALUES($1,$2,777,1,$3,$4,$5,false,$6)`, other, bid, rank, b.Eligible, b.Recommended, string(data))
		must(e)
	}
	_, e = db.Exec(`UPDATE planner.runs SET state='ready',finished_at=clock_timestamp() WHERE id=$1`, other)
	must(e)
	point, e := svc.MapWorkbench(ctx, a, 102, other, "primary")
	must(e)
	if point.CandidateTotal != 3 || point.ContextTotal != 3 || point.Unmapped != 1 || len(point.Boards) != 6 {
		t.Fatal("Frozen context counts", point)
	}
	for _, b := range point.Boards {
		if b.ID == 99002 && (!b.Current || b.Unused || len(b.EntryIDs) != 2) {
			t.Fatal("Active baseline precedence lost", b)
		}
		if !b.Candidate && b.Eligible {
			t.Fatal("Context became selectable", b)
		}
	}
	if _, e = svc.MapWorkbench(ctx, a, 101, other, "primary"); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Foreign run accepted", e)
	}
	if _, e = svc.MapWorkbench(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 102, other, "primary"); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor map access", e)
	}
	if _, e = svc.MapWorkbench(ctx, a, 102, other, "gemini"); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Unavailable alternative", e)
	}
	// Create an archived empty map context with the same frozen metadata; no historical row is rewritten.
	var archivedID int64
	must(db.QueryRow(`INSERT INTO planner.runs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,payload,fingerprint,state,summary,is_deleted)VALUES(102,$1,$2,'map-workbench-archived-context',repeat('c',64),$3,$4,$5,'ready','{"engine":"solver"}',true)RETURNING id`, a.ID, a.AuthVersion, string(criteria), string(body), input.Fingerprint).Scan(&archivedID))
	archived, e := svc.MapWorkbench(ctx, a, 102, archivedID, "primary")
	must(e)
	if archived.ContextTotal != 3 {
		t.Fatal("Archived evidence lost")
	}
	_, e = svc.SaveReview(ctx, a, 102, archivedID, planner.ReviewCommand{RequestKey: "map-workbench-archive-write-denied", Fingerprint: input.Fingerprint, View: restored.View})
	if !errors.Is(e, services.ErrConflict) {
		t.Fatal("Archived map review changed", e)
	}

	t.Log("Verified compact map privacy/counts, all-page matching IDs, exact duplicate-label focus, saved map preferences, baseline context/deduplication, missing coordinates, foreign/role/variant access and archived read-only evidence")
}
