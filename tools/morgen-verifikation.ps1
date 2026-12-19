<#
.SYNOPSIS
  Morgen-Verifikation fuer Luno/Sturzflug: ein Lauf, ein Ergebnis.

.DESCRIPTION
  Laeuft auf strategiert-1 oder Denebola im Repo-Verzeichnis und
  prueft der Reihe nach:
    1. go vet ./...
    2. go test ./... -count=1        (alle Pakete, inkl. engine/win32)
    3. Szenario-Suite simuliert      (PASS/FAIL-Zahl aus dem Testlog)
    4. Build von sturzflug.exe
    5. WAV-Test-Vorbereitung: Paare ID.wav + ID.txt zaehlen;
       mit -WavDryRun zusaetzlich echter Dry-Run-Lauf der EXE
       (nie --wav-live, das bleibt eine ausdrueckliche Entscheidung)
    6. Optional (-MitFensterHarness): echte Fenster ueber
       tools/test-harness/windows-harness.ps1. ACHTUNG: stiehlt
       Fokus/Maus; nur auf sauberem Desktop und wenn Klaus nicht
       gerade arbeitet.

  Ergebnis: kompakte PASS/FAIL/SKIP-Zeilen, Logdateien unter
  -OutDir, Exit-Code 0 nur wenn kein FAIL. SKIP zaehlt nicht als
  gruen, macht den Lauf aber nicht rot (Grund steht in der Zeile).

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File tools\morgen-verifikation.ps1
  powershell -NoProfile -ExecutionPolicy Bypass -File tools\morgen-verifikation.ps1 -WavDir D:\Luno-Lab-20261219\wav -WavDryRun
#>
param(
  [string]$RepoDir = "",
  [string]$GoExe = "",
  [string]$WavDir = "",
  [switch]$WavDryRun,
  [switch]$MitFensterHarness,
  [string]$OutDir = ""
)
$ErrorActionPreference = "Continue"

if (-not $RepoDir) { $RepoDir = Split-Path -Parent $PSScriptRoot }
if (-not $OutDir) {
  $stamp = Get-Date -Format "yyyyMMdd-HHmmss"
  $OutDir = Join-Path $env:TEMP "luno-morgen-verifikation-$stamp"
}
New-Item -ItemType Directory -Force -Path $OutDir | Out-Null

$script:Results = @()
function Add-Result([string]$Name, [string]$Status, [string]$Detail) {
  $script:Results += [pscustomobject]@{ Name = $Name; Status = $Status; Detail = $Detail }
  Write-Host ("[{0}] {1} - {2}" -f $Status, $Name, $Detail)
}

# Go finden: Parameter, PATH, bekannte Lab-/Installationsorte.
if (-not $GoExe) {
  $cmd = Get-Command go -ErrorAction SilentlyContinue
  if ($cmd) { $GoExe = $cmd.Source }
}
if (-not $GoExe) {
  foreach ($cand in @(
      "D:\Luno-Lab-20261219\go\bin\go.exe",
      "C:\Program Files\Go\bin\go.exe",
      "$env:LOCALAPPDATA\Programs\Go\bin\go.exe")) {
    if (Test-Path $cand) { $GoExe = $cand; break }
  }
}
if (-not $GoExe -or -not (Test-Path $GoExe)) {
  Add-Result "Go-Toolchain" "FAIL" "go.exe nicht gefunden (PATH, D:\Luno-Lab-20261219\go, C:\Program Files\Go). Mit -GoExe angeben."
  Write-Host "Ergebnis: FAIL (ohne Go keine Verifikation). Logs: $OutDir"
  exit 1
}
$goVersion = (& $GoExe version) 2>&1 | Select-Object -First 1
Write-Host "Repo: $RepoDir"
Write-Host "Go:   $GoExe ($goVersion)"
Write-Host "Logs: $OutDir"
Write-Host ""

function Invoke-Step([string]$Name, [string]$LogName, [scriptblock]$Body) {
  $log = Join-Path $OutDir $LogName
  $output = & $Body 2>&1 | ForEach-Object { "$_" }
  $code = $LASTEXITCODE
  $output | Out-File -FilePath $log -Encoding utf8
  return [pscustomobject]@{ Code = $code; Output = @($output); Log = $log }
}

Push-Location $RepoDir
try {
  # 1. Vet
  $r = Invoke-Step "go vet" "vet.log" { & $GoExe vet ./... }
  if ($r.Code -eq 0) { Add-Result "go vet ./..." "PASS" "keine Befunde" }
  else { Add-Result "go vet ./..." "FAIL" "Exit $($r.Code), siehe $($r.Log)" }

  # 2. Alle Tests (Windows-Runtime inkl. engine/win32)
  $r = Invoke-Step "go test" "test-all.log" { & $GoExe test ./... -count=1 }
  $okPkgs = @($r.Output | Where-Object { $_ -match '^ok\s' }).Count
  $failPkgs = @($r.Output | Where-Object { $_ -match '^FAIL\s' }).Count
  if ($r.Code -eq 0) { Add-Result "go test ./..." "PASS" "$okPkgs Pakete ok, 0 FAIL" }
  else { Add-Result "go test ./..." "FAIL" "$okPkgs Pakete ok, $failPkgs FAIL, Exit $($r.Code), siehe $($r.Log)" }

  # 3. Szenario-Suite mit Zahl
  $r = Invoke-Step "Szenarien" "test-scenarios.log" { & $GoExe test ./internal/scenarios/ -v -count=1 }
  $simLine = $r.Output | Where-Object { $_ -match 'simulated:\s*(\d+)/(\d+)\s+passed' } | Select-Object -First 1
  if ($simLine -match 'simulated:\s*(\d+)/(\d+)\s+passed') {
    $passed = [int]$Matches[1]; $total = [int]$Matches[2]
    if ($r.Code -eq 0 -and $passed -eq $total) {
      Add-Result "Szenario-Suite simuliert" "PASS" "$passed/$total"
    } else {
      Add-Result "Szenario-Suite simuliert" "FAIL" "$passed/$total, Exit $($r.Code), siehe $($r.Log)"
    }
  } else {
    Add-Result "Szenario-Suite simuliert" "FAIL" "keine simulated-Zahl im Log, Exit $($r.Code), siehe $($r.Log)"
  }

  # 4. Build
  $exe = Join-Path $OutDir "sturzflug.exe"
  $r = Invoke-Step "Build" "build.log" { & $GoExe build -o $exe ./cmd/sturzflug }
  if ($r.Code -eq 0 -and (Test-Path $exe)) {
    $mb = [math]::Round((Get-Item $exe).Length / 1MB, 1)
    Add-Result "Build sturzflug.exe" "PASS" "$exe ($mb MB)"
  } else {
    Add-Result "Build sturzflug.exe" "FAIL" "Exit $($r.Code), siehe $($r.Log)"
    $exe = ""
  }

  # 5. WAV-Test-Vorbereitung (und optional Dry-Run)
  if (-not $WavDir) {
    Add-Result "WAV-Test" "SKIP" "kein -WavDir angegeben (Ordner mit ID.wav + ID.txt, z. B. Fish-Korpus auf strategiert-1)"
  } elseif (-not (Test-Path $WavDir)) {
    Add-Result "WAV-Test" "FAIL" "Ordner nicht gefunden: $WavDir"
  } else {
    $wavs = @(Get-ChildItem -Path $WavDir -Filter *.wav -File)
    $withTxt = @($wavs | Where-Object { Test-Path ([System.IO.Path]::ChangeExtension($_.FullName, "txt")) })
    $missing = $wavs.Count - $withTxt.Count
    if ($wavs.Count -eq 0) {
      Add-Result "WAV-Test Vorbereitung" "FAIL" "keine .wav in $WavDir"
    } elseif ($missing -gt 0) {
      Add-Result "WAV-Test Vorbereitung" "FAIL" "$($wavs.Count) WAVs, davon $missing ohne Soll-Transkript (.txt fehlt = kein WER, kein 3x-Nachweis)"
    } else {
      Add-Result "WAV-Test Vorbereitung" "PASS" "$($wavs.Count) Faelle, alle mit Soll-Transkript; Laeufe bei 3x-Regel: $($wavs.Count * 3)"
    }
    if ($WavDryRun) {
      if (-not $exe) {
        Add-Result "WAV-Test Dry-Run" "SKIP" "kein Build vorhanden"
      } else {
        # Bewusst ohne --wav-live: Dry-Run ist der Standard und
        # fuehrt nichts aus. STT muss dafuer konfiguriert sein.
        $r = Invoke-Step "WAV Dry-Run" "wav-dryrun.log" { & $exe --wav-test $WavDir --wav-repeat 3 }
        $done = @($r.Output | Where-Object { $_ -match 'bestanden \(3' }).Count
        if ($r.Code -eq 0) {
          Add-Result "WAV-Test Dry-Run" "PASS" "Exit 0, $done Faelle 3x wortgleich, Details $($r.Log)"
        } else {
          Add-Result "WAV-Test Dry-Run" "FAIL" "Exit $($r.Code) (STT konfiguriert?), siehe $($r.Log)"
        }
      }
    } else {
      Add-Result "WAV-Test Dry-Run" "SKIP" "nur Vorbereitung; echten Dry-Run mit -WavDryRun starten (STT noetig, kein Mikrofon)"
    }
  }

  # 6. Optional: echte Fenster (Fokus/Maus!)
  if ($MitFensterHarness) {
    $harness = Join-Path $RepoDir "tools\test-harness\windows-harness.ps1"
    if (-not (Test-Path $harness)) {
      Add-Result "Fenster-Harness" "FAIL" "nicht gefunden: $harness"
    } else {
      Write-Host "WARNUNG: Fenster-Harness oeffnet echte Testfenster und stiehlt Fokus/Maus."
      $harnessArgs = @("-NoProfile", "-ExecutionPolicy", "Bypass", "-File", $harness)
      if ($exe) { $harnessArgs += @("-Exe", $exe) }
      $r = Invoke-Step "Fenster-Harness" "harness.log" { & powershell.exe @harnessArgs }
      if ($r.Code -eq 0) { Add-Result "Fenster-Harness (echte Fenster)" "PASS" "Exit 0" }
      elseif ($r.Code -eq 3) { Add-Result "Fenster-Harness (echte Fenster)" "FAIL" "Exit 3 = Maschinenbefund, Suite nicht gruen (Desktop sauber? siehe $($r.Log))" }
      else { Add-Result "Fenster-Harness (echte Fenster)" "FAIL" "Exit $($r.Code), siehe $($r.Log)" }
    }
  } else {
    Add-Result "Fenster-Harness (echte Fenster)" "SKIP" "nicht angefordert (-MitFensterHarness); nur auf sauberem Desktop, Klaus nicht am Arbeiten"
  }
} finally {
  Pop-Location
}

$pass = @($script:Results | Where-Object { $_.Status -eq "PASS" }).Count
$fail = @($script:Results | Where-Object { $_.Status -eq "FAIL" }).Count
$skip = @($script:Results | Where-Object { $_.Status -eq "SKIP" }).Count
Write-Host ""
Write-Host "=== Ergebnis: $pass PASS, $fail FAIL, $skip SKIP ==="
Write-Host "Logs: $OutDir"
if ($fail -gt 0) {
  Write-Host "Nicht mergen, solange FAIL offen ist."
  exit 1
}
if ($skip -gt 0) {
  Write-Host "Kein FAIL, aber SKIP ist kein Gruen: offene Punkte oben abarbeiten."
}
exit 0
