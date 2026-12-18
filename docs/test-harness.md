# Test-Harness: Szenarien simuliert und an echten Fenstern

Reihenfolge: erst müssen alle Tests hier klappen, dann manueller Test.
Ein Windows-Emulator/Wine wird bewusst nicht verwendet: Wine bildet
Windows UIA/COM nur unvollständig ab und würde falsche Sicherheit
geben. Echte Fenster laufen auf echtem Windows (strategiert-1 oder
Denebola) in der interaktiven Desktop-Session.

## Zwei Schichten, klar gekennzeichnet

### 1. Simuliert (`internal/scenarios`, läuft überall)

```powershell
go test ./internal/scenarios/ -v -count=1
go test ./... -count=1
```

Deterministische Logiktests gegen simulierte UIA-Bäume, aber mit dem
echten Router, der Decision-Lane, Gesprächsgedächtnis und
Planer-Validierung. Arbeits-Apps (Google Ads, HubSpot, Shopify,
Notion, WhatsApp Web) kommen nur als simulierte Bäume vor, keine
echten Logins. Szenarien u. a.: Schließen mit Rückfrage
(Excel/Outlook), Antwort verbindet sich mit Absicht, „nochmal“,
In-App-Suche bleibt in der App, `abort_stale` bei Fensterwechsel /
altem Snapshot / verschwundenem Ziel, Menü→Eintrag nur mit
Reobserve, Formular ausfüllen ohne Senden, Tab wechseln, Explorer,
Notepad tippen + rückgängig, „keins davon“, Löschen nur mit
Bestätigung, Multi-Monitor (siehe unten).

### 2. Echte Fenster (`tools/test-harness/windows-harness.ps1`)

Treibt echte Testfenster: Notepad tippen + Strg+Z, Fenster auf allen
Monitoren platzieren und anklicken, Menü→Eintrag mit Reobserve
dazwischen, Explorer-Testdatei öffnen, Edge-Formular lokal ausfüllen
(niemals absenden), Tab öffnen + Strg+Tab zurück, Fensterwechsel per
HWND, optional `sturzflug.exe doctor --ping=false` und
`--say`-Dry-Run. Ergebnis als JSON in
`C:\Users\info\sturzflug-test\harness-results.json`. Exit-Codes:
0 = alles grün, 1 = echter Fehlschlag, 3 = kein Fehlschlag, aber
maschinenspezifische Befunde (`machine-finding`, s. u.) – Suite
zählt dann nicht als grün.

Voraussetzung: interaktive Desktop-Session (Session 1). Über SSH
landet man in Session 0 ohne Desktop, deshalb per geplanter Aufgabe
in die interaktive Session starten:

```powershell
$a = New-ScheduledTaskAction -Execute cmd.exe -Argument "/c powershell.exe -NoProfile -ExecutionPolicy Bypass -File C:\Users\info\sturzflug-test\windows-harness.ps1 -Exe C:\Users\info\sturzflug-test\sturzflug.exe > C:\Users\info\sturzflug-test\harness-run.log 2>&1"
$p = New-ScheduledTaskPrincipal -UserId info -LogonType Interactive -RunLevel Limited
Register-ScheduledTask -TaskName SturzflugTestHarness -Action $a -Principal $p -Force
# WICHTIG: RunLevel Limited, nicht Highest. Erhoeht laufendes
# Harness kann per UIPI keine Eingaben an normale Apps senden
# (gemessen 2026-12-18: Tippen landete nicht, mit Limited schon).
Start-ScheduledTask -TaskName SturzflugTestHarness
Get-Content C:\Users\info\sturzflug-test\harness-run.log
```

Auf Denebola direkt im Terminal:

```powershell
powershell -NoProfile -ExecutionPolicy Bypass -File tools\test-harness\windows-harness.ps1 -Exe dist\sturzflug.exe
```

## Multi-Monitor (strategiert-1, gemessen 2026-12-18)

| Monitor | Position | Auflösung | Skalierung |
|---|---|---|---|
| DISPLAY3 | links, x −1920…0 | 1920×1080 | 100 % (96 DPI) |
| DISPLAY2 (primär) | x 0…3840 | 3840×2160 | 150 % (144 DPI) |
| DISPLAY1 | rechts, x 3840…7680 | 3840×2160 | 150 % (144 DPI) |

Virtueller Desktop: −1920,0 bis 7680,2160. Gemischte DPI ist
Kernszenario: logische Mitte des Primärmonitors (1280,720) ist
physisch (1920,1080); wer 100-%-Koordinaten auf dem 4K-Monitor
verwendet, klickt 640 px daneben. Fenster ändern beim Ziehen über
die DPI-Grenze ihre physische Größe (900 px breit auf FHD werden
1350 px auf 4K@150 %). Das Harness platziert ein Testfenster auf
jedem Monitor, prüft Rect + `GetDpiForWindow` und klickt hinein
(Klick-Kette über Monitorgrenzen). Simuliert sind Layout,
DPI-Umrechnung, SendInput-Normalisierung (Roundtrip inkl. negativer
Koordinaten) und `abort_stale` beim Fensterwechsel über die Grenze
in `internal/scenarios` abgedeckt. Sturzflug selbst läuft mit
Per-Monitor-DPI-Awareness v2 (`internal/win32/dpi.go`), alle
Koordinaten physisch.

## Sicherheit

- Nur Dateien unter `C:\Users\info\sturzflug-test`, Marker `SFTEST`
  in jedem Testfenster/-tab.
- Notepad und Edge können die laufende Instanz mit eigenen Tabs
  sein: Das Harness schließt nur SFTEST-Tabs, niemals ganze Fenster
  geteilter Apps. Explorer-Testfenster wird geschlossen.
- Formulare werden ausgefüllt, niemals abgeschickt. Nichts wird
  gelöscht, gesendet oder gekauft. Keine echten Accounts/Logins.
- Fokus wird am Ende auf das vorher aktive Fenster zurückgesetzt.
- Trotzdem: Das Harness stiehlt kurz den Fokus und bewegt die Maus.
  Nicht laufen lassen, während jemand an dem Rechner arbeitet.

## Stand 2026-12-18 (strategiert-1)

- Simuliert: 27/27 bestanden. Zwei echte Router-Funde gefixt:
  „nächster Tab“ fehlte, „such in Google Ads nach …“ landete als
  google.de-Suche statt beim Screen-Aware-Planer.
- Echte Fenster: 14/15 bestanden. Offen: `real-explorer-open` –
  Datei im Explorer per Enter/Doppelklick/Shell-Öffnen erzeugt auf
  dieser Maschine keinen Notepad-Tab (`.txt`-Zuordnung
  `txtfilelegacy`/AppX-ProgId). Kein Sturzflug-Fehler, aber vor dem
  manuellen Test auf Denebola gegenprüfen.
- UIPI-Falle: geplante Aufgabe mit RunLevel Highest kann keine
  Eingaben an normale Apps senden; Limited verwenden (oben).

## Explorer-Szenario: Harness-Fix, Live-Lauf steht aus (2026-12-18 abends)

Das alte Szenario konnte drei Ursachen nicht unterscheiden und
hatte zwei eigene Schwächen: Es suchte nur nach einem
Notepad-Tab/Fenstertitel mit Dateiname (ein anderer Editor, ein
neues Fenster ohne Tab oder ein App-Auswahl-Dialog wären unsichtbar
geblieben), wartete fix 2 s + 3 s statt zu pollen (AppX-Kaltstart),
und klickte nach dem Selektieren noch einmal auf die bereits
selektierte Datei – das kann im Explorer den Umbenennen-Modus
starten, Enter bestätigt dann die Umbenennung statt zu öffnen.

Neues Verhalten (`real-explorer-open`):

- Vor dem Öffnen wird ein Fenster-Snapshot genommen (HWND/Titel/
  Prozess), danach bis 8 s (Enter) bzw. 12 s (Shell-Open-Fallback)
  gepollt: Dateiname in Tab oder Fenstertitel beliebiger App =
  bestanden; App-Chooser (DE/EN-Titel oder `OpenWith`-Prozess) =
  eigener Befund, wird per Esc geschlossen, ohne eine Standard-App
  zu wählen; neues Fenster ohne Dateiname oder gar nichts =
  eigener Befund mit Fenstertitel bzw. `.txt`-Zuordnung
  (UserChoice-ProgId + `shell\open\command`, nur lesend) im Detail.
- Solche maschinenspezifischen Befunde haben Status
  `machine-finding`: Sie zählen nicht als bestanden, die Suite ist
  damit nicht grün (Exit-Code 3; 1 = echter Fehler, 0 = alles
  grün), werden aber klar von einem Sturzflug-Fehler getrennt.
- Cleanup schließt nur SFTEST-Tabs oder von diesem Lauf erzeugte
  Fenster, niemals ein vorbestehendes Editor-Fenster.
- Gezielter Wiederholungslauf nur dieses Szenarios (Fokus-Diebstahl
  Sekunden statt Minuten): `-Only Explorer` (weitere Werte:
  `Notepad`, `Edge`, `Switch`, `Exe`; ohne `-Only` volle Suite).

**Noch nicht live verifiziert:** Der Fix ist lokal committet, aber
der Wiederholungslauf auf strategiert-1 steht aus – aus der
Hintergrund-Session, in der der Fix entstand, war die SSH-Brücke
egress-gesperrt (403), und es wurde keine Registry-/Standard-App-
Änderung an der Maschine vorgenommen. Bis zum Lauf gilt weiter
14/15, Klaus' Bedingung „alle Tests grün“ ist **nicht** erfüllt.
Nächster Schritt: Harness auf strategiert-1 kopieren, geplante
Aufgabe wie oben mit `-Only Explorer` starten; das Ergebnis-JSON
enthält dann Zuordnung + Befund im Klartext. Danach volle Suite.
Die echte Sprachkette bleibt in jedem Fall manueller Test.

## Bekannte Grenzen

- `doctor`/`--say` prüfen Start, Display/DPI, UIA und Routing im
  Dry-Run, nicht Mikrofon, Wakeword oder Cloud-Planer.
- Echte Sprachkette (Luno → STT → Aktion) bleibt manueller Test,
  nachdem diese Suite grün ist.

## Web-Navigation + Latenz (2026-12-18 abends, strategiert-1)

`tools/test-harness/web-nav-harness.ps1`: YouTube (öffnen, Suche,
Video per InvokePattern öffnen, Pause, zurück), Gemini (Login-Wall
im frischen Testprofil = machine-finding, keine Zugangsdaten),
KlausOS Prod (11 Routen nur lesend), `--say` Dry-Run-Proben,
`doctor`-Phasen. Ergebnis Lauf 3: **27/28 bestanden, 0 Fehler,
1 machine-finding (Gemini-Login), 0 Exceptions.** Vorher 23/26
mit 2 Fehlern + 1 Exception (Ollama-404 bei „schließ das“, durch
Modell-Discovery gefixt; YouTube-Video-Klick per Koordinaten
scheiterte, InvokePattern trifft in 434 ms statt 20 s Timeout).

Gemessene Zeiten (Lauf 3): YouTube öffnen 814 ms, Suche 2.818 ms
(Suchbox nicht per UIA sichtbar, URL-Weg), UIA-Vollscan 52–66 ms
(300+ Elemente), Video öffnen 434 ms, zurück 77 ms. KlausOS je
Route ~2,0–2,3 s (dominiert von Adressleisten-Tippen per SendKeys
+ Seitenladezeit, UIA-Scan nur 11–29 ms). `--say` Dry-Run inkl.
Prozessstart 1,4 s (Tier-0) bis 3,0 s (Planer-Pfad), doctor:
UIA 17–34 ms, Capture 74–115 ms.

Latenz-Fixes im Produkt: Reobserve-Settle wartet nur noch bei
Fensterwechsel-Plänen (open_app/open_url) bis 1,1 s; Same-Window-
Aktionen settlen 180 ms statt ~1,22 s pro Durchlauf. Open-Window-
Summaries laufen parallel zum UIA-Snapshot. `[LATENZ]`-Zeile je
Planer-Durchlauf (Snapshot/Planer/Gesamt). Ollama-Modell-Discovery
nach 404 statt Dauerfehler.

Explorer `-Only Explorer` Lauf 2: weiter machine-finding
(Shell-Open erzeugt kein Editor-Fenster mit Dateiname auf dieser
Maschine, `.txt` → Notepad-AppX). Kein Sturzflug-Fehler, auf
Denebola gegenprüfen. Suite damit nicht vollständig grün.
