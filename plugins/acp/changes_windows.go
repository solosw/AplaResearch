package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const changeReadFlags = os.O_RDONLY

func changeEntry(info os.FileInfo) bool {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 && (info.IsDir() || info.Mode().IsRegular())
}

func changeOpened(f *os.File, info os.FileInfo) bool {
	var file windows.ByHandleFileInformation
	return changeEntry(info) && windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &file) == nil && file.NumberOfLinks == 1
}

// FileIdInfo includes the volume serial and the full 128-bit file ID.
func changeIdentity(f *os.File, _ os.FileInfo) string {
	var id [24]byte
	if windows.GetFileInformationByHandleEx(windows.Handle(f.Fd()), windows.FileIdInfo, &id[0], uint32(len(id))) != nil {
		return ""
	}
	return fmt.Sprintf("%x", id)
}

func changeFileStamp(f *os.File, info os.FileInfo, parent string) changeStamp {
	attrs := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	if parent == "" || !info.Mode().IsRegular() || attrs&^(windows.FILE_ATTRIBUTE_ARCHIVE|windows.FILE_ATTRIBUTE_NORMAL) != 0 || !changeOpened(f, info) {
		return changeStamp{}
	}
	h := windows.Handle(f.Fd())
	// Replacing the file would discard named streams (including Zone.Identifier)
	// and extended attributes. Only accept a single unnamed data stream.
	var streams struct {
		Next, Length    uint32
		Size, Allocated int64
		Name            [64]uint16
	}
	var ea [4]byte
	if windows.GetFileInformationByHandleEx(h, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&streams)), uint32(unsafe.Sizeof(streams))) != nil ||
		streams.Next != 0 || streams.Length != uint32(2*len("::$DATA")) || windows.UTF16ToString(streams.Name[:]) != "::$DATA" ||
		windows.NtQueryInformationFile(h, &windows.IO_STATUS_BLOCK{}, &ea[0], 4, windows.FileEaInformation) != nil || ea != [4]byte{} {
		return changeStamp{}
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return changeStamp{}
	}
	// Explicit access rules cannot be reproduced by a new sibling file.
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return changeStamp{}
	}
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED != 0 {
		return changeStamp{}
	}
	if control&windows.SE_DACL_AUTO_INHERITED != 0 {
		for i := uint32(0); i < uint32(acl.AceCount); i++ {
			var ace *windows.ACCESS_ALLOWED_ACE
			if windows.GetAce(acl, i, &ace) != nil || ace.Header.AceFlags&windows.INHERITED_ACE == 0 {
				return changeStamp{}
			}
		}
	}
	security := sd.String()
	if security == "" {
		return changeStamp{}
	}
	return changeStamp{Parent: parent, ID: changeIdentity(f, info), Mode: info.Mode(), Modified: info.ModTime().UnixNano(), Security: fmt.Sprintf("%x", sha256.Sum256([]byte(security)))}
}

// Open one component relative to a pinned directory. Directory handles deny
// deletion, and files are opened exclusively for the entire check and commit.
func openChangeEntry(dir *os.File, name string, directory, create bool) (*os.File, error) {
	if !filepath.IsLocal(name) || strings.ContainsAny(name, "/\\:") || strings.TrimRight(name, ". ") != name {
		return nil, errChangeConflict
	}
	component, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	oa := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(dir.Fd()), ObjectName: component, Attributes: windows.OBJ_CASE_INSENSITIVE}
	oa.Length = uint32(unsafe.Sizeof(oa))
	access, share, kind, disposition := uint32(windows.FILE_GENERIC_READ|windows.DELETE), uint32(0), uint32(windows.FILE_NON_DIRECTORY_FILE), uint32(windows.FILE_OPEN)
	if directory {
		access, share, kind = windows.FILE_GENERIC_READ|windows.FILE_TRAVERSE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, windows.FILE_DIRECTORY_FILE
	} else if create {
		access |= windows.FILE_GENERIC_WRITE
		disposition = windows.FILE_CREATE
	}
	var handle windows.Handle
	err = windows.NtCreateFile(&handle, access, &oa, &windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL, share, disposition, kind|windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), name), nil
}

// FILE_RENAME_INFORMATION with ReplaceIfExists left false. Even a file that
// appears between the backup and installation must survive an undo.
func moveChangeFile(file, dir *os.File, name string) error {
	var rename struct {
		Replace uint32
		Parent  windows.Handle
		Length  uint32
		Name    [changeMaxPath + 1]uint16
	}
	wide, err := windows.UTF16FromString(name)
	if err != nil || len(wide) > len(rename.Name) {
		return errChangeConflict
	}
	rename.Parent = windows.Handle(dir.Fd())
	rename.Length = uint32(len(wide)-1) * 2
	copy(rename.Name[:], wide)
	return windows.NtSetInformationFile(windows.Handle(file.Fd()), &windows.IO_STATUS_BLOCK{}, (*byte)(unsafe.Pointer(&rename)), uint32(unsafe.Sizeof(rename)), windows.FileRenameInformation)
}

func deleteChangeFile(file *os.File) error {
	remove := byte(1)
	return windows.NtSetInformationFile(windows.Handle(file.Fd()), &windows.IO_STATUS_BLOCK{}, &remove, 1, windows.FileDispositionInformation)
}

func applyChangeUndo(workspace string, file changeFile, guard, old, now string, commit bool) error {
	var g changeGuard
	if !reviewablePath(file.Path) || json.Unmarshal([]byte(guard), &g) != nil || g.Root == "" || g.File.Parent == "" || g.File.ID == "" || g.File.Security == "" {
		return errChangeConflict
	}
	path, err := windows.UTF16PtrFromString(workspace)
	if err != nil {
		return errChangeConflict
	}
	h, err := windows.CreateFile(path, windows.FILE_GENERIC_READ|windows.FILE_TRAVERSE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return errChangeConflict
	}
	dir := os.NewFile(uintptr(h), workspace)
	defer dir.Close()
	info, err := dir.Stat()
	if err != nil || !info.IsDir() || !changeEntry(info) || changeIdentity(dir, info) != g.Root {
		return errChangeConflict
	}
	parts := strings.Split(file.Path, "/")
	for _, part := range parts[:len(parts)-1] {
		dir, err = openChangeEntry(dir, part, true, false)
		if err != nil {
			return errChangeConflict
		}
		defer dir.Close()
		info, err = dir.Stat()
		if err != nil || !changeEntry(info) || !info.IsDir() {
			return errChangeConflict
		}
	}
	if changeIdentity(dir, info) != g.File.Parent {
		return errChangeConflict
	}
	name := parts[len(parts)-1]
	original, err := openChangeEntry(dir, name, false, false)
	if original != nil {
		defer original.Close()
	}
	switch file.Status {
	case "deleted":
		if err != windows.STATUS_OBJECT_NAME_NOT_FOUND {
			return errChangeConflict
		}
	case "added", "modified":
		if err != nil {
			return errChangeConflict
		}
		info, err := original.Stat()
		if err != nil || info.Size() != int64(len(now)) || changeFileStamp(original, info, g.File.Parent) != g.File {
			return errChangeConflict
		}
		data, err := io.ReadAll(io.LimitReader(original, int64(len(now)+1)))
		if err != nil || string(data) != now {
			return errChangeConflict
		}
	default:
		return errChangeConflict
	}
	if !commit {
		return nil
	}
	if file.Status == "added" {
		return deleteChangeFile(original)
	}
	stage, err := openChangeEntry(dir, ".apla-"+rand.Text()+".tmp", false, true)
	if err != nil {
		return err
	}
	defer stage.Close()
	installed := false
	defer func() {
		if !installed {
			deleteChangeFile(stage)
		}
	}()
	// Verify the inherited owner, group and DACL before writing any old text.
	ready, err := stage.Stat()
	if err != nil || changeFileStamp(stage, ready, g.File.Parent).Security != g.File.Security {
		return errChangeConflict
	}
	if _, err = stage.WriteString(old); err != nil {
		return err
	}
	if err = stage.Sync(); err != nil {
		return err
	}
	backup := ".apla-" + rand.Text() + ".bak"
	if original != nil && moveChangeFile(original, dir, backup) != nil {
		return errChangeConflict
	}
	if moveChangeFile(stage, dir, name) != nil {
		if original != nil && moveChangeFile(original, dir, name) != nil {
			return fmt.Errorf("目标已被占用，原文件保留在同目录的 %s，请检查", backup)
		}
		return errChangeConflict
	}
	installed = true
	if original != nil && deleteChangeFile(original) != nil {
		return &undoCleanupError{fmt.Errorf("文件已恢复，原目录备份 %s 未能清理，请检查", backup)}
	}
	return nil
}
