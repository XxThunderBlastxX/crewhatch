; The Windows installer, made with Inno Setup by windows.sh.
; It installs for one person, so it needs no administrator.
#define Name "Crewhatch"
#define Program "Crewhatch.exe"

[Setup]
; Never change this, or updates install next to the old version.
AppId={{6F0B6C52-0C0B-4B7E-9B0E-3C1D5B9A7E41}
AppName={#Name}
AppVersion={#Version}
AppVerName={#Name} {#Version}
AppPublisher={#Name}
VersionInfoVersion={#Version}
DefaultDirName={autopf}\{#Name}
DisableProgramGroupPage=yes
DisableDirPage=yes
PrivilegesRequired=lowest
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0.17763
SetupIconFile=..\assets\icon\icon.ico
UninstallDisplayIcon={app}\{#Program}
UninstallDisplayName={#Name}
WizardStyle=modern
SolidCompression=yes
CloseApplications=yes
OutputDir=..\target\installers
OutputBaseFilename=Crewhatch-{#Version}-windows-setup
#ifdef Sign
SignTool=crewhatch
SignedUninstaller=yes
#endif

[Tasks]
Name: desktop; Description: "{cm:CreateDesktopIcon}"; Flags: unchecked

[Files]
Source: "..\target\windows\{#Program}"; DestDir: "{app}"; Flags: ignoreversion
Source: "..\target\windows\licences.txt"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
; Windows shows the app's notifications under this name. It is in main.rs too.
Name: "{autoprograms}\{#Name}"; Filename: "{app}\{#Program}"; AppUserModelID: "Crewhatch.Desktop"
Name: "{autodesktop}\{#Name}"; Filename: "{app}\{#Program}"; AppUserModelID: "Crewhatch.Desktop"; Tasks: desktop

[Run]
Filename: "{app}\{#Program}"; Description: "{cm:LaunchProgram,{#Name}}"; Flags: nowait postinstall skipifsilent
