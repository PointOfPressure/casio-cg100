package cg50emu

// The fx-CG100 model (cg100.go, lcd_dcs.go, cg100host.go). The first tests need no image; the
// others use the fx-CG100 32 MB dump (CG100_FLASH, default ../os/flash_dump/flash_full_32mb.bin)
// and self-skip without it. TestCG100Screens also needs Casio's reference screens
// (CG100_REFS, default ../../refs = ~/dev/cg100/casio-emu/refs, kept out of the repository).

import (
	"bufio"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// An fx-CG100 image ("876" at 0x300) whose code holds OS 02.20's literal-pool words gets the
// 02.20 table, the extra units, the DCS panel and the full-battery reading; an fx-CG50 image
// gets none of it.
func TestCG100ModelFromImage(t *testing.T) {
	put := func(img []byte, va, v uint32) {
		o := va & 0x0FFFFFFF
		img[o], img[o+1], img[o+2], img[o+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	img := make([]byte, 0x400000)
	copy(img[0x300:], "876")
	v := cg100OSs[0]
	put(img, v.warmFlagRef, v.warmFlag)
	put(img, v.menuFlagRef, v.menuFlag)
	bus := NewMMIOBus()
	m := NewMemory(img, bus)
	if m.osv != v || m.osv.calls == nil || (*m.osv.calls)[sysBfileOpen] != 0x803985fc {
		t.Errorf("osv %+v", m.osv)
	}
	if bus.lcd.dcs == nil || bus.periphIRQ.battery != adcBatteryRawCG100 || !bus.periphIRQ.adcMode {
		t.Error("fx-CG100 devices not set up")
	}
	for _, a := range []uint32{0xA44C0020, 0xA4410008, 0xA4D80000, 0xFF2F0004, 0xFEC15040} {
		if r, _ := bus.findHit(a); r == nil {
			t.Errorf("%08x unmapped", a)
		}
	}
	// an unknown fx-CG100 build: the devices, but no OS addresses
	img2 := make([]byte, 0x400000)
	copy(img2[0x300:], "876")
	if m := NewMemory(img2, NewMMIOBus()); m.osv != (osAddrs{}) || m.mmio.lcd.dcs == nil {
		t.Errorf("unknown build: %+v", m.osv)
	}
	// the fx-CG50 keeps its model
	cg50 := make([]byte, 0x400000)
	copy(cg50[0x300:], "810A")
	b50 := NewMMIOBus()
	if m := NewMemory(cg50, b50); m.osv != cg50OS || b50.lcd.dcs != nil || b50.periphIRQ.battery != adcBatteryRaw || b50.periphIRQ.adcMode {
		t.Error("fx-CG50 image changed")
	}
	if r, _ := b50.findHit(0xA44C0020); r != nil {
		t.Error("fx-CG50: 0xA44C0000 mapped")
	}
}

// The key names map onto the matrix as gint's fx-CG100 keymap says: its row r, column c (raw
// KEYSC byte r, bit c) for the keys of rows 7-9, and gint's codes (row << 4 | 7 - col) for the
// rest, as cg100-remote's table lists them.
func TestCG100KeyMatrix(t *testing.T) {
	gintRows := [][]string{ // CG100_keymap rows 9, 8, 7; columns 6..1
		{"ON", "HOME", "PREVTAB", "UP", "NEXTTAB", "PGUP"},
		{"SETTINGS", "BACK", "LEFT", "OK", "RIGHT", "PGDOWN"},
		{"SHIFT", "ALPHA", "VARIABLE", "DOWN", "CATALOG", "TOOLS"},
	}
	for i, row := range gintRows {
		for j, k := range row {
			r, c, ok := CG100Key(k)
			if !ok || c != uint32(9-i) || r != uint32(6-j) {
				t.Errorf("%s: (row %d, col %d), gint says byte %d bit %d", k, r, c, 9-i, 6-j)
			}
		}
	}
	gintCodes := map[string]uint32{"XTT": 0x61, "EXP": 0x66, "COMMA": 0x51, "RPAR": 0x56, "7": 0x41, "DEL": 0x44,
		"4": 0x31, "DIV": 0x35, "1": 0x21, "MINUS": 0x25, "0": 0x11, "FORMAT": 0x14, "EXE": 0x15, "AC": 0x07}
	for k, code := range gintCodes {
		r, c, _ := CG100Key(k)
		if c != code>>4 || r != 7-code&7 {
			t.Errorf("%s: (row %d, col %d), gint code %#x", k, r, c, code)
		}
	}
	if len(CG100KeyNames()) != 50 {
		t.Errorf("%d keys", len(CG100KeyNames()))
	}
}

// The DCS panel: the ID read, a window, a memory write that wraps inside it, the OS's area at
// columns 6..389 in renderOS, display off, and the save-state round trip.
func TestCG100DCSPanel(t *testing.T) {
	pfc := &base{nm: "PFC", bs: 0xA4050000, sz: 0x1000, regs: map[uint32]uint32{}}
	l := newLCD(pfc)
	l.dcs = &dcsPanel{id: dcsPanelID, xe: panelW - 1, ye: panelH - 1}
	cmd := func(c uint32, p ...uint32) {
		pfc.regs[0x13C] = 0
		l.write(0xB4000000, 2, c)
		pfc.regs[0x13C] = 0x10
		for _, v := range p {
			l.write(0xB4000000, 2, v)
		}
	}
	cmd(0xDA)
	if l.read(0xB4000000, 2); l.read(0xB4000000, 2) != dcsPanelID {
		t.Fatal("panel ID")
	}
	cmd(0x29)
	cmd(0x2A, 0, 6, 0, 7)    // columns 6..7 = OS x 0..1
	cmd(0x2B, 0, 10, 0, 11)  // rows 10..11
	cmd(0x2C, 1, 2, 3, 4, 5) // the fifth pixel wraps to (6, 10)
	dst := make([]byte, fbBytes)
	l.renderOS(dst)
	px := func(x, y int) uint32 { i := (y*FbWidth + x) * 2; return uint32(dst[i])<<8 | uint32(dst[i+1]) }
	if px(0, 10) != 5 || px(1, 10) != 2 || px(0, 11) != 3 || px(1, 11) != 4 {
		t.Errorf("pixels %d %d %d %d", px(0, 10), px(1, 10), px(0, 11), px(1, 11))
	}
	m := l.stateMap()
	l2 := newLCD(pfc)
	l2.dcs = &dcsPanel{id: dcsPanelID}
	l2.restoreState(m)
	a, b := *l2.dcs, *l.dcs
	a.p, b.p, a.n, b.n = [4]uint8{}, [4]uint8{}, 0, 0 // a command's parameters in flight are not kept
	if fmt.Sprint(a) != fmt.Sprint(b) {
		t.Errorf("restored %+v, want %+v", a, b)
	}
	cmd(0x28)
	if l.lit() {
		t.Error("lit after display off")
	}
}

func cg100TestImage(t *testing.T) []byte {
	t.Helper()
	p := os.Getenv("CG100_FLASH")
	if p == "" {
		p = "../os/flash_dump/flash_full_32mb.bin"
	}
	img, err := os.ReadFile(p)
	if err != nil || !CG100Image(img) {
		t.Skip("no fx-CG100 flash image (CG100_FLASH)")
	}
	if osAddrsFor(img, cg100OSs) == (osAddrs{}) {
		t.Skip("not OS 02.20")
	}
	return img
}

var cg100Home struct {
	once sync.Once
	blob []byte
	err  error
}

// cg100AtHome returns a machine at HOME after a warm start (made once per test run, then
// resumed), at the cgemu pace.
func cg100AtHome(t *testing.T) *Emulator {
	img := cg100TestImage(t)
	cg100Home.once.Do(func() {
		e := NewEmulator(img)
		e.SetInstrPerSecond(CG100InstrPerSecond)
		e.mmio.unknownPC = map[[2]uint32]int{}
		e.SetWarmBoot()
		for i := 0; i < 60 && !(e.AtMainMenu() && e.FrameGen() > 1); i++ {
			e.Step(CG100InstrPerSecond / 10)
		}
		e.Step(CG100InstrPerSecond / 2)
		if !e.AtMainMenu() {
			cg100Home.err = fmt.Errorf("warm start: not at HOME (pc %08x, fault %q)", e.cpu.pc, e.Fault())
			return
		}
		if len(e.mmio.unknownPC) != 0 {
			cg100Home.err = fmt.Errorf("unmapped accesses: %v", e.mmio.unknownPC)
			return
		}
		cg100Home.blob, cg100Home.err = e.Snapshot()
	})
	if cg100Home.err != nil {
		t.Fatal(cg100Home.err)
	}
	e := NewEmulator(img)
	if err := e.Resume(cg100Home.blob); err != nil {
		t.Fatal(err)
	}
	e.SetInstrPerSecond(CG100InstrPerSecond)
	return e
}

func cg100Run(e *Emulator, ms int) {
	e.Step(int(uint64(ms) * CG100InstrPerSecond / 1000))
}

func cg100Press(t *testing.T, e *Emulator, keys ...string) {
	t.Helper()
	for _, k := range keys {
		r, c, ok := CG100Key(k)
		if !ok {
			t.Fatalf("key %s", k)
		}
		e.InjectKey(r, c)
		cg100Run(e, 300)
		cg100Settle(e)
	}
}

// cg100Settle runs until the CPU sleeps and the panel has not changed for 200 ms (at most
// 10 s), as cgemu does after a key.
func cg100Settle(e *Emulator) {
	gen, still := e.FrameGen(), 0
	for t := 0; t < 10000; t += 100 {
		cg100Run(e, 100)
		if g := e.FrameGen(); g != gen {
			gen, still = g, 0
		} else if still += 100; still >= 200 && e.Asleep() {
			return
		}
	}
}

// A warm start reaches HOME with no unmapped access (cg100AtHome), the panel is the DCS one
// and shows the battery full; the setup wizard does not run.
func TestCG100WarmStart(t *testing.T) {
	e := cg100AtHome(t)
	if e.mem.R32(0xFD8017C4) != 0 || e.mem.R32(0xFD801A2C) != 0xCA02 {
		t.Errorf("warm flag %x, model code %x", e.mem.R32(0xFD8017C4), e.mem.R32(0xFD801A2C))
	}
	if e.mem.R8(0x8C0788C2) != 3 {
		t.Errorf("battery state %d, want 3 (full)", e.mem.R8(0x8C0788C2))
	}
	if e.mmio.lcd.dcs == nil || !e.mmio.lcd.lit() {
		t.Error("panel")
	}
}

// Files go into the storage through OS 02.20's own calls, and the loader starts an add-in from
// HOME as on the calculator: here CG100+ (CGOS.g3a, in the dump's storage), which maps its code
// with the MMU and draws its own HOME.
func TestCG100StorageAndLoader(t *testing.T) {
	e := cg100AtHome(t)
	data := []byte("emu1 test file\n")
	if err := e.InstallFile("EMUTEST.txt", data); err != nil {
		t.Fatal(err)
	}
	l, err := e.ListStorage("EMUTEST.txt")
	if err != nil || len(l) != 1 || l[0].Size != uint32(len(data)) {
		t.Fatalf("listing %+v, %v", l, err)
	}
	i, err := e.LoaderIndex("CGOS.g3a")
	if err != nil || i < 0 {
		t.Skipf("no CGOS.g3a in this dump's storage (%v)", err)
	}
	gen := e.FrameGen()
	cg100Press(t, e, LoaderKeys(i)...)
	cg100Run(e, 3000)
	if !e.mem.mmuAt || e.FrameGen() == gen || e.Fault() != "" {
		t.Errorf("CG100+ did not start: mmu %v, fault %q", e.mem.mmuAt, e.Fault())
	}
	if !e.mmio.lcd.lit() {
		t.Error("panel off")
	}
}

// Casio's emulator's screens, replayed: every shot of refs/cases.txt identical, but for the
// blinking text cursor (Casio's blinks in real time).
func TestCG100Screens(t *testing.T) {
	dir := os.Getenv("CG100_REFS")
	if dir == "" {
		dir = "../../refs"
	}
	f, err := os.Open(filepath.Join(dir, "cases.txt"))
	if err != nil {
		t.Skip("no reference screens (CG100_REFS)")
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, steps, ok := strings.Cut(sc.Text(), ":")
		if !ok || strings.HasPrefix(name, "#") {
			continue
		}
		t.Run(name, func(t *testing.T) {
			e := cg100AtHome(t)
			for _, s := range strings.Fields(steps) {
				switch k, v, _ := strings.Cut(s, "="); k {
				case "wait":
					ms, _ := strconv.Atoi(v)
					cg100Run(e, ms)
				case "shot":
					if d := screenDiff(t, e, filepath.Join(dir, v+".png")); d != "" {
						t.Errorf("%s: %s", v, d)
					}
				default:
					cg100Press(t, e, s)
				}
			}
		})
	}
}

// screenDiff compares the OS's area with a reference PNG: "" when identical or when every
// difference is a text cursor (a column at most 3 pixels wide and 8 or more tall).
func screenDiff(t *testing.T, e *Emulator, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return err.Error()
	}
	defer f.Close()
	ref, _, err := image.Decode(f)
	if err != nil {
		return err.Error()
	}
	buf := make([]byte, fbBytes)
	e.FramebufferRGB565(buf)
	var diff [][2]int
	for y := 0; y < FbHeight; y++ {
		for x := 0; x < FbWidth; x++ {
			c := uint32(buf[(y*FbWidth+x)*2])<<8 | uint32(buf[(y*FbWidth+x)*2+1])
			r, g, b, _ := ref.At(x, y).RGBA()
			if r>>11 != c>>11 || g>>10 != c>>5&0x3F || b>>11 != c&0x1F {
				diff = append(diff, [2]int{x, y})
			}
		}
	}
	if len(diff) == 0 {
		return ""
	}
	// a cursor is one narrow block of columns (at most 3 wide), each 8 or more pixels tall
	cols := map[int][2]int{} // x -> lowest, highest y
	for _, p := range diff {
		c, ok := cols[p[0]]
		if !ok {
			c = [2]int{p[1], p[1]}
		}
		cols[p[0]] = [2]int{min(c[0], p[1]), max(c[1], p[1])}
	}
	runs, width, prev, start := 0, 0, -10, 0
	tall := true
	for x := 0; x < FbWidth; x++ {
		c, ok := cols[x]
		if !ok {
			continue
		}
		if x != prev+1 {
			runs++
			start = x
		}
		width = max(width, x-start+1)
		tall = tall && c[1]-c[0] >= 7
		prev = x
	}
	if width <= 3 && tall {
		return "" // the cursor, in another blink phase
	}
	return fmt.Sprintf("%d pixels differ (%d column runs, widest %d)", len(diff), runs, width)
}

// FRQCR changes scale the instructions per calculator second by the CPU clock (cg100.go).
func TestCG100CPUClock(t *testing.T) {
	if c := cpuClock(0x0F011112, 0x4384); c != cg100OSClock {
		t.Errorf("OS clock %d", c)
	}
	img := make([]byte, 0x400000)
	copy(img[0x300:], "876")
	bus := NewMMIOBus()
	NewMemory(img, bus)
	bus.cpg.write(0xA4150050, 4, 0x4384)
	bus.SetInstrPerSecond(45_000_000)
	for _, c := range []struct{ frqcr, ips uint64 }{{0x9F011213, 90_000_000}, {0x8F111112, 22_500_000}, {0x8F011112, 45_000_000}} {
		bus.cpg.write(0xA4150000, 4, uint32(c.frqcr))
		if bus.instrPerSec != c.ips {
			t.Errorf("FRQCR %08x: %d instructions/s, want %d", c.frqcr, bus.instrPerSec, c.ips)
		}
	}
	cg50 := NewMMIOBus()
	cg50.cpg.write(0xA4150000, 4, 0x9F011213)
	if cg50.SetInstrPerSecond(45_000_000); cg50.instrPerSec != 45_000_000 {
		t.Error("the fx-CG50 model scaled")
	}
}
