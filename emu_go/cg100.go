package cg50emu

// The fx-CG100 (Casio's model "876" in the boot area at 0x300; OS 02.20). Same SH7305 core,
// the same 8 MB of RAM at 0x0C000000 and the same peripherals as the fx-CG50, so it runs on the
// fx-CG50 hardware model. What differs, all chosen here from the flash image:
//
//   - OS 02.20's variables (osAddrs, memory.go), found in its code:
//       warm-start flag 0xFD8017C4 (getter 0x80293F8C, setter 0x80293F92, literal 0x80293FD8).
//       HOME's start-up (0x803A4ABC) skips the first-start wizard (0x8039F772) when
//       0x80293CAA() != 0, or when *0xFD8017C4 == 1 && *0xFD801A2C == 0xCA02 (the model code
//       the boot derives from the reset strap, as on the fx-CG50, which keeps it at
//       0xFD8018D4); else it sets the flag to 2, runs the wizard, and clears it to 0.
//       The current app's index, byte 0x8C0B1308 (literal 0x803A4B18 in HOME's start-up).
//   - No syscall table (0x80020070 is empty): the host's OS calls use fixed entry points
//     (cg100Calls220), the ones gint's CASIOWIN API 3 table uses for 02.20.
//   - The battery: OS 02.20 reads the same A/D block (0xA4610082/0x88, its reader 0x80293820)
//     but buckets >>6 against 475/429/383/347 (alkaline) and 465/447/429/402 (Ni-MH)
//     (UpdateBatteryState 0x8029CC2C). 0x7C40>>6 = 497 is full ("3") with either type, as
//     Casio's own emulator shows it.
//   - Units the OS writes and reads back that the fx-CG50 model leaves unmapped (cg100Units).

const (
	cg100CurApp220    = 0x8C0B1308 // byte: index of the running app
	cg100CurAppRef220 = 0x803A4B18 // literal-pool word holding it (HOME's start-up)
	cg100HomeApp      = 0          // its value while HOME runs (TestCG100Model)

	adcBatteryRawCG100 = 0x7C40
)

// cg100Calls220: OS 02.20 entry points for the CG50 syscall numbers the host uses (oscall.go,
// install.go). From gint's CASIOWIN API 3 table (src/kernel/syscalls.S), each checked here
// by a call from the host (TestCG100Install).
var cg100Calls220 = osCalls{
	sysMalloc:      0x803cbfb0,
	sysFree:        0x803cbd7c,
	sysBfileDelete: 0x80398f3e,
	sysBfileCreate: 0x80398c1c,
	sysBfileOpen:   0x803985fc,
	sysBfileClose:  0x8039877a,
	sysBfileWrite:  0x80398cca,

	sysBfileFindFirst: 0x803992f4,
	sysBfileFindNext:  0x80399572,
	sysBfileFindClose: 0x8039967c,
}

// The CPU clock. On the SH7305 Iφ = 32768 Hz × FLL × (STC + 1) / 2^(IFC + 1) (FLLFRQ 0xA4150050:
// FLF bits 10-0, halved with SELXM bit 14; FRQCR 0xA4150000: STC bits 29-24, IFC bits 23-20;
// gint src/cpg/cpg.c). OS 02.20 sets FLLFRQ 0x4384 and FRQCR 0x0F011112: 450 × 16 / 2 = 3600,
// 117.96 MHz. CG100+'s Power Modes (clk1) change only the CPU's share, the peripheral and bus
// clocks stay: Fast 0x1F011213 = 235.9 MHz, Battery Saver 0x0F111112 = 59 MHz. The fx-CG100
// model runs that many more or fewer instructions per second of calculator time (timers, the
// RTC and the key scan keep real time): an upper bound for Fast, whose real gain on code
// waiting for flash or RAM is smaller and not measured yet.
const cg100OSClock = 3600

func cpuClock(frqcr, fllfrq uint32) uint64 {
	fll := uint64(fllfrq & 0x7FF)
	if fllfrq&0x4000 != 0 {
		fll >>= 1
	}
	if fll == 0 {
		fll = 450 // not written yet: the boot's own setting
	}
	return fll * (uint64(frqcr>>24&0x3F) + 1) >> (frqcr>>20&0xF + 1)
}

// cg100Image reports whether a flash image is for the fx-CG100: model "876" at 0x300.
func cg100Image(img []byte) bool {
	return len(img) >= 0x304 && string(img[0x300:0x303]) == "876"
}

// CG100Image is cg100Image for hosts.
func CG100Image(flash []byte) bool { return cg100Image(flash) }

// cg100Units adds the fx-CG100 model's extra devices to the bus and sets its battery reading.
// Each is a plain register file (a read returns what was last written), which is all OS 02.20
// asks of them; none of them raises an interrupt the OS waits for (REPORT-emu1.md):
//
//   - 0xA44C0000: the unit the OS switches on and off around its waits (on: +0x20 bit 0 set
//     after a level word 0xC00x at +0x00; off 0x8029CDFA: +0x20 bit 0 cleared, +0x00 = 0, port
//     A bit 0 low). The OS reads +0x20 back only to change bit 0 (0x8029CE04, 0x80298DC0) and
//     to report the on state (0x8029CE34).
//   - 0xA4410000: the serial port (SCIF); the OS sets and clears bits of SCSCR (+0x08) with
//     read-modify-writes (0x8036F82C).
//   - 0xA4D80000: the USB controller; the OS writes 0 to +0x00 when it stops it (0x803B28A0).
//   - 0xFF2F0004: EXPMASK next to CPUOPM; the boot and the OS start-up write 0 to it.
//   - 0xFEC15040: in the bus controller's page; the start-up writes it after its R64CNT wait.
func (b *MMIOBus) cg100Units() {
	b.periphIRQ.battery = adcBatteryRawCG100
	// No legacy periodic 0x560 tick (mmio.go tick): OS 02.20 boots, cold and warm, the same
	// without it (TestCG100ColdProbe with and without: identical screens); its A/D interrupts
	// come from the conversions it starts, as on the calculator.
	b.periphIRQ.adcMode = true
	b.lcd.dcs = &dcsPanel{id: dcsPanelID, xe: panelW - 1, ye: panelH - 1}
	b.cpuScaled = true
	b.cpg.onKick = func() {
		if b.ipsBase == 0 {
			b.ipsBase = b.instrPerSec // never set by a host: the default pace, at the OS's clock
		}
		b.SetInstrPerSecond(b.ipsBase)
	}
	b.regions = append(b.regions,
		&base{nm: "A44C", bs: 0xA44C0000, sz: 0x1000, regs: map[uint32]uint32{}},
		&base{nm: "SCIF", bs: 0xA4410000, sz: 0x1000, regs: map[uint32]uint32{}},
		&base{nm: "USB", bs: 0xA4D80000, sz: 0x1000, regs: map[uint32]uint32{}},
		&base{nm: "EXPMASK", bs: 0xFF2F0004, sz: 4, regs: map[uint32]uint32{}},
		&base{nm: "BSC2", bs: 0xFEC15000, sz: 0x1000, regs: map[uint32]uint32{}},
	)
}
