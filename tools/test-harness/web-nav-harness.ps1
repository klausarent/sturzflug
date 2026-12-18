<#
.SYNOPSIS
  Sturzflug web-navigation + latency harness (Windows 11, Session 1).
.DESCRIPTION
  Navigates YouTube, Gemini and KlausOS in a dedicated Edge profile,
  measures every step (navigate / wait-ui / uia-scan / action /
  settle), counts exceptions. Safety: only navigate, never like /
  comment / subscribe / post / delete / buy, never submit forms
  (Gemini question is the one instructed exception: a harmless
  arithmetic question to Gemini itself). Only own test tabs are
  closed, focus is restored, audio is muted via --mute-audio.
  Login walls are documented, never bypassed, no credentials typed.
#>
param(
  [string]$TestDir = "C:\Users\info\sturzflug-test",
  [string]$Exe = "",
  [string[]]$Only = @()  # YouTube, Gemini, KlausOS, Say
)
$ErrorActionPreference = "Continue"
New-Item -ItemType Directory -Force $TestDir | Out-Null
$results = @(); $script:exceptions = @()
function Should-Run([string]$s) { return ($Only.Count -eq 0 -or $Only -contains $s) }
function Add-Result($id,$name,$pass,$ms,$detail,[string]$status="") {
  if (-not $status) { $status = if ($pass) { "pass" } else { "fail" } }
  $script:results += [ordered]@{ id=$id; name=$name; pass=[bool]$pass; status=$status; ms=[int]$ms; detail="$detail" }
  $tag = switch ($status) { "pass" {"PASS"} "machine-finding" {"FINDING"} default {"FAIL"} }
  Write-Host ("{0} {1} {2} {3}ms ({4})" -f $tag,$id,$name,[int]$ms,$detail)
}
function Note-Exception($where,$err) {
  $script:exceptions += [ordered]@{ where=$where; error="$err" }
  Write-Host "EXCEPTION $where : $err"
}

Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName System.Windows.Forms
Add-Type @'
using System; using System.Runtime.InteropServices;
public class SFW {
 [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr c);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [DllImport("user32.dll")] public static extern void mouse_event(uint f,int dx,int dy,uint d,IntPtr e);
 public static void Click(int x,int y){ SetCursorPos(x,y); System.Threading.Thread.Sleep(50);
   mouse_event(0x0002,0,0,0,IntPtr.Zero); System.Threading.Thread.Sleep(35);
   mouse_event(0x0004,0,0,0,IntPtr.Zero); }
}
'@
[SFW]::SetProcessDpiAwarenessContext([IntPtr](-4)) | Out-Null
$fgBefore = [SFW]::GetForegroundWindow()
$root = [System.Windows.Automation.AutomationElement]::RootElement
$edge = "C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
$profile = Join-Path $TestDir "edge-profile-web"

function Get-Windows {
  $out = @()
  try {
    $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children,
      [System.Windows.Automation.Condition]::TrueCondition)
    foreach ($w in $wins) { try { if ($w.Current.Name) { $out += $w } } catch { } }
  } catch { Note-Exception "Get-Windows" $_.Exception.Message }
  return $out
}
function Find-Window([string]$part) {
  foreach ($w in Get-Windows) { if ($w.Current.Name -like "*$part*") { return $w } }
  return $null
}
# Adaptive wait: poll every 100 ms, return as soon as title matches.
function Wait-Window([string]$part,[int]$timeoutMs=20000) {
  $sw = [System.Diagnostics.Stopwatch]::StartNew()
  while ($sw.ElapsedMilliseconds -lt $timeoutMs) {
    $w = Find-Window $part
    if ($w) { return [pscustomobject]@{ win=$w; ms=$sw.ElapsedMilliseconds } }
    Start-Sleep -Milliseconds 100
  }
  return [pscustomobject]@{ win=$null; ms=$sw.ElapsedMilliseconds }
}
function Ensure-Foreground($win) {
  if (-not $win) { return $false }
  $hwnd = [IntPtr]$win.Current.NativeWindowHandle
  foreach ($i in 1..6) {
    [SFW]::SetForegroundWindow($hwnd) | Out-Null
    Start-Sleep -Milliseconds 250
    if ([SFW]::GetForegroundWindow() -eq $hwnd) { return $true }
    $r = $win.Current.BoundingRectangle
    [SFW]::Click([int]($r.X+$r.Width/2),[int]($r.Y+20))
    Start-Sleep -Milliseconds 250
    if ([SFW]::GetForegroundWindow() -eq $hwnd) { return $true }
  }
  return ([SFW]::GetForegroundWindow() -eq $hwnd)
}
# Full descendant scan, timed: this is the UIA-scan phase cost.
function Scan-UIA($win) {
  $sw = [System.Diagnostics.Stopwatch]::StartNew()
  $els = @()
  try {
    $found = $win.FindAll([System.Windows.Automation.TreeScope]::Descendants,
      [System.Windows.Automation.Condition]::TrueCondition)
    foreach ($e in $found) { $els += $e }
  } catch { Note-Exception "Scan-UIA" $_.Exception.Message }
  return [pscustomobject]@{ els=$els; ms=$sw.ElapsedMilliseconds }
}
function Find-In($els,[string]$part,[string]$type="") {
  foreach ($e in $els) {
    try {
      $typeOk = (-not $type) -or ($e.Current.ControlType.ProgrammaticName -eq "ControlType.$type")
      if ($typeOk -and $e.Current.Name -like "*$part*") { return $e }
    } catch { }
  }
  return $null
}
function Wait-El($win,[string]$part,[string]$type="",[int]$timeoutMs=15000) {
  $sw = [System.Diagnostics.Stopwatch]::StartNew(); $scans = 0; $scanMs = 0
  while ($sw.ElapsedMilliseconds -lt $timeoutMs) {
    $scan = Scan-UIA $win; $scans++; $scanMs += $scan.ms
    $el = Find-In $scan.els $part $type
    if ($el) { return [pscustomobject]@{ el=$el; ms=$sw.ElapsedMilliseconds; scans=$scans; scanMs=$scanMs; count=$scan.els.Count } }
    Start-Sleep -Milliseconds 150
  }
  return [pscustomobject]@{ el=$null; ms=$sw.ElapsedMilliseconds; scans=$scans; scanMs=$scanMs; count=0 }
}
function Click-El($el) {
  $r = $el.Current.BoundingRectangle
  [SFW]::Click([int]($r.X+$r.Width/2),[int]($r.Y+$r.Height/2))
}
function Open-Edge([string]$url) {
  $sw = [System.Diagnostics.Stopwatch]::StartNew()
  Start-Process $edge -ArgumentList "--user-data-dir=$profile","--no-first-run","--mute-audio",$url | Out-Null
  return $sw
}
function Navigate($win,[string]$url) {
  Ensure-Foreground $win | Out-Null
  [System.Windows.Forms.SendKeys]::SendWait("^l")
  Start-Sleep -Milliseconds 250
  [System.Windows.Forms.SendKeys]::SendWait("$url{ENTER}")
}
function Close-OwnTab($win) {
  if (-not $win) { return }
  Ensure-Foreground $win | Out-Null
  [System.Windows.Forms.SendKeys]::SendWait("^w")
  Start-Sleep -Milliseconds 500
}

# ---------- YouTube ----------
if ((Should-Run "YouTube") -and (Test-Path $edge)) {
  try {
    $sw = Open-Edge "https://www.youtube.com"
    $w = Wait-Window "YouTube" 25000
    Add-Result "web-yt-open" "YouTube oeffnen" ([bool]$w.win) $sw.ElapsedMilliseconds "title=$($w.win.Current.Name)"
    if ($w.win) {
      Ensure-Foreground $w.win | Out-Null
      # Consent: reject all if shown (no accept, no account).
      $consent = Wait-El $w.win "Alle ablehnen" "Button" 2500
      if (-not $consent.el) { $consent = Wait-El $w.win "Reject all" "Button" 1000 }
      if ($consent.el) {
        Click-El $consent.el
        Add-Result "web-yt-consent" "Consent abgelehnt" $true $consent.ms "scans=$($consent.scans) scanMs=$($consent.scanMs)"
        Start-Sleep -Milliseconds 800
      } else {
        Add-Result "web-yt-consent" "Kein Consent-Dialog" $true $consent.ms "scans=$($consent.scans)"
      }
      $win = Find-Window "YouTube"; if (-not $win) { $win = $w.win }
      Ensure-Foreground $win | Out-Null
      # Search via URL (deterministic) AND via search box if present:
      # measure search-box path first, it is the voice-agent path.
      $box = Wait-El $win "Suchen" "Edit" 3000
      if (-not $box.el) { $box = Wait-El $win "Search" "Edit" 1200 }
      $searchMs = 0; $searched = $false
      $sw2 = [System.Diagnostics.Stopwatch]::StartNew()
      if ($box.el) {
        Click-El $box.el; Start-Sleep -Milliseconds 300
        [System.Windows.Forms.SendKeys]::SendWait("lofi beats{ENTER}")
      } else {
        Navigate $win "https://www.youtube.com/results?search_query=lofi+beats"
      }
      $res = Wait-Window "lofi" 20000
      $searchMs = $sw2.ElapsedMilliseconds; $searched = [bool]$res.win
      Add-Result "web-yt-search" "YouTube-Suche lofi beats" $searched $searchMs "box=$([bool]$box.el) boxWaitMs=$($box.ms) scans=$($box.scans) scanMs=$($box.scanMs) title=$($res.win.Current.Name)"
      if ($res.win) {
        Ensure-Foreground $res.win | Out-Null
        Start-Sleep -Milliseconds 1000
        $scan = Scan-UIA $res.win
        $links = @($scan.els | Where-Object {
          try { $_.Current.ControlType.ProgrammaticName -eq "ControlType.Hyperlink" -and $_.Current.Name.Length -gt 15 } catch { $false } })
        Add-Result "web-yt-uia-scan" "UIA-Vollscan Suchergebnisse" ($links.Count -gt 0) $scan.ms "elements=$($scan.els.Count) links=$($links.Count)"
        if ($links.Count -gt 0) {
          $beforeTitle = $res.win.Current.Name
          $sw3 = [System.Diagnostics.Stopwatch]::StartNew()
          $vid = $null; $tried = 0
          $big = @($links | Where-Object { try { $r=$_.Current.BoundingRectangle; $r.Width -gt 180 -and $r.Height -gt 40 } catch { $false } })
          if ($big.Count -eq 0) { $big = $links }
          foreach ($candLink in $big) {
            if ($tried -ge 3 -or $vid) { break }
            $tried++
            try {
              $inv = $null
              if ($candLink.TryGetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern, [ref]$inv)) { $inv.Invoke() }
              else { Click-El $candLink }
            } catch { try { Click-El $candLink } catch { continue } }
            $waitSw = [System.Diagnostics.Stopwatch]::StartNew()
            while ($waitSw.ElapsedMilliseconds -lt 6000) {
              $cand = Find-Window "YouTube"
              if ($cand -and $cand.Current.Name -ne $beforeTitle) { $vid = $cand; break }
              Start-Sleep -Milliseconds 150
            }
          }
          Add-Result "web-yt-video" "Video oeffnen (erster Treffer)" ([bool]$vid) $sw3.ElapsedMilliseconds "title=$($vid.Current.Name)"
          if ($vid) {
            Ensure-Foreground $vid | Out-Null
            Start-Sleep -Milliseconds 1500
            [System.Windows.Forms.SendKeys]::SendWait("k")  # pause
            Start-Sleep -Milliseconds 500
            Add-Result "web-yt-pause" "Video pausiert (k, Ton aus via --mute-audio)" $true 2000 "no like/comment/subscribe"
            $sw4 = [System.Diagnostics.Stopwatch]::StartNew()
            [System.Windows.Forms.SendKeys]::SendWait("%{LEFT}")
            $back = Wait-Window "lofi" 15000
            Add-Result "web-yt-back" "Zurueck zu Suchergebnissen" ([bool]$back.win) $sw4.ElapsedMilliseconds "title=$($back.win.Current.Name)"
          }
        }
      }
      $own = Find-Window "YouTube"
      Close-OwnTab $own
    }
  } catch { Note-Exception "YouTube" $_.Exception.Message
    Add-Result "web-yt-open" "YouTube-Ablauf" $false 0 $_.Exception.Message }
}

# ---------- Gemini ----------
if ((Should-Run "Gemini") -and (Test-Path $edge)) {
  try {
    $sw = Open-Edge "https://gemini.google.com/app"
    $w = Wait-Window "Gemini" 25000
    if (-not $w.win) { $w = Wait-Window "Google" 5000 }
    Add-Result "web-gemini-open" "Gemini oeffnen" ([bool]$w.win) $sw.ElapsedMilliseconds "title=$($w.win.Current.Name)"
    if ($w.win) {
      Ensure-Foreground $w.win | Out-Null
      Start-Sleep -Milliseconds 1500
      $scan = Scan-UIA $w.win
      $login = Find-In $scan.els "Anmelden" "Button"
      if (-not $login) { $login = Find-In $scan.els "Sign in" "Button" }
      $prompt = Find-In $scan.els "Prompt" "Edit"
      if (-not $prompt) { $prompt = Find-In $scan.els "Gemini fragen" }
      if (-not $prompt) { $prompt = Find-In $scan.els "Ask Gemini" }
      Add-Result "web-gemini-uia-scan" "UIA-Vollscan Gemini" $true $scan.ms "elements=$($scan.els.Count) loginButton=$([bool]$login) prompt=$([bool]$prompt)"
      if ($prompt -and -not $login) {
        Click-El $prompt; Start-Sleep -Milliseconds 400
        $sw2 = [System.Diagnostics.Stopwatch]::StartNew()
        [System.Windows.Forms.SendKeys]::SendWait("Was ist 17+25? Antworte nur mit der Zahl.{ENTER}")
        $answered = $false
        while ($sw2.ElapsedMilliseconds -lt 45000) {
          $s2 = Scan-UIA $w.win
          $hit = Find-In $s2.els "42"
          if ($hit) { $answered = $true; break }
          Start-Sleep -Milliseconds 700
        }
        Add-Result "web-gemini-ask" "Gemini: 17+25 beantwortet" $answered $sw2.ElapsedMilliseconds "answer42=$answered"
      } elseif ($login) {
        Add-Result "web-gemini-ask" "Gemini-Frage" $false 0 "LOGIN-WALL: Anmelden-Button, kein Prompt ohne Konto (frisches Testprofil). Keine Zugangsdaten eingegeben." "machine-finding"
      } else {
        Add-Result "web-gemini-ask" "Gemini-Frage" $false 0 "Kein Prompt-Feld und kein Login-Button gefunden, Titel=$($w.win.Current.Name)" "machine-finding"
      }
      Close-OwnTab (Find-Window "Gemini")
    }
  } catch { Note-Exception "Gemini" $_.Exception.Message
    Add-Result "web-gemini-open" "Gemini-Ablauf" $false 0 $_.Exception.Message }
}

# ---------- KlausOS ----------
if ((Should-Run "KlausOS") -and (Test-Path $edge)) {
  try {
    $sw = Open-Edge "https://klaus-os.klaus-arent.de"
    $w = Wait-Window "Klaus" 25000
    if (-not $w.win) { $w = Wait-Window "Edge" 3000 }
    Add-Result "web-klausos-open" "KlausOS oeffnen (Prod)" ([bool]$w.win) $sw.ElapsedMilliseconds "title=$($w.win.Current.Name)"
    if ($w.win) {
      Ensure-Foreground $w.win | Out-Null
      Start-Sleep -Milliseconds 2000
      $scan = Scan-UIA $w.win
      $loginish = (Find-In $scan.els "Anmelden") -or (Find-In $scan.els "Login") -or (Find-In $scan.els "Magic")
      $tabs = @("Uebersicht","Gemeinsam","Stabschef","MiniApps","Canvas","Intelligence","Personen","Approvals","Projekte","Activity")
      $foundTabs = @($tabs | Where-Object { Find-In $scan.els $_ })
      Add-Result "web-klausos-uia-scan" "UIA-Vollscan KlausOS Start" $true $scan.ms "elements=$($scan.els.Count) loginHint=$([bool]$loginish) sidebarTabs=$($foundTabs -join ',')"
      $routes = @("/","/gemeinsam","/chat","/rooms","/apps","/canvas","/intelligence","/people","/approvals","/projects","/activity")
      foreach ($route in $routes) {
        $swr = [System.Diagnostics.Stopwatch]::StartNew()
        Navigate $w.win "https://klaus-os.klaus-arent.de$route"
        # Settle: poll UIA element count until stable twice or timeout.
        $scanMs = 0; $count = 0
        while ($swr.ElapsedMilliseconds -lt 15000) {
          Start-Sleep -Milliseconds 120
          $t2 = (Find-Window "Klaus")
          if ($t2 -and ($route -eq "/" -or $t2.Current.Name -like "*klaus-os.klaus-arent.de$route*")) {
            $s = Scan-UIA $w.win; $scanMs += $s.ms; $count = $s.els.Count
            if ($count -gt 5) { break }
          }
        }
        $title = (Find-Window "Klaus").Current.Name
        $isLogin = $title -like "*Login*" -or $title -like "*Anmelden*"
        $status = if ($isLogin) { "machine-finding" } else { "" }
        Add-Result "web-klausos$($route -replace '/','-')" "KlausOS Tab $route" (-not $isLogin) $swr.ElapsedMilliseconds "title=$title elements=$count scanMs=$scanMs" $status
      }
      Close-OwnTab (Find-Window "Klaus")
    }
  } catch { Note-Exception "KlausOS" $_.Exception.Message
    Add-Result "web-klausos-open" "KlausOS-Ablauf" $false 0 $_.Exception.Message }
}

# ---------- Sturzflug --say latency probes (Tier-0, dry-run) ----------
if ((Should-Run "Say") -and $Exe -and (Test-Path $Exe)) {
  $probes = @(
    "Luno, oeffne YouTube",
    "Luno, naechster Tab",
    "Luno, such in YouTube nach lofi beats",
    "Luno, schliess das"
  )
  foreach ($p in $probes) {
    try {
      $sw = [System.Diagnostics.Stopwatch]::StartNew()
      $out = & $Exe --dry-run --live off --no-overlay --local-selector off --say $p 2>&1 | Out-String
      $sw.Stop()
      $gesamt = if ($out -match "gesamt ([0-9.]+) ms") { $Matches[1] } else { "?" }
      $err = if ($out -match "\[FEHLER\] (.+)") { $Matches[1] } else { "" }
      if ($err) { Note-Exception "say:$p" $err }
      Add-Result "say-$($p -replace '[^a-zA-Z0-9]+','-')" "say dry-run: $p" (-not $err) $sw.ElapsedMilliseconds "gesamtMs=$gesamt err=$err"
    } catch { Note-Exception "say:$p" $_.Exception.Message }
  }
  try {
    $sw = [System.Diagnostics.Stopwatch]::StartNew()
    $out = & $Exe doctor --ping=false 2>&1 | Out-String
    $sw.Stop()
    $uia = if ($out -match "UIA lokal:\s+(.+)") { $Matches[1].Trim() } else { "?" }
    $cap = if ($out -match "Capture:\s+(.+)") { $Matches[1].Trim() } else { "?" }
    Add-Result "say-doctor" "doctor Phasen" $true $sw.ElapsedMilliseconds "uia=[$uia] capture=[$cap]"
  } catch { Note-Exception "doctor" $_.Exception.Message }
}

if ($fgBefore -ne [IntPtr]::Zero) { [SFW]::SetForegroundWindow($fgBefore) | Out-Null }
$passed = @($results | Where-Object status -eq "pass").Count
$failed = @($results | Where-Object status -eq "fail").Count
$findings = @($results | Where-Object status -eq "machine-finding").Count
$summary = [ordered]@{ at=(Get-Date -Format o); total=$results.Count; passed=$passed;
  failed=$failed; machineFindings=$findings; exceptions=$exceptions; results=$results }
$summary | ConvertTo-Json -Depth 5 | Out-File (Join-Path $TestDir "web-nav-results.json") -Encoding utf8
Write-Host "web-nav: $passed/$($results.Count) passed, $failed failed, $findings finding(s), $($exceptions.Count) exception(s)"
if ($failed -gt 0) { exit 1 }
if ($findings -gt 0) { exit 3 }
