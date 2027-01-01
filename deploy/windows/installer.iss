; The per-user installer for the Windows app, compiled by build_installer.ps1
; (Inno Setup 7's ISCC.exe). The build passes the payload folder, the
; installer's output folder, the app's version, its architecture and, when a
; build ships them, the Visual C++ runtime DLLs. A person building by hand
; runs the script, which passes the same values; the defaults below let ISCC
; read this file on its own.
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
; x64 for the x64 app, arm64 for the ARM64 one: an installer for one does not
; run on the other (Windows 11 on ARM runs x64 programs, but an x64 app
; installed there would run emulated, so each build keeps to its own).
#ifndef Architectures
  #define Architectures "x64"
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
ArchitecturesAllowed={#Architectures}
ArchitecturesInstallIn64BitMode={#Architectures}

[Tasks]
Name: "desktopicon"; Description: "Create a desktop shortcut"; GroupDescription: "Additional icons:"

[Files]
Source: "{#PayloadDir}\ACTIVATE Studio\*"; DestDir: "{app}"; Flags: recursesubdirs createallsubdirs ignoreversion
; This version's program, only to stop the background server before the files
; are replaced (PrepareToInstall): an earlier version's would take --stop for
; a launch.
Source: "{#PayloadDir}\ACTIVATE Studio\ACTIVATE Studio.exe"; DestName: "studio-stop.exe"; Flags: dontcopy
; The Visual C++ runtime the build ships, beside the programs that load it
; (the window in the app's folder, the server in app\bin): Windows looks in
; the program's folder first, so the app does not depend on the
; redistributable being installed. Nothing to do for a build without it.
Source: "{#VcDllsDir}\*.dll"; DestDir: "{app}"; Flags: skipifsourcedoesntexist
Source: "{#VcDllsDir}\*.dll"; DestDir: "{app}\app\bin"; Flags: skipifsourcedoesntexist

[Icons]
; In Start Menu\Programs itself, where the zip's install.ps1 puts it, so the
; two ways of installing leave one shortcut rather than a folder beside it.
Name: "{userprograms}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"; WorkingDir: "{app}"
Name: "{userdesktop}\ACTIVATE Studio"; Filename: "{app}\ACTIVATE Studio.exe"; WorkingDir: "{app}"; Tasks: desktopicon

[Registry]
; The background server at login, with no window, as the Mac app's LaunchAgent
; starts its server (desktop/wails/bghost.go); listed in Task Manager's
; Startup apps, where it can be turned off. Uninstalling removes it.
Root: HKCU; Subkey: "Software\Microsoft\Windows\CurrentVersion\Run"; ValueType: string; ValueName: "ACTIVATE Studio"; ValueData: """{app}\ACTIVATE Studio.exe"" --background"; Flags: uninsdeletevalue

[Run]
Filename: "{app}\ACTIVATE Studio.exe"; Description: "Launch ACTIVATE Studio"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; The folder whole: the app updates itself by replacing it, so files the
; installer never wrote (the updated version's) are there by uninstall time.
Type: filesandordirs; Name: "{app}"

[Code]
// The background server runs from the app's folder and holds its files, and
// keeps running when the window closes: it is stopped (--stop, which waits
// for it and its server to end) before the files are replaced, and before
// they are removed. Why ("install" or "uninstall") closes an open window
// first, as an update does, saying which, rather than leave it saying the
// server was stopped. --app names the installed program, by which the stop
// knows the window and the background server: Setup runs studio-stop.exe
// from its own temporary folder.
procedure StopBackgroundServer(Exe, Why: String);
var
  Code: Integer;
begin
  if not Exec(Exe, '--stop ' + Why + ' --app "' + ExpandConstant('{app}\ACTIVATE Studio.exe') + '"', '', SW_HIDE, ewWaitUntilTerminated, Code) then
    Log('Could not stop the background server: ' + SysErrorMessage(Code));
end;

function PrepareToInstall(var NeedsRestart: Boolean): String;
begin
  if FileExists(ExpandConstant('{app}\ACTIVATE Studio.exe')) then
  begin
    ExtractTemporaryFile('studio-stop.exe');
    StopBackgroundServer(ExpandConstant('{tmp}\studio-stop.exe'), 'install');
  end;
  Result := '';
end;

// Once the uninstall is confirmed, before anything is removed.
procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
begin
  if (CurUninstallStep = usUninstall) and FileExists(ExpandConstant('{app}\ACTIVATE Studio.exe')) then
    StopBackgroundServer(ExpandConstant('{app}\ACTIVATE Studio.exe'), 'uninstall');
end;
