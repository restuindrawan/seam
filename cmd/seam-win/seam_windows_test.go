package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	var info struct {
		size, flags uint32
		cursor      uintptr
		at          point
	}
	info.size = uint32(unsafe.Sizeof(info))
	hidden := func() bool {
		user32.NewProc("GetCursorInfo").Call(uintptr(unsafe.Pointer(&info)))
		return info.cursor == 0
	}
	if !hidden() {
		t.Errorf("the pointer is still visible: %+v", info)
	}

	// A new screen size moves the pointer out from under the window hiding it.
	procSetCursorPos.Call(50, 50)
	nudge(0, 0)
	if hidden() {
		t.Error("the pointer should be visible for the next check to mean something")
	}
	procSendMessage.Call(w.hwnd, wmDisplay, 32, 0)
	time.Sleep(50 * time.Millisecond)
	if c := cursor(); c != middle || !hidden() {
		t.Errorf("after the screens changed, pointer at %v, %+v", c, info)
	}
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

// TestApp pairs the finished program with a simulated Mac and uses it. It saves
// pictures of what a person would see.
func TestApp(t *testing.T) {
	needsDesktop(t)
	exe, sim, shots := os.Getenv("SEAM_EXE"), os.Getenv("SEAM_SIM"), os.Getenv("SEAM_SHOTS")
	if exe == "" || sim == "" {
		t.Skip("SEAM_EXE and SEAM_SIM are not set")
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "Seam"), 0o755)
	cfg, _ := json.Marshal(map[string]any{"port": 47811, "mac_address": "127.0.0.1"})
	os.WriteFile(filepath.Join(dir, "Seam", "config.json"), cfg, 0o644)

	mac := exec.Command(sim, "-as", "mac", "-dir", t.TempDir(), "-port", "47811", "-name", "Test Mac mini")
	in, _ := mac.StdinPipe()
	var out safeBuffer
	mac.Stdout, mac.Stderr = &out, &out
	if err := mac.Start(); err != nil {
		t.Fatal(err)
	}
	defer mac.Process.Kill()
	say := func(s string) { io.WriteString(in, s+"\n") }

	app := exec.Command(exe)
	app.Env = append(os.Environ(), "APPDATA="+dir)
	if err := app.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- app.Wait() }()
	defer func() {
		app.Process.Kill()
		b, _ := os.ReadFile(filepath.Join(dir, "Seam", "seam.log"))
		t.Logf("PC:\n%s\nMac:\n%s", b, out.String())
	}()

	find := func(class, title string) uintptr {
		var name uintptr
		if title != "" {
			name = uintptr(unsafe.Pointer(wide(title)))
		}
		h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(wide(class))), name)
		return h
	}
	shot := func(name string) {
		if shots == "" {
			return
		}
		time.Sleep(700 * time.Millisecond)
		if b, err := exec.Command("powershell", "-NoProfile", "-Command", `Add-Type -AssemblyName System.Windows.Forms,System.Drawing
$s=[System.Windows.Forms.SystemInformation]::VirtualScreen
$b=New-Object System.Drawing.Bitmap $s.Width,$s.Height
[System.Drawing.Graphics]::FromImage($b).CopyFromScreen($s.Location,[System.Drawing.Point]::Empty,$s.Size)
$b.Save('`+filepath.Join(shots, name)+`')`).CombinedOutput(); err != nil {
			t.Logf("picture %s: %v %s", name, err, b)
		}
	}

	const dialog = "#32770"
	eventually(t, "the question", func() bool { return find(dialog, "Seam") != 0 })
	shot("1-question.png")
	post(find(dialog, "Seam"), taskDialogClick, idConnect, 0)
	shot("2-waiting.png")
	if find(dialog, "Seam") == 0 {
		t.Error("the number went away before the Mac answered")
	}
	say("yes")
	eventually(t, "a connection", func() bool { return strings.Contains(out.String(), "state connected=true") })
	eventually(t, "the question to go", func() bool { return find(dialog, "Seam") == 0 })
	shot("3-connected.png")

	tray := find(trayClass, "")
	place := struct {
		size uint32
		hwnd uintptr
		id   uint32
		guid [16]byte
	}{hwnd: tray, id: 1}
	place.size = uint32(unsafe.Sizeof(place))
	var at rect
	if r, _, _ := shell32.NewProc("Shell_NotifyIconGetRect").Call(uintptr(unsafe.Pointer(&place)), uintptr(unsafe.Pointer(&at))); r != 0 {
		t.Errorf("the icon is not next to the clock: %#x", r)
	}
	t.Logf("icon at %v", at)
	const contextMenu, cancelMode, closeWindow = 0x7B, 0x1F, 0x10
	post(tray, msgTray, 500|400<<16, contextMenu)
	shot("4-menu.png")
	post(tray, cancelMode, 0, 0)

	say("go pc")
	time.Sleep(200 * time.Millisecond)
	start := cursor()
	say("move 250 40")
	eventually(t, "the pointer", func() bool { return cursor() == point{start.x + 250, start.y + 40} })
	say("key 42 1")
	eventually(t, "Shift", func() bool { return isDown(0xA0) })
	say("go mac")
	eventually(t, "Shift to be let go", func() bool { return !isDown(0xA0) })

	say("host pc")
	eventually(t, "the PC to be in charge", func() bool { return strings.Contains(out.String(), "host=pc") })
	post(tray, msgTray, 500|400<<16, contextMenu)
	shot("5-menu-pc.png")
	post(tray, cancelMode, 0, 0)

	// Opening it twice must not start it twice.
	again := exec.Command(exe)
	again.Env = app.Env
	if err := again.Run(); err != nil {
		t.Errorf("second start: %v", err)
	}
	shot("6-again.png")

	post(tray, closeWindow, 0, 0)
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("quit: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Error("did not quit")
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
