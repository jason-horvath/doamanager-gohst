package geocodio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"gohst/app/locations"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Settings interface {
	Value(context.Context, string) (string, error)
}
type Client struct {
	Settings Settings
	HTTP     *http.Client
	BaseURL  string
}

func (c *Client) Config(ctx context.Context) (locations.GeoConfig, error) {
	cfg := locations.GeoConfig{Provider: "geocodio", Version: "2.2", DailyLimit: 1000}
	if c.Settings == nil {
		return cfg, nil
	}
	key, e := c.Settings.Value(ctx, "geocodio_api_key")
	if e != nil {
		return cfg, fmt.Errorf("Geocoding credentials are unavailable")
	}
	limit, e := c.Settings.Value(ctx, "geocoding_daily_limit")
	if e != nil {
		return cfg, fmt.Errorf("Geocoding settings are unavailable")
	}
	if limit != "" {
		n, err := strconv.Atoi(limit)
		if err != nil || n < 1 || n > 100000 {
			return cfg, fmt.Errorf("Check the daily geocoding lookup limit")
		}
		cfg.DailyLimit = n
	}
	if strings.ContainsAny(key, "\x00\r\n") || len(key) > 8192 {
		return cfg, fmt.Errorf("Check the geocoding server key")
	}
	cfg.Ready = key != ""
	cfg.Key = key
	hash := sha256.Sum256([]byte("geocodio/2.2/" + key))
	cfg.Fingerprint = hex.EncodeToString(hash[:])
	return cfg, nil
}
func (c *Client) endpoint() (string, error) {
	if c.BaseURL == "" {
		return "https://api.geocod.io/v2.2/geocode?limit=5", nil
	}
	u, e := url.Parse(c.BaseURL)
	if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" || u.Scheme != "http" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() {
		return "", fmt.Errorf("Invalid geocoding fixture endpoint")
	}
	return strings.TrimRight(c.BaseURL, "/") + "/v2.2/geocode?limit=5", nil
}
func answers(queries []locations.GeoQuery, status, message string) []locations.GeoAnswer {
	out := []locations.GeoAnswer{}
	for _, q := range queries {
		out = append(out, locations.GeoAnswer{Key: q.Key, Status: status, Message: message, Candidates: []locations.Candidate{}})
	}
	return out
}
func (c *Client) Lookup(ctx context.Context, config locations.GeoConfig, queries []locations.GeoQuery) []locations.GeoAnswer {
	if len(queries) == 0 || len(queries) > locations.GeocodingBatchSize {
		return answers(queries, "failed", "Invalid bounded geocoding batch")
	}
	if !config.Ready || config.Key == "" {
		return answers(queries, "not_sent", "Configure the Geocodio key before requesting coordinates")
	}
	endpoint, e := c.endpoint()
	if e != nil {
		return answers(queries, "not_sent", "Geocoding endpoint is unavailable")
	}
	input := map[string]locations.GeoAddress{}
	for _, q := range queries {
		if q.Key != q.Address.Key() || input[q.Key].Street != "" {
			return answers(queries, "not_sent", "Invalid or duplicate geocoding input identity")
		}
		input[q.Key] = q.Address
	}
	body, e := json.Marshal(input)
	if e != nil {
		return answers(queries, "not_sent", "Invalid geocoding inputs")
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if e != nil {
		return answers(queries, "not_sent", "Geocoding request could not be prepared")
	}
	req.Header.Set("Authorization", "Bearer "+config.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := &http.Client{Timeout: 20 * time.Second}
	if c.HTTP != nil {
		*client = *c.HTTP
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, e := client.Do(req)
	if e != nil {
		return answers(queries, "uncertain", "Provider response was not confirmed. Review before explicitly retrying")
	}
	defer resp.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if e != nil || len(raw) > 4<<20 {
		return answers(queries, "uncertain", "Provider response was incomplete or exceeded the response limit")
	}
	if resp.StatusCode != 200 {
		status, message := "failed", "Provider rejected the lookup request"
		if resp.StatusCode >= 500 || resp.StatusCode == 408 {
			status = "uncertain"
			message = "Provider completion was not confirmed; no automatic repeat"
		}
		if resp.StatusCode == 401 || resp.StatusCode == 403 {
			message = "Provider credentials were rejected; check Integration Settings"
		}
		if resp.StatusCode == 429 {
			message = "Provider rate limit reached; resume explicitly later"
		}
		out := answers(queries, status, message)
		if resp.StatusCode == 429 {
			after := time.Now().UTC().Add(time.Minute)
			if seconds, e := strconv.Atoi(resp.Header.Get("Retry-After")); e == nil && seconds >= 0 {
				after = time.Now().UTC().Add(time.Duration(min(seconds, 3600)) * time.Second)
			}
			for i := range out {
				out[i].RetryAfter = &after
			}
		}
		return out
	}
	return parse(raw, queries)
}

type result struct {
	Formatted string `json:"formatted_address"`
	Location  struct {
		Latitude  *float64 `json:"lat"`
		Longitude *float64 `json:"lng"`
	} `json:"location"`
	Accuracy     *float64 `json:"accuracy"`
	AccuracyType string   `json:"accuracy_type"`
	Source       string   `json:"source"`
	Components   struct {
		Country string `json:"country"`
	} `json:"address_components"`
}

func uniqueObject(raw []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	token, e := d.Token()
	if e != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("Expected keyed results")
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		token, e = d.Token()
		if e != nil {
			return nil, e
		}
		key, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("Invalid result key")
		}
		if _, ok = out[key]; ok {
			return nil, fmt.Errorf("Repeated result key")
		}
		var value json.RawMessage
		if e = d.Decode(&value); e != nil {
			return nil, e
		}
		out[key] = value
	}
	if _, e = d.Token(); e != nil {
		return nil, e
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, fmt.Errorf("Trailing result content")
	}
	return out, nil
}
func parse(raw []byte, queries []locations.GeoQuery) []locations.GeoAnswer {
	outer, e := uniqueObject(raw)
	if e != nil {
		return answers(queries, "uncertain", "Provider returned invalid JSON; no automatic repeat")
	}
	records, e := uniqueObject(outer["results"])
	if e != nil || len(records) != len(queries) {
		return answers(queries, "uncertain", "Provider result identities did not match the requested batch")
	}
	digest := sha256.Sum256(raw)
	out := []locations.GeoAnswer{}
	for _, q := range queries {
		entry, ok := records[q.Key]
		if !ok {
			return answers(queries, "uncertain", "Provider omitted or changed a requested result identity")
		}
		var r struct {
			Response *struct {
				Results []result `json:"results"`
				Error   string   `json:"error"`
			} `json:"response"`
		}
		if e = json.Unmarshal(entry, &r); e != nil {
			return answers(queries, "uncertain", "Provider returned malformed address results")
		}
		if r.Response == nil || (r.Response.Results == nil && r.Response.Error == "") {
			return answers(queries, "uncertain", "Provider omitted the address result response")
		}
		a := locations.GeoAnswer{Key: q.Key, Status: "matched", Candidates: []locations.Candidate{}, Digest: hex.EncodeToString(digest[:])}
		if r.Response.Error != "" {
			a.Status = "failed"
			a.Message = "Provider could not process this address"
		} else if len(r.Response.Results) == 0 {
			a.Status = "no_match"
			a.Message = "No address match was returned"
		} else {
			if len(r.Response.Results) > 5 {
				return answers(queries, "uncertain", "Provider exceeded the requested candidate limit")
			}
			for _, v := range r.Response.Results {
				if v.Location.Latitude == nil || v.Location.Longitude == nil || v.Accuracy == nil || math.IsNaN(*v.Accuracy) || math.IsInf(*v.Accuracy, 0) || len(v.Formatted) > 1200 || len(v.Source) > 500 || len(v.AccuracyType) > 100 {
					continue
				}
				candidate := locations.Candidate{Name: v.Formatted, Latitude: *v.Location.Latitude, Longitude: *v.Location.Longitude, Accuracy: *v.Accuracy, AccuracyType: v.AccuracyType, Source: v.Source, Country: strings.ToUpper(v.Components.Country)}
				if locations.GeoResultIssue(candidate, q.Address.Country) != "" {
					continue
				}
				candidate.Partial = locations.CandidateNeedsReview(candidate)
				a.Candidates = append(a.Candidates, candidate)
			}
			if len(a.Candidates) == 0 {
				a.Status = "failed"
				a.Message = "Provider returned no usable coordinates for the requested country"
			}
		}
		out = append(out, a)
	}
	return out
}
func oneOf(v string, options ...string) bool {
	for _, o := range options {
		if v == o {
			return true
		}
	}
	return false
}
