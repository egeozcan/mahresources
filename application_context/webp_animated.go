package application_context

import (
	"bytes"
	"encoding/binary"
	"io"

	"mahresources/models"
)

// webpAnimatedDimensions reads the canvas size of an animated WebP from its VP8X header.
// golang.org/x/image/webp refuses animated files, so image.Decode fails on files that are
// valid, and an upload would be rejected as a broken image. It reports ok only for a file that
// starts with a RIFF/WEBP VP8X chunk whose animation flag is set; every other WebP keeps going
// through the decoder, so a genuinely broken one is still rejected.
func webpAnimatedDimensions(data []byte) (width, height int, ok bool) {
	// RIFF(4) size(4) WEBP(4) VP8X(4) chunkSize(4) flags(1) reserved(3) width-1(3) height-1(3)
	if len(data) < 30 || !bytes.Equal(data[0:4], []byte("RIFF")) || !bytes.Equal(data[8:12], []byte("WEBP")) ||
		!bytes.Equal(data[12:16], []byte("VP8X")) || binary.LittleEndian.Uint32(data[16:20]) < 10 {
		return 0, 0, false
	}
	if data[20]&0x02 == 0 {
		return 0, 0, false
	}
	width = int(uint32(data[24])|uint32(data[25])<<8|uint32(data[26])<<16) + 1
	height = int(uint32(data[27])|uint32(data[28])<<8|uint32(data[29])<<16) + 1
	return width, height, true
}

// animatedWebpHeader reads the start of f (rewinding it first) and applies webpAnimatedDimensions
// to a file of a WebP content type. It leaves f at the start.
func animatedWebpHeader(f io.ReadSeeker, contentType string) (width, height int, ok bool) {
	if models.BaseContentType(contentType) != "image/webp" {
		return 0, 0, false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, 0, false
	}
	head := make([]byte, 30)
	n, _ := io.ReadFull(f, head)
	_, _ = f.Seek(0, io.SeekStart)
	return webpAnimatedDimensions(head[:n])
}
