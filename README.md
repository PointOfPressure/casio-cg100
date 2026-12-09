# casio-cg50

<p align="center">
  <img src="docs/images/android-app.jpeg" width="320"
       alt="The emulator running on an Android phone: the fx-CG50 Run-Matrix screen showing 65+96 = 161 and sin 45 = √2/2, above a calculator-style keypad">
</p>

A from-scratch **hardware emulator and reverse-engineering toolkit for the Casio
fx-CG50** (Prizm-family graphing calculator, Renesas **SH7305 / SH-4A** core), with a
**desktop app, CG50 Studio** (Windows, macOS, Linux), and an **Android app** that runs it on a
phone.

The emulator boots the **real fx-CG50 OS (3.60) from reset** — PLL/clock bring-up, interrupt
setup, the battery ADC, the NOR-flash (`fls0`) filesystem mount — to the MAIN MENU, and from
there runs the calculator as a calculator: every built-in app, real keyboard input, a
blinking cursor, and **third-party add-ins (`.g3a`)**.

> ⚠️ **No Casio firmware is included in this repository.** The OS is Casio's
> copyrighted property. To run the emulator you must supply a flash dump of *your
> own* calculator. See [Getting a flash dump](#getting-a-flash-dump).

## Download

Ready-made builds are on the [Releases](https://github.com/hexbinoct/casio-cg50/releases) page:
the **Android app** (APK) and the **desktop app, CG50 Studio**, for **Windows** (x86-64),
**Linux** (x86-64; needs GTK 3 and WebKitGTK 4.1) and **macOS** (Apple Silicon and Intel).
Neither includes any Casio software: you need a [flash dump of your own
calculator](#getting-a-flash-dump), which the app asks for when it first starts. The macOS
app isn't notarized, so the first time, right-click it and choose **Open**.

## What's here

| Path | What |
|------|------|
| `emu_go/` | **The emulator (Go)** — the primary implementation, the library package `cg50emu`. SH-4A core, the SH7305 memory map + MMU, and models of the peripherals the OS needs (below). Devices run only at their scheduled events and an idle CPU fast-forwards, so waiting is nearly free. Also the command line (`cmd/cg50emu`: diagnostic modes and a plain web UI) and the C bridge for Android (`android/`). |
| `app/` | **CG50 Studio**, the desktop app ([Wails](https://wails.io): Go + the system's web view). See [CG50 Studio](#cg50-studio-the-desktop-app) below and [`app/README.md`](app/README.md). |
| `emu/` | **The Python reference emulator** — the *oracle*. Slower, but the authoritative model the Go port is validated against; every CPU-visible behaviour exists in both. |
| `emu/conformance.json` | Cross-language, curated SH-4 instruction conformance suite (synthetic — not derived from any OS). Both cores replay the same frozen cases. |
| `android/` | **The Android app** (Kotlin + JNI over the Go core): the screen, a keypad drawn in the real fx-CG50 layout, save-state resume. See [`android/README.md`](android/README.md). |
| `docs/ANDROID.md` | The host API (C ABI) the Go core exports, and how the app is wired. |
| `re/` | Reverse-engineering scripts: SH-4 disassembler (`sh4dis.py` — `--image PATH` or `SH4DIS_IMAGE`; `disasm_static.py`), syscall resolvers (`syscall360.py` for OS 3.60), the keymap generator (`dump_keymap.py` → `KEYMAP.md`) and label audit (`audit_keymap.py`), and many single-purpose probes. |
| `tools/` | On-calculator helpers: `fxsdk-docker/` (fxSDK/gint toolchain in Docker), and probe add-ins (`keyprobe/`, `timerprobe/`, `tickprobe/`) used to measure the real hardware. |
| `RECON_NOTES.md` | The full reverse-engineering log. The **RESUME HERE** block at the top is the current state and next steps. |

### What the emulator models

- **CPU:** SH-4A integer/system ISA with delay slots, register banks, interrupts and `sleep`;
  validated against real silicon for the tricky arithmetic (202/202 on-device cases).
- **MMU:** UTLB, `ldtlb`, P0/U0/P3 translation and precise TLB-miss / protection exceptions —
  which is what lets add-ins run (the OS demand-pages their code in from flash).
- **Display:** the R61524 LCD controller with its own GRAM. The screen you see is the panel,
  fed by the OS's DMA frame pushes *and* its direct pixel writes (the blinking text cursor
  is drawn straight into GRAM).
- **Keyboard:** the KEYSC key-scan unit (matrix words + key-detect/scan IRQs); the OS's own
  keyboard ISR does scanning, debouncing and auto-repeat, exactly as on the calculator.
- **Time:** RTC (calendar + 2 Hz periodic IRQ that drives the cursor blink), the 32.768 kHz
  counter and the key-scan rate, all derived from the host's real instructions/second.
- **Other:** NOR flash with a program/erase command state machine (settings persist), the
  hardware BCD ALU the number formatter needs, the battery ADC (its "done" interrupt wakes the
  idle OS — measured on the real calculator with `tools/tickprobe`), DMAC, INTC, CPG and friends.

## Status

- ✅ Boots OS 3.60 from reset; provisioned once, resumes instantly at the **MAIN MENU**.
- ✅ **All 18 built-in apps** launch and run (Run-Matrix computes and displays results, Graph
  plots, Python lists scripts, …); MENU switches between them.
- ✅ **Add-ins run** (verified with a user-built `.g3a`: launch, input, output, back to MENU),
  including **gint** add-ins (ETMU/TMU timers, a real INTC, DMAC memory-to-memory transfers,
  the X/Y/IL on-chip memories).
- ✅ **Your own calculator, as it is:** from a full 32 MB dump and a *warm* boot the emulator
  starts at your calculator's own MAIN MENU — every add-in you installed, your settings,
  your files — and add-ins read and write storage (BFile) exactly as on the device.
- ✅ Real keyboard path with OS auto-repeat; blinking cursor; frames presented only when the OS
  pushes them (no half-drawn redraws).
- ✅ **Android app** on a real phone: calculator-style keypad (F1–F6, D-pad, SHIFT/ALPHA
  legends), haptics, multi-touch, save-state on pause.
- ✅ **CG50 Studio**, the desktop app: open your dump, a clickable keypad and the keyboard,
  speeds from the real calculator's pace to as fast as the computer allows, save states,
  install add-ins by dropping `.g3a` files, screenshots; it resumes where you left off.
- ✅ Go core validated against the Python oracle: **86-case** instruction/MMU conformance suite,
  a 2000-checkpoint golden boot trace, and transcript parity for the KEYSC and LCD models.
- ✅ All keys behave like the real calculator (checked by hand on the phone, and every label
  audited against the codes the OS produces).
- ✅ **CG50 Studio's debugger and analysis**: a workspace of windows you dock, resize and
  arrange as you like; pause, step into/over/out, run to a line; breakpoints with conditions,
  watchpoints, breaks on any OS syscall, exception or interrupt; registers and memory you can
  edit; the disassembly of the OS and of the running add-in with the functions found, syscall
  names and cross-references; a call stack, a trace, string and syscall search.
- ⏳ Next for CG50 Studio: user labels and comments, add-in symbols, developer comforts
  (reinstall on rebuild, GIF recording, a profiler), then the same app in the browser via
  WebAssembly (the core already compiles to WASM). Plan:
  [`docs/DESKTOP_AND_WEB.md`](docs/DESKTOP_AND_WEB.md).
- ⏳ Next: speed — held-key menu scrolling on a phone is still ~⅔ of the real calculator (ask
  Android for CPU clocks via performance hints; run the OS's bitmap blitter natively), then skin
  polish (S/A annunciator state on the keys).

## Getting a flash dump

This repo intentionally ships **no** Casio code. Dump your own fx-CG50 (a copy of its flash
chip, not Casio's OS update file):

- With **[FlashDump](https://github.com/fxprgm/flashdump-cg)**, a small read-only add-in: the
  calculator shows up as a USB drive with one file, FLASH.BIN.
- The emulator is made and tested for **OS 3.60** (on the calculator: MENU → System → F4).
  Other versions are accepted, with a warning: a stand-in 3.80 flash boots, runs apps and
  add-ins and installs add-ins, but no real 3.80 dump has been tried. The shortcuts tied to
  3.60 addresses (the native blitter) switch themselves off on another OS.
- **fx-CG10/20 support is under testing.** If you own one, it would be great if you could help
  test it: dump it with FlashDump the same way and
  [open an issue](https://github.com/hexbinoct/casio-cg50/issues) with what you find.
- Dump the **whole 32 MB**. The storage memory (fls0) continues past 16 MB, so a 16 MB dump
  boots but most of your files' contents are missing.
- For the command line and the tests, place it at **`os/flash_dump/flash_full.bin`**. The
  `os/` directory is git-ignored precisely so firmware never gets committed; anything placed
  elsewhere in the repo is not.

Tests that need the flash image or a save-state self-skip when they are absent. The
instruction **conformance** test needs neither and runs standalone.

## CG50 Studio, the desktop app

The easiest way to use the emulator: the calculator in a window, with a keypad you can click,
your keyboard, save states, and add-in installs by drag and drop. It is also a development kit
for the fx-CG50: a debugger and a disassembler in windows you can dock, resize and arrange as
you like, with layouts for plain use, debugging and reverse engineering.

<p align="center">
  <img src="docs/images/cg50-studio-debugger.png" width="860"
       alt="CG50 Studio in its Debugging layout, stopped at a breakpoint on the OS's GetKey: the calculator at its MAIN MENU, the disassembly with function and syscall names and the current line marked, the registers with SR's flags, a memory view, the call stack and the console">
  <br>
  <sub>The Debugging layout, stopped at a breakpoint on the OS's GetKey syscall: disassembly with
  the functions and syscall names found, registers, memory, the call stack and the console.</sub>
</p>

<p align="center">
  <img src="docs/images/cg50-studio.png" width="560"
       alt="CG50 Studio: the fx-CG50 MAIN MENU on a large screen beside a clickable keypad, with run, speed, save, load, screenshot and install buttons above and the running speed below">
  <br>
  <sub>The default layout: just the calculator, running a 32 MB dump of a real fx-CG50.</sub>
</p>

[Download it](#download), or **build it** (needs Go and, once, the Wails CLI; on Windows the WebView2 runtime, which
Windows 10/11 already has; on Linux WebKitGTK):

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@latest
python app/dev.py build        # -> app/build/bin/: cg50studio(.exe), or CG50 Studio.app on macOS
python app/dev.py              # or: development mode with live reload
```

**Use it:**

1. Start `cg50studio` and click **Open flash dump…** (or drop the `.bin` on the window). It
   checks that the file is a 16 MB or 32 MB fx-CG50 dump and shows its OS version next to the
   name (a warning if it isn't 3.60). With the whole 32 MB it starts at your calculator's own
   MAIN MENU; a 16 MB dump starts in first-boot setup.
2. Use the calculator: click the keys, or type. Enter = EXE, Backspace = DEL, Esc = EXIT,
   Home = MENU, End = AC/ON, arrows, F1–F6, Tab = SHIFT, `` ` `` = ALPHA, a–z = ALPHA + that
   letter, Page Up/Down = OPTN/VARS. Keys you hold stay held, so games work. ⋯ → Keyboard
   shortcuts lists them all.
3. **Install add-ins:** drop `.g3a` files on the window (or **Install add-in**). The OS itself
   writes them to the storage memory, and they appear in the MAIN MENU. Works with a 16 MB
   dump too.
4. **Speed:** 1× is the real calculator's pace; 2×, 4×, and **Max** (as fast as the computer
   allows while the calculator computes; an idle calculator stays at 1×).
5. **States:** **Save** / **Load** (Ctrl+S / Ctrl+L) is a quick slot; ⋯ → Save state as… /
   Open state… use files. Closing the app saves where you were, and the next start resumes
   there.
6. **Screenshot** (Ctrl+P, or ⋯ for 2× and 3×), **Run/Pause** (F8), **Restart** (Ctrl+R: the
   calculator's RESTART, storage kept), and ⋯ → **Back to the dump as saved** to forget
   everything stored since.

Its settings and saved sessions live in the user's config folder under `CG50 Studio/`. More:
[`app/README.md`](app/README.md).

## Command line (diagnostics and the plain web UI)

```sh
# from the repo root, with your own flash_full.bin in os/flash_dump/

# provision ONCE: boot fresh, drive first-boot setup to the MAIN MENU, snapshot a save-state
go -C emu_go run ./cmd/cg50emu 450000000 30000 provision   # writes os/flash_dump/cg50_state.bin

# interactive: the calculator in your browser (screen + keyboard), resumes from the save-state
go -C emu_go run ./cmd/cg50emu 0 30000 web                 # prints the http://127.0.0.1:<port> URL
```

**Warm boot — start at *your* calculator's MAIN MENU instead of first-boot setup.** A cold
boot looks to the OS like a dead battery: when the calculator is switched off, its power-off
routine sets a word in battery-backed on-chip RAM (`0xFD8017DC` = 1), and at power-on the OS
skips the setup wizard only if that word is 1. `CG50_WARM=1` seeds it, so with a full 32 MB
dump the emulator comes up exactly where your calculator was, add-ins and files included:

```sh
CG50_WARM=1 go -C emu_go run ./cmd/cg50emu 600000000 30000 provision none   # no setup keys, just snapshot
go -C emu_go run ./cmd/cg50emu 0 30000 web
```

`CG50_FLASH=<image>` and `CG50_STATE=<save-state>` point the emulator at another flash image
and save-state (e.g. to keep a second dump next to the first).

Web UI keys: digits/operators as typed, Enter = EXE, Backspace = DEL, Esc = EXIT,
Home = MENU, arrows, F1–F6, Tab = SHIFT, `` ` `` = ALPHA (a–z type ALPHA letters),
F9/F10 = save/reload state.

The save-state (CPU + RAM + flash delta + peripheral registers, gzip ~100 KB) is git-ignored
under `os/`, since it is derived from executing the OS. Delete it to force a fresh first-boot.
Other run modes (`seq`, `key`, `prof`, `rtbench`, `wmap`, `flashwr`, …) are RE/diagnostic
harnesses; see `emu_go/main.go`.

## Android

See [`android/README.md`](android/README.md): cross-compile the Go core with
`android/build_go_lib.ps1`, build the app, then `adb push` your `flash_full.bin` and
`cg50_state.bin` to the app's files directory.

## Tests

```sh
go -C emu_go test .                  # conformance (86) + golden boot + device/e2e tests
python emu/conformance_gen.py        # regenerate the frozen conformance cases (oracle)
python emu/gen_golden.py             # regenerate the golden boot trace (oracle)
python emu/test_cpu.py               # replay the conformance cases on the Python core
python re/audit_keymap.py            # key labels vs the codes the OS produces
```

Any change to CPU/MMIO behaviour goes into **both** `emu/` and `emu_go/`, followed by
regenerating the goldens and running the Go tests.

## Legal

This is an independent, clean-room-style reverse-engineering / emulation project for
**interoperability and education**, using a dump of hardware the author owns. It
contains **no Casio firmware, ROM images, or other Casio intellectual property** —
only original code and original analysis notes. "Casio" and "fx-CG50" are trademarks
of CASIO COMPUTER CO., LTD.; this project is not affiliated with or endorsed by Casio.

## License

LGPL-3.0-or-later ([LICENSE](LICENSE), [COPYING.LESSER](COPYING.LESSER), [COPYING](COPYING)). This is a fork of [casio-cg50](https://github.com/hexbinoct/casio-cg50) by hexbinoct, whose code is under the [MIT License](LICENSE-MIT); that notice stays with it. Neither covers any Casio material.
