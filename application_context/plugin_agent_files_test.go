package application_context

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/image/tiff"
)

// halfRedPicture is red above and blue below.
func halfRedPicture(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{R: 220, A: 255}
			if y >= h/2 {
				c = color.RGBA{B: 220, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func encodedJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withEXIF puts a block with an orientation and a text that must not go out into a JPEG.
func withEXIF(jpg []byte, orientation uint16) []byte {
	tiffBlock := []byte("II*\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00")
	tiffBlock = binary.LittleEndian.AppendUint16(tiffBlock, orientation)
	tiffBlock = append(tiffBlock, 0, 0, 0, 0, 0, 0)
	tiffBlock = append(tiffBlock, "GPS 48.1372 N 11.5755 E secret place"...)
	payload := append([]byte("Exif\x00\x00"), tiffBlock...)
	segment := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(payload)+2))
	return append(append(append([]byte{0xff, 0xd8}, segment...), payload...), jpg[2:]...)
}

func prepared(t *testing.T, name string, data []byte) *PluginAgentFile {
	t.Helper()
	f, err := PreparePluginAgentFile(context.Background(), "card", name, data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return f
}

func refusedWith(t *testing.T, code, name string, data []byte) {
	t.Helper()
	_, err := PreparePluginAgentFile(context.Background(), "card", name, data)
	var problem *PluginAgentProblem
	if !errors.As(err, &problem) || problem.Code != code {
		t.Errorf("%s: got %v, want a refusal with code %q", name, err, code)
	}
}

func TestPluginAgentPictureIsEncodedAgain(t *testing.T) {
	jpg := withEXIF(encodedJPEG(t, halfRedPicture(300, 100)), 6) // to be turned clockwise by 90°
	jpg = append(jpg, "PK\x03\x04 an archive behind the picture"...)
	f := prepared(t, "photo.exe", jpg)
	if f.Kind != PluginAgentImage || f.MediaType != "image/jpeg" || f.Width != 100 || f.Height != 300 || f.Size != int64(len(jpg)) {
		t.Fatalf("got %+v", f)
	}
	for _, gone := range []string{"Exif", "GPS", "secret", "PK\x03\x04", "archive"} {
		if bytes.Contains(f.Data, []byte(gone)) {
			t.Errorf("%q is still in the picture", gone)
		}
	}
	out, err := jpeg.Decode(bytes.NewReader(f.Data))
	if err != nil {
		t.Fatal(err)
	}
	// Turned clockwise, the red half is on the right.
	if r, _, b, _ := out.At(90, 150).RGBA(); r < b {
		t.Error("the picture was not turned upright")
	}
}

func TestPluginAgentPictureFormats(t *testing.T) {
	big := halfRedPicture(4000, 1000)
	var pngs, gifs, tiffs bytes.Buffer
	if err := errors.Join(png.Encode(&pngs, big), gif.Encode(&gifs, halfRedPicture(50, 40), nil), tiff.Encode(&tiffs, halfRedPicture(60, 30), nil)); err != nil {
		t.Fatal(err)
	}
	if f := prepared(t, "big.png", pngs.Bytes()); f.Width != 2048 || f.Height != 512 {
		t.Errorf("a wide picture became %d × %d", f.Width, f.Height)
	}
	if f := prepared(t, "small.gif", gifs.Bytes()); f.Width != 50 || f.Height != 40 {
		t.Errorf("a gif became %d × %d", f.Width, f.Height)
	}
	if f := prepared(t, "scan.tif", tiffs.Bytes()); f.Width != 60 || f.Height != 30 {
		t.Errorf("a tiff became %d × %d", f.Width, f.Height)
	}

	// Black writing on nothing must stay readable.
	clear := image.NewNRGBA(image.Rect(0, 0, 40, 40))
	clear.SetNRGBA(20, 20, color.NRGBA{A: 255})
	var transparent bytes.Buffer
	if err := png.Encode(&transparent, clear); err != nil {
		t.Fatal(err)
	}
	out, err := jpeg.Decode(bytes.NewReader(prepared(t, "ink.png", transparent.Bytes()).Data))
	if err != nil {
		t.Fatal(err)
	}
	if r, _, _, _ := out.At(2, 2).RGBA(); r < 0xf000 {
		t.Error("what was transparent is not white")
	}
}

func TestPluginAgentPictureFromImageMagick(t *testing.T) {
	convert, err := exec.LookPath("convert")
	if err != nil {
		t.Skip("ImageMagick is not installed")
	}
	for _, format := range []string{"heic", "avif", "webp"} {
		var src bytes.Buffer
		if err := png.Encode(&src, halfRedPicture(64, 48)); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(convert, "png:-", format+":-")
		cmd.Stdin, cmd.Dir = &src, t.TempDir()
		data, err := cmd.Output()
		if err != nil || len(data) == 0 || pluginAgentPictureFormat(data) != format {
			t.Logf("this ImageMagick writes no %s", format)
			continue
		}
		if f := prepared(t, "photo."+format, data); f.Width != 64 || f.Height != 48 {
			t.Errorf("a %s became %d × %d", format, f.Width, f.Height)
		}
	}
}

func TestPluginAgentPictureLimits(t *testing.T) {
	// Header only: what is refused is refused before it is decoded.
	header := func(w, h int, progressive bool) []byte {
		start := byte(0xc0)
		if progressive {
			start = 0xc2
		}
		b := append([]byte{0xff, 0xd8, 0xff, 0xe0, 0, 16}, "JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"...)
		return append(b, 0xff, start, 0, 17, 8, byte(h>>8), byte(h), byte(w>>8), byte(w), 3, 1, 0x22, 0, 2, 0x11, 1, 3, 0x11, 1)
	}
	if err := measurePluginAgentPicture("jpeg", header(8000, 6000, false)); err != nil {
		t.Errorf("a 48 megapixel photo of a phone: %v", err)
	}
	var problem *PluginAgentProblem
	// To a decoder 0xff00 is nothing; whoever takes it for a segment skips to the header behind it.
	hidden := header(8000, 6000, true)
	hidden = append([]byte{0xff, 0xd8, 0xff, 0x00, byte(len(hidden) >> 8), byte(len(hidden))}, append(hidden[2:], header(8000, 6000, false)[2:]...)...)
	for name, data := range map[string][]byte{"60 megapixels": header(10000, 6000, false), "progressive": header(8000, 6000, true), "progressive behind a baseline one": hidden} {
		if err := measurePluginAgentPicture("jpeg", data); !errors.As(err, &problem) || problem.Code != PluginAgentTooLarge {
			t.Errorf("%s: got %v", name, err)
		}
	}
	var bomb bytes.Buffer
	if err := png.Encode(&bomb, image.NewGray(image.Rect(0, 0, 8000, 7000))); err != nil {
		t.Fatal(err)
	}
	refusedWith(t, PluginAgentTooLarge, "bomb.png", bomb.Bytes())
	refusedWith(t, PluginAgentRefused, "broken.jpg", []byte("\xff\xd8\xff\xe0 nothing"))
}

func TestPluginAgentFileIsTypedByItsBytes(t *testing.T) {
	refusedWith(t, PluginAgentRefused, "photo.jpg", []byte("MZ\x90\x00\x03\x00\x00\x00 a program"))
	refusedWith(t, PluginAgentRefused, "empty.txt", nil)
	refusedWith(t, PluginAgentTooLarge, "long.txt", bytes.Repeat([]byte("a"), pluginAgentMaxTextBytes+1))
	refusedWith(t, PluginAgentTooLarge, "long.pdf", append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte("a"), pluginAgentMaxPDFBytes)...))

	if f := prepared(t, "letter.jpg", []byte("\ufeffDear parents,\r\n")); f.Kind != PluginAgentText || f.Text != "Dear parents,\r\n" {
		t.Errorf("got %+v", f)
	}
	if f := prepared(t, "about.txt", []byte("A PDF begins with %PDF-1.7")); f.Kind != PluginAgentText {
		t.Errorf("a text about PDFs became %s", f.Kind)
	}
	pdf := strings.Join([]string{"%PDF-1.4", "1 0 obj <</Type /Pages /Kids [2 0 R 3 0 R]>> endobj",
		"2 0 obj <</Type /Page>> endobj", "3 0 obj <</Type/Page/Parent 1 0 R>> endobj", "2 0 obj <</Type /Page /Rotate 90>> endobj"}, "\n")
	if f := prepared(t, "x", []byte(pdf)); f.Kind != PluginAgentPDF || f.Pages != 2 {
		t.Errorf("got %s with %d pages, want pdf with 2", f.Kind, f.Pages)
	}
	if f := prepared(t, "x", []byte(pdf+"\n4 0 obj <</Type /ObjStm>>")); f.Pages != 0 {
		t.Errorf("pages counted in a file that hides some: %d", f.Pages)
	}
}
