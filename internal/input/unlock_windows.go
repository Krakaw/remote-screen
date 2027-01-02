package input

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	unlockName = "RemoteScreenUnlock"
	unlockPipe = `\\.\pipe\RemoteScreenUnlock`
	// Signed-in users may read and write, but not create a pipe instance,
	// which would let another program impersonate the service.
	unlockAccess = "D:P(A;;GA;;;SY)(A;;0x12019b;;;IU)"
)

var (
	kernel32         = windows.NewLazySystemDLL("kernel32.dll")
	clientSession    = kernel32.NewProc("GetNamedPipeClientSessionId")
	serverSession    = kernel32.NewProc("GetNamedPipeServerSessionId")
	setThreadDesktop = user32.NewProc("SetThreadDesktop")
)

// Unlock manages the optional service that types on the lock screen. Windows
// only lets a SYSTEM process in the user's session reach that desktop.
func Unlock(args []string) error {
	switch {
	case len(args) == 1 && args[0] == "install":
		return unlockSetup(installUnlock)
	case len(args) == 1 && args[0] == "uninstall":
		return unlockSetup(uninstallUnlock)
	case len(args) == 1 && args[0] == "service":
		return svc.Run(unlockName, unlockService{})
	case len(args) == 3 && args[0] == "helper":
		return unlockHelper(args[1], args[2])
	}
	return errors.New("Use unlock install or unlock uninstall")
}

func unlockSetup(run func(*mgr.Mgr, string) error) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errors.New("Run this command in a terminal opened with Run as administrator")
	}
	programs, err := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0)
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	return run(m, filepath.Join(programs, "Remote Screen", "remote-screen-unlock.exe"))
}

// The service runs as SYSTEM, so its copy must live where only an
// administrator can replace it, unlike the portable app.
func installUnlock(m *mgr.Mgr, path string) error {
	s, err := m.OpenService(unlockName)
	if err == nil {
		defer s.Close()
		if err := stopUnlock(s); err != nil {
			return err
		}
	} else if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return err
	}
	if err := copySelf(path); err != nil {
		return err
	}
	if s == nil {
		s, err = m.CreateService(unlockName, path, mgr.Config{
			DisplayName: "Remote Screen Unlock",
			Description: "Lets a paired Mac type on this PC's lock screen.",
			StartType:   mgr.StartAutomatic,
		}, "unlock", "service")
		if err != nil {
			return err
		}
		defer s.Close()
	}
	// An earlier install may have left the event source behind.
	eventlog.InstallAsEventCreate(unlockName, eventlog.Error)
	if err := s.Start(); err != nil {
		return err
	}
	if err := waitUnlock(s, svc.Running); err != nil {
		return err
	}
	fmt.Println("Installed. A Mac sharing its keyboard with this PC can now unlock it.")
	return nil
}

func uninstallUnlock(m *mgr.Mgr, path string) error {
	s, err := m.OpenService(unlockName)
	if err != nil {
		return err
	}
	defer s.Close()
	if err := stopUnlock(s); err != nil {
		return err
	}
	if err := s.Delete(); err != nil {
		return err
	}
	eventlog.Remove(unlockName)
	if err := retryBusy(func() error { return os.Remove(path) }); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	os.Remove(filepath.Dir(path))
	fmt.Println("Uninstalled. The lock screen needs this PC's own keyboard again.")
	return nil
}

func stopUnlock(s *mgr.Service) error {
	if _, err := s.Control(svc.Stop); errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
		return nil
	} else if err != nil {
		return err
	}
	return waitUnlock(s, svc.Stopped)
}

func waitUnlock(s *mgr.Service, want svc.State) error {
	for range 50 {
		status, err := s.Query()
		if err != nil {
			return err
		}
		if status.State == want {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("The unlock service did not respond. Check Event Viewer and try again.")
}

// A helper can briefly outlive the service and keep its executable open.
func retryBusy(f func() error) error {
	var err error
	for range 20 {
		if err = f(); err == nil || errors.Is(err, os.ErrNotExist) {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
	return err
}

func copySelf(path string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if from, err := os.Stat(exe); err != nil {
		return err
	} else if to, err := os.Stat(path); err == nil && os.SameFile(from, to) {
		return nil
	}
	src, err := os.Open(exe)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	var dst *os.File
	if err := retryBusy(func() error { dst, err = os.Create(path); return err }); err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close())
}

type unlockService struct{}

func (unlockService) Execute(_ []string, requests <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	failed := make(chan error, 1)
	pipe, err := newUnlockPipe(windows.FILE_FLAG_FIRST_PIPE_INSTANCE)
	if err != nil {
		logUnlock(err)
		return true, 1
	}
	go func() { failed <- acceptUnlock(pipe) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-failed:
			logUnlock(err)
			return true, 2
		case r := <-requests:
			switch r.Cmd {
			case svc.Interrogate:
				status <- r.CurrentStatus
			case svc.Stop, svc.Shutdown:
				return false, 0
			}
		}
	}
}

func logUnlock(err error) {
	if l, openErr := eventlog.Open(unlockName); openErr == nil {
		l.Error(1, err.Error())
		l.Close()
	}
}

func newUnlockPipe(flags uint32) (windows.Handle, error) {
	sd, err := windows.SecurityDescriptorFromString(unlockAccess)
	if err != nil {
		return 0, err
	}
	name, err := windows.UTF16PtrFromString(unlockPipe)
	if err != nil {
		return 0, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	return windows.CreateNamedPipe(name, windows.PIPE_ACCESS_DUPLEX|flags,
		windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, windows.PIPE_UNLIMITED_INSTANCES, 4096, 4096, 0, &sa)
}

func acceptUnlock(pipe windows.Handle) error {
	for {
		err := windows.ConnectNamedPipe(pipe, nil)
		// Always hold an instance, so no other program can claim the name.
		next, nextErr := newUnlockPipe(0)
		if nextErr != nil {
			return nextErr
		}
		if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
			go func(pipe windows.Handle) {
				defer windows.CloseHandle(pipe)
				if err := startUnlockHelper(pipe); err != nil {
					logUnlock(err)
				}
			}(pipe)
		} else {
			windows.CloseHandle(pipe)
		}
		pipe = next
	}
}

// Runs this executable as SYSTEM on the client session's lock screen, and
// waits for it to exit. Handles cannot be inherited across sessions, so the
// helper duplicates the pipe out of this process instead.
func startUnlockHelper(pipe windows.Handle) error {
	var session uint32
	if ok, _, err := clientSession.Call(uintptr(pipe), uintptr(unsafe.Pointer(&session))); ok == 0 {
		return err
	}
	if !sessionLocked(session) {
		return nil
	}
	var own, token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_DUPLICATE|windows.TOKEN_QUERY, &own); err != nil {
		return err
	}
	defer own.Close()
	if err := windows.DuplicateTokenEx(own, windows.MAXIMUM_ALLOWED, nil, windows.SecurityImpersonation, windows.TokenPrimary, &token); err != nil {
		return err
	}
	defer token.Close()
	if err := windows.SetTokenInformation(token, windows.TokenSessionId, (*byte)(unsafe.Pointer(&session)), 4); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine([]string{
		exe, "unlock", "helper", strconv.Itoa(os.Getpid()), strconv.FormatUint(uint64(pipe), 10)}))
	if err != nil {
		return err
	}
	desktop, err := windows.UTF16PtrFromString(`winsta0\winlogon`)
	if err != nil {
		return err
	}
	start := windows.StartupInfo{Desktop: desktop}
	start.Cb = uint32(unsafe.Sizeof(start))
	var p windows.ProcessInformation
	if err := windows.CreateProcessAsUser(token, nil, command, nil, nil, false, windows.CREATE_NO_WINDOW, nil, nil, &start, &p); err != nil {
		return err
	}
	windows.CloseHandle(p.Thread)
	defer windows.CloseHandle(p.Process)
	_, err = windows.WaitForSingleObject(p.Process, windows.INFINITE)
	return err
}

func unlockHelper(parent, handle string) error {
	pid, err := strconv.ParseUint(parent, 10, 32)
	if err != nil {
		return err
	}
	remote, err := strconv.ParseUint(handle, 10, 64)
	if err != nil {
		return err
	}
	service, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err
	}
	var pipe windows.Handle
	if err := windows.DuplicateHandle(service, windows.Handle(remote), windows.CurrentProcess(), &pipe, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return err
	}
	locked := func() bool { return sessionLocked(currentSession) }
	// A blocked read would otherwise keep this process after an unlock or
	// after the service stops.
	go func() {
		for {
			time.Sleep(200 * time.Millisecond)
			if event, _ := windows.WaitForSingleObject(service, 0); event == windows.WAIT_OBJECT_0 || !locked() {
				os.Exit(0)
			}
		}
	}()
	f := os.NewFile(uintptr(pipe), "unlock")
	defer f.Close()
	// main keeps this goroutine on one thread, which SetThreadDesktop needs.
	var attached uintptr
	return serveUnlock(f, locked, func(record []byte) bool {
		desktop, _, _ := openInputDesktop.Call(0, 0, windows.MAXIMUM_ALLOWED)
		if desktop == 0 {
			return false
		}
		if ok, _, _ := setThreadDesktop.Call(desktop); ok == 0 {
			closeDesktop.Call(desktop)
			return false
		}
		if attached != 0 {
			closeDesktop.Call(attached)
		}
		attached = desktop
		var in mouseInput
		copy(unsafe.Slice((*byte)(unsafe.Pointer(&in)), inputRecord), record)
		n, _, _ := sendInput.Call(1, uintptr(unsafe.Pointer(&in)), inputRecord)
		return n == 1
	})
}

// dialUnlock returns ErrLocked when the service is missing or unavailable.
func dialUnlock(ctx context.Context) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(unlockPipe)
	if err != nil {
		return nil, err
	}
	// Ask only for the granted rights. GENERIC_WRITE includes creating
	// instances. Identification keeps the server from acting as this user.
	h, err := windows.CreateFile(name, windows.FILE_READ_DATA|windows.FILE_WRITE_DATA|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return nil, ErrLocked
	}
	f := os.NewFile(uintptr(h), "unlock")
	// Services live in session 0. Never send a password to a desktop program.
	session := ^uint32(0)
	ok, _, _ := serverSession.Call(uintptr(h), uintptr(unsafe.Pointer(&session)))
	stop := context.AfterFunc(ctx, func() { f.Close() })
	defer stop()
	if ok == 0 || session != 0 || f.SetDeadline(time.Now().Add(5*time.Second)) != nil || acknowledged(f) != nil {
		f.Close()
		return nil, ErrLocked
	}
	return f, nil
}

func askUnlock(f *os.File, in unsafe.Pointer) error {
	if err := f.SetDeadline(time.Now().Add(Timeout / 2)); err != nil {
		return err
	}
	if _, err := f.Write(unsafe.Slice((*byte)(in), inputRecord)); err != nil {
		return err
	}
	return acknowledged(f)
}
