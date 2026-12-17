#ifndef AppVersion
#error AppVersion required
#endif
[Setup]
AppId={{B04D20A9-AD94-4914-9EDA-F7C4DDA57187}
AppName=CLoudFree
AppVersion={#AppVersion}
AppVerName=CLoudFree v{#AppVersion}
VersionInfoProductTextVersion=v{#AppVersion}
AppPublisher=CLoudFree contributors
DefaultDirName={localappdata}\Programs\CLoudFree
DefaultGroupName=CLoudFree
DisableProgramGroupPage=yes
PrivilegesRequired=lowest
OutputDir=dist\release
OutputBaseFilename=CLoudFree-v{#AppVersion}-Setup
SetupIconFile=app\icon.ico
UninstallDisplayIcon={app}\CLoudFree.exe
WizardStyle=modern
Compression=lzma2/fast
SolidCompression=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
CloseApplications=yes
RestartApplications=no
VersionInfoVersion={#AppVersion}
LicenseFile=LICENSE

[Languages]
Name: "chs"; MessagesFile: "installer\ChineseSimplified.isl"
Name: "english"; MessagesFile: "compiler:Default.isl"

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Files]
Source: "dist\CLoudFree\*"; DestDir: "{app}"; Flags: ignoreversion recursesubdirs createallsubdirs

[Icons]
Name: "{autoprograms}\CLoudFree"; Filename: "{app}\CLoudFree.exe"; AppUserModelID: "CLoudFree.App"
Name: "{autodesktop}\CLoudFree"; Filename: "{app}\CLoudFree.exe"; Tasks: desktopicon; AppUserModelID: "CLoudFree.App"

[Run]
Filename: "{app}\CLoudFree.exe"; Flags: nowait postinstall skipifsilent

[Code]
function NextButtonClick(CurPageID: Integer): Boolean;
begin
  Result := True;
  if (CurPageID = wpSelectDir) and FileExists(AddBackslash(WizardDirValue) + 'LinkDownloader.exe') then
  begin
    MsgBox('Choose a separate folder for CLoudFree.', mbError, MB_OK);
    Result := False;
  end;
end;
