package services

import (
	"context"
	"gohst/app/planner"
	"time"
)

func (s *PlannerService) finishRankedRun(ctx context.Context, j planner.Run, input planner.Snapshot, summary planner.Summary) error {
	engine := input.Criteria.Engine
	if engine == "gemini" || engine == "both" {
		request := planner.GeminiShortlist(input)
		result := planner.GeminiResult{State: "skipped", Error: "No eligible candidates; Gemini was not called.", PromptVersion: planner.GeminiPromptVersion, ShortlistCount: len(request.Candidates), Ranked: []planner.GeminiChoice{}, Attempts: []planner.GeminiAttempt{}}
		if len(request.Candidates) > 0 {
			cached, e := s.repo.GeminiCall(ctx, j, request)
			if e != nil {
				return s.repo.Finish(ctx, j, summary, nil, "A prior Gemini call has an uncertain result or could not be recorded. Create an explicit retry after reviewing the run history.")
			}
			if cached != nil {
				result = *cached
			} else {
				if s.gemini == nil {
					result.State = "failed"
					result.Error = "Gemini is no longer configured."
					result.RequestHash = planner.Hash(request)
				} else {
					result = s.gemini.Rank(ctx, request)
				}
				if result.State != "ready" && result.State != "failed" {
					result.State = "failed"
					result.Error = "Gemini returned an invalid result state."
				}
				if result.State == "ready" && (planner.ValidateGemini(request, result.Ranked) != nil || result.RequestHash != planner.Hash(request)) {
					result.State = "failed"
					result.Error = "Gemini returned an incomplete or ungrounded ranking."
				}
				persist, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				e = s.repo.FinishGeminiCall(persist, j, result)
				cancel()
				if e != nil {
					return e
				}
			}
			if result.State == "ready" && planner.ValidateGemini(request, result.Ranked) != nil {
				result.State = "failed"
				result.Error = "Stored Gemini ranking does not match the closed shortlist."
			}
		}
		summary.Gemini = &result
		if result.State == "failed" {
			if engine == "gemini" {
				failed := planner.Summary{Engine: "gemini", FeatureSchema: planner.FeatureSchema, TotalCost: "0.00", Recommended: []int64{}, Warnings: summary.Warnings, CandidateCount: summary.CandidateCount, EligibleCount: summary.EligibleCount, Unfilled: input.Criteria.Units, Gemini: &result}
				return s.repo.Finish(ctx, j, failed, nil, result.Error)
			}
			summary.Warnings = append(summary.Warnings, "Gemini comparison is unavailable: "+result.Error+" The primary Signal plan is retained; no Gemini allocation was substituted.")
		} else {
			byID := map[int64]*planner.GeminiRank{}
			for i, r := range result.Ranked {
				byID[r.BoardID] = &planner.GeminiRank{Rank: i + 1, Reason: r.Reason}
			}
			for i := range input.Candidates {
				input.Candidates[i].GeminiRank = byID[input.Candidates[i].Board.ID]
			}
			alternative := input
			alternative.Criteria.Engine = "gemini"
			alternative.Candidates = append([]planner.Candidate{}, input.Candidates...)
			geminiSummary := planner.Select(&alternative)
			geminiSummary.ModelVersion = result.ModelVersion
			geminiSummary.ModelKey = result.UsedModel
			geminiSummary.ProviderMilliseconds = result.Milliseconds
			if result.State == "skipped" {
				geminiSummary.ModelVersion = "not-called-no-eligible-candidates"
			}
			for i := range input.Candidates {
				input.Candidates[i].GeminiRecommended = alternative.Candidates[i].Recommended
				input.Candidates[i].GeminiAllocatedTier = alternative.Candidates[i].AllocatedTier
			}
			if engine == "gemini" {
				input = alternative
				summary = geminiSummary
				summary.Gemini = &result
			} else {
				result.Summary = &geminiSummary
			}
		}
	}
	if e := s.repo.Alive(ctx, j); e != nil {
		return e
	}
	return s.repo.Finish(ctx, j, summary, input.Candidates, "")
}
