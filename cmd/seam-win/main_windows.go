// Seam for Windows: an icon next to the clock that connects this PC to the Mac
// on its left, and a window for its settings.
package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/svc"

	"seam/internal/config"
	"seam/internal/engine"
)

var version = "dev"

var (
	procCreateMutex = kernel32.NewProc("CreateMutexW")
	procFindWindow  = user32.NewProc("FindWindowW")
)

func main() {
	runtime.LockOSThread() // windows belong to the thread that made them
	mac := flag.String("mac", "", "the Mac's IP address, for networks where it is not found; auto to search again")
	background := flag.Bool("background", false, "do not open the window; used when Windows starts Seam")
	window := flag.Bool("window", false, "only show the window; used by Seam itself")
	setUpFor := flag.String("install", "", "let Seam run as administrator for this user; used by Seam itself")
	atSignIn := flag.Bool("signin", false, "with -install: also start when the user signs in")
	service := flag.Bool("service", false, "start a helper; used by Windows")
	helper := flag.Bool("helper", false, "help Seam with permission prompts; used by Seam itself")
	flag.Parse()

	if *service {
		svc.Run(serviceName, starter{})
		return
	}
	if *helper {
		helperMain()
		return
	}
	if *window {
		showView()
		return
	}
	if *setUpFor != "" {
		installFor(*setUpFor, *atSignIn)
	}
	letGo, first := claim()
	if !first {
		openOther(trayWindow())
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail("Seam could not read its settings.", err)
	}
	openLog(logPath())
	log.Printf("Seam %s", version)
	switch *mac {
	case "":
	case "auto":
		cfg.MacAddress = ""
	default:
		cfg.MacAddress = *mac
	}
	if *mac != "" {
		if err := config.Save(cfg); err != nil {
			log.Printf("could not save the settings: %v", err)
		}
	}

	t := readTask()
	switch current := !t.exists || upToDate(); {
	case !t.exists:
		if startsWithWindows() {
			startWithWindows(true) // the program may have been moved
		}
	case isAdmin():
		if !current {
			if err := install(t.atSignIn); err != nil {
				log.Printf("updating the installed Seam: %v", err)
			}
		}
	case current || allow(0, t.atSignIn) == nil: // a new version has to ask again
		letGo()
		err := startTask(!*background)
		if err == nil {
			return
		}
		log.Printf("could not start as administrator: %v", err)
		if letGo, first = claim(); !first {
			return
		}
	}
	theTray.task = t
	if t.exists && isAdmin() {
		go theHelper.keep()
	}
	if err := run(cfg, !*background); err != nil {
		fail("Seam could not start.", err)
	}
	if next := theTray.next; next != nil {
		letGo()
		if err := next(); err != nil {
			fail("Seam could not start again.", err)
		}
	}
}

// run returns when Seam is asked to quit.
func run(cfg config.Config, open bool) error {
	t := &theTray
	if err := t.create(); err != nil {
		return err
	}
	if err := watch.start(); err != nil {
		return err
	}
	pc := newPlatform()
	t.eng = engine.New(config.PC, cfg, pc, newClipboard(), func() { post(t.hwnd, msgChanged, 0, 0) })
	watch.sw, watch.shared = t.eng.Switcher(), t.eng.Shared
	t.signOut = pc.Restore
	defer pc.Restore()

	t.last = t.eng.State()
	t.addIcon()
	defer func() { t.shell(iconDelete, &notifyIcon{}) }()
	if err := t.eng.Start(); err != nil {
		return err
	}
	if open {
		t.open()
	}
	runMessages()
	return nil
}

// claim makes this the one Seam that runs, until it lets go or ends.
func claim() (letGo func(), first bool) {
	// Access is denied if the other one runs as administrator.
	const alreadyExists, accessDenied = syscall.Errno(183), syscall.Errno(5)
	h, _, err := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(wide(`Local\Seam`))))
	return func() { syscall.CloseHandle(syscall.Handle(h)) }, err != alreadyExists && err != accessDenied
}

func trayWindow() uintptr {
	h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(wide(trayClass))), 0)
	return h
}

// openOther makes the Seam with that tray window show its window.
func openOther(tray uintptr) {
	const anyone = ^uintptr(0)
	procAllowSetActive.Call(anyone) // to bring its window to the front
	post(tray, msgAgain, 0, 0)
}

func logPath() string {
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "Seam", "seam.log")
}

func openLog(path string) {
	f, err := os.Create(path)
	if err != nil {
		return
	}
	log.SetOutput(f)
	debug.SetCrashOutput(f, debug.CrashOptions{})
}

func fail(text string, err error) {
	log.Printf("%s %v", text, err)
	const iconError = 0x10
	messageBox(fmt.Sprintf("%s\n\n%v", text, err), iconError)
	os.Exit(1)
}
