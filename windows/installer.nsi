; Built by scripts/build.sh. Installs per user, because the app updates its
; own folder without administrator rights.
Unicode true
!include MUI2.nsh
!include LogicLib.nsh
!include FileFunc.nsh

!define EXE remote-screen-windows-x64.exe
!define RUNKEY "Software\Microsoft\Windows\CurrentVersion\Run"
!define UNINSTALL "Software\Microsoft\Windows\CurrentVersion\Uninstall\Remote Screen"
!define SERVICE "SYSTEM\CurrentControlSet\Services\RemoteScreenUnlock"

Name "Remote Screen"
OutFile "${OUT}"
InstallDir "$LOCALAPPDATA\Programs\Remote Screen"
RequestExecutionLevel user
ManifestDPIAware true
SetCompressor /SOLID lzma

!define MUI_ICON app.ico
!define MUI_UNICON app.ico
!define MUI_COMPONENTSPAGE_SMALLDESC
!define MUI_FINISHPAGE_RUN "$INSTDIR\${EXE}"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH
!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES
!insertmacro MUI_LANGUAGE English

!macro CloseApp
  nsExec::Exec 'taskkill /IM ${EXE}'
  Pop $0
  ${If} $0 == 0
    Sleep 2000
  ${EndIf}
  nsExec::Exec 'taskkill /F /IM ${EXE}'
  Pop $0
  ${If} $0 == 0
    Sleep 1000
  ${EndIf}
!macroend

Section "Remote Screen" App
  SectionIn RO
  !insertmacro CloseApp
  SetOutPath "$INSTDIR"
  File /r "${STAGE}/*"
  WriteUninstaller "$INSTDIR\uninstall.exe"
  CreateShortcut "$SMPROGRAMS\Remote Screen.lnk" "$INSTDIR\${EXE}"
  WriteRegStr HKCU "${UNINSTALL}" DisplayName "Remote Screen"
  WriteRegStr HKCU "${UNINSTALL}" DisplayVersion "${VERSION}"
  WriteRegStr HKCU "${UNINSTALL}" DisplayIcon "$INSTDIR\${EXE}"
  WriteRegStr HKCU "${UNINSTALL}" InstallLocation "$INSTDIR"
  WriteRegStr HKCU "${UNINSTALL}" UninstallString '"$INSTDIR\uninstall.exe"'
  WriteRegStr HKCU "${UNINSTALL}" QuietUninstallString '"$INSTDIR\uninstall.exe" /S'
  WriteRegDWORD HKCU "${UNINSTALL}" NoModify 1
  WriteRegDWORD HKCU "${UNINSTALL}" NoRepair 1
  ${GetSize} "$INSTDIR" "/S=0K" $0 $1 $2
  WriteRegDWORD HKCU "${UNINSTALL}" EstimatedSize $0
SectionEnd

Section /o "Unlock this PC from a Mac" Unlock
  ; The service needs administrator approval, which a silent install can't ask for.
  ${IfNot} ${Silent}
    ExecShellWait runas "$INSTDIR\${EXE}" "unlock install" SW_HIDE
    ReadRegStr $0 HKLM "${SERVICE}" ImagePath
    ${If} $0 == ""
      MessageBox MB_ICONEXCLAMATION "Remote Screen is installed, but the unlock service is not. Run this installer again to retry."
    ${EndIf}
  ${EndIf}
SectionEnd

!insertmacro MUI_FUNCTION_DESCRIPTION_BEGIN
  !insertmacro MUI_DESCRIPTION_TEXT ${App} "The Remote Screen app and a Start menu shortcut."
  !insertmacro MUI_DESCRIPTION_TEXT ${Unlock} "Adds a system service so a paired Mac can type on the lock screen. Needs administrator approval."
!insertmacro MUI_FUNCTION_DESCRIPTION_END

Function .onInit
  ReadRegStr $0 HKLM "${SERVICE}" ImagePath
  ${If} $0 != ""
    !insertmacro SelectSection ${Unlock}
  ${EndIf}
FunctionEnd

Section Uninstall
  !insertmacro CloseApp
  ReadRegStr $0 HKLM "${SERVICE}" ImagePath
  ${If} $0 != ""
  ${AndIfNot} ${Silent}
    ExecShellWait runas "$INSTDIR\${EXE}" "unlock uninstall" SW_HIDE
  ${EndIf}
  ; Keep a start at login entry that belongs to another copy.
  ReadRegStr $0 HKCU "${RUNKEY}" "Remote Screen"
  ${If} $0 == '"$INSTDIR\${EXE}"'
  ${OrIf} $0 == '"$INSTDIR\${EXE}" -start-minimized'
    DeleteRegValue HKCU "${RUNKEY}" "Remote Screen"
  ${EndIf}
  Delete "$SMPROGRAMS\Remote Screen.lnk"
  Delete "$INSTDIR\${EXE}"
  Delete "$INSTDIR\SDL2.dll"
  Delete "$INSTDIR\README-SDL.txt"
  Delete "$INSTDIR\README.md"
  Delete "$INSTDIR\VIEWER.md"
  Delete "$INSTDIR\THIRD_PARTY_NOTICES.txt"
  Delete "$INSTDIR\Downloads\*.pack"
  RMDir "$INSTDIR\Downloads"
  Delete "$INSTDIR\uninstall.exe"
  RMDir "$INSTDIR"
  DeleteRegKey HKCU "${UNINSTALL}"
SectionEnd
