# Codex-Review PR 6 — Umsetzung

Basis: main `81773f6`, Review + Labor von Codex (18.12.2026).

1. **Abhängige Aktionsfolge** (`liveguard.Sequence`): Fehlschlag,
   `abort_stale`, Confirm/Rückfrage oder Abbruch beendet die Kette;
   übersprungene Tool-IDs bekommen einen Grund, keine Tasten.
   IDs gehören zu einer Snapshot-Generation: Nach Renumbering wird
   ein späteres `click_id` derselben Modellantwort übersprungen.
   Fenster+Abbruch werden unmittelbar vor Ctrl+A, Entf, Text und
   Enter erneut geprüft. Abgebrochener App-Start retryt nicht.
2. **Nutzerwunsch alle Wege** (`liveguard.ParseIntent/JudgeEffect`):
   „nicht senden/ohne Enter/nicht absenden/nicht schließen/nicht
   löschen“ gilt für type+Enter, Enter-Hotkey, click_id und
   click_target gleichermaßen. Wortgrenzen statt Teilwort
   („Center“ ≠ Enter), Verneinung satzteilbezogen, nur die aktuelle
   Äußerung zählt, unklar = Entwurf erhalten + Rückfrage.
3. **Ehrliche Status** (`liveguard.TypeStatus`): angefordert /
   Tasten übergeben / im Zielfeld angekommen / Versand bestätigt
   getrennt. Ankunft nur mit neuem exaktem Wert am Ziel, kein
   Teilwort-Beweis. Fehlgeschlagener Enter = nicht gesendet, sonst
   „Enter gedrückt, Versand unbestätigt“, nie automatisch wiederholt.
   TypeText-Abbruch ist jetzt ein Fehler statt stillem Erfolg.
4. **Schleifenschutz**: Zähler per Auftrags-ID + Fenster + Rolle +
   stabiler Elementkennung, Koordinaten nur Ersatz. Toggle (388)
   blockiert Suchfeld (384) nicht; neuer Sprachauftrag setzt zurück,
   auch bei gleichem Wortlaut. Vordergrund: Prozess vor Titel,
   Chrome-Tab „Excel-Vorlagen“ ist nicht Excel.
5. **Geschwindigkeit**: 180+110 ms Blindpausen vor type_text ersetzt
   durch Fokus-Poll alle 10 ms, max. 245 ms, gleiches Fenster,
   eindeutiges Feld; letzte Kontrolle (180 ms) bleibt. Simuliert
   Fokus nach 40 ms: Klick bis Texteingabe ~41 ms statt 291 ms
   (Codex-Median PR 6). Fehlender Fokus/Fensterwechsel/zwei
   gleichnamige Felder = anhalten, nicht tippen.
6. **Gemeinsamer Verlauf**: Bestätigte App-Wechsel/Klicks/Ziele
   werden strukturiert ins Conversation Memory geschrieben
   (Auftrags-ID, Aktion, Ziel, App), kein Diktat, keine Feldwerte.
7. **Version sichtbar**: Startbanner + `version` zeigen Version,
   Commit (ldflags oder Go-Build-Info) und Betriebsart. Overlay
   zeigt Übertragungszustand eindeutig („AUDIO AN MODELL“ /
   „STUMM – KEIN AUDIO“ / Dry-Run-Hinweis).

Offen/ehrlich: Echte Latenz mit Sprache+Gemini und GSC-Durchlauf
zeigt erst der Denebola-Lauf. Versandbestätigung hat noch keinen
App-Nachweis, daher bleibt `sent=false` bis zum Nachweis.
