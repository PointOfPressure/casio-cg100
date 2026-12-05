//go:build probe

package cg50emu

// Probe (2026-12-05): run any gint add-in (.g3a) on the 3.60 32 MB image and take screenshots,
// for porting work (first user: Frankenstein, FRANKEN.g3a). Installs the add-in through the OS,
// starts it from its (last) MAIN MENU icon, plays a key script and saves the LCD panel
// (396x224 PNG) at the script's "shot" steps.
//   FRANKEN_G3A    the .g3a (default ../../frankenstein-cg50/cgos/FRANKEN.g3a); "none": no add-in,
//                  the keys start at the MAIN MENU (the OS's own apps)
//   FRANKEN_FILES  optional comma list of data files to copy to \\fls0 before the launch
//   FRANKEN_OUT    the directory for the PNGs (default: $TMPDIR/franken)
//   FRANKEN_KEYS   comma list of steps (default "wait:3000,shot:end"):
//                    wait:N      run N emulated ms
//                    shot:NAME   save NN_NAME.png (shot alone: NN_shot.png)
//                    KEY         tap a key (held FRANKEN_HOLD_MS, then FRANKEN_GAP_MS of running)
//                    K1+K2       hold keys together (e.g. SHIFT+ACON)
//                    hold:KEY:N  hold KEY for N ms
//                  KEY: gint's names without KEY_ (F1..F6 SHIFT OPTN VARS MENU LEFT UP ALPHA
//                  SQUARE POWER EXIT DOWN RIGHT XOT LOG LN SIN COS TAN FRAC FD LEFTP RIGHTP
//                  COMMA ARROW 0-9 DEL MUL DIV ADD SUB DOT EXP NEG EXE ACON/AC), or the names
//                  of c47_probe_test.go (x^2 ^ X log ab/c ( ) -> (-) x10 * / + - .)
//   FRANKEN_BOOT_MS  emulated ms between the add-in's entry point and the first shot "start"
//                    (default 1500)
//   CG50_STATE=warm  no save-state: a warm boot to the MAIN MENU (e.g. the 3.80/3.81 stand-ins)
//   FRANKEN_HLE=1  the native blitter on (hle.go), as the Android app runs
//   FRANKEN_TIMEOUT  wall-clock limit in seconds (default 600): the script stops there
//   FRANKEN_EXC=0    do not watch for bad exceptions (they are watched by default)
//   FRANKEN_STACK    lo-hi in hex: paint that RAM at the entry point, log how deep the stack went
//   CG50_FLASH, CG50_STATE  the 32 MB flash image and its save-state
//   go -C emu_go test -tags probe -run 'TestFranken$' -count=1 -v .
// The log ends with a summary: exceptions taken (address error, illegal instruction, TLB
// protection, ...: who handled them, the OS = "System ERROR", or the add-in = gint's panic
// screen), where the CPU is (in the add-in, at the MAIN MENU, elsewhere in the OS), the PC and
// the last screenshot. A crash or a core fault fails the test.

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const frankenIPS = 70_000_000 // instructions per emulated second

// gint's CG50 key names (KEY_xxx) as matrix positions (re/KEYMAP.md), on top of c47Keys
var frankenAlias = map[string]string{
	"ACON": "AC", "XOT": "X", "LOG": "log", "LN": "ln", "SIN": "sin", "COS": "cos", "TAN": "tan",
	"FRAC": "ab/c", "FD": "S<->D", "LEFTP": "(", "RIGHTP": ")", "COMMA": ",", "ARROW": "->",
	"SQUARE": "x^2", "POWER": "^", "MUL": "*", "DIV": "/", "ADD": "+", "SUB": "-", "DOT": ".",
	"EXP": "x10", "NEG": "(-)",
}

func frankenKey(name string) ([2]uint32, bool) {
	if a, ok := frankenAlias[strings.ToUpper(name)]; ok {
		name = a
	}
	rc, ok := c47Keys[name]
	return rc, ok
}

// exceptions a healthy add-in never takes (trapa = syscalls is not here). TLB misses are the
// add-in's demand paging: one counts only outside its code (0x00300000..) and RAM (0x08100000..).
// The core does not model address errors (a misaligned access just happens).
var frankenBadExc = map[uint32]string{
	0x040: "TLB miss (read/fetch)", 0x060: "TLB miss (write)",
	0x080: "initial page write", 0x0A0: "TLB protection (read)", 0x0C0: "TLB protection (write)",
	0x0E0: "address error (read)", 0x100: "address error (write)", 0x120: "FPU exception",
	0x180: "illegal instruction", 0x1A0: "slot illegal instruction",
}

const frankenPaint = 0xA5A5A5A5 // FRANKEN_STACK's paint

func frankenPagingMiss(code, tea uint32) bool {
	return (code == 0x040 || code == 0x060) && (tea>>20 >= 0x003 && tea < 0x00800000 || tea>>20 == 0x081)
}

func frankenEnvInt(name string, def int) int {
	v := def
	if s := os.Getenv(name); s != "" {
		fmt.Sscanf(s, "%d", &v)
	}
	return v
}

func TestFranken(t *testing.T) {
	path := envOr("FRANKEN_G3A", "../../frankenstein-cg50/cgos/FRANKEN.g3a")
	osOnly := path == "none" // no add-in: the key script starts at the MAIN MENU
	var g3a []byte
	var err error
	if !osOnly {
		if g3a, err = os.ReadFile(path); err != nil {
			t.Skip("no add-in: ", err)
		}
	}
	flash, err := os.ReadFile(envOr("CG50_FLASH", "../os/flash_dump/flash_full_32mb.bin"))
	if err != nil {
		t.Skip("no 32 MB flash image (CG50_FLASH)")
	}
	warm := os.Getenv("CG50_STATE") == "warm" // no save-state (other OS versions): a warm boot
	var st []byte
	if !warm {
		if st, err = os.ReadFile(envOr("CG50_STATE", "../os/flash_dump/cg50_state_32mb.bin")); err != nil {
			t.Skip("no 32 MB save-state (CG50_STATE)")
		}
	}
	out := envOr("FRANKEN_OUT", filepath.Join(os.TempDir(), "franken"))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	keys := envOr("FRANKEN_KEYS", "wait:3000,shot:end")
	holdMS := frankenEnvInt("FRANKEN_HOLD_MS", 150)
	gapMS := frankenEnvInt("FRANKEN_GAP_MS", 400)
	deadline := time.Now().Add(time.Duration(frankenEnvInt("FRANKEN_TIMEOUT", 600)) * time.Second)
	wall := time.Now()

	e := NewEmulator(flash)
	if warm {
		e.SetWarmBoot()
		e.Step(1_500_000_000)
	} else if err := e.Resume(st); err != nil {
		t.Fatal(err)
	}
	e.SetInstrPerSecond(frankenIPS)
	if os.Getenv("FRANKEN_HLE") == "1" { // the native blitter, as the Android app runs
		t.Logf("HLE blitter on: %v", e.EnableHLE(true))
	}
	e.Step(20_000_000)
	s := &rcSession{t, e}
	name := filepath.Base(path)
	if !osOnly {
		if err := e.InstallAddin(name, g3a); err != nil {
			t.Fatal("install: ", err)
		}
	}
	for _, f := range strings.Split(os.Getenv("FRANKEN_FILES"), ",") {
		if f == "" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.InstallFile(filepath.Base(f), data); err != nil {
			t.Fatalf("install %s: %v", f, err)
		}
	}
	e.Step(20_000_000)
	start := e.Cycles()
	if osOnly {
		if !warm && OSSupported(flash) { // a warm boot ends at the MAIN MENU; a save-state may not
			s.home() // '1', MENU: the cursor on the first icon (atMainMenu knows 3.60 only)
		}
		start = e.Cycles()
		t.Logf("no add-in (FRANKEN_G3A=none): the keys start at the MAIN MENU")
	} else {
		t.Logf("installed %s (%d bytes), launching its icon (the last one)", name, len(g3a))
		// launch: '1' + MENU puts the cursor on the first icon, LEFT wraps to the last, EXE
		if warm { // atMainMenu knows 3.60's flag only: plain taps
			for _, k := range [][2]uint32{rc1, rcMENU, rcLEFT} {
				e.InjectKey(k[0], k[1])
				e.Step(150_000_000)
			}
			e.InjectKey(rcEXE[0], rcEXE[1])
		} else {
			s.launch(-1)
		}
		start = e.Cycles()
		for n := 0; e.cpu.pc != 0x00300000; n++ {
			if n > 300_000_000 || e.Fault() != "" {
				frankenShot(t, e, out, "nostart")
				t.Fatalf("the add-in never started (pc %08x, fault %q)", e.cpu.pc, e.Fault())
			}
			e.Step(1)
		}
		t.Logf("entry point reached %.2f emulated s after EXE", float64(e.Cycles()-start)/frankenIPS)
	}

	// FRANKEN_STACK=lo-hi (hex, e.g. 8C780000-8C7FFF00): paint that RAM now, and log at the end
	// how deep the add-in's stack went into it (Frankenstein runs main() on 0x8C780000..0x8C800000)
	var stackLo, stackHi uint32
	if v := os.Getenv("FRANKEN_STACK"); v != "" {
		fmt.Sscanf(v, "%x-%x", &stackLo, &stackHi)
		for a := stackLo; a < stackHi; a += 4 {
			e.mem.W32(a, frankenPaint)
		}
	}

	// bad exceptions stop the run; they are logged and the run goes on (the handler draws
	// gint's panic screen or the OS's System ERROR, which the next shot shows)
	codes := make([]uint32, 0, len(frankenBadExc))
	for c := range frankenBadExc {
		codes = append(codes, c)
	}
	if os.Getenv("FRANKEN_EXC") != "0" {
		e.BreakOnException(true, codes...)
	}
	var crashes []string
	paging, nCrash := 0, 0
	timedOut := false
	run := func(n uint64) {
		end := e.Cycles() + n
		for e.Cycles() < end {
			if time.Now().After(deadline) {
				timedOut = true
				return
			}
			chunk := min(end-e.Cycles(), 50_000_000)
			st := e.Run(int(chunk))
			switch st.Reason {
			case StopNone:
			case StopException:
				tea := e.mem.R32(0xFF00000C)
				if frankenPagingMiss(st.Code, tea) {
					paging++
					e.Continue()
					break
				}
				nCrash++
				var who string
				if vbr := e.Registers().VBR; vbr>>24 == 0x80 { // a VBR in the OS's code
					who = fmt.Sprintf("the OS, VBR %08x (System ERROR)", vbr)
				} else {
					who = fmt.Sprintf("the add-in, VBR %08x (gint's panic screen)", vbr)
				}
				addr := ""
				if st.Code < 0x0E0 { // MMU exceptions: the address
					addr = fmt.Sprintf(" for %08x", tea)
				}
				msg := fmt.Sprintf("EXCEPTION %#x %s%s at pc %08x (pr %08x), handled by %s",
					st.Code, frankenBadExc[st.Code], addr, st.From, e.cpu.pr, who)
				if nCrash <= 20 {
					t.Log(msg)
					crashes = append(crashes, msg)
				}
				e.Continue()
			default:
				return // a core fault
			}
		}
	}
	ms := func(n int) uint64 { return uint64(n) * frankenIPS / 1000 }

	shots, last := 0, ""
	gen := e.FrameGen()
	shot := func(label string) {
		last = frankenShot(t, e, out, fmt.Sprintf("%02d_%s", shots, label))
		shots++
		g := e.FrameGen()
		t.Logf("shot %s  t=%.2fs pc %08x screen changed=%v", last,
			float64(e.Cycles()-start)/frankenIPS, e.cpu.pc, g != gen)
		gen = g
	}
	press := func(rcs [][2]uint32, hold int) {
		for _, rc := range rcs {
			e.KeyDown(rc[0], rc[1])
		}
		run(ms(hold))
		for _, rc := range rcs {
			e.KeyUp(rc[0], rc[1])
		}
		run(ms(gapMS))
	}

	run(ms(frankenEnvInt("FRANKEN_BOOT_MS", 1500)))
	shot("start")
	for _, k := range strings.Split(keys, ",") {
		k = strings.TrimSpace(k)
		if timedOut || e.Fault() != "" {
			break
		}
		var n int
		switch {
		case k == "":
		case k == "shot":
			shot("shot")
		case strings.HasPrefix(k, "shot:"):
			shot(k[5:])
		case strings.HasPrefix(k, "wait:"):
			fmt.Sscanf(k[5:], "%d", &n)
			run(ms(n))
		case strings.HasPrefix(k, "hold:"):
			p := strings.Split(k, ":")
			rc, ok := frankenKey(p[1])
			if len(p) != 3 || !ok {
				t.Fatalf("bad step %q (hold:KEY:ms)", k)
			}
			fmt.Sscanf(p[2], "%d", &n)
			press([][2]uint32{rc}, n)
		default:
			if rc, ok := frankenKey(k); ok {
				press([][2]uint32{rc}, holdMS)
				break
			}
			var rcs [][2]uint32
			for _, p := range strings.Split(k, "+") {
				rc, ok := frankenKey(p)
				if !ok {
					t.Fatalf("unknown key %q in %q", p, k)
				}
				rcs = append(rcs, rc)
			}
			press(rcs, holdMS)
		}
	}
	if len(crashes) != 0 || e.Fault() != "" || timedOut {
		shot("final")
	}

	// where is it: share of 100 PC samples in the add-in's code (0x00300000 ROM / 0x08100000 RAM)
	in := 0
	if e.Fault() == "" {
		for i := 0; i < 100; i++ {
			e.Step(100_000)
			if pc := e.cpu.pc; pc>>20 == 0x003 || pc>>20 == 0x081 {
				in++
			}
		}
	}
	where := "elsewhere in the OS (System ERROR, a dialog, or an app)"
	switch {
	case e.Fault() != "":
		where = "core halted: " + e.Fault()
	case e.atMainMenu():
		where = "back at the MAIN MENU"
	case in > 0:
		where = fmt.Sprintf("in the add-in (%d%% of PC samples in its code)", in)
	}
	if stackLo != stackHi { // FRANKEN_STACK: the deepest word written since the paint
		a := stackLo
		for a < stackHi && e.mem.R32(a) == frankenPaint {
			a += 4
		}
		t.Logf("STACK deepest write at %08x: %d bytes of %08x..%08x used", a, stackHi-a, stackLo, stackHi)
	}
	t.Logf("SUMMARY %s: %s; pc %08x pr %08x; %d bad exception(s) (%d paging TLB misses); %d shots in %s, last %s; "+
		"%.1f emulated s in %.1f s wall%s", name, where, e.cpu.pc, e.cpu.pr, nCrash, paging, shots,
		out, last, float64(e.Cycles()-start)/frankenIPS, time.Since(wall).Seconds(),
		map[bool]string{true: "; WALL-CLOCK TIMEOUT", false: ""}[timedOut])
	if e.Fault() != "" {
		t.Error("core fault: ", e.Fault())
	}
	if len(crashes) != 0 {
		t.Errorf("the add-in crashed: %s", crashes[0])
	}
}

// frankenShot saves the LCD panel (PanelWidth x PanelHeight = 396x224) as dir/name.png.
func frankenShot(t *testing.T, e *Emulator, dir, name string) string {
	buf := make([]byte, PanelWidth*PanelHeight*4)
	e.FramebufferRGBA(buf)
	img := &image.RGBA{Pix: buf, Stride: PanelWidth * 4, Rect: image.Rect(0, 0, PanelWidth, PanelHeight)}
	p := filepath.Join(dir, name+".png")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return p
}
