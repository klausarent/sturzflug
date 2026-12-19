package grounding

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	coarseCols = 8
	coarseRows = 5
	fineCols   = 5
	fineRows   = 5
)

// Clef2Options configures the 2-stage coarse-to-fine Cloudflare Clef-2 grid grounder.
type Clef2Options struct {
	AccountID   string
	Token       string
	Model       string // default "@cf/cloudflare/clef-2"
	MaxW        int
	MaxH        int
	JPEGQuality int
	Timeout     time.Duration
	HTTPClient  *http.Client
}

// GroundResult describes a grounded screen click point and telemetry.
type GroundResult struct {
	ScreenX    int
	ScreenY    int
	Source     string // "win32_fast", "clef2_grid", "cursor"
	CoarseCell string
	FineCell   string
	Confidence float64
	LatencyMs  float64
	Stage1Ms   float64
	Stage2Ms   float64
	TargetHint string
}

// Clef2Grounder implements 2-stage coarse (8x5) -> zoomed fine (5x5) visual grounding
// using Cloudflare Workers AI @cf/cloudflare/clef-2 over persistent HTTP/2.
// Reuses a single captured full-res *image.RGBA across both stages without re-capturing.
type Clef2Grounder struct {
	opts   Clef2Options
	client *http.Client
}

// NewClef2Grounder creates a persistent HTTP/2 Clef-2 grid grounder.
func NewClef2Grounder(opts Clef2Options) *Clef2Grounder {
	if strings.TrimSpace(opts.Model) == "" {
		opts.Model = "@cf/cloudflare/clef-2"
	}
	if opts.MaxW <= 0 {
		opts.MaxW = 1280
	}
	if opts.MaxH <= 0 {
		opts.MaxH = 800
	}
	if opts.JPEGQuality < 40 || opts.JPEGQuality > 95 {
		opts.JPEGQuality = 80
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}
	hc := opts.HTTPClient
	if hc == nil {
		tr := &http.Transport{
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
			ForceAttemptHTTP2:   true,
		}
		hc = &http.Client{Transport: tr, Timeout: opts.Timeout}
	}
	return &Clef2Grounder{opts: opts, client: hc}
}

// Ground resolves target on fullImg (which covers physical origin originX, originY).
// If cursorRelX/Y are >= 0 and drawCursorHalo is true, a magenta cursor beacon is drawn
// to anchor German deictic references ("dort drüben", "diesen Button").
func (g *Clef2Grounder) Ground(
	ctx context.Context,
	fullImg *image.RGBA,
	originX, originY int,
	target string,
	drawCursorHalo bool,
	cursorRelX, cursorRelY int,
) (GroundResult, error) {
	if g.opts.AccountID == "" || g.opts.Token == "" {
		return GroundResult{}, errors.New("Cloudflare Account-ID oder Token fehlt für Clef-2")
	}
	tTotal := time.Now()
	hint := TranslateGermanTargetHint(target)

	fullW := fullImg.Bounds().Dx()
	fullH := fullImg.Bounds().Dy()

	// Stage 1: Downscale to 1280x800 max, overlay 8x5 labeled grid (A1..H5).
	stage1Img := downscaleCopy(fullImg, g.opts.MaxW, g.opts.MaxH)
	s1W, s1H := stage1Img.Bounds().Dx(), stage1Img.Bounds().Dy()
	if drawCursorHalo && cursorRelX >= 0 && cursorRelY >= 0 {
		cx := int(float64(cursorRelX) * float64(s1W) / float64(fullW))
		cy := int(float64(cursorRelY) * float64(s1H) / float64(fullH))
		drawCursorBeacon(stage1Img, cx, cy)
	}
	drawLabeledGrid(stage1Img, coarseCols, coarseRows, coarseCellLabel)

	s1JPEG, err := encodeJPEG(stage1Img, g.opts.JPEGQuality)
	if err != nil {
		return GroundResult{}, err
	}

	coarseChoices := make([]string, 0, coarseCols*coarseRows+1)
	for r := 0; r < coarseRows; r++ {
		for c := 0; c < coarseCols; c++ {
			coarseChoices = append(coarseChoices, coarseCellLabel(c, r))
		}
	}
	coarseChoices = append(coarseChoices, "NONE")

	extra := ""
	if drawCursorHalo {
		extra = " The magenta circle marks the user's current mouse pointer."
	}
	s1Prompt := fmt.Sprintf(
		"The screenshot has an 8x5 labeled grid (columns A-H left-to-right, rows 1-5 top-to-bottom).%s Which grid cell contains the center of the UI target: %s? Pick NONE only if clearly absent.",
		extra, hint,
	)

	t1 := time.Now()
	coarseChoice, coarseConf, err := g.askClef(ctx, s1Prompt, s1JPEG, coarseChoices)
	s1Ms := float64(time.Since(t1).Microseconds()) / 1000.0
	if err != nil {
		return GroundResult{}, fmt.Errorf("Clef-2 Stufe 1 fehlgeschlagen: %w", err)
	}
	if strings.EqualFold(coarseChoice, "NONE") {
		return GroundResult{}, fmt.Errorf("Ziel %q auf dem Bildschirm nicht gefunden (NONE)", target)
	}
	col, row, ok := parseCoarseCell(coarseChoice)
	if !ok {
		return GroundResult{}, fmt.Errorf("ungültige Stufe-1-Zelle: %q", coarseChoice)
	}

	// Stage 2: Crop a generous 3x3-cell window around the winning coarse cell from the ORIGINAL full-res RGBA!
	cropRect := computeZoomCrop(fullW, fullH, col, row)
	cropFull := cropCopy(fullImg, cropRect)
	stage2Img := downscaleCopy(cropFull, 960, 720)
	if drawCursorHalo && cursorRelX >= cropRect.Min.X && cursorRelX < cropRect.Max.X &&
		cursorRelY >= cropRect.Min.Y && cursorRelY < cropRect.Max.Y {
		cx := int(float64(cursorRelX-cropRect.Min.X) * float64(stage2Img.Bounds().Dx()) / float64(cropRect.Dx()))
		cy := int(float64(cursorRelY-cropRect.Min.Y) * float64(stage2Img.Bounds().Dy()) / float64(cropRect.Dy()))
		drawCursorBeacon(stage2Img, cx, cy)
	}
	drawLabeledGrid(stage2Img, fineCols, fineRows, fineCellLabel)

	s2JPEG, err := encodeJPEG(stage2Img, g.opts.JPEGQuality)
	if err != nil {
		return GroundResult{}, err
	}

	fineChoices := make([]string, 0, fineCols*fineRows+1)
	for r := 0; r < fineRows; r++ {
		for c := 0; c < fineCols; c++ {
			fineChoices = append(fineChoices, fineCellLabel(c, r))
		}
	}
	fineChoices = append(fineChoices, "NONE")

	s2Prompt := fmt.Sprintf(
		"Zoomed crop around region %s with a 5x5 numbered grid (1-25 left-to-right, top-to-bottom).%s Which numbered cell is the exact clickable center of: %s? Pick NONE if the target is not visible in this crop.",
		coarseChoice, extra, hint,
	)

	t2 := time.Now()
	fineChoice, fineConf, err := g.askClef(ctx, s2Prompt, s2JPEG, fineChoices)
	s2Ms := float64(time.Since(t2).Microseconds()) / 1000.0
	if err != nil {
		return GroundResult{}, fmt.Errorf("Clef-2 Stufe 2 (Zoom %s) fehlgeschlagen: %w", coarseChoice, err)
	}
	if strings.EqualFold(fineChoice, "NONE") {
		return GroundResult{}, fmt.Errorf("Ziel %q im Detail-Ausschnitt %s nicht gefunden (NONE)", target, coarseChoice)
	}

	fCol, fRow, ok := parseFineCell(fineChoice)
	if !ok {
		return GroundResult{}, fmt.Errorf("ungültige Stufe-2-Zelle: %q", fineChoice)
	}

	relX := cropRect.Min.X + int((float64(fCol)+0.5)*float64(cropRect.Dx())/float64(fineCols))
	relY := cropRect.Min.Y + int((float64(fRow)+0.5)*float64(cropRect.Dy())/float64(fineRows))

	return GroundResult{
		ScreenX:    originX + relX,
		ScreenY:    originY + relY,
		Source:     "clef2_grid",
		CoarseCell: coarseChoice,
		FineCell:   fineChoice,
		Confidence: (coarseConf + fineConf) / 2.0,
		LatencyMs:  float64(time.Since(tTotal).Microseconds()) / 1000.0,
		Stage1Ms:   s1Ms,
		Stage2Ms:   s2Ms,
		TargetHint: hint,
	}, nil
}

func (g *Clef2Grounder) askClef(ctx context.Context, state string, imgJPEG []byte, choices []string) (string, float64, error) {
	criteria := make(map[string]string, len(choices))
	for _, c := range choices {
		if c == "NONE" {
			criteria[c] = "Target UI element is clearly not visible on screen"
		} else {
			criteria[c] = "Grid cell " + c
		}
	}
	dataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(imgJPEG)
	reqPayload := map[string]any{
		"state":  state,
		"images": []string{dataURL},
		"questions": map[string]any{
			"cell": map[string]any{
				"type":         "choice",
				"instructions": "Select the exact grid cell containing the clickable center of the requested UI element.",
				"criteria":     criteria,
			},
		},
	}
	raw, err := json.Marshal(reqPayload)
	if err != nil {
		return "", 0, err
	}
	endpoint := fmt.Sprintf(
		"https://api.cloudflare.com/client/v4/accounts/%s/ai/run/%s",
		g.opts.AccountID, g.opts.Model,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", 0, err
	}
	req.Header.Set("Authorization", "Bearer "+g.opts.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := g.client.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Success bool `json:"success"`
		Result  struct {
			Answers map[string]struct {
				Choice        string             `json:"choice"`
				Confidence    float64            `json:"confidence"`
				Probabilities map[string]float64 `json:"probabilities"`
			} `json:"answers"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return "", 0, fmt.Errorf("Clef-2 JSON-Fehler: %w", err)
	}
	ans, ok := parsed.Result.Answers["cell"]
	choice := strings.TrimSpace(ans.Choice)
	if !ok || choice == "" {
		return "", 0, errors.New("Clef-2 lieferte leere Antwort")
	}
	conf := ans.Confidence
	if conf <= 0 {
		if p, ok := ans.Probabilities[choice]; ok && p > 0 {
			conf = p
		}
	}
	return choice, conf, nil
}

// SaveClickProof writes a diagnostic PNG with a bright crosshair at (relX, relY) for instant debugging.
func SaveClickProof(fullImg *image.RGBA, relX, relY int, outPath string) error {
	if outPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	vis := downscaleCopy(fullImg, 1280, 800)
	sx := int(float64(relX) * float64(vis.Bounds().Dx()) / float64(fullImg.Bounds().Dx()))
	sy := int(float64(relY) * float64(vis.Bounds().Dy()) / float64(fullImg.Bounds().Dy()))
	drawCircle(vis, sx, sy, 22, 3, color.RGBA{R: 255, G: 55, B: 55, A: 255})
	drawCircle(vis, sx, sy, 5, 5, color.RGBA{R: 255, G: 230, B: 0, A: 255})

	var buf bytes.Buffer
	if err := png.Encode(&buf, vis); err != nil {
		return err
	}
	return os.WriteFile(outPath, buf.Bytes(), 0o644)
}

// TranslateGermanTargetHint enriches German desktop target names with clear visual cues for Clef-2.
func TranslateGermanTargetHint(target string) string {
	t := strings.TrimSpace(target)
	low := strings.ToLower(t)
	cues := map[string]string{
		"chatbox":             `the text typing line ("Ask anything" / message input area, upper part of the chat box, NOT the model dropdown or toolbar below)`,
		"chat":                `the text typing line ("Ask anything" / message input area, upper part of the chat box, NOT the model dropdown or toolbar below)`,
		"textfeld":            `text input box / message composer field`,
		"eingabefeld":         `text input box / message composer field`,
		"suchfeld":            `search input box (text field, NOT camera/lens/microphone icon)`,
		"suche":               `search input box or search button (NOT camera/lens icon)`,
		"suchleiste":          `search input bar (NOT camera/lens icon)`,
		"absenden":            `send message arrow button`,
		"senden":              `send message button / arrow icon`,
		"einstellungen":       `settings gear icon or Settings button`,
		"schließen":           `close X button`,
		"schliessen":          `close X button`,
		"minimieren":          `window minimize button`,
		"maximieren":          `window maximize button`,
		"neuer chat":          `new chat / plus (+) button`,
		"neue unterhaltung":   `new conversation / plus (+) button`,
		"neuer tab":           `new browser tab plus (+) button`,
		"adressleiste":        `browser URL address bar at the top`,
		"erstes ergebnis":     `first organic blue link search result`,
		"erstes suchergebnis": `first organic blue link search result`,
		"anmelden":            `Sign in / Login button`,
		"speichern":           `Save button`,
		"abbrechen":           `Cancel button`,
		"weiter":              `Next / Continue button`,
		"zurück":              `Back arrow button`,
		"zurueck":             `Back arrow button`,
	}
	if cue, ok := cues[low]; ok {
		return fmt.Sprintf("%s (%q)", cue, t)
	}
	return fmt.Sprintf("UI element %q", t)
}

func coarseCellLabel(col, row int) string {
	return fmt.Sprintf("%c%d", 'A'+col, row+1)
}

func parseCoarseCell(s string) (col, row int, ok bool) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) != 2 {
		return 0, 0, false
	}
	c := int(s[0] - 'A')
	r := int(s[1] - '1')
	if c < 0 || c >= coarseCols || r < 0 || r >= coarseRows {
		return 0, 0, false
	}
	return c, r, true
}

func fineCellLabel(col, row int) string {
	return strconv.Itoa(row*fineCols + col + 1)
}

func parseFineCell(s string) (col, row int, ok bool) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > fineCols*fineRows {
		return 0, 0, false
	}
	idx := n - 1
	return idx % fineCols, idx / fineCols, true
}

func computeZoomCrop(fullW, fullH, col, row int) image.Rectangle {
	cellW := float64(fullW) / float64(coarseCols)
	cellH := float64(fullH) / float64(coarseRows)
	// Pad by 0.65 cell in every direction (~2.3x2.3 coarse cells) so boundary elements stay intact.
	x0 := int(math.Floor((float64(col) - 0.65) * cellW))
	y0 := int(math.Floor((float64(row) - 0.65) * cellH))
	x1 := int(math.Ceil((float64(col) + 1.65) * cellW))
	y1 := int(math.Ceil((float64(row) + 1.65) * cellH))
	if x0 < 0 {
		x0 = 0
	}
	if y0 < 0 {
		y0 = 0
	}
	if x1 > fullW {
		x1 = fullW
	}
	if y1 > fullH {
		y1 = fullH
	}
	return image.Rect(x0, y0, x1, y1)
}

func drawLabeledGrid(img *image.RGBA, cols, rows int, labelFn func(c, r int) string) {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	lineCol := color.RGBA{R: 0, G: 225, B: 255, A: 255}
	badgeBg := color.RGBA{R: 12, G: 16, B: 24, A: 255}
	badgeFg := color.RGBA{R: 255, G: 245, B: 110, A: 255}

	for c := 1; c < cols; c++ {
		x := c * w / cols
		for y := 0; y < h; y++ {
			img.SetRGBA(x, y, lineCol)
			if x+1 < w {
				img.SetRGBA(x+1, y, lineCol)
			}
		}
	}
	for r := 1; r < rows; r++ {
		y := r * h / rows
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, lineCol)
			if y+1 < h {
				img.SetRGBA(x, y+1, lineCol)
			}
		}
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			lbl := labelFn(c, r)
			x0 := c*w/cols + 6
			y0 := r*h/rows + 6
			scale := 2
			bw := len(lbl)*6*scale + 8
			bh := 7*scale + 6
			fillRect(img, x0, y0, bw, bh, badgeBg)
			drawGridText(img, x0+4, y0+3, scale, lbl, badgeFg)
		}
	}
}

func drawCursorBeacon(img *image.RGBA, cx, cy int) {
	drawCircle(img, cx, cy, 24, 3, color.RGBA{R: 255, G: 0, B: 220, A: 255})
	drawCircle(img, cx, cy, 4, 4, color.RGBA{R: 255, G: 255, B: 255, A: 255})
}

func drawCircle(img *image.RGBA, cx, cy, radius, thickness int, col color.RGBA) {
	b := img.Bounds()
	rOut := float64(radius)
	rIn := float64(radius - thickness)
	if rIn < 0 {
		rIn = 0
	}
	for y := cy - radius; y <= cy+radius; y++ {
		if y < b.Min.Y || y >= b.Max.Y {
			continue
		}
		for x := cx - radius; x <= cx+radius; x++ {
			if x < b.Min.X || x >= b.Max.X {
				continue
			}
			d := math.Hypot(float64(x-cx), float64(y-cy))
			if d >= rIn && d <= rOut {
				img.SetRGBA(x, y, col)
			}
		}
	}
}

func fillRect(img *image.RGBA, x, y, w, h int, col color.RGBA) {
	b := img.Bounds()
	for py := y; py < y+h; py++ {
		if py < b.Min.Y || py >= b.Max.Y {
			continue
		}
		for px := x; px < x+w; px++ {
			if px < b.Min.X || px >= b.Max.X {
				continue
			}
			img.SetRGBA(px, py, col)
		}
	}
}

var gridFont = map[rune][7]byte{
	'A': {0x0E, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'B': {0x1E, 0x11, 0x11, 0x1E, 0x11, 0x11, 0x1E},
	'C': {0x0E, 0x11, 0x10, 0x10, 0x10, 0x11, 0x0E},
	'D': {0x1C, 0x12, 0x11, 0x11, 0x11, 0x12, 0x1C},
	'E': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x1F},
	'F': {0x1F, 0x10, 0x10, 0x1E, 0x10, 0x10, 0x10},
	'G': {0x0E, 0x11, 0x10, 0x17, 0x11, 0x11, 0x0F},
	'H': {0x11, 0x11, 0x11, 0x1F, 0x11, 0x11, 0x11},
	'0': {0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E},
	'1': {0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E},
	'2': {0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F},
	'3': {0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E},
	'4': {0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02},
	'5': {0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E},
	'6': {0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E},
	'7': {0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08},
	'8': {0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E},
	'9': {0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C},
}

func drawGridText(img *image.RGBA, x, y, scale int, s string, col color.RGBA) {
	b := img.Bounds()
	curX := x
	for _, r := range s {
		g, ok := gridFont[r]
		if !ok {
			curX += 6 * scale
			continue
		}
		for row := 0; row < 7; row++ {
			bits := g[row]
			for colIdx := 0; colIdx < 5; colIdx++ {
				if bits&(1<<(4-colIdx)) != 0 {
					for sy := 0; sy < scale; sy++ {
						for sx := 0; sx < scale; sx++ {
							px := curX + colIdx*scale + sx
							py := y + row*scale + sy
							if px >= b.Min.X && px < b.Max.X && py >= b.Min.Y && py < b.Max.Y {
								img.SetRGBA(px, py, col)
							}
						}
					}
				}
			}
		}
		curX += 6 * scale
	}
}

// EncodeFrameJPEG downscales an RGBA screenshot within maxW×maxH and encodes it as JPEG.
func EncodeFrameJPEG(src *image.RGBA, maxW, maxH, quality int) ([]byte, error) {
	if src == nil {
		return nil, errors.New("leeres Bild")
	}
	scaled := downscaleCopy(src, maxW, maxH)
	return encodeJPEG(scaled, quality)
}

func downscaleCopy(src *image.RGBA, maxW, maxH int) *image.RGBA {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	if sw <= 0 || sh <= 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	scale := 1.0
	if sw > maxW || sh > maxH {
		sx := float64(maxW) / float64(sw)
		sy := float64(maxH) / float64(sh)
		if sx < sy {
			scale = sx
		} else {
			scale = sy
		}
	}
	dw := int(math.Max(1, math.Round(float64(sw)*scale)))
	dh := int(math.Max(1, math.Round(float64(sh)*scale)))
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	xRatio := float64(sw) / float64(dw)
	yRatio := float64(sh) / float64(dh)
	for y := 0; y < dh; y++ {
		sy := int(float64(y)*yRatio) + sb.Min.Y
		if sy >= sb.Max.Y {
			sy = sb.Max.Y - 1
		}
		srcRow := (sy - sb.Min.Y) * src.Stride
		dstRow := y * dst.Stride
		for x := 0; x < dw; x++ {
			sx := int(float64(x)*xRatio) + sb.Min.X
			if sx >= sb.Max.X {
				sx = sb.Max.X - 1
			}
			si := srcRow + (sx-sb.Min.X)*4
			di := dstRow + x*4
			dst.Pix[di] = src.Pix[si]
			dst.Pix[di+1] = src.Pix[si+1]
			dst.Pix[di+2] = src.Pix[si+2]
			dst.Pix[di+3] = 255
		}
	}
	return dst
}

func cropCopy(src *image.RGBA, r image.Rectangle) *image.RGBA {
	r = r.Intersect(src.Bounds())
	if r.Empty() {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	w, h := r.Dx(), r.Dy()
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		srcOff := src.PixOffset(r.Min.X, r.Min.Y+y)
		dstOff := out.PixOffset(0, y)
		copy(out.Pix[dstOff:dstOff+w*4], src.Pix[srcOff:srcOff+w*4])
	}
	return out
}

func encodeJPEG(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	buf.Grow(96 * 1024)
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
