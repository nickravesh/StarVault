//go:build darwin

package platform

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

static CFStringRef sv_str(const char *s) {
	return CFStringCreateWithCString(NULL, s, kCFStringEncodingUTF8);
}

// sv_query names a generic password item in the user's keychain.
static CFMutableDictionaryRef sv_query(const char *service, const char *account) {
	CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFStringRef s = sv_str(service), a = sv_str(account);
	CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(q, kSecAttrService, s);
	CFDictionarySetValue(q, kSecAttrAccount, a);
	CFRelease(s);
	CFRelease(a);
	return q;
}

static OSStatus sv_secret_set(const char *service, const char *account, const char *label, const void *data, int len) {
	CFMutableDictionaryRef q = sv_query(service, account);
	CFDataRef value = CFDataCreate(NULL, data, len);
	CFMutableDictionaryRef change = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	CFDictionarySetValue(change, kSecValueData, value);
	OSStatus st = SecItemUpdate(q, change);
	if (st == errSecItemNotFound) {
		CFStringRef l = sv_str(label);
		CFDictionarySetValue(q, kSecAttrLabel, l);
		CFDictionarySetValue(q, kSecValueData, value);
		st = SecItemAdd(q, NULL);
		CFRelease(l);
	}
	CFRelease(change);
	CFRelease(value);
	CFRelease(q);
	return st;
}

// sv_secret_get returns the item's bytes in *out, which the caller frees.
static OSStatus sv_secret_get(const char *service, const char *account, void **out, int *len) {
	CFMutableDictionaryRef q = sv_query(service, account);
	CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
	CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
	CFTypeRef found = NULL;
	OSStatus st = SecItemCopyMatching(q, &found);
	if (st == errSecSuccess && found != NULL && CFGetTypeID(found) == CFDataGetTypeID()) {
		*len = (int)CFDataGetLength((CFDataRef)found);
		*out = malloc(*len + 1);
		memcpy(*out, CFDataGetBytePtr((CFDataRef)found), *len);
	}
	if (found != NULL) CFRelease(found);
	CFRelease(q);
	return st;
}

static OSStatus sv_secret_delete(const char *service, const char *account) {
	CFMutableDictionaryRef q = sv_query(service, account);
	OSStatus st = SecItemDelete(q);
	CFRelease(q);
	return st;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// systemSecret is a generic password in the user's login keychain, which
// only StarVault can read without asking.
type systemSecret struct{ n SecretName }

func (s systemSecret) names() (service, account *C.char, free func()) {
	service, account = C.CString(s.n.Service), C.CString(s.n.Account)
	return service, account, func() {
		C.free(unsafe.Pointer(service))
		C.free(unsafe.Pointer(account))
	}
}

func keychainError(st C.OSStatus) error {
	if st == C.errSecSuccess {
		return nil
	}
	return fmt.Errorf("the Keychain answered %d", int(st))
}

func (s systemSecret) Get() (string, error) {
	service, account, free := s.names()
	defer free()
	var out unsafe.Pointer
	var n C.int
	st := C.sv_secret_get(service, account, &out, &n)
	if st == C.errSecItemNotFound {
		return "", ErrNoSecret
	}
	if err := keychainError(st); err != nil {
		return "", err
	}
	if out == nil {
		return "", ErrNoSecret
	}
	defer C.free(out)
	return string(C.GoBytes(out, n)), nil
}

func (s systemSecret) Set(secret string) error {
	service, account, free := s.names()
	defer free()
	label := C.CString(s.n.Label)
	defer C.free(unsafe.Pointer(label))
	data := C.CBytes([]byte(secret))
	defer C.free(data)
	return keychainError(C.sv_secret_set(service, account, label, data, C.int(len(secret))))
}

func (s systemSecret) Delete() error {
	service, account, free := s.names()
	defer free()
	st := C.sv_secret_delete(service, account)
	if st == C.errSecItemNotFound {
		return nil
	}
	return keychainError(st)
}
