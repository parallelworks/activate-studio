[Setup]
AppId={{A7C4E2B1-3F5D-4B8E-9C2A-6D1F0E9B4A77}
AppName=ACTIVATE Studio
AppVersion=dev
AppVerName=ACTIVATE Studio (dev)
AppPublisher=Parallel Works
DefaultDirName={localappdata}\Programs\ACTIVATE Studio
DefaultGroupName=ACTIVATE Studio
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=C:\build\out
OutputBaseFilename=ACTIVATE-Studio-Setup
Compression=lzma2/max
SolidCompression=yes
WizardStyle=modern
SetupLogging=yes
UninstallDisplayName=ACTIVATE Studio
UninstallDisplayIcon={app}\ACTIVATE Studio.exe
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional icons:"

[Files]
Source: "C:\build\payload\ACTIVATE Studio\*"; DestDir: "{app}"; Excludes: "webview2.cab"; Flags: recursesubdirs createallsubdirs ignoreversion
; The WebView2 runtime, fixed version: already compressed, so no second pass.
Source: "C:\build\payload\ACTIVATE Studio\webview2.cab"; DestDir: "{app}"; Flags: nocompression
Source: "C:\build\vcdlls\*.dll"; DestDir: "{app}"; Flags: onlyifdoesntexist; Check: NeedsVC
Source: "C:\build\vcdlls\*.dll"; DestDir: "{app}\app\bin"; Flags: onlyifdoesntexist; Check: NeedsVC

[Dirs]
; expand.exe writes into an existing folder.
Name: "{app}\webview2"

[Icons]
Name: "{group}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"
Name: "{userdesktop}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"; Tasks: desktopicon

[Run]
; The window's whole UI renders in WebView2. Unpacking it here means the app
; needs no system runtime and no network, which a fresh Server image has
; neither of. The shell uses this copy before the system's.
Filename: "{sys}\expand.exe"; Parameters: """{app}\webview2.cab"" -F:* ""{app}\webview2"""; StatusMsg: "Unpacking the Microsoft Edge WebView2 runtime..."; Flags: runhidden waituntilterminated
; Windows 10 with fixed version 120 and later runs the renderer in an app
; container, which needs these two groups to read the runtime folder.
Filename: "{sys}\icacls.exe"; Parameters: """{app}\webview2"" /grant *S-1-15-2-1:(OI)(CI)(RX) /T /Q"; Flags: runhidden waituntilterminated
Filename: "{sys}\icacls.exe"; Parameters: """{app}\webview2"" /grant *S-1-15-2-2:(OI)(CI)(RX) /T /Q"; Flags: runhidden waituntilterminated
Filename: "{sys}\cmd.exe"; Parameters: "/c del ""{app}\webview2.cab"""; Flags: runhidden waituntilterminated
Filename: "{app}\ACTIVATE Studio.exe"; Description: "Launch ACTIVATE Studio"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; The runtime was unpacked here, so the uninstaller does not know its files.
Type: filesandordirs; Name: "{app}\webview2"

[Code]
function NeedsVC: Boolean;
begin
  Result := (not FileExists(ExpandConstant('{sys}\msvcp140.dll'))) or (not FileExists(ExpandConstant('{sys}\vcruntime140.dll')));
end;
