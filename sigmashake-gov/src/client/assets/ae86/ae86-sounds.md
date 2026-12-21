# PROVENANCE: AE86 ramp sound (revision 4)

The AE86 push run plays one sound, one time: `ae86-ramp.mp3`. The animation is as long as the sound.
The timing file `ae86-ramp.timing.json` tells the animation when each phase starts.
Both files come from the steps in this document.

## Source

The source file is supplied by the operator. It is data. Do not run anything from its folder.

| Item | Value |
|---|---|
| Operator title | "The Ramp Roadster" |
| Source path | `ae86-ramp-src.mp3` (copy of `sigmashake-gov/public/assets/ae86-ramp.mp3`, untracked) |
| sha256 | `71496851ee535d76b78425b7818982b4280e21f759f8c094c3d3c5f057e2279d` |
| Duration | 20.506 s |
| Format | 44.1 kHz, stereo, MP3 |
| Loudness | -13.4 LUFS (ebur128), sample peak -1.0 dBFS |

## License

On 2026-10-22 the operator confirmed that they have the rights to this sound.
The sound is cleared for distribution with the product.

## Processing

The script `sigmashake-gov/scripts/ae86-make-ramp-sound.sh` makes the output. It uses ffmpeg 6.1.1 and ffprobe.

1. Pass 1 measures the source with `loudnorm` (`print_format=json`).
2. Pass 2 runs `loudnorm` with the measured values and `linear=true`. Targets: I = -20 LUFS, TP = -1.5 dBTP, LRA = 11.
3. `aresample=44100` returns the rate to 44.1 kHz. `loudnorm` works at 192 kHz inside.
4. The encoder is libmp3lame, CBR 128 kbit/s, stereo. No metadata tags. `-fflags +bitexact` makes a second run give the same bytes.
5. The script prints the duration and the loudness of the output.

The file starts with an empty ID3v2 header of 10 bytes and no frames. The muxer writes it. It holds no tags.

Result for the current file:

| Item | Value |
|---|---|
| File | `ae86-ramp.mp3`, 328534 bytes |
| Duration | 20.506 s |
| Integrated loudness | -20.1 LUFS (ebur128) |
| Peak | -7.7 dBFS |
| Loudness range | 3.7 LU |

`loudnorm` measures the source at -13.6 LUFS. The BS.1770 reference filter `ebur128` measures -13.4 LUFS.
The output is 0.1 LU from the target by the reference filter.

## Timing file

The tool `sigmashake-gov/scripts/ae86-listen.ts` "listens" to the sound and writes `ae86-ramp.timing.json`.
The model and the audio code read this file. Do not edit it by hand.

The tool has four steps.

1. Decode with ffmpeg to mono, 32-bit float, 22050 Hz.
2. Run an STFT. Hann window, 2048 samples, hop 512 samples (23.2 ms).
3. Per frame, compute three band levels in dB (40-400 Hz, 400-2000 Hz, 2000-11000 Hz), the spectral flux and the spectral flatness (400 Hz to 11 kHz). Flatness is the geometric mean over the arithmetic mean of the power. White noise gives about 0.56. A tone gives about 0.
4. Smooth with a 5-frame moving average, find the cues with the rules below and write the JSON.

The analysis code is in `sigmashake-gov/scripts/ae86-listen-lib.ts`.

### Mapping rules

All numbers are the values in `RULES` in `ae86-listen-lib.ts`.

| Cue | Rule |
|---|---|
| `riseS` | The first time the smoothed high band (2-11 kHz) stays at least 15 dB above the median of the first 2 s for at least 0.5 s. The cue is the first frame of that run. |
| `touchdownS` | The steepest drop of the 400 Hz to 11 kHz level that is at least 12 dB within 0.15 s. The first and last 0.5 s of the clip do not count, so the end fade-out is not a cut. The cue is the first frame that has fallen by 6 dB (half of 12 dB). |
| noise section | The run of frames that ends at the cut. A frame counts when the smoothed flatness is at least 0.04 and the smoothed high band is at least 10 dB above the opening median. Gaps up to 0.12 s merge. |
| core start | The first time inside the noise section that the smoothed flatness stays at least 0.25 for at least 0.3 s. |
| `detachS` | The start of the short mid-band dropout nearest to the core start. A dropout lasts at most 0.4 s. In it, the mid band (400-2000 Hz, 3-frame smoothing) is at least 5 dB below its median over +/-0.6 s. The dropout must start between 0.5 s before and 0.6 s after the core start. If there is no dropout, `detachS` = `roarStartS` - 0.3 s. |
| `roarStartS` | The later of the core start, the end of the dropout, and `detachS` + 0.1 s. If there is no dropout, the core start. |
| climb end | `riseS` + 0.7 * (`detachS` - `riseS`) |
| fall end | `detachS` + clamp(0.2 * (`touchdownS` - `detachS`), 0.8, 1.6), at most `touchdownS` - 0.1 s |

The phases are contiguous and cover [0, `durationS`]: bottom, climb, ceiling, fall, boost, exit.
`durationS` is the container duration from ffprobe.

Fallback: when a cue is not found, the tool uses `riseS` = 0.24 T, `detachS` = 0.45 T, `touchdownS` = 0.75 T (T = `durationS`), and `roarStartS` = `detachS` + 0.3 s.
The file marks that cue as `"fallback"` in `cueSource`.
The order `riseS` < `detachS` < `roarStartS` < `touchdownS` must hold, with at least 0.3 s between rise and detach and between roar and touchdown. If it does not, all four cues fall back.

Why the dropout threshold is 5 dB and not 8 dB:
In this file the dropout is short. It lasts about 0.07 s.
The mid band is 5 to 7 dB below its local median.
A threshold of 8 dB finds no dropout.
With 5 dB, the file has these dips before the cut.
The first dip is the dropout at 9.4 s.
The second dip is at 12.6 s. It is after the roar start, so it is not a candidate.
The third dip is small. It is at 2.2-2.4 s. It is more than 0.5 s before the core start, so it is not a candidate.
The last dip is the fade-in at the start of the clip.

### Cue table of the current file

| Cue | Value (s) | Source | What the spectrogram shows |
|---|---|---|---|
| `riseS` | 4.737 | detected | The high band climbs 33 dB from 4.2 s to 5.7 s. The 15 dB level is crossed at 4.7 s. A listener hears the broadband onset at about 4.9 s. |
| `detachS` | 9.381 | detected | A short dark stripe in the 1-3 kHz region. The mid band drops 6 dB. |
| `roarStartS` | 9.481 | detected | The end of the dropout. The flatness is above 0.3 from 9.3 s. The high band is at its highest level. A listener hears the roar at about 9.6 s. |
| `touchdownS` | 15.256 | detected | The mid and high bands fall about 14 dB within 0.1 s. |

| Phase | Start (s) | End (s) |
|---|---|---|
| bottom | 0 | 4.737 |
| climb | 4.737 | 7.988 |
| ceiling | 7.988 | 9.381 |
| fall | 9.381 | 10.556 |
| boost | 10.556 | 15.256 |
| exit | 15.256 | 20.506 |

The annotated spectrogram is made with `--png`. It has one vertical line per cue: yellow (`riseS`), red (`detachS`), orange (`roarStartS`), cyan (`touchdownS`).

## Regenerate

Run both commands from the repository root. Use any output directory for the first run, then compare or copy.

```
bash sigmashake-gov/scripts/ae86-make-ramp-sound.sh <source.mp3> sigmashake-gov/src/client/assets/ae86
bun sigmashake-gov/scripts/ae86-listen.ts sigmashake-gov/src/client/assets/ae86/ae86-ramp.mp3 \
  --json sigmashake-gov/src/client/assets/ae86/ae86-ramp.timing.json \
  --png <out>/ae86-ramp-cues.png
```

Always run the second command after the first. A new sound gives new cues.
A second run of the first command with the same source gives the same bytes (`cmp`).
Check the cue table and the PNG after every run. Do not trust a `"fallback"` entry in `cueSource`.

## History

Revision 3 used three synthetic drift sounds (launch, drive, finish) built from a free itch.io pack and ffmpeg expressions.
Revision 4 removes them. The run plays only the ramp sound.
