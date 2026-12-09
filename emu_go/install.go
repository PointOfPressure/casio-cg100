package cg50emu

// Installing an add-in: the host hands over a .g3a file and the OS itself writes it to
// \\fls0\NAME.g3a with its own Bfile_* syscalls (oscall.go), exactly as when a file is copied
// to the real calculator over USB, then rebuilds its add-in table so the MAIN MENU lists it.

import (
	"bytes"
	"fmt"
	"strings"
	"sync/atomic"
)

const (
	installChunk  = 32 << 10 // bytes per Bfile_WriteFile_OS call (the buffer lives in the OS heap)
	installBudget = 2_000_000_000
	maxAddinSize  = 2 << 20 // the OS's own limit for a .g3a (FUN_8002d1a4 skips larger files)
)

// installProgress is how far InstallAddin / InstallFile have got, for a host to show while the
// install holds e.mu. Almost all of the time goes into Bfile_CreateEntry_OS, which prepares the
// whole file's space before a byte is written (C47's 1.38 MB: 454 of 510 M instructions on OS
// 3.80, more on 3.60), so the measure is instructions run against an estimate from the size;
// stepLocked publishes the machine's clock while an install runs.
type installProgress struct {
	active  atomic.Bool
	cycles  atomic.Uint64 // the machine's clock (cpu.cycles), published by stepLocked
	start   atomic.Uint64 // the clock when the install took the machine
	expect  atomic.Uint64 // the instructions it is expected to take
	written atomic.Bool   // the file is written; only the add-in list rebuild is left
}

// installCost estimates an install's instructions from the size, as measured with C47.g3a
// (1.38 MB): ~830 M on OS 3.60 (whose MAIN MENU we step out of and back into), ~510 M on OS
// 3.80. Slightly high on purpose, so the bar ends near 90 % rather than waiting at its cap.
func (e *Emulator) installCost(size int) uint64 {
	if v := e.mem.osv; v.menuFlag != 0 && e.mem.R32(v.menuFlagRef) == v.menuFlag {
		return 150_000_000 + uint64(size)*560 // 3.60 (and the fx-CG10/20 OS)
	}
	return 40_000_000 + uint64(size)*370
}

// InstallProgress reports a running install: permille, an estimate that never reaches 1000
// before the install ends (-1 when none runs), and whether the file is already written (only
// the MAIN MENU's add-in list is being rebuilt). Safe from any goroutine while an install
// runs: it does not wait for the machine.
func (e *Emulator) InstallProgress() (permille int, written bool) {
	p := &e.progress
	if !p.active.Load() {
		return -1, false
	}
	ran := p.cycles.Load() - p.start.Load()
	return int(min(ran*1000/max(p.expect.Load(), 1), 990)), p.written.Load()
}

// installStart begins the progress measure. Caller holds e.mu.
func (e *Emulator) installStart(size int) {
	p := &e.progress
	p.written.Store(false)
	p.expect.Store(e.installCost(size))
	p.start.Store(e.cpu.cycles)
	p.cycles.Store(e.cpu.cycles)
	p.active.Store(true)
}

func (e *Emulator) installEnd() { e.progress.active.Store(false) }

// InstallAddin writes g3a to \\fls0\<name> (replacing a file of that name) and refreshes the
// MAIN MENU's add-in list. name is a plain file name such as "DASM.g3a". It works at the MAIN
// MENU and in the built-in apps; while an add-in runs it returns errNotIdle.
func (e *Emulator) InstallAddin(name string, g3a []byte) error {
	if err := checkAddin(name, g3a); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.installStart(len(g3a))
	defer e.installEnd()
	// a key or a timer may have just woken it: give it a moment to go back to sleep
	for i := 0; i < 50 && !e.cpu.sleeping; i++ {
		e.stepLocked(1_000_000)
	}
	// At the MAIN MENU, step out of it into Run-Matrix first and come back with MENU at the
	// end. Coming back builds a fresh menu, the only way the new icon appears (the menu counts
	// its icons once, when it is entered: FUN_8036427a). Leaving also ends an add-in the menu
	// may be sitting on (MENU inside an add-in keeps it suspended, its code mapped from the very
	// flash the OS is about to rewrite). In any other app the next MENU press shows the icon.
	// The fx-CG100's HOME lists no add-ins (its loader reads \\fls0\*.g3a when it starts): the
	// file is all there is to install, from HOME or any app.
	tableless := e.mem.osv.calls != nil
	if e.atMainMenu() && !tableless {
		e.tapAndSettle(6, 2, 0) // 1: Run-Matrix, waiting for a key
		defer e.tapAndSettle(3, 8, 1)
	}
	if !e.osIdle() {
		return errNotIdle
	}
	if err := e.writeFile(name, g3a); err != nil {
		return err
	}
	e.progress.written.Store(true)
	if tableless {
		return nil
	}
	if r, err := e.syscall(sysAddinTableBuild, installBudget); err != nil || r != 0 {
		return osErr("add-in table rebuild", int32(r), err)
	}
	return nil
}

// InstallFile writes any file to \\fls0\<name> (replacing a file of that name) through the
// OS's own Bfile calls, as a USB copy to the calculator would: data files an add-in reads,
// such as a ROM image. name is a plain file name such as "TI84CE.rom". Like InstallAddin it
// works at the MAIN MENU and in the built-in apps (it steps into Run-Matrix and back from the
// MAIN MENU); while an add-in runs it returns errNotIdle.
func (e *Emulator) InstallFile(name string, data []byte) error {
	if err := checkFileName(name); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.installStart(len(data))
	defer e.installEnd()
	for i := 0; i < 50 && !e.cpu.sleeping; i++ {
		e.stepLocked(1_000_000)
	}
	if e.atMainMenu() && e.mem.osv.calls == nil {
		e.tapAndSettle(6, 2, 0) // 1: Run-Matrix
		defer e.tapAndSettle(3, 8, 1)
	}
	if !e.osIdle() {
		return errNotIdle
	}
	return e.writeFileBudget(name, data, installBudget+1000*uint64(len(data)))
}

// writeFile creates \\fls0\<name> with data through the OS's Bfile syscalls. Caller holds
// e.mu and has checked osIdle.
func (e *Emulator) writeFile(name string, data []byte) error {
	return e.writeFileBudget(name, data, installBudget)
}

// writeFileBudget is writeFile with a per-call instruction budget: creating a big file costs
// the OS about 0.6 G instructions per MB (a 4 MB file takes ~2.8 G).
func (e *Emulator) writeFileBudget(name string, data []byte, budget uint64) error {
	call := func(what string, n uint32, args ...uint32) (int32, error) {
		r, err := e.syscall(n, budget, args...)
		if err != nil {
			return 0, fmt.Errorf("%s: %w", what, err)
		}
		return int32(r), nil
	}
	p, err := call("malloc", sysMalloc, 0x100+installChunk)
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}
	if p == 0 {
		return fmt.Errorf("install: the OS heap is full")
	}
	defer call("free", sysFree, uint32(p))
	path, size, buf := uint32(p), uint32(p)+0xf0, uint32(p)+0x100
	for i, ch := range `\\fls0\` + name + "\x00" {
		e.mem.W16(path+uint32(2*i), uint32(ch))
	}
	e.mem.W32(size, uint32(len(data)))

	call("delete", sysBfileDelete, path) // a missing file is fine
	if r, err := call("create", sysBfileCreate, path, 1, size); err != nil || r < 0 {
		return osErr("Bfile_CreateEntry_OS", r, err)
	}
	h, err := call("open", sysBfileOpen, path, 2, 0) // 2 = WRITE
	if err != nil || h < 0 {
		return osErr("Bfile_OpenFile_OS", h, err)
	}
	for off := 0; off < len(data); off += installChunk {
		chunk := data[off:min(off+installChunk, len(data))]
		for i, b := range chunk {
			e.mem.W8(buf+uint32(i), uint32(b))
		}
		if r, err := call("write", sysBfileWrite, uint32(h), buf, uint32(len(chunk))); err != nil || r != int32(len(chunk)) {
			call("close", sysBfileClose, uint32(h))
			return osErr("Bfile_WriteFile_OS", r, err)
		}
	}
	if r, err := call("close", sysBfileClose, uint32(h)); err != nil || r < 0 {
		return osErr("Bfile_CloseFile_OS", r, err)
	}
	return nil
}

// OS 3.60 MAIN MENU state (FUN_8036427a and the MENU-key handler FUN_80363aa8). The fx-CG10/20
// OS has its own (osAddrs, memory.go); Memory.osv holds the pair for the loaded image.
const (
	osInMainMenu    = 0x8c0a3043 // byte: 1 while the MAIN MENU is the active screen
	osInMainMenuRef = 0x80364448 // literal pool word of the menu code that holds that address
)

// atMainMenu reports whether the MAIN MENU is waiting for a key (possibly on top of a suspended
// add-in, so the MMU may be on). False on an OS other than 3.60.
func (e *Emulator) atMainMenu() bool {
	v := e.mem.osv
	return v.menuFlag != 0 && e.mem.R32(v.menuFlagRef) == v.menuFlag && e.mem.R8(v.menuFlag) == uint32(v.menuVal) &&
		e.fault == "" && e.cpu.sleeping && e.cpu.sr&srRB == 0
}

// tapAndSettle taps a key, then runs until the in-menu flag reads menu and the OS idles again
// (a key tapped while an app is still starting can be lost). Caller holds e.mu.
func (e *Emulator) tapAndSettle(row, col uint32, menu byte) {
	e.tap.queue = append(e.tap.queue, [2]uint32{row, col})
	for i := 0; i < 1000 && (len(e.tap.queue) != 0 || e.tap.active ||
		e.mem.R8(e.mem.osv.menuFlag) != uint32(menu) || !e.osIdle()); i++ {
		e.stepLocked(1_000_000)
	}
	e.stepLocked(10_000_000) // let it finish drawing
}

func osErr(what string, r int32, err error) error {
	if err != nil {
		return fmt.Errorf("install: %w", err)
	}
	return fmt.Errorf("install: %s returned %d", what, r)
}

// checkAddin rejects what the OS would not list: not a .g3a, a bad name, too big.
func checkAddin(name string, g3a []byte) error {
	switch {
	case !strings.HasSuffix(strings.ToLower(name), ".g3a"):
		return fmt.Errorf("install: %q is not a .g3a file name", name)
	case len(g3a) < 0x7000 || !bytes.Equal(g3a[:8], invertBytes([]byte("USBPower"))):
		return fmt.Errorf("install: %s is not a .g3a add-in", name)
	case len(g3a) > maxAddinSize:
		return fmt.Errorf("install: %s is %d bytes; the OS lists add-ins up to %d", name, len(g3a), maxAddinSize)
	}
	return checkFileName(name)
}

// checkFileName rejects names that aren't a plain file in the storage memory root.
func checkFileName(name string) error {
	if name == "" || len(name) > 40 || strings.ContainsAny(name, `\/:*?"<>|`) {
		return fmt.Errorf("install: bad file name %q", name)
	}
	for _, ch := range name {
		if ch < 0x20 || ch > 0x7e {
			return fmt.Errorf("install: file name %q must be plain ASCII", name)
		}
	}
	return nil
}

// invertBytes returns b with every bit flipped (the g3a header stores its magic inverted).
func invertBytes(b []byte) []byte {
	out := make([]byte, len(b))
	for i, x := range b {
		out[i] = ^x
	}
	return out
}
