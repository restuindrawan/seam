package main

import (
	"errors"
	"log"
	"os"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"

	"seam/internal/config"
	"seam/internal/engine"
)

var (
	shell32              = syscall.NewLazyDLL("shell32.dll")
	procNotifyIcon       = shell32.NewProc("Shell_NotifyIconW")
	procShellExecute     = shell32.NewProc("ShellExecuteW")
	procLoadImage        = user32.NewProc("LoadImageW")
	procRegisterMessage  = user32.NewProc("RegisterWindowMessageW")
	procCreatePopupMenu  = user32.NewProc("CreatePopupMenu")
	procDestroyMenu      = user32.NewProc("DestroyMenu")
	procAppendMenu       = user32.NewProc("AppendMenuW")
	procCheckRadioItem   = user32.NewProc("CheckMenuRadioItem")
	procSetDefaultItem   = user32.NewProc("SetMenuDefaultItem")
	procTrackPopupMenu   = user32.NewProc("TrackPopupMenuEx")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procGetProcAddress   = kernel32.NewProc("GetProcAddress")
	msgTaskbarCreated, _ = registerMessage("TaskbarCreated")
)

const (
	trayClass = "SeamTray"

	msgTray    = wmApp + iota // from the icon
	msgChanged                // engine.State may be different
	msgAgain                  // seam.exe was opened while already running
	msgLater                  // there is something in tray.queue
)

// tray is the icon next to the clock and its menu. Everything runs on the main
// thread.
type tray struct {
	eng  *engine.Engine
	hwnd uintptr
	icon struct{ on, off, large uintptr }

	last     engine.State
	panel    panel
	asked    string    // the number of the last question
	question *question // while it is asked without the window
	welcome  bool      // say so once connected
	signOut  func()    // Windows ends the program right after this

	task      task
	switching bool         // administrator rights are being turned on or off
	next      func() error // what to do after quitting

	mu    sync.Mutex
	queue []func()
}

var theTray tray

// later runs f on the main thread.
func (t *tray) later(f func()) {
	t.mu.Lock()
	t.queue = append(t.queue, f)
	t.mu.Unlock()
	post(t.hwnd, msgLater, 0, 0)
}

func (t *tray) runQueue() {
	t.mu.Lock()
	q := t.queue
	t.queue = nil
	t.mu.Unlock()
	for _, f := range q {
		f()
	}
}

func registerMessage(name string) (uint32, error) {
	r, _, err := procRegisterMessage.Call(uintptr(unsafe.Pointer(wide(name))))
	return uint32(r), err
}

func loadIcon(name string, size int32) uintptr {
	const icon = 1
	h, _, err := procLoadImage.Call(instance(), uintptr(unsafe.Pointer(wide(name))), icon, uintptr(size), uintptr(size), 0)
	if h == 0 {
		log.Printf("icon %s: %v", name, err)
	}
	return h
}

func (t *tray) create() (err error) {
	small, large := metric(49), metric(11)
	t.icon.on, t.icon.off, t.icon.large = loadIcon("APP", small), loadIcon("OFF", small), loadIcon("APP", large)
	allowDarkMenus()
	t.hwnd, err = newWindow(trayClass, syscall.NewCallback(trayMessage), 0, 0)
	acceptFromPrograms(t.hwnd, msgTray, msgAgain, msgTaskbarCreated)
	return err
}

// allowDarkMenus makes menus follow the dark setting, as those of Windows' own
// programs do. There is no documented way.
func allowDarkMenus() {
	var v struct {
		size, major, minor, build, platform uint32
		pack                                [128]uint16
	}
	v.size = uint32(unsafe.Sizeof(v))
	syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Call(uintptr(unsafe.Pointer(&v)))
	uxtheme := syscall.NewLazyDLL("uxtheme.dll")
	if v.build < 18362 || uxtheme.Load() != nil {
		return
	}
	const setPreferredAppMode, allowDark = 135, 1
	if f, _, _ := procGetProcAddress.Call(uxtheme.Handle(), setPreferredAppMode); f != 0 {
		syscall.SyscallN(f, allowDark)
	}
}

func trayMessage(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	t := &theTray
	switch msg {
	case msgTray:
		const selected, keySelected, notificationClicked, contextMenu = wmUser, wmUser + 1, wmUser + 5, 0x7B
		event := uint16(lParam)
		if t.panel.broken && (event == selected || event == keySelected) {
			event = contextMenu
		}
		switch event {
		case selected, keySelected, notificationClicked:
			t.open()
		case contextMenu:
			t.menu(int32(int16(wParam)), int32(int16(wParam>>16)))
		}
	case msgChanged:
		t.refresh()
	case msgLater:
		t.runQueue()
	case msgAgain:
		t.open()
	case wmDevices: // something was plugged in or out
		t.refresh()
		return passOn(hwnd, msg, wParam, lParam)
	case msgTaskbarCreated: // Explorer restarted
		t.addIcon()
	case wmEndSession:
		if wParam != 0 {
			t.signOut()
		}
	case wmDestroy:
		procPostQuitMessage.Call(0)
	default:
		return passOn(hwnd, msg, wParam, lParam)
	}
	return 0
}

// ---- Icon

type notifyIcon struct {
	size        uint32
	hwnd        uintptr
	id          uint32
	flags       uint32
	message     uint32
	icon        uintptr
	tip         [128]uint16
	state, mask uint32
	info        [256]uint16
	version     uint32
	infoTitle   [64]uint16
	infoFlags   uint32
	guid        [16]byte
	balloonIcon uintptr
}

var _ [976]byte = [unsafe.Sizeof(notifyIcon{})]byte{}

const (
	iconAdd, iconModify, iconDelete, iconVersion = 0, 1, 2, 4

	iconMessage, iconImage, iconTip, iconInfo, iconShowTip = 0x1, 0x2, 0x4, 0x10, 0x80
)

func (t *tray) shell(action uintptr, n *notifyIcon) bool {
	n.size, n.hwnd, n.id = uint32(unsafe.Sizeof(*n)), t.hwnd, 1
	r, _, _ := procNotifyIcon.Call(action, uintptr(unsafe.Pointer(n)))
	return r != 0
}

func put(dst []uint16, s string) {
	u := syscall.StringToUTF16(cutNUL(s))
	copy(dst[:len(dst)-1], u)
}

func (t *tray) image() notifyIcon {
	n := notifyIcon{flags: iconMessage | iconImage | iconTip | iconShowTip, message: msgTray, icon: t.icon.off}
	if t.last.Connected {
		n.icon = t.icon.on
	}
	put(n.tip[:], "Seam: "+status(t.last))
	return n
}

func (t *tray) addIcon() {
	n := t.image()
	if !t.shell(iconAdd, &n) {
		log.Print("Windows did not add the icon") // Explorer is starting: it will announce itself
		return
	}
	n.version = 4
	t.shell(iconVersion, &n)
}

func (t *tray) notify(title, text string) {
	const ownIcon, large = 0x4, 0x20
	n := notifyIcon{flags: iconInfo, infoFlags: ownIcon | large, balloonIcon: t.icon.large}
	put(n.infoTitle[:], title)
	put(n.info[:], text)
	t.shell(iconModify, &n)
}

// ---- State

func status(s engine.State) string {
	switch {
	case s.Prompt != nil:
		return "compare the number with the Mac"
	case s.Connected:
		return "connected to " + s.Peer
	case s.Problem == engine.ProblemVersion:
		return "the Mac has a different version of Seam"
	case s.Problem == engine.ProblemClosed:
		return "choose Connect a PC in Seam Settings on the Mac"
	case s.Problem == engine.ProblemNo:
		return "not connected"
	case s.Peer != "":
		return "looking for " + s.Peer + "…"
	}
	return "looking for your Mac…"
}

func (t *tray) refresh() {
	s, was := t.eng.State(), t.last
	t.last = s
	if status(s) != status(was) || s.Connected != was.Connected {
		n := t.image()
		t.shell(iconModify, &n)
	}

	if q := t.question; q != nil && (s.Prompt == nil || s.Prompt.Number != q.number) {
		q.close()
		t.question = nil
	}
	if p := s.Prompt; p != nil && p.Number != t.asked {
		t.asked, t.welcome = p.Number, true
		t.ask(p)
	}
	t.tellPanel()

	if t.panel.process != nil { // it says all of this
		t.welcome = t.welcome && !s.Connected
		return
	}
	if s.Connected && t.welcome {
		t.welcome = false
		t.notify("Connected to "+s.Peer, "Push the pointer past the edge between the two screens to cross.")
	}
	if s.Problem != was.Problem {
		switch s.Problem {
		case engine.ProblemVersion:
			t.notify("Seam needs an update", "The Mac has a different version. Install the same one on both computers.")
		case engine.ProblemClosed:
			t.notify("The Mac is not looking for a PC", "On the Mac, open Seam Settings, then Computers, and choose Connect a PC.")
		}
	}
}

// ask shows the number to compare.
func (t *tray) ask(p *engine.Prompt) {
	if !t.panel.broken {
		t.open()
		return
	}
	number := p.Number
	t.question = &question{name: p.Name, number: number, answer: func(yes bool) { t.eng.Answer(number, yes) }}
	go t.question.show()
}

// ---- Menu

const (
	menuOpen = iota + 1
	menuFromMac
	menuFromPC
	menuClipboard
	menuStartup
	menuAdmin
	menuSearch
	menuLog
	menuQuit
	menuMice = 100
)

// menu has what is needed most, or everything if the window cannot be shown.
func (t *tray) menu(x, y int32) {
	const grayed, checked, popup, separator = 0x1, 0x8, 0x10, 0x800
	newMenu := func() uintptr { h, _, _ := procCreatePopupMenu.Call(); return h }
	add := func(menu, flags, id uintptr, text string) {
		text = strings.ReplaceAll(text, "&", "&&")
		procAppendMenu.Call(menu, flags, id, uintptr(unsafe.Pointer(wide(text))))
	}
	when := func(on bool, flag uintptr) uintptr {
		if on {
			return flag
		}
		return 0
	}

	s := t.eng.State()
	m := newMenu()
	defer procDestroyMenu.Call(m) // and its submenus
	everything := t.panel.broken
	if everything {
		line := status(s)
		add(m, grayed, 0, strings.ToUpper(line[:1])+line[1:])
	} else {
		add(m, 0, menuOpen, "Open Seam")
		procSetDefaultItem.Call(m, menuOpen, 0)
	}
	add(m, separator, 0, "")

	// The Mac keeps these settings, so they need a connection.
	offline := when(!s.Connected, grayed)
	add(m, offline, menuFromMac, "Use the Mac’s keyboard and mouse")
	add(m, offline, menuFromPC, "Use this PC’s keyboard and mouse")
	inUse := uintptr(menuFromMac)
	if s.Host == config.PC {
		inUse = menuFromPC
	}
	procCheckRadioItem.Call(m, menuFromMac, menuFromPC, inUse, 0)
	if everything && s.Host == config.PC && len(s.Devices) > 0 {
		mice := newMenu()
		for i, d := range s.Devices {
			add(mice, when(d.Shared, checked), menuMice+uintptr(i), d.Name)
		}
		add(m, popup, mice, "Mice that can cross to the Mac")
	}
	add(m, separator, 0, "")
	startup := t.startsAtSignIn()
	if everything {
		add(m, offline|when(s.Clipboard, checked), menuClipboard, "Share copy and paste")
		add(m, when(startup, checked), menuStartup, "Start with Windows")
		add(m, when(t.task.exists, checked), menuAdmin, "Control apps that run as administrator")
		add(m, separator, 0, "")
		if len(s.Peers) > 0 {
			add(m, 0, menuSearch, "Connect to a different Mac")
		} else {
			add(m, 0, menuSearch, "Look for the Mac again")
		}
		add(m, 0, menuLog, "Show log")
	}
	add(m, 0, menuQuit, "Quit Seam")

	// Without the first line the menu would not close on a click elsewhere, and
	// without the last one the next menu would close by itself.
	procSetForeground.Call(t.hwnd)
	const rightButton, noNotify, returnChoice = 0x2, 0x80, 0x100
	choice, _, _ := procTrackPopupMenu.Call(m, rightButton|noNotify|returnChoice, uintptr(x), uintptr(y), t.hwnd, 0)
	post(t.hwnd, wmNull, 0, 0)

	switch choice {
	case 0:
	case menuOpen:
		t.open()
	case menuFromMac:
		t.eng.SetHost(config.Mac)
	case menuFromPC:
		t.eng.SetHost(config.PC)
	case menuClipboard:
		t.eng.SetClipboard(!s.Clipboard)
	case menuStartup:
		t.setStartup(!startup)
	case menuAdmin:
		t.setAdmin(!t.task.exists)
	case menuSearch:
		t.eng.Rescan(len(s.Peers) > 0)
	case menuLog:
		shellOpen(logPath())
	case menuQuit:
		procDestroyWindow.Call(t.hwnd)
	default:
		if i := int(choice) - menuMice; i >= 0 && i < len(s.Devices) {
			t.eng.SetDevice(s.Devices[i].ID, !s.Devices[i].Shared)
		}
	}
}

// ---- Start with Windows

const (
	runKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName = "Seam"
)

func (t *tray) startsAtSignIn() bool {
	if t.task.exists {
		return t.task.atSignIn
	}
	return startsWithWindows()
}

func (t *tray) setStartup(on bool) {
	var err error
	if t.task.exists {
		var exe string
		if exe, err = installedPath(); err == nil {
			err = saveTask(exe, on)
		}
		if err == nil {
			t.task.atSignIn = on
		}
	} else {
		err = startWithWindows(on)
	}
	if err != nil {
		log.Printf("start with Windows: %v", err)
		t.notify("That did not work", err.Error())
	}
}

// setAdmin turns administrator rights on or off. Seam has to start again for it.
func (t *tray) setAdmin(on bool) {
	if on == t.task.exists || t.switching {
		return
	}
	t.switching = true
	atSignIn, over := t.startsAtSignIn(), t.hwnd
	if h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(wide(viewClass))), 0); h != 0 {
		over = h
	}
	go func() { // Windows' question can stay open for minutes
		var err error
		if on {
			err = allow(over, atSignIn)
		} else {
			err = disallow()
		}
		t.later(func() {
			t.switching = false
			if err != nil {
				t.tellPanel()
				if err != errDeclined {
					log.Printf("administrator rights: %v", err)
					t.notify("That did not work", err.Error())
				}
				return
			}
			// Either the task or the Run key starts Seam, not both.
			if err := startWithWindows(atSignIn && !on); err != nil {
				log.Printf("start with Windows: %v", err)
			}
			t.next = startNormally
			if on {
				t.next = func() error { return startTask(true) }
			}
			procDestroyWindow.Call(t.hwnd)
		})
	}()
}

func startsWithWindows() bool {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	_, _, err = k.GetStringValue(runName)
	return err == nil
}

func startWithWindows(on bool) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	if !on {
		if err := k.DeleteValue(runName); !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return k.SetStringValue(runName, `"`+exe+`" -background`)
}
