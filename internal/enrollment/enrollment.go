// Package enrollment ist die reine Logik des optionalen Stimm-
// Enrollments (Onboarding Stufe 2, Klaus' Entscheidung: optional,
// wer es macht, liest direkt die 5-Minuten-Liste mit 100 Sätzen).
// Aufnahme und Embedding berechnet die Windows-/Dienst-Seite;
// hier liegen Satzkatalog, Qualitätsprüfung der Aufnahme,
// Sitzungsfortschritt und Selbsttest-Auswertung — alles ohne
// Mikrofon testbar.
package enrollment

import (
	"fmt"
	"math"
	"strings"
)

// Block ist eine Textsorten-Gruppe der Vorleseliste.
type Block string

const (
	BlockA Block = "A" // Lautabdeckung
	BlockB Block = "B" // Befehlsvokabular (Befehlston)
	BlockC Block = "C" // Eigennamen
)

// Sentence ist ein vorzulesender Satz.
type Sentence struct {
	ID    int
	Block Block
	Text  string
}

var blockA = []string{
	"Der schnelle braune Fuchs springt über den faulen Hund.",
	"Zwölf große Boxkämpfer jagen Viktor quer über den Deich.",
	"Am Dienstag, dem dritten März, treffen wir uns um fünf Uhr.",
	"Die Rechnung beträgt zweitausendfünfhundert Euro und ist in vierzehn Tagen fällig.",
	"Grüße aus München: Das Wetter ist schön, aber kühl.",
	"Ich fahre morgen früh mit dem Zug nach Hannover.",
	"Der Schlüssel liegt auf dem Tisch neben der Tür.",
	"Bitte schließe das Fenster, es zieht hier stark.",
	"Die Übung macht den Meister, sagt man so schön.",
	"Äpfel, Öl und Überraschungen stehen auf der Liste.",
	"Das Mädchen trägt ein grünes Kleid und lacht.",
	"Wir müssen die Straße überqueren und dann links abbiegen.",
	"Der Zug kommt um achtzehn Uhr dreißig auf Gleis sieben an.",
	"Sie liest jeden Abend ein Kapitel in ihrem Buch.",
	"Der Hund bellt laut, wenn der Briefträger kommt.",
	"Ich hätte gern einen Kaffee mit Milch, aber ohne Zucker.",
	"Die Kinder spielen draußen im Garten und rufen laut.",
	"Er arbeitet seit zehn Jahren in derselben Firma.",
	"Das Flugzeug landet sicher trotz des starken Windes.",
	"Wir besprechen das Ergebnis nächste Woche im Büro.",
	"Die Straße ist nass, also fahre bitte vorsichtig.",
	"Ein frisches Brötchen mit Käse schmeckt am Morgen am besten.",
	"Der Arzt empfiehlt mehr Bewegung und weniger Stress.",
	"Sie hat gestern ihren Schlüssel im Auto vergessen.",
	"Das Konzert beginnt um zwanzig Uhr in der großen Halle.",
	"Ich weiß nicht genau, ob das Geschäft heute geöffnet ist.",
	"Der Fluss fließt ruhig durch die grüne Landschaft.",
	"Bitte wiederholen Sie den Satz noch einmal langsam.",
	"Die Prüfung war schwieriger als erwartet, aber machbar.",
	"Wir kaufen frisches Gemüse auf dem Wochenmarkt ein.",
	"Der Sommer in diesem Jahr war ungewöhnlich heiß.",
	"Sie schreibt eine lange Nachricht an ihre Schwester.",
	"Das Fahrrad steht im Keller neben den alten Kisten.",
	"Ich möchte gern wissen, wie spät es jetzt ist.",
	"Der Lehrer erklärt die Aufgabe noch einmal geduldig.",
	"Wir feiern den Geburtstag am Samstag mit der Familie.",
	"Die Aussicht vom Berg ist bei klarem Wetter wunderschön.",
	"Er trinkt morgens Tee und liest dabei die Zeitung.",
	"Das Geschäft schließt heute schon um achtzehn Uhr.",
	"Bitte achten Sie auf die Durchsagen am Bahnhof.",
}

var blockB = []string{
	"Luno, öffne das Terminal.",
	"Luno, öffne Chrome.",
	"Schreibe das auf, aber sende es noch nicht.",
	"Stopp.",
	"Mach das noch mal.",
	"Nein, ich meinte den anderen Tab.",
	"Geh zurück.",
	"Schließe das Fenster, aber lösche nichts.",
	"Luno Pause.",
	"Luno, wechsel zu Codex.",
	"Luno, mach einen Screenshot und füge ihn bei Claude ein.",
	"Diktat an Claude: Der Build ist grün.",
	"Enter.",
	"Den letzten Satz streichen.",
	"Abbruch, alles verwerfen.",
	"Luno, wo waren wir stehen geblieben?",
	"Luno, fass mir zusammen, was in dem Tab passiert ist.",
	"Öffne die Search Console und zeig die Leistung.",
	"Luno, welcher Tab wartet auf mich?",
	"Leg das in den Warenkorb, aber kaufe noch nichts.",
	"Luno, erinner mich um sechzehn Uhr an den Anruf.",
	"Timer auf fünfundzwanzig Minuten.",
	"Luno, bring Chrome auf den mittleren Bildschirm.",
	"Nein, nicht senden.",
	"Ohne Enter, bitte.",
	"Luno, such die Präsentation von gestern.",
	"Das Diktat geht an Codex, nicht an Claude.",
	"Luno, lies mir den Entwurf vor.",
	"Vergiss meine Stimme.",
	"Luno, das war es für heute.",
}

// blockCTemplates: Eigennamen-Sätze, %s wird durch Nutzer-Begriffe
// gefüllt (Projekte, Apps, Orte, Personen).
var blockCTemplates = []string{
	"Öffne %s im Arbeitsprofil.",
	"Das Backend von %s läuft wieder.",
	"Ich arbeite heute an %s weiter.",
	"Such in %s nach den Rechnungen.",
	"Der Bericht für %s ist fertig.",
	"Wechsel zu %s und diktiere weiter.",
	"Die Zahlen von %s sehen gut aus.",
	"Frag %s, was er dazu sagt.",
	"Das gehört zu %s, nicht zum anderen Projekt.",
	"Erinner mich an das Treffen mit %s.",
	"Die Seite von %s lädt zu langsam.",
	"Schreib eine Nachricht an %s.",
	"Der Ordner von %s liegt auf dem Server.",
	"Prüfe die Kampagne für %s.",
	"Das Update für %s ist durch.",
	"Öffne den Tab mit %s.",
	"Die Datei für %s ist im Download-Ordner.",
	"Vergleiche %s mit dem letzten Monat.",
	"Das Formular von %s ist ausgefüllt.",
	"Notiere den Gedanken zu %s für morgen.",
	"Die Anmeldung bei %s hat funktioniert.",
	"Zeig mir die Übersicht von %s.",
	"Der Fehler tritt nur bei %s auf.",
	"Plane den nächsten Schritt für %s.",
	"Die Zusammenfassung von %s ist bereit.",
	"Kontrolliere die Einstellungen von %s.",
	"Das Ziel für %s ist erreicht.",
	"Archiviere die alten Daten von %s.",
	"Die Rückfrage zu %s ist beantwortet.",
	"Starte die Routine für %s.",
}

// Catalog baut die 100 Sätze: A 40 + B 30 + C 30. terms sind die
// Eigennamen des Nutzers (5–10, werden zyklisch eingesetzt);
// ohne terms stehen Klaus' Standard-Begriffe als Platzhalter.
func Catalog(terms []string) []Sentence {
	if len(terms) == 0 {
		terms = []string{"notamsign", "NetCo", "Meoluna", "Landorya",
			"Rückenwind", "Search Console", "Antigravity", "KlausOS"}
	}
	var out []Sentence
	id := 1
	for _, t := range blockA {
		out = append(out, Sentence{ID: id, Block: BlockA, Text: t})
		id++
	}
	for _, t := range blockB {
		out = append(out, Sentence{ID: id, Block: BlockB, Text: t})
		id++
	}
	for i, tpl := range blockCTemplates {
		out = append(out, Sentence{ID: id, Block: BlockC,
			Text: fmt.Sprintf(tpl, terms[i%len(terms)])})
		id++
	}
	return out
}

// Quality ist das Ergebnis der Aufnahmeprüfung eines Satzes.
type Quality struct {
	OK            bool
	Reasons       []string // z. B. „zu leise“, „übersteuert“
	DurationSec   float64
	RMSdBFS       float64
	ClippingRatio float64
	SilenceRatio  float64
	WordsPerMin   float64
}

// Schwellen vorläufig, mit Klaus' echten Aufnahmen kalibrieren.
const (
	minRMSdBFS       = -42.0
	maxClippingRatio = 0.01
	maxSilenceRatio  = 0.85
	minDurationSec   = 0.4
	maxWordsPerMin   = 260.0
	minWordsPerMin   = 50.0
)

// AnalyzePCM prüft eine Aufnahme (PCM16 mono) gegen Pegel,
// Clipping, Stille und Sprechtempo. Schlechte Sätze werden sofort
// wiederholt, nicht erst am Ende verworfen.
func AnalyzePCM(samples []int16, sampleRate, expectedWords int) Quality {
	q := Quality{OK: true}
	if sampleRate <= 0 || len(samples) == 0 {
		return Quality{OK: false, Reasons: []string{"keine Aufnahme"}}
	}
	q.DurationSec = float64(len(samples)) / float64(sampleRate)
	var sumSq float64
	clipped, silent := 0, 0
	for _, s := range samples {
		v := float64(s) / 32768.0
		sumSq += v * v
		if s >= 32760 || s <= -32760 {
			clipped++
		}
		if math.Abs(v) < 0.003 {
			silent++
		}
	}
	rms := math.Sqrt(sumSq / float64(len(samples)))
	if rms > 0 {
		q.RMSdBFS = 20 * math.Log10(rms)
	} else {
		q.RMSdBFS = -120
	}
	q.ClippingRatio = float64(clipped) / float64(len(samples))
	q.SilenceRatio = float64(silent) / float64(len(samples))
	if expectedWords > 0 && q.DurationSec > 0 {
		q.WordsPerMin = float64(expectedWords) / (q.DurationSec / 60)
	}
	if q.DurationSec < minDurationSec {
		q.Reasons = append(q.Reasons, "zu kurz — Satz bitte vollständig sprechen")
	}
	if q.RMSdBFS < minRMSdBFS {
		q.Reasons = append(q.Reasons, "zu leise — näher ans Mikrofon")
	}
	if q.ClippingRatio > maxClippingRatio {
		q.Reasons = append(q.Reasons, "übersteuert — etwas Abstand zum Mikrofon")
	}
	if q.SilenceRatio > maxSilenceRatio {
		q.Reasons = append(q.Reasons, "fast nur Stille — Mikrofon prüfen")
	}
	if q.WordsPerMin > maxWordsPerMin {
		q.Reasons = append(q.Reasons, "zu schnell — im Befehlston, nicht im Lesetempo")
	}
	if expectedWords > 0 && q.WordsPerMin > 0 && q.WordsPerMin < minWordsPerMin {
		q.Reasons = append(q.Reasons, "sehr langsam — bitte normal sprechen")
	}
	q.OK = len(q.Reasons) == 0
	return q
}

// Session ist der Fortschritt einer Enrollment-Sitzung.
type Session struct {
	Sentences []Sentence
	Done      map[int]bool
	Retries   map[int]int
}

// NewSession startet mit dem Katalog.
func NewSession(terms []string) *Session {
	return &Session{Sentences: Catalog(terms),
		Done: map[int]bool{}, Retries: map[int]int{}}
}

// Record vermerkt eine Aufnahme; nur Qualität OK zählt als fertig,
// sonst Wiederholung desselben Satzes.
func (s *Session) Record(sentenceID int, q Quality) (accepted bool) {
	if q.OK {
		s.Done[sentenceID] = true
		return true
	}
	s.Retries[sentenceID]++
	return false
}

// Next ist der nächste offene Satz (Wiederaufnahme).
func (s *Session) Next() (Sentence, bool) {
	for _, sent := range s.Sentences {
		if !s.Done[sent.ID] {
			return sent, true
		}
	}
	return Sentence{}, false
}

// Progress: fertig/gesamt.
func (s *Session) Progress() (done, total int) {
	return len(s.Done), len(s.Sentences)
}

// Complete: alle 100 Sätze in ausreichender Qualität.
func (s *Session) Complete() bool {
	d, t := s.Progress()
	return d == t && t == 100
}

// SelfTest wertet den Embedding-Selbsttest aus: eigene Stimme
// muss über der Pass-Schwelle, fremde unter der Drop-Schwelle
// liegen; eigene Stimme mit TV-Geräusch darf markiert, aber
// nicht verworfen werden.
func SelfTest(ownScore, foreignScore, ownNoisyScore, pass, drop float64) (ok bool, reasons []string) {
	ok = true
	if ownScore < pass {
		ok = false
		reasons = append(reasons, "eigene Stimme wird nicht sicher erkannt — Text A wiederholen")
	}
	if foreignScore >= drop {
		ok = false
		reasons = append(reasons, "fremde Stimme wird nicht sicher verworfen — Text A wiederholen")
	}
	if ownNoisyScore < drop {
		ok = false
		reasons = append(reasons, "eigene Stimme mit Hintergrundgeräusch geht verloren")
	}
	return ok, reasons
}

// RecalibrationPlan: Mikrofonwechsel → nur Text B, 20 Sekunden.
func RecalibrationPlan() []Sentence {
	var out []Sentence
	for _, s := range Catalog(nil) {
		if s.Block == BlockB && len(out) < 10 {
			out = append(out, s)
		}
	}
	return out
}

// MicChanged vergleicht Geräte-Fingerabdrücke (Name/Kanäle/Rate).
func MicChanged(oldName string, oldChannels, oldRate int, newName string, newChannels, newRate int) bool {
	return !strings.EqualFold(oldName, newName) ||
		oldChannels != newChannels || oldRate != newRate
}
