//go:build darwin

package platform

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>

// sv_trash moves path to the Trash of its volume. It returns NULL on
// success, or an error message the caller frees.
static char *sv_trash(const char *path) {
	@autoreleasepool {
		NSURL *url = [NSURL fileURLWithPath:[NSString stringWithUTF8String:path]];
		NSError *err = nil;
		if ([[NSFileManager defaultManager] trashItemAtURL:url resultingItemURL:nil error:&err]) {
			return NULL;
		}
		NSString *msg = err != nil ? [err localizedDescription] : @"the Trash refused it";
		return strdup([msg UTF8String]);
	}
}
*/
import "C"

import (
	"errors"
	"path/filepath"
	"unsafe"
)

// Trash moves a file or folder to the system Trash (system design §3.10):
// on macOS the Finder Trash of its volume. It fails, and nothing is
// deleted, where the volume has no Trash.
func Trash(path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	cs := C.CString(abs)
	defer C.free(unsafe.Pointer(cs))
	if msg := C.sv_trash(cs); msg != nil {
		defer C.free(unsafe.Pointer(msg))
		return errors.New(C.GoString(msg))
	}
	return nil
}
