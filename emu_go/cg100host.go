package cg50emu

// Host helpers for the fx-CG100 model: its key names, the storage listing, and starting an
// add-in through the Casio Unlocked loader as a person does on the calculator (TOOLS on HOME,
// arrows to the icon, EXE). Used by cmd/cgemu and the CG100 tests.

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf16"
)

// cg100Keys: every key by the name cg100-remote, emu.sh and CG100+'s simulator use, with the
// number Casio's own fx-CG100 emulator gives the key (its buttons' "key-N" class): 0xCR with
// C - 1 = the KEYSC row bit and R - 1 = the KEYSC byte (this emulator's (row, col), keysc.go).
// The matrix agrees with gint's fx-CG100 keymap (rows 7-9 of gint = bytes 7-9 here) and the
// OS's own decoding: each key was checked on HOME and in Calculate against Casio's emulator
// (TestCG100Keys, REPORT-emu1.md).
var cg100Keys = map[string]uint32{
	"ON": 122, "HOME": 106, "PREVTAB": 90, "UP": 74, "NEXTTAB": 58, "PGUP": 42,
	"SETTINGS": 121, "BACK": 105, "LEFT": 89, "OK": 73, "RIGHT": 57, "PGDOWN": 41,
	"SHIFT": 120, "ALPHA": 104, "VARIABLE": 88, "DOWN": 72, "CATALOG": 56, "TOOLS": 40,
	"XTT": 119, "FRAC": 103, "SQRT": 87, "POW": 71, "SQUARE": 55, "EXP": 39,
	"COMMA": 118, "SIN": 102, "COS": 86, "TAN": 70, "LPAR": 54, "RPAR": 38,
	"7": 117, "8": 101, "9": 85, "DEL": 69, "AC": 17,
	"4": 116, "5": 100, "6": 84, "MUL": 68, "DIV": 52,
	"1": 115, "2": 99, "3": 83, "PLUS": 67, "MINUS": 51,
	"0": 114, "DOT": 98, "EXP10": 82, "FORMAT": 66, "EXE": 50,
}

// CG100Key returns the KEYSC (row, col) of an fx-CG100 key name (case-insensitive) for
// InjectKey / KeyDown / KeyUp.
func CG100Key(name string) (row, col uint32, ok bool) {
	c, ok := cg100Keys[strings.ToUpper(name)]
	return c>>4 - 1, c&15 - 1, ok
}

// CG100KeyNames lists the key names CG100Key knows.
func CG100KeyNames() []string {
	var l []string
	for k := range cg100Keys {
		l = append(l, k)
	}
	sort.Strings(l)
	return l
}

// StorageEntry is one entry of the storage memory (fls0) as the OS lists it.
type StorageEntry struct {
	Name string
	Type uint16 // BFile_FileInfo.type: 0 = folder
	Size uint32
}

// ListStorage lists \\fls0\<pattern> (e.g. "*.g3a") in the OS's own enumeration order, through
// its BFile_FindFirst / FindNext / FindClose. Works where InstallFile does (the OS idle at
// HOME or in an app); returns errNotIdle otherwise.
func (e *Emulator) ListStorage(pattern string) ([]StorageEntry, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := 0; i < 50 && !e.cpu.sleeping; i++ {
		e.stepLocked(1_000_000)
	}
	if !e.osIdle() {
		return nil, errNotIdle
	}
	call := func(n uint32, args ...uint32) (int32, error) {
		r, err := e.syscall(n, installBudget, args...)
		return int32(r), err
	}
	p, err := call(sysMalloc, 0x400)
	if err != nil || p == 0 {
		return nil, fmt.Errorf("list: malloc: %v", err)
	}
	defer call(sysFree, uint32(p))
	pat, handle, found, info := uint32(p), uint32(p)+0x80, uint32(p)+0x90, uint32(p)+0x2a0
	for i, ch := range `\\fls0\` + pattern + "\x00" {
		e.mem.W16(pat+uint32(2*i), uint32(ch))
	}
	var out []StorageEntry
	entry := func() {
		var u []uint16
		for i := uint32(0); i < 0x108; i++ {
			c := uint16(e.mem.R16(found + 2*i))
			if c == 0 {
				break
			}
			u = append(u, c)
		}
		out = append(out, StorageEntry{Name: string(utf16.Decode(u)), Type: uint16(e.mem.R16(info + 2)), Size: e.mem.R32(info + 4)})
	}
	r, err := call(sysBfileFindFirst, pat, handle, found, info)
	if err != nil {
		return nil, err
	}
	if r != 0 {
		return out, nil // nothing found (BFile_EntryNotFound)
	}
	h := e.mem.R32(handle)
	defer call(sysBfileFindClose, h)
	for entry(); ; entry() {
		if r, err = call(sysBfileFindNext, h, found, info); err != nil {
			return out, err
		}
		if r != 0 {
			return out, nil
		}
	}
}

// LoaderIndex is where the Casio Unlocked loader shows a .g3a in its grid: it enumerates
// \\fls0\*.g3a in the OS's order and keeps files, not folders, of at least 0x7002 bytes
// (cu-loader SPEC.md "Finding add-ins"). -1 if it is not there.
func (e *Emulator) LoaderIndex(file string) (int, error) {
	l, err := e.ListStorage("*.g3a")
	if err != nil {
		return -1, err
	}
	i := 0
	for _, f := range l {
		if f.Type == 0 || f.Size < 0x7002 {
			continue
		}
		if strings.EqualFold(f.Name, file) {
			return i, nil
		}
		i++
	}
	return -1, nil
}

// LoaderKeys are the keys that start the add-in at loader index i from HOME: TOOLS opens the
// loader with the cursor on the first icon (4 per row), the arrows move it, EXE starts it.
func LoaderKeys(i int) []string {
	k := []string{"TOOLS"}
	for j := 0; j < i/4; j++ {
		k = append(k, "DOWN")
	}
	for j := 0; j < i%4; j++ {
		k = append(k, "RIGHT")
	}
	return append(k, "EXE")
}

// CG100InstrPerSecond is how many instructions the emulator runs per second of calculator
// time for the fx-CG100 (cmd/cgemu's default): 45 M, the pace measured on the fx-CG50 on OS
// code (wiki: Timers -> How fast the calculator runs; CG50 Studio's 1x). OS 02.20 runs the same
// SH7305 at the same clock setting (FRQCR 0x0F011112, gint-cu docs/cu.md); the fx-CG100's own
// pace has not been measured (REPORT-emu1.md).
const CG100InstrPerSecond = 45_000_000

// AtMainMenu reports whether the OS idles at its MAIN MENU (the fx-CG100: HOME), waiting for
// a key.
func (e *Emulator) AtMainMenu() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.atMainMenu()
}

// Asleep reports whether the CPU is in `sleep` (the OS or an add-in waiting for an interrupt).
func (e *Emulator) Asleep() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cpu.sleeping
}

// InstrPerSecond is the current pace: instructions per second of calculator time (on the
// fx-CG100 model, the host's pace scaled by the CPU clock the running code has set).
func (e *Emulator) InstrPerSecond() uint64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.mmio.instrPerSec
}

// FaultErr is Fault as an error (nil while the CPU runs).
func (e *Emulator) FaultErr() error {
	if f := e.Fault(); f != "" {
		return fmt.Errorf("the emulated CPU stopped: %s", f)
	}
	return nil
}
