# Installs the app as a person would, opens it, keeps a picture and removes it.
# Only for GitHub's machines: it removes Crewhatch from the computer it runs on.
$ErrorActionPreference = "Stop"
Set-Location "$PSScriptRoot\.."
New-Item -ItemType Directory -Force shots | Out-Null
# Goes on after a failure, so one run shows everything that is wrong.
$script:failed = 0
function Check($ok, $what) { if ($ok) { "ok: $what" } else { "FAILED: $what"; $script:failed++ } }

$setup = (Get-Item target\installers\*-windows-setup.exe).FullName
$p = Start-Process $setup "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART", "/CURRENTUSER", "/LOG=$PWD\shots\install.txt" -PassThru -Wait
Check ($p.ExitCode -eq 0) "it installs"
$folder = "$env:LOCALAPPDATA\Programs\Crewhatch"
$exe = "$folder\Crewhatch.exe"
$link = "$env:APPDATA\Microsoft\Windows\Start Menu\Programs\Crewhatch.lnk"
Check (Test-Path $exe) "the program is there"
Check (Test-Path $link) "it is in the Start menu"
Check ((Get-Item $exe).VersionInfo.ProductName -eq "Crewhatch") "it has its name"
# Read from the shortcut, because Windows lists new apps only some time later.
$item = (New-Object -ComObject Shell.Application).NameSpace((Split-Path $link)).ParseName("Crewhatch.lnk")
$name = $item.ExtendedProperty("System.AppUserModel.ID")
"The shortcut's name for notifications: '$name'"
Check ($name -eq "Crewhatch.Desktop") "the shortcut has the name its notifications use"

$app = Start-Process $exe -PassThru
Start-Sleep 8
Check (-not $app.HasExited) "it opens and keeps running"
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
$b = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$picture = New-Object System.Drawing.Bitmap $b.Width, $b.Height
[System.Drawing.Graphics]::FromImage($picture).CopyFromScreen(0, 0, 0, 0, $picture.Size)
$picture.Save("$PWD\shots\windows.png")
Stop-Process $app
$app.WaitForExit()

$p = Start-Process "$folder\unins000.exe" "/VERYSILENT", "/SUPPRESSMSGBOXES", "/NORESTART" -PassThru -Wait
# The uninstaller goes on in a copy of itself for a moment.
foreach ($i in 1..20) { if (Test-Path $folder) { Start-Sleep 1 } }
Check (-not (Test-Path $folder)) "removing it leaves no program behind"
Check (-not (Test-Path $link)) "and nothing in the Start menu"
if ($script:failed) { exit 1 }
