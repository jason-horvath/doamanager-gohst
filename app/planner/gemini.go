package planner

import (
	"errors"
	"sort"
)

const GeminiPromptVersion = "doa-campaign-rerank-v1"

type GeminiRank struct {
	Rank   int    `json:"rank"`
	Reason string `json:"reason"`
}
type GeminiCandidate struct {
	BoardID        int64    `json:"board_id"`
	Cost           string   `json:"cost"`
	Impressions    *float64 `json:"impressions"`
	Reach          *float64 `json:"reach"`
	CPM            *float64 `json:"cpm"`
	Distance       *float64 `json:"distance"`
	MarketID       int64    `json:"market_id"`
	VendorID       int64    `json:"vendor_id"`
	Anchor         *int     `json:"anchor"`
	ZIPClass       string   `json:"zip_class"`
	AudienceSource string   `json:"audience_source"`
}
type GeminiRequest struct {
	CampaignID    int64             `json:"campaign_id"`
	Criteria      Criteria          `json:"criteria"`
	Candidates    []GeminiCandidate `json:"candidates"`
	PromptVersion string            `json:"prompt_version"`
}
type GeminiChoice struct {
	BoardID int64  `json:"board_id"`
	Reason  string `json:"reason"`
}
type GeminiAttempt struct {
	Model        string `json:"model"`
	Status       string `json:"status"`
	HTTPStatus   int    `json:"http_status"`
	Milliseconds int64  `json:"milliseconds"`
}
type GeminiResult struct {
	UsedModel      string          `json:"used_model"`
	UsageKnown     bool            `json:"usage_known"`
	State          string          `json:"state"`
	Error          string          `json:"error,omitempty"`
	RequestedModel string          `json:"requested_model"`
	ModelVersion   string          `json:"model_version"`
	PromptVersion  string          `json:"prompt_version"`
	RequestHash    string          `json:"request_hash"`
	ShortlistCount int             `json:"shortlist_count"`
	Attempts       []GeminiAttempt `json:"attempts"`
	Ranked         []GeminiChoice  `json:"ranked"`
	Summary        *Summary        `json:"summary,omitempty"`
	PromptTokens   int64           `json:"prompt_tokens"`
	OutputTokens   int64           `json:"output_tokens"`
	TotalTokens    int64           `json:"total_tokens"`
	FinishReason   string          `json:"finish_reason"`
	Milliseconds   int64           `json:"milliseconds"`
}

func GeminiShortlist(s Snapshot) GeminiRequest {
	out := GeminiRequest{CampaignID: s.Campaign.ID, Criteria: s.Criteria, Candidates: []GeminiCandidate{}, PromptVersion: GeminiPromptVersion}
	out.Criteria.DemographicID = s.AudienceID
	out.Criteria.RatingsBy = s.AudienceRatingsBy
	out.Criteria.RatingsRange = s.AudienceRatingsRange
	candidates := []Candidate{}
	for _, b := range s.Candidates {
		if b.Eligible {
			candidates = append(candidates, b)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].PriorityRank < candidates[j].PriorityRank })
	used := map[int64]bool{}
	appendBoard := func(b Candidate) {
		if used[b.Board.ID] || len(out.Candidates) >= s.Criteria.GeminiShortlist {
			return
		}
		used[b.Board.ID] = true
		out.Candidates = append(out.Candidates, GeminiCandidate{b.Board.ID, b.TotalCost, b.Impressions, b.Reach, b.CPM, b.Distance, b.Board.MarketID, b.Board.VendorID, b.NearestAnchor, b.ZIPClass, b.AudienceSource})
	}
	// Keep the native/Signal plan, then reserve coverage before filling by rank.
	for _, b := range candidates {
		if b.Recommended {
			appendBoard(b)
		}
	}
	seenMarket, seenAnchor := map[int64]bool{}, map[int]bool{}
	for _, b := range candidates {
		if !seenMarket[b.Board.MarketID] {
			appendBoard(b)
			seenMarket[b.Board.MarketID] = true
		}
		if b.NearestAnchor != nil && !seenAnchor[*b.NearestAnchor] {
			appendBoard(b)
			seenAnchor[*b.NearestAnchor] = true
		}
	}
	for _, b := range candidates {
		appendBoard(b)
	}
	return out
}
func ValidateGemini(input GeminiRequest, ranked []GeminiChoice) error {
	if len(ranked) != len(input.Candidates) {
		return errors.New("Gemini must return the complete closed shortlist")
	}
	allowed, seen := map[int64]bool{}, map[int64]bool{}
	for _, b := range input.Candidates {
		allowed[b.BoardID] = true
	}
	for _, r := range ranked {
		if !allowed[r.BoardID] || seen[r.BoardID] || !one(r.Reason, "value", "impressions", "reach", "proximity", "market_balance", "vendor_diversity", "zip_fit") {
			return errors.New("Gemini returned an unknown/duplicate board or ungrounded reason")
		}
		seen[r.BoardID] = true
	}
	return nil
}
