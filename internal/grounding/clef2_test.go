package grounding

import (
	"context"
	"encoding/json"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCellParsingAndZoomCrop(t *testing.T) {
	c, r, ok := parseCoarseCell("C4")
	if !ok || c != 2 || r != 3 {
		t.Fatalf("parseCoarseCell(C4) = (%d,%d,%v)", c, r, ok)
	}
	if _, _, ok := parseCoarseCell("Z9"); ok {
		t.Fatalf("expected Z9 to fail")
	}
	fc, fr, ok := parseFineCell("13")
	if !ok || fc != 2 || fr != 2 {
		t.Fatalf("parseFineCell(13) = (%d,%d,%v)", fc, fr, ok)
	}
	if _, _, ok := parseFineCell("26"); ok {
		t.Fatalf("expected 26 to fail")
	}

	crop := computeZoomCrop(3200, 2000, 0, 0)
	if crop.Min.X != 0 || crop.Min.Y != 0 || crop.Max.X <= 400 || crop.Max.Y <= 400 {
		t.Fatalf("unexpected corner crop: %v", crop)
	}
	crop2 := computeZoomCrop(3200, 2000, 7, 4)
	if crop2.Max.X != 3200 || crop2.Max.Y != 2000 {
		t.Fatalf("unexpected bottom-right crop: %v", crop2)
	}
}

func TestClef2TwoStageGrounderWithOriginOffset(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		imgs, ok := body["images"].([]any)
		if !ok || len(imgs) != 1 {
			t.Errorf("expected top-level images array with 1 item")
		}
		n := calls.Add(1)
		choice := "A1"
		if n == 2 {
			choice = "13" // exact center of 5x5 grid
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": map[string]any{
				"answers": map[string]any{
					"cell": map[string]any{
						"choice":        choice,
						"confidence":    0.94,
						"probabilities": map[string]float64{choice: 0.94},
					},
				},
			},
		})
	}))
	defer srv.Close()

	// Route test client to httptest server via custom RoundTripper.
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		clone := req.Clone(req.Context())
		clone.URL.Scheme = "http"
		clone.URL.Host = strings.TrimPrefix(srv.URL, "http://")
		return http.DefaultTransport.RoundTrip(clone)
	})

	g := NewClef2Grounder(Clef2Options{
		AccountID:  "0123456789abcdef0123456789abcdef",
		Token:      "test-token",
		HTTPClient: &http.Client{Transport: rt},
	})
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1000))
	res, err := g.Ground(context.Background(), img, -1600, 0, "Chatbox", false, -1, -1)
	if err != nil {
		t.Fatalf("Ground failed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected 2 Clef-2 calls, got %d", calls.Load())
	}
	if res.Source != "clef2_grid" || res.CoarseCell != "A1" || res.FineCell != "13" {
		t.Fatalf("unexpected result: %+v", res)
	}
	// Must include negative monitor originX = -1600!
	if res.ScreenX >= 0 || res.ScreenX < -1600 {
		t.Fatalf("expected negative ScreenX on left monitor, got %d", res.ScreenX)
	}
}

func TestWin32FastMatchSkipsSensitive(t *testing.T) {
	controls := []FastControl{
		{Name: "Passwort", CenterX: 100, CenterY: 100, Sensitive: true},
		{Name: "&Speichern", CenterX: 500, CenterY: 300, Sensitive: false},
	}
	if _, ok := TryWin32FastMatch("Passwort", controls); ok {
		t.Fatal("must never match sensitive password control")
	}
	res, ok := TryWin32FastMatch("speichern", controls)
	if !ok || res.ScreenX != 500 || res.ScreenY != 300 {
		t.Fatalf("expected fast match for Speichern, got (%+v, %v)", res, ok)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
