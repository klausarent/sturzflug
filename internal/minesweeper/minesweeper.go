// Package minesweeper ist ein deterministischer Minesweeper-Solver.
//
// Minesweeper braucht keine Modell-Intelligenz: Es ist ein
// Constraint-Problem. Der Solver bestimmt sichere Felder und sichere
// Minen exakt (Enumeration der Frontier-Komponenten unter der globalen
// Minenzahl) und rechnet für echte 50/50-Fälle Wahrscheinlichkeiten.
// Reine Logik, keine GUI-Abhängigkeit, damit überall testbar.
//
// GUI-Anbindung: Ein BoardReader liest den Brettzustand (UIA oder
// Screenshot-Klassifikation), ein Clicker führt Züge aus. Diese
// Schnittstellen sind hier definiert, aber bewusst nicht implementiert:
// Wie das konkrete Minesweeper auf Klaus' Windows seine Felder
// exponiert (UIA-Elemente, Canvas, Web-App), muss am echten Fenster
// geprüft werden, nicht geraten.
package minesweeper

import (
	"fmt"
	"math"
	"sort"
)

// CellState ist der sichtbare Zustand eines Feldes.
type CellState int

const (
	Hidden   CellState = iota // verdeckt, nicht markiert
	Flagged                   // als Mine markiert
	Revealed                  // aufgedeckt, Number gilt
)

// Cell ist ein Feld des Bretts.
type Cell struct {
	State  CellState
	Number int // nur bei Revealed: 0..8 benachbarte Minen
}

// Pos ist eine Brettposition, X=Spalte, Y=Zeile, 0-basiert.
type Pos struct{ X, Y int }

func (p Pos) String() string { return fmt.Sprintf("(%d,%d)", p.X, p.Y) }

// Board ist der sichtbare Brettzustand.
type Board struct {
	Width, Height int
	TotalMines    int
	Cells         []Cell // zeilenweise, Index = Y*Width+X
}

// NewBoard erzeugt ein leeres, komplett verdecktes Brett.
func NewBoard(width, height, totalMines int) *Board {
	return &Board{Width: width, Height: height, TotalMines: totalMines,
		Cells: make([]Cell, width*height)}
}

func (b *Board) idx(p Pos) int { return p.Y*b.Width + p.X }
func (b *Board) in(p Pos) bool { return p.X >= 0 && p.Y >= 0 && p.X < b.Width && p.Y < b.Height }

// At liefert die Zelle an p.
func (b *Board) At(p Pos) Cell { return b.Cells[b.idx(p)] }

// Set setzt die Zelle an p.
func (b *Board) Set(p Pos, c Cell) { b.Cells[b.idx(p)] = c }

func (b *Board) neighbors(p Pos) []Pos {
	var out []Pos
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			q := Pos{p.X + dx, p.Y + dy}
			if b.in(q) {
				out = append(out, q)
			}
		}
	}
	return out
}

// Action ist ein Zugvorschlag.
type Action int

const (
	Reveal Action = iota // Feld aufdecken (Linksklick)
	Flag                 // Feld als Mine markieren (Rechtsklick)
)

func (a Action) String() string {
	if a == Flag {
		return "flag"
	}
	return "reveal"
}

// Move ist ein begründeter Zugvorschlag.
type Move struct {
	Action      Action
	Pos         Pos
	Probability float64 // Minenwahrscheinlichkeit des Feldes, 0..1
	Certain     bool    // logisch erzwungen, kein Risiko
	Reason      string  // deutsche Begründung
}

// Analysis ist das Ergebnis der Brettanalyse.
type Analysis struct {
	SafeReveals []Pos           // garantiert minenfrei
	SafeFlags   []Pos           // garantiert Minen
	Probability map[Pos]float64 // Minenwahrscheinlichkeit aller verdeckten, unmarkierten Felder
	Consistent  bool            // false, wenn der Brettzustand widersprüchlich ist
}

// constraint: Genau need der vars sind Minen.
type constraint struct {
	vars []Pos
	need int
}

func (b *Board) constraints() ([]constraint, int, bool) {
	flagged := 0
	var cons []constraint
	for y := 0; y < b.Height; y++ {
		for x := 0; x < b.Width; x++ {
			p := Pos{x, y}
			c := b.At(p)
			if c.State == Flagged {
				flagged++
				continue
			}
			if c.State != Revealed || c.Number == 0 {
				continue
			}
			var vars []Pos
			flags := 0
			for _, q := range b.neighbors(p) {
				switch b.At(q).State {
				case Hidden:
					vars = append(vars, q)
				case Flagged:
					flags++
				}
			}
			need := c.Number - flags
			if need < 0 || need > len(vars) {
				return nil, flagged, false
			}
			if len(vars) > 0 {
				cons = append(cons, constraint{vars: vars, need: need})
			}
		}
	}
	return cons, flagged, true
}

// Analyze berechnet exakte Minenwahrscheinlichkeiten.
//
// Verfahren: Frontier-Felder (verdeckt, an eine Zahl grenzend) werden in
// unabhängige Komponenten zerlegt. Jede Komponente wird vollständig
// enumeriert (mit Constraint-Pruning), gezählt nach verwendeten Minen.
// Die Komponenten werden mit der globalen Restminenzahl und den
// Nicht-Frontier-Feldern kombinatorisch gewichtet. Damit sind
// Wahrscheinlichkeit 0 und 1 echte Beweise, keine Heuristik.
func (b *Board) Analyze() Analysis {
	cons, flagged, ok := b.constraints()
	remaining := b.TotalMines - flagged
	var hidden []Pos
	for y := 0; y < b.Height; y++ {
		for x := 0; x < b.Width; x++ {
			p := Pos{x, y}
			if b.At(p).State == Hidden {
				hidden = append(hidden, p)
			}
		}
	}
	if !ok || remaining < 0 || remaining > len(hidden) {
		return Analysis{Probability: map[Pos]float64{}, Consistent: false}
	}

	frontier := map[Pos]bool{}
	for _, c := range cons {
		for _, v := range c.vars {
			frontier[v] = true
		}
	}
	var background []Pos
	for _, p := range hidden {
		if !frontier[p] {
			background = append(background, p)
		}
	}

	components := splitComponents(cons)

	// Pro Komponente: ways[k] = Zahl gültiger Belegungen mit k Minen,
	// mineWays[pos][k] = davon Belegungen, in denen pos Mine ist.
	type compResult struct {
		vars     []Pos
		ways     []float64
		mineWays map[Pos][]float64
	}
	var comps []compResult
	for _, comp := range components {
		vars, ways, mineWays := enumerateComponent(comp)
		if totalWays(ways) == 0 {
			return Analysis{Probability: map[Pos]float64{}, Consistent: false}
		}
		comps = append(comps, compResult{vars, ways, mineWays})
	}

	// Faltung aller Komponenten: poly[k] = Belegungen mit insgesamt k Frontier-Minen.
	poly := []float64{1}
	for _, c := range comps {
		poly = convolve(poly, c.ways)
	}
	// Gewicht einer Frontier-Belegung mit k Minen: Restminen auf Hintergrund verteilen.
	bgWeight := func(k int) float64 {
		return binom(len(background), remaining-k)
	}
	totalWeight := 0.0
	for k, w := range poly {
		totalWeight += w * bgWeight(k)
	}
	if totalWeight == 0 {
		return Analysis{Probability: map[Pos]float64{}, Consistent: false}
	}

	prob := map[Pos]float64{}
	// Frontier-Wahrscheinlichkeiten: Komponente herausfalten.
	for i, c := range comps {
		others := []float64{1}
		for j, o := range comps {
			if j != i {
				others = convolve(others, o.ways)
			}
		}
		// restWeight[k] = Gewicht, wenn diese Komponente k Minen nutzt.
		restWeight := make([]float64, len(c.ways))
		for k := range c.ways {
			s := 0.0
			for m, w := range others {
				s += w * bgWeight(k+m)
			}
			restWeight[k] = s
		}
		for _, p := range c.vars {
			num := 0.0
			for k, mw := range c.mineWays[p] {
				num += mw * restWeight[k]
			}
			prob[p] = num / totalWeight
		}
	}
	// Hintergrund: symmetrisch, Erwartungswert der Restminen / Felder.
	if len(background) > 0 {
		expBg := 0.0
		for k, w := range poly {
			bg := remaining - k
			if bg >= 0 && bg <= len(background) {
				expBg += w * bgWeight(k) * float64(bg)
			}
		}
		pBg := expBg / totalWeight / float64(len(background))
		for _, p := range background {
			prob[p] = pBg
		}
	}

	an := Analysis{Probability: prob, Consistent: true}
	for _, p := range hidden {
		switch {
		case prob[p] <= 1e-12:
			an.SafeReveals = append(an.SafeReveals, p)
		case prob[p] >= 1-1e-12:
			an.SafeFlags = append(an.SafeFlags, p)
		}
	}
	sortPos(an.SafeReveals)
	sortPos(an.SafeFlags)
	return an
}

// NextMove schlägt den besten Zug vor: erst sichere Aufdeckungen, dann
// sichere Flaggen, sonst das Feld mit der kleinsten Minenwahrscheinlichkeit.
// ok=false heißt: kein Zug möglich (Brett gelöst oder widersprüchlich).
func (b *Board) NextMove() (Move, bool) {
	an := b.Analyze()
	if !an.Consistent {
		return Move{}, false
	}
	if len(an.SafeReveals) > 0 {
		p := an.SafeReveals[0]
		return Move{Action: Reveal, Pos: p, Probability: 0, Certain: true,
			Reason: fmt.Sprintf("Feld %s ist logisch erzwungen minenfrei", p)}, true
	}
	if len(an.SafeFlags) > 0 {
		p := an.SafeFlags[0]
		return Move{Action: Flag, Pos: p, Probability: 1, Certain: true,
			Reason: fmt.Sprintf("Feld %s ist logisch erzwungen eine Mine", p)}, true
	}
	if len(an.Probability) == 0 {
		return Move{}, false
	}
	best := Pos{-1, -1}
	bestP := math.Inf(1)
	// Deterministische Reihenfolge für reproduzierbare Züge.
	keys := make([]Pos, 0, len(an.Probability))
	for p := range an.Probability {
		keys = append(keys, p)
	}
	sortPos(keys)
	for _, p := range keys {
		if an.Probability[p] < bestP-1e-12 {
			bestP = an.Probability[p]
			best = p
		}
	}
	return Move{Action: Reveal, Pos: best, Probability: bestP, Certain: false,
		Reason: fmt.Sprintf("Kein sicherer Zug; Feld %s hat die kleinste Minenwahrscheinlichkeit (%.1f %%)",
			best, bestP*100)}, true
}

// Solved meldet, ob alle minenfreien Felder aufgedeckt sind.
// Dafür muss der Aufrufer die Minen nicht kennen: Aufgedeckt plus
// markiert plus verdeckt ohne sichere Züge genügt nicht als Beweis,
// deshalb zählt Solved nur die klassische Bedingung über die
// Restminenzahl: verdeckte Felder == Restminen.
func (b *Board) Solved() bool {
	flagged, hidden := 0, 0
	for _, c := range b.Cells {
		switch c.State {
		case Flagged:
			flagged++
		case Hidden:
			hidden++
		}
	}
	return hidden == b.TotalMines-flagged
}

// --- GUI-Schnittstellen (Implementierung am echten Fenster) ---

// BoardReader liest den sichtbaren Brettzustand aus der GUI.
type BoardReader interface {
	ReadBoard() (*Board, error)
}

// Clicker führt einen Zug in der GUI aus.
type Clicker interface {
	Click(m Move) error
}

// PlayOneMove ist ein Observe-Act-Schritt: Brett lesen, Zug bestimmen,
// ausführen. Die Schleife darüber (mit loopguard gegen Stuck und
// Budget) gehört in die Engine, nicht in den Solver.
func PlayOneMove(r BoardReader, c Clicker) (Move, bool, error) {
	board, err := r.ReadBoard()
	if err != nil {
		return Move{}, false, err
	}
	move, ok := board.NextMove()
	if !ok {
		return Move{}, false, nil
	}
	if err := c.Click(move); err != nil {
		return move, false, err
	}
	return move, true, nil
}

// --- Enumeration ---

func splitComponents(cons []constraint) [][]constraint {
	// Union-Find über Felder, die in einem Constraint gemeinsam vorkommen.
	parent := map[Pos]Pos{}
	var find func(Pos) Pos
	find = func(p Pos) Pos {
		if parent[p] == p {
			return p
		}
		parent[p] = find(parent[p])
		return parent[p]
	}
	for _, c := range cons {
		for _, v := range c.vars {
			if _, ok := parent[v]; !ok {
				parent[v] = v
			}
		}
		for _, v := range c.vars[1:] {
			parent[find(v)] = find(c.vars[0])
		}
	}
	groups := map[Pos][]constraint{}
	for _, c := range cons {
		root := find(c.vars[0])
		groups[root] = append(groups[root], c)
	}
	out := make([][]constraint, 0, len(groups))
	for _, g := range groups {
		out = append(out, g)
	}
	return out
}

func enumerateComponent(cons []constraint) ([]Pos, []float64, map[Pos][]float64) {
	varSet := map[Pos]bool{}
	for _, c := range cons {
		for _, v := range c.vars {
			varSet[v] = true
		}
	}
	vars := make([]Pos, 0, len(varSet))
	for v := range varSet {
		vars = append(vars, v)
	}
	sortPos(vars)
	index := map[Pos]int{}
	for i, v := range vars {
		index[v] = i
	}
	// Constraints als Indexlisten; pro Variable die beteiligten Constraints.
	type icon struct {
		vars []int
		need int
	}
	icons := make([]icon, len(cons))
	varCons := make([][]int, len(vars))
	for ci, c := range cons {
		for _, v := range c.vars {
			icons[ci].vars = append(icons[ci].vars, index[v])
			varCons[index[v]] = append(varCons[index[v]], ci)
		}
		icons[ci].need = c.need
	}

	ways := make([]float64, len(vars)+1)
	mineWays := map[Pos][]float64{}
	for _, v := range vars {
		mineWays[v] = make([]float64, len(vars)+1)
	}
	assign := make([]int, len(vars)) // -1 offen, 0 frei, 1 Mine
	for i := range assign {
		assign[i] = -1
	}
	// Laufende Zähler je Constraint für Pruning.
	minesSoFar := make([]int, len(icons))
	openSoFar := make([]int, len(icons))
	for ci, ic := range icons {
		openSoFar[ci] = len(ic.vars)
	}

	var rec func(i, mines int)
	rec = func(i, mines int) {
		if i == len(vars) {
			ways[mines]++
			for vi, v := range vars {
				if assign[vi] == 1 {
					mineWays[v][mines]++
				}
			}
			return
		}
		for _, val := range []int{0, 1} {
			assign[i] = val
			ok := true
			for _, ci := range varCons[i] {
				openSoFar[ci]--
				minesSoFar[ci] += val
				if minesSoFar[ci] > icons[ci].need ||
					minesSoFar[ci]+openSoFar[ci] < icons[ci].need {
					ok = false
				}
			}
			if ok {
				rec(i+1, mines+val)
			}
			for _, ci := range varCons[i] {
				openSoFar[ci]++
				minesSoFar[ci] -= val
			}
		}
		assign[i] = -1
	}
	rec(0, 0)
	return vars, ways, mineWays
}

func totalWays(ways []float64) float64 {
	s := 0.0
	for _, w := range ways {
		s += w
	}
	return s
}

func convolve(a, b []float64) []float64 {
	out := make([]float64, len(a)+len(b)-1)
	for i, x := range a {
		for j, y := range b {
			out[i+j] += x * y
		}
	}
	return out
}

// binom liefert den Binomialkoeffizienten als float64, 0 außerhalb des Bereichs.
func binom(n, k int) float64 {
	if k < 0 || k > n {
		return 0
	}
	if k > n-k {
		k = n - k
	}
	r := 1.0
	for i := 0; i < k; i++ {
		r = r * float64(n-i) / float64(i+1)
	}
	return r
}

func sortPos(ps []Pos) {
	sort.Slice(ps, func(i, j int) bool {
		if ps[i].Y != ps[j].Y {
			return ps[i].Y < ps[j].Y
		}
		return ps[i].X < ps[j].X
	})
}
