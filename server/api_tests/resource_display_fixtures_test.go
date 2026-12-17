package api_tests

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/afero"
	xbmp "golang.org/x/image/bmp"
	xtiff "golang.org/x/image/tiff"

	"mahresources/models"
)

// displayResource stores data on the test filesystem and creates a resource row
// for it, as an upload would (hash, content type, size and location set).
func displayResource(t *testing.T, tc *TestContext, name, contentType string, data []byte, ownerID *uint) *models.Resource {
	t.Helper()
	sum := sha1.Sum(data)
	hash := hex.EncodeToString(sum[:])
	location := "resources/display/" + hash[:10] + "_" + name
	fs, err := tc.AppCtx.GetFsForStorageLocation(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(fs, location, data, 0o644); err != nil {
		t.Fatal(err)
	}
	res := &models.Resource{
		Name: name, Hash: hash, HashType: "SHA1", ContentType: contentType,
		Location: location, FileSize: int64(len(data)), OwnerId: ownerID,
	}
	if err := tc.DB.Create(res).Error; err != nil {
		t.Fatal(err)
	}
	return res
}

func displayVersion(t *testing.T, tc *TestContext, res *models.Resource, number int, contentType string, data []byte) *models.ResourceVersion {
	t.Helper()
	sum := sha1.Sum(data)
	hash := hex.EncodeToString(sum[:])
	location := fmt.Sprintf("resources/display/v%d_%s", number, hash[:10])
	fs, err := tc.AppCtx.GetFsForStorageLocation(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(fs, location, data, 0o644); err != nil {
		t.Fatal(err)
	}
	v := &models.ResourceVersion{
		ResourceID: res.ID, VersionNumber: number, Hash: hash, HashType: "SHA1",
		FileSize: int64(len(data)), ContentType: contentType, Location: location,
	}
	if err := tc.DB.Create(v).Error; err != nil {
		t.Fatal(err)
	}
	return v
}

func displayGet(tc *TestContext, target string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	tc.Router.ServeHTTP(rr, req)
	return rr
}

// tiffEntry is one IFD entry whose value is a SHORT or LONG that fits inline,
// or an offset to data placed after the IFD.
type tiffEntry struct {
	tag   uint16
	typ   uint16 // 3 SHORT, 4 LONG
	count uint32
	value uint32
}

// buildTIFF writes a little-endian TIFF: the entries sorted as given, then
// extra (BitsPerSample arrays), then the strip data. The entry whose tag is 273
// (StripOffsets) gets the strip's offset when its value is 0.
func buildTIFF(entries []tiffEntry, extra, strip []byte) []byte {
	ifdSize := 2 + 12*len(entries) + 4
	extraOffset := uint32(8 + ifdSize)
	stripOffset := extraOffset + uint32(len(extra))
	var b bytes.Buffer
	b.WriteString("II")
	binary.Write(&b, binary.LittleEndian, uint16(42))
	binary.Write(&b, binary.LittleEndian, uint32(8))
	binary.Write(&b, binary.LittleEndian, uint16(len(entries)))
	for _, e := range entries {
		if e.tag == 273 && e.value == 0 {
			e.value = stripOffset
		}
		if e.tag == 258 && e.count > 1 {
			e.value = extraOffset
		}
		binary.Write(&b, binary.LittleEndian, e.tag)
		binary.Write(&b, binary.LittleEndian, e.typ)
		binary.Write(&b, binary.LittleEndian, e.count)
		binary.Write(&b, binary.LittleEndian, e.value)
	}
	binary.Write(&b, binary.LittleEndian, uint32(0))
	b.Write(extra)
	b.Write(strip)
	return b.Bytes()
}

// rgbTIFF is an uncompressed 8-bit RGB TIFF; orientation 0 omits the tag.
func rgbTIFF(w, h, orientation int, pix func(x, y int) [3]byte) []byte {
	strip := make([]byte, 0, w*h*3)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := pix(x, y)
			strip = append(strip, p[0], p[1], p[2])
		}
	}
	entries := []tiffEntry{
		{256, 4, 1, uint32(w)}, {257, 4, 1, uint32(h)}, {258, 3, 3, 0}, {259, 3, 1, 1},
		{262, 3, 1, 2}, {273, 4, 1, 0},
	}
	if orientation != 0 {
		entries = append(entries, tiffEntry{274, 3, 1, uint32(orientation)})
	}
	entries = append(entries,
		tiffEntry{277, 3, 1, 3}, tiffEntry{278, 4, 1, uint32(h)}, tiffEntry{279, 4, 1, uint32(len(strip))})
	extra := []byte{8, 0, 8, 0, 8, 0}
	return buildTIFF(entries, extra, strip)
}

// headerOnlyTIFF declares a w x h 1-bit image and carries no pixel data: enough
// for DecodeConfig, which is all the pixel cap reads.
func headerOnlyTIFF(w, h int) []byte {
	entries := []tiffEntry{
		{256, 4, 1, uint32(w)}, {257, 4, 1, uint32(h)}, {258, 3, 1, 1}, {259, 3, 1, 1},
		{262, 3, 1, 1}, {273, 4, 1, 0}, {277, 3, 1, 1}, {278, 4, 1, uint32(h)},
		{279, 4, 1, uint32((w + 7) / 8 * h)},
	}
	return buildTIFF(entries, nil, []byte{0})
}

func solidPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 30, 160, 90, 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func alphaTIFF(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 20, 20))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 200, 40, 40, 100
	}
	var buf bytes.Buffer
	if err := xtiff.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func bmpFixture(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = 10, 120, 200, 255
	}
	var buf bytes.Buffer
	if err := xbmp.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
