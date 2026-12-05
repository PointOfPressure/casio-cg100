//go:build probe

package cg50emu

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestHLEBlitKeys is TestHLEBlitMatchesInterpreter on a key script of your own: every OS
// blitter call (hle.go) runs both ways from the same machine state, the real code and
// hleBlit, and each call whose VRAM/DRAM differs is logged with its descriptor. The session
// then goes on from the real code's result, so one bad call does not hide the next.
//
//	HLEKEYS="5,wait:3000,SIN,XOT,EXE,F6,wait:8000,shot:graph" go test -tags probe -run TestHLEBlitKeys -v .
//
// Keys as in TestFranken (franken_probe_test.go); the script starts at the MAIN MENU of the
// 3.60 32 MB image (CG50_FLASH / CG50_STATE). Screens go to HLEKEYS_OUT.
func TestHLEBlitKeys(t *testing.T) {
	flash, err := os.ReadFile(envOr("CG50_FLASH", "../os/flash_dump/flash_full_32mb.bin"))
	if err != nil {
		t.Skip("no 32 MB flash image (CG50_FLASH)")
	}
	st, err := os.ReadFile(envOr("CG50_STATE", "../os/flash_dump/cg50_state_32mb.bin"))
	if err != nil {
		t.Skip("no 32 MB save-state (CG50_STATE)")
	}
	out := envOr("HLEKEYS_OUT", filepath.Join(os.TempDir(), "hlekeys"))
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}
	const ips = 100_000_000
	e := NewEmulator(flash)
	if err := e.Resume(st); err != nil {
		t.Fatal(err)
	}
	e.SetInstrPerSecond(ips)
	e.Step(20_000_000)
	(&rcSession{t, e}).home()
	c, m := e.cpu, e.mem

	dram := make([]byte, len(m.dram))
	handled, fallback, bad := 0, 0, 0
	seen := map[string]int{}
	run := func(budget int) {
		for i := 0; i < budget; i++ {
			if c.pc != hleBlitEntry {
				e.Step(1)
				continue
			}
			d := c.r[4]
			desc := fmt.Sprintf("x %d y %d xo %d yo %d w %d h %d fmt %d data %08x fg %d bg %d tr %#x rop %d mode2 %d blend %d r5 %d",
				int32(m.Read(d, 4)), int32(m.Read(d+4, 4)), int32(m.Read(d+8, 4)), int32(m.Read(d+0xc, 4)),
				int32(m.Read(d+0x10, 4)), int32(m.Read(d+0x14, 4)), m.Read(d+0x18, 1), m.Read(d+0x1c, 4),
				m.Read(d+0x20, 1), m.Read(d+0x21, 1), m.Read(d+0x22, 1), m.Read(d+0x24, 1), m.Read(d+0x25, 1),
				int32(m.Read(d+0x28, 4)), c.r[5])
			r0, sr0, pc0, pr0, macl0, cyc0 := c.r, c.sr, c.pc, c.pr, c.macl, c.cycles
			copy(dram, m.dram)
			c.sr |= srBL // the real code, interrupts masked so nothing else touches memory
			for !(c.pc == pr0 && c.r[15] == r0[15]) {
				c.step()
			}
			refDram := append([]byte(nil), m.dram...)
			refR, refPC, ref := c.r, c.pc, c.cycles-cyc0
			copy(m.dram, dram)
			c.r, c.sr, c.pc, c.pr, c.macl, c.cycles = r0, sr0, pc0, pr0, macl0, cyc0
			ok := c.hleBlit()
			if !ok {
				fallback++
			} else {
				handled++
				if sp := r0[15] & 0x1FFFFFFF; sp >= DramBase+0x100 && sp < DramBase+DramSize {
					lo := sp - DramBase - 0x100
					clear(m.dram[lo : lo+0x100])
					clear(refDram[lo : lo+0x100])
				}
				if !bytes.Equal(m.dram, refDram) {
					n, first := 0, -1
					for j := range refDram {
						if m.dram[j] != refDram[j] {
							if first < 0 {
								first = j
							}
							n++
						}
					}
					bad++
					key := desc
					if seen[key]++; seen[key] == 1 && bad <= 40 {
						t.Errorf("call %d differs (%d bytes, first phys %08x: hle %02x ref %02x): %s",
							handled, n, DramBase+uint32(first), m.dram[first], refDram[first], desc)
					}
				}
			}
			// go on from the real code's result
			copy(m.dram, refDram)
			c.r, c.sr, c.pc, c.pr, c.macl, c.cycles = refR, sr0, refPC, pr0, macl0, cyc0+ref
		}
	}
	shots := 0
	for _, k := range strings.Split(envOr("HLEKEYS", "wait:500,shot:menu"), ",") {
		k = strings.TrimSpace(k)
		var n int
		switch {
		case k == "":
		case strings.HasPrefix(k, "wait:"):
			fmt.Sscanf(k[5:], "%d", &n)
			run(n * (ips / 1000))
		case strings.HasPrefix(k, "shot:"):
			frankenShot(t, e, out, fmt.Sprintf("%02d_%s", shots, k[5:]))
			shots++
		default:
			rc, ok := frankenKey(k)
			if !ok {
				t.Fatalf("unknown key %q", k)
			}
			e.InjectKey(rc[0], rc[1])
			run(40 * (ips / 1000))
		}
	}
	t.Logf("%d blitter calls native, %d fell back, %d differed from the real code", handled, fallback, bad)
}
