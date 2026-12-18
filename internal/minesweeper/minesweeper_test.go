package minesweeper

import (
	"math"
	"math/rand"
	"testing"
)

// Brett-Notation für Tests, zeilenweise:
// '.' verdeckt, 'F' Flagge, '0'..'8' aufgedeckte Zahl.
func boardFromRows(t *testing.T, totalMines int, rows ...string) *Board {
	t.Helper()
	h := len(rows)
	w := len(rows[0])
	b := NewBoard(w, h, totalMines)
	for y, row := range rows {
		if len(row) != w {
			t.Fatalf("Zeile %d hat Länge %d, erwartet %d", y, len(row), w)
		}
		for x, ch := range row {
			switch {
			case ch == '.':
				b.Set(Pos{x, y}, Cell{State: Hidden})
			case ch == 'F':
				b.Set(Pos{x, y}, Cell{State: Flagged})
			case ch >= '0' && ch <= '8':
				b.Set(Pos{x, y}, Cell{State: Revealed, Number: int(ch - '0')})
			default:
				t.Fatalf("unbekanntes Zeichen %q", ch)
			}
		}
	}
	return b
}

func contains(ps []Pos, want Pos) bool {
	for _, p := range ps {
		if p == want {
			return true
		}
	}
	return false
}

func TestSafeFlagForced(t *testing.T) {
	// 1 in der Ecke, nur ein verdeckter Nachbar: sichere Mine.
	b := boardFromRows(t, 1,
		"1.",
		"00",
	)
	an := b.Analyze()
	if !an.Consistent {
		t.Fatal("Brett muss konsistent sein")
	}
	if !contains(an.SafeFlags, Pos{1, 0}) {
		t.Fatalf("SafeFlags = %v, erwartet (1,0)", an.SafeFlags)
	}
	move, ok := b.NextMove()
	if !ok || move.Action != Flag || move.Pos != (Pos{1, 0}) || !move.Certain {
		t.Fatalf("NextMove = %+v, %v", move, ok)
	}
}

func TestSafeRevealForced(t *testing.T) {
	// 1 mit bereits markierter Mine: alle anderen Nachbarn sicher.
	b := boardFromRows(t, 1,
		"F1.",
		"11.",
		"...",
	)
	an := b.Analyze()
	for _, p := range []Pos{{2, 0}, {2, 1}, {0, 2}, {1, 2}, {2, 2}} {
		if !contains(an.SafeReveals, p) {
			t.Fatalf("SafeReveals = %v, %s fehlt", an.SafeReveals, p)
		}
	}
	move, ok := b.NextMove()
	if !ok || move.Action != Reveal || !move.Certain || move.Probability != 0 {
		t.Fatalf("NextMove = %+v, %v", move, ok)
	}
}

func TestSubsetReasoning(t *testing.T) {
	// Klassisches 1-2-Muster: (0,0)+(1,0)=1, (0,0)+(1,0)+(2,0)=2
	// erzwingt Mine auf (2,0) — braucht Constraint-Kombination,
	// keine Einzelregel.
	b := boardFromRows(t, 2,
		"...",
		"121",
		"000",
	)
	an := b.Analyze()
	if !contains(an.SafeFlags, Pos{2, 0}) || !contains(an.SafeFlags, Pos{0, 0}) {
		t.Fatalf("SafeFlags = %v, erwartet (0,0) und (2,0) per Subset-Schluss", an.SafeFlags)
	}
	if !contains(an.SafeReveals, Pos{1, 0}) {
		t.Fatalf("SafeReveals = %v, erwartet (1,0)", an.SafeReveals)
	}
}

func TestFiftyFifty(t *testing.T) {
	// Eine Mine, zwei gleichwertige Felder: echte 50/50.
	b := boardFromRows(t, 1,
		"..",
		"11",
	)
	an := b.Analyze()
	if len(an.SafeReveals) != 0 || len(an.SafeFlags) != 0 {
		t.Fatalf("keine sicheren Züge erwartet, bekam reveals=%v flags=%v",
			an.SafeReveals, an.SafeFlags)
	}
	for _, p := range []Pos{{0, 0}, {1, 0}} {
		if math.Abs(an.Probability[p]-0.5) > 1e-9 {
			t.Fatalf("P%s = %f, erwartet 0.5", p, an.Probability[p])
		}
	}
	move, ok := b.NextMove()
	if !ok || move.Certain || math.Abs(move.Probability-0.5) > 1e-9 {
		t.Fatalf("NextMove = %+v, %v", move, ok)
	}
}

func TestGlobalMineCountWeighting(t *testing.T) {
	// Zwei getrennte 50/50-Paare, aber nur 2 Minen insgesamt:
	// jedes Feld bleibt 50 %. Mit nur 1 Mine insgesamt wäre das Brett
	// widersprüchlich — die globale Minenzahl muss zählen.
	b := boardFromRows(t, 9,
		"..F..",
		"36F63",
		"FFFFF",
	)
	an := b.Analyze()
	if !an.Consistent {
		t.Fatal("konsistent erwartet")
	}
	for _, p := range []Pos{{0, 0}, {1, 0}, {3, 0}, {4, 0}} {
		if math.Abs(an.Probability[p]-0.5) > 1e-9 {
			t.Fatalf("P%s = %f, erwartet 0.5", p, an.Probability[p])
		}
	}
	b2 := boardFromRows(t, 8,
		"..F..",
		"36F63",
		"FFFFF",
	)
	if b2.Analyze().Consistent {
		t.Fatal("1 Mine für zwei erzwungene Paare muss widersprüchlich sein")
	}
}

func TestInconsistentBoard(t *testing.T) {
	b := boardFromRows(t, 1,
		"2.",
		"00",
	)
	if b.Analyze().Consistent {
		t.Fatal("2 mit nur einem verdeckten Nachbarn ist widersprüchlich")
	}
	if _, ok := b.NextMove(); ok {
		t.Fatal("kein Zug auf widersprüchlichem Brett")
	}
}

func TestBackgroundProbability(t *testing.T) {
	// Keine Zahl aufgedeckt: 2 Minen auf 9 Feldern, jedes Feld 2/9.
	b := boardFromRows(t, 2,
		"...",
		"...",
		"...",
	)
	an := b.Analyze()
	for p, prob := range an.Probability {
		if math.Abs(prob-2.0/9.0) > 1e-9 {
			t.Fatalf("P%s = %f, erwartet %f", p, prob, 2.0/9.0)
		}
	}
}

// --- Simulation kompletter Spiele ---

type game struct {
	w, h, mines int
	mine        map[Pos]bool
	board       *Board
}

func newGame(rng *rand.Rand, w, h, mines int, first Pos) *game {
	g := &game{w: w, h: h, mines: mines, mine: map[Pos]bool{},
		board: NewBoard(w, h, mines)}
	// Erster Klick garantiert sicher inkl. Nachbarn, wie in echten Spielen.
	safe := map[Pos]bool{first: true}
	for _, q := range g.board.neighbors(first) {
		safe[q] = true
	}
	for len(g.mine) < mines {
		p := Pos{rng.Intn(w), rng.Intn(h)}
		if !safe[p] {
			g.mine[p] = true
		}
	}
	return g
}

func (g *game) number(p Pos) int {
	n := 0
	for _, q := range g.board.neighbors(p) {
		if g.mine[q] {
			n++
		}
	}
	return n
}

// reveal deckt auf, mit Flood-Fill bei 0. Rückgabe false = Mine getroffen.
func (g *game) reveal(p Pos) bool {
	if g.mine[p] {
		return false
	}
	stack := []Pos{p}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if g.board.At(cur).State == Revealed {
			continue
		}
		n := g.number(cur)
		g.board.Set(cur, Cell{State: Revealed, Number: n})
		if n == 0 {
			for _, q := range g.board.neighbors(cur) {
				if g.board.At(q).State == Hidden && !g.mine[q] {
					stack = append(stack, q)
				}
			}
		}
	}
	return true
}

func (g *game) won() bool {
	revealed := 0
	for _, c := range g.board.Cells {
		if c.State == Revealed {
			revealed++
		}
	}
	return revealed == g.w*g.h-g.mines
}

// play spielt ein komplettes Spiel nur mit Solver-Zügen.
// Rückgabe: gewonnen, Zahl der Züge, Zahl der Ratezüge.
func play(t *testing.T, rng *rand.Rand, w, h, mines int) (bool, int, int) {
	t.Helper()
	first := Pos{w / 2, h / 2}
	g := newGame(rng, w, h, mines, first)
	if !g.reveal(first) {
		t.Fatal("erster Klick darf nie eine Mine sein")
	}
	moves, guesses := 0, 0
	for !g.won() {
		move, ok := g.board.NextMove()
		if !ok {
			t.Fatalf("Solver findet keinen Zug, Spiel aber nicht gewonnen (Züge=%d)", moves)
		}
		moves++
		if moves > w*h*2 {
			t.Fatalf("zu viele Züge (%d), Schleife?", moves)
		}
		if !move.Certain {
			guesses++
		}
		switch move.Action {
		case Flag:
			if !g.mine[move.Pos] {
				t.Fatalf("sichere Flagge auf minenfreiem Feld %s (certain=%v)", move.Pos, move.Certain)
			}
			g.board.Set(move.Pos, Cell{State: Flagged})
		case Reveal:
			if move.Certain && g.mine[move.Pos] {
				t.Fatalf("sicherer Zug %s war eine Mine — Solver-Beweis falsch", move.Pos)
			}
			if !g.reveal(move.Pos) {
				return false, moves, guesses
			}
		}
	}
	return true, moves, guesses
}

func TestSimulatedGamesBeginner(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	wins, totalGuesses := 0, 0
	const games = 200
	for i := 0; i < games; i++ {
		won, _, guesses := play(t, rng, 9, 9, 10)
		if won {
			wins++
		}
		totalGuesses += guesses
	}
	t.Logf("Anfänger 9x9/10: %d/%d gewonnen, %.2f Ratezüge/Spiel",
		wins, games, float64(totalGuesses)/games)
	// Exakter Solver muss Anfänger-Bretter fast immer lösen;
	// Verluste nur durch echte 50/50.
	if wins < games*85/100 {
		t.Fatalf("nur %d/%d Siege, Solver zu schwach", wins, games)
	}
}

func TestSimulatedGamesIntermediate(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	wins := 0
	const games = 50
	for i := 0; i < games; i++ {
		won, _, _ := play(t, rng, 16, 16, 40)
		if won {
			wins++
		}
	}
	t.Logf("Fortgeschritten 16x16/40: %d/%d gewonnen", wins, games)
	if wins < games*60/100 {
		t.Fatalf("nur %d/%d Siege, Solver zu schwach", wins, games)
	}
}
