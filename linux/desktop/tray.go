package main

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

//go:embed icons/*.png
var iconFiles embed.FS

const (
	trayObjectPath = dbus.ObjectPath("/StatusNotifierItem")
	menuObjectPath = dbus.ObjectPath("/MenuBar")
	trayInterface  = "org.kde.StatusNotifierItem"
	menuInterface  = "com.canonical.dbusmenu"
)

// trayCallbacks is the window surface the tray menu drives.
type trayCallbacks struct {
	Show       func()
	Disconnect func()
	Quit       func()
	Logf       func(string, ...any)
}

// tray owns the StatusNotifierItem and its DBusMenu. Linux desktops show it in
// the panel; no GTK loop of its own is started, so it cannot fight Wails.
type tray struct {
	callbacks trayCallbacks
	conn      *dbus.Conn
	stop      chan struct{}
	stopOnce  sync.Once
}

func newTray(callbacks trayCallbacks) *tray {
	if callbacks.Logf == nil {
		callbacks.Logf = func(string, ...any) {}
	}
	return &tray{callbacks: callbacks, stop: make(chan struct{})}
}

// Start publishes the icon. A desktop without a StatusNotifier host (stock
// GNOME, for example) simply does not show it; the window still works.
func (t *tray) Start() {
	conn, err := dbus.SessionBus()
	if err != nil {
		t.callbacks.Logf("Tray unavailable: %v", err)
		return
	}

	pixmaps := loadPixmaps()
	menu := newTrayMenu(t.callbacks)

	item := &trayItem{callbacks: t.callbacks}
	if err := conn.Export(item, trayObjectPath, trayInterface); err != nil {
		t.callbacks.Logf("Tray unavailable: %v", err)
		_ = conn.Close()
		return
	}
	if err := conn.Export(menu, menuObjectPath, menuInterface); err != nil {
		t.callbacks.Logf("Tray unavailable: %v", err)
		_ = conn.Close()
		return
	}

	if _, err := prop.Export(conn, trayObjectPath, prop.Map{
		trayInterface: {
			"Category":            {Value: "ApplicationStatus", Emit: prop.EmitConst},
			"Id":                  {Value: "sharenet", Emit: prop.EmitConst},
			"Title":               {Value: "ShareNet", Emit: prop.EmitConst},
			"Status":              {Value: "Active", Emit: prop.EmitConst},
			"WindowId":            {Value: int32(0), Emit: prop.EmitConst},
			"IconName":            {Value: "sharenet", Emit: prop.EmitConst},
			"IconPixmap":          {Value: pixmaps, Emit: prop.EmitConst},
			"IconThemePath":       {Value: []string{}, Emit: prop.EmitConst},
			"OverlayIconName":     {Value: "", Emit: prop.EmitConst},
			"OverlayIconPixmap":   {Value: []pixmap{}, Emit: prop.EmitConst},
			"AttentionIconName":   {Value: "", Emit: prop.EmitConst},
			"AttentionIconPixmap": {Value: []pixmap{}, Emit: prop.EmitConst},
			"AttentionMovieName":  {Value: "", Emit: prop.EmitConst},
			"ToolTip": {Value: toolTip{
				IconName:   "sharenet",
				IconPixmap: pixmaps,
				Title:      "ShareNet",
				SubTitle:   "Phone VPN for this computer",
			}, Emit: prop.EmitConst},
			"ItemIsMenu": {Value: true, Emit: prop.EmitConst},
			"Menu":       {Value: menuObjectPath, Emit: prop.EmitConst},
		},
	}); err != nil {
		t.callbacks.Logf("Tray properties unavailable: %v", err)
		_ = conn.Close()
		return
	}

	if _, err := prop.Export(conn, menuObjectPath, prop.Map{
		menuInterface: {
			"Version":       {Value: uint32(3), Emit: prop.EmitConst},
			"TextDirection": {Value: "ltr", Emit: prop.EmitConst},
			"Status":        {Value: "normal", Emit: prop.EmitConst},
			"IconThemePath": {Value: []string{}, Emit: prop.EmitConst},
		},
	}); err != nil {
		t.callbacks.Logf("Tray menu properties unavailable: %v", err)
		_ = conn.Close()
		return
	}

	if err := conn.Export(
		introspect.NewIntrospectable(trayIntrospection()),
		trayObjectPath, "org.freedesktop.DBus.Introspectable",
	); err != nil {
		t.callbacks.Logf("Tray introspection unavailable: %v", err)
		_ = conn.Close()
		return
	}
	if err := conn.Export(
		introspect.NewIntrospectable(menuIntrospection()),
		menuObjectPath, "org.freedesktop.DBus.Introspectable",
	); err != nil {
		t.callbacks.Logf("Tray menu introspection unavailable: %v", err)
		_ = conn.Close()
		return
	}

	name := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.callbacks.Logf("Tray name unavailable: %v", err)
		_ = conn.Close()
		return
	}

	watcher := conn.Object(
		"org.kde.StatusNotifierWatcher",
		dbus.ObjectPath("/StatusNotifierWatcher"),
	)
	if call := watcher.Call(
		"org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, name,
	); call.Err != nil {
		// No host is normal on stock GNOME; keep the window working.
		t.callbacks.Logf("Tray host not available: %v", call.Err)
		_ = conn.Close()
		return
	}

	t.conn = conn
	go func() {
		<-t.stop
		_ = conn.Close()
	}()
}

// Stop removes the icon.
func (t *tray) Stop() {
	if t == nil {
		return
	}
	t.stopOnce.Do(func() {
		close(t.stop)
	})
}

// trayItem implements the callable StatusNotifierItem methods. The properties
// are exported separately by prop.Export.
type trayItem struct {
	callbacks trayCallbacks
}

// Activate is sent when the icon is clicked.
func (t *trayItem) Activate(x, y int32) *dbus.Error {
	if t.callbacks.Show != nil {
		go t.callbacks.Show()
	}
	return nil
}

// SecondaryActivate is sent on a middle click.
func (t *trayItem) SecondaryActivate(x, y int32) *dbus.Error {
	if t.callbacks.Show != nil {
		go t.callbacks.Show()
	}
	return nil
}

// ContextMenu is unused because Menu is exported as a DBusMenu.
func (t *trayItem) ContextMenu(x, y int32) *dbus.Error { return nil }

// Scroll is unused.
func (t *trayItem) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// ProvideXdgActivationToken is unused.
func (t *trayItem) ProvideXdgActivationToken(token string) *dbus.Error { return nil }

// trayMenu is a static DBusMenu tree.
type trayMenu struct {
	callbacks trayCallbacks
	items     map[int32]*trayMenuItem
	root      int32
	revision  uint32
}

type trayMenuItem struct {
	ID       int32
	Label    string
	Type     string
	Children []int32
	Click    func()
}

type layout struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type groupProperty struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

func newTrayMenu(callbacks trayCallbacks) *trayMenu {
	menu := &trayMenu{callbacks: callbacks, items: make(map[int32]*trayMenuItem), root: 0}
	menu.items[0] = &trayMenuItem{ID: 0, Children: []int32{1, 2, 3}}

	menu.items[1] = &trayMenuItem{ID: 1, Label: "Show ShareNet", Type: "standard"}
	menu.items[1].Click = func() {
		if callbacks.Show != nil {
			callbacks.Show()
		}
	}

	menu.items[2] = &trayMenuItem{ID: 2, Label: "Disconnect", Type: "standard"}
	menu.items[2].Click = func() {
		if callbacks.Disconnect != nil {
			callbacks.Disconnect()
		}
	}

	menu.items[3] = &trayMenuItem{ID: 3, Type: "separator"}

	menu.items[4] = &trayMenuItem{ID: 4, Label: "Quit ShareNet", Type: "standard"}
	menu.items[4].Click = func() {
		if callbacks.Quit != nil {
			callbacks.Quit()
		}
	}
	menu.items[0].Children = append(menu.items[0].Children, 4)
	return menu
}

func (m *trayMenu) GetLayout(parentID int32, depth int32, names []string) (uint32, layout, *dbus.Error) {
	item, ok := m.items[parentID]
	if !ok {
		return 0, layout{}, dbus.NewError("com.canonical.dbusmenu.Error.InvalidMenuId", nil)
	}
	return m.revision, m.buildLayout(item, depth, names), nil
}

func (m *trayMenu) buildLayout(item *trayMenuItem, depth int32, names []string) layout {
	result := layout{ID: item.ID, Props: menuProperties(item, names)}
	if depth == 0 {
		return result
	}
	for _, childID := range item.Children {
		child, ok := m.items[childID]
		if !ok {
			continue
		}
		result.Children = append(result.Children, dbus.MakeVariant(m.buildLayout(child, depth-1, names)))
	}
	return result
}

func (m *trayMenu) GetGroupProperties(ids []int32, names []string) ([]groupProperty, *dbus.Error) {
	if len(ids) == 0 {
		for id := range m.items {
			ids = append(ids, id)
		}
	}
	result := make([]groupProperty, 0, len(ids))
	for _, id := range ids {
		item, ok := m.items[id]
		if !ok {
			continue
		}
		result = append(result, groupProperty{ID: id, Props: menuProperties(item, names)})
	}
	return result, nil
}

func (m *trayMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	item, ok := m.items[id]
	if !ok {
		return dbus.Variant{}, dbus.NewError("com.canonical.dbusmenu.Error.InvalidMenuId", nil)
	}
	value, ok := menuProperties(item, []string{name})[name]
	if !ok {
		return dbus.Variant{}, dbus.NewError("com.canonical.dbusmenu.Error.InvalidProperty", nil)
	}
	return value, nil
}

func (m *trayMenu) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	item, ok := m.items[id]
	if !ok {
		return nil
	}
	if item.Click != nil {
		go item.Click()
	}
	return nil
}

func (m *trayMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, event := range events {
		if event.EventID != "clicked" {
			continue
		}
		if item, ok := m.items[event.ID]; ok && item.Click != nil {
			go item.Click()
		}
	}
	return nil, nil
}

func (m *trayMenu) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (m *trayMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return nil, nil, nil
}

func menuProperties(item *trayMenuItem, requested []string) map[string]dbus.Variant {
	all := map[string]dbus.Variant{}
	if item.Type == "separator" {
		all["type"] = dbus.MakeVariant("separator")
		all["visible"] = dbus.MakeVariant(true)
	} else {
		all["label"] = dbus.MakeVariant(item.Label)
		all["enabled"] = dbus.MakeVariant(true)
		all["visible"] = dbus.MakeVariant(true)
		all["type"] = dbus.MakeVariant("standard")
	}
	if len(item.Children) > 0 {
		all["children-display"] = dbus.MakeVariant("submenu")
	}
	if len(requested) == 0 {
		return all
	}
	result := make(map[string]dbus.Variant, len(requested))
	for _, name := range requested {
		if value, ok := all[name]; ok {
			result[name] = value
		}
	}
	return result
}

// pixmap is the (iiay) icon structure StatusNotifierItem expects: ARGB32 in
// network byte order.
type pixmap struct {
	Width  int32
	Height int32
	Data   []byte
}

// toolTip is the (sa(iiay)ss) tooltip structure.
type toolTip struct {
	IconName   string
	IconPixmap []pixmap
	Title      string
	SubTitle   string
}

func loadPixmaps() []pixmap {
	names, err := iconFiles.ReadDir("icons")
	if err != nil {
		return nil
	}
	sort.Slice(names, func(i, j int) bool { return names[i].Name() < names[j].Name() })

	result := make([]pixmap, 0, len(names))
	for _, entry := range names {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".png" {
			continue
		}
		raw, err := iconFiles.ReadFile("icons/" + entry.Name())
		if err != nil {
			continue
		}
		decoded, err := png.Decode(bytes.NewReader(raw))
		if err != nil {
			continue
		}
		if converted, ok := toPixmap(decoded); ok {
			result = append(result, converted)
		}
	}
	return result
}

func toPixmap(source image.Image) (pixmap, bool) {
	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width == 0 || height == 0 {
		return pixmap{}, false
	}
	data := make([]byte, width*height*4)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			r, g, b, a := source.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
			index := (y*width + x) * 4
			data[index+0] = byte(a >> 8)
			data[index+1] = byte(r >> 8)
			data[index+2] = byte(g >> 8)
			data[index+3] = byte(b >> 8)
		}
	}
	return pixmap{Width: int32(width), Height: int32(height), Data: data}, true
}

func trayIntrospection() *introspect.Node {
	return &introspect.Node{
		Name: string(trayObjectPath),
		Interfaces: []introspect.Interface{
			{
				Name: trayInterface,
				Methods: []introspect.Method{
					{Name: "ContextMenu", Args: []introspect.Arg{{Type: "i"}, {Type: "i"}}},
					{Name: "Activate", Args: []introspect.Arg{{Type: "i"}, {Type: "i"}}},
					{Name: "SecondaryActivate", Args: []introspect.Arg{{Type: "i"}, {Type: "i"}}},
					{Name: "Scroll", Args: []introspect.Arg{{Type: "i"}, {Type: "s"}}},
					{Name: "ProvideXdgActivationToken", Args: []introspect.Arg{{Type: "s"}}},
				},
				Signals: []introspect.Signal{
					{Name: "NewTitle"}, {Name: "NewIcon"}, {Name: "NewAttentionIcon"},
					{Name: "NewOverlayIcon"}, {Name: "NewToolTip"}, {Name: "NewStatus", Args: []introspect.Arg{{Type: "s"}}},
				},
				Properties: []introspect.Property{
					{Name: "Category", Type: "s", Access: "read"},
					{Name: "Id", Type: "s", Access: "read"},
					{Name: "Title", Type: "s", Access: "read"},
					{Name: "Status", Type: "s", Access: "read"},
					{Name: "WindowId", Type: "i", Access: "read"},
					{Name: "IconName", Type: "s", Access: "read"},
					{Name: "IconPixmap", Type: "a(iiay)", Access: "read"},
					{Name: "OverlayIconName", Type: "s", Access: "read"},
					{Name: "OverlayIconPixmap", Type: "a(iiay)", Access: "read"},
					{Name: "AttentionIconName", Type: "s", Access: "read"},
					{Name: "AttentionIconPixmap", Type: "a(iiay)", Access: "read"},
					{Name: "AttentionMovieName", Type: "s", Access: "read"},
					{Name: "ToolTip", Type: "(sa(iiay)ss)", Access: "read"},
					{Name: "ItemIsMenu", Type: "b", Access: "read"},
					{Name: "Menu", Type: "o", Access: "read"},
				},
			},
			prop.IntrospectData,
			introspect.IntrospectData,
		},
	}
}

func menuIntrospection() *introspect.Node {
	return &introspect.Node{
		Name: string(menuObjectPath),
		Interfaces: []introspect.Interface{
			{
				Name: menuInterface,
				Methods: []introspect.Method{
					{Name: "GetLayout", Args: []introspect.Arg{
						{Type: "i"}, {Type: "i"}, {Type: "as"}, {Type: "u"}, {Type: "(ia{sv}av)"},
					}},
					{Name: "GetGroupProperties", Args: []introspect.Arg{
						{Type: "ai"}, {Type: "as"}, {Type: "a(ia{sv})"},
					}},
					{Name: "GetProperty", Args: []introspect.Arg{
						{Type: "i"}, {Type: "s"}, {Type: "v"},
					}},
					{Name: "Event", Args: []introspect.Arg{
						{Type: "i"}, {Type: "s"}, {Type: "v"}, {Type: "u"},
					}},
					{Name: "EventGroup", Args: []introspect.Arg{
						{Type: "a(isvu)"}, {Type: "ai"},
					}},
					{Name: "AboutToShow", Args: []introspect.Arg{{Type: "i"}, {Type: "b"}}},
					{Name: "AboutToShowGroup", Args: []introspect.Arg{{Type: "ai"}, {Type: "ai"}, {Type: "ai"}}},
				},
				Signals: []introspect.Signal{
					{Name: "ItemsPropertiesUpdated"},
					{Name: "LayoutUpdated", Args: []introspect.Arg{{Type: "u"}, {Type: "i"}}},
				},
				Properties: []introspect.Property{
					{Name: "Version", Type: "u", Access: "read"},
					{Name: "TextDirection", Type: "s", Access: "read"},
					{Name: "Status", Type: "s", Access: "read"},
					{Name: "IconThemePath", Type: "as", Access: "read"},
				},
			},
			prop.IntrospectData,
			introspect.IntrospectData,
		},
	}
}
