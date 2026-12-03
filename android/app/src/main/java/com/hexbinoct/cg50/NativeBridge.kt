package com.hexbinoct.cg50

/**
 * Kotlin <-> native bridge. The methods are implemented in app/src/main/cpp/native-lib.cpp
 * (libcg50.so), which forwards to the Go emulator core's C ABI (libcg50core.so, built by
 * android/build_go_lib.ps1). Load order matters: the Go core first, then the JNI shim that
 * depends on it.
 */
object NativeBridge {
    init {
        System.loadLibrary("cg50core") // Go emulator core (EmuInit/Step/... C ABI)
        System.loadLibrary("cg50")     // JNI shim that calls into it
    }

    /** Create the machine from a flash-dump image (the user's own flash_full.bin). */
    external fun init(flash: ByteArray)

    /** Framebuffer dimensions: the whole LCD panel, 396 x 224. */
    external fun width(): Int
    external fun height(): Int

    /** Restore a save-state blob (e.g. one provisioned to the MAIN MENU). 0 = ok. */
    external fun resume(blob: ByteArray): Int

    /** Advance the machine by n instructions. */
    external fun step(n: Int)

    /** Tap a matrix key (press, hold a few scans, release), 0-based (row,col); see re/KEYMAP.md. */
    external fun injectKey(row: Int, col: Int)

    /** Hold / release a matrix key like a finger on the real keypad (OS key-repeat works). */
    external fun keyDown(row: Int, col: Int)
    external fun keyUp(row: Int, col: Int)

    /** Release every key and drop queued taps (call when the activity pauses). */
    external fun releaseAllKeys()

    /** KEYSC scan interval in emulated instructions (= the OS key-repeat clock); ~20 ms worth. */
    external fun setKeyScanPeriod(instr: Long)

    /** Host throughput in emulated instructions per real second: anchors RTC/timers/key scan to wall-clock. */
    external fun setInstrPerSec(ips: Long)

    /** Set the emulated calculator clock (unix seconds). */
    external fun setClock(unix: Long)

    /** Instructions actually executed so far (idle cycles excluded) — sizes the frame budget. */
    external fun executed(): Long

    /** VRAM->LCD frame pushes so far (one per OS redraw, e.g. per menu cursor move). */
    external fun pushes(): Long

    /** Changes whenever the panel contents do (any GRAM write) — skip the blit when it hasn't. */
    external fun frameGen(): Long

    /** The machine's cycle counter: emulated time is cycles / instrPerSec (a step may overshoot). */
    external fun cycles(): Long

    /** Fill dst (width*height*4 bytes) with RGBA pixels; returns bytes written or -1. */
    external fun framebufferRGBA(dst: ByteArray): Int

    /** Capture a gzip save-state blob (or null on error). */
    external fun snapshot(): ByteArray?

    /**
     * Write a .g3a into the calculator's storage memory through the OS's own file system calls
     * and refresh the MAIN MENU (emu_go/install.go). Takes seconds, up to a minute or more for a
     * big add-in on a phone (the OS prepares the whole file's space first: ~0.4-0.6 G emulated
     * instructions per MB): call it off the UI thread, with [busy] set, and show
     * [installProgress]. Returns null when installed, else the reason.
     */
    external fun installAddin(name: String, data: ByteArray): String?

    /**
     * Write any other file (an add-in's data file such as KhiCAS's .ac2, a ROM) to the root of
     * the storage memory under [name], as a USB copy to the calculator would. Same rules as
     * [installAddin]: off the UI thread, with [busy] set. Returns null when written, else why.
     */
    external fun installFile(name: String, data: ByteArray): String?

    /**
     * How far the running [installAddin] / [installFile] has got, without waiting for the
     * machine (any thread): -1 when none runs, else permille (an estimate that stays below
     * 1000) | [INSTALL_WRITTEN] once the file is written and only the MAIN MENU is updated.
     */
    external fun installProgress(): Int
    const val INSTALL_WRITTEN = 0x10000

    /** True while an install holds the machine: the UI thread must not call in meanwhile. */
    @Volatile
    var busy = false
}
