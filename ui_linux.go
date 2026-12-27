//go:build linux

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego"
)

type gtkBindings struct {
	gtkInitCheck func(uintptr, uintptr) int32
	gtkMain      func()
	gtkMainQuit  func()

	gtkWindowNew        func(int32) uintptr
	gtkWindowSetTitle   func(uintptr, string)
	gtkWindowSetDefault func(uintptr, int32, int32)
	gtkWindowSetPos     func(uintptr, int32)
	gtkWindowPresent    func(uintptr)
	gtkWindowSetModal   func(uintptr, int32)
	gtkWindowSetTrans   func(uintptr, uintptr)

	gtkBoxNew          func(int32, int32) uintptr
	gtkBoxPackStart    func(uintptr, uintptr, int32, int32, uint32)
	gtkContainerAdd    func(uintptr, uintptr)
	gtkContainerRemove func(uintptr, uintptr)
	gtkWidgetDestroy   func(uintptr)
	gtkWidgetShowAll   func(uintptr)
	gtkWidgetHide      func(uintptr)
	gtkWidgetVisible   func(uintptr) int32
	gtkWidgetSize      func(uintptr, int32, int32)
	gtkWidgetExpandH   func(uintptr, int32)
	gtkWidgetExpandV   func(uintptr, int32)
	gtkWidgetMarginS   func(uintptr, int32)
	gtkWidgetMarginE   func(uintptr, int32)
	gtkWidgetMarginT   func(uintptr, int32)
	gtkWidgetMarginB   func(uintptr, int32)
	gtkWidgetSetName   func(uintptr, string)

	gtkLabelNew         func(string) uintptr
	gtkLabelSetText     func(uintptr, string)
	gtkLabelSetXAlign   func(uintptr, float32)
	gtkButtonNew        func(string) uintptr
	gtkButtonSetLabel   func(uintptr, string)
	gtkEntryNew         func() uintptr
	gtkEntryGetText     func(uintptr) string
	gtkEntrySetText     func(uintptr, string)
	gtkEntryPlaceholder func(uintptr, string)

	gtkListBoxNew       func() uintptr
	gtkListBoxInsert    func(uintptr, uintptr, int32)
	gtkListBoxRowNew    func() uintptr
	gtkListBoxRowIndex  func(uintptr) int32
	gtkListBoxSelMode   func(uintptr, int32)
	gtkListBoxGetSel    func(uintptr) uintptr
	gtkListBoxSelectRow func(uintptr, uintptr)

	gtkScrolledNew    func(uintptr, uintptr) uintptr
	gtkScrolledPolicy func(uintptr, int32, int32)

	gtkComboNew        func() uintptr
	gtkComboAppendText func(uintptr, string)
	gtkComboRemoveAll  func(uintptr)
	gtkComboSetActive  func(uintptr, int32)
	gtkComboGetActive  func(uintptr) int32

	gtkCSSNew         func() uintptr
	gtkCSSLoad        func(uintptr, string, int, uintptr) int32
	gtkStyleAddScreen func(uintptr, uintptr, uint32)
	gdkScreenDefault  func() uintptr

	gSignalConnect func(uintptr, string, uintptr, uintptr, uintptr, uint32) uintptr
	gTimeoutAdd    func(uint32, uintptr, uintptr) uint32
	gIdleAdd       func(uintptr, uintptr) uint32
}

var (
	gtkInitOnce sync.Once
	gtkInitErr  error
	gtk         gtkBindings

	gtkCbClicked      uintptr
	gtkCbCombo        uintptr
	gtkCbEntry        uintptr
	gtkCbDelete       uintptr
	gtkCbDialogDelete uintptr
	gtkCbTimer        uintptr
	gtkCbShowIdle     uintptr
	gtkCbQuitIdle     uintptr
	gtkCbMainIdle     uintptr
	gtkCurrent        *gtkUI
)

func initGTK() error {
	gtkInitOnce.Do(func() {
		flags := purego.RTLD_NOW | purego.RTLD_GLOBAL
		gtkH, err := purego.Dlopen("libgtk-3.so.0", flags)
		if err != nil {
			gtkInitErr = fmt.Errorf("libgtk-3.so.0: %w", err)
			return
		}
		gdkH, err := purego.Dlopen("libgdk-3.so.0", flags)
		if err != nil {
			gtkInitErr = fmt.Errorf("libgdk-3.so.0: %w", err)
			return
		}
		gobjH, err := purego.Dlopen("libgobject-2.0.so.0", flags)
		if err != nil {
			gtkInitErr = fmt.Errorf("libgobject-2.0.so.0: %w", err)
			return
		}
		glibH, err := purego.Dlopen("libglib-2.0.so.0", flags)
		if err != nil {
			gtkInitErr = fmt.Errorf("libglib-2.0.so.0: %w", err)
			return
		}

		reg := func(h uintptr, name string, out any) {
			purego.RegisterLibFunc(out, h, name)
		}

		reg(gtkH, "gtk_init_check", &gtk.gtkInitCheck)
		reg(gtkH, "gtk_main", &gtk.gtkMain)
		reg(gtkH, "gtk_main_quit", &gtk.gtkMainQuit)
		reg(gtkH, "gtk_window_new", &gtk.gtkWindowNew)
		reg(gtkH, "gtk_window_set_title", &gtk.gtkWindowSetTitle)
		reg(gtkH, "gtk_window_set_default_size", &gtk.gtkWindowSetDefault)
		reg(gtkH, "gtk_window_set_position", &gtk.gtkWindowSetPos)
		reg(gtkH, "gtk_window_present", &gtk.gtkWindowPresent)
		reg(gtkH, "gtk_window_set_modal", &gtk.gtkWindowSetModal)
		reg(gtkH, "gtk_window_set_transient_for", &gtk.gtkWindowSetTrans)
		reg(gtkH, "gtk_box_new", &gtk.gtkBoxNew)
		reg(gtkH, "gtk_box_pack_start", &gtk.gtkBoxPackStart)
		reg(gtkH, "gtk_container_add", &gtk.gtkContainerAdd)
		reg(gtkH, "gtk_container_remove", &gtk.gtkContainerRemove)
		reg(gtkH, "gtk_widget_destroy", &gtk.gtkWidgetDestroy)
		reg(gtkH, "gtk_widget_show_all", &gtk.gtkWidgetShowAll)
		reg(gtkH, "gtk_widget_hide", &gtk.gtkWidgetHide)
		reg(gtkH, "gtk_widget_get_visible", &gtk.gtkWidgetVisible)
		reg(gtkH, "gtk_widget_set_size_request", &gtk.gtkWidgetSize)
		reg(gtkH, "gtk_widget_set_hexpand", &gtk.gtkWidgetExpandH)
		reg(gtkH, "gtk_widget_set_vexpand", &gtk.gtkWidgetExpandV)
		reg(gtkH, "gtk_widget_set_margin_start", &gtk.gtkWidgetMarginS)
		reg(gtkH, "gtk_widget_set_margin_end", &gtk.gtkWidgetMarginE)
		reg(gtkH, "gtk_widget_set_margin_top", &gtk.gtkWidgetMarginT)
		reg(gtkH, "gtk_widget_set_margin_bottom", &gtk.gtkWidgetMarginB)
		reg(gtkH, "gtk_widget_set_name", &gtk.gtkWidgetSetName)
		reg(gtkH, "gtk_label_new", &gtk.gtkLabelNew)
		reg(gtkH, "gtk_label_set_text", &gtk.gtkLabelSetText)
		reg(gtkH, "gtk_label_set_xalign", &gtk.gtkLabelSetXAlign)
		reg(gtkH, "gtk_button_new_with_label", &gtk.gtkButtonNew)
		reg(gtkH, "gtk_button_set_label", &gtk.gtkButtonSetLabel)
		reg(gtkH, "gtk_entry_new", &gtk.gtkEntryNew)
		reg(gtkH, "gtk_entry_get_text", &gtk.gtkEntryGetText)
		reg(gtkH, "gtk_entry_set_text", &gtk.gtkEntrySetText)
		reg(gtkH, "gtk_entry_set_placeholder_text", &gtk.gtkEntryPlaceholder)
		reg(gtkH, "gtk_list_box_new", &gtk.gtkListBoxNew)
		reg(gtkH, "gtk_list_box_insert", &gtk.gtkListBoxInsert)
		reg(gtkH, "gtk_list_box_row_new", &gtk.gtkListBoxRowNew)
		reg(gtkH, "gtk_list_box_row_get_index", &gtk.gtkListBoxRowIndex)
		reg(gtkH, "gtk_list_box_set_selection_mode", &gtk.gtkListBoxSelMode)
		reg(gtkH, "gtk_list_box_get_selected_row", &gtk.gtkListBoxGetSel)
		reg(gtkH, "gtk_list_box_select_row", &gtk.gtkListBoxSelectRow)
		reg(gtkH, "gtk_scrolled_window_new", &gtk.gtkScrolledNew)
		reg(gtkH, "gtk_scrolled_window_set_policy", &gtk.gtkScrolledPolicy)
		reg(gtkH, "gtk_combo_box_text_new", &gtk.gtkComboNew)
		reg(gtkH, "gtk_combo_box_text_append_text", &gtk.gtkComboAppendText)
		reg(gtkH, "gtk_combo_box_text_remove_all", &gtk.gtkComboRemoveAll)
		reg(gtkH, "gtk_combo_box_set_active", &gtk.gtkComboSetActive)
		reg(gtkH, "gtk_combo_box_get_active", &gtk.gtkComboGetActive)
		reg(gtkH, "gtk_css_provider_new", &gtk.gtkCSSNew)
		reg(gtkH, "gtk_css_provider_load_from_data", &gtk.gtkCSSLoad)
		reg(gtkH, "gtk_style_context_add_provider_for_screen", &gtk.gtkStyleAddScreen)
		reg(gdkH, "gdk_screen_get_default", &gtk.gdkScreenDefault)
		reg(gobjH, "g_signal_connect_data", &gtk.gSignalConnect)
		reg(glibH, "g_timeout_add", &gtk.gTimeoutAdd)
		reg(glibH, "g_idle_add", &gtk.gIdleAdd)

		gtkCbClicked = purego.NewCallback(gtkOnClicked)
		gtkCbCombo = purego.NewCallback(gtkOnComboChanged)
		gtkCbEntry = purego.NewCallback(gtkOnClicked)
		gtkCbDelete = purego.NewCallback(gtkOnDeleteEvent)
		gtkCbDialogDelete = purego.NewCallback(gtkOnDialogDelete)
		gtkCbTimer = purego.NewCallback(gtkOnTimer)
		gtkCbShowIdle = purego.NewCallback(gtkOnShowIdle)
		gtkCbQuitIdle = purego.NewCallback(gtkOnQuitIdle)
		gtkCbMainIdle = purego.NewCallback(gtkOnMainIdle)
	})
	return gtkInitErr
}

func gtkAvailable() error {
	if err := initGTK(); err != nil {
		return err
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("DISPLAY/WAYLAND_DISPLAY не заданы")
	}
	return nil
}

const (
	gtkActPause = iota + 1
	gtkActNext
	gtkActAdd
	gtkActDelete
	gtkActImport
	gtkActExport
	gtkActRollback
	gtkActOpenConfig
	gtkActDialogOK
	gtkActDialogCancel
)

const gtkCSS = `
* { font-family: sans-serif; }
window, box, list, row, scrolledwindow, viewport, headerbar, titlebar, decoration {
    background-color: #000000;
    background-image: none;
    color: #e6e6e6;
    border: none;
    box-shadow: none;
    text-shadow: none;
    transition: none;
    animation: none;
}
label { color: #e6e6e6; }
#message { color: #8a8a8a; }
entry {
    background-color: #000000;
    background-image: none;
    color: #e6e6e6;
    border: 1px solid #333333;
    border-radius: 0;
    box-shadow: none;
    padding: 5px 6px;
    outline-style: none;
}
entry:focus { border-color: #666666; }
button {
    background-color: #000000;
    background-image: none;
    color: #e6e6e6;
    border: 1px solid #333333;
    border-radius: 0;
    box-shadow: none;
    text-shadow: none;
    -gtk-icon-shadow: none;
    padding: 5px 10px;
    outline-style: none;
    transition: none;
    animation: none;
}
button:hover { background-color: #1a1a1a; }
button:active { background-color: #262626; }
combobox button { padding: 4px 8px; }
combobox arrow { color: #e6e6e6; }
list row { padding: 4px 6px; }
list row:selected { background-color: #262626; }
scrollbar { background-color: #000000; border: none; }
scrollbar slider { background-color: #333333; border-radius: 0; min-width: 6px; min-height: 6px; }
`

type gtkUI struct {
	ctx    context.Context
	eng    *engine
	bridge *uiBridge
	logger *log.Logger

	window      uintptr
	statusLabel uintptr
	messageLbl  uintptr
	pauseBtn    uintptr
	nextBtn     uintptr
	reloadBtn   uintptr
	openBtn     uintptr
	entry       uintptr
	list        uintptr
	combo       uintptr
	addBtn      uintptr
	delBtn      uintptr
	importBtn   uintptr
	exportBtn   uintptr
	rollbackBtn uintptr
	rows        []uintptr

	dialog       uintptr
	dialogEntry  uintptr
	dialogAction func(string)

	cbMu           sync.Mutex
	cbQueue        []func()
	statusInFlight bool
	statusPending  bool

	statusText    string
	messageText   string
	pauseText     string
	texts         []string
	profiles      []string
	curProfile    string
	comboIdx      int32
	suppressCombo bool
	lastPaused    bool
	lastConfig    string
	lastEngineErr string

	tray       *linuxTray
	trayActive bool
}

func runUI(ctx context.Context, eng *engine, bridge *uiBridge, logger *log.Logger) error {
	if err := initGTK(); err != nil {
		return fmt.Errorf("не удалось загрузить GTK3: %v. Запустите с --headless или используйте консольную сборку", err)
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return errors.New("нет графического окружения (DISPLAY/WAYLAND_DISPLAY не заданы). Запустите с --headless")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if gtk.gtkInitCheck(0, 0) == 0 {
		return errors.New("не удалось открыть графический дисплей. Запустите с --headless")
	}

	ui := &gtkUI{ctx: ctx, eng: eng, bridge: bridge, logger: logger, comboIdx: -1}
	gtkCurrent = ui
	defer func() {
		if ui.tray != nil {
			ui.tray.close()
		}
		bridge.clearUI()
		gtkCurrent = nil
	}()

	ui.build()
	ui.setupCSS()
	ui.tray = startLinuxTray(ui)
	ui.trayActive = ui.tray != nil

	bridge.setUI(
		func() { gtk.gIdleAdd(gtkCbShowIdle, 0) },
		func(title, body string) { go linuxNotify(title, body) },
	)
	bridge.setQuit(func() { gtk.gIdleAdd(gtkCbQuitIdle, 0) })

	ui.requestStatus()
	gtk.gtkWidgetShowAll(ui.window)
	gtk.gTimeoutAdd(1000, gtkCbTimer, 0)
	gtk.gtkMain()
	if ui.window != 0 {
		gtk.gtkWidgetDestroy(ui.window)
	}
	if ui.dialog != 0 {
		gtk.gtkWidgetDestroy(ui.dialog)
	}
	return nil
}

func newGTKBox(orientation int32, spacing int32) uintptr {
	return gtk.gtkBoxNew(orientation, spacing)
}

func (ui *gtkUI) connectButton(widget uintptr, action int) {
	gtk.gSignalConnect(widget, "clicked", gtkCbClicked, uintptr(action), 0, 0)
}

func (ui *gtkUI) setupCSS() {
	provider := gtk.gtkCSSNew()
	gtk.gtkCSSLoad(provider, gtkCSS, -1, 0)
	gtk.gtkStyleAddScreen(gtk.gdkScreenDefault(), provider, 600)
}

func (ui *gtkUI) build() {
	window := gtk.gtkWindowNew(0)
	gtk.gtkWindowSetTitle(window, "Bloodthorn Presence")
	gtk.gtkWindowSetDefault(window, 640, 580)
	gtk.gtkWindowSetPos(window, 1)
	ui.window = window
	gtk.gSignalConnect(window, "delete-event", gtkCbDelete, 0, 0, 0)

	root := newGTKBox(1, 8) // vertical
	gtk.gtkWidgetMarginS(root, 12)
	gtk.gtkWidgetMarginE(root, 12)
	gtk.gtkWidgetMarginT(root, 12)
	gtk.gtkWidgetMarginB(root, 12)
	gtk.gtkContainerAdd(window, root)

	ui.statusLabel = gtk.gtkLabelNew("Подключение…")
	gtk.gtkLabelSetXAlign(ui.statusLabel, 0)
	gtk.gtkBoxPackStart(root, ui.statusLabel, 0, 1, 0)

	ui.messageLbl = gtk.gtkLabelNew("")
	gtk.gtkWidgetSetName(ui.messageLbl, "message")
	gtk.gtkLabelSetXAlign(ui.messageLbl, 0)
	gtk.gtkBoxPackStart(root, ui.messageLbl, 0, 1, 0)

	row1 := newGTKBox(0, 6) // horizontal
	ui.pauseBtn = gtk.gtkButtonNew("Пауза")
	ui.connectButton(ui.pauseBtn, gtkActPause)
	gtk.gtkBoxPackStart(row1, ui.pauseBtn, 0, 0, 0)
	ui.nextBtn = gtk.gtkButtonNew("Следующая")
	ui.connectButton(ui.nextBtn, gtkActNext)
	gtk.gtkBoxPackStart(row1, ui.nextBtn, 0, 0, 0)
	gtk.gtkBoxPackStart(root, row1, 0, 0, 0)

	rowProfile := newGTKBox(0, 6)
	profileLabel := gtk.gtkLabelNew("Профиль:")
	gtk.gtkBoxPackStart(rowProfile, profileLabel, 0, 0, 0)
	ui.combo = gtk.gtkComboNew()
	gtk.gtkWidgetExpandH(ui.combo, 1)
	gtk.gSignalConnect(ui.combo, "changed", gtkCbCombo, 0, 0, 0)
	gtk.gtkBoxPackStart(rowProfile, ui.combo, 0, 1, 0)
	gtk.gtkBoxPackStart(root, rowProfile, 0, 0, 0)

	listLabel := gtk.gtkLabelNew("Тексты (activity.texts):")
	gtk.gtkLabelSetXAlign(listLabel, 0)
	gtk.gtkBoxPackStart(root, listLabel, 0, 1, 0)

	scrolled := gtk.gtkScrolledNew(0, 0)
	gtk.gtkScrolledPolicy(scrolled, 2, 1) // never horizontal, automatic vertical
	gtk.gtkWidgetExpandV(scrolled, 1)
	gtk.gtkWidgetSize(scrolled, -1, 220)
	ui.list = gtk.gtkListBoxNew()
	gtk.gtkListBoxSelMode(ui.list, 1) // single selection
	gtk.gtkContainerAdd(scrolled, ui.list)
	gtk.gtkBoxPackStart(root, scrolled, 1, 1, 0)

	addRow := newGTKBox(0, 6)
	ui.entry = gtk.gtkEntryNew()
	gtk.gtkEntryPlaceholder(ui.entry, "Новый текст")
	gtk.gtkWidgetExpandH(ui.entry, 1)
	gtk.gSignalConnect(ui.entry, "activate", gtkCbEntry, gtkActAdd, 0, 0)
	gtk.gtkBoxPackStart(addRow, ui.entry, 1, 1, 0)
	ui.addBtn = gtk.gtkButtonNew("Добавить")
	ui.connectButton(ui.addBtn, gtkActAdd)
	gtk.gtkBoxPackStart(addRow, ui.addBtn, 0, 0, 0)
	ui.delBtn = gtk.gtkButtonNew("Удалить")
	ui.connectButton(ui.delBtn, gtkActDelete)
	gtk.gtkBoxPackStart(addRow, ui.delBtn, 0, 0, 0)
	gtk.gtkBoxPackStart(root, addRow, 0, 0, 0)

	bottom := newGTKBox(0, 6)
	ui.importBtn = gtk.gtkButtonNew("Импорт")
	ui.connectButton(ui.importBtn, gtkActImport)
	gtk.gtkBoxPackStart(bottom, ui.importBtn, 0, 0, 0)
	ui.exportBtn = gtk.gtkButtonNew("Экспорт")
	ui.connectButton(ui.exportBtn, gtkActExport)
	gtk.gtkBoxPackStart(bottom, ui.exportBtn, 0, 0, 0)
	ui.rollbackBtn = gtk.gtkButtonNew("Откатить")
	ui.connectButton(ui.rollbackBtn, gtkActRollback)
	gtk.gtkBoxPackStart(bottom, ui.rollbackBtn, 0, 0, 0)
	ui.openBtn = gtk.gtkButtonNew("Открыть config.json")
	ui.connectButton(ui.openBtn, gtkActOpenConfig)
	gtk.gtkBoxPackStart(bottom, ui.openBtn, 0, 0, 0)
	gtk.gtkBoxPackStart(root, bottom, 0, 0, 0)

	// Path dialog for Import/Export (GTK file chooser uses variadic C
	// constructors; a simple single-field dialog keeps the binding simple).
	dialog := gtk.gtkWindowNew(0)
	gtk.gtkWindowSetTitle(dialog, "Файл")
	gtk.gtkWindowSetDefault(dialog, 520, 120)
	gtk.gtkWindowSetModal(dialog, 1)
	gtk.gtkWindowSetTrans(dialog, window)
	gtk.gSignalConnect(dialog, "delete-event", gtkCbDialogDelete, 0, 0, 0)
	ui.dialog = dialog
	dbox := newGTKBox(1, 8)
	gtk.gtkWidgetMarginS(dbox, 12)
	gtk.gtkWidgetMarginE(dbox, 12)
	gtk.gtkWidgetMarginT(dbox, 12)
	gtk.gtkWidgetMarginB(dbox, 12)
	gtk.gtkContainerAdd(dialog, dbox)
	dlbl := gtk.gtkLabelNew("Путь к файлу:")
	gtk.gtkLabelSetXAlign(dlbl, 0)
	gtk.gtkBoxPackStart(dbox, dlbl, 0, 1, 0)
	ui.dialogEntry = gtk.gtkEntryNew()
	gtk.gtkBoxPackStart(dbox, ui.dialogEntry, 0, 1, 0)
	drow := newGTKBox(0, 6)
	okBtn := gtk.gtkButtonNew("OK")
	ui.connectButton(okBtn, gtkActDialogOK)
	gtk.gtkBoxPackStart(drow, okBtn, 0, 0, 0)
	cancelBtn := gtk.gtkButtonNew("Отмена")
	ui.connectButton(cancelBtn, gtkActDialogCancel)
	gtk.gtkBoxPackStart(drow, cancelBtn, 0, 0, 0)
	gtk.gtkBoxPackStart(dbox, drow, 0, 0, 0)
	gtk.gtkWidgetShowAll(dbox)
}

func (ui *gtkUI) setStatusLabel(text string) {
	if text == ui.statusText {
		return
	}
	ui.statusText = text
	gtk.gtkLabelSetText(ui.statusLabel, text)
}

func (ui *gtkUI) setMessage(text string) {
	ui.messageText = text
	gtk.gtkLabelSetText(ui.messageLbl, text)
}

func (ui *gtkUI) setPauseLabel(text string) {
	if text == ui.pauseText {
		return
	}
	ui.pauseText = text
	gtk.gtkButtonSetLabel(ui.pauseBtn, text)
}

func (ui *gtkUI) rebuildList(texts []string) {
	selected := int32(-1)
	if row := gtk.gtkListBoxGetSel(ui.list); row != 0 {
		selected = gtk.gtkListBoxRowIndex(row)
	}
	for _, row := range ui.rows {
		gtk.gtkWidgetDestroy(row)
	}
	ui.rows = ui.rows[:0]
	for _, t := range texts {
		row := gtk.gtkListBoxRowNew()
		lbl := gtk.gtkLabelNew(t)
		gtk.gtkLabelSetXAlign(lbl, 0)
		gtk.gtkWidgetMarginS(lbl, 6)
		gtk.gtkWidgetMarginE(lbl, 6)
		gtk.gtkWidgetMarginT(lbl, 4)
		gtk.gtkWidgetMarginB(lbl, 4)
		gtk.gtkContainerAdd(row, lbl)
		gtk.gtkListBoxInsert(ui.list, row, -1)
		gtk.gtkWidgetShowAll(row)
		ui.rows = append(ui.rows, row)
	}
	if selected >= 0 && int(selected) < len(ui.rows) {
		gtk.gtkListBoxSelectRow(ui.list, ui.rows[selected])
	}
	ui.texts = append(ui.texts[:0], texts...)
}

func (ui *gtkUI) rebuildCombo(profiles []string, current string) {
	ui.suppressCombo = true
	gtk.gtkComboRemoveAll(ui.combo)
	idx := int32(-1)
	for i, p := range profiles {
		gtk.gtkComboAppendText(ui.combo, p)
		if p == current {
			idx = int32(i)
		}
	}
	gtk.gtkComboSetActive(ui.combo, idx)
	ui.comboIdx = idx
	ui.suppressCombo = false
	ui.profiles = append(ui.profiles[:0], profiles...)
	ui.curProfile = current
}

// post schedules fn on the GTK main thread. It is safe to call from any
// goroutine; g_idle_add is thread-safe.
func (ui *gtkUI) post(fn func()) {
	ui.cbMu.Lock()
	ui.cbQueue = append(ui.cbQueue, fn)
	ui.cbMu.Unlock()
	gtk.gIdleAdd(gtkCbMainIdle, 0)
}

func (ui *gtkUI) drainCallbacks() {
	ui.cbMu.Lock()
	calls := ui.cbQueue
	ui.cbQueue = nil
	ui.cbMu.Unlock()
	for _, fn := range calls {
		fn()
	}
}

// runCommand executes an engine command without blocking the GTK loop and
// delivers the response back on the GTK thread.
func (ui *gtkUI) runCommand(cmd Command, done func(Response)) {
	go func() {
		resp := ui.eng.do(cmd)
		ui.post(func() { done(resp) })
	}()
}

// runAsync runs a blocking helper (file IO, xdg-open) in the background and
// delivers its error on the GTK thread.
func (ui *gtkUI) runAsync(fn func() error, done func(error)) {
	go func() {
		err := fn()
		ui.post(func() { done(err) })
	}()
}

// requestStatus asks the engine for a fresh status snapshot. At most one
// request is in flight, so a busy engine never accumulates queries.
func (ui *gtkUI) requestStatus() {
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

func (ui *gtkUI) applyStatus(resp Response) {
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
		ui.rebuildList(st.Texts)
	}
	if !sameStrings(st.Profiles, ui.profiles) {
		ui.rebuildCombo(st.Profiles, st.Profile)
	} else if st.Profile != ui.curProfile {
		ui.suppressCombo = true
		idx := int32(-1)
		for i, p := range st.Profiles {
			if p == st.Profile {
				idx = int32(i)
				break
			}
		}
		gtk.gtkComboSetActive(ui.combo, idx)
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

func (ui *gtkUI) showWindow() {
	gtk.gtkWidgetShowAll(ui.window)
	gtk.gtkWindowPresent(ui.window)
	ui.requestStatus()
}

func (ui *gtkUI) askPath(title, initial string, action func(string)) {
	gtk.gtkWindowSetTitle(ui.dialog, title)
	gtk.gtkEntrySetText(ui.dialogEntry, initial)
	ui.dialogAction = action
	gtk.gtkWidgetShowAll(ui.dialog)
	gtk.gtkWindowPresent(ui.dialog)
}

func (ui *gtkUI) openConfigFile(path string) {
	ui.runAsync(func() error {
		return exec.Command("xdg-open", path).Start()
	}, func(err error) {
		if err != nil {
			ui.setMessage("Не удалось открыть файл: " + err.Error())
		}
	})
}

func (ui *gtkUI) onAction(action int) {
	switch action {
	case gtkActPause:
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
	case gtkActNext:
		ui.runCommand(Command{Cmd: "next"}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка: " + resp.Error)
			} else {
				ui.setMessage("Активность отправлена.")
			}
			ui.requestStatus()
		})
	case gtkActAdd:
		value := strings.TrimSpace(gtk.gtkEntryGetText(ui.entry))
		if value == "" {
			ui.setMessage("Введите текст.")
			return
		}
		ui.runCommand(Command{Cmd: "add-text", Arg: value}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка: " + resp.Error)
				return
			}
			gtk.gtkEntrySetText(ui.entry, "")
			ui.setMessage("Текст добавлен.")
			ui.requestStatus()
		})
	case gtkActDelete:
		row := gtk.gtkListBoxGetSel(ui.list)
		if row == 0 {
			ui.setMessage("Выберите текст в списке.")
			return
		}
		idx := gtk.gtkListBoxRowIndex(row)
		if idx < 0 {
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
	case gtkActImport:
		base := ui.lastConfig
		if base == "" {
			base, _ = os.Getwd()
		}
		initial := ""
		if base != "" {
			initial = base
		}
		ui.askPath("Импорт конфигурации", initial, func(path string) {
			ui.runAsync(func() error { return doImportFromFile(ui.eng, path) }, func(err error) {
				if err != nil {
					ui.setMessage("Ошибка импорта: " + err.Error())
					return
				}
				ui.setMessage("Конфигурация импортирована.")
				ui.requestStatus()
			})
		})
	case gtkActExport:
		initial := ""
		if ui.lastConfig != "" {
			initial = strings.TrimSuffix(ui.lastConfig, ".json") + ".export.json"
		}
		ui.askPath("Экспорт конфигурации", initial, func(path string) {
			ui.runAsync(func() error { return doExportToFile(ui.eng, path) }, func(err error) {
				if err != nil {
					ui.setMessage("Ошибка экспорта: " + err.Error())
					return
				}
				ui.setMessage("Конфигурация экспортирована: " + path)
			})
		})
	case gtkActRollback:
		ui.runCommand(Command{Cmd: "rollback"}, func(resp Response) {
			if !resp.OK {
				ui.setMessage("Ошибка отката: " + resp.Error)
			} else {
				ui.setMessage("Конфигурация восстановлена из резервной копии.")
			}
			ui.requestStatus()
		})
	case gtkActOpenConfig:
		path := ui.lastConfig
		if path == "" {
			ui.runCommand(Command{Cmd: "status"}, func(resp Response) {
				st, err := decodeStatus(resp)
				if err != nil || st.ConfigPath == "" {
					ui.setMessage("Путь к конфигурации неизвестен.")
					return
				}
				ui.lastConfig = st.ConfigPath
				ui.applyStatus(resp)
				ui.openConfigFile(st.ConfigPath)
			})
			return
		}
		ui.openConfigFile(path)
	case gtkActDialogOK:
		path := strings.TrimSpace(gtk.gtkEntryGetText(ui.dialogEntry))
		gtk.gtkWidgetHide(ui.dialog)
		act := ui.dialogAction
		ui.dialogAction = nil
		if act != nil && path != "" {
			act(path)
		}
	case gtkActDialogCancel:
		gtk.gtkWidgetHide(ui.dialog)
		ui.dialogAction = nil
	}
}

func gtkOnClicked(widget, data uintptr) {
	if gtkCurrent != nil {
		gtkCurrent.onAction(int(data))
	}
}

func gtkOnComboChanged(combo, data uintptr) {
	ui := gtkCurrent
	if ui == nil || ui.suppressCombo {
		return
	}
	idx := gtk.gtkComboGetActive(ui.combo)
	if idx < 0 || int(idx) >= len(ui.profiles) || int(idx) == int(ui.comboIdx) {
		return
	}
	name := ui.profiles[idx]
	ui.runCommand(Command{Cmd: "switch-profile", Arg: name}, func(resp Response) {
		if !resp.OK {
			ui.setMessage("Ошибка переключения профиля: " + resp.Error)
			// Restore the previous selection.
			ui.suppressCombo = true
			gtk.gtkComboSetActive(ui.combo, ui.comboIdx)
			ui.suppressCombo = false
			return
		}
		ui.comboIdx = idx
		ui.curProfile = name
		ui.setMessage("Профиль переключён: " + name)
		ui.requestStatus()
	})
}

func gtkOnDeleteEvent(widget, event, data uintptr) int32 {
	ui := gtkCurrent
	if ui == nil {
		return 0
	}
	gtk.gtkWidgetHide(ui.window)
	if !ui.trayActive {
		go ui.eng.do(Command{Cmd: "stop"})
	}
	return 1
}

func gtkOnDialogDelete(widget, event, data uintptr) int32 {
	ui := gtkCurrent
	if ui != nil && ui.dialog != 0 {
		gtk.gtkWidgetHide(ui.dialog)
		ui.dialogAction = nil
	}
	return 1
}

func gtkOnTimer(data uintptr) int32 {
	ui := gtkCurrent
	if ui == nil {
		return 0
	}
	if ui.ctx.Err() != nil {
		gtk.gtkMainQuit()
		return 0
	}
	if gtk.gtkWidgetVisible(ui.window) != 0 {
		ui.requestStatus()
	}
	return 1
}

func gtkOnMainIdle(data uintptr) int32 {
	ui := gtkCurrent
	if ui == nil {
		return 0
	}
	ui.drainCallbacks()
	return 0
}

func gtkOnShowIdle(data uintptr) int32 {
	if gtkCurrent != nil {
		gtkCurrent.showWindow()
	}
	return 0
}

func gtkOnQuitIdle(data uintptr) int32 {
	gtk.gtkMainQuit()
	return 0
}

func diagnoseUI() []string {
	return diagnoseLinuxDesktop()
}
