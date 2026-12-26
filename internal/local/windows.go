//go:build windows

package local

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/Microsoft/go-winio"
	"github.com/yingyx/sjtu-bridge/internal/local/peer"
	"golang.org/x/sys/windows"
)

func KeyringUser() string       { s, _ := peer.SID(); return s }
func Endpoint() (string, error) { return peer.Endpoint() }
func Protect(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("reparse point denied")
	}
	s, e := peer.Descriptor()
	if e != nil {
		return e
	}
	sd, e := windows.SecurityDescriptorFromString(s)
	if e != nil {
		return e
	}
	d, _, e := sd.DACL()
	if e != nil {
		return e
	}
	owner, _, e := sd.Owner()
	if e != nil {
		return e
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, owner, nil, d, nil)
}
func Check(path string) error { return peer.Check(path) }
func Replace(from, to string) error {
	f, e := windows.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	t, e := windows.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	return windows.MoveFileEx(f, t, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

// MoveFileEx WRITE_THROUGH is the Windows replacement durability boundary.
func SyncDir(string) error { return nil }
func lockNamed(dir, name string) (func(), error) {
	p := filepath.Join(dir, name)
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = Protect(p); e != nil {
		f.Close()
		return nil, e
	}
	o := &windows.Overlapped{}
	e = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, o)
	if e != nil {
		f.Close()
		if errors.Is(e, windows.ERROR_LOCK_VIOLATION) {
			return nil, errBusy
		}
		return nil, e
	}
	return func() { windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, o); f.Close() }, nil
}
func detachBroker(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS}
}
func Listen(endpoint string) (net.Listener, error) {
	s, e := peer.Descriptor()
	if e != nil {
		return nil, e
	}
	// go-winio always sets FILE_PIPE_REJECT_REMOTE_CLIENTS.
	return winio.ListenPipe(endpoint, &winio.PipeConfig{SecurityDescriptor: s, InputBufferSize: 4096, OutputBufferSize: 4096})
}
func ListenSession(_ string) (net.Listener, string, error) {
	endpoint := `\\.\pipe\sjtu-bridge-sdk-` + Random()
	l, err := Listen(endpoint)
	return l, endpoint, err
}

func Dial(ctx context.Context, endpoint string) (net.Conn, error) {
	c, e := winio.DialPipeContext(ctx, endpoint)
	if e != nil {
		return nil, e
	}
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		c.Close()
		return nil, errors.New("pipe security handle unavailable")
	}
	e = peer.CheckHandle(windows.Handle(f.Fd()))
	if e != nil {
		c.Close()
		return nil, e
	}
	return c, nil
}
