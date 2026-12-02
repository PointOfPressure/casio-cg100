//go:build probe

package cg50emu

// Probe: drive an fx-CG10/20 image with keys from a cold boot and save the screen after each.
//   CG20_FLASH  the flash image (required)
//   CG20_KEYS   comma list of key names (c47Keys: 0-9 . EXE + - * / EXIT DEL SHIFT ALPHA F1..F6
//               UP DOWN LEFT RIGHT OPTN VARS MENU AC ...), "wait:N" (N x 100 M instructions),
//               "install=PATH" (InstallAddin / InstallFile by extension), "addin" (wait for an
//               add-in's entry point after the previous key), "restart" / "warmrestart" (a new
//               machine from the current flash: RAM lost, storage kept; warm = SetWarmBoot)
//   frames: $TMPDIR/cg50_cg20_NN.png (00 = the first screen the OS waits on)
//   TMPDIR=<dir> go -C emu_go test -tags probe -run TestCG20Session -count=1 -v .

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// cg20Settle runs until the OS has slept (waited for a key) for 30M instructions.
func cg20Settle(t *testing.T, e *Emulator, budget uint64) {
	start, slept := e.cpu.cycles, uint64(0)
	for e.cpu.cycles-start < budget {
		e.Step(1_000_000)
		if f := e.Fault(); f != "" {
			t.Fatalf("fault: %s (pc %08x)", f, e.cpu.pc)
		}
		if e.cpu.sleeping {
			if slept == 0 {
				slept = e.cpu.cycles
			}
			if e.cpu.cycles-slept > 30_000_000 {
				return
			}
		} else {
			slept = 0
		}
	}
	t.Logf("not settled after %dM (pc %08x)", budget/1_000_000, e.cpu.pc)
}

func TestCG20Session(t *testing.T) {
	path := os.Getenv("CG20_FLASH")
	if path == "" {
		t.Skip("set CG20_FLASH")
	}
	img, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	e := NewEmulator(img)
	if os.Getenv("CG20_WARM") != "" { // as CG50 Studio does for a 32 MB image
		e.SetWarmBoot()
	}
	cg20Settle(t, e, 2_000_000_000)
	savePNG(t, e, "cg20_00")
	t.Logf("00 boot settled at %dM, pc %08x", e.cpu.cycles/1_000_000, e.cpu.pc)
	keys := strings.Split(os.Getenv("CG20_KEYS"), ",")
	for i, k := range keys {
		k = strings.TrimSpace(k)
		switch {
		case k == "":
			continue
		case strings.HasPrefix(k, "install="):
			data, err := os.ReadFile(k[8:])
			if err != nil {
				t.Fatal(err)
			}
			name := filepath.Base(k[8:])
			if strings.EqualFold(filepath.Ext(name), ".g3a") {
				err = e.InstallAddin(name, data)
			} else {
				err = e.InstallFile(name, data)
			}
			t.Logf("install %s (%d bytes): err=%v, at main menu=%v", name, len(data), err, e.atMainMenu())
		case k == "addin":
			for n := 0; e.cpu.pc != 0x00300000; n++ {
				if n > 300_000_000 || e.Fault() != "" {
					t.Fatalf("no add-in started (%s, pc %08x)", e.Fault(), e.cpu.pc)
				}
				e.Step(1)
			}
			t.Logf("add-in entry reached")
			e.Step(300_000_000)
		case k == "restart" || k == "warmrestart":
			e = NewEmulator(e.FlashImage())
			if k == "warmrestart" {
				e.SetWarmBoot()
			}
			cg20Settle(t, e, 2_000_000_000)
		case strings.HasPrefix(k, "snap="): // the 2 MB of RAM to $TMP/cg50_cg20_snap_NAME.bin
			os.WriteFile(fmt.Sprintf("%s/cg50_cg20_snap_%s.bin", os.TempDir(), k[5:]), e.mem.dram[:PrizmRamSize], 0o644)
		case strings.HasPrefix(k, "wait:"):
			n, _ := strconv.Atoi(k[5:])
			e.Step(n * 100_000_000)
		default:
			rc, ok := c47Keys[k]
			if !ok {
				t.Fatalf("unknown key %q", k)
			}
			e.InjectKey(rc[0], rc[1])
			e.Step(20_000_000)
		}
		cg20Settle(t, e, 1_500_000_000)
		name := fmt.Sprintf("cg20_%02d", i+1)
		savePNG(t, e, name)
		t.Logf("%02d %-6s -> %dM, pc %08x", i+1, k, e.cpu.cycles/1_000_000, e.cpu.pc)
	}
}
