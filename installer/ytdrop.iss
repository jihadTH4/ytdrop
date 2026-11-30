; YTDrop installer (Inno Setup 6). Built by .github/workflows/release.yml:
;   ISCC /DAppVersion=1.2.3 installer\ytdrop.iss   ->  dist\YTDrop-Setup.exe
; Expects dist\YTDrop.exe and assets\icon.ico.

#ifndef AppVersion
  #define AppVersion "0.0.0"
#endif
#define AppTitle "YTDrop - منزّل يوتيوب"
#define HasArabic FileExists(CompilerPath + "Languages\Arabic.isl")

[Setup]
AppId={{5E2B7C1A-9F43-4D2E-8B6A-3C1F0D9E7A42}
AppName=YTDrop
AppVersion={#AppVersion}
AppVerName=YTDrop {#AppVersion}
AppPublisher=YTDrop
AppPublisherURL=https://jihadth4.github.io/ytdrop/
AppSupportURL=https://github.com/jihadTH4/ytdrop/issues
AppUpdatesURL=https://github.com/jihadTH4/ytdrop/releases
VersionInfoVersion={#AppVersion}
; "Only for me" (default, no admin, updates silently) or "All users" (Program Files, Windows asks permission)
PrivilegesRequired=lowest
PrivilegesRequiredOverridesAllowed=dialog
DefaultDirName={autopf}\YTDrop
DisableProgramGroupPage=yes
DisableReadyPage=yes
UninstallDisplayName=YTDrop
UninstallDisplayIcon={app}\YTDrop.exe
SetupIconFile=..\assets\icon.ico
OutputDir=..\dist
OutputBaseFilename=YTDrop-Setup
WizardStyle=modern
Compression=lzma2/max
SolidCompression=yes
ArchitecturesAllowed=x64compatible
ArchitecturesInstallIn64BitMode=x64compatible
MinVersion=10.0
CloseApplications=force
RestartApplications=no
ShowLanguageDialog=no
LanguageDetectionMethod=none

[Languages]
#if HasArabic
Name: "ar"; MessagesFile: "compiler:Languages\Arabic.isl"
#endif
Name: "en"; MessagesFile: "compiler:Default.isl"

[CustomMessages]
en.LaunchApp=Open YTDrop
en.DelData=Also delete YTDrop settings, download list and helper tools?%n%nYour downloaded videos will NOT be deleted.
#if HasArabic
ar.LaunchApp=افتح YTDrop
ar.DelData=هل تريد حذف إعدادات YTDrop وقائمة التنزيلات وأدوات التنزيل أيضاً؟%n%nالفيديوهات التي نزّلتها لن تُحذف.
#endif

[Tasks]
Name: "desktopicon"; Description: "{cm:CreateDesktopIcon}"; GroupDescription: "{cm:AdditionalIcons}"

[Files]
Source: "..\dist\YTDrop.exe"; DestDir: "{app}"; Flags: ignoreversion

[Icons]
Name: "{autoprograms}\{#AppTitle}"; Filename: "{app}\YTDrop.exe"; Comment: "{#AppTitle}"
Name: "{autodesktop}\{#AppTitle}"; Filename: "{app}\YTDrop.exe"; Comment: "{#AppTitle}"; Tasks: desktopicon

[Run]
; normal install: a checkbox on the last page
Filename: "{app}\YTDrop.exe"; Description: "{cm:LaunchApp}"; Flags: nowait postinstall skipifsilent
; silent install (an update started by YTDrop itself): reopen the window and show what's new
Filename: "{app}\YTDrop.exe"; Parameters: "--wait-port --reopen --updated-from={param:from|}"; Flags: nowait; Check: WizardSilent

[UninstallRun]
Filename: "{app}\YTDrop.exe"; Parameters: "--quit"; Flags: runhidden waituntilterminated; RunOnceId: "QuitApp"
Filename: "{sys}\reg.exe"; Parameters: "delete HKCU\Software\Microsoft\Windows\CurrentVersion\Run /v YTDrop /f"; Flags: runhidden; RunOnceId: "DelAutostart"

[UninstallDelete]
Type: files; Name: "{app}\YTDrop.exe.old"

[Code]
// close a running copy politely first: it pauses downloads so they continue after the update
function PrepareToInstall(var NeedsRestart: Boolean): String;
var
  Code: Integer;
begin
  Result := '';
  if FileExists(ExpandConstant('{app}\YTDrop.exe')) then
    Exec(ExpandConstant('{app}\YTDrop.exe'), '--quit', '', SW_HIDE, ewWaitUntilTerminated, Code);
end;

procedure CurUninstallStepChanged(CurUninstallStep: TUninstallStep);
var
  Data: String;
begin
  if CurUninstallStep = usPostUninstall then
  begin
    Data := ExpandConstant('{userappdata}\YTDrop');
    if DirExists(Data) and (not UninstallSilent) then
      if MsgBox(CustomMessage('DelData'), mbConfirmation, MB_YESNO or MB_DEFBUTTON2) = IDYES then
        DelTree(Data, True, True, True);
  end;
end;
