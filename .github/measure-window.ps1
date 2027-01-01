# Checks that the app's whole window, with its title bar, is on the screen, and
# keeps a picture of the screen: measure-window.ps1 <program's name> <picture>
param([string]$Name, [string]$Picture)
$ErrorActionPreference = "Stop"
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public struct Box { public int Left, Top, Right, Bottom; }
public static class Win {
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr window, out Box box);
}
'@
Start-Sleep 6
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
$screen = [System.Windows.Forms.Screen]::PrimaryScreen
$b = $screen.Bounds
$p = New-Object System.Drawing.Bitmap $b.Width, $b.Height
[System.Drawing.Graphics]::FromImage($p).CopyFromScreen(0, 0, 0, 0, $p.Size)
$p.Save("$PWD\$Picture")

$w = New-Object Box
if (-not [Win]::GetWindowRect((Get-Process $Name).MainWindowHandle, [ref]$w)) { throw "The app has no window." }
$a = $screen.WorkingArea
"The window goes from $($w.Left),$($w.Top) to $($w.Right),$($w.Bottom). The screen has $($a.Left),$($a.Top) to $($a.Right),$($a.Bottom)."
if ($w.Top -lt $a.Top -or $w.Left -lt $a.Left -or $w.Right -gt $a.Right -or $w.Bottom -gt $a.Bottom) {
  throw "Part of the window is off the screen."
}
