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

[Run]
Filename: "{app}\ACTIVATE Studio.exe"; Description: "Launch ACTIVATE Studio"; Flags: nowait postinstall skipifsilent

[UninstallDelete]
; The folder whole: the app updates itself by replacing it, so files the
; installer never wrote (the updated version's) are there by uninstall time.
Type: filesandordirs; Name: "{app}"
