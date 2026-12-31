package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc/mgr"
)

// normalToken has the rights that programs have on a PC that asks before giving
// more. GitHub's PCs do not ask: there, everything runs as administrator.
func normalToken(t *testing.T) syscall.Token {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var own, limited win.Token
	must(win.OpenProcessToken(win.CurrentProcess(), win.TOKEN_ALL_ACCESS, &own))
	defer own.Close()
	const asUACDoes = 4
	r, _, err := win.NewLazySystemDLL("advapi32.dll").NewProc("CreateRestrictedToken").Call(
		uintptr(own), asUACDoes, 0, 0, 0, 0, 0, 0, uintptr(unsafe.Pointer(&limited)))
	if r == 0 {
		t.Fatal(err)
	}
	user, err := own.GetTokenUser()
	must(err)

	medium, err := win.StringToSid("S-1-16-8192")
	must(err)
	label := win.Tokenmandatorylabel{Label: win.SIDAndAttributes{Sid: medium, Attributes: win.SE_GROUP_INTEGRITY}}
	must(win.SetTokenInformation(limited, win.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&label)), label.Size()))
	owner := struct{ sid *win.SID }{user.User.Sid}
	must(win.SetTokenInformation(limited, win.TokenOwner, (*byte)(unsafe.Pointer(&owner)), uint32(unsafe.Sizeof(owner))))
	sd, err := win.SecurityDescriptorFromString("D:(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;SY)")
	must(err)
	acl, _, err := sd.DACL()
	must(err)
	access := struct{ acl *win.ACL }{acl}
	must(win.SetTokenInformation(limited, win.TokenDefaultDacl, (*byte)(unsafe.Pointer(&access)), uint32(unsafe.Sizeof(access))))
	return syscall.Token(limited)
}

// process describes the one that a window belongs to.
func process(hwnd uintptr) (path string, level uint32) {
	var pid uint32
	win.GetWindowThreadProcessId(win.HWND(hwnd), &pid)
	return describe(pid)
}

func describe(pid uint32) (path string, level uint32) {
	h, err := win.OpenProcess(win.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err.Error(), 0
	}
	defer win.CloseHandle(h)
	b := make([]uint16, 1000)
	n := uint32(len(b))
	win.QueryFullProcessImageName(h, 0, &b[0], &n)
	var token win.Token
	if win.OpenProcessToken(h, win.TOKEN_QUERY, &token) == nil {
		level, _ = integrity(token)
		token.Close()
	}
	return win.UTF16ToString(b[:n]), level
}

const medium, high = 0x2000, 0x3000

func foreground() uintptr { return uintptr(win.GetForegroundWindow()) }

// taskManager brings Task Manager, which runs as administrator, to the front.
func taskManager(t *testing.T) uintptr {
	t.Helper()
	find := func() uintptr {
		h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(wide("TaskManagerWindow"))), 0)
		return h
	}
	if find() == 0 {
		c := exec.Command("taskmgr.exe")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { exec.Command("taskkill", "/f", "/im", "taskmgr.exe").Run() })
	}
	eventually(t, "Task Manager", func() bool { return find() != 0 })
	eventually(t, "Task Manager in front", func() bool {
		procShowWindow.Call(find(), 9)
		press(scanAlt) // whoever made the last input may choose the window in front
		procSetForeground.Call(find())
		time.Sleep(100 * time.Millisecond)
		return foreground() == find()
	})
	return find()
}

// reaches reports whether what the Mac's mouse and keyboard do arrives while
// that window is in front.
func (a *app) reaches(hwnd uintptr) (pointer, keys bool) {
	a.Helper()
	var r rect
	user32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&r)))
	pointer, keys = a.arrives(point{(r.left + r.right) / 2, (r.top + r.bottom) / 2})
	if foreground() != hwnd {
		a.Errorf("another window came to the front")
	}
	return pointer, keys
}

// arrives is for the desktop of the thread that calls it.
func (a *app) arrives(at point) (pointer, keys bool) {
	a.say("go pc")
	time.Sleep(300 * time.Millisecond)
	procSetCursorPos.Call(uintptr(at.x), uintptr(at.y))
	time.Sleep(100 * time.Millisecond)
	before := cursor()
	a.say("move 40 20")
	for range 20 {
		time.Sleep(25 * time.Millisecond)
		pointer = pointer || cursor() != before
	}
	a.say("key 42 1")
	for range 20 {
		time.Sleep(25 * time.Millisecond)
		keys = keys || isDown(0xA0)
	}
	a.say("key 42 0")
	time.Sleep(200 * time.Millisecond)
	if isDown(0xA0) {
		a.Error("Shift is stuck")
	}
	a.say("go mac")
	time.Sleep(200 * time.Millisecond)
	return pointer, keys
}

var prompts int

// reachesPrompt is like reaches, on a desktop like the one where Windows asks
// for permission: only the system account may open it.
func (a *app) reachesPrompt() (pointer, keys bool) {
	a.Helper()
	prompts++
	name := fmt.Sprintf("SeamTest%d", prompts) // the last one lives on for a while
	done := make(chan error)
	go func() {
		runtime.LockOSThread() // and never unlock: the thread is of no other use
		done <- func() error {
			onlySystem, err := win.SecurityDescriptorFromString("D:P(A;;GA;;;SY)")
			if err != nil {
				return err
			}
			access := win.SecurityAttributes{SecurityDescriptor: onlySystem}
			access.Length = uint32(unsafe.Sizeof(access))
			const everything = 0x01FF
			d, _, err := user32.NewProc("CreateDesktopW").Call(
				uintptr(unsafe.Pointer(wide(name))), 0, 0, 0, everything, uintptr(unsafe.Pointer(&access)))
			if d == 0 {
				return fmt.Errorf("a new desktop: %w", err)
			}
			const switchTo = 0x0100
			before, _, err := procOpenInputDesktop.Call(0, 0, switchTo)
			if before == 0 {
				return fmt.Errorf("the desktop: %w", err)
			}
			if ok, _, err := procSetThreadDesktop.Call(d); ok == 0 {
				return fmt.Errorf("going there: %w", err)
			}
			show := user32.NewProc("SwitchDesktop")
			if ok, _, err := show.Call(d); ok == 0 {
				return fmt.Errorf("showing it: %w", err)
			}
			defer show.Call(before)
			pointer, keys = a.arrives(point{400, 300})
			return nil
		}()
	}()
	if err := <-done; err != nil {
		a.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	return pointer, keys
}

// pair connects to a simulated Mac.
func (a *app) pair() {
	a.Helper()
	a.startMac()
	a.ui.see(a.number())
	a.ui.click("Connect")
	a.say("yes")
	a.ui.see("Connected to " + macName)
	a.macSays("connected=true")
}

// TestLeavingRightsBehind stands in for Explorer with a program that has normal
// rights, and checks that its children do too and can still be talked to.
func TestLeavingRightsBehind(t *testing.T) {
	needsDesktop(t)
	parent := exec.Command("ping", "-n", "30", "127.0.0.1")
	parent.SysProcAttr = &syscall.SysProcAttr{Token: normalToken(t)}
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	defer parent.Process.Kill()
	for _, c := range []struct {
		pid  int
		want uint32
	}{{0, high}, {parent.Process.Pid, medium}} {
		child := exec.Command("cmd", "/c", "echo hello& ping -n 30 127.0.0.1 >nul")
		if c.pid != 0 {
			done, err := asChildOf(uint32(c.pid), child)
			if err != nil {
				t.Fatal(err)
			}
			defer done()
		}
		out, err := child.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		defer child.Process.Kill()
		b := make([]byte, 5)
		if _, err := io.ReadFull(out, b); err != nil || string(b) != "hello" {
			t.Errorf("it said %q, %v", b, err)
		}
		if _, level := describe(uint32(child.Process.Pid)); level != c.want {
			t.Errorf("level %#x instead of %#x", level, c.want)
		}
	}
}

const adminSwitch = "Control apps that run as administrator"

// TestNormalRights shows what happens without administrator rights: programs
// that have them, such as Task Manager, cannot be controlled.
func TestNormalRights(t *testing.T) {
	needsDesktop(t)
	a := startApp(t, func(a *app) { a.token = normalToken(t) })
	a.ui.see("Looking for your Mac…")
	if _, level := process(findWindow(trayClass)); level != medium {
		t.Fatalf("Seam has level %#x", level)
	}
	a.pair()
	a.ui.is(adminSwitch, "Off")

	own := findWindow(viewClass)
	if pointer, keys := a.reaches(own); !pointer || !keys {
		t.Errorf("over a normal program: pointer %v, keys %v", pointer, keys)
	}
	pointer, keys := a.reaches(taskManager(t))
	t.Logf("over Task Manager: pointer %v, keys %v", pointer, keys)
	if pointer && keys {
		t.Error("Task Manager can be controlled, so the switch is of no use")
	}
	if pointer, keys := a.reachesPrompt(); pointer || keys {
		t.Errorf("on the desktop for prompts: pointer %v, keys %v; that is no test then", pointer, keys)
	}
	a.ui.shot("30-blocked.png")
	post(findWindow(trayClass), wmClose, 0, 0)
	a.quit()
}

// TestAdminRights turns the switch on and off again. It changes the PC, so it
// only runs on GitHub's.
func TestAdminRights(t *testing.T) {
	needsDesktop(t)
	if os.Getenv("GITHUB_ACTIONS") == "" {
		t.Skip("not on GitHub")
	}
	exe, err := installedPath()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		exec.Command("taskkill", "/f", "/im", "seam.exe").Run()
		disallow()
		startWithWindows(false)
		time.Sleep(300 * time.Millisecond)
		os.RemoveAll(filepath.Dir(exe))
	})
	t.Cleanup(func() {
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(exe), "helper.log"))
		t.Logf("Helper:\n%s", b)
	})
	a := startApp(t, func(a *app) { // the task uses the person's own settings
		a.dir, _ = os.UserConfigDir()
		a.env = os.Environ()
	})
	u := &a.ui
	a.pair()
	u.click("Start with Windows")
	eventually(t, "Seam starts with Windows", startsWithWindows)

	u.click(adminSwitch)
	a.quit()
	runs := func(path string) func() bool {
		return func() bool { p, _ := process(findWindow(trayClass)); return strings.EqualFold(p, path) }
	}
	eventually(t, "the installed Seam", runs(exe))
	u.see("Connected to " + macName)
	u.is(adminSwitch, "On")
	u.is("Start with Windows", "On")
	u.shot("31-admin.png")
	_, level := process(findWindow(trayClass))
	_, of := process(findWindow(viewClass))
	_, explorer := process(uintptr(win.GetShellWindow()))
	t.Logf("levels: Seam %#x, its window %#x, Explorer %#x", level, of, explorer)
	if level < high || of != explorer {
		t.Error("wrong rights")
	}
	if got := readTask(); got != (task{true, true}) || startsWithWindows() {
		t.Errorf("task %+v, Run key %v", got, startsWithWindows())
	}
	u.click("Start with Windows")
	eventually(t, "the task without a start at sign-in", func() bool { return readTask() == task{true, false} })
	u.click("Start with Windows")
	eventually(t, "the task with one", func() bool { return readTask() == task{true, true} })

	if pointer, keys := a.reaches(taskManager(t)); !pointer || !keys {
		t.Errorf("over Task Manager: pointer %v, keys %v", pointer, keys)
	}
	u.shot("32-taskmanager.png")
	for _, when := range []string{"first", "again"} {
		a.logged("ready for permission prompts")
		if pointer, keys := a.reachesPrompt(); !pointer || !keys {
			t.Errorf("on the desktop for prompts, %s: pointer %v, keys %v", when, pointer, keys)
		}
		if pointer, keys := a.reaches(taskManager(t)); !pointer || !keys {
			t.Errorf("over Task Manager after a prompt, %s: pointer %v, keys %v", when, pointer, keys)
		}
	}
	if n := helpers(t, exe); n != 1 {
		t.Errorf("%d helpers", n)
	}
	a.unlocks()

	// Opened again by a normal program, such as Explorer.
	a.token = normalToken(t)
	if err := a.run().Run(); err != nil {
		t.Errorf("second start: %v", err)
	}
	eventually(t, "its window in front", func() bool { return foreground() == findWindow(viewClass) })
	post(findWindow(trayClass), wmClose, 0, 0)
	eventually(t, "Seam to quit", func() bool { return findWindow(trayClass) == 0 })
	for _, args := range [][]string{{"-background"}, nil} {
		if err := a.run(args...).Run(); err != nil {
			t.Errorf("start %v: %v", args, err)
		}
		eventually(t, "the installed Seam", runs(exe))
		if _, level := process(findWindow(trayClass)); level < high {
			t.Errorf("start %v: level %#x", args, level)
		}
		if args != nil {
			time.Sleep(time.Second)
			if findWindow(viewClass) != 0 {
				t.Error("it opened its window")
			}
			post(findWindow(trayClass), wmClose, 0, 0)
			eventually(t, "Seam to quit", func() bool { return findWindow(trayClass) == 0 })
			eventually(t, "the helper to end", func() bool { return helpers(t, exe) == 0 })
		}
	}

	u.see("Connected to " + macName)
	was, _ := win.GetWindowThreadProcessId(win.HWND(findWindow(trayClass)), nil)
	u.click(adminSwitch)
	eventually(t, "another Seam", func() bool {
		now, _ := win.GetWindowThreadProcessId(win.HWND(findWindow(trayClass)), nil)
		return now != 0 && now != was
	})
	u.see("Connected to " + macName)
	u.is(adminSwitch, "Off")
	if readTask().exists || !startsWithWindows() {
		t.Errorf("task %+v, Run key %v", readTask(), startsWithWindows())
	}
	if _, err := os.Stat(exe); err != nil {
		t.Error(err)
	}
	if err := withService(func(*mgr.Service) error { return nil }); !errors.Is(err, win.ERROR_SERVICE_DOES_NOT_EXIST) {
		t.Errorf("the service is still there: %v", err)
	}
	eventually(t, "the helper to end", func() bool { return helpers(t, exe) == 0 })
}

// logged waits for a line in the log.
func (a *app) logged(what string) {
	a.Helper()
	eventually(a.T, "in the log: "+what, func() bool {
		b, _ := os.ReadFile(filepath.Join(a.dir, "Seam", "seam.log"))
		return strings.Contains(string(b), what)
	})
}

// helpers counts the processes that run with the system account from the
// installed file.
func helpers(t *testing.T, exe string) (n int) {
	t.Helper()
	const system = 0x4000
	pids := make([]uint32, 4096)
	var size uint32
	if err := win.EnumProcesses(pids, &size); err != nil {
		t.Fatal(err)
	}
	for _, pid := range pids[:size/4] {
		if path, level := describe(pid); strings.EqualFold(path, exe) && level >= system {
			n++
		}
	}
	return n
}

// unlocks locks the PC and signs in again with the Mac's keyboard. The lock
// screen is on the same desktop as the prompts, which GitHub's PCs never show.
func (a *app) unlocks() {
	a.Helper()
	locked := func() bool {
		d, _, _ := procOpenInputDesktop.Call(0, 0, 0x0100)
		if d != 0 {
			procCloseDesktop.Call(d)
		}
		return d == 0
	}
	const password = "Seam 2026 test"
	if out, err := exec.Command("net", "user", os.Getenv("USERNAME"), password).CombinedOutput(); err != nil {
		a.Fatalf("a password: %v, %s", err, out)
	}
	exec.Command("reg", "add", `HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System`, "/v", "DisableCAD", "/t", "REG_DWORD", "/d", "1", "/f").Run()
	if ok, _, err := user32.NewProc("LockWorkStation").Call(); ok == 0 {
		a.Fatalf("locking: %v", err)
	}
	eventually(a.T, "the lock screen", locked)
	time.Sleep(3 * time.Second)
	a.say("go pc")
	tap := func(scan int) {
		a.say(fmt.Sprintf("key %d 1", scan))
		a.say(fmt.Sprintf("key %d 0", scan))
		time.Sleep(50 * time.Millisecond)
	}
	const escape, enter, shift = 0x01, 0x1C, 0x2A
	scans := map[rune]int{'s': 0x1F, 'e': 0x12, 'a': 0x1E, 'm': 0x32, 't': 0x14, ' ': 0x39, '2': 0x03, '0': 0x0B, '6': 0x07}
	for range 3 {
		tap(escape)
		time.Sleep(2 * time.Second)
		for i, c := range strings.ToLower(password) {
			if i == 0 {
				a.say(fmt.Sprintf("key %d 1", shift))
			}
			tap(scans[c])
			if i == 0 {
				a.say(fmt.Sprintf("key %d 0", shift))
			}
		}
		tap(enter)
		for range 50 {
			if time.Sleep(100 * time.Millisecond); !locked() {
				break
			}
		}
		if !locked() {
			break
		}
		a.Log("still locked")
	}
	a.say("go mac")
	if locked() {
		a.Fatal("the PC stays locked")
	}
	time.Sleep(2 * time.Second)
	a.ui.shot("33-unlocked.png")
}
