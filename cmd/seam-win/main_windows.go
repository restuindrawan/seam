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
	flag.Parse()

	if *window {
		showView()
		return
	}
	if alreadyRunning() {
		const anyone = ^uintptr(0)
		procAllowSetActive.Call(anyone) // to bring its window to the front
		h, _, _ := procFindWindow.Call(uintptr(unsafe.Pointer(wide(trayClass))), 0)
		post(h, msgAgain, 0, 0)
		return
	}
	cfg, err := config.Load()
	if err != nil {
		fail("Seam could not read its settings.", err)
	}
	openLog()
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
	if startsWithWindows() {
		startWithWindows(true) // the program may have been moved
	}
	if err := run(cfg, !*background); err != nil {
		fail("Seam could not start.", err)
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

func alreadyRunning() bool {
	const alreadyExists = syscall.Errno(183)
	_, _, err := procCreateMutex.Call(0, 0, uintptr(unsafe.Pointer(wide(`Local\Seam`)))) // held until exit
	return err == alreadyExists
}

func logPath() string {
	dir, _ := os.UserConfigDir()
	return filepath.Join(dir, "Seam", "seam.log")
}

func openLog() {
	f, err := os.Create(logPath())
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
