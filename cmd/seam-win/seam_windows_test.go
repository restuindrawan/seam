package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"seam/internal/core"
	"seam/internal/engine"
	"seam/internal/link"
)

// These tests use the real pointer, keyboard and clipboard of the machine they
// run on, so they only run when asked to, as on GitHub's test machines.
func needsDesktop(t *testing.T) {
	if os.Getenv("SEAM_TEST_DESKTOP") == "" {
		t.Skip("SEAM_TEST_DESKTOP is not set")
	}
}

var procAsyncKeyState = user32.NewProc("GetAsyncKeyState")

func isDown(vk uintptr) bool {
	r, _, _ := procAsyncKeyState.Call(vk)
	return r&0x8000 != 0
}

// hidden reports whether the pointer has no shape.
func hidden() bool {
	var info struct {
		size, flags uint32
		cursor      uintptr
		at          point
	}
	info.size = uint32(unsafe.Sizeof(info))
	user32.NewProc("GetCursorInfo").Call(uintptr(unsafe.Pointer(&info)))
	return info.cursor == 0
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("waited in vain: %s", what)
}

func TestDescribeMouse(t *testing.T) {
	for path, want := range map[string]engine.Device{
		`\\?\HID#VID_046D&PID_C52B&MI_01&Col01#8&1f6e&0&0000#{378de44c-56ef-11d1-bc8c-00a0c91405dd}`:                                            {ID: "046d:c52b:X", Name: "X", Kind: "mouse"},
		`\\?\HID#{00001812-0000-1000-8000-00805f9b34fb}_Dev_VID&02046d_PID&b023_REV&0014_d1#9&2a&0&0000#{378de44c-56ef-11d1-bc8c-00a0c91405dd}`: {ID: "046d:b023:X", Name: "X", Kind: "mouse"},
		`\\?\HID#{00001124-0000-1000-8000-00805f9b34fb}_VID&0002046d_PID&b00d#9&2a&0&0000#{378de44c-56ef-11d1-bc8c-00a0c91405dd}`:               {ID: "046d:b00d:X", Name: "X", Kind: "mouse"},
		`\\?\ACPI#PNP0F13#4&2f&0#{378de44c-56ef-11d1-bc8c-00a0c91405dd}`:                                                                        {ID: `ACPI#PNP0F13#4&2f&0`, Name: "X", Kind: "mouse"},
		`\\?\HID#{da0a7802-e377-4aac-8e77-0558eb1073f8}#1&2d&0&0000#{378de44c-56ef-11d1-bc8c-00a0c91405dd}`:                                     {ID: `HID#{da0a7802-e377-4aac-8e77-0558eb1073f8}#1&2d&0&0000`, Name: "X", Kind: "mouse"},
		`\\?\ROOT#RDP_MOU#0000#{378de44c-56ef-11d1-bc8c-00a0c91405dd}`:                                                                          {},
	} {
		if got := describeMouse(path, "X"); got != want {
			t.Errorf("%s: got %+v, want %+v", path, got, want)
		}
	}
}

func TestScanCode(t *testing.T) {
	for k, want := range map[keyHookInfo]int{
		{vk: 0x41, scan: 0x1E}:                           0x1E,
		{vk: vkLeft, scan: 0x4B, flags: extendedKey}:     0xE04B,
		{vk: vkRShift, scan: 0x36, flags: extendedKey}:   0x36,
		{vk: vkNumLock, scan: 0x45, flags: extendedKey}:  0x45,
		{vk: vkPause, scan: 0x45}:                        0xE11D,
		{vk: vkRControl, scan: 0x1D, flags: extendedKey}: 0xE01D,
	} {
		if got := scanCode(&k); got != want {
			t.Errorf("%+v: got %#x, want %#x", k, got, want)
		}
	}
}

func TestDesktop(t *testing.T) {
	needsDesktop(t)
	pc := newPlatform()
	t.Logf("displays %v, mice %+v", pc.Displays(), pc.Devices())
	if d := pc.Displays(); len(d) == 0 || d[0].W < 100 {
		t.Fatalf("displays: %v", d)
	}
	b := core.Bounds(pc.Displays())
	for _, want := range []point{{0, 0}, {300, 200}, {int32(b.W) - 1, int32(b.H) - 1}} {
		pc.Move(int32((float64(want.x)+0.5)*65536/b.W), int32((float64(want.y)+0.5)*65536/b.H))
		if got := cursor(); got != want {
			t.Errorf("moved to %v, pointer is at %v", want, got)
		}
	}
	pc.Key(0x2A, true)
	if !isDown(0xA0) {
		t.Error("Shift was not pressed")
	}
	pc.Key(0x2A, false)
	if isDown(0xA0) {
		t.Error("Shift was not released")
	}
	pc.Enter()
	pc.Restore()
}

// TestHost plays this PC's own mouse and keyboard and checks what goes to the Mac.
func TestHost(t *testing.T) {
	needsDesktop(t)
	var mu sync.Mutex
	var sent []link.Msg
	take := func() []link.Msg {
		time.Sleep(100 * time.Millisecond)
		mu.Lock()
		defer mu.Unlock()
		defer func() { sent = nil }()
		return sent
	}
	w := &watch
	if err := w.start(); err != nil {
		t.Fatal(err)
	}
	pc := newPlatform()
	w.sw = core.New(w, core.Left, func() {})
	w.shared = func(string) bool { return true }
	w.injected.Store(true)
	w.sw.SetDisplays(pc.Displays())
	w.sw.Attach(func(m link.Msg) { mu.Lock(); sent = append(sent, m); mu.Unlock() })
	w.sw.SetThereScreen(1720, 1440)
	w.sw.SetHosting(true)
	w.Host(true)
	time.Sleep(200 * time.Millisecond)
	if w.mouseHook == 0 || w.keyHook == 0 {
		t.Fatal("no hooks")
	}
	nudge := func(dx, dy int32) { sendMouse(mouseMove, 0, dx, dy); time.Sleep(5 * time.Millisecond) }
	middle := point{metric(0) / 2, metric(1) / 2}

	procSetCursorPos.Call(100, 300)
	for i := 0; i < 100 && !w.sw.Away(); i++ {
		nudge(-8, 0)
	}
	if !w.sw.Away() {
		t.Fatalf("never crossed, pointer at %v", cursor())
	}
	got := take()
	t.Logf("crossing sent %v", got)
	if len(got) < 2 || got[0].Type != link.Enter || got[1].Type != link.Move || got[1].A < 65000 {
		t.Errorf("crossing sent %v", got)
	}
	if c := cursor(); c != middle {
		t.Errorf("pointer waits at %v, not %v", c, middle)
	}
	if !hidden() {
		t.Error("the pointer is still visible")
	}

	// A new screen size moves the pointer out from under the window hiding it.
	// Whether it then shows depends on what is there, so that is only noted.
	procSetCursorPos.Call(50, 50)
	time.Sleep(200 * time.Millisecond)
	t.Logf("moved away from the middle, hidden %v", hidden())
	procSendMessage.Call(w.hwnd, wmDisplay, 32, 0)
	eventually(t, "the pointer waits in the middle again", func() bool { return cursor() == middle && hidden() })
	take()

	w.device = "stale"
	for range 10 {
		nudge(-10, 6)
	}
	got = take()
	t.Logf("moving sent %v", got)
	if len(got) != 10 {
		t.Errorf("10 movements sent %d messages", len(got))
	}
	for i := 1; i < len(got); i++ {
		if got[i].A >= got[i-1].A || got[i].B <= got[i-1].B || got[i-1].A-got[i].A > 65536/10 {
			t.Errorf("went from %v to %v", got[i-1], got[i])
		}
	}
	if c := cursor(); c != middle {
		t.Errorf("pointer wandered to %v", c)
	}
	// If this fails, mice cannot be told apart while the pointer is on the Mac.
	if w.device == "stale" {
		t.Error("no raw input for movements that the hook kept")
	}

	pc.Key(0x1E, true)
	time.Sleep(20 * time.Millisecond)
	if isDown('A') {
		t.Error("a key for the Mac was also pressed here")
	}
	pc.Key(0x1E, false)
	pc.Key(0xE04B, true)
	pc.Key(0xE04B, false)
	pc.Button(1, true)
	pc.Button(1, false)
	pc.Wheel(0, -240)
	pc.Wheel(120, 0)
	want := []link.Msg{
		{Type: link.Key, A: 0x1E, B: 1}, {Type: link.Key, A: 0x1E}, {Type: link.Key, A: 0xE04B, B: 1}, {Type: link.Key, A: 0xE04B},
		{Type: link.Button, A: 1, B: 1}, {Type: link.Button, A: 1}, {Type: link.Wheel, B: -240}, {Type: link.Wheel, A: 120},
	}
	got = take()
	if len(got) != len(want) {
		t.Fatalf("sent %v, want %v", got, want)
	}
	for i := range want {
		if got[i].Type != want[i].Type || got[i].A != want[i].A || got[i].B != want[i].B {
			t.Errorf("sent %v, want %v", got[i], want[i])
		}
	}

	for i := 0; i < 200 && w.sw.Away(); i++ {
		nudge(20, 0)
	}
	time.Sleep(50 * time.Millisecond)
	if c := cursor(); w.sw.Away() || c.x > 200 {
		t.Errorf("came back to %v, away %v", c, w.sw.Away())
	}
	take()

	// The shortcut, both ways, without leaving anything pressed.
	press := func(scans ...int32) {
		for _, s := range scans {
			pc.Key(s, true)
		}
		for _, s := range scans {
			pc.Key(s, false)
		}
		time.Sleep(100 * time.Millisecond)
	}
	press(0x1D, 0x38, 0xE05B, 0xE04B)
	if !w.sw.Away() {
		t.Error("the shortcut did not go to the Mac")
	}
	press(0x1D, 0x38, 0xE05B, 0xE04D)
	if w.sw.Away() {
		t.Error("the shortcut did not come back")
	}
	for _, vk := range []uintptr{vkLControl, vkLeftAlt, vkLeftWin, vkLeft, vkRight} {
		if isDown(vk) {
			t.Errorf("key %#x is stuck", vk)
		}
	}

	// Without the test setting, input made by programs is left alone.
	w.injected.Store(false)
	take()
	procSetCursorPos.Call(20, 300)
	for range 20 {
		nudge(-8, 0)
	}
	if w.sw.Away() {
		t.Error("a program's input crossed")
	}
	w.Host(false)
	time.Sleep(100 * time.Millisecond)
	if w.mouseHook != 0 || w.keyHook != 0 {
		t.Error("still watching")
	}
}

func TestClipboard(t *testing.T) {
	needsDesktop(t)
	cb := newClipboard()
	img := image.NewNRGBA(image.Rect(0, 0, 40, 30))
	for i := range img.Pix {
		img.Pix[i] = 0xFF
	}
	img.Set(3, 4, color.NRGBA{200, 10, 20, 255})
	var pic bytes.Buffer
	png.Encode(&pic, img)
	for _, c := range []link.Clip{
		{Kind: link.ClipText, Data: []byte("Héllo\nこんにちは 👋")},
		{Kind: link.ClipPNG, Data: pic.Bytes()},
	} {
		before := cb.Count()
		if err := cb.Write(c); err != nil {
			t.Fatal(err)
		}
		if cb.Count() == before {
			t.Error("the count did not change")
		}
		got, ok, err := cb.Read()
		if !ok || err != nil || got.Kind != c.Kind || !bytes.Equal(got.Data, c.Data) {
			t.Errorf("wrote %d bytes of kind %d, read %d of %d, %v %v", len(c.Data), c.Kind, len(got.Data), got.Kind, ok, err)
		}
	}
}

func TestStartup(t *testing.T) {
	needsDesktop(t)
	for _, on := range []bool{true, false} {
		if err := startWithWindows(on); err != nil {
			t.Fatal(err)
		}
		if startsWithWindows() != on {
			t.Errorf("set to %v, but it is not", on)
		}
	}
}

// app is the finished program with settings of its own, and a simulated Mac.
type app struct {
	*testing.T
	exe, dir string
	env      []string
	token    syscall.Token // to run with, if not that of the test
	cmd      *exec.Cmd
	exited   chan error
	mac      safeBuffer // what the Mac prints
	say      func(string)
	ui       ui
}

const macName = "Test Mac mini"

func startApp(t *testing.T, prepare func(*app)) *app {
	needsDesktop(t)
	a := &app{T: t, exe: os.Getenv("SEAM_EXE"), exited: make(chan error, 1)}
	if a.exe == "" {
		t.Skip("SEAM_EXE is not set")
	}
	a.dir, _ = os.MkdirTemp("", "seam") // the browser engine holds on to files too long for t.TempDir
	a.env = append(os.Environ(), "APPDATA="+a.dir, "LOCALAPPDATA="+a.dir)
	if prepare != nil {
		os.MkdirAll(filepath.Join(a.dir, "Seam"), 0o755)
		prepare(a)
	}
	os.MkdirAll(filepath.Join(a.dir, "Seam"), 0o755)
	cfg, _ := json.Marshal(map[string]any{"port": 47811, "mac_address": "127.0.0.1"})
	os.WriteFile(a.config(), cfg, 0o644)
	a.ui.start(t)
	a.cmd = a.run()
	if err := a.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { a.exited <- a.cmd.Wait() }()
	t.Cleanup(func() {
		a.cmd.Process.Kill()
		b, _ := os.ReadFile(filepath.Join(a.dir, "Seam", "seam.log"))
		t.Logf("PC:\n%s\nMac:\n%s", b, a.mac.String())
	})
	return a
}

func (a *app) config() string { return filepath.Join(a.dir, "Seam", "config.json") }
func (a *app) run(args ...string) *exec.Cmd {
	c := exec.Command(a.exe, args...)
	c.Env = a.env
	c.SysProcAttr = &syscall.SysProcAttr{Token: a.token}
	return c
}

func (a *app) saved(what string) bool {
	b, _ := os.ReadFile(a.config())
	return strings.Contains(string(b), what)
}

func (a *app) startMac() {
	a.Helper()
	mac := exec.Command(os.Getenv("SEAM_SIM"), "-as", "mac", "-dir", a.TempDir(), "-port", "47811", "-name", macName)
	in, _ := mac.StdinPipe()
	mac.Stdout, mac.Stderr = &a.mac, &a.mac
	if err := mac.Start(); err != nil {
		a.Fatal(err)
	}
	a.Cleanup(func() { mac.Process.Kill(); mac.Wait() })
	a.say = func(s string) { io.WriteString(in, s+"\n") }
}

// macSays waits until the last line the Mac printed about its state contains s.
func (a *app) macSays(s string) {
	a.Helper()
	eventually(a.T, "on the Mac: "+s, func() bool {
		all := a.mac.String()
		return strings.Contains(all[strings.LastIndex(all, " state ")+1:], s)
	})
}

// number returns what the Mac shows for comparing.
func (a *app) number() (n string) {
	a.Helper()
	eventually(a.T, "a number on the Mac", func() bool {
		if m := regexp.MustCompile(`pair with .*\? (\d{3} \d{3})`).FindAllStringSubmatch(a.mac.String(), -1); m != nil {
			n = m[len(m)-1][1]
		}
		return n != ""
	})
	return n
}

func (a *app) quit() {
	a.Helper()
	select {
	case err := <-a.exited:
		if err != nil {
			a.Errorf("quit: %v", err)
		}
	case <-time.After(5 * time.Second):
		a.Error("did not quit")
	}
}

func findWindow(class string) uintptr {
	h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide("Seam"))))
	if visible, _, _ := user32.NewProc("IsWindowVisible").Call(h); visible == 0 && class != trayClass {
		return 0
	}
	return h
}

// ui sees Seam's window the way screen readers do.
type ui struct {
	t   *testing.T
	mu  sync.Mutex
	in  io.Writer
	out *bufio.Scanner
}

type element struct {
	X, Y, W, H  int32
	Type, State string
	Enabled     bool
}

func (u *ui) start(t *testing.T) {
	u.t = t
	ps := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", `testdata\ui.ps1`)
	u.in, _ = ps.StdinPipe()
	out, _ := ps.StdoutPipe()
	ps.Stderr = os.Stderr
	if err := ps.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ps.Process.Kill(); ps.Wait() })
	u.out = bufio.NewScanner(out)
	u.out.Buffer(nil, 1<<20)
}

func (u *ui) do(command string) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	io.WriteString(u.in, command+"\n")
	if !u.out.Scan() {
		u.t.Fatal("the helper ended")
	}
	return u.out.Text()
}

func (u *ui) look(name string) (e element, ok bool) {
	ok = json.Unmarshal([]byte(u.do(fmt.Sprintf("find %d %s", findWindow(viewClass), name))), &e) == nil && e.Type != ""
	return e, ok
}

// see waits for something with that name.
func (u *ui) see(name string) (e element) {
	u.t.Helper()
	for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
		var ok bool
		if e, ok = u.look(name); ok {
			return e
		}
		if time.Since(start) > 15*time.Second {
			u.shot("failed.png")
			u.t.Fatalf("no %q in the window, which has %s", name, u.do(fmt.Sprintf("tree %d", findWindow(viewClass))))
		}
	}
}

// is waits until something has that state.
func (u *ui) is(name, state string) {
	u.t.Helper()
	eventually(u.t, name+" is "+state, func() bool { e, ok := u.look(name); return ok && e.State == state })
}

func (u *ui) click(name string) {
	u.t.Helper()
	e := u.see(name)
	if !e.Enabled {
		u.t.Errorf("%s is disabled", name)
	}
	procSetCursorPos.Call(uintptr(e.X+e.W/2), uintptr(e.Y+e.H/2))
	time.Sleep(30 * time.Millisecond)
	pc := newPlatform()
	pc.Button(0, true)
	time.Sleep(30 * time.Millisecond)
	pc.Button(0, false)
}

func (u *ui) shot(name string) {
	if shots := os.Getenv("SEAM_SHOTS"); shots != "" {
		time.Sleep(500 * time.Millisecond) // for animations
		if r := u.do("shot " + filepath.Join(shots, name)); r != "ok" {
			u.t.Logf("picture %s: %s", name, r)
		}
	}
}

func press(scans ...int32) {
	pc := newPlatform()
	for _, s := range scans {
		pc.Key(s, true)
	}
	for _, s := range slices.Backward(scans) {
		pc.Key(s, false)
	}
}

const (
	scanAlt, scanF4, scanEsc, scanTab, scanHome, scanRight = 0x38, 0x3E, 0x01, 0x0F, 0xE047, 0xE04D

	leftClick, contextMenu = wmUser, 0x7B
)

// TestApp pairs the finished program with a simulated Mac and uses it with the
// mouse and keyboard. It saves pictures of what a person would see.
func TestApp(t *testing.T) {
	a := startApp(t, nil)
	u := &a.ui
	eventually(t, "the window", func() bool { return findWindow(viewClass) != 0 })
	u.shot("0-loading.png")
	u.see("Looking for your Mac…")
	u.shot("1-looking.png")

	a.startMac()
	u.see("Does " + macName + " show this number?")
	u.see(a.number())
	u.shot("2-number.png")
	u.click("Connect")
	u.see("Now choose Allow on " + macName)
	u.shot("3-waiting.png")
	a.say("yes")
	u.see("Connected to " + macName)
	a.macSays("connected=true")
	if _, ok := u.look(a.number()); ok {
		t.Error("the number is still there")
	}
	u.shot("4-connected.png")

	// Settings that the Mac keeps.
	u.is("Share copy and paste", "On")
	u.click("Share copy and paste")
	a.macSays("clipboard=false")
	u.is("Share copy and paste", "Off")
	u.click("Share copy and paste")
	a.macSays("clipboard=true")
	u.click("Pointer speed")
	press(scanHome)
	for range 3 {
		press(scanRight)
	}
	eventually(t, "the speed", func() bool { return a.saved(`"pointer_speed": 1,`) })
	press(scanRight)
	eventually(t, "the speed", func() bool { return a.saved(`"pointer_speed": 1.25,`) })
	time.Sleep(time.Second)
	u.is("Pointer speed", "1.25")
	name := newPlatform().Name()
	u.is(macName, "Selected")
	u.click("This PC (" + name + ")")
	a.macSays("host=pc")
	u.is("This PC ("+name+")", "Selected")
	u.shot("5-pc.png")

	// Settings of this PC.
	if mice := newPlatform().Devices(); len(mice) > 0 {
		u.click(mice[0].Name)
		eventually(t, "the mouse stays here", func() bool { return a.saved("excluded_devices") })
		u.is(mice[0].Name, "Off")
	}
	u.click("Start with Windows")
	eventually(t, "Seam starts with Windows", startsWithWindows)
	u.click("Start with Windows")
	eventually(t, "Seam does not start with Windows", func() bool { return !startsWithWindows() })

	u.click("Change address")
	u.see("Address of the Mac")
	u.shot("6-address.png")
	press(scanEsc)
	eventually(t, "the address dialog to close", func() bool { _, ok := u.look("Save"); return !ok })

	u.click("Use another Mac")
	u.see("Looking for another Mac…")
	a.macSays("connected=false")
	u.shot("7-another.png")
	u.click("Cancel")
	u.see("Connected to " + macName)
	a.macSays("connected=true")

	// The Mac's keyboard and mouse still work with the window open.
	a.say("host mac")
	a.macSays("host=mac")
	a.say("go pc")
	time.Sleep(200 * time.Millisecond)
	at := cursor()
	a.say("move 80 40") // at a speed of 1.25
	eventually(t, "the pointer", func() bool { c := cursor(); return abs(c.x-at.x-100) <= 1 && abs(c.y-at.y-50) <= 1 })
	a.say("key 42 1")
	eventually(t, "Shift", func() bool { return isDown(0xA0) })
	a.say("go mac")
	eventually(t, "Shift to be let go", func() bool { return !isDown(0xA0) })

	// Meanwhile the pointer is invisible here, until it is used.
	stays := func(what string, want bool) {
		t.Helper()
		eventually(t, what, func() bool { return hidden() == want })
		time.Sleep(300 * time.Millisecond)
		if hidden() != want {
			t.Errorf("only for a moment: %s", what)
		}
	}
	at = cursor()
	stays("the pointer to hide", true)
	if c := cursor(); c != at {
		t.Errorf("hiding moved the pointer from %v to %v", at, c)
	}
	for what, use := range map[string]func(){
		"one step":  func() { procSetCursorPos.Call(uintptr(at.x+1), uintptr(at.y)) },
		"far":       func() { sendMouse(mouseMove, 0, 200, 0) },
		"the wheel": func() { sendMouse(mouseWheel, 120, 0, 0) },
		"the Mac":   func() { a.say("go pc") },
	} {
		use()
		stays("the pointer to show after "+what, false)
		a.say("go pc")
		time.Sleep(100 * time.Millisecond)
		a.say("go mac")
		stays("the pointer to hide after "+what, true)
		at = cursor()
	}
	a.say("go pc")
	a.say("move 200 3000")
	time.Sleep(100 * time.Millisecond)
	a.say("go mac")
	stays("the pointer to hide over the taskbar", true)
	t.Logf("pointer at %v of %d", cursor(), metric(1))
	a.say("host pc")
	stays("the pointer to show when this PC's mouse is used", false)
	a.say("host mac")
	stays("the pointer to hide again", true)

	// Closing the window leaves Seam and nothing else.
	gone := func() bool { return findWindow(viewClass) == 0 }
	u.click("Connected to " + macName)
	press(scanAlt, scanF4)
	eventually(t, "Alt+F4 closes the window", gone)
	eventually(t, "the browser engine ends", func() bool { return u.do("processes "+a.dir) == "0" })
	a.macSays("connected=true")

	tray := findWindow(trayClass)
	place := struct {
		size uint32
		hwnd uintptr
		id   uint32
		guid [16]byte
	}{hwnd: tray, id: 1}
	place.size = uint32(unsafe.Sizeof(place))
	var icon rect
	if r, _, _ := shell32.NewProc("Shell_NotifyIconGetRect").Call(uintptr(unsafe.Pointer(&place)), uintptr(unsafe.Pointer(&icon))); r != 0 {
		t.Errorf("the icon is not next to the clock: %#x", r)
	}
	t.Logf("icon at %v", icon)
	const cancelMode = 0x1F
	post(tray, msgTray, 500|400<<16, contextMenu)
	u.shot("8-menu.png")
	post(tray, cancelMode, 0, 0)

	post(tray, msgTray, 500|400<<16, leftClick)
	u.see("Connected to " + macName)

	// A window that crashes comes back, and Seam does not notice.
	var pid uint32
	user32.NewProc("GetWindowThreadProcessId").Call(findWindow(viewClass), uintptr(unsafe.Pointer(&pid)))
	if p, err := os.FindProcess(int(pid)); err != nil || int(pid) == a.cmd.Process.Pid {
		t.Errorf("the window belongs to process %d, %v", pid, err)
	} else {
		p.Kill()
	}
	eventually(t, "the window dies", gone)
	a.macSays("connected=true")

	// Opening Seam twice must not start it twice, but show its window.
	if err := a.run().Run(); err != nil {
		t.Errorf("second start: %v", err)
	}
	u.see("Connected to " + macName)
	const minimize = 6
	procShowWindow.Call(findWindow(viewClass), minimize)
	if err := a.run().Run(); err != nil {
		t.Errorf("third start: %v", err)
	}
	eventually(t, "the window comes back", func() bool {
		small, _, _ := procIsMinimized.Call(findWindow(viewClass))
		front, _, _ := user32.NewProc("GetForegroundWindow").Call()
		return small == 0 && front == findWindow(viewClass)
	})

	// The theme changes while it is open.
	u.do("theme light")
	defer u.do("theme dark")
	u.shot("9-light.png")
	press(scanTab)
	press(scanTab)
	u.shot("10-focus.png")

	u.click("Forget")
	u.see("Forget " + macName + "?")
	u.shot("11-forget.png")
	u.click("Forget")
	eventually(t, "the Mac to be forgotten", func() bool { return !a.saved(macName) })
	a.macSays("connected=false")
	u.see("Your Mac is not looking for a PC")

	u.click("Quit Seam")
	a.quit()
	eventually(t, "the window closes too", gone)
}

// TestWithoutWindow is for PCs where the browser engine is missing or broken.
func TestWithoutWindow(t *testing.T) {
	a := startApp(t, func(a *app) {
		os.WriteFile(filepath.Join(a.dir, "Seam", "WebView2"), nil, 0o644) // where it wants a folder
	})
	a.startMac()
	const dialog = "#32770"
	number := a.number()
	eventually(t, "the question", func() bool { return findWindow(dialog) != 0 })
	a.ui.shot("20-question.png")
	post(findWindow(dialog), taskDialogClick, idConnect, 0)
	time.Sleep(300 * time.Millisecond)
	if findWindow(dialog) == 0 {
		t.Errorf("%s went away before the Mac answered", number)
	}
	a.say("yes")
	a.macSays("connected=true")
	eventually(t, "the question to go", func() bool { return findWindow(dialog) == 0 })

	tray := findWindow(trayClass)
	const cancelMode = 0x1F
	post(tray, msgTray, 500|400<<16, leftClick)
	a.ui.shot("21-menu.png")
	post(tray, cancelMode, 0, 0)
	post(tray, wmClose, 0, 0)
	a.quit()
}

// TestWindowHangs is for when the browser engine starts but never gets anywhere.
func TestWindowHangs(t *testing.T) {
	a := startApp(t, func(a *app) {
		data := filepath.Join(a.dir, "Seam", "WebView2")
		os.Mkdir(data, 0o755)
		os.WriteFile(filepath.Join(data, "EBWebView"), nil, 0o644) // where it wants a folder
	})
	ended := func() bool {
		b, _ := os.ReadFile(filepath.Join(a.dir, "Seam", "seam.log"))
		return strings.Contains(string(b), "the window ended")
	}
	for end := time.Now().Add(25 * time.Second); !ended() && time.Now().Before(end); {
		time.Sleep(100 * time.Millisecond)
	}
	a.ui.shot("22-hung.png")
	if !ended() {
		t.Fatal("still waiting for the window")
	}
	post(findWindow(trayClass), wmClose, 0, 0)
	a.quit()
}

// TestBackground is how Windows starts Seam.
func TestBackground(t *testing.T) {
	needsDesktop(t)
	a := startApp(t, nil)
	opened, gone := func() bool { return findWindow(viewClass) != 0 }, func() bool { return findWindow(viewClass) == 0 }
	eventually(t, "the window of a normal start", opened)
	post(findWindow(viewClass), wmClose, 0, 0) // before it has loaded
	eventually(t, "the window closes", gone)
	time.Sleep(300 * time.Millisecond)
	post(findWindow(trayClass), msgTray, 500|400<<16, leftClick)
	eventually(t, "the window opens again", opened)
	if b, _ := os.ReadFile(filepath.Join(a.dir, "Seam", "seam.log")); strings.Contains(string(b), "the window ended") {
		t.Error("closing it early looked like a crash")
	}
	post(findWindow(trayClass), wmClose, 0, 0)
	a.quit()
	eventually(t, "the window closes too", gone)

	quiet := a.run("-background")
	if err := quiet.Start(); err != nil {
		t.Fatal(err)
	}
	defer quiet.Process.Kill()
	eventually(t, "the icon", func() bool { return findWindow(trayClass) != 0 })
	time.Sleep(2 * time.Second)
	if n := a.ui.do("processes " + a.dir); findWindow(viewClass) != 0 || n != "0" {
		t.Errorf("opened a window, %s browser processes", n)
	}
}

type safeBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
