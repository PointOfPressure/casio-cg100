package cg50emu

// An fx-CG10/20 flash image boots to its first setup screen (Message Language) without a
// fault, idles, and sees a normal battery. Needs an image, so it runs only when
// CG20_FLASH names one (a 32 MB flash with the OS at 0x20000, model "755x" at 0x300):
//   CG20_FLASH=<image> go -C emu_go test -run TestCG20Boot -count=1 -v .

import (
	"crypto/sha256"
	"fmt"
	"os"
	"testing"
)

const (
	cg20IdlePC     = 0xA002088C // the OS idle loop, where it sleeps waiting for a key
	cg20BattLevel  = 0x88090C16 // level the battery function 0x801d096c last stored
	cg20BootBudget = 1_200_000_000
	// the Message Language screen with a blue (level 2) battery icon, as RGBA
	cg20Screen = "0b4ca45866cf9b5f6ad8911fb38d55e8b47db8de35a29b033f3df84bbbde564b"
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

	buf := make([]byte, PanelWidth*PanelHeight*4)
	e.FramebufferRGBA(buf)
	sum := fmt.Sprintf("%x", sha256.Sum256(buf))
	if sum != cg20Screen {
		t.Errorf("screen sha256 %s, want %s", sum, cg20Screen)
	}
}
