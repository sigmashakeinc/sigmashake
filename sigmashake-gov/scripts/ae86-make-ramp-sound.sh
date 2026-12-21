#!/usr/bin/env bash
set -euo pipefail
SRC="${1:?usage: ae86-make-ramp-sound.sh <source> <out-dir>}"
OUT="${2:?usage: ae86-make-ramp-sound.sh <source> <out-dir>}"
[ -r "$SRC" ] || { echo "ae86-make-ramp-sound: cannot read source: $SRC" >&2; exit 1; }
mkdir -p "$OUT"

TARGET_I=-20
TARGET_TP=-1.5
TARGET_LRA=11
FF=(ffmpeg -nostdin -hide_banner -y)

field() { printf '%s\n' "$1" | awk -v k="\"$2\"" '$1 == k":" || index($0, k) { gsub(/.*: *"/, ""); gsub(/".*/, ""); print; exit }'; }
jsonblock() { awk '/^\{/ { on = 1 } on { print } /^\}/ { on = 0 }'; }

JSON="$("${FF[@]}" -nostats -i "$SRC" \
  -af "loudnorm=I=${TARGET_I}:TP=${TARGET_TP}:LRA=${TARGET_LRA}:print_format=json" \
  -f null - 2>&1 | jsonblock)"
M_I="$(field "$JSON" input_i)"
M_TP="$(field "$JSON" input_tp)"
M_LRA="$(field "$JSON" input_lra)"
M_THRESH="$(field "$JSON" input_thresh)"
M_OFFSET="$(field "$JSON" target_offset)"
NUM_RE='^-?[0-9]+(\.[0-9]+)?$'
for v in M_I M_TP M_LRA M_THRESH M_OFFSET; do
  [[ "${!v}" =~ $NUM_RE ]] || { echo "ae86-make-ramp-sound: pass 1 gave no usable $v" >&2; exit 2; }
done

"${FF[@]}" -v error -i "$SRC" -map 0:a:0 \
  -af "loudnorm=I=${TARGET_I}:TP=${TARGET_TP}:LRA=${TARGET_LRA}:measured_I=${M_I}:measured_TP=${M_TP}:measured_LRA=${M_LRA}:measured_thresh=${M_THRESH}:offset=${M_OFFSET}:linear=true,aresample=44100" \
  -ac 2 -ar 44100 -c:a libmp3lame -b:a 128k \
  -map_metadata -1 -write_id3v2 0 -write_id3v1 0 -fflags +bitexact \
  "$OUT/ae86-ramp.mp3"

DUR="$(ffprobe -v error -show_entries format=duration -of default=nw=1:nk=1 "$OUT/ae86-ramp.mp3")"
SUMMARY="$("${FF[@]}" -nostats -i "$OUT/ae86-ramp.mp3" -af "ebur128=peak=true" -f null - 2>&1 | tail -n 14)"
O_I="$(printf '%s\n' "$SUMMARY" | awk '$1 == "I:" { print $2 }')"
O_TP="$(printf '%s\n' "$SUMMARY" | awk '$1 == "Peak:" { print $2 }')"
echo "ae86-ramp.mp3: duration ${DUR} s, integrated ${O_I} LUFS, true peak ${O_TP} dBTP (loudnorm measured the source at ${M_I} LUFS, ${M_TP} dBTP)"
