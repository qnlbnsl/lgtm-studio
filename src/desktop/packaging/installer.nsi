Unicode true
RequestExecutionLevel user
!include "FileFunc.nsh"
Name "LGTM Studio"
OutFile "${OUTPUT}"
InstallDir "$LOCALAPPDATA\Programs\LGTM Studio"
SetCompressor /SOLID lzma
!define REGKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\LGTM Studio"
!ifdef SIGN
  !uninstfinalize 'pwsh -NoProfile -NonInteractive -File "${__FILEDIR__}\sign.ps1" "%1"' = 0
!endif

Page instfiles
UninstPage uninstConfirm
UninstPage instfiles

Section
  ; The package check uses its own directory and leaves the runner's profile untouched.
  ${GetParameters} $0
  ${GetOptions} $0 "/PROBE" $1
  IfErrors normal
    StrCpy $INSTDIR "$EXEDIR\installation"
    StrCpy $2 "probe"
  normal:
  SetOutPath "$INSTDIR"
  IfFileExists "$INSTDIR\lgtm-studio-app\LGTM Studio.exe" 0 extract
    ClearErrors
    Rename "$INSTDIR\lgtm-studio-app" "$INSTDIR\lgtm-studio-old"
    IfErrors busy
  extract:
  ClearErrors
  SetOutPath "$INSTDIR\lgtm-studio-app"
  File /r "${APP}\*"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  IfErrors failed
  StrCmp $2 "probe" done
  CreateShortCut "$SMPROGRAMS\LGTM Studio.lnk" "$INSTDIR\lgtm-studio-app\LGTM Studio.exe"
  WriteRegStr HKCU "${REGKEY}" "DisplayName" "LGTM Studio"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  IfErrors failed
  IfFileExists "$INSTDIR\lgtm-studio-old\LGTM Studio.exe" 0 done
    RMDir /r "$INSTDIR\lgtm-studio-old"
  Goto done
  busy:
    MessageBox MB_ICONSTOP "Quit LGTM Studio before updating it." /SD IDOK
    Abort
  failed:
    SetOutPath "$INSTDIR"
    IfFileExists "$INSTDIR\lgtm-studio-old\LGTM Studio.exe" 0 abortInstall
      RMDir /r "$INSTDIR\lgtm-studio-app"
      Rename "$INSTDIR\lgtm-studio-old" "$INSTDIR\lgtm-studio-app"
    abortInstall:
    Abort
  done:
SectionEnd

Section "Uninstall"
  IfFileExists "$INSTDIR\lgtm-studio-app\LGTM Studio.exe" 0 done
    Delete "$INSTDIR\lgtm-studio-app\LGTM Studio.exe"
    IfErrors busy
    RMDir /r "$INSTDIR\lgtm-studio-app"
    Delete "$SMPROGRAMS\LGTM Studio.lnk"
    DeleteRegKey HKCU "${REGKEY}"
    Delete "$INSTDIR\Uninstall.exe"
    RMDir "$INSTDIR"
    Goto done
  busy:
    MessageBox MB_ICONSTOP "Quit LGTM Studio before uninstalling it." /SD IDOK
    Abort
  done:
SectionEnd
