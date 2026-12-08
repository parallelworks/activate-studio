; The per-user installer for the Windows app, compiled by build_installer.ps1
; (Inno Setup 7's ISCC.exe). The build passes the payload folder, the
; installer's output folder, the app's version and, when a build ships them,
; the Visual C++ runtime DLLs. A person building by hand runs the script,
; which passes the same values; the defaults below let ISCC read this file on
; its own.
#ifndef AppVersion
  #define AppVersion "dev"
#endif
#ifndef PayloadDir
  #define PayloadDir "C:\build\payload"
#endif
#ifndef VcDllsDir
  #define VcDllsDir "C:\build\vcdlls"
#endif
#ifndef OutDir
  #define OutDir "C:\build\out"
#endif

[Setup]
AppId={{A7C4E2B1-3F5D-4B8E-9C2A-6D1F0E9B4A77}
AppName=ACTIVATE Studio
AppVersion={#AppVersion}
AppVerName=ACTIVATE Studio ({#AppVersion})
AppPublisher=Parallel Works
DefaultDirName={localappdata}\Programs\ACTIVATE Studio
DefaultGroupName=ACTIVATE Studio
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir={#OutDir}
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
Source: "{#PayloadDir}\ACTIVATE Studio\*"; DestDir: "{app}"; Flags: recursesubdirs createallsubdirs ignoreversion
; Only when the build put the runtime DLLs beside the payload: a computer
; without them gets a copy with the app, which the ONNX embedder loads.
Source: "{#VcDllsDir}\*.dll"; DestDir: "{app}"; Flags: onlyifdoesntexist skipifsourcedoesntexist; Check: NeedsVC
Source: "{#VcDllsDir}\*.dll"; DestDir: "{app}\app\bin"; Flags: onlyifdoesntexist skipifsourcedoesntexist; Check: NeedsVC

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
