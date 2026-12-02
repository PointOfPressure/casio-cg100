package cg50emu

import "testing"

// flashWithModel returns a small flash image whose boot area carries the given model string at 0x300.
func flashWithModel(model string) []byte {
	img := make([]byte, 0x1000)
	for i := range img {
		img[i] = 0xFF
	}
	copy(img[0x300:], model)
	return img
}

func accessFaults(f func()) (faulted bool) {
	defer func() {
		if recover() != nil {
			faulted = true
		}
	}()
	f()
	return false
}

// An fx-CG10/20 image ("755x" at 0x300) gets 2 MB of RAM at physical 0x08000000, through the
// cached (0x88..) and uncached (0xA8..) mirrors, for data, instruction fetch and DMA sources.
func TestPrizmRAMWindow(t *testing.T) {
	m := NewMemory(flashWithModel("755A"), nil)
	m.W32(0x88000010, 0x12345678)
	if v := m.R32(0xA8000010); v != 0x12345678 {
		t.Fatalf("uncached mirror reads %08x", v)
	}
	m.W16(0xA81FFFFE, 0xBEEF) // last halfword of the 2 MB
	if v := m.R16(0x881FFFFE); v != 0xBEEF {
		t.Fatalf("end of window reads %04x", v)
	}
	if v := m.fetch16(0x88000010); v != 0x1234 {
		t.Fatalf("fetch16 reads %04x", v)
	}
	if b := m.span(0xA8000010, 4); b[0] != 0x12 || b[3] != 0x78 {
		t.Fatalf("span reads % x", b)
	}
	if !accessFaults(func() { m.R32(0x88200000) }) {
		t.Fatal("read past the 2 MB window did not fault")
	}
	if !prizmImage(flashWithModel("755F")) {
		t.Fatal("755F not recognised")
	}
}

// fx-CG50 / Graph 90+E images ("810x") keep the old map: nothing at physical 0x08000000.
func TestNoPrizmRAMOnCG50(t *testing.T) {
	for _, model := range []string{"810A", "810F"} {
		m := NewMemory(flashWithModel(model), nil)
		if prizmImage(flashWithModel(model)) || m.pramN != 0 {
			t.Fatalf("%s treated as fx-CG10/20", model)
		}
		if !accessFaults(func() { m.W32(0x88000010, 1) }) {
			t.Fatalf("%s: write to 0x88000010 did not fault", model)
		}
		m.W32(0x8C000010, 0xCAFEF00D)
		if v := m.R32(0xAC000010); v != 0xCAFEF00D {
			t.Fatalf("%s: DRAM reads %08x", model, v)
		}
	}
}

// The battery A/D reading is per model, so both OSes see a normal (level 2) battery.
func TestBatteryReadingPerModel(t *testing.T) {
	for model, want := range map[string]uint32{"810A": adcBatteryRaw, "810F": adcBatteryRaw, "755A": adcBatteryRawPrizm} {
		bus := NewMMIOBus()
		NewMemory(flashWithModel(model), bus)
		if v := bus.Read(0xA4610082, 2); v != want {
			t.Fatalf("%s: battery reads %#x, want %#x", model, v, want)
		}
	}
}

// The OS variables the host uses (warm-boot flag, MAIN MENU flag) are chosen per build: an
// fx-CG10/20 image gets the table whose literal-pool words its code holds, an unknown build
// none; fx-CG50 images keep the OS 3.60 ones.
func TestOSAddrsPerBuild(t *testing.T) {
	put := func(img []byte, va, v uint32) {
		o := va & 0x0FFFFFFF
		img[o], img[o+1], img[o+2], img[o+3] = byte(v>>24), byte(v>>16), byte(v>>8), byte(v)
	}
	build := func(model string, v *osAddrs) []byte {
		img := make([]byte, 0x340000)
		copy(img[0x300:], model)
		if v != nil {
			put(img, v.warmFlagRef, v.warmFlag)
			put(img, v.menuFlagRef, v.menuFlag)
		}
		return img
	}
	for i := range prizmOSs {
		v := prizmOSs[i]
		if got := NewMemory(build("755A", &v), nil).osv; got != v {
			t.Errorf("build %d: got %+v", i, got)
		}
	}
	if got := NewMemory(build("755A", nil), nil).osv; got != (osAddrs{}) {
		t.Errorf("unknown fx-CG10/20 build: got %+v", got)
	}
	if got := NewMemory(build("810A", nil), nil).osv; got != cg50OS {
		t.Errorf("fx-CG50 image: got %+v", got)
	}
}
