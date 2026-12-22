//go:build windows

package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procSHFileOperationW = windows.NewLazySystemDLL("shell32.dll").NewProc("SHFileOperationW")

// shFileOpStruct is SHFILEOPSTRUCTW with 64-bit alignment.
type shFileOpStruct struct {
	hwnd                  uintptr
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

const (
	foDelete           = 0x3
	fofSilent          = 0x4
	fofNoConfirmation  = 0x10
	fofAllowUndo       = 0x40
	fofNoErrorUI       = 0x400
	fofWantNukeWarning = 0x4000
	driveFixed         = 3
)

// Trash moves a file or folder to the Recycle Bin (system design §3.10).
// Only fixed drives have one; elsewhere it fails and nothing is deleted. If
// Windows can't recycle it (too big for the Recycle Bin), it asks before
// deleting anything, and answering no fails the call.
//
// It clears the read-only mark of every file inside first: git makes its
// packs and objects read-only, and Windows refuses to recycle a folder that
// holds read-only files (0x78, access denied).
func Trash(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	root, err := windows.UTF16PtrFromString(filepath.VolumeName(abs) + `\`)
	if err != nil {
		return err
	}
	if t := windows.GetDriveType(root); t != driveFixed {
		return fmt.Errorf("the drive of %s has no Recycle Bin", abs)
	}
	if err := clearReadOnly(abs); err != nil {
		return err
	}
	from, err := syscall.UTF16FromString(abs)
	if err != nil {
		return err
	}
	from = append(from, 0) // a double-null-terminated list of one
	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI | fofWantNukeWarning,
	}
	r, _, _ := procSHFileOperationW.Call(uintptr(unsafe.Pointer(&op)))
	if r != 0 {
		return fmt.Errorf("the Recycle Bin refused %s (code %#x)", abs, r)
	}
	if op.fAnyOperationsAborted != 0 {
		return errors.New("moving to the Recycle Bin was cancelled")
	}
	return nil
}

// clearReadOnly makes every file at or under root writable. Links are left
// alone, and not followed.
func clearReadOnly(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil || info.Mode().Perm()&0o200 != 0 {
			return err
		}
		return os.Chmod(p, 0o644)
	})
}
