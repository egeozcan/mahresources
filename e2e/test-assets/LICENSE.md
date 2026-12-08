# Test Asset Sources / Licenses

## sample-video.mp4

[Video by Thirdman from Pexels](https://www.pexels.com/video/a-shot-of-vaccine-on-a-syringe-5862328/)

[Instagram of the author](https://instagram.com/thirdman94)

[Donate to the author](https://www.pexels.com/medium/5862336/donate/)

Originally stored as `test_data/pexels-thirdman-5862328.mp4`; consolidated here
so a single copy serves both the Go tests and the Playwright suite.

## Everything else

The `sample-image-*.png`, `sample-document.txt`, and other fixtures in this
directory are generated or trivially authored for the test suite and carry no
third-party licensing obligations.

## sample-video-vp9.webm

Generated with `ffmpeg -f lavfi -i "testsrc2=size=320x180:rate=25:duration=3" -c:v libvpx-vp9`.
VP9 rather than H.264 because Playwright's Chromium ships without proprietary
codecs, so the MP4 above never decodes a frame there.
