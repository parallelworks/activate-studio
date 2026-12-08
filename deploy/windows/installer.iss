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

[Icons]
Name: "{group}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"
Name: "{userdesktop}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"; Tasks: desktopicon

[Run]
Filename: "{app}\ACTIVATE Studio.exe"; Description: "Launch ACTIVATE Studio"; Flags: nowait postinstall skipifsilent

[Code]
function NeedsVC: Boolean;
begin
  Result := (not FileExists(ExpandConstant('{sys}\msvcp140.dll'))) or (not FileExists(ExpandConstant('{sys}\vcruntime140.dll')));
end;
