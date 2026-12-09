package cg50emu

// The fx-CG100's "new display" (model 876): a panel driven with MIPI-DCS-style commands on
// the same bus (0xB4000000, RS = PFC 0xA405013C bit 4) instead of the R61524's registers.
// OS 02.20 and gint tell the two apart by reading register 0xDA (a dummy read, then the ID):
// 50 or 82 selects this driver (OS 02.20 0x80073ED4 and its callers' `cmp/eq #50` / `#82`;
// gint r61524_get_version). Commands are selected with RS low; their parameters are 16-bit
// data writes, one byte each in the low 8 bits:
//
//   0x2A  column window: SC[15:8], SC[7:0], EC[15:8], EC[7:0]
//   0x2B  row window:    SP[15:8], SP[7:0], EP[15:8], EP[7:0]
//   0x2C  memory write: the address goes to (SC, SP), then each 16-bit RGB565 data write is a
//         pixel, column first, wrapping to the next row at EC and back to SP after EP
//   0x3C  memory write continue (the address goes on from where the last write stopped)
//   0x28 / 0x29  display off / on;  0x10 / 0x11  sleep in / out
//
// Columns and rows are the panel's own: 396 x 224, column 0 at the left of the glass (gint
// sends its 396 x 224 frame as columns 0..395, rows 0..223). The OS's 384 x 216 area sits at
// columns 6..389, rows 0..215, as on the fx-CG50 (TestCG100Display: pixel-identical to Casio's
// emulator). GRAM keeps the fx-CG50 layout (panel column x at index 395-x), so renderOS,
// renderPanel and the save-state's GRAM section work unchanged. Everything else the OS sends
// (its vendor init sequence, gamma, MADCTL) is stored and otherwise ignored.

import "fmt"

// dcsPanelID is what register 0xDA reads on this model: one of the two IDs both OS 02.20 and
// gint accept (they treat 50 and 82 the same; which one a given calculator has is not known).
const dcsPanelID = 82

type dcsPanel struct {
	id             uint16
	n              int // parameter bytes received since the command
	p              [4]uint8
	xs, xe, ys, ye uint32
	x, y           uint32
	on             bool
	log            map[string]int // investigation only (nil = off): commands and their parameters
}

func (l *lcd) dcsRead() uint32 {
	if l.idx == 0xDA {
		return uint32(l.dcs.id)
	}
	return 0
}

func (l *lcd) dcsCommand(cmd uint32) {
	d := l.dcs
	l.idx, l.half, d.n = cmd&(lcdReg-1), false, 0
	switch l.idx {
	case 0x2C:
		d.x, d.y = d.xs, d.ys
	case 0x28:
		d.on = false
	case 0x29:
		d.on = true
	}
	if d.log != nil {
		d.log[fmt.Sprintf("cmd %02x", l.idx)]++
	}
}

func (l *lcd) dcsData(size, val uint32) {
	d := l.dcs
	if l.idx == 0x2C || l.idx == 0x3C {
		switch size {
		case 1: // a pixel as two byte writes, high byte first (as lcd.write)
			if !l.half {
				l.hi, l.half = uint16(val&0xFF), true
				return
			}
			l.half = false
			l.dcsPixel(l.hi<<8 | uint16(val&0xFF))
		case 4:
			l.dcsPixel(uint16(val >> 16))
			l.dcsPixel(uint16(val))
		default:
			l.dcsPixel(uint16(val))
		}
		return
	}
	if d.n < len(d.p) {
		d.p[d.n] = uint8(val)
	}
	d.n++
	if d.n == 4 {
		a, b := uint32(d.p[0])<<8|uint32(d.p[1]), uint32(d.p[2])<<8|uint32(d.p[3])
		switch l.idx {
		case 0x2A:
			d.xs, d.xe = a, b
		case 0x2B:
			d.ys, d.ye = a, b
		}
		if d.log != nil && (l.idx == 0x2A || l.idx == 0x2B) {
			d.log[fmt.Sprintf("win %02x %d..%d", l.idx, a, b)]++
		}
	}
	if d.log != nil && l.idx != 0x2A && l.idx != 0x2B && d.n <= 8 {
		d.log[fmt.Sprintf("cmd %02x p%d=%02x", l.idx, d.n-1, val&0xFF)]++
	}
}

func (l *lcd) dcsPixel(c uint16) {
	d := l.dcs
	if d.x < panelW && d.y < panelH {
		l.gram[d.y*panelW+panelW-1-d.x] = c
		l.gen++
	}
	if d.x >= d.xe {
		d.x = d.xs
		if d.y >= d.ye {
			d.y = d.ys
		} else {
			d.y++
		}
	} else {
		d.x++
	}
}

// save-state keys for the DCS panel (in the LCD region's map, beside lcd.stateMap's)
const (
	dcsKeyID  = 0x80002000
	dcsKeyWin = 0x80002001 // +0..+3: xs, xe, ys, ye
	dcsKeyXY  = 0x80002005 // +0, +1: x, y
	dcsKeyOn  = 0x80002007
)

func (l *lcd) dcsSave(m map[uint32]uint32) {
	d := l.dcs
	m[dcsKeyID] = uint32(d.id)
	m[dcsKeyWin], m[dcsKeyWin+1], m[dcsKeyWin+2], m[dcsKeyWin+3] = d.xs, d.xe, d.ys, d.ye
	m[dcsKeyXY], m[dcsKeyXY+1] = d.x, d.y
	m[dcsKeyOn] = uint32(b2u(d.on))
}

func (l *lcd) dcsRestore(m map[uint32]uint32) {
	d := l.dcs
	if m[dcsKeyID] == 0 { // a snapshot taken without the DCS panel: lit, full window
		d.xs, d.xe, d.ys, d.ye, d.on = 0, panelW-1, 0, panelH-1, true
		return
	}
	d.xs, d.xe, d.ys, d.ye = m[dcsKeyWin], m[dcsKeyWin+1], m[dcsKeyWin+2], m[dcsKeyWin+3]
	d.x, d.y = m[dcsKeyXY], m[dcsKeyXY+1]
	d.on = m[dcsKeyOn] != 0
}
