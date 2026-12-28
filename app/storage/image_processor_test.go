package storage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"gohst/app/models"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
)

func processorImage(c color.Color) []byte {
	i := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 32; x++ {
			i.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, i)
	return b.Bytes()
}
func TestImageProcessorOnlyAcceptsActualModelImageOutput(t *testing.T) {
	input := processorImage(color.RGBA{255, 0, 0, 255})
	output := processorImage(color.RGBA{0, 0, 255, 255})
	mode := "echo"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "test-only" {
			t.Error("missing server credential")
		}
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		if p["model"] != "test-image-model" {
			t.Error("wrong model")
		}
		if mode == "echo" {
			json.NewEncoder(w).Encode(map[string]any{"steps": []any{map[string]any{"type": "user_input", "content": []any{map[string]any{"type": "image", "mime_type": "image/png", "data": base64.StdEncoding.EncodeToString(input)}}}}})
			return
		}
		if mode == "refuse" {
			w.WriteHeader(429)
			w.Write([]byte(`{"error":"quota; test-only"}`))
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"outputs": []any{map[string]any{"type": "image", "mime_type": "image/png", "data": base64.StdEncoding.EncodeToString(output)}}})
	}))
	defer server.Close()
	p := &InventoryImageProcessor{GeminiKey: "test-only", GeminiModel: "test-image-model", GeminiURL: server.URL}
	if _, e := p.Process(context.Background(), "remaster", input, json.RawMessage(`{}`)); e == nil {
		t.Fatal("echoed input counted as successful edit")
	}
	mode = "refuse"
	if _, e := p.Process(context.Background(), "remaster", input, json.RawMessage(`{}`)); e == nil {
		t.Fatal("provider refusal treated as success")
	}
	mode = "output"
	result, e := p.Process(context.Background(), "remaster", input, json.RawMessage(`{"protected_creative":{"x":0,"y":0,"width":16,"height":16}}`))
	if e != nil {
		t.Fatal(e)
	}
	got, _, e := image.Decode(bytes.NewReader(result.Image))
	if e != nil {
		t.Fatal(e)
	}
	r, g, b, _ := got.At(2, 2).RGBA()
	if r != 65535 || g != 0 || b != 0 {
		t.Fatal("protected creative changed")
	}
	r, _, b, _ = got.At(28, 2).RGBA()
	if r != 0 || b != 65535 {
		t.Fatal("edited area not applied")
	}
}
func TestSignalImageContractAndStreetViewMetadataCapture(t *testing.T) {
	photo := processorImage(color.RGBA{20, 40, 100, 255})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/images/analyze":
			var request map[string]any
			json.NewDecoder(r.Body).Decode(&request)
			if request["imageBase64"] == "" || request["mimeType"] != "image/png" {
				t.Error("wrong source signal contract")
			}
			json.NewEncoder(w).Encode(map[string]any{"modelVersion": "fixture-score-v1", "overallScore": 75, "detections": []any{}})
		case "/streetview/metadata":
			json.NewEncoder(w).Encode(map[string]any{"status": "OK", "pano_id": "retained-panorama", "date": "2026-11", "copyright": "Fixture imagery attribution", "location": map[string]float64{"lat": 40, "lng": -70}})
		case "/streetview":
			if r.URL.Query().Get("pano") != "retained-panorama" {
				t.Error("panorama identity lost")
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(photo)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	p := &InventoryImageProcessor{SignalURL: server.URL, StreetViewKey: "fixture", StreetViewURL: server.URL + "/streetview"}
	result, e := p.Process(context.Background(), "analyze", photo, json.RawMessage(`{}`))
	if e != nil || !bytes.Contains(result.Metadata, []byte("fixture-score-v1")) {
		t.Fatal(result, e)
	}
	result, e = p.Process(context.Background(), "streetview", nil, json.RawMessage(`{"latitude":40,"longitude":-70,"heading":90,"pitch":0,"fov":90,"approach":"medium"}`))
	if e != nil || !bytes.Equal(result.Image, photo) || !bytes.Contains(result.Metadata, []byte("Fixture imagery attribution")) {
		t.Fatal("streetview provenance", e)
	}
}

var _ models.ImageProcessResult
