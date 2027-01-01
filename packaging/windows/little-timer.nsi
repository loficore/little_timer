; Little Timer Windows 安装器（按用户安装，免 UAC）
; 构建: cd packaging/windows && makensis -DVERSION=<ver> -XOutFile=LittleTimer-setup.exe little-timer.nsi
; 产物内含: LittleTimer.exe（核心）+ LittleTimerUI.exe（窗口）+ 图标 + WebView2 evergreen bootstrapper（缺失时静默补装运行时）

Unicode true
!include "MUI2.nsh"
!include "LogicLib.nsh"

!define APPNAME "Little Timer"
!define APPEXE "LittleTimer.exe"
; 窗口二进制：核心按需拉起它（核心在同目录按这个文件名找）
!define UIEXE "LittleTimerUI.exe"
!define PUBLISHER "Little Timer Maintainers"
!define UNINSTKEY "Software\Microsoft\Windows\CurrentVersion\Uninstall\LittleTimer"
!define WEBVIEW2_GUID "{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}"

!ifndef VERSION
  !error "VERSION not defined; pass -DVERSION=<ver>"
!endif
; VIProductVersion 要求严格的 X.X.X.X，而版本号可能带非数字后缀
; （例如临时验收 tag v0.0.0ci）。FILEVER 由调用方算出四段数字；
; 没给时退回 "<ver>.0"，纯数字版本仍按原样工作。
!ifndef FILEVER
  !define FILEVER "${VERSION}.0"
!endif

Name "${APPNAME}"
OutFile "LittleTimer-setup.exe"
InstallDir "$LOCALAPPDATA\Programs\LittleTimer"
InstallDirRegKey HKCU "Software\Little Timer" "InstallDir"
RequestExecutionLevel user
SetCompressor /SOLID lzma

VIProductVersion "${FILEVER}"
VIAddVersionKey "ProductName" "${APPNAME}"
VIAddVersionKey "FileDescription" "${APPNAME}"
VIAddVersionKey "FileVersion" "${FILEVER}"
VIAddVersionKey "ProductVersion" "${VERSION}"
VIAddVersionKey "CompanyName" "${PUBLISHER}"
VIAddVersionKey "LegalCopyright" "${PUBLISHER}"

!define MUI_ICON "little-timer.ico"
!define MUI_UNICON "little-timer.ico"
!define MUI_ABORTWARNING
!define MUI_FINISHPAGE_RUN "$INSTDIR\${APPEXE}"
!define MUI_FINISHPAGE_RUN_TEXT "启动 ${APPNAME}"

!insertmacro MUI_PAGE_LICENSE "LICENSE.txt"
!insertmacro MUI_PAGE_COMPONENTS
!insertmacro MUI_PAGE_DIRECTORY
!insertmacro MUI_PAGE_INSTFILES
!insertmacro MUI_PAGE_FINISH

!insertmacro MUI_UNPAGE_CONFIRM
!insertmacro MUI_UNPAGE_INSTFILES

!insertmacro MUI_LANGUAGE "SimpChinese"
!insertmacro MUI_LANGUAGE "English"

Function .onInit
  SetShellVarContext current
FunctionEnd

Function un.onInit
  SetShellVarContext current
FunctionEnd

Section "核心组件" SecCore
  SectionIn RO
  SetOutPath "$INSTDIR"
  File "build\${APPEXE}"
  File "build\${UIEXE}"
  File "build\MicrosoftEdgeWebview2Setup.exe"
  CreateDirectory "$SMPROGRAMS\${APPNAME}"
  CreateShortCut "$SMPROGRAMS\${APPNAME}\${APPNAME}.lnk" "$INSTDIR\${APPEXE}"
  CreateShortCut "$SMPROGRAMS\${APPNAME}\卸载.lnk" "$INSTDIR\Uninstall.exe"
  WriteUninstaller "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "Software\Little Timer" "InstallDir" "$INSTDIR"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayName" "${APPNAME}"
  WriteRegStr HKCU "${UNINSTKEY}" "DisplayVersion" "${VERSION}"
  WriteRegStr HKCU "${UNINSTKEY}" "Publisher" "${PUBLISHER}"
  WriteRegStr HKCU "${UNINSTKEY}" "UninstallString" "$INSTDIR\Uninstall.exe"
  WriteRegStr HKCU "${UNINSTKEY}" "NoModify" "1"
  WriteRegStr HKCU "${UNINSTKEY}" "NoRepair" "1"

  ; WebView2 运行时探测：HKLM / HKCU × 64 位 / 32 位视图共四个位置，
  ; 任意一个有 pv 即视为已安装。
  ; 未提权的 bootstrapper 装的是**每用户**运行时（注册在 HKCU），
  ; 只看 HKLM 会让已装 runtime 的机器每次安装都白跑一次 bootstrapper。
  ; SetRegView 只能写在 Section/Function 里（顶层是编译错误），且只在这一段切换：
  ; 上面那些 HKCU 写入留在默认视图，与 InstallDirRegKey / 卸载器的删除同视图。
  SetRegView 64
  ReadRegStr $0 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ReadRegStr $1 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
  ${If} $0 == ""
    ${If} $1 == ""
      SetRegView 32
      ReadRegStr $0 HKLM "SOFTWARE\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
      ReadRegStr $1 HKCU "Software\Microsoft\EdgeUpdate\Clients\{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}" "pv"
    ${EndIf}
  ${EndIf}
  SetRegView 32
  ; 恢复默认（32 位）视图：上面的 HKCU 写入、InstallDirRegKey 的读、卸载器的
  ; DeleteRegKey 必须落在同一个视图，否则「应用和功能」里的卸载项删不掉。
  ${If} $0 == ""
    ${If} $1 == ""
      DetailPrint "未检测到 WebView2 运行时，正在静默安装..."
      ExecWait '"$INSTDIR\MicrosoftEdgeWebview2Setup.exe" /silent /install' $2
      ${If} $2 != 0
        DetailPrint "WebView2 运行时安装失败（退出码 $2），应用可能无法启动；请手动安装 WebView2 运行时后重试。"
      ${EndIf}
    ${EndIf}
  ${EndIf}
SectionEnd

Section /o "桌面快捷方式" SecDesktop
  CreateShortCut "$DESKTOP\${APPNAME}.lnk" "$INSTDIR\${APPEXE}"
SectionEnd

Section "Uninstall"
  Delete "$INSTDIR\${APPEXE}"
  Delete "$INSTDIR\${UIEXE}"
  Delete "$INSTDIR\Uninstall.exe"
  Delete "$INSTDIR\MicrosoftEdgeWebview2Setup.exe"
  RMDir /r "$INSTDIR"
  RMDir /r "$SMPROGRAMS\${APPNAME}"
  Delete "$DESKTOP\${APPNAME}.lnk"
  DeleteRegKey HKCU "${UNINSTKEY}"
  DeleteRegKey HKCU "Software\Little Timer"
  ; 故意不删 %AppData%\LittleTimer：主库与 secret.db 是用户数据
SectionEnd
