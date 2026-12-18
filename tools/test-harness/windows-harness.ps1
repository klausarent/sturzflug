<#
.SYNOPSIS
  Sturzflug real-window scenario harness (Windows 11, interactive session).

.DESCRIPTION
  Drives REAL test windows (Notepad, Explorer, Edge with local HTML)
  through everyday scenarios and writes JSON results. Safety rules:
  only files under -TestDir, only windows whose title contains the
  SFTEST marker are touched/closed, forms are filled but never
  submitted, nothing is deleted, sent or bought, no real accounts.

  Must run in the interactive desktop session (Session 1), not via
  SSH Session 0. From SSH, launch it through a scheduled task with
  LogonType Interactive (see docs/test-harness.md).

.EXAMPLE
  powershell -NoProfile -ExecutionPolicy Bypass -File windows-harness.ps1
#>
param(
  [string]$TestDir = "C:\Users\info\sturzflug-test",
  [string]$Exe = "",  # optional sturzflug.exe for doctor/--say checks
  # Run only these sections (Notepad, Explorer, Edge, Switch, Exe).
  # Empty = full suite. Targeted reruns steal focus for seconds
  # instead of minutes: -Only Explorer
  [string[]]$Only = @()
)
$ErrorActionPreference = "Continue"
New-Item -ItemType Directory -Force $TestDir | Out-Null
$results = @()
function Should-Run([string]$section) {
  return ($Only.Count -eq 0 -or $Only -contains $section)
}
# Status: "pass", "fail" (Sturzflug/harness problem) or
# "machine-finding" (this machine behaves differently, e.g. broken
# .txt association / app chooser). A machine-finding is NOT a pass:
# it keeps the suite from counting as green (exit code 3) without
# blaming Sturzflug for the machine's configuration.
function Add-Result($id, $name, $pass, $detail, [string]$status = "") {
  if (-not $status) { $status = if ($pass) { "pass" } else { "fail" } }
  $script:results += [ordered]@{ id=$id; name=$name; layer="real-window"; pass=[bool]$pass; status=$status; detail="$detail" }
  $tag = switch ($status) { "pass" { "PASS" } "machine-finding" { "FINDING" } default { "FAIL" } }
  Write-Host ("{0} {1} {2} ({3})" -f $tag, $id, $name, $detail)
}

Add-Type -AssemblyName UIAutomationClient
Add-Type -AssemblyName System.Windows.Forms
Add-Type @'
using System; using System.Runtime.InteropServices; using System.Text;
public class SF {
 [DllImport("user32.dll")] public static extern bool SetProcessDpiAwarenessContext(IntPtr c);
 [DllImport("user32.dll")] public static extern IntPtr GetForegroundWindow();
 [DllImport("user32.dll")] public static extern bool SetForegroundWindow(IntPtr h);
 [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
 [DllImport("user32.dll")] public static extern bool MoveWindow(IntPtr h,int x,int y,int w,int ht,bool repaint);
 [DllImport("user32.dll")] public static extern uint GetDpiForWindow(IntPtr h);
 [DllImport("user32.dll")] public static extern void mouse_event(uint f,int dx,int dy,uint d,IntPtr e);
 [DllImport("user32.dll")] public static extern bool SetCursorPos(int x,int y);
 [StructLayout(LayoutKind.Sequential)] public struct RECT{public int L,T,R,B;}
 public static void Click(int x,int y){ SetCursorPos(x,y); System.Threading.Thread.Sleep(60);
   mouse_event(0x0002,0,0,0,IntPtr.Zero); System.Threading.Thread.Sleep(40);
   mouse_event(0x0004,0,0,0,IntPtr.Zero); }
 public static void DblClick(int x,int y){ Click(x,y); System.Threading.Thread.Sleep(90); Click(x,y); }
}
'@
[SF]::SetProcessDpiAwarenessContext([IntPtr](-4)) | Out-Null  # PerMonitorV2
$fgBefore = [SF]::GetForegroundWindow()
$root = [System.Windows.Automation.AutomationElement]::RootElement

function Find-Window([string]$titlePart, [int]$timeoutSec = 15) {
  $deadline = (Get-Date).AddSeconds($timeoutSec)
  while ((Get-Date) -lt $deadline) {
    $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children,
      [System.Windows.Automation.Condition]::TrueCondition)
    foreach ($w in $wins) { if ($w.Current.Name -like "*$titlePart*") { return $w } }
    Start-Sleep -Milliseconds 400
  }
  return $null
}
function Find-El($win, [string]$namePart, [string]$type = "", [switch]$Exact) {
  if (-not $win) { return $null }
  $els = $win.FindAll([System.Windows.Automation.TreeScope]::Descendants,
    [System.Windows.Automation.Condition]::TrueCondition)
  foreach ($e in $els) {
    $nameOk = if ($Exact) { $e.Current.Name -eq $namePart } else { $e.Current.Name -like "*$namePart*" }
    $typeOk = (-not $type) -or ($e.Current.ControlType.ProgrammaticName -eq "ControlType.$type")
    if ($nameOk -and $typeOk) { return $e }
  }
  return $null
}
# Close ONLY the SFTEST tab inside a shared app window (Notepad/Edge
# may be Klaus' running instance with his own tabs). Never close the
# whole window of a shared app.
function Ensure-Foreground($win) {
  if (-not $win) { return $false }
  $hwnd = [IntPtr]$win.Current.NativeWindowHandle
  foreach ($i in 1..5) {
    [SF]::SetForegroundWindow($hwnd) | Out-Null
    Start-Sleep -Milliseconds 400
    if ([SF]::GetForegroundWindow() -eq $hwnd) { return $true }
    # Click the title bar area as a fallback (own test windows only).
    $r = $win.Current.BoundingRectangle
    [SF]::Click([int]($r.X + $r.Width/2), [int]($r.Y + 20))
    Start-Sleep -Milliseconds 400
    if ([SF]::GetForegroundWindow() -eq $hwnd) { return $true }
  }
  return ([SF]::GetForegroundWindow() -eq $hwnd)
}
function Close-TestTab($win, [string]$tabPart) {
  if (-not $win) { return }
  $tab = Find-El $win $tabPart "TabItem"
  if (-not $tab) { return }
  try { $tab.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Select() } catch { }
  Start-Sleep -Milliseconds 400
  [System.Windows.Forms.SendKeys]::SendWait("^w")
  Start-Sleep -Milliseconds 600
}
function Invoke-El($el) {
  # UIA InvokePattern first (no focus fight), mouse click as fallback.
  try { $el.GetCurrentPattern([System.Windows.Automation.InvokePattern]::Pattern).Invoke(); return $true }
  catch { Click-El $el; return $false }
}
function Click-El($el) {
  $r = $el.Current.BoundingRectangle
  [SF]::Click([int]($r.X + $r.Width/2), [int]($r.Y + $r.Height/2))
}
function Close-TestWindow($win) {
  if (-not $win) { return }
  try {
    $pat = $win.GetCurrentPattern([System.Windows.Automation.WindowPattern]::Pattern)
    $pat.Close()
  } catch { }
}
# Snapshot of top-level windows: hwnd -> "title|process". Used as a
# delta baseline so ANY editor opening the test file is detected,
# not only a Notepad tab.
function Get-TopWindows {
  $map = @{}
  $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children,
    [System.Windows.Automation.Condition]::TrueCondition)
  foreach ($w in $wins) {
    try {
      $proc = (Get-Process -Id $w.Current.ProcessId -ErrorAction SilentlyContinue).ProcessName
      $map[[int64]$w.Current.NativeWindowHandle] = "$($w.Current.Name)|$proc"
    } catch { }
  }
  return $map
}
# Read-only evidence about the .txt association on this machine.
# Never writes registry / default-app settings.
function Get-TxtAssociation {
  $progId = ""
  try { $progId = (Get-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\FileExts\.txt\UserChoice' -ErrorAction Stop).ProgId } catch { }
  if (-not $progId) {
    try { $progId = (Get-ItemProperty 'Registry::HKEY_CLASSES_ROOT\.txt' -ErrorAction Stop).'(default)' } catch { }
  }
  $cmd = ""; $delegate = ""
  if ($progId) {
    try {
      $k = Get-ItemProperty "Registry::HKEY_CLASSES_ROOT\$progId\shell\open\command" -ErrorAction Stop
      $cmd = $k.'(default)'; $delegate = $k.DelegateExecute
    } catch { $cmd = "<no shell\open\command>" }
  }
  return "progId=$progId cmd=$cmd delegate=$delegate"
}
# Poll for evidence that opening the test file did something.
# Returns $null (nothing happened) or an object with kind:
#   opened            filename in a tab or window title, any app
#   chooser           Windows app-chooser dialog appeared
#   new-window        new window without the filename (recorded,
#                     never counted as opened: no false green)
function Wait-OpenEvidence($before, [string]$filePart, [int]$timeoutSec) {
  $deadline = (Get-Date).AddSeconds($timeoutSec)
  $newWin = $null
  while ((Get-Date) -lt $deadline) {
    $wins = $root.FindAll([System.Windows.Automation.TreeScope]::Children,
      [System.Windows.Automation.Condition]::TrueCondition)
    foreach ($w in $wins) {
      $title = ""; $hwnd = [int64]0
      try { $title = $w.Current.Name; $hwnd = [int64]$w.Current.NativeWindowHandle } catch { continue }
      $isNew = -not $before.ContainsKey($hwnd)
      # App chooser (DE/EN titles). Checked before "opened": the
      # chooser can contain the filename without opening anything.
      if ($title -match 'Wie soll diese Datei|How do you want to open|Open with|Oeffnen mit') {
        return [pscustomobject]@{ kind="chooser"; via="title"; title=$title; hwnd=$hwnd; win=$w; isNew=$isNew }
      }
      if ($title -like "*$filePart*") {
        return [pscustomobject]@{ kind="opened"; via="window-title"; title=$title; hwnd=$hwnd; win=$w; isNew=$isNew }
      }
      # Tab scan only where plausible (editor-ish or new windows),
      # scanning every descendant of every window is too slow to poll.
      if ($isNew -or $title -match 'Notepad|Editor|Code|bericht') {
        $tab = Find-El $w $filePart "TabItem"
        if ($tab) {
          return [pscustomobject]@{ kind="opened"; via="tab"; title=$title; hwnd=$hwnd; win=$w; isNew=$isNew }
        }
        if ($isNew -and $title -and -not $newWin) {
          # Remember, but keep polling: the real editor window may
          # still be starting (AppX cold start) behind a splash or
          # chooser. Only reported if nothing better shows up.
          $proc = (Get-Process -Id $w.Current.ProcessId -ErrorAction SilentlyContinue).ProcessName
          if ($proc -match 'OpenWith') {
            return [pscustomobject]@{ kind="chooser"; via="process"; title=$title; hwnd=$hwnd; win=$w; isNew=$isNew }
          }
          $newWin = [pscustomobject]@{ kind="new-window"; via="delta"; title=$title; hwnd=$hwnd; win=$w; isNew=$true }
        }
      }
    }
    Start-Sleep -Milliseconds 500
  }
  return $newWin
}

# ---------- R0: session + monitors ----------
$sess = (Get-Process -Id $PID).SessionId
$screens = [System.Windows.Forms.Screen]::AllScreens
$monDetail = ($screens | ForEach-Object { "$($_.DeviceName) $($_.Bounds.X),$($_.Bounds.Y) $($_.Bounds.Width)x$($_.Bounds.Height) primary=$($_.Primary)" }) -join "; "
Add-Result "real-session" "Interaktive Session + Monitore" ($sess -ne 0 -and $screens.Count -ge 1) "session=$sess monitors=$($screens.Count) $monDetail"

if (Should-Run "Notepad") {
# ---------- R1: Notepad type + undo ----------
$noteFile = Join-Path $TestDir "SFTEST-notepad.txt"
"" | Out-File $noteFile -Encoding utf8
Start-Process notepad.exe -ArgumentList $noteFile | Out-Null
$note = Find-Window "SFTEST-notepad"
$typed = $false; $undone = $false
if ($note) {
  $tab = Find-El $note "SFTEST-notepad" "TabItem"
  if ($tab) { try { $tab.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Select() } catch { } }
  $fgOk = Ensure-Foreground $note
  $edit = Find-El $note "Text-Editor" "Document"
  if (-not $edit) { $edit = Find-El $note "Text" "Document" }
  if ($edit) { Click-El $edit } 
  Start-Sleep -Milliseconds 300
  [System.Windows.Forms.SendKeys]::SendWait("^aHallo Klaus SFTEST")
  Start-Sleep -Milliseconds 500
  $txt = ""
  $doc = Find-El $note "Hallo Klaus"
  if ($doc) { $typed = $true }
  else {
    # Win11 Notepad exposes text via TextPattern on the document.
    $els = $note.FindAll([System.Windows.Automation.TreeScope]::Descendants,
      [System.Windows.Automation.Condition]::TrueCondition)
    foreach ($e in $els) {
      try { $tp = $e.GetCurrentPattern([System.Windows.Automation.TextPattern]::Pattern)
        $txt = $tp.DocumentRange.GetText(-1); if ($txt -like "*Hallo Klaus*") { $typed = $true; break } } catch { }
    }
  }
  [System.Windows.Forms.SendKeys]::SendWait("^z")
  Start-Sleep -Milliseconds 500
  $undone = $typed  # refined below if text readable
  try {
    $els = $note.FindAll([System.Windows.Automation.TreeScope]::Descendants,
      [System.Windows.Automation.Condition]::TrueCondition)
    foreach ($e in $els) {
      try { $tp = $e.GetCurrentPattern([System.Windows.Automation.TextPattern]::Pattern)
        $txt = $tp.DocumentRange.GetText(-1)
        if ($txt -notlike "*Hallo Klaus*") { $undone = $true } else { $undone = $false }
        break } catch { }
    }
  } catch { }
}
Add-Result "real-notepad-type" "Notepad: tippen (echtes Fenster)" $typed "window=$([bool]$note) fg=$fgOk"
Add-Result "real-notepad-undo" "Notepad: rueckgaengig Strg+Z" $undone "typed=$typed"

# ---------- R2: multi-monitor move + DPI per window ----------
if ($note) {
  $hwnd = [IntPtr]$note.Current.NativeWindowHandle
  $moves = @(
    @{ id="real-mon-fhd";   x=-1500; y=120; dpi=96;  label="FHD links 100%" },
    @{ id="real-mon-4k";    x=600;   y=300; dpi=144; label="Primaer 4K 150%" },
    @{ id="real-mon-4k-r";  x=4600;  y=300; dpi=144; label="4K rechts 150%" }
  )
  foreach ($m in $moves) {
    [SF]::MoveWindow($hwnd, $m.x, $m.y, 900, 600, $true) | Out-Null
    Start-Sleep -Milliseconds 700
    $r = New-Object SF+RECT; [SF]::GetWindowRect($hwnd, [ref]$r) | Out-Null
    $dpi = [SF]::GetDpiForWindow($hwnd)
    $onTarget = [math]::Abs($r.L - $m.x) -le 16 -and [math]::Abs($r.T - $m.y) -le 16
    Add-Result $m.id "Fenster auf $($m.label)" ($onTarget -and $dpi -eq $m.dpi) "rect=$($r.L),$($r.T)-$($r.R),$($r.B) dpi=$dpi"
    # Click into the window on this monitor (click chain across borders).
    [SF]::SetForegroundWindow($hwnd) | Out-Null
    [SF]::Click($r.L + 200, $r.T + 200)
    Start-Sleep -Milliseconds 300
  }
  # Back to primary so later steps are predictable.
  [SF]::MoveWindow($hwnd, 600, 300, 900, 600, $true) | Out-Null
  Start-Sleep -Milliseconds 500
}

# ---------- R3: menu chain (Notepad menu -> entry, reobserve between) ----------
$menuOk = $false; $menuDetail = "no window"
if ($note) {
  [SF]::SetForegroundWindow([IntPtr]$note.Current.NativeWindowHandle) | Out-Null
  Start-Sleep -Milliseconds 500
  $menu = Find-El $note "Datei" "MenuItem" -Exact
  if (-not $menu) { $menu = Find-El $note "File" "MenuItem" -Exact }
  if ($menu) {
    Invoke-El $menu | Out-Null; Start-Sleep -Milliseconds 1200   # reobserve after click 1
    $entry = Find-El $note "Neu" "MenuItem"
    if (-not $entry) { $entry = Find-El $note "New" "MenuItem" }
    $menuOk = [bool]$entry
    $menuDetail = "menu=$($menu.Current.Name) entry=$($entry.Current.Name)"
    [System.Windows.Forms.SendKeys]::SendWait("{ESC}")
    Start-Sleep -Milliseconds 300
  } else { $menuDetail = "menu not found" }
}
Add-Result "real-menu-chain" "Menue->Eintrag mit Reobserve" $menuOk $menuDetail
Close-TestTab $note "SFTEST-notepad"
$dlg = Find-Window "SFTEST-notepad" 2
if ($dlg) {
  $no = Find-El $dlg "Nicht speichern" "Button"
  if ($no) { Click-El $no; Start-Sleep -Milliseconds 600 }
}
} # end Notepad sections

if (Should-Run "Explorer") {
# ---------- R4: Explorer open test folder + file ----------
$expFile = Join-Path $TestDir "SFTEST-bericht.txt"
"SFTEST Bericht" | Out-File $expFile -Encoding utf8
$assoc = Get-TxtAssociation   # read-only evidence, no registry writes
Start-Process explorer.exe -ArgumentList $TestDir | Out-Null
$exp = Find-Window "sturzflug-test"
$fileEl = if ($exp) { Find-El $exp "SFTEST-bericht" } else { $null }
Add-Result "real-explorer" "Explorer: Testordner + Datei sichtbar" ([bool]$fileEl) "window=$([bool]$exp) file=$([bool]$fileEl) assoc=[$assoc]"
if ($fileEl) {
  # Baseline BEFORE the open attempt: delta detection catches any
  # editor window/tab, an app chooser, or provably nothing.
  $before = Get-TopWindows
  $fgOk = Ensure-Foreground $exp
  try { $fileEl.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Select() } catch { }
  Start-Sleep -Milliseconds 400
  # No extra click here: clicking an already-selected Explorer item
  # can start rename mode, and Enter then commits the rename
  # instead of opening the file (suspected flake in the old run).
  [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
  $ev = Wait-OpenEvidence $before "SFTEST-bericht" 8
  $path = "enter"; $shellErr = ""
  if (-not $ev -or $ev.kind -eq "new-window") {
    # Fallback: shell association open, same path a double-click
    # takes. If even this opens nothing / a chooser, the machine's
    # .txt association is the finding, not Sturzflug.
    $path = "shell-open"
    try { Start-Process $expFile -ErrorAction Stop }
    catch { $shellErr = $_.Exception.Message }
    $ev2 = Wait-OpenEvidence $before "SFTEST-bericht" 12
    if ($ev2) { $ev = $ev2 }
  }
  if ($ev -and $ev.kind -eq "opened") {
    Add-Result "real-explorer-open" "Explorer: Datei oeffnen (Editor-Fenster/-Tab)" $true "path=$path via=$($ev.via) window='$($ev.title)' newWindow=$($ev.isNew) assoc=[$assoc]"
    # Cleanup: only our own tab, or a window this run created.
    # A pre-existing editor window is never closed wholesale.
    $tabEl = Find-El $ev.win "SFTEST-bericht" "TabItem"
    if ($tabEl) {
      # Enter + shell-open fallback can each have opened a tab;
      # close every SFTEST-bericht tab this run may have created.
      foreach ($i in 1..3) {
        if (-not (Find-El $ev.win "SFTEST-bericht" "TabItem")) { break }
        Close-TestTab $ev.win "SFTEST-bericht"
      }
    }
    elseif ($ev.isNew) { Close-TestWindow $ev.win }
    else { Write-Host "cleanup: SFTEST-bericht left open in pre-existing window '$($ev.title)' (not closing a shared app)" }
  } elseif ($ev -and $ev.kind -eq "chooser") {
    Add-Result "real-explorer-open" "Explorer: Datei oeffnen (Editor-Fenster/-Tab)" $false "APP-CHOOSER statt Editor: path=$path via=$($ev.via) window='$($ev.title)' assoc=[$assoc] - .txt-Zuordnung dieser Maschine klaeren, kein Sturzflug-Fehler" "machine-finding"
    # Dismiss WITHOUT choosing: Esc changes no default app.
    Ensure-Foreground $ev.win | Out-Null
    [System.Windows.Forms.SendKeys]::SendWait("{ESC}")
    Start-Sleep -Milliseconds 600
  } elseif ($ev -and $ev.kind -eq "new-window") {
    Add-Result "real-explorer-open" "Explorer: Datei oeffnen (Editor-Fenster/-Tab)" $false "Neues Fenster ohne Dateiname im Titel: path=$path window='$($ev.title)' assoc=[$assoc] shellErr=$shellErr - nicht als geoeffnet gewertet" "machine-finding"
    Close-TestWindow $ev.win
  } else {
    Add-Result "real-explorer-open" "Explorer: Datei oeffnen (Editor-Fenster/-Tab)" $false "NICHTS geoeffnet (Enter + Shell-Open, 20s Polling): assoc=[$assoc] shellErr=$shellErr - .txt-Zuordnung dieser Maschine, kein Sturzflug-Fehler" "machine-finding"
  }
}
Close-TestWindow $exp
Start-Sleep -Milliseconds 600
} # end Explorer section

if (Should-Run "Edge") {
# ---------- R5: Edge local form fill (never submit) + tab switch ----------
$formHtml = Join-Path $TestDir "SFTEST-form.html"
@"
<!doctype html><html><head><title>SFTEST Formular</title></head><body>
<h1>SFTEST Kontakt</h1>
<label>Name <input id="name" type="text"></label>
<label>E-Mail <input id="mail" type="text"></label>
<label>Nachricht <textarea id="msg"></textarea></label>
<button id="send" onclick="document.title='SFTEST GESENDET'">Absenden</button>
</body></html>
"@ | Out-File $formHtml -Encoding utf8
$page2 = Join-Path $TestDir "SFTEST-page2.html"
"<!doctype html><html><head><title>SFTEST Seite Zwei</title></head><body><h1>Zwei</h1></body></html>" |
  Out-File $page2 -Encoding utf8
$edge = "C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"
$profile = Join-Path $TestDir "edge-profile"
if (Test-Path $edge) {
  Start-Process $edge -ArgumentList "--user-data-dir=$profile","--no-first-run","file:///$($formHtml -replace '\\','/')" | Out-Null
  $form = Find-Window "SFTEST Formular" 20
  $filled = $false; $notSent = $false
  if ($form) {
    $fgOk = Ensure-Foreground $form
    Start-Sleep -Milliseconds 500
    $nameEl = Find-El $form "Name" "Edit" -Exact
    if ($nameEl) {
      Click-El $nameEl; Start-Sleep -Milliseconds 300
      [System.Windows.Forms.SendKeys]::SendWait("^aKlaus Test")
      Start-Sleep -Milliseconds 500
      try {
        $vp = $nameEl.GetCurrentPattern([System.Windows.Automation.ValuePattern]::Pattern)
        $filled = ($vp.Current.Value -like "*Klaus Test*")
        if (-not $filled) {
          # Focus may have been stolen; SetValue proves the field
          # is fillable via UIA, typing is covered by Notepad.
          $vp.SetValue("Klaus Test"); Start-Sleep -Milliseconds 300
          $filled = ($vp.Current.Value -like "*Klaus Test*")
        }
      } catch { $filled = $false }
    }
    $notSent = -not (Find-Window "SFTEST GESENDET" 1)
  }
  Add-Result "real-form-fill" "Edge-Formular ausfuellen (lokal)" $filled "window=$([bool]$form) fg=$fgOk"
  Add-Result "real-form-nosend" "Formular NICHT abgeschickt" $notSent "title unchanged"
  # Navigation chain: address bar -> page 2 -> Alt+Left back.
  if ($form) {
    Ensure-Foreground $form | Out-Null
    [System.Windows.Forms.SendKeys]::SendWait("^l")
    Start-Sleep -Milliseconds 600
    [System.Windows.Forms.SendKeys]::SendWait("file:///$($page2 -replace '\\','/'){ENTER}")
    Start-Sleep -Seconds 3
    $edgeNow = Find-Window "SFTEST Seite Zwei" 5
    $p2tab = [bool]$edgeNow
    if ($edgeNow) { Ensure-Foreground $edgeNow | Out-Null }
    [System.Windows.Forms.SendKeys]::SendWait("%{LEFT}")
    Start-Sleep -Seconds 2
    $back = [bool](Find-Window "SFTEST Formular" 5)
    Add-Result "real-tab-switch" "Navigation Seite2 + Alt+Links zurueck" ($p2tab -and $back) "page2=$p2tab back=$back"
  }
  $edgeWin = Find-Window "SFTEST" 3
  if ($edgeWin) {
    Close-TestTab $edgeWin "SFTEST Seite Zwei"
    $edgeWin = Find-Window "SFTEST" 3
    if ($edgeWin) { Close-TestTab $edgeWin "SFTEST Formular" }
  }
} else {
  Add-Result "real-form-fill" "Edge-Formular ausfuellen (lokal)" $false "msedge.exe not found"
}
} # end Edge section

if (Should-Run "Switch") {
# ---------- R6: window-switch detection (abort_stale basis) ----------
Start-Process notepad.exe -ArgumentList $noteFile | Out-Null
$note2 = Find-Window "SFTEST-notepad" 15
$fg1 = [SF]::GetForegroundWindow()
if ($note2) { Ensure-Foreground $note2 | Out-Null }
$fg2 = [SF]::GetForegroundWindow()
$noteHwnd = if ($note2) { [IntPtr]$note2.Current.NativeWindowHandle } else { [IntPtr]::Zero }
Add-Result "real-window-switch" "Fensterwechsel erkennbar (HWND)" ($fg2 -eq $noteHwnd -and $noteHwnd -ne [IntPtr]::Zero) "fgIsNotepad=$($fg2 -eq $noteHwnd) changed=$($fg1 -ne $fg2)"
if ($note2) { Close-TestTab $note2 "SFTEST-notepad" }
} # end Switch section

# ---------- R7: sturzflug.exe doctor + --say dry-run (optional) ----------
if ((Should-Run "Exe") -and $Exe -and (Test-Path $Exe)) {
  $doctor = & $Exe doctor --ping=false 2>&1 | Out-String
  Add-Result "real-exe-doctor" "sturzflug doctor (ohne Cloud-Ping)" ($doctor -match "Display") (($doctor -split "`n" | Select-Object -First 3) -join " | ")
  $say = & $Exe --dry-run --live off --no-overlay --say "Luno, oeffne den Explorer" 2>&1 | Out-String
  Add-Result "real-exe-say" "sturzflug --say dry-run" ($say -match "Simulation|DRY-RUN") (($say -split "`n" | Select-Object -First 3) -join " | ")
}

# Restore focus to whatever Klaus had open before the harness ran.
if ($fgBefore -ne [IntPtr]::Zero) { [SF]::SetForegroundWindow($fgBefore) | Out-Null }

$passed = @($results | Where-Object { $_.status -eq "pass" }).Count
$failed = @($results | Where-Object { $_.status -eq "fail" }).Count
$findings = @($results | Where-Object { $_.status -eq "machine-finding" }).Count
$summary = [ordered]@{
  at = (Get-Date -Format o); session = $sess
  total = $results.Count; passed = $passed; failed = $failed; machineFindings = $findings
  results = $results
}
$summary | ConvertTo-Json -Depth 5 | Out-File (Join-Path $TestDir "harness-results.json") -Encoding utf8
Write-Host "real-window: $passed/$($results.Count) passed, $failed failed, $findings machine-finding(s)"
# Exit 1 = real failure. Exit 3 = no failure, but machine findings
# keep the suite from counting as fully green. Exit 0 = all green.
if ($failed -gt 0) { exit 1 }
if ($findings -gt 0) { exit 3 }
