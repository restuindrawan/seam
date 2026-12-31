package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
)

// Windows keeps input made by a normal program away from programs that run as
// administrator, such as Task Manager. Seam can only control those if it runs as
// administrator too. Windows would ask for that at every start, except when Task
// Scheduler does the starting. So allowing it takes one question, and then there
// is a task that starts Seam.
//
// What a task starts as administrator must not be a file that any program can
// replace, so Seam copies itself to Program Files for this.

const taskName = "Seam"

// task is what Task Scheduler knows about Seam.
type task struct {
	exists   bool
	atSignIn bool
}

var procShellExecuteEx = shell32.NewProc("ShellExecuteExW")

// isAdmin reports whether this process may control programs that run as
// administrator. It looks at the same thing as Windows does.
func isAdmin() bool {
	const high = 0x3000
	level, err := integrity(win.GetCurrentProcessToken())
	if err != nil {
		log.Printf("administrator rights: %v", err)
	}
	return level >= high
}

func integrity(t win.Token) (uint32, error) {
	var n uint32
	win.GetTokenInformation(t, win.TokenIntegrityLevel, nil, 0, &n)
	if n == 0 {
		return 0, errors.New("no integrity level")
	}
	b := make([]byte, n)
	if err := win.GetTokenInformation(t, win.TokenIntegrityLevel, &b[0], n, &n); err != nil {
		return 0, err
	}
	sid := (*win.Tokenmandatorylabel)(unsafe.Pointer(&b[0])).Label.Sid
	return sid.SubAuthority(uint32(sid.SubAuthorityCount() - 1)), nil
}

func userID() (string, error) {
	u, err := win.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

func installedPath() (string, error) {
	dir, err := win.KnownFolderPath(win.FOLDERID_ProgramFiles, 0)
	return filepath.Join(dir, "Seam", "seam.exe"), err
}

// ---- The task

func schtasks(args ...string) ([]byte, error) {
	dir, err := win.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	c := exec.Command(filepath.Join(dir, "schtasks.exe"), args...)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: win.CREATE_NO_WINDOW}
	out, err := c.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}
	return out, nil
}

func readTask() task {
	out, err := schtasks("/query", "/tn", taskName, "/xml")
	out = bytes.ReplaceAll(out, []byte{0}, nil) // it can be UTF-16
	return task{err == nil, bytes.Contains(out, []byte("<LogonTrigger>"))}
}

// saveTask needs administrator rights.
func saveTask(exe string, atSignIn bool) error {
	user, err := userID()
	if err != nil {
		return err
	}
	text := func(s string) string {
		var b strings.Builder
		xml.EscapeText(&b, []byte(s))
		return b.String()
	}
	trigger := ""
	if atSignIn {
		trigger = "<LogonTrigger><UserId>" + user + "</UserId></LogonTrigger>"
	}
	// Priority 5 is what programs normally get; tasks otherwise get less, which
	// the pointer would show. Read and execute rights let the person start the
	// task without being asked.
	def := `<?xml version="1.0"?>
<Task version="1.3" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
<RegistrationInfo>
<Description>Lets Seam control programs that run as administrator. Turn this off in Seam.</Description>
<SecurityDescriptor>D:(A;;FA;;;BA)(A;;FA;;;SY)(A;;FRFX;;;` + user + `)</SecurityDescriptor>
</RegistrationInfo>
<Triggers>` + trigger + `</Triggers>
<Principals><Principal id="Author">
<UserId>` + user + `</UserId><LogonType>InteractiveToken</LogonType><RunLevel>HighestAvailable</RunLevel>
</Principal></Principals>
<Settings>
<MultipleInstancesPolicy>Parallel</MultipleInstancesPolicy>
<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
<Priority>5</Priority>
</Settings>
<Actions Context="Author"><Exec><Command>` + text(exe) + `</Command><Arguments>-background</Arguments></Exec></Actions>
</Task>`
	file := filepath.Join(filepath.Dir(exe), "task.xml") // only administrators can write there
	if err := os.WriteFile(file, []byte(def), 0o600); err != nil {
		return err
	}
	defer os.Remove(file)
	_, err = schtasks("/create", "/tn", taskName, "/xml", file, "/f")
	return err
}

// startTask starts Seam as administrator. This process must have let go of the
// claim before.
func startTask(open bool) error {
	if _, err := schtasks("/run", "/tn", taskName); err != nil {
		return err
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if h := trayWindow(); h != 0 {
			if open {
				openOther(h)
			}
			return nil
		}
	}
	return errors.New("the task did not start Seam")
}

// ---- Setting it up

// install needs administrator rights.
func install(atSignIn bool) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err := installedPath()
	if err != nil {
		return err
	}
	if !strings.EqualFold(self, exe) {
		if err := replace(exe, self); err != nil {
			return err
		}
	}
	if err := addService(exe); err != nil {
		return err
	}
	return saveTask(exe, atSignIn)
}

// replace also works while the old program is running.
func replace(exe, with string) error {
	if err := os.MkdirAll(filepath.Dir(exe), 0o755); err != nil {
		return err
	}
	b, err := os.ReadFile(with)
	if err != nil {
		return err
	}
	fresh, old := exe+".new", exe+".old"
	if err := os.WriteFile(fresh, b, 0o755); err != nil {
		return err
	}
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(fresh, exe); err != nil {
		return err
	}
	os.Remove(old) // fails while it runs; then it goes the next time
	return nil
}

// upToDate reports whether the installed program is this one.
func upToDate() bool {
	self, err := os.Executable()
	if err != nil {
		return true
	}
	exe, err := installedPath()
	if err != nil || strings.EqualFold(self, exe) {
		return true
	}
	a, errA := os.ReadFile(self)
	b, errB := os.ReadFile(exe)
	return errA == nil && errB == nil && bytes.Equal(a, b)
}

var (
	errDeclined = errors.New("not allowed")
	errAccount  = errors.New("this Windows account is not an administrator")
)

const (
	exitFailed  = 1
	exitAccount = 3
)

// allow makes Seam start as administrator from now on. Windows asks first, over
// the given window, unless this process has the rights already.
func allow(over uintptr, atSignIn bool) error {
	if isAdmin() {
		return install(atSignIn)
	}
	user, err := userID()
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return runAsAdmin(over, exe, fmt.Sprintf("-install %s -signin=%v", user, atSignIn))
}

// installFor is the part of allow that runs after Windows has asked.
func installFor(user string, atSignIn bool) {
	// Someone else's password makes Seam run as them, not as this person.
	if me, err := userID(); err != nil || me != user {
		os.Exit(exitAccount)
	}
	if err := install(atSignIn); err != nil {
		if f, e := os.OpenFile(logPath(), os.O_APPEND|os.O_WRONLY, 0); e == nil {
			log.SetOutput(f)
		}
		log.Printf("setting up administrator rights: %v", err)
		os.Exit(exitFailed)
	}
	os.Exit(0)
}

// runAsAdmin waits until the program has ended.
func runAsAdmin(over uintptr, exe, args string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if win.CoInitializeEx(0, win.COINIT_APARTMENTTHREADED|win.COINIT_DISABLE_OLE1DDE) == nil {
		defer win.CoUninitialize()
	}
	const keepProcess, noAsync = 0x40, 0x100
	info := struct {
		size, mask            uint32
		hwnd                  uintptr
		verb, file, args, dir *uint16
		show                  int32
		instance, ids         uintptr
		class                 *uint16
		classKey              uintptr
		hotKey                uint32
		iconOrMonitor         uintptr
		process               win.Handle
	}{mask: keepProcess | noAsync, hwnd: over, verb: wide("runas"), file: wide(exe), args: wide(args), show: 1}
	info.size = uint32(unsafe.Sizeof(info))
	if r, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if err == win.ERROR_CANCELLED {
			return errDeclined
		}
		return err
	}
	defer win.CloseHandle(info.process)
	win.WaitForSingleObject(info.process, win.INFINITE)
	var code uint32
	win.GetExitCodeProcess(info.process, &code)
	switch code {
	case 0:
		return nil
	case exitAccount:
		return errAccount
	}
	return errors.New("Seam could not be set up; the log says why")
}

// disallow needs administrator rights, which Seam has when this is on.
func disallow() error {
	if err := removeService(); err != nil {
		return err
	}
	_, err := schtasks("/delete", "/tn", taskName, "/f")
	return err
}

// ---- Leaving the rights behind

// asPerson makes a command run with the rights that programs normally have. What
// Seam opens, such as the log, must not get to run as administrator with it.
// Explorer has those rights, and children get what their parent has.
func asPerson(c *exec.Cmd) (done func(), err error) {
	if !isAdmin() {
		return func() {}, nil
	}
	var explorer uint32
	win.GetWindowThreadProcessId(win.GetShellWindow(), &explorer)
	return asChildOf(explorer, c)
}

func asChildOf(pid uint32, c *exec.Cmd) (done func(), err error) {
	h, err := win.OpenProcess(win.PROCESS_CREATE_PROCESS|win.PROCESS_DUP_HANDLE, false, pid)
	if err != nil {
		return func() {}, fmt.Errorf("parent process: %w", err)
	}
	c.SysProcAttr = &syscall.SysProcAttr{ParentProcess: syscall.Handle(h)}
	return func() { win.CloseHandle(h) }, nil
}

// startNormally starts Seam without administrator rights. This process must have
// let go of the claim before.
func startNormally() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(exe)
	done, err := asPerson(c)
	defer done()
	if err != nil {
		return err
	}
	return c.Start()
}

// acceptFromPrograms lets normal programs, such as Explorer and a second Seam,
// send these messages to a window of a Seam that runs as administrator.
func acceptFromPrograms(hwnd uintptr, messages ...uint32) {
	const accept = 1
	for _, m := range messages {
		user32.NewProc("ChangeWindowMessageFilterEx").Call(hwnd, uintptr(m), accept, 0)
	}
}
