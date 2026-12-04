//go:build probe

package cg50emu

// Probe (2026-12-04, fxprgm/c47-cg issue #3): C47 off with SHIFT+AC/ON, N emulated minutes
// off, AC/ON, then MENU. On the reporter's CG50 (OS 3.81) MENU works after 5 minutes off but
// after 70 the main menu only flashes and C47 comes back. Logs where the CPU is (add-in code
// 0x003xxxxx or the OS) after each step and saves frames $TMPDIR/cg50_c47off_*.png.
//   C47_G3A      the .g3a
//   C47_OFF_MIN  minutes off (default 70)
//   C47_START    "hh:mm" clock time to switch off at (default: whatever the state has)
//   CG50_FLASH, CG50_STATE  the flash image and its save-state; CG50_STATE=warm boots the
//                image instead (warm, to the MAIN MENU), e.g. the OS 3.80 stand-ins
//   go -C emu_go test -tags probe -run 'TestC47Suspend$' -count=1 -v .

import (
	"fmt"
	"os"
	"testing"
	"time"
)

func TestC47Suspend(t *testing.T) {
	g3a, err := os.ReadFile(envOr("C47_G3A", "../../c47-cg/C47.g3a"))
	if err != nil {
		t.Skip("no C47.g3a: ", err)
	}
	flash, err := os.ReadFile(envOr("CG50_FLASH", "../os/flash_dump/flash_full_32mb.bin"))
	if err != nil {
		t.Skip("no 32 MB flash image")
	}
	offMin := 70
	fmt.Sscanf(os.Getenv("C47_OFF_MIN"), "%d", &offMin)

	e := NewEmulator(flash)
	if os.Getenv("CG50_STATE") == "warm" {
		// no save-state (e.g. the 3.80 stand-ins): a warm boot to the MAIN MENU
		e.SetWarmBoot()
		e.Step(1_500_000_000)
		c47Panel(t, e, "c47off_boot")
	} else {
		st, err := os.ReadFile(envOr("CG50_STATE", "../os/flash_dump/cg50_state_32mb.bin"))
		if err != nil {
			t.Skip("no 32 MB save-state")
		}
		if err := e.Resume(st); err != nil {
			t.Fatal(err)
		}
	}
	const ips = 70_000_000
	e.SetInstrPerSecond(ips)
	if s := os.Getenv("C47_START"); s != "" {
		var hh, mm int
		fmt.Sscanf(s, "%d:%d", &hh, &mm)
		// switch-off happens ~10 emulated s after this; start the clock a little earlier
		e.SetClock(time.Date(2026, 12, 3, hh, mm, 0, 0, time.UTC).Unix() - 15)
	}
	e.Step(20_000_000)
	s := &rcSession{t, e}
	if err := e.InstallAddin("C47.g3a", g3a); err != nil {
		t.Fatal(err)
	}
	e.Step(20_000_000)
	if os.Getenv("CG50_STATE") == "warm" {
		// the emulator knows the in-main-menu flag of 3.60 only (atMainMenu): plain taps
		// (1 = Run-Matrix, MENU back on its icon, LEFT wraps to the last icon = C47, EXE)
		for _, k := range [][2]uint32{rc1, rcMENU, rcLEFT} {
			e.InjectKey(k[0], k[1])
			e.Step(150_000_000)
		}
		e.InjectKey(rcEXE[0], rcEXE[1])
		for n := 0; e.cpu.pc != 0x00300000; n++ {
			if n > 300_000_000 || e.Fault() != "" {
				c47Panel(t, e, "c47off_nostart")
				t.Fatalf("C47 never started (%s)", e.Fault())
			}
			e.Step(1)
		}
		e.Step(300_000_000)
	} else {
		c47Launch(s)
	}

	clock := func() string {
		r := e.mmio.rtc
		sec := r.epochSec + e.cpu.cycles/ips
		return fmt.Sprintf("%02d:%02d:%02d", sec/3600%24, sec/60%60, sec%60)
	}
	// where: share of 200 PC samples (1 M instructions apart) in the add-in's code
	where := func(label string) float64 {
		in, sleeping := 0, 0
		for i := 0; i < 200; i++ {
			e.Step(1_000_000)
			if e.cpu.pc>>20 == 0x003 {
				in++
			}
			if e.cpu.sleeping {
				sleeping++
			}
		}
		share := float64(in) / 200
		t.Logf("  RS words: 17DC=%08x 18D4=%08x 18D8=%08x 18DC=%08x", e.mem.R32(0xFD8017DC),
			e.mem.R32(0xFD8018D4), e.mem.R32(0xFD8018D8), e.mem.R32(0xFD8018DC))
		t.Logf("%-28s clock %s  pc %08x pr %08x  add-in %.0f%%  sleeping %d/200  fault=%q",
			label, clock(), e.cpu.pc, e.cpu.pr, share*100, sleeping, e.Fault())
		return share
	}
	n := 0
	shot := func(name string) {
		c47Panel(t, e, fmt.Sprintf("c47off_%02d_%s", n, name))
		n++
	}
	tap := func(keys ...string) {
		for _, k := range keys {
			rc := c47Keys[k]
			e.KeyDown(rc[0], rc[1])
		}
		e.Step(30_000_000)
		for _, k := range keys {
			rc := c47Keys[k]
			e.KeyUp(rc[0], rc[1])
		}
		e.Step(120_000_000)
	}

	where("C47 running")
	shot("running")

	// a number on the stack, to recognise C47's own screen
	tap("1")
	tap("2")
	tap("EXE")
	shot("stack")

	// SHIFT+AC/ON: hold SHIFT, press AC/ON
	sh, ac := c47Keys["SHIFT"], c47Keys["AC"]
	e.KeyDown(sh[0], sh[1])
	e.Step(20_000_000)
	e.KeyDown(ac[0], ac[1])
	e.Step(30_000_000)
	e.KeyUp(ac[0], ac[1])
	e.KeyUp(sh[0], sh[1])
	e.Step(3 * ips)
	where("after SHIFT+AC/ON")
	shot("off")

	t0 := time.Now()
	for m := 0; m < offMin; m++ {
		pc0 := e.cpu.pc
		e.Step(60 * ips)
		if e.cpu.pc != pc0 {
			t.Logf("minute %d off: pc %08x -> %08x pr %08x clock %s", m+1, pc0, e.cpu.pc, e.cpu.pr, clock())
		}
		if f := e.Fault(); f != "" {
			t.Fatal(f)
		}
	}
	where(fmt.Sprintf("after %d min off", offMin))
	t.Logf("(the %d minutes took %.1f s on the host)", offMin, time.Since(t0).Seconds())

	if os.Getenv("C47_DIAG") != "" {
		k := e.mmio.keysc
		ok, prio := e.mmio.intc.enabled(KeyscINTEVT)
		t.Logf("DIAG before: keysc ctrl=%04x mode=%04x ie=%04x flags=%04x  intc(0xBE0) ok=%v prio=%d  sr=%08x pending=%v stbcr=%08x bar=%08x",
			k.ctrl, k.mode, k.ie, k.flags, ok, prio, e.cpu.sr, e.cpu.pending, e.mem.R32(0xA4150020), e.mem.R32(0xA4150040))
		rc := c47Keys["AC"]
		e.KeyDown(rc[0], rc[1])
		e.Step(30_000_000)
		t.Logf("DIAG held: keysc ctrl=%04x mode=%04x ie=%04x flags=%04x  pending=%v sleeping=%v pc=%08x",
			k.ctrl, k.mode, k.ie, k.flags, e.cpu.pending, e.cpu.sleeping, e.cpu.pc)
		e.KeyUp(rc[0], rc[1])
		e.Step(120_000_000)
	} else {
		tap("AC")
	}
	e.Step(2 * ips)
	where("after AC/ON")
	shot("on")

	if os.Getenv("C47_CLEAR18D8") != "" {
		e.mem.Write(0xFD8018D8, 4, 0) // what the OS's own key wait does (FUN_802ae790)
		t.Logf("cleared 0xFD8018D8 before MENU")
	}
	if out := os.Getenv("C47_TRACE"); out != "" {
		// single-step from the MENU press: callees in first-call order, until 80 M instructions
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[uint32]bool{}
		rc := c47Keys["MENU"]
		e.KeyDown(rc[0], rc[1])
		start := e.cpu.cycles
		released := false
		for e.cpu.cycles-start < 80_000_000 {
			if !released && e.cpu.cycles-start >= 30_000_000 {
				e.KeyUp(rc[0], rc[1])
				released = true
			}
			if e.cpu.sleeping {
				e.Step(10_000)
				continue
			}
			pc0, pr0 := e.cpu.pc, e.cpu.pr
			e.Step(1)
			pc := e.cpu.pc
			if e.cpu.pr != pr0 && pc != pc0+2 && pc != pc0+4 && !seen[pc] {
				seen[pc] = true
				fmt.Fprintf(f, "%9d %08x from %08x\n", e.cpu.cycles-start, pc, pc0)
			}
		}
		if !released {
			e.KeyUp(rc[0], rc[1])
		}
		f.Close()
	} else {
		tap("MENU")
	}
	e.Step(2 * ips)
	share := where("after MENU")
	shot("menu")
	e.Step(3 * ips)
	share2 := where("3 s later")
	shot("menu_later")
	if share > 0.5 || share2 > 0.5 {
		t.Errorf("MENU did not stay in the main menu (add-in code %.0f%% / %.0f%% of samples)", share*100, share2*100)
	}

	// back into C47 (its icon is still the selected one), a key, and MENU once more
	tap("EXE")
	e.Step(2 * ips)
	if back := where("EXE in the main menu"); back < 0.5 {
		t.Errorf("EXE on C47's icon did not return to C47 (add-in code %.0f%%)", back*100)
	}
	tap("3")
	shot("back")
	tap("MENU")
	e.Step(3 * ips)
	if again := where("MENU again"); again > 0.5 {
		t.Errorf("the second MENU did not stay in the main menu (add-in code %.0f%%)", again*100)
	}
	shot("menu_again")
	if f := e.Fault(); f != "" {
		t.Fatal(f)
	}
}

// TestMenuLongStandby: no add-in. SHIFT+AC/ON at the MAIN MENU, C47_OFF_MIN (default 70)
// minutes off (the OS's R-standby after 60), AC/ON: the OS must come back (frames
// $TMPDIR/cg50_menuoff_*.png).
//   go -C emu_go test -tags probe -run 'TestMenuLongStandby$' -count=1 -v .
func TestMenuLongStandby(t *testing.T) {
	flash, err := os.ReadFile(envOr("CG50_FLASH", "../os/flash_dump/flash_full_32mb.bin"))
	if err != nil {
		t.Skip("no 32 MB flash image")
	}
	st, err := os.ReadFile(envOr("CG50_STATE", "../os/flash_dump/cg50_state_32mb.bin"))
	if err != nil {
		t.Skip("no 32 MB save-state")
	}
	offMin := 70
	fmt.Sscanf(os.Getenv("C47_OFF_MIN"), "%d", &offMin)
	e := NewEmulator(flash)
	if err := e.Resume(st); err != nil {
		t.Fatal(err)
	}
	const ips = 70_000_000
	e.SetInstrPerSecond(ips)
	e.Step(3 * ips)
	c47Panel(t, e, "menuoff_0_before")
	sh, ac := c47Keys["SHIFT"], c47Keys["AC"]
	e.KeyDown(sh[0], sh[1])
	e.Step(20_000_000)
	e.KeyDown(ac[0], ac[1])
	e.Step(30_000_000)
	e.KeyUp(ac[0], ac[1])
	e.KeyUp(sh[0], sh[1])
	e.Step(3 * ips)
	t.Logf("off: pc %08x sleeping=%v", e.cpu.pc, e.cpu.sleeping)
	for m := 0; m < offMin; m++ {
		e.Step(60 * ips)
		if f := e.Fault(); f != "" {
			t.Fatal(f)
		}
	}
	t.Logf("after %d min: pc %08x pr %08x stbcr=%02x", offMin, e.cpu.pc, e.cpu.pr, e.mem.R32(0xA4150020))
	e.KeyDown(ac[0], ac[1])
	e.Step(30_000_000)
	e.KeyUp(ac[0], ac[1])
	e.Step(5 * ips)
	c47Panel(t, e, "menuoff_1_on")
	awake := 0
	for i := 0; i < 200; i++ {
		e.Step(1_000_000)
		if !e.cpu.sleeping {
			awake++
		}
	}
	t.Logf("after AC/ON: pc %08x pr %08x awake %d/200 fault=%q", e.cpu.pc, e.cpu.pr, awake, e.Fault())
	// a key the main menu reacts to: the cursor moves
	tapK := func(k string) {
		rc := c47Keys[k]
		e.KeyDown(rc[0], rc[1])
		e.Step(30_000_000)
		e.KeyUp(rc[0], rc[1])
		e.Step(150_000_000)
	}
	tapK("RIGHT")
	c47Panel(t, e, "menuoff_2_right")
	if f := e.Fault(); f != "" {
		t.Fatal(f)
	}
}
