//go:build probe

package cg50emu

// Probe (2026-11-30): TinyLM (fxprgm/tinylm-cg), a 260K-parameter language model in integer
// arithmetic, run bare metal on the emulated SH-4A: no OS, no flash image, no gint. The ELF
// (tinylm-cg's bench/, built by its check.py, which also runs this test) is loaded into DRAM
// and run from its entry; a breakpoint on bench_tick() after every token counts instructions.
//   TINYLM_ELF     the benchmark (default ../../tinylm-cg/build-bench/bench.elf: a checkout
//                  next to this one)
//   TINYLM_EXPECT  the PC build's tokens, one per line (default .../build-bench/expected.txt);
//                  the engine is integer-only, so the SuperH build must give the same tokens
//   go -C emu_go test -tags probe -run TestTinyLMBench -count=1 -v .

import (
	"debug/elf"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestTinyLMBench(t *testing.T) {
	path := os.Getenv("TINYLM_ELF")
	if path == "" {
		path = "../../tinylm-cg/build-bench/bench.elf"
	}
	expPath := os.Getenv("TINYLM_EXPECT")
	if expPath == "" {
		expPath = strings.TrimSuffix(path, "bench.elf") + "expected.txt"
	}
	f, err := elf.Open(path)
	if err != nil {
		t.Skipf("no benchmark ELF (%v): run python check.py in fxprgm/tinylm-cg", err)
	}
	defer f.Close()

	mmio := NewMMIOBus()
	mem := NewMemory([]byte{}, mmio)
	cpu := NewCPU(mem)
	mmio.cpu, mem.cpu = cpu, cpu
	for _, p := range f.Progs {
		if p.Type != elf.PT_LOAD || p.Filesz == 0 {
			continue
		}
		data := make([]byte, p.Filesz)
		if _, err := p.ReadAt(data, 0); err != nil {
			t.Fatal(err)
		}
		for i, b := range data {
			mem.W8(uint32(p.Vaddr)+uint32(i), uint32(b))
		}
	}
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	addr := map[string]uint32{}
	for _, s := range syms {
		addr[s.Name] = uint32(s.Value)
	}
	tick, tokens := addr["_bench_tick"], addr["_bench_tokens"]
	if tick == 0 || tokens == 0 {
		t.Fatal("bench_tick / bench_tokens not in the ELF")
	}

	cpu.sr = 0x700000F0 // privileged, register bank 1, interrupts blocked: as after reset
	cpu.pc = uint32(f.Entry)
	var n, encode uint64
	var marks []uint64 // instruction count at the end of each token
	for !cpu.sleeping && n < 4e9 {
		if cpu.pc == tick {
			if int32(cpu.r[4]) < 0 {
				encode = n
			} else {
				marks = append(marks, n)
			}
		}
		cpu.step()
		n++
	}
	if len(marks) == 0 {
		t.Fatalf("no tokens after %d instructions (pc %08X)", n, cpu.pc)
	}

	per := make([]uint64, len(marks))
	prev := encode
	var sum uint64
	for i, m := range marks {
		per[i] = m - prev
		prev = m
		sum += per[i]
	}
	mean := float64(sum) / float64(len(per))
	t.Logf("encode the prompt: %d instructions", encode)
	for _, i := range []int{0, 15, 63, 127, len(per) - 1} {
		if i < len(per) {
			t.Logf("token at pos %3d: %d instructions", i, per[i])
		}
	}
	// the real calculator: ~45 M instructions/s on OS code (RECON_NOTES cont.18t); 118 MHz peak
	t.Logf("%d tokens, mean %.0f instructions/token -> %.1f tokens/s at 45 M instr/s (%.1f at 118 M)",
		len(per), mean, 45e6/mean, 118e6/mean)

	raw, err := os.ReadFile(expPath)
	if err != nil {
		t.Logf("no expected tokens (%v): not compared", err)
		return
	}
	want := strings.Fields(string(raw))
	if len(want) != len(marks) {
		t.Fatalf("%d tokens, expected %d", len(marks), len(want))
	}
	for i, w := range want {
		got := int32(mem.R32(tokens + uint32(4*i)))
		if strconv.Itoa(int(got)) != w {
			t.Fatalf("token %d: SuperH %d, PC %s", i, got, w)
		}
	}
	t.Logf("all %d tokens identical to the PC build", len(want))
}
