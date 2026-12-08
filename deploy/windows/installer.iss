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
Source: "C:\build\payload\ACTIVATE Studio\*"; DestDir: "{app}"; Flags: recursesubdirs createallsubdirs ignoreversion
Source: "C:\build\vcdlls\*.dll"; DestDir: "{app}"; Flags: onlyifdoesntexist; Check: NeedsVC
Source: "C:\build\vcdlls\*.dll"; DestDir: "{app}\app\bin"; Flags: onlyifdoesntexist; Check: NeedsVC
Source: "C:\build\deps\MicrosoftEdgeWebView2Setup.exe"; DestDir: "{tmp}"; Flags: deleteafterinstall; Check: WantWV

[Icons]
Name: "{group}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"
Name: "{userdesktop}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"; Tasks: desktopicon

[Run]
Filename: "{tmp}\MicrosoftEdgeWebView2Setup.exe"; Parameters: "/silent /install"; StatusMsg: "Installing Microsoft Edge WebView2..."; Check: WantWV; Flags: waituntilterminated runhidden
Filename: "{app}\ACTIVATE Studio.exe"; Description: "Launch ACTIVATE Studio"; Flags: nowait postinstall skipifsilent

[Code]
const
  WV2Guid = '{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}';

var
  DepsPage: TWizardPage;
  WVCheck: TNewCheckBox;

function WV2Version: String;
var V: String;
begin
  V := '';
  if not RegQueryStringValue(HKLM, 'SOFTWARE\WOW6432Node\Microsoft\EdgeUpdate\Clients\' + WV2Guid, 'pv', V) then
    RegQueryStringValue(HKCU, 'Software\Microsoft\EdgeUpdate\Clients\' + WV2Guid, 'pv', V);
  Result := V;
end;

function NeedsVC: Boolean;
begin
  Result := (not FileExists(ExpandConstant('{sys}\msvcp140.dll'))) or (not FileExists(ExpandConstant('{sys}\vcruntime140.dll')));
end;

function WantWV: Boolean;
begin
  Result := (WVCheck <> nil) and WVCheck.Checked;
end;

procedure InitializeWizard;
var WvV: String;
begin
  WvV := WV2Version;

  DepsPage := CreateCustomPage(wpWelcome, 'Required components',
    'The Visual C++ runtime is placed inside the app folder only when the system does not already have it.');
  WVCheck := TNewCheckBox.Create(DepsPage);
  WVCheck.Parent := DepsPage.Surface;
  WVCheck.Left := ScaleX(0);
  WVCheck.Top := ScaleY(8);
  WVCheck.Width := DepsPage.SurfaceWidth;
  WVCheck.Caption := 'Microsoft Edge WebView2 runtime (needed for the Studio window)';
  WVCheck.Checked := (WvV = '');
end;
