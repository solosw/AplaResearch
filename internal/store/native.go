package store

import (
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
)

// Read only fixed-size headers. Plugin packages are untrusted, and symbol and
// debug tables can be arbitrarily large. Never probe a program by starting it.
func checkNative(path, target string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return checkNativeFile(f, path, target)
}

func checkNativeFile(f *os.File, path, target string) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	r := io.NewSectionReader(f, 0, info.Size())
	system, arch, _ := strings.Cut(target, "-")
	var ok bool
	switch system {
	case "darwin":
		ok = nativeMachO(r, map[string]macho.Cpu{"amd64": macho.CpuAmd64, "arm64": macho.CpuArm64}[arch])
	case "linux":
		ok = nativeELF(r, map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[arch])
	case "windows":
		ok = nativePE(r, map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64}[arch])
	}
	if !ok {
		return fmt.Errorf("入口必须是 %s 的原生可执行二进制文件，不支持脚本或托管程序集: %s", target, path)
	}
	return nil
}

func nativeELF(r *io.SectionReader, cpu elf.Machine) bool {
	var h elf.Header64
	var p elf.Prog64
	if binary.Read(r, binary.LittleEndian, &h) != nil || string(h.Ident[:7]) != "\x7fELF\x02\x01\x01" || h.Version != 1 ||
		h.Ident[elf.EI_OSABI] != byte(elf.ELFOSABI_NONE) && h.Ident[elf.EI_OSABI] != byte(elf.ELFOSABI_LINUX) ||
		elf.Machine(h.Machine) != cpu || elf.Type(h.Type) != elf.ET_EXEC && elf.Type(h.Type) != elf.ET_DYN || h.Entry == 0 ||
		int(h.Ehsize) != binary.Size(h) || int(h.Phentsize) != binary.Size(p) || h.Phoff < uint64(h.Ehsize) || h.Phoff > uint64(r.Size()) {
		return false
	}
	r.Seek(int64(h.Phoff), io.SeekStart)
	executable := false
	var interp bool
	var dynamic elf.Prog64
	for range h.Phnum {
		if binary.Read(r, binary.LittleEndian, &p) != nil {
			return false
		}
		if p.Off > uint64(r.Size()) || p.Filesz > uint64(r.Size())-p.Off {
			return false
		}
		switch elf.ProgType(p.Type) {
		case elf.PT_INTERP:
			interp = p.Filesz > 1
			continue
		case elf.PT_DYNAMIC:
			dynamic = p
			continue
		case elf.PT_LOAD:
			if p.Filesz > p.Memsz {
				return false
			}
		default:
			continue
		}
		if elf.ProgFlag(p.Flags)&elf.PF_X != 0 && h.Entry >= p.Vaddr && h.Entry-p.Vaddr < p.Filesz {
			executable = true
		}
	}
	if !executable {
		return false
	}
	// PIE and shared libraries both use ET_DYN. Static PIE has no interpreter
	// but marks itself executable in DT_FLAGS_1.
	if elf.Type(h.Type) == elf.ET_EXEC || interp {
		return true
	}
	table := io.NewSectionReader(r, int64(dynamic.Off), int64(dynamic.Filesz))
	for range 4096 {
		var d elf.Dyn64
		if binary.Read(table, binary.LittleEndian, &d) != nil || elf.DynTag(d.Tag) == elf.DT_NULL {
			break
		}
		if elf.DynTag(d.Tag) == elf.DT_FLAGS_1 {
			return elf.DynFlag1(d.Val)&elf.DF_1_PIE != 0
		}
	}
	return false
}

func nativePE(r *io.SectionReader, cpu uint16) bool {
	var dos [64]byte
	if binary.Read(r, binary.LittleEndian, &dos) != nil || string(dos[:2]) != "MZ" {
		return false
	}
	offset := binary.LittleEndian.Uint32(dos[60:])
	if offset < 64 {
		return false
	}
	r.Seek(int64(offset), io.SeekStart)
	var signature [4]byte
	var h pe.FileHeader
	var opt pe.OptionalHeader64
	if binary.Read(r, binary.LittleEndian, &signature) != nil || string(signature[:]) != "PE\x00\x00" ||
		binary.Read(r, binary.LittleEndian, &h) != nil || h.Machine != cpu || h.Characteristics&pe.IMAGE_FILE_EXECUTABLE_IMAGE == 0 ||
		h.Characteristics&(pe.IMAGE_FILE_DLL|pe.IMAGE_FILE_SYSTEM|pe.IMAGE_FILE_32BIT_MACHINE) != 0 || int(h.SizeOfOptionalHeader) != binary.Size(opt) ||
		binary.Read(r, binary.LittleEndian, &opt) != nil || opt.Magic != 0x20b || opt.AddressOfEntryPoint == 0 ||
		opt.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_CUI && opt.Subsystem != pe.IMAGE_SUBSYSTEM_WINDOWS_GUI ||
		opt.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_COM_DESCRIPTOR] != (pe.DataDirectory{}) {
		return false
	}
	executable := false
	for range h.NumberOfSections {
		var s pe.SectionHeader32
		if binary.Read(r, binary.LittleEndian, &s) != nil || int64(s.PointerToRawData)+int64(s.SizeOfRawData) > r.Size() {
			return false
		}
		if s.Characteristics&pe.IMAGE_SCN_MEM_EXECUTE != 0 && opt.AddressOfEntryPoint >= s.VirtualAddress && opt.AddressOfEntryPoint-s.VirtualAddress < s.SizeOfRawData {
			executable = true
		}
	}
	return executable
}

func nativeMachO(r *io.SectionReader, cpu macho.Cpu) bool {
	var header struct{ Magic, Count uint32 }
	if binary.Read(r, binary.BigEndian, &header) != nil {
		return false
	}
	const fat64 = 0xcafebabf
	if header.Magic != macho.MagicFat && header.Magic != fat64 {
		return machImage(r, cpu)
	}
	// Universal files use big-endian slice tables. Check the inner CPU too.
	if header.Count > 64 {
		return false
	}
	for range header.Count {
		var a struct {
			Cpu             macho.Cpu
			SubCpu          uint32
			Offset, Size    uint64
			Align, Reserved uint32
		}
		if header.Magic == fat64 {
			if binary.Read(r, binary.BigEndian, &a) != nil {
				return false
			}
		} else {
			var arch macho.FatArchHeader
			if binary.Read(r, binary.BigEndian, &arch) != nil {
				return false
			}
			a.Cpu, a.Offset, a.Size = arch.Cpu, uint64(arch.Offset), uint64(arch.Size)
		}
		if a.Cpu == cpu && a.Offset <= uint64(r.Size()) && a.Size <= uint64(r.Size())-a.Offset {
			return machImage(io.NewSectionReader(r, int64(a.Offset), int64(a.Size)), cpu)
		}
	}
	return false
}

func machImage(r *io.SectionReader, cpu macho.Cpu) bool {
	r.Seek(0, io.SeekStart)
	var h macho.FileHeader
	const headerSize = 32 // mach_header_64 includes a reserved word.
	if binary.Read(r, binary.LittleEndian, &h) != nil || h.Magic != macho.Magic64 || h.Type != macho.TypeExec || h.Cpu != cpu ||
		int64(h.Cmdsz)+headerSize > r.Size() || h.Ncmd > 65535 {
		return false
	}
	off := int64(headerSize)
	end := off + int64(h.Cmdsz)
	var code, entry bool
	for range h.Ncmd {
		var cmd struct {
			Cmd  macho.LoadCmd
			Size uint32
		}
		r.Seek(off, io.SeekStart)
		if binary.Read(r, binary.LittleEndian, &cmd) != nil || cmd.Size < 8 || off+int64(cmd.Size) > end {
			return false
		}
		switch cmd.Cmd {
		case macho.LoadCmdSegment64:
			var s macho.Segment64
			r.Seek(off, io.SeekStart)
			if int(cmd.Size) < binary.Size(s) || binary.Read(r, binary.LittleEndian, &s) != nil || s.Offset > uint64(r.Size()) || s.Filesz > uint64(r.Size())-s.Offset {
				return false
			}
			if s.Prot&4 != 0 && s.Filesz > 0 {
				code = true
			}
		case 0x32: // LC_BUILD_VERSION
			var platform uint32
			if cmd.Size < 24 || binary.Read(r, binary.LittleEndian, &platform) != nil || platform != 1 {
				return false
			} // PLATFORM_MACOS
		case 0x80000028: // LC_MAIN
			var start uint64
			if cmd.Size < 24 || binary.Read(r, binary.LittleEndian, &start) != nil || start == 0 || start >= uint64(r.Size()) {
				return false
			}
			entry = true
		case macho.LoadCmdUnixThread:
			entry = cmd.Size > 16
		}
		off += int64(cmd.Size)
	}
	return off == end && code && entry
}
