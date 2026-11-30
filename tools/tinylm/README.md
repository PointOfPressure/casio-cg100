# TinyLM: a language model on the fx-CG50

A gint add-in that writes children's stories with Andrej Karpathy's **stories260K**, a
260,000-parameter Llama-2-style transformer trained on TinyStories (from
[tinyllamas](https://huggingface.co/karpathy/tinyllamas), MIT). You type the start of a
story, it writes the rest one token at a time.

| | |
|---|---|
| Model | dim 64, 5 layers, 8 heads (4 KV heads), FFN 172, vocabulary 512, context 512 |
| Weights | 259,328 matrix weights as int8, one scale per row: 266 KB in the add-in |
| RAM | KV cache 160 KB for 256 tokens (int16), activations a few KB |
| Arithmetic | integer only (the SH-4A has no FPU): 16.16 activations, int8 x int16 matmuls |

## Number formats (src/tinylm.c)

* activations int32 in 16.16; RMSNorm with an integer square root;
* matmul: the input vector is scaled to int16 by a power of two, multiplied by the int8
  row in an int32 accumulator, then by the row's scale (2^-24 units) in 64 bits;
* RoPE from a precomputed cos/sin table (Q14); exp() from a 257-entry 2^x table, which
  serves softmax, SiLU and the sampler;
* KV cache int16: keys Q9 (|k| < 64; the largest seen is 30), values Q12 (|v| < 8; seen 3.6);
* attention scores and the weighted sum of values stay in int32 (the softmax weights sum
  to one, so the sum cannot overflow).

Against llama2.c's float forward pass, with both fed the same tokens for 256 positions,
the most likely next token is the same at 250 of 256 positions (97.7%); the mean logit
error is 0.06 for logits of mean size 7.9. Greedy (temperature 0) stories follow the float
one for about 45 tokens, then take their own path. The rest of the error is the int8 weight
rounding; the attention formats make no difference (tried Q8-Q10 keys, Q12-Q13 values).

## Speed (measured in the emulator, not yet on the calculator)

The bare-metal benchmark (below) counts SuperH instructions for a greedy story from
"Once upon a time":

| | instructions |
|---|---|
| encoding the prompt | 0.9 M |
| token at position 0 | 2.0 M |
| token at position 127 | 3.0 M |
| token at position 255 | 3.9 M (attention grows with the context) |
| mean over 256 tokens | 3.0 M |

The calculator runs OS code at about 45 M instructions/s (RECON_NOTES cont.18t), which would
make it **about 15 tokens/s** (up to 40 at the full 118 MHz). The add-in adds a screen
update per token. Flash wait states for the 266 KB of weights read per token are not
modelled, so the real calculator will tell.

The matmul inner loop is 6 instructions per multiply-accumulate (`mov.w`, `mov.b`, `mul.l`,
`sts`, `add`, `dt`/`bf.s`). The SH's `mac.w @Rm+,@Rn+` would do it in one, with the weights
stored as int16 (532 KB in the add-in): the obvious next step if it needs to be faster.

## Building

```sh
python tools/tinylm/convert.py   # downloads stories260K.bin + tok512.bin, writes src/model_data.[ch]
python tools/tinylm/make_icons.py
docker run --rm -v "<repo>/tools/tinylm:/work" fxsdk:latest fxsdk build-cg   # TinyLM.g3a
```

`convert.py` needs only Python (no numpy). The model and the generated files are
git-ignored.

## Testing without the calculator

```sh
python tools/tinylm/build.py        # PC check, then the SuperH benchmark in the emulator
python tools/tinylm/build.py host   # PC part only
```

1. **PC build** (`host/tlm_host.c`, plain gcc): the same engine source, compared with a float
   reference (llama2.c's forward pass restated in C), plus a sample story.
2. **SuperH benchmark** (`bench/`): the engine built bare metal with `sh-elf-gcc` (no OS,
   no gint), loaded into the Go emulator's DRAM by `emu_go/tinylm_bench_probe_test.go`,
   which counts instructions per token. The engine is integer-only, so the SuperH build
   must produce exactly the PC build's tokens, and the test checks that. No firmware is
   needed for this. Without `sh-elf-gcc` on the PATH, `build.py` compiles it in the
   `fxsdk:latest` Docker image.

The add-in itself, in the emulator on the real OS (needs the 32 MB flash and its state):
the C47 probe installs and launches any add-in, presses keys and saves screenshots:

```sh
C47_G3A=../tools/tinylm/TinyLM.g3a C47_KEYS="shot,EXE,wait:20,shot" \
  go -C emu_go test -tags probe -run TestC47 -count=1 -v .
```

## Using it

* The keys type letters without ALPHA: the letters printed above the keys (X,θ,T = a,
  log = b, ... 0 = z). SHIFT makes the next letter a capital; [.] is a space, [×10^x] a
  full stop, [(−)] a comma; DEL erases, AC clears.
* F1 changes the temperature: 0 (always the same story), 0.5, 0.8 (default), 1.0.
* EXE writes; EXIT stops. Afterwards EXE writes another story from the same start.
* An empty prompt lets the model start on its own (it nearly always picks "Once upon a time").
