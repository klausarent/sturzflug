# type_text bei Container-Fokus (Denebola, zweiter Lauf)

## Befund

Nach PR #5 meldete Luno in der GSC-Property-Suche wiederholt, das
Suchfeld sei „blockiert“ und erfand eine „Windows
UI-Zugriffskontrolle“. Das Menü war offen, der Cursor stand im
Suchfeld, Klaus konnte selbst tippen.

Ursache war unser eigener Fix: `type_text` verweigerte hart, wenn
das fokussierte UIA-Element keine Edit/ComboBox/Document-Rolle
meldete. Web-UIs melden den Fokus aber oft auf Container/Liste,
während der Caret im verschachtelten Input steht. Tastatureingabe
ist kein UIA-Invoke: SendInput geht an den Tastatur-Fokus.

## Fix

- `internal/liveguard/type.go`: `JudgeTypeText` verweigert nur noch
  Passwortfeld (hart) oder gar kein plausibles Ziel (Snapshot ohne
  Eingabefeld, Fokus kein Edit, kein Tipp-Wunsch). Sonst werden
  Tasten gesendet und per Post-Type-Snapshot verifiziert
  (`text_visible`, `screen_changed`, `outcome` im Tool-Ergebnis).
- Tool-Ergebnis sagt ehrlich, was passiert ist: `keys_sent`,
  `enter_pressed`, `sent`, `focus_reason`, `outcome`, `enter_note`.
  Keine erfundene Blockade mehr als Vorlage fürs Modell.
- `JudgePressEnter`: Tippen ist nicht Senden. Enter nur bei
  ausdrücklichem Enter/Senden-Wunsch; „ohne Enter“ gewinnt.
  Antigravity-Chatbox: kein „abgeschickt“ mehr für reinen Text.
- Popup-Schließen (`IsPopupCloseTarget`): Klick-Ergebnis meldet
  Fokusverlust und verlangt erneutes Fokussieren des Eingabefelds.
- System-Prompt: nie „blockiert“ behaupten ohne type_text-Versuch
  und gelesenes `outcome`; nach Popup Fokus wiederherstellen.

## Tests

- `internal/liveguard/type_test.go`: Container-Fokus, expliziter
  Tipp-Wunsch, Passwort-Stopp, kein Ziel, Outcome-Texte,
  Enter-Policy, Popup-Erkennung.
- `internal/scenarios`: GSC-Kette Toggle → Menü → Container-Fokus
  → „emotional“ tippen → Kandidat; simuliert 38/38.
- `go test ./...`, `go vet` (auch GOOS=windows), Windows-Build grün.

## Offen

Ob Gemini die neue Outcome-Meldung richtig nutzt und den Kandidaten
klickt, zeigt erst der nächste Denebola-Lauf. Feldwert wird indirekt
über Sichtbarkeit/Bildänderung verifiziert, kein UIA-ValuePattern-Read.
