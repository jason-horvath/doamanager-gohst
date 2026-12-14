package gemini

import (
	"context"
	"encoding/json"
	"gohst/app/planner"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fixtureSettings map[string]string

func (s fixtureSettings) Value(_ context.Context, k string) (string, error) { return s[k], nil }
func TestGeminiProtocolAndGrounding(t *testing.T) {
	input := planner.GeminiRequest{CampaignID: 1, PromptVersion: planner.GeminiPromptVersion, Candidates: []planner.GeminiCandidate{{BoardID: 1}, {BoardID: 2}}}
	for _, kind := range []string{"valid", "invented", "duplicate", "prose", "truncated", "blocked", "redirect", "busy-fallback"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.Header.Get("x-goog-api-key") != "fixture-secret" || r.URL.RawQuery != "" {
					t.Error("Key header or URL credential leak")
				}
				var request map[string]any
				if e := json.NewDecoder(r.Body).Decode(&request); e != nil {
					t.Error(e)
				}
				config := request["generationConfig"].(map[string]any)
				if config["responseMimeType"] != "application/json" || config["responseJsonSchema"] == nil {
					t.Error("Missing constrained JSON schema")
				}
				if kind == "redirect" {
					w.Header().Set("Location", "/elsewhere")
					w.WriteHeader(302)
					return
				}
				if kind == "busy-fallback" && calls == 1 {
					w.WriteHeader(429)
					w.Write([]byte("fixture-secret must not surface"))
					return
				}
				ranked := []planner.GeminiChoice{{BoardID: 2, Reason: "value"}, {BoardID: 1, Reason: "proximity"}}
				if kind == "invented" {
					ranked[0].BoardID = 999
				}
				if kind == "duplicate" {
					ranked[0].BoardID = 1
				}
				body, _ := json.Marshal(map[string]any{"ranked": ranked})
				if kind == "prose" {
					body = []byte(`{"ranked":[{"board_id":1,"reason":"invented confidence 99"}]}`)
				}
				finish := "STOP"
				if kind == "truncated" {
					finish = "MAX_TOKENS"
				}
				if kind == "blocked" {
					finish = "SAFETY"
				}
				json.NewEncoder(w).Encode(map[string]any{"modelVersion": "fixture-version", "candidates": []any{map[string]any{"finishReason": finish, "content": map[string]any{"parts": []any{map[string]string{"text": string(body)}}}}}, "usageMetadata": map[string]int{"promptTokenCount": 100, "candidatesTokenCount": 50, "totalTokenCount": 150}})
			}))
			defer server.Close()
			client := Client{Settings: fixtureSettings{"gemini_api_key": "fixture-secret", "gemini_model": "fixture-primary", "gemini_fallback_models": "fixture-secondary"}, BaseURL: server.URL}
			if !client.Configured() || calls != 0 {
				t.Fatal("Configuration made a provider request")
			}
			result := client.Rank(context.Background(), input)
			valid := kind == "valid" || kind == "busy-fallback"
			if (result.State == "ready") != valid {
				t.Fatal(result)
			}
			if strings.Contains(result.Error, "fixture-secret") {
				t.Fatal("Provider body leaked")
			}
			if kind == "busy-fallback" {
				if calls != 2 || len(result.Attempts) != 2 || result.ModelVersion != "fixture-version" || result.TotalTokens != 150 {
					t.Fatal(result)
				}
			} else if calls != 1 {
				t.Fatal("Unexpected repeat", calls)
			}
		})
	}
}
