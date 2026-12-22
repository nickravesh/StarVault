//go:build windows

package platform

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	advapi32       = windows.NewLazySystemDLL("advapi32.dll")
	procCredWrite  = advapi32.NewProc("CredWriteW")
	procCredRead   = advapi32.NewProc("CredReadW")
	procCredDelete = advapi32.NewProc("CredDeleteW")
	procCredFree   = advapi32.NewProc("CredFree")
)

const (
	credTypeGeneric         = 1
	credPersistLocalMachine = 2 // this user, on this computer
)

// credential is CREDENTIALW.
type credential struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        windows.Filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

// systemSecret is a generic credential in Windows Credential Manager.
type systemSecret struct{ n SecretName }

func (s systemSecret) target() (*uint16, error) {
	return windows.UTF16PtrFromString(s.n.Service + "/" + s.n.Account)
}

func (s systemSecret) Get() (string, error) {
	target, err := s.target()
	if err != nil {
		return "", err
	}
	var c *credential
	r, _, err := procCredRead.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&c)))
	if r == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return "", ErrNoSecret
		}
		return "", err
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(c)))
	if c.CredentialBlobSize == 0 || c.CredentialBlob == nil {
		return "", ErrNoSecret
	}
	return string(unsafe.Slice(c.CredentialBlob, c.CredentialBlobSize)), nil
}

func (s systemSecret) Set(secret string) error {
	if secret == "" {
		return errors.New("nothing to store")
	}
	target, err := s.target()
	if err != nil {
		return err
	}
	user, err := windows.UTF16PtrFromString(s.n.Account)
	if err != nil {
		return err
	}
	comment, err := windows.UTF16PtrFromString(s.n.Label)
	if err != nil {
		return err
	}
	blob := []byte(secret)
	c := credential{Type: credTypeGeneric, TargetName: target, Comment: comment, CredentialBlobSize: uint32(len(blob)),
		CredentialBlob: &blob[0], Persist: credPersistLocalMachine, UserName: user}
	if r, _, err := procCredWrite.Call(uintptr(unsafe.Pointer(&c)), 0); r == 0 {
		return err
	}
	return nil
}

func (s systemSecret) Delete() error {
	target, err := s.target()
	if err != nil {
		return err
	}
	if r, _, err := procCredDelete.Call(uintptr(unsafe.Pointer(target)), credTypeGeneric, 0); r == 0 && !errors.Is(err, windows.ERROR_NOT_FOUND) {
		return err
	}
	return nil
}
