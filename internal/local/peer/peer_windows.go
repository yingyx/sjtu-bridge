// Package peer verifies local Broker addresses, files and pipe handles.
package peer

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func SID() (string, error) {
	t, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		return "", e
	}
	return t.User.Sid.String(), nil
}
func Descriptor() (string, error) {
	s, e := SID()
	return "O:" + s + "D:P(A;;FA;;;" + s + ")(A;;FA;;;SY)", e
}
func Endpoint() (string, error) { s, e := SID(); return `\\.\pipe\sjtu-bridge-v1-` + s, e }

func Check(path string) error {
	st, e := os.Lstat(path)
	if e != nil {
		return e
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("reparse point denied")
	}
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return e
	}
	a, e := windows.GetFileAttributes(p)
	if e != nil {
		return e
	}
	if a&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return errors.New("reparse point denied")
	}
	sd, e := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e != nil {
		return e
	}
	return checkDescriptor(sd)
}
func checkDescriptor(sd *windows.SECURITY_DESCRIPTOR) error {
	s, e := SID()
	if e != nil {
		return e
	}
	owner, _, e := sd.Owner()
	if e != nil || owner.String() != s {
		return errors.New("unsafe owner")
	}
	// Exact protected allow-list: reject inherited or extra ACEs, including deny ACEs.
	want, e := Descriptor()
	if e != nil {
		return e
	}
	expected, e := windows.SecurityDescriptorFromString(want)
	if e != nil {
		return e
	}
	got := sd.String()
	exp := expected.String()
	if !strings.Contains(got, "D:P") || !strings.Contains(got, "(") || got[strings.Index(got, "("):] != exp[strings.Index(exp, "("):] {
		return errors.New("unsafe ACL")
	}
	return nil
}

func CheckHandle(h windows.Handle) error {
	sd, e := windows.GetSecurityInfo(h, windows.SE_KERNEL_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if e == nil {
		e = checkDescriptor(sd)
	}
	return e
}

// Dial opens only the already validated local pipe. Use the Go runtime's
// pollable file support so the relay needs no listener or network stack.
func Dial(ctx context.Context, endpoint string) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(endpoint)
	if err != nil {
		return nil, err
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if errors.Is(err, windows.ERROR_PIPE_BUSY) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(10 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		if err := CheckHandle(h); err != nil {
			windows.CloseHandle(h)
			return nil, err
		}
		return os.NewFile(uintptr(h), "sjtu-broker"), nil
	}
}
