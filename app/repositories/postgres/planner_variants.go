package postgres

import (
	"context"
	"database/sql"
	"gohst/app/models"
	"gohst/app/planner"
	"gohst/app/services"
	"time"
)

func plannerVariantAvailable(j planner.Run, variant string) bool {
	return variant != "gemini" || j.Criteria.Engine == "both" && j.Summary.Gemini != nil && j.Summary.Gemini.State == "ready" && j.Summary.Gemini.Summary != nil
}
func plannerVariantCard(b *planner.Candidate, variant string) {
	if variant != "gemini" {
		return
	}
	b.Recommended = b.GeminiRecommended
	b.AllocatedTier = b.GeminiAllocatedTier
	b.Ranked = nil
	b.PriorityRank = 0
	if b.GeminiRank != nil {
		b.PriorityRank = b.GeminiRank.Rank
	}
}
func (r *Planner) EngineComparison(ctx context.Context, a models.StaffProfile, c, id int64, q planner.ComparisonQuery) (planner.Comparison, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	tx, e := beginTrackedTx(ctx, r.db, &sql.TxOptions{Isolation: sql.LevelRepeatableRead}, a, "planner.EngineComparison")
	if e != nil {
		return planner.Comparison{}, e
	}
	defer tx.Rollback()
	if _, e = mediaAccess(ctx, tx, a, c, false); e != nil {
		return planner.Comparison{}, e
	}
	job, e := plannerRunSummary(ctx, tx, c, id)
	if e != nil {
		return planner.Comparison{}, e
	}
	if job.State != "ready" || !plannerVariantAvailable(job, "gemini") {
		return planner.Comparison{}, services.ErrConflict
	}
	left, e := plannerReviewBoards(ctx, tx, id, job.Summary.Recommended, false)
	if e != nil {
		return planner.Comparison{}, e
	}
	right, e := plannerReviewBoards(ctx, tx, id, job.Summary.Gemini.Summary.Recommended, false)
	if e != nil {
		return planner.Comparison{}, e
	}
	alternative := job
	alternative.Criteria.Engine = "gemini"
	alternative.Summary = *job.Summary.Gemini.Summary
	job.Criteria.Engine = "signal"
	job.Summary.Gemini = nil
	q.Basis = "engines"
	out := planner.Compare(job, alternative, left, right, q)
	out.Warnings = append(out.Warnings, "Signal is the primary plan; Gemini is a separate Go-constrained alternative from the same frozen input. Comparing or checking an alternative never applies Media changes.")
	return out, nil
}
