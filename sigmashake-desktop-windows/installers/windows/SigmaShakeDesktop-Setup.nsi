!ifndef VERSION
  !define VERSION "0.1.107"
!endif
!ifndef BUILD_DIR
  !error "BUILD_DIR must be defined: /DBUILD_DIR=<abs path to publish\self-contained>"
!endif
!ifndef ASSETS_DIR
  !define ASSETS_DIR "..\..\src\SigmaShake.Desktop\assets"
!endif
!ifndef OUT_FILE
  !define OUT_FILE "SigmaShakeDesktop-Setup-${VERSION}.exe"
!endif
!ifndef PROJECT_ROOT
  !define PROJECT_ROOT "..\.."
!endif

!include "MUI2.nsh"
!include "LogicLib.nsh"
!include "Sections.nsh"
!include "WinMessages.nsh"

Name "SigmaShake Desktop"
OutFile "${OUT_FILE}"
Unicode true

!uninstfinalize 'bun "${PROJECT_ROOT}\build\sign-files.ts" "%1"'

RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\SigmaShakeDesktop"

SetCompressor /SOLID lzma
ShowInstDetails hide
ShowUninstDetails hide

VIProductVersion "${VERSION}.0"
VIAddVersionKey "ProductName"      "SigmaShake Desktop"
VIAddVersionKey "ProductVersion"   "${VERSION}"
VIAddVersionKey "FileVersion"      "${VERSION}"
VIAddVersionKey "FileDescription"  "SigmaShake Desktop Installer"
VIAddVersionKey "CompanyName"      "SigmaShake"
VIAddVersionKey "LegalCopyright"   "Copyright (C) 2026 SigmaShake"
VIAddVersionKey "InternalName"     "SigmaShakeDesktop-Setup"
VIAddVersionKey "OriginalFilename" "${OUT_FILE}"

!define MUI_ICON   "${ASSETS_DIR}\icon.ico"
!define MUI_UNICON "${ASSETS_DIR}\icon.ico"

!define MUI_WELCOMEPAGE_TITLE "Welcome to SigmaShake Desktop"
!define MUI_WELCOMEPAGE_TEXT  "This will install SigmaShake Desktop ${VERSION} (native Windows edition) on your computer.$\r$\n$\r$\nSigmaShake is an AI agent governance tool -- it watches what your local AI coding assistants do and blocks dangerous tool calls in under 2ms.$\r$\n$\r$\nClick Next to continue."

!define MUI_FINISHPAGE_RUN "$INSTDIR\SigmaShakeDesktop.exe"
!define MUI_FINISHPAGE_RUN_TEXT "Launch SigmaShake Desktop"
!define MUI_FINISHPAGE_NOAUTOCLOSE
!define MUI_FINISHPAGE_TITLE "SigmaShake Desktop installed"
!define MUI_FINISHPAGE_TEXT  "SigmaShake Desktop ${VERSION} has been installed."

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "English"

!define ARP_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\SigmaShake.Desktop"

!macro StopRunningInstance
  DetailPrint "Stopping any running SigmaShake Desktop..."
  nsExec::Exec 'taskkill /F /T /IM SigmaShakeDesktop.exe'
  Pop $0
  nsExec::Exec `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$dir = '$INSTDIR'; Get-CimInstance Win32_Process | Where-Object { ($$_.ExecutablePath -like ($$dir + '\*')) -or ($$_.Name -eq 'msedgewebview2.exe' -and $$_.CommandLine -like ('*' + $$dir + '*')) } | ForEach-Object { Stop-Process -Id $$_.ProcessId -Force -ErrorAction SilentlyContinue }"`
  Pop $0
  Sleep 2000
!macroend

Section "SigmaShake Desktop (required)" SecCore
  SectionIn RO
  !insertmacro StopRunningInstance

  SetOutPath "$INSTDIR"
  DetailPrint "Installing SigmaShake Desktop ${VERSION}..."
  File /r "${BUILD_DIR}\*"

  ${IfNot} ${FileExists} "$INSTDIR\SigmaShakeDesktop.exe"
    MessageBox MB_ICONSTOP|MB_OK "Installation failed: SigmaShakeDesktop.exe was not created.$\r$\n$\r$\nIf this persists, please report at https://github.com/sigmashakeinc/sigmashake/issues." /SD IDOK
    Abort "Installation failed"
  ${EndIf}
  ${IfNot} ${FileExists} "$INSTDIR\binaries\ssg-hookw.exe"
    MessageBox MB_ICONSTOP|MB_OK "Installation failed: the private ssg engine was not created.$\r$\n$\r$\nIf this persists, please report at https://github.com/sigmashakeinc/sigmashake/issues." /SD IDOK
    Abort "Installation failed"
  ${EndIf}
  ${IfNot} ${FileExists} "$INSTDIR\binaries\ssg.exe"
    MessageBox MB_ICONSTOP|MB_OK "Installation failed: the ssg command-line executable was not created.$\r$\n$\r$\nIf this persists, please report at https://github.com/sigmashakeinc/sigmashake/issues." /SD IDOK
    Abort "Installation failed"
  ${EndIf}

  DetailPrint "Registering the ssg command on User PATH..."
  System::Call 'Kernel32::SetEnvironmentVariable(t,t)i("SSG_DESKTOP_CLI_PATH", "$INSTDIR\binaries").r0'
  nsExec::ExecToLog `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$cli = $$env:SSG_DESKTOP_CLI_PATH; $$desktopExe = Join-Path $$cli 'ssg.exe'; $$path = [Environment]::GetEnvironmentVariable('Path', 'User'); $$parts = @($$path -split ';' | ForEach-Object { $$_.Trim().Trim('"') } | Where-Object { $$_ -and $$_.TrimEnd('\') -ine $$cli.TrimEnd('\') }); $$existing = Get-Command ssg.exe -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1; if (-not $$existing) { $$existing = Get-Command ssg -ErrorAction SilentlyContinue | Select-Object -First 1 }; $$existingSource = if ($$existing) { $$existing.Source } else { $$null }; $$isDesktop = $$false; if ($$existingSource) { try { $$isDesktop = [IO.Path]::GetFullPath($$existingSource) -ieq [IO.Path]::GetFullPath($$desktopExe) } catch { $$isDesktop = $$false } }; if (-not $$existing -or $$isDesktop) { $$parts += $$cli }; [Environment]::SetEnvironmentVariable('Path', ($$parts -join ';'), 'User')"`
  Pop $0
  System::Call 'Kernel32::SetEnvironmentVariable(t,t)i("SSG_DESKTOP_CLI_PATH", "").r1'
  ${If} $0 != 0
    MessageBox MB_ICONSTOP|MB_OK "Installation failed while adding the ssg command to your User PATH.$\r$\n$\r$\nNo system-wide settings were changed." /SD IDOK
    Abort "Installation failed"
  ${EndIf}
  SendMessage ${HWND_BROADCAST} ${WM_SETTINGCHANGE} 0 "STR:Environment" /TIMEOUT=5000

  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr   HKCU "${ARP_KEY}" "DisplayName"          "SigmaShake Desktop"
  WriteRegStr   HKCU "${ARP_KEY}" "DisplayVersion"       "${VERSION}"
  WriteRegStr   HKCU "${ARP_KEY}" "Publisher"            "SigmaShake"
  WriteRegStr   HKCU "${ARP_KEY}" "UninstallString"      '"$INSTDIR\Uninstall.exe"'
  WriteRegStr   HKCU "${ARP_KEY}" "QuietUninstallString" '"$INSTDIR\Uninstall.exe" /S'
  WriteRegStr   HKCU "${ARP_KEY}" "InstallLocation"      "$INSTDIR"
  WriteRegStr   HKCU "${ARP_KEY}" "DisplayIcon"          "$INSTDIR\SigmaShakeDesktop.exe"
  WriteRegStr   HKCU "${ARP_KEY}" "URLInfoAbout"         "https://sigmashake.com/desktop"
  WriteRegStr   HKCU "${ARP_KEY}" "URLUpdateInfo"        "https://github.com/sigmashakeinc/sigmashake/releases"
  WriteRegStr   HKCU "${ARP_KEY}" "HelpLink"             "https://github.com/sigmashakeinc/sigmashake/issues"
  WriteRegDWORD HKCU "${ARP_KEY}" "NoModify"             1
  WriteRegDWORD HKCU "${ARP_KEY}" "NoRepair"             1
  WriteRegDWORD HKCU "${ARP_KEY}" "EstimatedSize"        230400
SectionEnd

Section "Start Menu shortcut" SecStartMenu
  CreateShortcut "$SMPROGRAMS\SigmaShake Desktop.lnk" "$INSTDIR\SigmaShakeDesktop.exe" "" "$INSTDIR\SigmaShakeDesktop.exe" 0
SectionEnd

Section /o "Desktop shortcut" SecDesktop
  CreateShortcut "$DESKTOP\SigmaShake Desktop.lnk" "$INSTDIR\SigmaShakeDesktop.exe" "" "$INSTDIR\SigmaShakeDesktop.exe" 0
SectionEnd

Section "-WriteShortcutPrefs"
  StrCpy $0 "false"
  StrCpy $1 "false"
  ${If} ${SectionIsSelected} ${SecStartMenu}
    StrCpy $0 "true"
  ${EndIf}
  ${If} ${SectionIsSelected} ${SecDesktop}
    StrCpy $1 "true"
  ${EndIf}
  CreateDirectory "$PROFILE\.sigmashake"
  ClearErrors
  FileOpen $2 "$PROFILE\.sigmashake\desktop-shortcuts.json" w
  ${IfNot} ${Errors}
    FileWrite $2 '{"startMenu":$0,"desktop":$1,"source":"nsis-csharp","version":"${VERSION}"}$\r$\n'
    FileClose $2
  ${EndIf}
SectionEnd

LangString DESC_SecCore       ${LANG_ENGLISH} "The SigmaShake Desktop app and the bundled ssg governance engine. Required."
LangString DESC_SecStartMenu  ${LANG_ENGLISH} "Add a SigmaShake Desktop entry to the Start Menu (recommended)."
LangString DESC_SecDesktop    ${LANG_ENGLISH} "Add a SigmaShake Desktop icon to your Desktop. Off by default."

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${SecCore}      $(DESC_SecCore)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecStartMenu} $(DESC_SecStartMenu)
  !insertmacro MUI_DESCRIPTION_TEXT ${SecDesktop}   $(DESC_SecDesktop)
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Section "Uninstall"
  DetailPrint "Stopping SigmaShake Desktop processes..."
  nsExec::Exec 'taskkill /F /T /IM SigmaShakeDesktop.exe'
  Pop $0
  nsExec::Exec `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$dir = '$INSTDIR'; Get-CimInstance Win32_Process | Where-Object { ($$_.ExecutablePath -like ($$dir + '\*')) -or ($$_.Name -eq 'msedgewebview2.exe' -and $$_.CommandLine -like ('*' + $$dir + '*')) } | ForEach-Object { Stop-Process -Id $$_.ProcessId -Force -ErrorAction SilentlyContinue }"`
  Pop $0
  Sleep 2500

  DetailPrint "Removing the SigmaShake Desktop CLI from User PATH..."
  System::Call 'Kernel32::SetEnvironmentVariable(t,t)i("SSG_DESKTOP_CLI_PATH", "$INSTDIR\binaries").r0'
  nsExec::ExecToLog `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$$cli = $$env:SSG_DESKTOP_CLI_PATH; $$path = [Environment]::GetEnvironmentVariable('Path', 'User'); $$parts = @($$path -split ';' | ForEach-Object { $$_.Trim().Trim('"') } | Where-Object { $$_ -and $$_.TrimEnd('\') -ine $$cli.TrimEnd('\') }); [Environment]::SetEnvironmentVariable('Path', ($$parts -join ';'), 'User')"`
  Pop $0
  System::Call 'Kernel32::SetEnvironmentVariable(t,t)i("SSG_DESKTOP_CLI_PATH", "").r1'
  SendMessage ${HWND_BROADCAST} ${WM_SETTINGCHANGE} 0 "STR:Environment" /TIMEOUT=5000

  DetailPrint "Removing install files..."
  RMDir /r "$INSTDIR\WebView2"
  RMDir /r "$INSTDIR\binaries"
  RMDir /r "$INSTDIR\views"
  RMDir /r "$INSTDIR\assets"
  ${If} ${FileExists} "$INSTDIR\WebView2\*.*"
    Sleep 3000
    RMDir /r "$INSTDIR\WebView2"
  ${EndIf}
  RMDir /r /REBOOTOK "$INSTDIR"
  RMDir "$LOCALAPPDATA\Programs"

  Delete "$DESKTOP\SigmaShake Desktop.lnk"
  Delete "$SMPROGRAMS\SigmaShake Desktop.lnk"

  DeleteRegValue HKCU "Software\Microsoft\Windows\CurrentVersion\Run" "SigmaShakeDesktop"
  DeleteRegKey   HKCU "Software\Classes\sigmashake"

  DeleteRegKey HKCU "${ARP_KEY}"

SectionEnd
