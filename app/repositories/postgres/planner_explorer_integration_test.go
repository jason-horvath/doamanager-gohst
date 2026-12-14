package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lib/pq"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/recordaudit"
	"gohst/app/services"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func verifyPlannerExplorer(t *testing.T, db *sql.DB, a models.StaffProfile) {
	t.Helper()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	ctx := recordaudit.WithAccount(context.Background(), a)
	svc := services.NewPlannerService(NewPlanner(db), plannerTestRanker{}, services.NewGeographyService(NewGeography(db)))
	var source int64
	must(db.QueryRow(`SELECT snapshot_id FROM legacy.current_snapshot`).Scan(&source))
	input := planner.Snapshot{QuotePolicyVersion: planner.QuotePolicyVersion, SourceID: source, Criteria: planner.Criteria{Engine: "both", Objective: "Explorer fixture", ZIPs: []string{"00101", "00102"}, Units: 250}}
	cards := []planner.Candidate{}
	for i := 0; i < 2000; i++ {
		value := int64(0)
		agency, client := value, value
		if i%3 == 0 {
			agency = 2
		}
		if i%4 == 0 {
			client = 1
		}
		impressions, distance, cpm := float64(i*100), float64(i%20), float64(i%12)
		b := planner.Candidate{Board: models.MediaBoard{ID: int64(82000 + i), Number: fmt.Sprintf("EX-%04d", i), Name: fmt.Sprintf("Location %04d", 2000-i), VendorID: int64(1 + i%2), Vendor: fmt.Sprintf("Vendor %d", i%2), MarketID: int64(777 + i%2), Market: fmt.Sprintf("Market %d", i%2), ZIP: "00101", ImageID: 30001, Active: true, Found: true}, Current: i%5 == 0, Eligible: i%10 != 9, PreviousAgency: &agency, PreviousClient: &client, Impressions: &impressions, Distance: &distance, CPM: &cpm, TotalCost: fmt.Sprintf("%d.00", 100+i%10), ZIPMatchVersion: 1, Features: map[string]*float64{}, PriorityRank: i + 1}
		for f := 0; f < 50; f++ {
			v := float64(f)
			b.Features[fmt.Sprintf("fixture_%d", f)] = &v
		}
		if i%37 != 0 {
			lat, lon := 40.0+float64(i%50)*0.001, -75.0+float64(i%40)*0.001
			b.Board.Latitude = &lat
			b.Board.Longitude = &lon
		}
		if i == 100 || i == 101 {
			b.Board.Number = "DUPLICATE"
		}
		b.Ranked = &planner.Ranked{Explanation: []planner.Contribution{}, Rank: i + 1, Score: float64(i % 100)}
		b.GeminiRank = &planner.GeminiRank{Rank: 2000 - i, Reason: "fixture"}
		b.Recommended = b.Eligible && i%4 == 0
		b.GeminiRecommended = b.Eligible && i%3 == 0
		if b.Eligible && i%2 == 0 {
			b.AllocatedTier = "Core"
			if i%4 == 2 {
				b.AllocatedTier = "apex"
			}
		}
		if b.Eligible && i%3 == 0 {
			b.GeminiAllocatedTier = "Reach"
		}
		if i%13 == 0 {
			b.CPM = nil
			b.Ranked = nil
		}
		if i%11 == 0 {
			b.Distance = nil
			b.GeminiRank = nil
		}
		if i%9 == 0 {
			b.Impressions = nil
		}
		if i%17 == 0 {
			b.PreviousAgency = nil
			b.PreviousClient = nil
		}
		switch i % 4 {
		case 0:
			b.ZIPClass = "inside"
			b.MatchedZIPs = []string{"00101"}
		case 1:
			b.ZIPClass = "border"
			b.MatchedZIPs = []string{"00101", "00102"}
		case 2:
			b.ZIPClass = "outside"
		}
		if i%7 == 0 {
			b.ZIPMatchVersion = 0
			b.MatchedZIPs = nil
		}
		if i%5 == 0 {
			input.Current = append(input.Current, planner.Entry{ID: int64(i + 1), UnitID: b.Board.ID, Status: 1})
		}
		if i%5 == 1 || i%10 == 0 {
			input.Current = append(input.Current, planner.Entry{ID: int64(3000 + i), UnitID: b.Board.ID, Status: 2})
		}
		cards = append(cards, b)
	}
	input.Fingerprint = planner.Hash(input)
	summary := planner.Summary{Engine: "both", CandidateCount: 2000, EligibleCount: 1800, Recommended: []int64{82000}, Gemini: &planner.GeminiResult{State: "ready", Summary: &planner.Summary{Engine: "gemini", Recommended: []int64{82003}}}}
	body, _ := json.Marshal(input)
	criteria, _ := json.Marshal(input.Criteria)
	result, _ := json.Marshal(summary)
	var run int64
	must(db.QueryRow(`INSERT INTO planner.runs(campaign_id,actor_id,auth_version,request_key,request_hash,criteria,payload,fingerprint,state,summary,finished_at)VALUES(102,$1,$2,'explorer-fixture-run',repeat('a',64),$3,$4,$5,'running',$6,NULL)RETURNING id`, a.ID, a.AuthVersion, string(criteria), string(body), input.Fingerprint, string(result)).Scan(&run))
	tx, e := db.Begin()
	must(e)
	statement, e := tx.Prepare(pq.CopyInSchema("planner", "cards", "run_id", "board_id", "market_id", "vendor_id", "rank", "score", "eligible", "recommended", "current", "data"))
	must(e)
	for i, b := range cards {
		raw, _ := json.Marshal(b)
		var score any
		if b.Ranked != nil {
			score = b.Ranked.Score
		}
		_, e = statement.Exec(run, b.Board.ID, b.Board.MarketID, b.Board.VendorID, i+1, score, b.Eligible, b.Recommended, b.Current, string(raw))
		must(e)
	}
	_, e = statement.Exec()
	must(e)
	must(statement.Close())
	must(tx.Commit())
	_, e = db.Exec(`UPDATE planner.runs SET state='ready',finished_at=clock_timestamp() WHERE id=$1`, run)
	must(e)
	get := func(q planner.CardQuery) planner.Cards {
		t.Helper()
		v, e := svc.Cards(ctx, a, 102, run, q)
		if e != nil {
			t.Fatalf("Card query %+v: %v", q, e)
		}
		return v
	}
	all := get(planner.CardQuery{})
	if all.Total != 2000 || all.RunTotal != 2000 || len(all.Items) != 40 || all.ZIPMatchUnknown != 286 {
		t.Fatal("Full candidate scope", all.Total, all.RunTotal, all.ZIPMatchUnknown)
	}
	_, e = svc.SaveReview(ctx, a, 102, run, planner.ReviewCommand{RequestKey: "explorer-fixture-initial-checks", Fingerprint: input.Fingerprint, BoardIDs: []int64{82000, 82001, 82002}})
	must(e)
	for state, total := range map[string]int{"checked": 3, "overlap": 1, "current": 400, "candidate_only": 1598, "unused": 400, "eligible": 1800} {
		if v := get(planner.CardQuery{State: state}); v.Total != total {
			t.Fatal(state, v.Total, total)
		}
	}
	// Independent history, ZIP evidence and tier axes compose without changing facets.
	for _, test := range []struct {
		q     planner.CardQuery
		match func(planner.Candidate) bool
	}{
		{planner.CardQuery{History: "both"}, func(b planner.Candidate) bool {
			return b.PreviousAgency != nil && *b.PreviousAgency > 0 && b.PreviousClient != nil && *b.PreviousClient > 0
		}},
		{planner.CardQuery{History: "none"}, func(b planner.Candidate) bool {
			return b.PreviousAgency != nil && *b.PreviousAgency == 0 && b.PreviousClient != nil && *b.PreviousClient == 0
		}},
		{planner.CardQuery{History: "unknown"}, func(b planner.Candidate) bool { return b.PreviousAgency == nil || b.PreviousClient == nil }},
		{planner.CardQuery{ZIP: "zip:00102", Tier: "none"}, func(b planner.Candidate) bool {
			return b.ZIPMatchVersion == 1 && b.ZIPClass == "border" && b.AllocatedTier == ""
		}},
		{planner.CardQuery{ZIP: "inside", Tier: "tier:Core"}, func(b planner.Candidate) bool { return b.ZIPClass == "inside" && b.AllocatedTier == "Core" }},
		{planner.CardQuery{State: "eligible", History: "client", ZIP: "inside", Tier: "tier:Core"}, func(b planner.Candidate) bool {
			return b.Eligible && b.PreviousClient != nil && *b.PreviousClient > 0 && b.ZIPClass == "inside" && b.AllocatedTier == "Core"
		}},
	} {
		want := 0
		for _, b := range cards {
			if test.match(b) {
				want++
			}
		}
		v := get(test.q)
		if v.Total != want || v.RunTotal != 2000 || len(v.ZIPs) != 2 || len(v.Tiers) != 2 {
			t.Fatal("Composed filters/facets", test.q, v.Total, want)
		}
	}
	if v := get(planner.CardQuery{Variant: "gemini", Tier: "tier:Reach"}); v.Total != 600 || len(v.Tiers) != 1 || v.Tiers[0].Value != "tier:Reach" {
		t.Fatal("Variant tier", v.Total, v.Tiers)
	}
	// Compare SQL ordering with an independent numeric/text oracle, including nulls and ties.
	for _, key := range []string{"rank", "score", "cost", "cpm", "impressions", "distance", "unit", "market", "location", "vendor", "tier"} {
		for _, direction := range []string{"asc", "desc"} {
			expected := append([]planner.Candidate{}, cards...)
			numeric := func(b planner.Candidate) *float64 {
				switch key {
				case "rank":
					v := float64(b.Board.ID - 82000 + 1)
					return &v
				case "score":
					if b.Ranked != nil {
						return &b.Ranked.Score
					}
				case "cost":
					v, _ := strconv.ParseFloat(b.TotalCost, 64)
					return &v
				case "cpm":
					return b.CPM
				case "impressions":
					return b.Impressions
				case "distance":
					return b.Distance
				}
				return nil
			}
			text := func(b planner.Candidate) string {
				switch key {
				case "unit":
					return b.Board.Number
				case "market":
					return b.Board.Market
				case "location":
					return b.Board.Name
				case "vendor":
					return b.Board.Vendor
				case "tier":
					return b.AllocatedTier
				}
				return ""
			}
			sort.Slice(expected, func(i, j int) bool {
				a, b := expected[i], expected[j]
				if strings.Contains("|rank|score|cost|cpm|impressions|distance|", "|"+key+"|") {
					x, y := numeric(a), numeric(b)
					if x == nil && y != nil {
						return false
					}
					if x != nil && y == nil {
						return true
					}
					if x != nil && y != nil && *x != *y {
						if direction == "asc" {
							return *x < *y
						}
						return *x > *y
					}
				} else {
					x, y := strings.ToLower(text(a)), strings.ToLower(text(b))
					if key == "tier" {
						if x == "" && y != "" {
							return false
						}
						if x != "" && y == "" {
							return true
						}
					}
					if x != y {
						if direction == "asc" {
							return strings.ToLower(x) < strings.ToLower(y)
						}
						return strings.ToLower(x) > strings.ToLower(y)
					}
				}
				return a.Board.ID < b.Board.ID
			})
			got := get(planner.CardQuery{Sort: key, Direction: direction})
			for i, b := range got.Items {
				if b.Board.ID != expected[i].Board.ID {
					t.Fatal("Sort mismatch", key, direction, i, b.Board.ID, expected[i].Board.ID)
				}
			}
		}
	}
	if v := get(planner.CardQuery{Variant: "gemini", Sort: "score"}); v.Items[0].Board.ID != 83999 || v.SortNote == "" {
		t.Fatal("Gemini score proxy", v.Items[0].Board.ID)
	}
	var before string
	count := func() string {
		var v string
		must(db.QueryRow(`SELECT jsonb_build_array((SELECT count(*)FROM planner.reviews),(SELECT count(*)FROM planner.provider_calls),(SELECT count(*)FROM record_audit.events))::text`).Scan(&v))
		return v
	}
	before = count()
	started := time.Now()
	for page := 1; page <= 3; page++ {
		v := get(planner.CardQuery{Page: page, Sort: "cost", ZIP: "inside", History: "either"})
		if v.Total == 0 {
			t.Fatal("Empty benchmark")
		}
	}
	t.Logf("Three bounded 2,000-card filtered pages including counts/facets: %s", time.Since(started))
	if count() != before {
		t.Fatal("Card inspection wrote records")
	}
	old := int64(0)
	if _, e = svc.Cards(ctx, a, 102, run, planner.CardQuery{State: "checked", ReviewRevision: &old}); !errors.Is(e, services.ErrConflict) {
		t.Fatal("Stale checked pages accepted", e)
	}
	b := models.StaffProfile{Role: "admin"}
	must(db.QueryRow(`SELECT id,auth_version FROM users WHERE email='other-review@example.invalid'`).Scan(&b.ID, &b.AuthVersion))
	v, e := svc.Cards(recordaudit.WithAccount(context.Background(), b), b, 102, run, planner.CardQuery{State: "checked"})
	must(e)
	if v.Total != 0 || v.ReviewRevision != 0 {
		t.Fatal("Private checks leaked")
	}
	if _, e = svc.Cards(ctx, a, 101, run, planner.CardQuery{}); !errors.Is(e, services.ErrNotFound) {
		t.Fatal("Foreign campaign", e)
	}
	if _, e = svc.Cards(ctx, models.StaffProfile{ID: a.ID, Role: "vendor"}, 102, run, planner.CardQuery{}); !errors.Is(e, services.ErrForbidden) {
		t.Fatal("Vendor access", e)
	}
	// Leave this ready run available to the disposable production browser suite.
	verifyPlannerMapWorkbench(t, db, a, run)
	t.Log("Verified 2,000-card full/faceted scope, checked/overlap/Unused precedence, independent history/ZIP/tier filters, all eleven reversible null-last sorts, Gemini rank proxy, private review revisions and no read writes")
}
