//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"slices"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"
	xdraw "golang.org/x/image/draw"

	"github.com/ekesti/etch/internal/os/driver"
)

const (
	notifyDest  = "org.freedesktop.Notifications"
	notifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyIface = "org.freedesktop.Notifications"

	notifyImageBox = 256
)

// notifyImageData matches the FreeDesktop Notifications "image-data" hint
// wire signature (iiibiiay).
type notifyImageData struct {
	Width         int32
	Height        int32
	Rowstride     int32
	HasAlpha      bool
	BitsPerSample int32
	Channels      int32
	Data          []byte
}

func encodeNotifyImage(raw []byte) (notifyImageData, bool) {
	if len(raw) == 0 {
		return notifyImageData{}, false
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return notifyImageData{}, false
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return notifyImageData{}, false
	}
	dstW, dstH := w, h
	if w > notifyImageBox || h > notifyImageBox {
		dstW, dstH = driver.FitIcon(w, h, notifyImageBox)
		if dstW <= 0 || dstH <= 0 {
			return notifyImageData{}, false
		}
	}
	rgba := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if dstW == w && dstH == h {
		xdraw.Copy(rgba, image.Point{}, src, b, xdraw.Src, nil)
	} else {
		xdraw.CatmullRom.Scale(rgba, rgba.Bounds(), src, b, xdraw.Src, nil)
	}
	return notifyImageData{
		Width:         int32(dstW),
		Height:        int32(dstH),
		Rowstride:     int32(rgba.Stride),
		HasAlpha:      true,
		BitsPerSample: 8,
		Channels:      4,
		Data:          rgba.Pix,
	}, true
}

// Notifications implements desktop notifications over org.freedesktop.Notifications.
type Notifications struct {
	bus       *Bus
	onClicked func(id string)

	mu         sync.Mutex
	subscribed bool
	byDBusID   map[uint32]string
	byAppID    map[string]uint32
}

// NewNotifications creates a Notifications manager.
func NewNotifications(bus *Bus, onClicked func(id string)) *Notifications {
	return &Notifications{
		bus:       bus,
		onClicked: onClicked,
		byDBusID:  map[uint32]string{},
		byAppID:   map[string]uint32{},
	}
}

// Supported reports whether a FreeDesktop notifications service is running or
// D-Bus-activatable on the session bus.
func (n *Notifications) Supported() bool {
	conn, err := n.bus.Session()
	if err != nil {
		return false
	}
	var hasOwner bool
	if err := conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, notifyDest).Store(&hasOwner); err == nil && hasOwner {
		return true
	}
	var activatable []string
	if err := conn.BusObject().Call("org.freedesktop.DBus.ListActivatableNames", 0).Store(&activatable); err == nil {
		return slices.Contains(activatable, notifyDest)
	}
	return false
}

// Show displays or replaces a desktop notification.
func (n *Notifications) Show(notif *driver.Notification) error {
	if notif == nil {
		return nil
	}
	conn, err := n.bus.Session()
	if err != nil {
		return fmt.Errorf("etch: notifications need a D-Bus session: %w", err)
	}
	n.ensureSubscribed()

	hints := map[string]dbus.Variant{}
	if entry := strings.TrimSuffix(DesktopEntryID(), ".desktop"); entry != "" {
		hints["desktop-entry"] = dbus.MakeVariant(entry)
	}
	if notif.Silent {
		hints["suppress-sound"] = dbus.MakeVariant(true)
	}
	rawImg := notif.Image
	if len(rawImg) == 0 && notif.Sender != nil && len(notif.Sender.Avatar) > 0 {
		rawImg = notif.Sender.Avatar
	}
	if len(rawImg) > 0 {
		if img, ok := encodeNotifyImage(rawImg); ok {
			hints["image-data"] = dbus.MakeVariant(img)
		}
	}
	title := notif.Title
	if title == "" && notif.Sender != nil {
		title = notif.Sender.Name
	}
	body := notif.Body
	if notif.Subtitle != "" {
		if body != "" {
			body = notif.Subtitle + "\n" + body
		} else {
			body = notif.Subtitle
		}
	}

	var replaceID uint32
	if notif.ID != "" {
		n.mu.Lock()
		replaceID = n.byAppID[notif.ID]
		n.mu.Unlock()
	}

	actions := []string{"default", "Open"}
	var dbusID uint32
	err = conn.Object(notifyDest, notifyPath).Call(
		notifyIface+".Notify", 0,
		n.bus.AppName(),
		replaceID,
		"",
		title,
		body,
		actions,
		hints,
		int32(-1),
	).Store(&dbusID)
	if err != nil {
		return err
	}

	if notif.ID != "" {
		n.mu.Lock()
		if prev, ok := n.byAppID[notif.ID]; ok && prev != dbusID {
			delete(n.byDBusID, prev)
		}
		n.byDBusID[dbusID] = notif.ID
		n.byAppID[notif.ID] = dbusID
		n.mu.Unlock()
	}
	return nil
}

// Remove closes the notification with id if active.
func (n *Notifications) Remove(id string) {
	n.mu.Lock()
	dbusID, ok := n.byAppID[id]
	if ok {
		delete(n.byAppID, id)
		delete(n.byDBusID, dbusID)
	}
	n.mu.Unlock()
	if !ok {
		return
	}
	if conn, err := n.bus.Session(); err == nil {
		_ = conn.Object(notifyDest, notifyPath).Call(notifyIface+".CloseNotification", 0, dbusID).Err
	}
}

// RemoveAll closes all active notifications tracked by this app.
func (n *Notifications) RemoveAll() {
	n.mu.Lock()
	ids := make([]string, 0, len(n.byAppID))
	for id := range n.byAppID {
		ids = append(ids, id)
	}
	n.mu.Unlock()
	for _, id := range ids {
		n.Remove(id)
	}
}

func (n *Notifications) ensureSubscribed() {
	n.mu.Lock()
	if n.subscribed {
		n.mu.Unlock()
		return
	}
	n.subscribed = true
	n.mu.Unlock()

	_, _ = n.bus.subscribeSession(signalFilter{
		Path:   notifyPath,
		Iface:  notifyIface,
		Member: "ActionInvoked",
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 1 {
			return
		}
		dbusID, ok := toUint32(sig.Body[0])
		if !ok {
			return
		}
		n.mu.Lock()
		id, found := n.byDBusID[dbusID]
		n.mu.Unlock()
		if found && n.onClicked != nil {
			n.onClicked(id)
		}
	})

	_, _ = n.bus.subscribeSession(signalFilter{
		Path:   notifyPath,
		Iface:  notifyIface,
		Member: "NotificationClosed",
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 1 {
			return
		}
		dbusID, ok := toUint32(sig.Body[0])
		if !ok {
			return
		}
		n.mu.Lock()
		if id, found := n.byDBusID[dbusID]; found {
			delete(n.byDBusID, dbusID)
			if n.byAppID[id] == dbusID {
				delete(n.byAppID, id)
			}
		}
		n.mu.Unlock()
	})

	_, _ = n.bus.subscribeSession(signalFilter{
		Path:   "/org/freedesktop/DBus",
		Iface:  "org.freedesktop.DBus",
		Member: "NameOwnerChanged",
		Arg0:   notifyDest,
	}, func(sig *dbus.Signal) {
		if len(sig.Body) < 3 {
			return
		}
		oldOwner, _ := sig.Body[1].(string)
		newOwner, _ := sig.Body[2].(string)
		if oldOwner == newOwner {
			return
		}
		n.mu.Lock()
		clear(n.byDBusID)
		clear(n.byAppID)
		n.mu.Unlock()
	})
}
