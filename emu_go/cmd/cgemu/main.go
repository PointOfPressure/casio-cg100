// Command cgemu runs the fx-CG100 from a flash dump (Casio's boot code and OS 02.20, the
// storage with CG100+ and the Casio Unlocked loader) for testing, the way emu.sh drives
// Casio's own emulator:
//
//	cgemu [--os] [--g3a FILE[:NAME]] STEP...
//
// It resumes from a save-state at CG100+'s HOME (with --os: Casio's HOME), runs the steps as
// fast as the host allows and prints the path of every shot. Steps, left to right:
//
//	KEY            tap a key (names: cgemu keys), then let the calculator run --key-ms
//	hold=KEY:MS    hold a key down for MS ms of calculator time
//	wait=MS        let the calculator run MS ms
//	shot[=F.png]   the OS's 384x216 screen area (as emu.sh's shot=)
//	panel[=F.png]  the whole 396x224 panel (gint add-ins such as CG100+ in Full Screen use it)
//	keys           list the key names
//
// --g3a FILE[:NAME] first writes FILE to the emulated storage as NAME (default CGOS.g3a, the
// name CG100+ has) through the OS's own file calls, then starts NAME from the loader (without
// --os). Save-states are made on first use (`cgemu provision` makes them now) in --states
// (default ~/dev/cg100/casio-emu/states), named after the flash image's hash; nothing else is
// written, so any number of cgemu runs can share them. The flash image is only read.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cg50emu"
)

var (
	flagOS     = flag.Bool("os", false, "start at Casio's HOME instead of CG100+'s")
	flagG3A    = flag.String("g3a", "", "FILE[:NAME]: put FILE into the storage as NAME (default CGOS.g3a) and start it")
	flagFlash  = flag.String("flash", envOr("CGEMU_FLASH", home("dev/cg100/casio-emu/dump/flash_full.bin")), "the 32 MB flash dump (read only)")
	flagStates = flag.String("states", envOr("CGEMU_STATES", home("dev/cg100/casio-emu/states")), "save-state directory")
	flagIPS    = flag.Uint64("ips", cg50emu.CG100InstrPerSecond, "instructions per second of calculator time")
	flagKeyMS  = flag.Int("key-ms", 300, "calculator time to run after each key tap (ms)")
	flagShots  = flag.String("shots", os.TempDir(), "directory for shot/panel files without a name")
	flagV      = flag.Bool("v", false, "log what it does on stderr")
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func home(p string) string {
	h, _ := os.UserHomeDir()
	return filepath.Join(h, p)
}

func logf(f string, a ...any) {
	if *flagV {
		fmt.Fprintf(os.Stderr, "cgemu: "+f+"\n", a...)
	}
}

func fail(f string, a ...any) {
	fmt.Fprintf(os.Stderr, "cgemu: "+f+"\n", a...)
	os.Exit(1)
}

func main() {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: cgemu [--os] [--g3a FILE[:NAME]] [flags] STEP...   (cgemu keys: key names)")
		flag.PrintDefaults()
	}
	flag.Parse()
	steps := flag.Args()
	if len(steps) == 1 && steps[0] == "keys" {
		fmt.Println(strings.Join(cg50emu.CG100KeyNames(), " "))
		return
	}
	for _, s := range steps { // check every step before any work
		if err := checkStep(s); err != nil {
			fail("%v", err)
		}
	}
	flash, err := os.ReadFile(*flagFlash)
	if err != nil {
		fail("%v", err)
	}
	if !cg50emu.CG100Image(flash) {
		fail("%s is not an fx-CG100 flash image", *flagFlash)
	}
	m := &machine{flash: flash}
	sum := sha256.Sum256(flash)
	m.tag = hex.EncodeToString(sum[:6])
	if len(steps) == 1 && steps[0] == "provision" {
		for _, st := range []string{"os", "cgos"} {
			os.Remove(m.statePath(st))
			if _, err := m.state(st); err != nil {
				fail("%v", err)
			}
			fmt.Println(m.statePath(st))
		}
		return
	}

	var e *cg50emu.Emulator
	if *flagG3A != "" {
		file, name, _ := strings.Cut(*flagG3A, ":")
		if name == "" {
			name = "CGOS.g3a"
		}
		data, err := os.ReadFile(file)
		if err != nil {
			fail("%v", err)
		}
		if e, err = m.resume("os"); err != nil {
			fail("%v", err)
		}
		t0 := time.Now()
		if err := e.InstallFile(name, data); err != nil {
			fail("%v", err)
		}
		logf("installed %s as %s (%d bytes, %v)", file, name, len(data), time.Since(t0).Round(time.Millisecond))
		if !*flagOS {
			if err := m.launch(e, name); err != nil {
				fail("%v", err)
			}
		}
	} else {
		st := "cgos"
		if *flagOS {
			st = "os"
		}
		if e, err = m.resume(st); err != nil {
			fail("%v", err)
		}
	}
	n := 0
	for _, s := range steps {
		if err := m.step(e, s, &n); err != nil {
			fail("%v", err)
		}
		if f := e.Fault(); f != "" {
			fail("the emulated CPU stopped: %s", f)
		}
	}
}

type machine struct {
	flash []byte
	tag   string
}

func (m *machine) statePath(name string) string {
	return filepath.Join(*flagStates, fmt.Sprintf("cg100-%s-%s.state", m.tag, name))
}

func (m *machine) fresh() *cg50emu.Emulator {
	e := cg50emu.NewEmulator(m.flash)
	e.SetInstrPerSecond(*flagIPS)
	return e
}

func (m *machine) resume(name string) (*cg50emu.Emulator, error) {
	blob, err := m.state(name)
	if err != nil {
		return nil, err
	}
	e := m.fresh()
	if err := e.Resume(blob); err != nil {
		return nil, fmt.Errorf("%s: %v (delete it and run cgemu provision)", m.statePath(name), err)
	}
	e.SetInstrPerSecond(*flagIPS)
	return e, nil
}

// state returns save-state "os" (Casio's HOME after a warm start) or "cgos" (CG100+'s HOME,
// started from the loader), making it first if it is missing. A new state is written to a
// temporary file and renamed, so a concurrent run sees a whole file or none.
func (m *machine) state(name string) ([]byte, error) {
	p := m.statePath(name)
	if b, err := os.ReadFile(p); err == nil {
		return b, nil
	}
	t0 := time.Now()
	var e *cg50emu.Emulator
	switch name {
	case "os":
		e = m.fresh()
		e.SetWarmBoot() // power on from "off": HOME with Sayer's files, not the setup wizard
		if !settle(e, 20*time.Second, 1500*time.Millisecond) || !e.AtMainMenu() {
			return nil, errors.New("provision: the warm start did not settle at HOME")
		}
	case "cgos":
		var err error
		if e, err = m.resume("os"); err != nil {
			return nil, err
		}
		if err := m.launch(e, "CGOS.g3a"); err != nil {
			return nil, err
		}
	}
	blob, err := e.Snapshot()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(*flagStates, 0o755); err != nil {
		return nil, err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", p, os.Getpid())
	if err := os.WriteFile(tmp, blob, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, p); err != nil {
		return nil, err
	}
	logf("made %s in %v", p, time.Since(t0).Round(time.Millisecond))
	return blob, nil
}

// launch starts an add-in from HOME through the loader, as on the calculator, and waits until
// its screen has settled.
func (m *machine) launch(e *cg50emu.Emulator, file string) error {
	i, err := e.LoaderIndex(file)
	if err != nil {
		return err
	}
	if i < 0 {
		return fmt.Errorf("%s is not in the loader's list", file)
	}
	keys := cg50emu.LoaderKeys(i)
	logf("starting %s: %s", file, strings.Join(keys, " "))
	for _, k := range keys {
		tap(e, k)
	}
	if !settle(e, 30*time.Second, 1500*time.Millisecond) {
		return fmt.Errorf("%s: the screen did not settle", file)
	}
	return nil
}

// ms runs the calculator for d of its time.
func run(e *cg50emu.Emulator, d time.Duration) {
	n := uint64(d.Seconds() * float64(*flagIPS))
	for n > 0 {
		c := min(n, 50_000_000)
		e.Step(int(c))
		n -= c
		if e.Fault() != "" {
			return
		}
	}
}

// settle runs until the panel has not changed for quiet (calculator time), at most max.
func settle(e *cg50emu.Emulator, max, quiet time.Duration) bool {
	const slice = 100 * time.Millisecond
	gen, still := e.FrameGen(), time.Duration(0)
	for t := time.Duration(0); t < max; t += slice {
		run(e, slice)
		if e.Fault() != "" {
			return false
		}
		if g := e.FrameGen(); g != gen {
			gen, still = g, 0
		} else if still += slice; still >= quiet {
			return true
		}
	}
	return false
}

func tap(e *cg50emu.Emulator, name string) {
	r, c, _ := cg50emu.CG100Key(name)
	e.InjectKey(r, c)
	run(e, time.Duration(*flagKeyMS)*time.Millisecond)
}

func checkStep(s string) error {
	k, v, has := strings.Cut(s, "=")
	switch strings.ToLower(k) {
	case "shot", "panel":
		return nil
	case "wait":
		if _, err := strconv.Atoi(v); err != nil || !has {
			return fmt.Errorf("bad step %q (wait=MS)", s)
		}
		return nil
	case "hold":
		key, ms, ok := strings.Cut(v, ":")
		if _, _, kok := cg50emu.CG100Key(key); !kok || !ok {
			return fmt.Errorf("bad step %q (hold=KEY:MS)", s)
		}
		if _, err := strconv.Atoi(ms); err != nil {
			return fmt.Errorf("bad step %q (hold=KEY:MS)", s)
		}
		return nil
	case "provision", "keys":
		return nil
	}
	if _, _, ok := cg50emu.CG100Key(s); !ok || has {
		return fmt.Errorf("unknown step %q (cgemu keys lists the key names)", s)
	}
	return nil
}

func (m *machine) step(e *cg50emu.Emulator, s string, n *int) error {
	k, v, has := strings.Cut(s, "=")
	switch strings.ToLower(k) {
	case "shot", "panel":
		full := strings.ToLower(k) == "panel"
		if !has || v == "" {
			*n++
			v = filepath.Join(*flagShots, fmt.Sprintf("cgemu-%d-%02d.png", os.Getpid(), *n))
		}
		if err := saveShot(e, v, full); err != nil {
			return err
		}
		fmt.Println(v)
	case "wait":
		ms, _ := strconv.Atoi(v)
		run(e, time.Duration(ms)*time.Millisecond)
	case "hold":
		key, msS, _ := strings.Cut(v, ":")
		ms, _ := strconv.Atoi(msS)
		r, c, _ := cg50emu.CG100Key(key)
		e.KeyDown(r, c)
		run(e, time.Duration(ms)*time.Millisecond)
		e.KeyUp(r, c)
		run(e, time.Duration(*flagKeyMS)*time.Millisecond)
	default:
		tap(e, s)
	}
	return nil
}

func saveShot(e *cg50emu.Emulator, path string, full bool) error {
	var img *image.RGBA
	if full {
		buf := make([]byte, cg50emu.PanelWidth*cg50emu.PanelHeight*4)
		e.FramebufferRGBA(buf)
		img = image.NewRGBA(image.Rect(0, 0, cg50emu.PanelWidth, cg50emu.PanelHeight))
		copy(img.Pix, buf)
	} else {
		buf := make([]byte, cg50emu.FbWidth*cg50emu.FbHeight*2)
		e.FramebufferRGB565(buf)
		img = image.NewRGBA(image.Rect(0, 0, cg50emu.FbWidth, cg50emu.FbHeight))
		for i := 0; i < cg50emu.FbWidth*cg50emu.FbHeight; i++ {
			p := uint16(buf[2*i])<<8 | uint16(buf[2*i+1])
			img.Pix[4*i+0] = uint8(p>>11) << 3
			img.Pix[4*i+1] = uint8(p>>5&0x3F) << 2
			img.Pix[4*i+2] = uint8(p&0x1F) << 3
			img.Pix[4*i+3] = 0xFF
		}
	}
	if dir := filepath.Dir(path); dir != "" {
		os.MkdirAll(dir, 0o755)
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := png.Encode(f, img); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
