// Command voicecheck looks at what a built fazai-voice asks of the system, and fails when it could
// open connections or wouldn't start on every system fazai supports:
//
//	go run ./internal/voicecheck bin/fazai-voice
//
// It reads Linux, Windows and macOS programs on any of them, and never runs the program.
package main

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// minMacOS is the oldest macOS fazai runs on, as Info.plist and scripts/macos/build.sh have it, in
// the form Mach-O files use.
const minMacOS = 14 << 16

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: voicecheck <program>")
		os.Exit(2)
	}
	data, err := os.ReadFile(os.Args[1])
	if err == nil {
		err = check(data)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "voicecheck:", err)
		os.Exit(1)
	}
}

// imports is what a program takes from the system.
type imports struct {
	libraries []string // as the program names them
	symbols   []string // without the marks a platform adds
}

func check(data []byte) error {
	switch {
	case bytes.HasPrefix(data, []byte(elf.ELFMAG)):
		return checkELF(data)
	case bytes.HasPrefix(data, []byte("MZ")):
		return checkPE(data)
	default:
		return checkMachO(data)
	}
}

// sockets are the functions without which nothing connects, listens or looks up a name.
var sockets = []string{"connect", "connectx", "bind", "getaddrinfo"}

func (i imports) noSockets() error {
	// Every real program imports something: nothing found means that it couldn't be read.
	if len(i.symbols) == 0 {
		return errors.New("no imports found in the program")
	}
	for _, s := range i.symbols {
		if slices.Contains(sockets, s) {
			return fmt.Errorf("the program can open connections: it imports %s", s)
		}
	}
	return nil
}

func checkELF(data []byte) error {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return err
	}
	syms, err := f.ImportedSymbols()
	if err != nil && !errors.Is(err, elf.ErrNoSymbols) {
		return err
	}
	var i imports
	for _, s := range syms {
		i.symbols = append(i.symbols, s.Name)
	}
	return i.noSockets()
}

// networkDLLs hold every way to the network that Windows documents. They are refused whole: a
// function of theirs can also be imported by number.
var networkDLLs = []string{
	"ws2_32", "wsock32", "mswsock", "winhttp", "wininet", "urlmon", "dnsapi", "websocket", "webio", "httpapi", "msquic",
}

func checkPE(data []byte) error {
	i, err := peImports(data)
	if err != nil {
		return err
	}
	for _, dll := range i.libraries {
		name := strings.TrimSuffix(strings.ToLower(dll), ".dll")
		if slices.Contains(networkDLLs, name) {
			return fmt.Errorf("the program can open connections: it uses %s", dll)
		}
		// Windows comes without these. The linker takes them unless crt-static is set.
		if strings.HasPrefix(name, "vcruntime") || strings.HasPrefix(name, "msvcp") || strings.HasPrefix(name, "lib") {
			return fmt.Errorf("the program needs %s, which Windows doesn't include", dll)
		}
	}
	return i.noSockets()
}

// peImports reads the import table itself: debug/pe leaves out the libraries.
func peImports(data []byte) (imports, error) {
	var i imports
	f, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return i, err
	}
	h, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		return i, errors.New("not a 64-bit program")
	}
	const delayed = 13 // the table of libraries that are loaded at their first use
	if h.DataDirectory[delayed].VirtualAddress != 0 {
		return i, errors.New("the program loads libraries later, which this check doesn't read")
	}
	table := at(f, h.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT].VirtualAddress)
	const entry = 20 // bytes: names, time, forwarder, library, addresses
	for ; len(table) >= entry; table = table[entry:] {
		lib := binary.LittleEndian.Uint32(table[12:])
		if lib == 0 {
			break
		}
		name, _, ok := bytes.Cut(at(f, lib), []byte{0})
		if !ok || len(name) == 0 {
			return i, errors.New("the import table is damaged")
		}
		i.libraries = append(i.libraries, string(name))
	}
	syms, err := f.ImportedSymbols()
	for _, s := range syms {
		name, _, _ := strings.Cut(s, ":")
		i.symbols = append(i.symbols, name)
	}
	return i, err
}

// at returns what the program has in memory from the address on, to the end of that section.
func at(f *pe.File, addr uint32) []byte {
	for _, s := range f.Sections {
		if addr >= s.VirtualAddress && addr-s.VirtualAddress < s.Size {
			data, err := s.Data()
			if err == nil && int(addr-s.VirtualAddress) < len(data) {
				return data[addr-s.VirtualAddress:]
			}
		}
	}
	return nil
}

// checkMachO looks at each processor's program on its own.
func checkMachO(data []byte) error {
	fat, err := macho.NewFatFile(bytes.NewReader(data))
	if err != nil {
		f, err := macho.NewFile(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("not a program of Linux, Windows or macOS: %w", err)
		}
		return checkThin(f)
	}
	for _, a := range fat.Arches {
		if err := checkThin(a.File); err != nil {
			return fmt.Errorf("%v: %w", a.Cpu, err)
		}
	}
	return nil
}

// networkFrameworks are the ones made for it. Foundation can reach the network too, but only
// through classes, which no import shows; see voice/Cargo.toml for what fazai-voice is made of.
var networkFrameworks = []string{"Network", "CFNetwork", "NetworkExtension", "SystemConfiguration", "WebKit"}

func checkThin(f *macho.File) error {
	libs, err := f.ImportedLibraries()
	if err != nil {
		return err
	}
	for _, lib := range libs {
		if !strings.HasPrefix(lib, "/usr/lib/") && !strings.HasPrefix(lib, "/System/Library/") {
			return fmt.Errorf("the program needs %s, which macOS doesn't include", lib)
		}
		if slices.Contains(networkFrameworks, lib[strings.LastIndex(lib, "/")+1:]) {
			return fmt.Errorf("the program can open connections: it uses %s", lib)
		}
	}
	syms, err := f.ImportedSymbols()
	if err != nil {
		return err
	}
	var i imports
	for _, s := range syms {
		// "_connect", or on Intel also "_connect$NOCANCEL" and the like.
		s, _, _ = strings.Cut(strings.TrimPrefix(s, "_"), "$")
		if strings.HasPrefix(s, "AudioHardware") && strings.HasSuffix(s, "ProcessTap") {
			return fmt.Errorf("the program doesn't start before macOS 14.2: it imports %s", s)
		}
		i.symbols = append(i.symbols, s)
	}
	if err := i.noSockets(); err != nil {
		return err
	}
	oldest, ok := oldestMacOS(f)
	if !ok {
		return errors.New("the program doesn't say which macOS it needs")
	}
	if oldest > minMacOS {
		return fmt.Errorf("the program needs macOS %d.%d, and fazai runs from %d on", oldest>>16, oldest>>8&0xff, minMacOS>>16)
	}
	return nil
}

// oldestMacOS reads the version from LC_BUILD_VERSION, or LC_VERSION_MIN_MACOSX of older targets.
func oldestMacOS(f *macho.File) (uint32, bool) {
	for _, l := range f.Loads {
		raw := l.Raw()
		if len(raw) < 16 {
			continue
		}
		switch f.ByteOrder.Uint32(raw) {
		case 0x32:
			return f.ByteOrder.Uint32(raw[12:]), true
		case 0x24:
			return f.ByteOrder.Uint32(raw[8:]), true
		}
	}
	return 0, false
}
