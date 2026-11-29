; Alexandria installer for Windows (NSIS 3). Built by scripts/package.sh:
;
;   makensis -DVERSION=1.2.3 -DARCH=amd64 -DSTAGE=<folder> \
;            -DWEBVIEW2=<MicrosoftEdgeWebview2Setup.exe> -DOUTFILE=<setup.exe> alexandria.nsi
;
; STAGE holds alexandria.exe, onnxruntime.dll and licenses/ (Alexandria's
; MIT license and the third-party notices). The installer is
; per user (no administrator rights), installs WebView2 only when it is
; missing, and its uninstaller removes only what it installed: settings
; (%APPDATA%\alexandria), the downloaded model (%LOCALAPPDATA%\alexandria)
; and every Library with its .alexandria\ folder are left alone.
;
; Adapted from Wails v3.1.0's project.nsi and wails_tools.nsh templates.

Unicode true
ManifestDPIAware true
SetCompressor /SOLID lzma

!ifndef VERSION
  !error "pass -DVERSION=x.y.z"
!endif
!ifndef ARCH
  !error "pass -DARCH=amd64 or -DARCH=arm64"
!endif
!ifndef STAGE
  !error "pass -DSTAGE=<folder with alexandria.exe>"
!endif
!ifndef WEBVIEW2
  !error "pass -DWEBVIEW2=<path of MicrosoftEdgeWebview2Setup.exe>"
!endif
!ifndef OUTFILE
  !define OUTFILE "alexandria-windows-${ARCH}-setup.exe"
!endif

!define PRODUCT "Alexandria"
!define EXE "alexandria.exe"
!define REGKEY "Software\Alexandria"
!define UNINST_KEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\Alexandria"
; WebView2 Runtime client id, from Microsoft's distribution guide.
!define WEBVIEW2_KEY "Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!include "MUI2.nsh"
!include "x64.nsh"
!include "WinVer.nsh"
!include "FileFunc.nsh"
!include "LogicLib.nsh"

Name "${PRODUCT}"
OutFile "${OUTFILE}"
RequestExecutionLevel user
InstallDir "$LOCALAPPDATA\Programs\${PRODUCT}"
InstallDirRegKey HKCU "${REGKEY}" "InstallDir"
ShowInstDetails show
ShowUninstDetails show
BrandingText "${PRODUCT} ${VERSION}"

VIProductVersion "${VERSION}.0"
VIFileVersion "${VERSION}.0"
VIAddVersionKey "ProductName" "${PRODUCT}"
VIAddVersionKey "FileDescription" "${PRODUCT} installer"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "FileVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "${PRODUCT}"
VIAddVersionKey "LegalCopyright" "Copyright (c) 2026 Luan Lopes. MIT License."

; Optional code signing: scripts/package.sh defines SIGN_CMD (a command
; taking the file path as %1) when signing secrets are configured.
!ifdef SIGN_CMD
  !finalize '${SIGN_CMD}'
  !uninstfinalize '${SIGN_CMD}'
!endif

!define MUI_ICON "..\icons\alexandria.ico"
!define MUI_UNICON "..\icons\alexandria.ico"
!define MUI_ABORTWARNING
!define MUI_COMPONENTSPAGE_NODESC
!define MUI_FINISHPAGE_RUN "$INSTDIR\${EXE}"
!define MUI_FINISHPAGE_RUN_TEXT "Open ${PRODUCT}"

!insertmacro MUI_PAGE_WELCOME
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  SetShellVarContext current
  ${IfNot} ${AtLeastWin10}
    MessageBox MB_OK|MB_ICONSTOP "${PRODUCT} needs Windows 10 or newer."
    Abort
  ${EndIf}
  !if "${ARCH}" == "arm64"
    ${IfNot} ${IsNativeARM64}
      MessageBox MB_OK|MB_ICONSTOP "This installer is for Windows ARM64. Download the x64 installer (alexandria-windows-amd64-setup.exe)."
      Abort
    ${EndIf}
  !else
    ${IfNot} ${IsNativeAMD64}
      MessageBox MB_OK|MB_ICONSTOP "This installer is for Windows x64. Download the ARM64 installer (alexandria-windows-arm64-setup.exe)."
      Abort
    ${EndIf}
  !endif
FunctionEnd

; WebView2 shows the app's window. Windows 11 ships it; the bootstrapper
; installs it only when neither the machine nor this user has it.
Function InstallWebView2
  SetRegView 64
  ReadRegStr $0 HKLM "SOFTWARE\WOW6432Node\${WEBVIEW2_KEY}" "pv"
  ${If} $0 != ""
  ${AndIf} $0 != "0.0.0.0"
    DetailPrint "WebView2 already installed ($0)."
    Return
  ${EndIf}
  ReadRegStr $0 HKCU "Software\${WEBVIEW2_KEY}" "pv"
  ${If} $0 != ""
  ${AndIf} $0 != "0.0.0.0"
    DetailPrint "WebView2 already installed for this user ($0)."
    Return
  ${EndIf}
  DetailPrint "Installing the WebView2 Runtime…"
  InitPluginsDir
  SetOutPath "$PLUGINSDIR\webview2"
  File "/oname=MicrosoftEdgeWebview2Setup.exe" "${WEBVIEW2}"
  ExecWait '"$PLUGINSDIR\webview2\MicrosoftEdgeWebview2Setup.exe" /silent /install' $1
  ${If} $1 != 0
    MessageBox MB_OK|MB_ICONEXCLAMATION "Could not install WebView2 (code $1). ${PRODUCT} needs it to open its window; install it from https://go.microsoft.com/fwlink/p/?LinkId=2124703"
  ${EndIf}
FunctionEnd

Section "${PRODUCT}" SecApp
  SectionIn RO
  SetShellVarContext current
  Call InstallWebView2

  SetOutPath "$INSTDIR"
  File "${STAGE}\${EXE}"
  File "${STAGE}\onnxruntime.dll"
  SetOutPath "$INSTDIR\licenses"
  File /r "${STAGE}\licenses\*.*"
  SetOutPath "$INSTDIR"

  CreateShortcut "$SMPROGRAMS\${PRODUCT}.lnk" "$INSTDIR\${EXE}"

  WriteUninstaller "$INSTDIR\uninstall.exe"
  WriteRegStr HKCU "${REGKEY}" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayName" "${PRODUCT}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINST_KEY}" "Publisher" "${PRODUCT}"
  WriteRegStr HKCU "${UNINST_KEY}" "DisplayIcon" "$INSTDIR\${EXE}"
  WriteRegStr HKCU "${UNINST_KEY}" "InstallLocation" "$INSTDIR"
  WriteRegStr HKCU "${UNINST_KEY}" "UninstallString" '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINST_KEY}" "QuietUninstallString" '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoModify" 1
  WriteRegDWORD HKCU "${UNINST_KEY}" "NoRepair" 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  IntFmt $0 "0x%08X" $0
  WriteRegDWORD HKCU "${UNINST_KEY}" "EstimatedSize" "$0"
SectionEnd

Section /o "Desktop shortcut" SecDesktop
  SetShellVarContext current
  CreateShortcut "$DESKTOP\${PRODUCT}.lnk" "$INSTDIR\${EXE}"
SectionEnd

Section "Uninstall"
  SetShellVarContext current
  ; Only the files the installer put here; RMDir without /r keeps anything
  ; else the user saved in the folder.
  Delete "$INSTDIR\${EXE}"
  Delete "$INSTDIR\onnxruntime.dll"
  RMDir /r "$INSTDIR\licenses"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"

  Delete "$SMPROGRAMS\${PRODUCT}.lnk"
  Delete "$DESKTOP\${PRODUCT}.lnk"
  ; WebView2's browser cache for this executable, not user data.
  RMDir /r "$APPDATA\${EXE}"

  DeleteRegKey HKCU "${UNINST_KEY}"
  DeleteRegKey HKCU "${REGKEY}"
  DetailPrint "Your notes, the .alexandria folders, your settings and the downloaded model were kept."
SectionEnd
