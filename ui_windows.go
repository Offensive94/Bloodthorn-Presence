//go:build windows

package main

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	winUser32   = windows.NewLazySystemDLL("user32.dll")
	winGdi32    = windows.NewLazySystemDLL("gdi32.dll")
	winShell32  = windows.NewLazySystemDLL("shell32.dll")
	winComdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
	winKernel32 = windows.NewLazySystemDLL("kernel32.dll")
	winDwmapi   = windows.NewLazySystemDLL("dwmapi.dll")

	procRegisterClassExW    = winUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = winUser32.NewProc("CreateWindowExW")
	procDefWindowProcW      = winUser32.NewProc("DefWindowProcW")
	procGetMessageW         = winUser32.NewProc("GetMessageW")
	procTranslateMessage    = winUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = winUser32.NewProc("DispatchMessageW")
	procPostQuitMessage     = winUser32.NewProc("PostQuitMessage")
	procPostMessageW        = winUser32.NewProc("PostMessageW")
	procShowWindow          = winUser32.NewProc("ShowWindow")
	procUpdateWindow        = winUser32.NewProc("UpdateWindow")
	procSetForegroundWindow = winUser32.NewProc("SetForegroundWindow")
	procLoadCursorW         = winUser32.NewProc("LoadCursorW")
	procLoadIconW           = winUser32.NewProc("LoadIconW")
	procSendMessageW        = winUser32.NewProc("SendMessageW")
	procGetWindowTextW      = winUser32.NewProc("GetWindowTextW")
	procIsWindowVisible     = winUser32.NewProc("IsWindowVisible")
	procSetTimer            = winUser32.NewProc("SetTimer")
	procKillTimer           = winUser32.NewProc("KillTimer")
	procCreatePopupMenu     = winUser32.NewProc("CreatePopupMenu")
	procAppendMenuW         = winUser32.NewProc("AppendMenuW")
	procTrackPopupMenu      = winUser32.NewProc("TrackPopupMenu")
	procDestroyMenu         = winUser32.NewProc("DestroyMenu")
	procGetCursorPos        = winUser32.NewProc("GetCursorPos")
	procGetSystemMetrics    = winUser32.NewProc("GetSystemMetrics")
	procDrawTextW           = winUser32.NewProc("DrawTextW")

	procCreateSolidBrush = winGdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = winGdi32.NewProc("DeleteObject")
	procSetBkColor       = winGdi32.NewProc("SetBkColor")
	procSetTextColor     = winGdi32.NewProc("SetTextColor")
	procSetBkMode        = winGdi32.NewProc("SetBkMode")
	procGetStockObject   = winGdi32.NewProc("GetStockObject")
	procFillRect         = winGdi32.NewProc("FillRect")
	procFrameRect        = winGdi32.NewProc("FrameRect")

	procShellNotifyIconW = winShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = winShell32.NewProc("ShellExecuteW")

	procGetOpenFileNameW = winComdlg32.NewProc("GetOpenFileNameW")
	procGetSaveFileNameW = winComdlg32.NewProc("GetSaveFileNameW")

	procGetModuleHandleW = winKernel32.NewProc("GetModuleHandleW")

	procDwmSetWindowAttribute = winDwmapi.NewProc("DwmSetWindowAttribute")
)

// Window messages.
const (
	wmCreate          = 0x0001
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmSetText         = 0x000C
	wmSetFont         = 0x0030
	wmDrawItem        = 0x002B
	wmCommand         = 0x0111
	wmTimer           = 0x0113
	wmCtlColorEdit    = 0x0133
	wmCtlColorListBox = 0x0134
	wmCtlColorBtn     = 0x0135
	wmCtlColorStatic  = 0x0138
	wmNull            = 0x0000
	wmApp             = 0x8000
	wmAppTray         = wmApp + 1
	wmAppShow         = wmApp + 2
	wmAppQuit         = wmApp + 3
	wmAppNotify       = wmApp + 4
	wmAppAsync        = wmApp + 5
)

// Control styles.
const (
	wsOverlapped        = 0x00000000
	wsCaption           = 0x00C00000
	wsSysMenu           = 0x00080000
	wsMinimizeBox       = 0x00020000
	wsChild             = 0x40000000
	wsVisible           = 0x10000000
	wsTabStop           = 0x00010000
	wsVScroll           = 0x00200000
	wsBorder            = 0x00800000
	esAutoHScroll       = 0x0080
	bsOwnerDraw         = 0x0000000B
	cbsDropDownList     = 0x0003
	lbsNotify           = 0x0001
	lbsNoIntegralHeight = 0x0100
)

// Control IDs and actions.
const (
	idStatus = 101 + iota
	idMessage
	idPause
	idNext
	idProfileLabel
	idCombo
	idListLabel
	idList
	idEntry
	idAdd
	idDelete
	idImport
	idExport
	idRollback
	idOpenConfig
)

// Listbox/combobox messages.
const (
	lbAddString    = 0x0180
	lbResetContent = 0x0184
	lbSetCurSel    = 0x0186
	lbGetCurSel    = 0x0188
	cbAddString    = 0x0143
	cbResetContent = 0x014B
	cbSetCurSel    = 0x014E
	cbGetCurSel    = 0x0147
)

const (
	bnClicked    = 0
	cbnSelChange = 1
	swHide       = 0
	swShowNormal = 1
)

// NOTIFYICONDATAW flags.
const (
	nimAdd     = 0
	nimModify  = 1
	nimDelete  = 2
	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nifInfo    = 0x00000010
	niifInfo   = 0x00000001
)

const (
	mfString       = 0x00000000
	mfSeparator    = 0x00000800
	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100
)

const (
	dtCenter     = 0x00000001
	dtVCenter    = 0x00000004
	dtSingleLine = 0x00000020
	odsDisabled  = 0x00000004
	transparent  = 1
)

const (
	ofnOverwritePrompt = 0x00000002
	ofnHideReadOnly    = 0x00000004
	ofnNoChangeDir     = 0x00000008
	ofnExplorer        = 0x00080000
	ofnPathMustExist   = 0x00000800
	ofnFileMustExist   = 0x00001000
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x int32
	y int32
}

type rect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type msgStruct struct {
	hwnd     uintptr
	message  uint32
	wParam   uintptr
	lParam   uintptr
	time     uint32
	pt       point
	lPrivate uint32
}

type guid struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

type notifyIconData struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         guid
	hBalloonIcon     uintptr
}

type drawItemStruct struct {
	ctlType    uint32
	ctlID      uint32
	itemID     uint32
	itemAction uint32
	itemState  uint32
	hwndItem   uintptr
	hDC        uintptr
	rcItem     rect
	itemData   uintptr
}

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

type notifyMessage struct {
	title string
	body  string
}

type winUI struct {
	ctx    context.Context
	eng    *engine
	bridge *uiBridge
	logger *log.Logger

	hwnd      uintptr
	hInstance uintptr
	hfont     uintptr
	icon      uintptr
	black     uintptr
	border    uintptr

	statusLabel  uintptr
	messageLabel uintptr
	pauseBtn     uintptr
	nextBtn      uintptr
	combo        uintptr
	list         uintptr
	entry        uintptr
	addBtn       uintptr
	delBtn       uintptr
	importBtn    uintptr
	exportBtn    uintptr
	rollbackBtn  uintptr
	openBtn      uintptr

	nid     notifyIconData
	trayOK  bool
	timerOn bool

	profiles      []string
	curProfile    string
	comboIdx      int
	suppressCombo bool
	texts         []string
	lastPaused    bool
	lastConfig    string
	lastEngineErr string
	statusText    string
	messageText   string
	pauseText     string

	notifyMu      sync.Mutex
	pendingNotify *notifyMessage

	cbMu           sync.Mutex
	cbQueue        []func()
	statusInFlight bool
	statusPending  bool
}

var (
	winCurrent *winUI
	winProcPtr uintptr
)

func diagnoseUI() []string {
	return []string{"Трей и уведомления: Windows Shell_NotifyIcon"}
}

func runUI(ctx context.Context, eng *engine, bridge *uiBridge, logger *log.Logger) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ui := &winUI{ctx: ctx, eng: eng, bridge: bridge, logger: logger}
	winCurrent = ui
	defer func() {
		bridge.clearUI()
		winCurrent = nil
	}()

	if err := ui.init(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		ui.cleanup()
		return nil
	}

	bridge.setUI(
		func() { procPostMessageW.Call(ui.hwnd, wmAppShow, 0, 0) },
		ui.enqueueNotify,
	)
	bridge.setQuit(func() { procPostMessageW.Call(ui.hwnd, wmAppQuit, 0, 0) })

	ui.requestStatus()
	ui.showWindow()
	ui.timerOn = true
	procSetTimer.Call(ui.hwnd, 1, 1000, 0)

	var m msgStruct
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	ui.cleanup()
	return nil
}

func (ui *winUI) init() error {
	if winProcPtr == 0 {
		winProcPtr = syscall.NewCallback(winWndProc)
	}
	hinst, _, _ := procGetModuleHandleW.Call(0)
	ui.hInstance = hinst
	ui.hfont, _, _ = procGetStockObject.Call(17) // DEFAULT_GUI_FONT
	ui.black, _, _ = procCreateSolidBrush.Call(0)
	ui.border, _, _ = procCreateSolidBrush.Call(0x00333333)
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	icon, _, _ := procLoadIconW.Call(0, 32512)     // IDI_APPLICATION
	ui.icon = icon

	className, _ := windows.UTF16PtrFromString("BloodthornPresenceWindow")
	title, _ := windows.UTF16PtrFromString("Bloodthorn Presence")
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   winProcPtr,
		hInstance:     ui.hInstance,
		hIcon:         icon,
		hCursor:       cursor,
		hbrBackground: ui.black,
		lpszClassName: className,
		hIconSm:       icon,
	}
	atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	runtime.KeepAlive(className)
	if atom == 0 {
		return fmt.Errorf("не удалось зарегистрировать окно: %v", regErr)
	}

	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	const winW, winH = 620, 540
	x := (int64(sw) - winW) / 2
	y := (int64(sh) - winH) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}

	style := uint32(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	hwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		uintptr(style),
		uintptr(x), uintptr(y), winW, winH,
		0, 0, ui.hInstance, 0,
	)
	runtime.KeepAlive(className)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		return fmt.Errorf("не удалось создать окно: %v", createErr)
	}
	ui.hwnd = hwnd

	// Dark title bar and square corners on Windows 10/11.
	dark := int32(1)
	procDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	procDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
	procDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&dark)), 4)

	ui.createControls()
	ui.addTray()
	return nil
}

func (ui *winUI) cleanup() {
	if ui.timerOn && ui.hwnd != 0 {
		procKillTimer.Call(ui.hwnd, 1)
		ui.timerOn = false
	}
	ui.removeTray()
	if ui.hwnd != 0 {
		procShowWindow.Call(ui.hwnd, swHide)
	}
	if ui.black != 0 {
		procDeleteObject.Call(ui.black)
		ui.black = 0
	}
	if ui.border != 0 {
		procDeleteObject.Call(ui.border)
		ui.border = 0
	}
}

func (ui *winUI) createControl(exStyle uint32, class, text string, style uint32, x, y, w, h int32, id int) uintptr {
	classP, _ := windows.UTF16PtrFromString(class)
	textP, _ := windows.UTF16PtrFromString(text)
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(classP)),
		uintptr(unsafe.Pointer(textP)),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		ui.hwnd, uintptr(id), ui.hInstance, 0,
	)
	runtime.KeepAlive(classP)
	runtime.KeepAlive(textP)
	if hwnd != 0 && ui.hfont != 0 {
		procSendMessageW.Call(hwnd, wmSetFont, ui.hfont, 1)
	}
	return hwnd
}

func (ui *winUI) createControls() {
	static := uint32(wsChild | wsVisible)
	label := func(id int, text string, x, y, w, h int32) uintptr {
		return ui.createControl(0, "STATIC", text, static, x, y, w, h, id)
	}
	button := func(id int, text string, x, y, w, h int32) uintptr {
		style := uint32(wsChild | wsVisible | wsTabStop | bsOwnerDraw)
		return ui.createControl(0, "BUTTON", text, style, x, y, w, h, id)
	}

	ui.statusLabel = label(idStatus, "Подключение…", 12, 10, 580, 20)
	ui.messageLabel = label(idMessage, "", 12, 32, 580, 18)

	ui.pauseBtn = button(idPause, "Пауза", 12, 58, 110, 28)
	ui.nextBtn = button(idNext, "Следующая", 128, 58, 120, 28)

	label(idProfileLabel, "Профиль:", 12, 96, 62, 22)
	comboStyle := uint32(wsChild | wsVisible | wsTabStop | cbsDropDownList)
	ui.combo = ui.createControl(0, "COMBOBOX", "", comboStyle, 78, 92, 330, 220, idCombo)

	label(idListLabel, "Тексты (activity.texts):", 12, 128, 580, 18)
	listStyle := uint32(wsChild | wsVisible | wsTabStop | wsVScroll | wsBorder | lbsNotify | lbsNoIntegralHeight)
	ui.list = ui.createControl(0, "LISTBOX", "", listStyle, 12, 150, 580, 250, idList)

	editStyle := uint32(wsChild | wsVisible | wsTabStop | wsBorder | esAutoHScroll)
	ui.entry = ui.createControl(0, "EDIT", "", editStyle, 12, 410, 380, 26, idEntry)
	ui.addBtn = button(idAdd, "Добавить", 398, 408, 90, 28)
	ui.delBtn = button(idDelete, "Удалить", 494, 408, 98, 28)

	ui.importBtn = button(idImport, "Импорт", 12, 448, 95, 28)
	ui.exportBtn = button(idExport, "Экспорт", 113, 448, 95, 28)
	ui.rollbackBtn = button(idRollback, "Откатить", 214, 448, 100, 28)
	ui.openBtn = button(idOpenConfig, "Открыть config.json", 320, 448, 170, 28)
}

func (ui *winUI) showWindow() {
	procShowWindow.Call(ui.hwnd, swShowNormal)
	procUpdateWindow.Call(ui.hwnd)
	procSetForegroundWindow.Call(ui.hwnd)
	if !ui.timerOn {
		ui.timerOn = true
		procSetTimer.Call(ui.hwnd, 1, 1000, 0)
	}
	ui.requestStatus()
}

func (ui *winUI) hideWindow() {
	procShowWindow.Call(ui.hwnd, swHide)
	if ui.timerOn {
		procKillTimer.Call(ui.hwnd, 1)
		ui.timerOn = false
	}
}

func (ui *winUI) addTray() {
	var nid notifyIconData
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = ui.hwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmAppTray
	nid.hIcon = ui.icon
	copyUTF16(nid.szTip[:], "Bloodthorn Presence")
	ui.nid = nid
	r, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&ui.nid)))
	ui.trayOK = r != 0
}

func (ui *winUI) removeTray() {
	if ui.trayOK {
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&ui.nid)))
		ui.trayOK = false
	}
}

func (ui *winUI) showBalloon(title, body string) {
	if !ui.trayOK {
		return
	}
	n := ui.nid
	n.uFlags = nifInfo
	copyUTF16(n.szInfoTitle[:], title)
	copyUTF16(n.szInfo[:], body)
	n.dwInfoFlags = niifInfo
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&n)))
}

func (ui *winUI) enqueueNotify(title, body string) {
	ui.notifyMu.Lock()
	ui.pendingNotify = &notifyMessage{title: title, body: body}
	ui.notifyMu.Unlock()
	procPostMessageW.Call(ui.hwnd, wmAppNotify, 0, 0)
}

func (ui *winUI) flushNotify() {
	ui.notifyMu.Lock()
	n := ui.pendingNotify
	ui.pendingNotify = nil
	ui.notifyMu.Unlock()
	if n != nil {
		ui.showBalloon(n.title, n.body)
	}
}

func copyUTF16(dst []uint16, s string) {
	for i := range dst {
		dst[i] = 0
	}
	u := utf16.Encode([]rune(s))
	if len(u) > len(dst)-1 {
		u = u[:len(dst)-1]
	}
	copy(dst, u)
}

func winSendText(hwnd uintptr, msg uint32, wp uintptr, s string) uintptr {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		p, _ = windows.UTF16PtrFromString("")
	}
	r, _, _ := procSendMessageW.Call(hwnd, uintptr(msg), wp, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
	return r
}

func winGetText(hwnd uintptr) string {
	var buf [1024]uint16
	n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if int32(n) <= 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:int(n)])
}

func (ui *winUI) setStatusLabel(text string) {
	if text == ui.statusText {
		return
	}
	ui.statusText = text
	winSendText(ui.statusLabel, wmSetText, 0, text)
}

func (ui *winUI) setMessage(text string) {
	ui.messageText = text
	winSendText(ui.messageLabel, wmSetText, 0, text)
}

func (ui *winUI) setPauseLabel(text string) {
	if text == ui.pauseText {
		return
	}
	ui.pauseText = text
	winSendText(ui.pauseBtn, wmSetText, 0, text)
}

// post schedules fn on the window thread. It is safe to call from any
// goroutine; PostMessageW marshals the work onto the message loop.
func (ui *winUI) post(fn func()) {
	ui.cbMu.Lock()
	ui.cbQueue = append(ui.cbQueue, fn)
	ui.cbMu.Unlock()
	procPostMessageW.Call(ui.hwnd, wmAppAsync, 0, 0)
}

func (ui *winUI) drainCallbacks() {
	ui.cbMu.Lock()
	calls := ui.cbQueue
	ui.cbQueue = nil
	ui.cbMu.Unlock()
	for _, fn := range calls {
		fn()
	}
}

// runCommand executes an engine command without blocking the window thread
// and delivers the response back on the window thread.
func (ui *winUI) runCommand(cmd Command, done func(Response)) {
	go func() {
		resp := ui.eng.do(cmd)
		ui.post(func() { done(resp) })
	}()
}

// runAsync runs a blocking helper (file IO, ShellExecuteW) in the background
// and delivers its error on the window thread.
func (ui *winUI) runAsync(fn func() error, done func(error)) {
	go func() {
		err := fn()
		ui.post(func() { done(err) })
	}()
}

// requestStatus asks the engine for a fresh status snapshot. At most one
// request is in flight, so a busy engine never accumulates queries.
func (ui *winUI) requestStatus() {
	if ui.statusInFlight {
		ui.statusPending = true
		return
	}
	ui.statusInFlight = true
	ui.runCommand(Command{Cmd: "status"}, func(resp Response) {
		ui.statusInFlight = false
		ui.applyStatus(resp)
		if ui.statusPending {
			ui.statusPending = false
			ui.requestStatus()
		}
	})
}

func (ui *winUI) applyStatus(resp Response) {
	st, err := decodeStatus(resp)
	if err != nil {
		ui.setStatusLabel("Нет связи с движком: " + err.Error())
		return
	}
	ui.lastPaused = st.Paused
	ui.setStatusLabel(compactStatus(st, time.Now()))
	if st.Paused {
		ui.setPauseLabel("Продолжить")
	} else {
		ui.setPauseLabel("Пауза")
	}

	if !sameStrings(st.Texts, ui.texts) {
		sel, _, _ := procSendMessageW.Call(ui.list, lbGetCurSel, 0, 0)
		procSendMessageW.Call(ui.list, lbResetContent, 0, 0)
		for _, t := range st.Texts {
			winSendText(ui.list, lbAddString, 0, t)
		}
		if int32(sel) >= 0 && int(sel) < len(st.Texts) {
			procSendMessageW.Call(ui.list, lbSetCurSel, uintptr(int(sel)), 0)
		}
		ui.texts = append(ui.texts[:0], st.Texts...)
	}

	if !sameStrings(st.Profiles, ui.profiles) {
		ui.suppressCombo = true
		procSendMessageW.Call(ui.combo, cbResetContent, 0, 0)
		idx := -1
		for i, p := range st.Profiles {
			winSendText(ui.combo, cbAddString, 0, p)
			if p == st.Profile {
				idx = i
			}
		}
		if idx >= 0 {
			procSendMessageW.Call(ui.combo, cbSetCurSel, uintptr(idx), 0)
		}
		ui.comboIdx = idx
		ui.curProfile = st.Profile
		ui.profiles = append(ui.profiles[:0], st.Profiles...)
		ui.suppressCombo = false
	} else if st.Profile != ui.curProfile {
		ui.suppressCombo = true
		idx := -1
		for i, p := range st.Profiles {
			if p == st.Profile {
				idx = i
				break
			}
		}
		if idx >= 0 {
			procSendMessageW.Call(ui.combo, cbSetCurSel, uintptr(idx), 0)
		}
		ui.comboIdx = idx
		ui.curProfile = st.Profile
		ui.suppressCombo = false
	}
	ui.lastConfig = st.ConfigPath

	errText := st.ConfigError
	if errText == "" {
		errText = st.LastError
	}
	if errText != ui.lastEngineErr {
		ui.lastEngineErr = errText
		ui.setMessage(errText)
	}
}

func (ui *winUI) openConfigFile(path string) {
	ui.runAsync(func() error { return openWithShell(path) }, func(err error) {
		if err != nil {
			ui.setMessage("Не удалось открыть файл: " + err.Error())
		}
	})
}

func (ui *winUI) onAction(id int) {
	switch id {
	case idPause:
		cmd := "pause"
		if ui.lastPaused {
			cmd = "resume"
		}
		ui.runCommand(Command{Cmd: cmd}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка: " + resp.Error)
			} else {
				ui.setMessage("")
			}
			ui.requestStatus()
		})
	case idNext:
		ui.runCommand(Command{Cmd: "next"}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка: " + resp.Error)
			} else {
				ui.setMessage("Активность отправлена.")
			}
			ui.requestStatus()
		})
	case idAdd:
		value := strings.TrimSpace(winGetText(ui.entry))
		if value == "" {
			ui.setMessage("Введите текст.")
			return
		}
		ui.runCommand(Command{Cmd: "add-text", Arg: value}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка: " + resp.Error)
				return
			}
			winSendText(ui.entry, wmSetText, 0, "")
			ui.setMessage("Текст добавлен.")
			ui.requestStatus()
		})
	case idDelete:
		sel, _, _ := procSendMessageW.Call(ui.list, lbGetCurSel, 0, 0)
		idx := int32(sel)
		if idx < 0 {
			ui.setMessage("Выберите текст в списке.")
			return
		}
		ui.runCommand(Command{Cmd: "remove-text", Arg: strconv.Itoa(int(idx))}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка: " + resp.Error)
				return
			}
			ui.setMessage("Текст удалён.")
			ui.requestStatus()
		})
	case idImport:
		path, ok := fileDialog(ui.hwnd, true, "Импорт конфигурации", "")
		if !ok {
			return
		}
		ui.runAsync(func() error { return doImportFromFile(ui.eng, path) }, func(err error) {
			if err != nil {
				ui.setMessage("Ошибка импорта: " + err.Error())
				return
			}
			ui.setMessage("Конфигурация импортирована.")
			ui.requestStatus()
		})
	case idExport:
		initial := "config.export.json"
		if ui.lastConfig != "" {
			initial = strings.TrimSuffix(ui.lastConfig, ".json") + ".export.json"
		}
		path, ok := fileDialog(ui.hwnd, false, "Экспорт конфигурации", initial)
		if !ok {
			return
		}
		ui.runAsync(func() error { return doExportToFile(ui.eng, path) }, func(err error) {
			if err != nil {
				ui.setMessage("Ошибка экспорта: " + err.Error())
				return
			}
			ui.setMessage("Конфигурация экспортирована: " + path)
		})
	case idRollback:
		ui.runCommand(Command{Cmd: "rollback"}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка отката: " + resp.Error)
			} else {
				ui.setMessage("Конфигурация восстановлена из резервной копии.")
			}
			ui.requestStatus()
		})
	case idOpenConfig:
		path := ui.lastConfig
		if path == "" {
			ui.runCommand(Command{Cmd: "status"}, func(resp Response) {
				st, err := decodeStatus(resp)
				if err != nil || st.ConfigPath == "" {
					return
				}
				ui.lastConfig = st.ConfigPath
				ui.applyStatus(resp)
				ui.openConfigFile(st.ConfigPath)
			})
			return
		}
		ui.openConfigFile(path)
	}
}

func openWithShell(path string) error {
	op, _ := windows.UTF16PtrFromString("open")
	file, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	r, _, _ := procShellExecuteW.Call(0, uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(file)), 0, 0, 1)
	runtime.KeepAlive(op)
	runtime.KeepAlive(file)
	if r <= 32 {
		return fmt.Errorf("ShellExecuteW вернул код %d", r)
	}
	return nil
}

func fileDialog(owner uintptr, open bool, title, initial string) (string, bool) {
	filterText := "JSON файлы (*.json)\x00*.json\x00Все файлы (*.*)\x00*.*\x00"
	filter := append(utf16.Encode([]rune(filterText)), 0)
	titleP, _ := windows.UTF16PtrFromString(title)
	var fileBuf [32768]uint16
	if initial != "" {
		u := utf16.Encode([]rune(initial))
		if len(u) < len(fileBuf) {
			copy(fileBuf[:], u)
		}
	}
	var ofn openFileNameW
	ofn.lStructSize = uint32(unsafe.Sizeof(ofn))
	ofn.hwndOwner = owner
	ofn.lpstrFilter = &filter[0]
	ofn.lpstrFile = &fileBuf[0]
	ofn.nMaxFile = uint32(len(fileBuf))
	ofn.lpstrTitle = titleP
	if open {
		ofn.flags = ofnExplorer | ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir | ofnHideReadOnly
	} else {
		defExt, _ := windows.UTF16PtrFromString("json")
		ofn.lpstrDefExt = defExt
		defer runtime.KeepAlive(defExt)
		ofn.flags = ofnExplorer | ofnOverwritePrompt | ofnPathMustExist | ofnNoChangeDir | ofnHideReadOnly
	}
	var r uintptr
	if open {
		r, _, _ = procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	} else {
		r, _, _ = procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	}
	runtime.KeepAlive(filter)
	runtime.KeepAlive(fileBuf)
	runtime.KeepAlive(titleP)
	if r == 0 {
		return "", false
	}
	return windows.UTF16ToString(fileBuf[:]), true
}

func (ui *winUI) showTrayMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	appendItem := func(id uintptr, text string) {
		p, _ := windows.UTF16PtrFromString(text)
		procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
	}
	appendItem(1, "Показать окно")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendItem(2, "Пауза")
	appendItem(3, "Продолжить")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendItem(4, "Выход")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(ui.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign|tpmReturnCmd, uintptr(pt.x), uintptr(pt.y), 0, ui.hwnd, 0)
	procPostMessageW.Call(ui.hwnd, wmNull, 0, 0)
	switch cmd {
	case 1:
		ui.showWindow()
	case 2, 3:
		name := "pause"
		if cmd == 3 {
			name = "resume"
		}
		ui.runCommand(Command{Cmd: name}, func(Response) {
			if v, _, _ := procIsWindowVisible.Call(ui.hwnd); v != 0 {
				ui.requestStatus()
			}
		})
	case 4:
		go ui.eng.do(Command{Cmd: "stop"})
	}
}

func winWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	ui := winCurrent
	if ui == nil || ui.hwnd == 0 || hwnd != ui.hwnd {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	}
	switch uint32(msg) {
	case wmClose:
		ui.hideWindow()
		if !ui.trayOK {
			go ui.eng.do(Command{Cmd: "stop"})
		}
		return 0
	case wmDestroy:
		ui.removeTray()
		procPostQuitMessage.Call(0)
		return 0
	case wmTimer:
		if wParam == 1 {
			v, _, _ := procIsWindowVisible.Call(ui.hwnd)
			if v != 0 {
				ui.requestStatus()
			}
		}
		return 0
	case wmCtlColorEdit, wmCtlColorListBox, wmCtlColorBtn, wmCtlColorStatic:
		procSetBkColor.Call(wParam, 0)
		procSetTextColor.Call(wParam, 0x00E6E6E6)
		return ui.black
	case wmDrawItem:
		dis := (*drawItemStruct)(unsafe.Add(unsafe.Pointer(nil), lParam))
		if dis == nil || dis.hwndItem == 0 {
			return 0
		}
		procFillRect.Call(dis.hDC, uintptr(unsafe.Pointer(&dis.rcItem)), ui.black)
		procFrameRect.Call(dis.hDC, uintptr(unsafe.Pointer(&dis.rcItem)), ui.border)
		var buf [256]uint16
		n, _, _ := procGetWindowTextW.Call(dis.hwndItem, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		procSetBkMode.Call(dis.hDC, transparent)
		color := uintptr(0x00E6E6E6)
		if dis.itemState&odsDisabled != 0 {
			color = 0x00808080
		}
		procSetTextColor.Call(dis.hDC, color)
		procDrawTextW.Call(dis.hDC, uintptr(unsafe.Pointer(&buf[0])), n, uintptr(unsafe.Pointer(&dis.rcItem)), dtCenter|dtVCenter|dtSingleLine)
		return 1
	case wmCommand:
		id := int(wParam & 0xFFFF)
		code := int((wParam >> 16) & 0xFFFF)
		if id == idCombo {
			if code == cbnSelChange && !ui.suppressCombo {
				sel, _, _ := procSendMessageW.Call(ui.combo, cbGetCurSel, 0, 0)
				idx := int(int32(sel))
				if idx >= 0 && idx < len(ui.profiles) && idx != ui.comboIdx {
					name := ui.profiles[idx]
					ui.runCommand(Command{Cmd: "switch-profile", Arg: name}, func(resp Response) {
						if !resp.OK {
							ui.setMessage("Ошибка переключения профиля: " + resp.Error)
							ui.suppressCombo = true
							procSendMessageW.Call(ui.combo, cbSetCurSel, uintptr(ui.comboIdx), 0)
							ui.suppressCombo = false
							return
						}
						ui.comboIdx = idx
						ui.curProfile = name
						ui.setMessage("Профиль переключён: " + name)
						ui.requestStatus()
					})
				}
			}
			return 0
		}
		if code == bnClicked {
			ui.onAction(id)
		}
		return 0
	case wmAppTray:
		switch uint32(lParam & 0xFFFF) {
		case 0x0202, 0x0203: // WM_LBUTTONUP, WM_LBUTTONDBLCLK
			ui.showWindow()
		case 0x0205, 0x007B: // WM_RBUTTONUP, WM_CONTEXTMENU
			ui.showTrayMenu()
		}
		return 0
	case wmAppShow:
		ui.showWindow()
		return 0
	case wmAppQuit:
		ui.removeTray()
		procPostQuitMessage.Call(0)
		return 0
	case wmAppNotify:
		ui.flushNotify()
		return 0
	case wmAppAsync:
		ui.drainCallbacks()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}
