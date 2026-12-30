package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"seam/internal/core"
	"seam/internal/engine"
)

var (
	hid               = syscall.NewLazyDLL("hid.dll")
	procProductString = hid.NewProc("HidD_GetProductString")
	procEnumMonitors  = user32.NewProc("EnumDisplayMonitors")
	procRawInputList  = user32.NewProc("GetRawInputDeviceList")
	procRawInputInfo  = user32.NewProc("GetRawInputDeviceInfoW")
)

// windows is this PC.
type windows struct {
	*watcher
	injector
	name string
}

func newPlatform() *windows {
	name, err := os.Hostname()
	if err != nil {
		name = "PC"
	}
	return &windows{watcher: &watch, name: name}
}

func (w *windows) Name() string { return w.name }

func (w *windows) Enter() {
	w.Show()
	w.injector.Enter()
}

func (w *windows) Leave() { w.Hide() }

type rect struct{ left, top, right, bottom int32 }

var (
	monitorsMu    sync.Mutex
	monitors      []core.Rect
	monitorsFound = syscall.NewCallback(func(_, _ uintptr, r *rect, _ uintptr) uintptr {
		monitors = append(monitors, core.Rect{
			X: float64(r.left), Y: float64(r.top), W: float64(r.right - r.left), H: float64(r.bottom - r.top)})
		return 1
	})
)

func (*windows) Displays() []core.Rect {
	monitorsMu.Lock()
	defer monitorsMu.Unlock()
	monitors = nil
	procEnumMonitors.Call(0, 0, monitorsFound, 0)
	return monitors
}

// Devices lists the mice. Hooks do not say which keyboard a key was pressed on,
// so on a PC all keyboards go where the pointer is.
func (*windows) Devices() []engine.Device {
	type item struct {
		handle uintptr
		kind   uint32
	}
	var n uint32
	procRawInputList.Call(0, uintptr(unsafe.Pointer(&n)), unsafe.Sizeof(item{}))
	items := make([]item, n+4) // some more, in case one is plugged in right now
	n = uint32(len(items))
	r, _, _ := procRawInputList.Call(uintptr(unsafe.Pointer(&items[0])), uintptr(unsafe.Pointer(&n)), unsafe.Sizeof(items[0]))
	if int32(r) < 0 {
		return nil
	}
	var list []engine.Device
	for _, i := range items[:r] {
		const mouse = 0
		if i.kind != mouse {
			continue
		}
		d := mouseOf(i.handle)
		if d.ID != "" && !slices.ContainsFunc(list, func(o engine.Device) bool { return o.ID == d.ID }) {
			list = append(list, d)
		}
	}
	return list
}

func mouseID(handle uintptr) string { return mouseOf(handle).ID }

var (
	miceMu sync.Mutex
	mice   = map[uintptr]engine.Device{}
)

// mouseOf describes a mouse. The result is empty for input made by programs.
func mouseOf(handle uintptr) engine.Device {
	if handle == 0 {
		return engine.Device{}
	}
	miceMu.Lock()
	defer miceMu.Unlock()
	d, ok := mice[handle]
	if !ok {
		const deviceName = 0x20000007
		buf := make([]uint16, 512)
		n := uint32(len(buf))
		r, _, _ := procRawInputInfo.Call(handle, deviceName, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)))
		if int32(r) > 0 {
			path := syscall.UTF16ToString(buf)
			d = describeMouse(path, productName(path))
		}
		mice[handle] = d
	}
	return d
}

var modelInPath = regexp.MustCompile(`(?i)vid[_&]([0-9a-f]{4,8})[_&]pid[_&]([0-9a-f]{4})`)

// describeMouse gives a mouse an id that survives plugging it in elsewhere. Two
// of the same model count as one. path looks like
// \\?\HID#VID_046D&PID_C52B&MI_01#8&1f6e#{378de44c-...}.
func describeMouse(path, product string) engine.Device {
	if strings.Contains(path, "RDP_MOU") {
		return engine.Device{} // always there, only used by Remote Desktop
	}
	d := engine.Device{Name: product, Kind: "mouse"}
	if d.Name == "" {
		d.Name = "Mouse"
	}
	if m := modelInPath.FindStringSubmatch(path); m != nil {
		vendor := m[1][len(m[1])-4:] // Bluetooth puts the kind of number in front
		d.ID = strings.ToLower(fmt.Sprintf("%s:%s:", vendor, m[2])) + d.Name
	} else {
		d.ID = strings.TrimPrefix(path, `\\?\`)
		if i := strings.LastIndex(d.ID, "#{"); i > 0 { // the kind of device, the same for all mice
			d.ID = d.ID[:i]
		}
	}
	return d
}

func productName(path string) string {
	const shareReadWrite, openExisting = 3, 3
	h, err := syscall.CreateFile(wide(path), 0, shareReadWrite, nil, openExisting, 0, 0)
	if err != nil {
		return ""
	}
	defer syscall.CloseHandle(h)
	buf := make([]uint16, 127)
	if r, _, _ := procProductString.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2)); r&0xFF == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func oneIf(b bool) uintptr {
	if b {
		return 1
	}
	return 0
}
