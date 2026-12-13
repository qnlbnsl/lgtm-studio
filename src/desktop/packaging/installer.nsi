Unicode true
RequestExecutionLevel user
!include "FileFunc.nsh"
!include "LogicLib.nsh"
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

; Check each removal, including partially removed folders without an executable.
!macro RemoveTree folder failure
  ${If} ${FileExists} "$INSTDIR\${folder}\*.*"
    ClearErrors
    RMDir /r "$INSTDIR\${folder}"
    IfErrors ${failure}
    IfFileExists "$INSTDIR\${folder}\*.*" ${failure}
  ${EndIf}
!macroend

Section
  ; The package check uses its own directory and leaves the runner's profile untouched.
  ${GetParameters} $0
  ${GetOptions} $0 "/PROBE" $1
  IfErrors normal
    StrCpy $INSTDIR "$EXEDIR\installation"
    StrCpy $2 "probe"
  normal:
  ; Finish extraction before touching the current app or its only surviving backup.
  SetOutPath "$INSTDIR"
  !insertmacro RemoveTree "lgtm-studio-new" stagingFailed
  ClearErrors
  SetOutPath "$INSTDIR\lgtm-studio-new"
  IfErrors stagingFailed
  File /r "${APP}\*"
  IfErrors stagingFailed
  SetOutPath "$INSTDIR"
  IfFileExists "$INSTDIR\lgtm-studio-app\LGTM Studio.exe" rotate
    ; A previous install may have stopped after moving the app to the backup.
    !insertmacro RemoveTree "lgtm-studio-app" busy
    Goto activate
  rotate:
    !insertmacro RemoveTree "lgtm-studio-old" stale
    ClearErrors
    Rename "$INSTDIR\lgtm-studio-app" "$INSTDIR\lgtm-studio-old"
    IfErrors busy
  activate:
  ClearErrors
  Rename "$INSTDIR\lgtm-studio-new" "$INSTDIR\lgtm-studio-app"
  IfErrors restore
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  IfErrors failed
  StrCmp $2 "probe" cleanup
  CreateShortCut "$SMPROGRAMS\LGTM Studio.lnk" "$INSTDIR\lgtm-studio-app\LGTM Studio.exe"
  WriteRegStr HKCU "${REGKEY}" "DisplayName" "LGTM Studio"
  WriteRegStr HKCU "${REGKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${REGKEY}" "UninstallString" '"$INSTDIR\Uninstall.exe"'
  IfErrors failed
  cleanup:
    !insertmacro RemoveTree "lgtm-studio-old" stale
    Goto done
  stagingFailed:
    MessageBox MB_ICONSTOP "Could not prepare the new Studio files. Check available space and file access, then retry." /SD IDOK
    Abort
  stale:
    MessageBox MB_ICONSTOP "Could not remove the previous Studio backup in $INSTDIR\lgtm-studio-old. Close programs using that folder and retry." /SD IDOK
    Abort
  busy:
    MessageBox MB_ICONSTOP "Quit LGTM Studio before updating it." /SD IDOK
    Abort
  failed:
    !insertmacro RemoveTree "lgtm-studio-app" rollbackFailed
  restore:
    IfFileExists "$INSTDIR\lgtm-studio-old\LGTM Studio.exe" 0 abortInstall
    ClearErrors
    Rename "$INSTDIR\lgtm-studio-old" "$INSTDIR\lgtm-studio-app"
    IfErrors rollbackFailed
  abortInstall:
    MessageBox MB_ICONSTOP "Studio installation failed. Check file access and retry." /SD IDOK
    Abort
  rollbackFailed:
    MessageBox MB_ICONSTOP "Studio could not restore the previous app. Close programs using the installation folder and retry." /SD IDOK
    Abort
  done:
SectionEnd

Section "Uninstall"
  !insertmacro RemoveTree "lgtm-studio-old" stale
  !insertmacro RemoveTree "lgtm-studio-new" busy
  IfFileExists "$INSTDIR\lgtm-studio-app\LGTM Studio.exe" 0 removeApp
    ClearErrors
    Delete "$INSTDIR\lgtm-studio-app\LGTM Studio.exe"
    IfErrors busy
  removeApp:
    !insertmacro RemoveTree "lgtm-studio-app" busy
    ; A probe or an older installation must not remove another copy's registration.
    ReadRegStr $0 HKCU "${REGKEY}" "UninstallString"
    StrCmp $0 '"$INSTDIR\Uninstall.exe"' 0 removeSelf
    Delete "$SMPROGRAMS\LGTM Studio.lnk"
    DeleteRegKey HKCU "${REGKEY}"
  removeSelf:
    Delete "$INSTDIR\Uninstall.exe"
    RMDir "$INSTDIR"
    Goto done
  stale:
    MessageBox MB_ICONSTOP "Could not remove the previous Studio backup. Close programs using $INSTDIR\lgtm-studio-old and retry." /SD IDOK
    Abort
  busy:
    MessageBox MB_ICONSTOP "Quit LGTM Studio before uninstalling it." /SD IDOK
    Abort
  done:
SectionEnd
