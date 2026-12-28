package vault

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	DeviceAvailable         = true
	credTypeGeneric         = 1
	credPersistLocalMachine = 2 // Current user across logins, without roaming.
)

var (
	advapi     = windows.NewLazySystemDLL("advapi32.dll")
	credRead   = advapi.NewProc("CredReadW")
	credWrite  = advapi.NewProc("CredWriteW")
	credDelete = advapi.NewProc("CredDeleteW")
	credFree   = advapi.NewProc("CredFree")
)

// CREDENTIALW from wincred.h. Generic credential blobs are opaque bytes.
type credential struct {
	flags, kind     uint32
	target, comment *uint16
	lastWritten     windows.Filetime
	size            uint32
	blob            *byte
	persist, count  uint32
	attributes      uintptr
	alias, user     *uint16
}

func targetName(account string) (*uint16, error) {
	return windows.UTF16PtrFromString("AplaResearch/SSH/" + account)
}

func DeviceGet(account string) ([]byte, error) {
	name, err := targetName(account)
	if err != nil {
		return nil, err
	}
	var item *credential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0, uintptr(unsafe.Pointer(&item)))
	if ok == 0 {
		if err == windows.ERROR_NOT_FOUND {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer credFree.Call(uintptr(unsafe.Pointer(item)))
	value := unsafe.Slice(item.blob, item.size)
	defer clear(value)
	return append([]byte(nil), value...), nil
}

func DevicePut(account string, value []byte) error {
	name, err := targetName(account)
	if err != nil {
		return err
	}
	item := credential{kind: credTypeGeneric, target: name, persist: credPersistLocalMachine, size: uint32(len(value)), blob: unsafe.SliceData(value)}
	if ok, _, err := credWrite.Call(uintptr(unsafe.Pointer(&item)), 0); ok == 0 {
		return err
	}
	return nil
}

func DeviceDelete(account string) error {
	name, err := targetName(account)
	if err != nil {
		return err
	}
	if ok, _, err := credDelete.Call(uintptr(unsafe.Pointer(name)), credTypeGeneric, 0); ok == 0 {
		if err == windows.ERROR_NOT_FOUND {
			return ErrNotFound
		}
		return err
	}
	return nil
}
