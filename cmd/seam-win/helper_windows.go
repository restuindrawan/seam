package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	win "golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Windows shows its permission prompts and the lock screen on a desktop of their
// own, where only its own system account gets in. When Seam may run as
// administrator, it has a helper with that account, which repeats the input that
// Windows refuses from Seam itself:
//
//	Seam -> service -> helper    each starts the next
//	Seam ------------> helper    input, through a pipe
//
// The service is there because Windows gives that account to nothing else. It
// ends once it has started the helper in the person's session, and the helper
// ends with Seam. All it can do is make input.

const serviceName = "SeamInput"

var (
	procOpenInputDesktop = user32.NewProc("OpenInputDesktop")
	procSetThreadDesktop = user32.NewProc("SetThreadDesktop")
	procCloseDesktop     = user32.NewProc("CloseDesktop")
)

// pipeName is in a place where only administrators can make pipes, so no other
// program can pretend to be Seam or listen to what is typed.
func pipeName(session uint32) *uint16 {
	return wide(fmt.Sprintf(`\\.\pipe\ProtectedPrefix\Administrators\Seam-%d`, session))
}

func ownSession() (session uint32, err error) {
	err = win.ProcessIdToSessionId(win.GetCurrentProcessId(), &session)
	return session, err
}

// ---- In Seam

type helper struct {
	ready  atomic.Bool
	inputs chan input
}

var theHelper = helper{inputs: make(chan input, 256)}

// repeat passes on input that Windows refused.
func (h *helper) repeat(in *input) bool {
	if !h.ready.Load() {
		return false
	}
	select {
	case h.inputs <- *in:
		return true
	default:
		return false
	}
}

// keep has a helper running for as long as Seam does.
func (h *helper) keep() {
	for ; ; time.Sleep(10 * time.Second) {
		log.Printf("the helper for permission prompts: %v", h.serve())
	}
}

func (h *helper) serve() error {
	session, err := ownSession()
	if err != nil {
		return err
	}
	onlySystem, err := win.SecurityDescriptorFromString("D:P(A;;GA;;;SY)")
	if err != nil {
		return err
	}
	access := win.SecurityAttributes{SecurityDescriptor: onlySystem}
	access.Length = uint32(unsafe.Sizeof(access))
	pipe, err := win.CreateNamedPipe(pipeName(session), win.PIPE_ACCESS_OUTBOUND|win.FILE_FLAG_FIRST_PIPE_INSTANCE,
		win.PIPE_TYPE_BYTE|win.PIPE_REJECT_REMOTE_CLIENTS, 1, 1<<16, 0, 0, &access)
	if err != nil {
		return fmt.Errorf("pipe: %w", err)
	}
	defer win.CloseHandle(pipe)

	if err := startService(session); err != nil {
		return err
	}
	late := time.AfterFunc(10*time.Second, func() {
		log.Printf("the helper for permission prompts has not started: %v", serviceResult())
	})
	err = win.ConnectNamedPipe(pipe, nil)
	late.Stop()
	if err != nil && err != win.ERROR_PIPE_CONNECTED {
		return err
	}
	for len(h.inputs) > 0 { // meant for an earlier helper
		<-h.inputs
	}
	h.ready.Store(true)
	defer h.ready.Store(false)
	log.Print("ready for permission prompts")
	for in := range h.inputs {
		var n uint32
		if err := win.WriteFile(pipe, in.bytes(), &n, nil); err != nil {
			return err
		}
	}
	return nil
}

func (in *input) bytes() []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(in)), unsafe.Sizeof(*in))
}

// ---- The service

func withService(do func(*mgr.Service) error) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("services: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return fmt.Errorf("service: %w", err)
	}
	defer s.Close()
	return do(s)
}

func startService(session uint32) error {
	return withService(func(s *mgr.Service) error { return s.Start(strconv.Itoa(int(session))) })
}

// serviceResult tells how the service ended.
func serviceResult() (result error) {
	err := withService(func(s *mgr.Service) error {
		status, err := s.Query()
		result = syscall.Errno(status.Win32ExitCode)
		return err
	})
	if err != nil {
		return err
	}
	return result
}

// addService and removeService need administrator rights. exe must be where only
// administrators can change it.
func addService(exe string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("services: %w", err)
	}
	defer m.Disconnect()
	s, err := m.CreateService(serviceName, exe, mgr.Config{
		DisplayName: "Seam input",
		Description: "Lets Seam control Windows' permission prompts and the lock screen. Turn this off in Seam.",
		StartType:   mgr.StartManual,
	}, "-service")
	if errors.Is(err, win.ERROR_SERVICE_EXISTS) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("adding the service: %w", err)
	}
	return s.Close()
}

func removeService() error {
	err := withService((*mgr.Service).Delete)
	if errors.Is(err, win.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	return err
}

// starter is what the service does.
type starter struct{}

func (starter) Execute(args []string, _ <-chan svc.ChangeRequest, status chan<- svc.Status) (specific bool, code uint32) {
	status <- svc.Status{State: svc.StartPending}
	err := errors.New("no session")
	if len(args) == 2 { // the first is the name of the service
		var session uint64
		if session, err = strconv.ParseUint(args[1], 10, 32); err == nil {
			err = startHelper(uint32(session))
		}
	}
	status <- svc.Status{State: svc.Running}
	var known syscall.Errno
	switch {
	case err == nil:
		return false, 0
	case errors.As(err, &known):
		return false, uint32(known)
	}
	return false, uint32(win.ERROR_INVALID_PARAMETER)
}

// startHelper starts this program with the account of the service, but in the
// session of a person: a service cannot reach any desktop from its own.
func startHelper(session uint32) error {
	var own, token win.Token
	if err := win.OpenProcessToken(win.CurrentProcess(), win.TOKEN_DUPLICATE, &own); err != nil {
		return err
	}
	defer own.Close()
	if err := win.DuplicateTokenEx(own, win.MAXIMUM_ALLOWED, nil, win.SecurityIdentification, win.TokenPrimary, &token); err != nil {
		return err
	}
	defer token.Close()
	if err := win.SetTokenInformation(token, win.TokenSessionId, (*byte)(unsafe.Pointer(&session)), uint32(unsafe.Sizeof(session))); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	start := win.StartupInfo{Desktop: wide(`winsta0\default`)}
	start.Cb = uint32(unsafe.Sizeof(start))
	var started win.ProcessInformation
	if err := win.CreateProcessAsUser(token, wide(exe), wide(`"`+exe+`" -helper`), nil, nil, false, 0, nil, nil, &start, &started); err != nil {
		return err
	}
	win.CloseHandle(started.Thread)
	return win.CloseHandle(started.Process)
}

// ---- In the helper

// helperMain leaves a log next to the program, since the helper has no person
// whose folder it could use.
func helperMain() {
	exe, err := os.Executable()
	if err == nil {
		openLog(filepath.Join(filepath.Dir(exe), "helper.log"))
	}
	ended := make(chan error)
	// Not on the first thread: the browser engine's library has prepared that one
	// for windows, and such a thread cannot change desktops.
	go func() {
		runtime.LockOSThread()
		ended <- help()
	}()
	log.Printf("ended: %v", <-ended)
}

// help performs what comes through the pipe until Seam ends.
func help() error {
	session, err := ownSession()
	if err != nil {
		return err
	}
	const hideAccount = win.SECURITY_SQOS_PRESENT | win.SECURITY_IDENTIFICATION
	h, err := win.CreateFile(pipeName(session), win.GENERIC_READ, 0, nil, win.OPEN_EXISTING, hideAccount, 0)
	if err != nil {
		return fmt.Errorf("pipe: %w", err)
	}
	pipe := os.NewFile(uintptr(h), "Seam")
	defer pipe.Close()
	log.Print("ready")
	var desktop uintptr
	failing := false
	for {
		var in input
		if _, err := io.ReadFull(pipe, in.bytes()); err != nil {
			return err
		}
		err := in.perform()
		if err != nil {
			if desktop, err = follow(desktop); err == nil {
				err = in.perform()
			}
		}
		if failed := err != nil; failed != failing {
			failing = failed
			log.Printf("input: %v", err)
		}
	}
}

// follow moves this thread from one desktop to the one that is shown now.
func follow(from uintptr) (to uintptr, err error) {
	const everything = 0x02000000 // that is allowed
	to, _, err = procOpenInputDesktop.Call(0, 0, everything)
	if to == 0 {
		return from, fmt.Errorf("opening the desktop: %w", err)
	}
	if ok, _, err := procSetThreadDesktop.Call(to); ok == 0 {
		procCloseDesktop.Call(to)
		return from, fmt.Errorf("changing desktops: %w", err)
	}
	if from != 0 {
		procCloseDesktop.Call(from)
	}
	return to, nil
}
