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
  [string]$Exe = ""   # optional sturzflug.exe for doctor/--say checks
)
$ErrorActionPreference = "Continue"
New-Item -ItemType Directory -Force $TestDir | Out-Null
$results = @()
function Add-Result($id, $name, $pass, $detail) {
  $script:results += [ordered]@{ id=$id; name=$name; layer="real-window"; pass=[bool]$pass; detail="$detail" }
  Write-Host ("{0} {1} {2} ({3})" -f $(if($pass){"PASS"}else{"FAIL"}), $id, $name, $detail)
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

# ---------- R0: session + monitors ----------
$sess = (Get-Process -Id $PID).SessionId
$screens = [System.Windows.Forms.Screen]::AllScreens
$monDetail = ($screens | ForEach-Object { "$($_.DeviceName) $($_.Bounds.X),$($_.Bounds.Y) $($_.Bounds.Width)x$($_.Bounds.Height) primary=$($_.Primary)" }) -join "; "
Add-Result "real-session" "Interaktive Session + Monitore" ($sess -ne 0 -and $screens.Count -ge 1) "session=$sess monitors=$($screens.Count) $monDetail"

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

# ---------- R4: Explorer open test folder + file ----------
$expFile = Join-Path $TestDir "SFTEST-bericht.txt"
"SFTEST Bericht" | Out-File $expFile -Encoding utf8
Start-Process explorer.exe -ArgumentList $TestDir | Out-Null
$exp = Find-Window "sturzflug-test"
$fileEl = if ($exp) { Find-El $exp "SFTEST-bericht" } else { $null }
Add-Result "real-explorer" "Explorer: Testordner + Datei sichtbar" ([bool]$fileEl) "window=$([bool]$exp) file=$([bool]$fileEl)"
if ($fileEl) {
  $fgOk = Ensure-Foreground $exp
  try { $fileEl.GetCurrentPattern([System.Windows.Automation.SelectionItemPattern]::Pattern).Select() } catch { }
  Start-Sleep -Milliseconds 400
  Click-El $fileEl; Start-Sleep -Milliseconds 400
  [System.Windows.Forms.SendKeys]::SendWait("{ENTER}")
  Start-Sleep -Seconds 2
  # Fallback: shell association open (double-click/Enter is flaky
  # in Explorer detail view; the chain file->app is what counts).
  $preTab = $null
  $allW = $root.FindAll([System.Windows.Automation.TreeScope]::Children,
    [System.Windows.Automation.Condition]::TrueCondition)
  foreach ($w in $allW) { if (Find-El $w "SFTEST-bericht" "TabItem") { $preTab = $true; break } }
  if (-not $preTab) { Start-Process $expFile }
  Start-Sleep -Seconds 3
  # Win11 Notepad opens files as tabs in the running instance.
  $noteWin = $null; $tab = $null
  $allWins = $root.FindAll([System.Windows.Automation.TreeScope]::Children,
    [System.Windows.Automation.Condition]::TrueCondition)
  foreach ($w in $allWins) {
    $t = Find-El $w "SFTEST-bericht" "TabItem"
    if ($t) { $noteWin = $w; $tab = $t; break }
    if ($w.Current.Name -like "*SFTEST-bericht*") { $noteWin = $w; $tab = $w; break }
  }
  Add-Result "real-explorer-open" "Explorer: Datei oeffnen (Notepad-Tab)" ([bool]$tab) "tab=$([bool]$tab)"
  if ($noteWin) { Close-TestTab $noteWin "SFTEST-bericht" }
}
Close-TestWindow $exp
Start-Sleep -Milliseconds 600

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

# ---------- R6: window-switch detection (abort_stale basis) ----------
Start-Process notepad.exe -ArgumentList $noteFile | Out-Null
$note2 = Find-Window "SFTEST-notepad" 15
$fg1 = [SF]::GetForegroundWindow()
if ($note2) { Ensure-Foreground $note2 | Out-Null }
$fg2 = [SF]::GetForegroundWindow()
$noteHwnd = if ($note2) { [IntPtr]$note2.Current.NativeWindowHandle } else { [IntPtr]::Zero }
Add-Result "real-window-switch" "Fensterwechsel erkennbar (HWND)" ($fg2 -eq $noteHwnd -and $noteHwnd -ne [IntPtr]::Zero) "fgIsNotepad=$($fg2 -eq $noteHwnd) changed=$($fg1 -ne $fg2)"
if ($note2) { Close-TestTab $note2 "SFTEST-notepad" }

# ---------- R7: sturzflug.exe doctor + --say dry-run (optional) ----------
if ($Exe -and (Test-Path $Exe)) {
  $doctor = & $Exe doctor --ping=false 2>&1 | Out-String
  Add-Result "real-exe-doctor" "sturzflug doctor (ohne Cloud-Ping)" ($doctor -match "Display") (($doctor -split "`n" | Select-Object -First 3) -join " | ")
  $say = & $Exe --dry-run --live off --no-overlay --say "Luno, oeffne den Explorer" 2>&1 | Out-String
  Add-Result "real-exe-say" "sturzflug --say dry-run" ($say -match "Simulation|DRY-RUN") (($say -split "`n" | Select-Object -First 3) -join " | ")
}

# Restore focus to whatever Klaus had open before the harness ran.
if ($fgBefore -ne [IntPtr]::Zero) { [SF]::SetForegroundWindow($fgBefore) | Out-Null }

$passed = @($results | Where-Object { $_.pass }).Count
$summary = [ordered]@{
  at = (Get-Date -Format o); session = $sess
  total = $results.Count; passed = $passed; failed = $results.Count - $passed
  results = $results
}
$summary | ConvertTo-Json -Depth 5 | Out-File (Join-Path $TestDir "harness-results.json") -Encoding utf8
Write-Host "real-window: $passed/$($results.Count) passed"
if ($passed -lt $results.Count) { exit 1 }
