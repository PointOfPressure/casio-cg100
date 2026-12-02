package cg50emu

// fx-CG10/20 images. TestCG20Boot: one boots to its first setup screen (Message Language)
// without a fault, idles, and sees a normal battery. TestCG20Use: setup, Run-Matrix, installs,
// a warm restart. Both need an image (the OS from 0, model "755x" at 0x300; checked with both
// builds of OS 3.12), so they run only when CG20_FLASH names one:
//   CG20_FLASH=<image> go -C emu_go test -run TestCG20 -count=1 -v .

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/png"
	"os"
	"testing"
)

const (
	cg20IdlePC     = 0xA002088C // the OS idle loop, where it sleeps waiting for a key
	cg20BattLevel  = 0x88090C16 // level the battery function 0x801d096c last stored
	cg20BootBudget = 1_200_000_000
	// the Message Language screen with a blue (level 2) battery icon, as RGBA
	cg20Language = "0b4ca45866cf9b5f6ad8911fb38d55e8b47db8de35a29b033f3df84bbbde564b"
	// Run-Matrix after 1÷3 EXE, rows 22-71: "1÷3" and "0.3333333333"
	cg20OneThird = "2c656223ca287ebc5712530405ca09cff40920c0ba04b244624810de3f3cccf6"
)

func TestCG20Boot(t *testing.T) {
	path := os.Getenv("CG20_FLASH")
	if path == "" {
		t.Skip("set CG20_FLASH to an fx-CG10/20 flash image")
	}
	img, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !prizmImage(img) {
		t.Fatalf("%s: model %q at 0x300 is not an fx-CG10/20 one", path, img[0x300:0x304])
	}
	e := NewEmulator(img)
	if e.mem.pramN != PrizmRamSize || e.mmio.periphIRQ.battery != adcBatteryRawPrizm {
		t.Fatal("image not set up as an fx-CG10/20")
	}

	// Run until the OS has drawn its first screen and settled in the idle loop for a while.
	idle, done := 0, uint64(0)
	for ; done < cg20BootBudget && idle < 5; done += 10_000_000 {
		e.Step(10_000_000)
		if f := e.Fault(); f != "" {
			t.Fatalf("fault after %dM instructions: %s (pc %08x)", done/1_000_000, f, e.PC())
		}
		if e.PC()&^0xFF == cg20IdlePC&^0xFF && e.Pushes() > 0 {
			idle++
		} else {
			idle = 0
		}
	}
	if idle < 5 {
		t.Fatalf("not idle after %dM instructions: pc %08x, %d LCD pushes", done/1_000_000, e.PC(), e.Pushes())
	}
	t.Logf("idle after %dM instructions, %d LCD pushes", done/1_000_000, e.Pushes())

	if lv := e.mem.R8(cg20BattLevel); lv != 2 {
		t.Errorf("battery level %#x, want 2 (normal)", lv)
	}

	cg20Screen(t, e, "language", cg20Language, 0, PanelHeight)
}

// cg20Screen compares the hash of the LCD panel's rows [y0, y1); on a mismatch it saves the
// whole panel as $TMP/cg50_cg20_<name>.png to look at.
func cg20Screen(t *testing.T, e *Emulator, name, want string, y0, y1 int) {
	t.Helper()
	buf := make([]byte, PanelWidth*PanelHeight*4)
	e.FramebufferRGBA(buf)
	sum := fmt.Sprintf("%x", sha256.Sum256(buf[y0*PanelWidth*4:y1*PanelWidth*4]))
	if sum == want {
		return
	}
	path := fmt.Sprintf("%s/cg50_cg20_%s.png", os.TempDir(), name)
	if f, err := os.Create(path); err == nil {
		png.Encode(f, &image.RGBA{Pix: buf, Stride: PanelWidth * 4, Rect: image.Rect(0, 0, PanelWidth, PanelHeight)})
		f.Close()
	}
	t.Errorf("%s: screen sha256 %s, want %s (saved %s)", name, sum, want, path)
}

// cg20WaitIdle runs until the OS has slept (waited for a key) for 30M instructions.
func cg20WaitIdle(t *testing.T, e *Emulator, budget uint64) {
	t.Helper()
	start, slept := e.cpu.cycles, uint64(0)
	for e.cpu.cycles-start < budget {
		e.Step(1_000_000)
		if f := e.Fault(); f != "" {
			t.Fatalf("fault: %s (pc %08x)", f, e.cpu.pc)
		}
		if !e.cpu.sleeping {
			slept = 0
		} else if slept == 0 {
			slept = e.cpu.cycles
		} else if e.cpu.cycles-slept > 30_000_000 {
			return
		}
	}
	t.Fatalf("not idle after %dM instructions (pc %08x)", budget/1_000_000, e.cpu.pc)
}

func cg20Keys(t *testing.T, e *Emulator, keys ...[2]uint32) {
	t.Helper()
	for _, k := range keys {
		e.InjectKey(k[0], k[1])
		e.Step(20_000_000)
		cg20WaitIdle(t, e, 1_500_000_000)
	}
}

// Using an fx-CG10/20 image like a calculator (CG20_FLASH, as TestCG20Boot): the first-boot
// setup leads to the MAIN MENU; Run-Matrix computes; an add-in and a data file install from
// the MAIN MENU through the OS, the add-in starts, and both survive a restart, which with the
// warm flag set skips the setup.
func TestCG20Use(t *testing.T) {
	path := os.Getenv("CG20_FLASH")
	if path == "" {
		t.Skip("set CG20_FLASH to an fx-CG10/20 flash image")
	}
	img, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var (
		f1, f6, exe, menu = [2]uint32{6, 9}, [2]uint32{1, 9}, [2]uint32{2, 1}, [2]uint32{3, 8}
		left, one, three  = [2]uint32{2, 8}, [2]uint32{6, 2}, [2]uint32{4, 2}
		div               = [2]uint32{2, 3}
	)
	e := NewEmulator(img)
	cg20WaitIdle(t, e, 2_000_000_000)
	// Message Language, Display Settings, Power Properties: Next; Battery Settings: SELECT,
	// Yes (to its warning), Finish
	cg20Keys(t, e, f6, f6, f6, f1, f1, f6)
	if !e.atMainMenu() {
		t.Fatal("not at the MAIN MENU after the setup")
	}

	cg20Keys(t, e, exe, one, div, three, exe)          // Run-Matrix: 1÷3
	cg20Screen(t, e, "onethird", cg20OneThird, 22, 72) // the expression and result, not the cursor
	cg20Keys(t, e, menu)

	g3a, err := os.ReadFile("testdata/aluprobe.g3a")
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 100_001)
	for i := range data {
		data[i] = byte(i*7 + i>>9)
	}
	if err := e.InstallAddin("ALUPROB2.g3a", g3a); err != nil {
		t.Fatal(err)
	}
	if err := e.InstallFile("DATA.bin", data); err != nil {
		t.Fatal(err)
	}
	if !e.atMainMenu() {
		t.Fatal("not back at the MAIN MENU after installing")
	}
	check := func(when string) {
		if got := readFile(t, e, "ALUPROB2.g3a", len(g3a)); !bytes.Equal(got, g3a) {
			t.Fatalf("%s: the add-in read back differs", when)
		}
		if got := readFile(t, e, "DATA.bin", len(data)); !bytes.Equal(got, data) {
			t.Fatalf("%s: the data file read back differs", when)
		}
	}
	check("installed")

	// a restart: a new machine from the flash, RAM lost; warm, so no setup
	e = NewEmulator(e.FlashImage())
	e.SetWarmBoot()
	cg20WaitIdle(t, e, 2_000_000_000)
	if !e.atMainMenu() {
		t.Fatal("warm restart: not at the MAIN MENU")
	}
	check("after a restart")
	// the add-in's icon is the last one: LEFT from the first wraps to it, EXE starts it
	e.InjectKey(left[0], left[1])
	e.Step(30_000_000)
	e.InjectKey(exe[0], exe[1])
	for i := 0; i < 300 && e.cpu.pc != 0x00300000; i++ {
		e.Step(1_000_000)
	}
	if e.cpu.pc != 0x00300000 && !e.mem.mmuAt {
		t.Fatalf("the installed add-in did not start (pc %#x)", e.cpu.pc)
	}
}
