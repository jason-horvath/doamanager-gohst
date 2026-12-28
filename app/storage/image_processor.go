package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"gohst/app/models"
	"io"
	"net/http"
	"strings"
	"time"
)

// Provider adapters return previews and never update inventory or documents.
type InventoryImageProcessor struct {
	Settings interface {
		Value(context.Context, string) (string, error)
	}
	SignalURL, GeminiKey, GeminiModel, GeminiURL string
	StreetViewKey, StreetViewURL                 string
	Client                                       *http.Client
}

func (p *InventoryImageProcessor) Capabilities() map[string]bool {
	if p.Settings != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return p.configured(ctx).Capabilities()
	}
	signal := p.SignalURL != ""
	gemini := p.GeminiKey != "" && p.GeminiModel != ""
	return map[string]bool{"streetview": p.StreetViewKey != "", "analyze": signal, "score": signal, "render": signal, "remove-badges": gemini, "remaster": gemini, "remove-remaster": gemini, "sales-enhance": gemini}
}
func (p *InventoryImageProcessor) Process(ctx context.Context, action string, raw []byte, options json.RawMessage) (models.ImageProcessResult, error) {
	if p.Settings != nil {
		return p.configured(ctx).Process(ctx, action, raw, options)
	}
	if action == "streetview" {
		return p.streetView(ctx, options)
	}
	var result models.ImageProcessResult
	if !p.Capabilities()[action] {
		return result, errors.New("image provider not configured")
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 140 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	}
	payload := map[string]any{}
	endpoint := ""
	headers := map[string]string{}
	mime := http.DetectContentType(raw)
	encoded := base64.StdEncoding.EncodeToString(raw)
	if action == "analyze" || action == "score" || action == "render" {
		endpoint = strings.TrimRight(p.SignalURL, "/") + "/images/" + action
		payload = map[string]any{"imageBase64": encoded, "mimeType": mime}
		var opts map[string]json.RawMessage
		if json.Unmarshal(options, &opts) == nil && action == "render" {
			payload["recipe"] = json.RawMessage(opts["recipe"])
		}
	} else {
		endpoint = p.GeminiURL
		if endpoint == "" {
			endpoint = "https://generativelanguage.googleapis.com/v1beta/interactions"
		}
		headers["x-goog-api-key"] = p.GeminiKey
		prompt := imageEditPrompt(action, options)
		payload = map[string]any{"model": p.GeminiModel, "input": []map[string]any{{"type": "text", "text": prompt}, {"type": "image", "mime_type": mime, "data": encoded}}, "response_format": map[string]any{"type": "image", "mime_type": "image/jpeg", "image_size": "2K"}, "store": false}
	}
	body, _ := json.Marshal(payload)
	request, e := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if e != nil {
		return result, e
	}
	request.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	response, e := client.Do(request)
	if e != nil {
		return result, errors.New("image provider transport failed")
	}
	defer response.Body.Close()
	reply, e := io.ReadAll(io.LimitReader(response.Body, (28<<20)+1))
	if e != nil || len(reply) > 28<<20 || response.StatusCode < 200 || response.StatusCode >= 300 {
		return result, errors.New("image provider returned an unsuccessful response")
	}
	var value map[string]json.RawMessage
	if json.Unmarshal(reply, &value) != nil {
		return result, errors.New("image provider returned invalid JSON")
	}
	if action == "analyze" || action == "score" {
		if len(reply) > 1<<20 {
			return result, errors.New("image analysis metadata exceeds the limit")
		}
		result.Metadata = reply
		return result, nil
	}
	if encodedReply := value["imageBase64"]; len(encodedReply) > 0 {
		var text string
		json.Unmarshal(encodedReply, &text)
		result.Image, e = base64.StdEncoding.DecodeString(text)
	} else {
		var decoded map[string]any
		json.Unmarshal(reply, &decoded)
		if output, ok := decoded["output_image"]; ok {
			result.Image = providerImage(output)
		}
		if len(result.Image) == 0 {
			result.Image = providerImage(decoded["outputs"])
		}
		if len(result.Image) == 0 {
			result.Image = providerImage(decoded["candidates"])
		}
		if len(result.Image) == 0 {
			if steps, ok := decoded["steps"].([]any); ok {
				for _, step := range steps {
					if s, ok := step.(map[string]any); ok && s["type"] == "model_output" {
						result.Image = providerImage(s["content"])
						if len(result.Image) > 0 {
							break
						}
					}
				}
			}
		}
	}
	if e != nil || len(result.Image) == 0 {
		return result, errors.New("provider returned no edited image")
	}
	// Restore human-protected creative after provider editing. The adapter retains
	// exact source pixels for this region, scaled only to the returned resolution.
	var opts struct {
		Protected *struct{ X, Y, Width, Height float64 } `json:"protected_creative"`
	}
	json.Unmarshal(options, &opts)
	if opts.Protected != nil {
		result.Image, e = restoreProtectedImage(raw, result.Image, opts.Protected.X, opts.Protected.Y, opts.Protected.Width, opts.Protected.Height)
		if e != nil {
			return result, e
		}
	}
	result.Metadata, _ = json.Marshal(map[string]any{"action": action, "model": p.GeminiModel, "options": json.RawMessage(options), "input_mime": mime})
	return result, nil
}
func providerImage(v any) []byte {
	switch value := v.(type) {
	case map[string]any:
		if value["thought"] == true {
			return nil
		}
		mime, _ := value["mime_type"].(string)
		if mime == "" {
			mime, _ = value["mimeType"].(string)
		}
		if strings.HasPrefix(mime, "image/") {
			if s, ok := value["data"].(string); ok {
				raw, _ := base64.StdEncoding.DecodeString(s)
				return raw
			}
		}
		for _, key := range []string{"inlineData", "inline_data", "content", "parts"} {
			if child, ok := value[key]; ok {
				if raw := providerImage(child); len(raw) > 0 {
					return raw
				}
			}
		}
	case []any:
		for _, child := range value {
			if raw := providerImage(child); len(raw) > 0 {
				return raw
			}
		}
	}
	return nil
}
func imageEditPrompt(action string, options json.RawMessage) string {
	preserve := "Return an actual edited photograph. Preserve authentic fixed structures, viewpoint and advertiser creative. Do not invent unreadable text. Keep real signs and people unchanged. Preserve the original time of day, weather and scene."
	badge := "Remove only physical billboard owner/vendor badges and unit-number plaques on the supporting structure. Reconstruct the underlying material naturally, preserving advertiser artwork."
	remaster := "Improve exposure, colour, compression noise and recoverable sharpness without inventing details or changing the scene. Correct distracting digital LED interference while retaining authentic display texture."
	switch action {
	case "remove-badges":
		return preserve + " " + badge
	case "remaster":
		return preserve + " " + remaster
	case "remove-remaster":
		return preserve + " " + badge + " " + remaster
	case "sales-enhance":
		return preserve + " " + badge + " " + remaster + " For this sales preview, fill eligible existing marked ad faces with sample ads. Never change the structure. Apply these reviewed options: " + string(options)
	}
	return fmt.Sprintf("%s %s", preserve, action)
}

func (p *InventoryImageProcessor) configured(ctx context.Context) *InventoryImageProcessor {
	copy := *p
	copy.Settings = nil
	if copy.StreetViewKey == "" {
		copy.StreetViewKey, _ = p.Settings.Value(ctx, "maps_streetview_key")
	}
	if copy.SignalURL == "" {
		copy.SignalURL, _ = p.Settings.Value(ctx, "signal_url")
	}
	if copy.GeminiKey == "" {
		copy.GeminiKey, _ = p.Settings.Value(ctx, "gemini_api_key")
	}
	if copy.GeminiModel == "" {
		copy.GeminiModel, _ = p.Settings.Value(ctx, "gemini_model")
	}
	return &copy
}
