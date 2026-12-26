//go:build darwin && !ios && cgo

package vault

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <Security/Security.h>

// Pin even updates and deletes to the default file-based keychain. Otherwise
// the system may search additional keychains in the user's search list.
static OSStatus sshQuery(_GoString_ account, CFMutableDictionaryRef *out) {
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
        CFDictionarySetValue(query, kSecAttrService, CFSTR("app.aplaresearch.desktop.ssh"));
        CFDictionarySetValue(query, kSecAttrAccount, name);
        CFDictionarySetValue(query, kSecMatchSearchList, list);
    }
    CFRelease(name);
    CFRelease(list);
    *out = query;
    return query ? errSecSuccess : errSecAllocate;
}

static OSStatus sshGet(_GoString_ account, CFDataRef *data) {
    CFMutableDictionaryRef query;
    OSStatus status = sshQuery(account, &query);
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

static OSStatus sshPut(_GoString_ account, _GoString_ password) {
    CFMutableDictionaryRef query;
    OSStatus status = sshQuery(account, &query);
    if (status != errSecSuccess) return status;
    CFDataRef data = CFDataCreate(NULL, (const UInt8 *)_GoStringPtr(password), _GoStringLen(password));
    if (!data) {
        CFRelease(query);
        return errSecAllocate;
    }
    const void *keys[] = {kSecValueData};
    const void *values[] = {data};
    CFDictionaryRef changes = CFDictionaryCreate(NULL, keys, values, 1,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    status = changes ? SecItemUpdate(query, changes) : errSecAllocate;
    if (changes) CFRelease(changes);
    if (status == errSecItemNotFound) {
        CFArrayRef list = CFDictionaryGetValue(query, kSecMatchSearchList);
        CFDictionarySetValue(query, kSecUseKeychain, CFArrayGetValueAtIndex(list, 0));
        CFDictionaryRemoveValue(query, kSecMatchSearchList);
        CFDictionarySetValue(query, kSecAttrSynchronizable, kCFBooleanFalse);
        CFDictionarySetValue(query, kSecValueData, data);
        status = SecItemAdd(query, NULL);
    }
    CFRelease(data);
    CFRelease(query);
    return status;
}

static OSStatus sshDelete(_GoString_ account) {
    CFMutableDictionaryRef query;
    OSStatus status = sshQuery(account, &query);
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
	var data C.CFDataRef
	if err := statusError(C.sshGet(account, &data)); err != nil {
		return "", err
	}
	defer C.CFRelease(C.CFTypeRef(data))
	bytes := unsafe.Slice((*byte)(unsafe.Pointer(C.CFDataGetBytePtr(data))), C.CFDataGetLength(data))
	return string(bytes), nil
}

func put(account, password string) error {
	return statusError(C.sshPut(account, password))
}

func remove(account string) error {
	return statusError(C.sshDelete(account))
}
