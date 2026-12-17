package application_context

import (
	"bytes"
	"encoding/binary"
	"io"
)

// apngContentType upgrades a sniffed image/png to image/vnd.mozilla.apng when an acTL chunk
// precedes the first IDAT. The mimetype package only checks one fixed offset (right after
// IHDR), so an APNG with a pHYs, gAMA or iCCP chunk first is reported as a still PNG and the
// viewer would never offer its frames. data only needs to cover the chunks before IDAT.
func apngContentType(contentType string, data []byte) string {
	if contentType != "image/png" || len(data) < 8 || !bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return contentType
	}
	pos := 8
	for pos+8 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		switch string(data[pos+4 : pos+8]) {
		case "acTL":
			return "image/vnd.mozilla.apng"
		case "IDAT", "IEND":
			return contentType
		}
		next := pos + 12 + size
		if size < 0 || next <= pos {
			return contentType
		}
		pos = next
	}
	return contentType
}

// apngSniffLimit bounds how many bytes apngContentTypeFromReader walks before it gives up
// and calls the file a still PNG. Chunks ahead of IDAT are normally tiny; an embedded ICC
// profile is the large case, and 16 MB is far beyond any real one.
const apngSniffLimit = 16 << 20

// apngContentTypeFromReader is apngContentType for a stream: it reads chunk headers (and skips
// their payloads) until the first IDAT, IEND or acTL, so an APNG whose acTL sits behind a
// large iCCP chunk is still found without buffering the file. r must be positioned at the start.
func apngContentTypeFromReader(contentType string, r io.Reader) string {
	if contentType != "image/png" {
		return contentType
	}
	var sig [8]byte
	if _, err := io.ReadFull(r, sig[:]); err != nil || !bytes.Equal(sig[:], []byte("\x89PNG\r\n\x1a\n")) {
		return contentType
	}
	read := int64(len(sig))
	var head [8]byte
	for read < apngSniffLimit {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			return contentType
		}
		size := int64(binary.BigEndian.Uint32(head[:4]))
		switch string(head[4:]) {
		case "acTL":
			return "image/vnd.mozilla.apng"
		case "IDAT", "IEND":
			return contentType
		}
		// Payload plus the 4-byte CRC.
		if _, err := io.CopyN(io.Discard, r, size+4); err != nil {
			return contentType
		}
		read += 8 + size + 4
	}
	return contentType
}
