//go:build probe

package cg50emu

// Probes for the fx-CG100 (OS 02.20) model. CG100_FLASH = the 32 MB dump (default
// ../os/flash_dump/flash_full_32mb.bin). Shots go to $CG100_SHOTS (default /tmp/cg100).

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"sort"
	"strings"
	"testing"
)

func cg100Flash(t *testing.T) []byte {
	p := os.Getenv("CG100_FLASH")
	if p == "" {
		p = "../os/flash_dump/flash_full_32mb.bin"
	}
	img, err := os.ReadFile(p)
	if err != nil {
		t.Skip("no image: ", err)
	}
	if string(img[0x300:0x303]) != "876" {
		t.Skip("not an fx-CG100 image")
	}
	return img
}

func cg100Dir() string {
	d := os.Getenv("CG100_SHOTS")
	if d == "" {
		d = "/tmp/cg100"
	}
	os.MkdirAll(d, 0o755)
	return d
}

func dumpUnknown(t *testing.T, e *Emulator) {
	type kv struct {
		k [2]uint32
		n int
	}
	var l []kv
	for k, n := range e.mmio.unknownPC {
		l = append(l, kv{k, n})
	}
	sort.Slice(l, func(i, j int) bool { return l[i].k[0] < l[j].k[0] || l[i].k[0] == l[j].k[0] && l[i].k[1] < l[j].k[1] })
	for _, x := range l {
		rw := "R"
		if x.k[1]&1 != 0 {
			rw = "W"
		}
		t.Logf("unmapped %s %08x pc=%08x x%d", rw, x.k[0], x.k[1]&^1, x.n)
	}
}

// TestCG100ColdProbe: cold boot, shots every 50M instructions, the unmapped accesses.
func TestCG100ColdProbe(t *testing.T) {
	img := cg100Flash(t)
	e := NewEmulator(img)
	e.mmio.unknownPC = map[[2]uint32]int{}
	if os.Getenv("CG100_NOLEGACY") != "" {
		e.mmio.periphIRQ.adcMode = true // no legacy periodic 0x560
	}
	if os.Getenv("CG100_WARM") != "" {
		e.SetWarmBoot()
	}
	n := 12
	fmt.Sscan(os.Getenv("CG100_STEPS"), &n)
	for i := 1; i <= n; i++ {
		e.Step(50_000_000)
		if f := e.Fault(); f != "" {
			t.Log(f)
			break
		}
		savePNG(t, e, fmt.Sprintf("cg100_cold_%02d", i))
		t.Logf("%d: pc=%08x pushes=%d idle=%d warm=%x model=%x app=%d menu=%v ticks=%d", i, e.cpu.pc, e.Pushes(), e.cpu.idle, e.mem.R32(0xFD8017C4), e.mem.R32(0xFD801A2C), e.mem.R8(0x8C0B1308), e.atMainMenu(), e.mmio.timerTicks)
	}
	dumpUnknown(t, e)
}

// cg100KeyCodes: Casio's own emulator's key numbers (its buttons' key-N classes) = 0x<bit+1><byte+1>
// of the KEYSC matrix.
var cg100KeyCodes = map[string]uint32{
	"ON": 122, "HOME": 106, "PREVTAB": 90, "UP": 74, "NEXTTAB": 58, "PGUP": 42, "PGDOWN": 41,
	"SETTINGS": 121, "BACK": 105, "LEFT": 89, "OK": 73, "RIGHT": 57,
	"SHIFT": 120, "ALPHA": 104, "VARIABLE": 88, "DOWN": 72, "CATALOG": 56, "TOOLS": 40,
	"XTT": 119, "FRAC": 103, "SQRT": 87, "POW": 71, "SQUARE": 55, "EXP": 39,
	"COMMA": 118, "SIN": 102, "COS": 86, "TAN": 70, "LPAR": 54, "RPAR": 38,
	"7": 117, "8": 101, "9": 85, "DEL": 69, "AC": 17, "4": 116, "5": 100, "6": 84, "MUL": 68, "DIV": 52,
	"1": 115, "2": 99, "3": 83, "PLUS": 67, "MINUS": 51, "0": 114, "DOT": 98, "EXP10": 82, "FORMAT": 66, "EXE": 50,
}

func cg100Tap(e *Emulator, name string) {
	c := cg100KeyCodes[name]
	e.InjectKey(c>>4-1, c&15-1)
}

// TestCG100KeysProbe: warm boot to HOME, then CG100_KEYS (space-separated names); a shot after each.
func TestCG100KeysProbe(t *testing.T) {
	img := cg100Flash(t)
	e := NewEmulator(img)
	if os.Getenv("CG100_LCDLOG") != "" {
		e.mmio.lcd.hist, e.mmio.lcd.cpu = map[string]int{}, e.cpu
		if e.mmio.lcd.dcs != nil {
			e.mmio.lcd.dcs.log = e.mmio.lcd.hist
		}
		defer func() {
			var ks []string
			for k := range e.mmio.lcd.hist {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			for _, k := range ks {
				t.Logf("lcd %s x%d", k, e.mmio.lcd.hist[k])
			}
		}()
	}
	e.mmio.unknownPC = map[[2]uint32]int{}
	e.SetWarmBoot()
	e.Step(150_000_000)
	keys := strings.Fields(os.Getenv("CG100_KEYS"))
	for i, k := range keys {
		if _, ok := cg100KeyCodes[k]; !ok {
			t.Fatalf("unknown key %s", k)
		}
		cg100Tap(e, k)
		e.Step(60_000_000)
		savePNG(t, e, fmt.Sprintf("cg100_k%02d_%s", i, k))
		savePanelPNG(t, e, fmt.Sprintf("%s/panel_k%02d_%s.png", os.TempDir(), i, k))
		t.Logf("%s: pc=%08x app=%d fault=%q", k, e.cpu.pc, e.mem.R8(0x8C0B1308), e.Fault())
	}
	dumpUnknown(t, e)
}

func savePanelPNG(t *testing.T, e *Emulator, path string) {
	buf := make([]byte, PanelWidth*PanelHeight*4)
	e.FramebufferRGBA(buf)
	img := image.NewRGBA(image.Rect(0, 0, PanelWidth, PanelHeight))
	copy(img.Pix, buf)
	f, _ := os.Create(path)
	png.Encode(f, img)
	f.Close()
}

func TestCG100SettleProbe(t *testing.T) {
	e := NewEmulator(cg100Flash(t))
	ips := uint64(45_000_000)
	fmt.Sscan(os.Getenv("CG100_IPS"), &ips)
	e.SetInstrPerSecond(ips)
	e.SetWarmBoot()
	g := e.FrameGen()
	for i := 0; i < 60; i++ {
		e.Step(int(ips / 10))
		if ng := e.FrameGen(); ng != g || i%10 == 0 {
			t.Logf("%.1fs gen %d->%d menu=%v pc=%08x sleeping=%v", float64(i+1)/10, g, ng, e.AtMainMenu(), e.cpu.pc, e.cpu.sleeping)
			g = ng
		}
	}
}
