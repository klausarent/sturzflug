// Package wavtest ist der WAV-Testmodus für die 3×-Regel des
// Testkatalogs: Statt Mikrofon speist der Client vorbereitete
// WAV-Dateien (Fish-Klonstimme, 16 kHz Mono PCM16 laut Katalog) in
// dieselbe Kette ein — Sprecher-Gate, STT, Decision-Lane laufen
// echt, nur die Audio-Quelle ist die Datei. Kein Ton wird über
// Lautsprecher ausgegeben.
//
// Dieses Paket ist reine Logik: WAV dekodieren (PCM16, mono/stereo,
// beliebige Rate → 16 kHz mono), Testfälle aus einem Ordner laden
// (Szenario-ID.wav + optionale Szenario-ID.txt mit Soll-Transkript),
// Wiederholungen für die 3×-Regel planen und Transkripte per
// Wortfehlerrate (WER) gegen das Soll vergleichen.
package wavtest

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// TargetRate ist die Rate der Audio-Kette (16 kHz mono PCM16).
const TargetRate = 16000

// Audio ist dekodiertes, auf 16 kHz mono normalisiertes Audio.
type Audio struct {
	Samples  []int16
	Rate     int // immer TargetRate
	Channels int // immer 1
	DurSec   float64
	Peak     float64 // 0..1
}

// DecodeWAV liest eine PCM16-WAV-Datei (RIFF, fmt + data Chunks,
// Zusatz-Chunks werden übersprungen) und normalisiert auf
// 16 kHz mono. Andere Formate (Float, 8/24 Bit, komprimiert)
// werden ehrlich abgelehnt statt falsch interpretiert.
func DecodeWAV(data []byte) (*Audio, error) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, fmt.Errorf("keine RIFF/WAVE-Datei")
	}
	var (
		format, channels, bits int
		rate                   int
		pcm                    []byte
	)
	for off := 12; off+8 <= len(data); {
		id := string(data[off : off+4])
		size := int(binary.LittleEndian.Uint32(data[off+4:]))
		body := off + 8
		if size < 0 || body+size > len(data) {
			return nil, fmt.Errorf("Chunk %q abgeschnitten", id)
		}
		switch id {
		case "fmt ":
			if size < 16 {
				return nil, fmt.Errorf("fmt-Chunk zu klein")
			}
			format = int(binary.LittleEndian.Uint16(data[body:]))
			channels = int(binary.LittleEndian.Uint16(data[body+2:]))
			rate = int(binary.LittleEndian.Uint32(data[body+4:]))
			bits = int(binary.LittleEndian.Uint16(data[body+14:]))
		case "data":
			pcm = data[body : body+size]
		}
		off = body + size
		if size%2 == 1 {
			off++ // Chunks sind wort-ausgerichtet
		}
	}
	if format != 1 || bits != 16 {
		return nil, fmt.Errorf("nur PCM16 unterstützt (Format %d, %d Bit) — Datei bitte als PCM16 exportieren", format, bits)
	}
	if channels < 1 || channels > 2 || rate <= 0 {
		return nil, fmt.Errorf("ungültige Kanäle/Rate: %d Kanäle, %d Hz", channels, rate)
	}
	if len(pcm) == 0 {
		return nil, fmt.Errorf("keine Audiodaten")
	}
	frames := len(pcm) / (2 * channels)
	if frames == 0 {
		return nil, fmt.Errorf("keine vollständigen Samples")
	}
	mono := make([]int16, frames)
	for i := 0; i < frames; i++ {
		sum := 0
		for c := 0; c < channels; c++ {
			sum += int(int16(binary.LittleEndian.Uint16(pcm[(i*channels+c)*2:])))
		}
		mono[i] = int16(sum / channels)
	}
	samples := resampleLinear(mono, rate, TargetRate)
	if len(samples) == 0 {
		return nil, fmt.Errorf("Audio zu kurz für 16 kHz")
	}
	peak := 0.0
	for _, s := range samples {
		if v := math.Abs(float64(s)) / 32768.0; v > peak {
			peak = v
		}
	}
	return &Audio{
		Samples:  samples,
		Rate:     TargetRate,
		Channels: 1,
		DurSec:   float64(len(samples)) / TargetRate,
		Peak:     peak,
	}, nil
}

// resampleLinear: lineare Interpolation. Für Testmaterial (klare
// Klonstimme) ausreichend; kein Ersatz für den Mikrofon-Pfad.
func resampleLinear(in []int16, fromRate, toRate int) []int16 {
	if fromRate == toRate || len(in) == 0 {
		return append([]int16(nil), in...)
	}
	outLen := int(float64(len(in)) * float64(toRate) / float64(fromRate))
	out := make([]int16, outLen)
	for i := range out {
		pos := float64(i) * float64(fromRate) / float64(toRate)
		lo := int(pos)
		frac := pos - float64(lo)
		hi := lo + 1
		if hi >= len(in) {
			hi = len(in) - 1
		}
		out[i] = int16(float64(in[lo])*(1-frac) + float64(in[hi])*frac)
	}
	return out
}

// EncodeWAV16kMono verpackt Samples als WAV, wie es die STT-Kette
// vom Mikrofon bekommt.
func EncodeWAV16kMono(samples []int16) []byte {
	dataLen := len(samples) * 2
	out := make([]byte, 44+dataLen)
	copy(out[0:], "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(36+dataLen))
	copy(out[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(out[16:], 16)
	binary.LittleEndian.PutUint16(out[20:], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:], 1) // mono
	binary.LittleEndian.PutUint32(out[24:], TargetRate)
	binary.LittleEndian.PutUint32(out[28:], TargetRate*2)
	binary.LittleEndian.PutUint16(out[32:], 2)
	binary.LittleEndian.PutUint16(out[34:], 16)
	copy(out[36:], "data")
	binary.LittleEndian.PutUint32(out[40:], uint32(dataLen))
	for i, s := range samples {
		binary.LittleEndian.PutUint16(out[44+i*2:], uint16(s))
	}
	return out
}

// Case ist ein Testfall: WAV-Datei plus optionales Soll-Transkript
// aus der gleichnamigen .txt daneben (Katalog: Referenz daneben).
type Case struct {
	ID       string // Dateiname ohne Endung, z. B. "T-05"
	WAVPath  string
	Expected string // Soll-Transkript, "" wenn keine .txt vorhanden
}

// LoadCases lädt alle *.wav eines Ordners, sortiert nach ID.
func LoadCases(dir string) ([]Case, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var cases []Case
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".wav") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		c := Case{ID: id, WAVPath: filepath.Join(dir, e.Name())}
		if txt, err := os.ReadFile(filepath.Join(dir, id+".txt")); err == nil {
			c.Expected = strings.TrimSpace(string(txt))
		}
		cases = append(cases, c)
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].ID < cases[j].ID })
	if len(cases) == 0 {
		return nil, fmt.Errorf("keine .wav-Dateien in %s", dir)
	}
	return cases, nil
}

// Run ist ein geplanter Einzellauf (Fall × Wiederholung).
type Run struct {
	Case  Case
	Index int // 1-basiert
	Total int
}

// PlanRuns plant jeden Fall repeat-mal hintereinander (3×-Regel:
// erst 3 korrekte Läufe in Folge zählen als bestanden).
func PlanRuns(cases []Case, repeat int) []Run {
	if repeat < 1 {
		repeat = 1
	}
	var runs []Run
	for _, c := range cases {
		for i := 1; i <= repeat; i++ {
			runs = append(runs, Run{Case: c, Index: i, Total: repeat})
		}
	}
	return runs
}

// WordErrorRate vergleicht Ist- mit Soll-Transkript (gefaltet:
// Kleinschreibung, Satzzeichen entfernt). 0 = wortgleich.
func WordErrorRate(expected, got string) float64 {
	exp := words(expected)
	if len(exp) == 0 {
		return 0
	}
	g := words(got)
	// Levenshtein über Wörter.
	prev := make([]int, len(g)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(exp); i++ {
		cur := make([]int, len(g)+1)
		cur[0] = i
		for j := 1; j <= len(g); j++ {
			cost := 1
			if exp[i-1] == g[j-1] {
				cost = 0
			}
			cur[j] = min3(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return float64(prev[len(g)]) / float64(len(exp))
}

func words(s string) []string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if r == 'ä' || r == 'ö' || r == 'ü' || r == 'ß' ||
			(r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == ' ' {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return strings.Fields(b.String())
}

func min3(a, b, c int) int {
	m := a
	if b < m {
		m = b
	}
	if c < m {
		m = c
	}
	return m
}
