package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"golang.org/x/sys/windows/registry"
)

var (
	dwmapi             = syscall.NewLazyDLL("dwmapi.dll")
	shcore             = syscall.NewLazyDLL("shcore.dll")
	gdi32              = syscall.NewLazyDLL("gdi32.dll")
	procSetAttribute   = dwmapi.NewProc("DwmSetWindowAttribute")
	procExtendFrame    = dwmapi.NewProc("DwmExtendFrameIntoClientArea")
	procDPIOfMonitor   = shcore.NewProc("GetDpiForMonitor")
	procStockObject    = gdi32.NewProc("GetStockObject")
	procMonitorAt      = user32.NewProc("MonitorFromPoint")
	procMonitorInfo    = user32.NewProc("GetMonitorInfoW")
	procDPIOfWindow    = user32.NewProc("GetDpiForWindow")
	procIsMinimized    = user32.NewProc("IsIconic")
	procAllowSetActive = user32.NewProc("AllowSetForegroundWindow")
)

const (
	viewClass = "SeamWindow"

	msgView  = wmApp + iota // there is a new state to show
	msgReady                // the page can show it
)

//go:embed view.html
var viewPage string

// view is the window's side of a panel. It gets a state per line on its input
// and writes what the person chose to its output, until either end is closed.
type view struct {
	hwnd uintptr
	web  *edge.Chromium
	mica bool

	mu     sync.Mutex
	latest []byte
	ready  atomic.Bool
	shown  bool
	front  int // the last request to come to the front that was followed
}

var theView view

// showView returns when the window is closed. It ends the process if the window
// cannot be shown, which the panel notices.
func showView() {
	v := &theView
	giveUp := func(err error) {
		log.Printf("window: %v", err)
		os.Exit(1)
	}
	if err := v.create(); err != nil {
		giveUp(err)
	}
	go v.read()
	// The first time, the browser engine sets itself up, which takes a while. If
	// it cannot, it does not always say so.
	const longEnough = 20 * time.Second
	time.AfterFunc(longEnough, func() {
		if !v.ready.Load() {
			giveUp(fmt.Errorf("not ready after %v", longEnough))
		}
	})

	cache, err := os.UserCacheDir()
	if err != nil {
		giveUp(err)
	}
	data := filepath.Join(cache, "Seam", "WebView2")
	if err := os.MkdirAll(data, 0o755); err != nil {
		giveUp(err)
	}
	web := edge.NewChromium()
	web.SetErrorCallback(giveUp)
	web.DataPath = data
	web.MessageCallback = v.chosen
	web.ProcessFailedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2ProcessFailedEventArgs) {
		giveUp(fmt.Errorf("the browser engine stopped"))
	}
	web.Embed(v.hwnd)
	v.web = web
	if s, err := web.GetSettings(); err != nil {
		giveUp(err)
	} else {
		// A window of a program, not a web page.
		s.PutAreDevToolsEnabled(false)
		s.PutAreDefaultContextMenusEnabled(false)
		s.PutIsStatusBarEnabled(false)
		s.PutIsZoomControlEnabled(false)
		s.PutIsBuiltInErrorPageEnabled(false)
		if s3 := s.GetICoreWebView2Settings3(); s3 != nil {
			s3.PutAreBrowserAcceleratorKeysEnabled(false)
		}
	}
	web.AllowExternalDrag(false) // a file dropped on it would open
	if c := web.GetController().GetICoreWebView2Controller3(); c != nil {
		c.PutShouldDetectMonitorScaleChanges(true)
	}
	if v.mica {
		web.SetBackgroundColour(0, 0, 0, 0)
	}
	web.Resize()
	web.NavigateToString(viewPage)
	runMessages()
}

func (v *view) create() error {
	const overlapped, byDefault = 0xCF0000, 0
	black, _, _ := procStockObject.Call(4) // where it is black, Mica shows
	wc := windowClass{proc: syscall.NewCallback(viewMessage), instance: instance(), name: wide(viewClass), background: black,
		icon: loadIcon("APP", metric(11)), smallIcon: loadIcon("APP", metric(49))}
	const arrow = 32512
	wc.cursor, _, _ = user32.NewProc("LoadCursorW").Call(0, arrow)
	wc.size = uint32(unsafe.Sizeof(wc))
	if r, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return err
	}
	x, y, w, h := place(600, 760)
	hwnd, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide(viewClass))), uintptr(unsafe.Pointer(wide("Seam"))),
		overlapped, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, instance(), byDefault)
	if hwnd == 0 {
		return err
	}
	v.hwnd = hwnd

	// Windows 11 lets the desktop picture shine through a little.
	const backdrop, mica = 38, 2
	all := [4]int32{-1, -1, -1, -1}
	if v.attribute(backdrop, mica) {
		r, _, _ := procExtendFrame.Call(hwnd, uintptr(unsafe.Pointer(&all)))
		v.mica = r == 0
	}
	v.colors()
	return nil
}

// place centers a window of that size, in units of 1/96 inch, on the screen that
// the pointer is on.
func place(width, height int32) (x, y, w, h int32) {
	at := cursor()
	const nearest = 2
	monitor, _, _ := procMonitorAt.Call(uintptr(uint32(at.x))|uintptr(uint32(at.y))<<32, nearest)
	info := struct {
		size       uint32
		full, work rect
		flags      uint32
	}{}
	info.size = uint32(unsafe.Sizeof(info))
	procMonitorInfo.Call(monitor, uintptr(unsafe.Pointer(&info)))
	dpi, same := uint32(96), uint32(0)
	procDPIOfMonitor.Call(monitor, 0, uintptr(unsafe.Pointer(&dpi)), uintptr(unsafe.Pointer(&same)))
	room := info.work
	w = min(width*int32(dpi)/96, room.right-room.left)
	h = min(height*int32(dpi)/96, room.bottom-room.top)
	return room.left + (room.right-room.left-w)/2, room.top + (room.bottom-room.top-h)/2, w, h
}

func (v *view) attribute(what uintptr, value uint32) bool {
	r, _, _ := procSetAttribute.Call(v.hwnd, what, uintptr(unsafe.Pointer(&value)), 4)
	return r == 0
}

// look is what the page cannot find out by itself.
type look struct {
	Mica        bool   `json:"mica"`
	AccentLight string `json:"accentLight"` // the accent color for the light theme
	AccentDark  string `json:"accentDark"`
}

// colors makes the title bar follow the theme and returns the person's colors.
func (v *view) colors() look {
	const dark = 20
	v.attribute(dark, uint32(1-oneIf(lightTheme())))
	l := look{Mica: v.mica}
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Accent`, registry.QUERY_VALUE)
	if err != nil {
		return l
	}
	defer k.Close()
	// Eight shades from light to dark, four bytes each.
	if p, _, err := k.GetBinaryValue("AccentPalette"); err == nil && len(p) >= 32 {
		shade := func(i int) string { return fmt.Sprintf("#%02x%02x%02x", p[4*i], p[4*i+1], p[4*i+2]) }
		l.AccentDark, l.AccentLight = shade(1), shade(4)
	}
	return l
}

func lightTheme() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer k.Close()
	light, _, err := k.GetIntegerValue("AppsUseLightTheme")
	return err != nil || light != 0
}

// read runs until Seam itself quits.
func (v *view) read() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		v.mu.Lock()
		v.latest = append([]byte(nil), in.Bytes()...)
		v.mu.Unlock()
		post(v.hwnd, msgView, 0, 0)
	}
	post(v.hwnd, wmClose, 0, 0)
}

// chosen passes on what the page says.
func (v *view) chosen(message string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
	var c choice
	if json.Unmarshal([]byte(message), &c) != nil {
		return
	}
	if c.Do == "ready" {
		post(v.hwnd, msgReady, 0, 0)
	}
	fmt.Println(message)
}

func (v *view) call(function string, json []byte) {
	v.web.Eval(function + "(" + string(json) + ")")
}

func (v *view) update() {
	v.mu.Lock()
	state := v.latest
	v.mu.Unlock()
	if !v.ready.Load() || state == nil {
		return
	}
	v.call("show", state)
	var s struct{ Front int }
	if json.Unmarshal(state, &s) == nil && s.Front != v.front {
		v.front = s.Front
		v.show()
	}
}

func (v *view) show() {
	const normal, restore = 1, 9
	how := uintptr(normal)
	if r, _, _ := procIsMinimized.Call(v.hwnd); r != 0 {
		how = restore
	}
	procShowWindow.Call(v.hwnd, how)
	if !v.shown {
		v.shown = true
		// Made in a window that was hidden, the page would stay blank.
		// https://github.com/MicrosoftEdge/WebView2Feedback/issues/1077
		v.web.Hide()
		v.web.Show()
	}
	// Windows may refuse to make it the active window, when nobody clicked
	// anything. This way it can at least be seen.
	const topmost, notTopmost, noSizeNoMove = ^uintptr(0), ^uintptr(1), 0x3
	procSetWindowPos.Call(v.hwnd, topmost, 0, 0, 0, 0, noSizeNoMove)
	procSetWindowPos.Call(v.hwnd, notTopmost, 0, 0, 0, 0, noSizeNoMove)
	procSetForeground.Call(v.hwnd)
}

func (v *view) recolor() {
	l, _ := json.Marshal(v.colors())
	v.call("look", l)
}

func viewMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	v := &theView
	switch msg {
	case wmMinMax:
		dpi, _, _ := procDPIOfWindow.Call(hwnd)
		limits := (*[5]point)(pointer(lParam))
		limits[3] = point{int32(400 * dpi / 96), int32(360 * dpi / 96)}
		return 0
	case wmDPI:
		r := (*rect)(pointer(lParam))
		const noZOrder, noActivate = 0x4, 0x10
		procSetWindowPos.Call(hwnd, 0, uintptr(r.left), uintptr(r.top), uintptr(r.right-r.left), uintptr(r.bottom-r.top), noZOrder|noActivate)
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	if v.web == nil {
		return passOn(hwnd, msg, wParam, lParam)
	}
	switch msg {
	case wmSize:
		const minimized = 1
		if wParam != minimized {
			v.web.Resize()
		}
	case wmMove:
		v.web.NotifyParentWindowPositionChanged()
	case wmSetFocus:
		v.web.Focus()
	case msgReady:
		v.ready.Store(true)
		v.recolor()
		v.update()
	case msgView:
		v.update()
	case wmSettings, wmColors:
		if v.ready.Load() {
			v.recolor()
		}
	default:
		return passOn(hwnd, msg, wParam, lParam)
	}
	return 0
}

// pointer is for messages that carry one.
func pointer(lParam uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&lParam)) }
