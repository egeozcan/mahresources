#!/bin/sh
# Frame-numbered clips for tests/lightbox/media-video-step.spec.ts: 160x90, 3 s, the luma of every
# frame is 3 x its frame number (grey, so a test reads the frame number from one pixel). 160x90 is
# the smallest size Firefox decodes reliably (a 64x36 VP9 clip fails there). Needs ffmpeg with
# libvpx-vp9 and libx264. The committed files are the output of this script's first run; run it to
# regenerate them (the bytes differ between ffmpeg builds, the frames do not).
set -eu
out="$(cd "$(dirname "$0")/../test-assets" && pwd)"
numbered() { # fps
  echo "nullsrc=s=160x90:r=$1:d=3,format=gray,geq=lum='clip(N*3,0,255)',format=yuv420p"
}
for fps in 24 25 60; do
  ffmpeg -v error -y -f lavfi -i "$(numbered $fps)" -c:v libvpx-vp9 -b:v 0 -crf 30 -g 12 "$out/step-${fps}fps.webm"
done
ffmpeg -v error -y -f lavfi -i "$(numbered 30)" -c:v libx264 -bf 3 -g 12 -pix_fmt yuv420p "$out/step-30fps-bframes.mp4"
