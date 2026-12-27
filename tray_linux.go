//go:build linux

package main

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	trayBusName   = "org.bloodthorn.Presence"
	trayObject    = "/StatusNotifierItem"
	trayMenuPath  = "/MenuBar"
	watcherName   = "org.kde.StatusNotifierWatcher"
	watcherPath   = "/StatusNotifierWatcher"
	watcherIface  = "org.kde.StatusNotifierWatcher"
	dbusMenuIface = "com.canonical.dbusmenu"
)

type dbusMenuItem struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

type menuPropertyEntry struct {
	ID    int32
	Props map[string]dbus.Variant
}

type linuxTray struct {
	app     *gtkUI
	conn    *dbus.Conn
	busName string
}

// startLinuxTray registers a StatusNotifierItem with the session bus. If there
// is no session bus or no StatusNotifierWatcher (no tray host), it returns nil
// and the app simply runs without a tray icon.
func startLinuxTray(app *gtkUI) *linuxTray {
	conn, err := dbus.SessionBus()
	if err != nil {
		return nil
	}
	reply, err := conn.RequestName(trayBusName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		return nil
	}
	t := &linuxTray{app: app, conn: conn, busName: trayBusName}
	cleanup := func() {
		_ = conn.Export(nil, trayMenuPath, dbusMenuIface)
		_ = conn.Export(nil, trayMenuPath, "org.freedesktop.DBus.Properties")
		_ = conn.Export(nil, trayObject, "org.kde.StatusNotifierItem")
		_ = conn.Export(nil, trayObject, "org.freedesktop.DBus.Properties")
		_, _ = conn.ReleaseName(trayBusName)
	}

	if err := conn.Export(t, trayObject, "org.kde.StatusNotifierItem"); err != nil {
		cleanup()
		return nil
	}
	sniProps := map[string]map[string]*prop.Prop{
		"org.kde.StatusNotifierItem": {
			"Category":   {Value: "ApplicationStatus", Writable: false, Emit: prop.EmitConst},
			"Id":         {Value: "bloodthorn-presence", Writable: false, Emit: prop.EmitConst},
			"Title":      {Value: "Bloodthorn Presence", Writable: false, Emit: prop.EmitConst},
			"Status":     {Value: "Active", Writable: false, Emit: prop.EmitConst},
			"IconName":   {Value: "applications-internet", Writable: false, Emit: prop.EmitConst},
			"Menu":       {Value: dbus.ObjectPath(trayMenuPath), Writable: false, Emit: prop.EmitConst},
			"ItemIsMenu": {Value: false, Writable: false, Emit: prop.EmitConst},
		},
	}
	if _, err := prop.Export(conn, trayObject, sniProps); err != nil {
		cleanup()
		return nil
	}
	menuProps := map[string]map[string]*prop.Prop{
		"com.canonical.dbusmenu": {
			"Version":       {Value: uint32(3), Writable: false, Emit: prop.EmitConst},
			"TextDirection": {Value: "ltr", Writable: false, Emit: prop.EmitConst},
			"Status":        {Value: "normal", Writable: false, Emit: prop.EmitConst},
		},
	}
	if _, err := prop.Export(conn, trayMenuPath, menuProps); err != nil {
		cleanup()
		return nil
	}
	if err := conn.Export(t, trayMenuPath, dbusMenuIface); err != nil {
		cleanup()
		return nil
	}

	watcher := conn.Object(watcherName, watcherPath)
	call := watcher.Call(watcherIface+".RegisterStatusNotifierItem", 0, t.busName)
	if call.Err != nil {
		// No tray host is listening; do not keep a half-registered name.
		cleanup()
		return nil
	}
	return t
}

func (t *linuxTray) close() {
	if t == nil || t.conn == nil {
		return
	}
	_ = t.conn.Export(nil, trayMenuPath, dbusMenuIface)
	_ = t.conn.Export(nil, trayMenuPath, "org.freedesktop.DBus.Properties")
	_ = t.conn.Export(nil, trayObject, "org.kde.StatusNotifierItem")
	_ = t.conn.Export(nil, trayObject, "org.freedesktop.DBus.Properties")
	_, _ = t.conn.ReleaseName(t.busName)
}

func (t *linuxTray) menuLayout() dbusMenuItem {
	item := func(id int32, label string) dbus.Variant {
		return dbus.MakeVariant(dbusMenuItem{
			ID: id,
			Properties: map[string]dbus.Variant{
				"label":   dbus.MakeVariant(label),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
			Children: []dbus.Variant{},
		})
	}
	return dbusMenuItem{
		ID: 0,
		Properties: map[string]dbus.Variant{
			"children-display": dbus.MakeVariant("submenu"),
		},
		Children: []dbus.Variant{
			item(1, "Показать окно"),
			item(2, "Пауза"),
			item(3, "Продолжить"),
			item(4, "Выход"),
		},
	}
}

func (t *linuxTray) Activate(x, y int32) *dbus.Error {
	t.app.bridge.requestShow()
	return nil
}

func (t *linuxTray) SecondaryActivate(x, y int32) *dbus.Error {
	t.app.bridge.requestShow()
	return nil
}

func (t *linuxTray) ContextMenu(x, y int32) *dbus.Error { return nil }

func (t *linuxTray) Scroll(delta int32, orientation string) *dbus.Error { return nil }

func (t *linuxTray) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, dbusMenuItem, *dbus.Error) {
	return 1, t.menuLayout(), nil
}

func (t *linuxTray) GetGroupProperties(ids []int32, propertyNames []string) ([]menuPropertyEntry, *dbus.Error) {
	return []menuPropertyEntry{}, nil
}

func (t *linuxTray) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	return dbus.MakeVariant(""), nil
}

func (t *linuxTray) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (t *linuxTray) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

func (t *linuxTray) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	switch id {
	case 1:
		t.app.bridge.requestShow()
	case 2:
		go t.app.eng.do(Command{Cmd: "pause"})
	case 3:
		go t.app.eng.do(Command{Cmd: "resume"})
	case 4:
		go t.app.eng.do(Command{Cmd: "stop"})
	}
	return nil
}

// linuxNotify sends a desktop notification via org.freedesktop.Notifications.
// Errors are ignored: notifications are optional.
func linuxNotify(title, body string) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	obj := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	var id uint32
	call := obj.CallWithContext(ctx, "org.freedesktop.Notifications.Notify", 0,
		"Bloodthorn Presence", uint32(0), "dialog-information", title, body,
		[]string{}, map[string]dbus.Variant{}, int32(5000))
	if call.Err == nil {
		_ = call.Store(&id)
	}
}

// diagnoseLinuxDesktop returns diagnostic lines about GTK and the desktop.
func diagnoseLinuxDesktop() []string {
	lines := []string{}
	if err := gtkAvailable(); err != nil {
		lines = append(lines, "GTK3: недоступна ("+err.Error()+") — GUI не запустится, используйте --headless")
	} else {
		lines = append(lines, "GTK3: найдена (libgtk-3.so.0)")
	}
	if conn, err := dbus.SessionBus(); err != nil {
		lines = append(lines, "D-Bus сессия: недоступна (уведомления и трей работать не будут)")
	} else {
		lines = append(lines, "D-Bus сессия: доступна")
		has := false
		if call := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, watcherName); call.Err == nil {
			_ = call.Store(&has)
		}
		if has {
			lines = append(lines, "Трей: StatusNotifierWatcher найден")
		} else {
			lines = append(lines, "Трей: StatusNotifierWatcher не найден (иконка в трее не появится)")
		}
		notifyOwner := false
		if call := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, "org.freedesktop.Notifications"); call.Err == nil {
			_ = call.Store(&notifyOwner)
		}
		if notifyOwner {
			lines = append(lines, "Уведомления: сервис найден")
		} else {
			lines = append(lines, "Уведомления: сервис не найден")
		}
	}
	if display := getenvDefault("DISPLAY", ""); display != "" {
		lines = append(lines, "DISPLAY: "+display)
	} else if wayland := getenvDefault("WAYLAND_DISPLAY", ""); wayland != "" {
		lines = append(lines, "WAYLAND_DISPLAY: "+wayland)
	} else {
		lines = append(lines, "Графическое окружение: переменные DISPLAY/WAYLAND_DISPLAY не заданы")
	}
	return lines
}
