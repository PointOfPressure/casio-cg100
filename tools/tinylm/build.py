"""Build and test TinyLM off the calculator, in one call:

    python tools/tinylm/build.py          # PC check + SuperH benchmark in the emulator
    python tools/tinylm/build.py host     # only the PC part

1. src/model_data.[ch] from the checkpoint (convert.py), if missing;
2. the PC build (host/tlm_host.c): integer engine vs the float reference, teacher-forced,
   a sample story, and build-bench/expected.txt (the benchmark's tokens);
3. the bare-metal SuperH benchmark (bench/) with sh-elf-gcc, run in the Go emulator by
   emu_go/tinylm_bench_probe_test.go: instructions per token, tokens identical to the PC's.
The add-in itself is built with fxsdk (CMakeLists.txt, see README.md).
"""
import os
import shutil
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(os.path.dirname(HERE))
SRC = os.path.join(HERE, "src")
OUT = os.path.join(HERE, "build-bench")
PROMPT = "Once upon a time"
N = 256


def run(cmd, **kw):
    print("$", " ".join(cmd))
    return subprocess.run(cmd, check=True, **kw)


def find_sh_gcc():
    for p in (shutil.which("sh-elf-gcc"), os.path.expanduser("~/.local/bin/sh-elf-gcc")):
        if p and os.path.exists(p):
            return p
    return None


def main():
    if not os.path.exists(os.path.join(SRC, "model_data.c")):
        run([sys.executable, os.path.join(HERE, "convert.py")])
    os.makedirs(OUT, exist_ok=True)
    exe = os.path.join(OUT, "tlm_host" + (".exe" if os.name == "nt" else ""))
    run(["gcc", "-O2", "-Wall", "-Wextra", "-o", exe, os.path.join(HERE, "host", "tlm_host.c"),
         os.path.join(SRC, "tinylm.c"), os.path.join(SRC, "model_data.c"), "-lm"])
    model = os.path.join(HERE, "model", "stories260K.bin")
    if os.path.exists(model):
        run([exe, "check", model, str(N)])
    print("--- integer engine, temperature 0.8, seed 42:")
    run([exe, "gen", str(N), "205", "42", PROMPT])
    toks = subprocess.run([exe, "tokens", str(N), PROMPT], check=True, capture_output=True, text=True).stdout
    open(os.path.join(OUT, "expected.txt"), "w").write(toks)
    if sys.argv[1:] == ["host"]:
        return

    # paths relative to this folder, so the same command also runs in the fxsdk Docker image
    args = ["-m4-nofpu", "-mb", "-O2", "-ffreestanding", "-nostdlib", "-Wall", "-I", "src",
            "-I", "bench/include", "-T", "bench/link.ld", "-o", "build-bench/bench.elf",
            "bench/crt0.S", "bench/bench.c", "src/tinylm.c", "src/model_data.c", "-lgcc",
            "-Wl,--no-warn-rwx-segments"]
    gcc = find_sh_gcc()
    if gcc:
        run([gcc] + args, cwd=HERE)
    elif shutil.which("docker"):
        run(["docker", "run", "--rm", "-v", HERE + ":/work", "fxsdk:latest", "sh-elf-gcc"] + args)
    else:
        sys.exit("neither sh-elf-gcc nor docker found: the SuperH benchmark needs the fxSDK toolchain")
    env = dict(os.environ, TINYLM_ELF=os.path.join(OUT, "bench.elf"))
    run(["go", "-C", os.path.join(ROOT, "emu_go"), "test", "-tags", "probe", "-run", "TestTinyLMBench",
         "-count=1", "-v", "."], env=env)


if __name__ == "__main__":
    main()
