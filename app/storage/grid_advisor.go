package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"gohst/app/grid"
	"gohst/app/services"
	"io"
	"net/http"
	"time"
)

// HTTPGridAdvisor keeps model/provider configuration outside business workflows.
// The configured private gateway owns prompt/model adaptation to any provider.
type HTTPGridAdvisor struct {
	URL, Key string
	Client   *http.Client
}

func (p *HTTPGridAdvisor) Ready() bool { return p != nil && p.URL != "" && p.Key != "" }
func (p *HTTPGridAdvisor) Suggest(ctx context.Context, source, destination grid.Sheet) (services.GridAdvice, error) {
	var result services.GridAdvice
	if !p.Ready() {
		return result, errors.New("Mapping assistance is not configured.")
	}
	source.Rows = source.Rows[:min(3, len(source.Rows))]
	destination.Rows = destination.Rows[:min(3, len(destination.Rows))]
	raw, e := json.Marshal(map[string]any{"source": source, "destination": destination, "canonical_fields": grid.Fields, "instructions": "Suggest column meanings only. Preserve vendor identifiers, signed prices, physical versus pixel dimensions, and separate multi-flight amounts. Do not infer missing business values. Return JSON {mappings:[{source,destination,canonical,confidence,reason}],aliases:[{field,raw,value}]} without approvals."})
	if e != nil {
		return result, e
	}
	if len(raw) > 512<<10 {
		return result, errors.New("This sample exceeds the mapping assistance limit.")
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	request, e := http.NewRequestWithContext(ctx, "POST", p.URL, bytes.NewReader(raw))
	if e != nil {
		return result, errors.New("Mapping assistance is unavailable.")
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+p.Key)
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	response, e := client.Do(request)
	if e != nil {
		return result, errors.New("Mapping assistance did not respond. Your saved review is unchanged.")
	}
	defer response.Body.Close()
	body, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if e != nil || len(body) > 1<<20 || response.StatusCode != 200 || json.Unmarshal(body, &result) != nil {
		return result, errors.New("Mapping assistance returned an invalid response. Your saved review is unchanged.")
	}
	return result, nil
}
