#!/usr/bin/env bash
# Regenerates the lightbox conversion and unplayable-media fixtures in e2e/test-assets.
# Needs ffmpeg and python3. Outputs are committed, so this only runs when one changes.
# sample-heic.heic comes from ImageMagick 7 with a HEIC encoder (magick) when one is installed,
# otherwise the committed file is kept.
set -euo pipefail
cd "$(dirname "$0")/../test-assets"

# A decodable TIFF larger than the 2560 px display cap, so the converted preview is
# downscaled and the viewer must report the original size. Deflate keeps it tiny.
ffmpeg -y -v error -f lavfi -i "color=c=0x3070c0:s=3000x2000:d=1,format=rgb24" -frames:v 1 \
  -compression_algo deflate sample-tiff-3000x2000.tiff

# AVI (mpeg4 + mp3) and MKV (mpeg4 + opus): neither plays in Chromium; the MKV has a picture
# the browser cannot decode but sound it can ("novideo").
ffmpeg -y -v error -f lavfi -i "testsrc2=s=160x90:r=10:d=1" -f lavfi -i "sine=f=440:d=1" \
  -c:v mpeg4 -q:v 8 -c:a libmp3lame -b:a 32k -shortest sample-video-mpeg4-mp3.avi
ffmpeg -y -v error -f lavfi -i "testsrc2=s=160x90:r=10:d=2" -f lavfi -i "sine=f=330:d=2" \
  -c:v mpeg4 -q:v 8 -c:a libopus -b:a 24k -shortest sample-video-mpeg4-opus.mkv
# Sound only, in a WebM container the server stores as video/webm: a plain audio card.
ffmpeg -y -v error -f lavfi -i "sine=f=262:d=2" -c:a libopus -b:a 24k sample-audio-only.webm

python3 - <<'PY'
import struct

# A tiny format-0 MIDI file: one track, middle C for a quarter note.
track = bytes([0x00, 0xC0, 0x00, 0x00, 0x90, 60, 100, 0x60, 0x80, 60, 0, 0x00, 0xFF, 0x2F, 0x00])
open('sample-music.mid', 'wb').write(
    b'MThd' + struct.pack('>IHHH', 6, 0, 1, 96) + b'MTrk' + struct.pack('>I', len(track)) + track)

# A 16x12 RGB PSD, uncompressed, a flat orange.
w, h = 16, 12
psd = b'8BPS' + struct.pack('>H', 1) + b'\x00' * 6 + struct.pack('>HIIHH', 3, h, w, 8, 3)
psd += struct.pack('>I', 0) + struct.pack('>I', 0) + struct.pack('>I', 0)  # color mode, resources, layers
psd += struct.pack('>H', 0)  # raw image data
for value in (0xE0, 0x80, 0x20):
    psd += bytes([value]) * (w * h)
open('sample-photoshop.psd', 'wb').write(psd)

# A PSD header declaring 20000x20000 (400 MP) pixels and nothing after it: over the 200 MP
# pixel cap, 26 bytes on disk. (The upload path decodes every TIFF it accepts, so a TIFF
# cannot stand in: a PSD is stored without being decoded.)
open('sample-photoshop-over-cap.psd', 'wb').write(
    b'8BPS' + struct.pack('>H', 1) + b'\x00' * 6 + struct.pack('>HIIHH', 3, 20000, 20000, 8, 3))
PY

if magick -list format 2>/dev/null | grep -q '^ *HEIC.* rw'; then
  magick -size 64x48 xc:'#20a060' sample-heic.heic
fi
