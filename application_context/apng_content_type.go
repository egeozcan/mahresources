package application_context

import (
	"bytes"
	"encoding/binary"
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
