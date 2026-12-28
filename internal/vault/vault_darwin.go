//go:build darwin && !ios && cgo

package vault

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <Security/Security.h>

// Keep automatic logins separate from legacy migration in the local keychain.
static OSStatus sshQuery(_GoString_ account, int automatic, CFMutableDictionaryRef *out) {
    SecKeychainRef keychain = NULL;
#pragma clang diagnostic push
#pragma clang diagnostic ignored "-Wdeprecated-declarations"
    OSStatus status = SecKeychainCopyDefault(&keychain);
#pragma clang diagnostic pop
    if (status != errSecSuccess) return status;

    const void *items[] = {keychain};
    CFArrayRef list = CFArrayCreate(NULL, items, 1, &kCFTypeArrayCallBacks);
    CFRelease(keychain);
    if (!list) return errSecAllocate;

    CFStringRef name = CFStringCreateWithBytes(NULL, (const UInt8 *)_GoStringPtr(account),
        _GoStringLen(account), kCFStringEncodingUTF8, false);
    if (!name || CFStringGetLength(name) == 0) {
        if (name) CFRelease(name);
        CFRelease(list);
        return errSecParam;
    }

    // Omitting kSecAttrSynchronizable matches only non-synchronizable items;
    // specifying that key precludes kSecMatchSearchList (SecItem.h).
    CFMutableDictionaryRef query = CFDictionaryCreateMutable(NULL, 0,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    if (query) {
        CFDictionarySetValue(query, kSecClass, kSecClassGenericPassword);
        CFDictionarySetValue(query, kSecAttrService, automatic ? CFSTR("app.aplaresearch.desktop.ssh.auto") : CFSTR("app.aplaresearch.desktop.ssh"));
        CFDictionarySetValue(query, kSecAttrAccount, name);
        CFDictionarySetValue(query, kSecMatchSearchList, list);
    }
    CFRelease(name);
    CFRelease(list);
    *out = query;
    return query ? errSecSuccess : errSecAllocate;
}

static OSStatus sshGet(_GoString_ account, int automatic, CFDataRef *data) {
    CFMutableDictionaryRef query;
    OSStatus status = sshQuery(account, automatic, &query);
    if (status != errSecSuccess) return status;
    CFDictionarySetValue(query, kSecMatchLimit, kSecMatchLimitOne);
    CFDictionarySetValue(query, kSecReturnData, kCFBooleanTrue);
    CFTypeRef result = NULL;
    status = SecItemCopyMatching(query, &result);
    CFRelease(query);
    if (status == errSecSuccess && (!result || CFGetTypeID(result) != CFDataGetTypeID())) {
        status = errSecDecode;
    }
    if (status == errSecSuccess) *data = (CFDataRef)result;
    else if (result) CFRelease(result);
    return status;
}
// Each write uses a fresh account. Never overwrite an item referenced by another window.
static OSStatus sshAdd(_GoString_ account, const UInt8 *bytes, CFIndex length) {
    CFMutableDictionaryRef query;
    OSStatus status = sshQuery(account, 1, &query);
    if (status != errSecSuccess) return status;
    CFArrayRef list = CFDictionaryGetValue(query, kSecMatchSearchList);
    CFDictionarySetValue(query, kSecUseKeychain, CFArrayGetValueAtIndex(list, 0));
    CFDictionaryRemoveValue(query, kSecMatchSearchList);
    CFDataRef data = CFDataCreate(NULL, bytes, length);
    if (data) {
        CFDictionarySetValue(query, kSecValueData, data);
        status = SecItemAdd(query, NULL);
        CFRelease(data);
    } else status = errSecAllocate;
    CFRelease(query);
    return status;
}

static OSStatus sshDelete(_GoString_ account) {
    CFMutableDictionaryRef query;
    OSStatus status = sshQuery(account, 1, &query);
    if (status != errSecSuccess) return status;
    status = SecItemDelete(query);
    CFRelease(query);
    return status;
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

// Available reports build support without opening the user's keychain.
func Available() bool { return true }

func statusError(status C.OSStatus) error {
	switch status {
	case C.errSecSuccess:
		return nil
	case C.errSecItemNotFound:
		return ErrNotFound
	default:
		return fmt.Errorf("SSH keychain OSStatus %d", status)
	}
}

func get(account string) (string, error) {
	value, err := keychainRead(account, 0)
	defer clear(value)
	return string(value), err
}

func keychainRead(account string, automatic C.int) ([]byte, error) {
	var data C.CFDataRef
	if err := statusError(C.sshGet(account, automatic, &data)); err != nil {
		return nil, err
	}
	defer C.CFRelease(C.CFTypeRef(data))
	return C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(C.CFDataGetLength(data))), nil
}

const DeviceAvailable = true

func DeviceGet(account string) ([]byte, error) { return keychainRead(account, 1) }

func DevicePut(account string, value []byte) error {
	return statusError(C.sshAdd(account, (*C.UInt8)(unsafe.Pointer(unsafe.SliceData(value))), C.CFIndex(len(value))))
}

func DeviceDelete(account string) error { return statusError(C.sshDelete(account)) }
