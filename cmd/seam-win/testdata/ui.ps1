# Looks at windows for the tests, with the interface that screen readers use.
# Takes a command per line and answers each with a line.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes, System.Windows.Forms, System.Drawing
Add-Type -Namespace Seam -Name Native -MemberDefinition @'
[DllImport("user32.dll", CharSet = CharSet.Unicode)]
public static extern IntPtr SendMessageTimeoutW(IntPtr hwnd, uint msg, IntPtr w, string l, uint flags, uint wait, out IntPtr result);
'@
$Element = [System.Windows.Automation.AutomationElement]
$utf8 = New-Object System.Text.UTF8Encoding $false
$commands = New-Object System.IO.StreamReader ([Console]::OpenStandardInput()), $utf8
$answers = New-Object System.IO.StreamWriter ([Console]::OpenStandardOutput()), $utf8

function Pattern($e, $kind) {
    $p = $null
    if ($e.TryGetCurrentPattern($kind::Pattern, [ref]$p)) { $p }
}

# State returns nothing for things that cannot be used.
function State($e) {
    if ($p = Pattern $e ([System.Windows.Automation.TogglePattern])) { return "$($p.Current.ToggleState)" }
    if ($p = Pattern $e ([System.Windows.Automation.SelectionItemPattern])) { if ($p.Current.IsSelected) { return 'Selected' } else { return 'Unselected' } }
    if ($p = Pattern $e ([System.Windows.Automation.RangeValuePattern])) { return $p.Current.Value.ToString([cultureinfo]::InvariantCulture) }
    if (Pattern $e ([System.Windows.Automation.InvokePattern])) { return 'Button' }
}

function Find($hwnd, $name) {
    $is = New-Object System.Windows.Automation.PropertyCondition $Element::NameProperty, $name
    $found = @($Element::FromHandle([IntPtr][int64]$hwnd).FindAll('Descendants', $is))
    if (!$found) { return 'none' }
    # A control often has the same name as the text next to it. In a dialog, the
    # last one is on top.
    $usable = @($found | Where-Object { State $_ })
    $e = if ($usable) { $usable[-1] } else { $found[0] }
    $window = $Element::FromHandle([IntPtr][int64]$hwnd).Current.BoundingRectangle
    $r = $e.Current.BoundingRectangle
    if (!$window.Contains($r) -and ($p = Pattern $e ([System.Windows.Automation.ScrollItemPattern]))) {
        $p.ScrollIntoView()
        do { # until it has got there
            $before = $r
            Start-Sleep -Milliseconds 150
            $r = $e.Current.BoundingRectangle
        } while ($r -ne $before -or !$window.Contains($r) -and ++$tries -lt 20)
    }
    ConvertTo-Json -Compress @{
        X = [int]$r.X; Y = [int]$r.Y; W = [int]$r.Width; H = [int]$r.Height
        Type = $e.Current.ControlType.ProgrammaticName; State = "$(State $e)"; Enabled = $e.Current.IsEnabled
    }
}

function Tree($hwnd) {
    $all = $Element::FromHandle([IntPtr][int64]$hwnd).FindAll('Descendants', [System.Windows.Automation.Condition]::TrueCondition)
    ($all | ForEach-Object { "$($_.Current.ControlType.ProgrammaticName -replace '.*\.') '$($_.Current.Name)' $(State $_)" }) -join '; '
}

function Shot($path) {
    $s = [System.Windows.Forms.SystemInformation]::VirtualScreen
    $b = New-Object System.Drawing.Bitmap $s.Width, $s.Height
    [System.Drawing.Graphics]::FromImage($b).CopyFromScreen($s.Location, [System.Drawing.Point]::Empty, $s.Size)
    $b.Save($path)
    'ok'
}

function Theme($name) {
    Set-ItemProperty 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Themes\Personalize' AppsUseLightTheme ([int]($name -eq 'light'))
    $everyone, $settingChange, $result = [IntPtr]0xFFFF, 0x1A, [IntPtr]::Zero
    [void][Seam.Native]::SendMessageTimeoutW($everyone, $settingChange, [IntPtr]::Zero, 'ImmersiveColorSet', 2, 1000, [ref]$result)
    'ok'
}

while ($null -ne ($line = $commands.ReadLine())) {
    try {
        $command, $rest = $line -split ' ', 2
        $answer = switch ($command) {
            'find' { $hwnd, $name = $rest -split ' ', 2; Find $hwnd $name }
            'tree' { Tree $rest }
            'shot' { Shot $rest }
            'theme' { Theme $rest }
            'processes' { @(Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" | Where-Object { $_.CommandLine -like "*$rest*" }).Count }
        }
    } catch {
        $answer = "error: $_" -replace '\s+', ' '
    }
    $answers.WriteLine($answer)
    $answers.Flush()
}
