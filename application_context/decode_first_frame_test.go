package application_context

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"testing"
)

// An animated GIF whose first frame is smaller than the logical screen and offset from its
// corner: image.Decode returns that frame's own rectangle, so rotating or cropping used the
// wrong size and the wrong coordinates. decodeFirstFrame answers the logical screen.
func offsetFirstFrameGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{color.Transparent, color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}}
	first := image.NewPaletted(image.Rect(3, 2, 7, 5), pal)
	for i := range first.Pix {
		first.Pix[i] = 1
	}
	second := image.NewPaletted(image.Rect(0, 0, 12, 9), pal)
	for i := range second.Pix {
		second.Pix[i] = 2
	}
	var buf bytes.Buffer
	err := gif.EncodeAll(&buf, &gif.GIF{
		Image:  []*image.Paletted{first, second},
		Delay:  []int{10, 10},
		Config: image.Config{ColorModel: pal, Width: 12, Height: 9},
	})
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDecodeFirstFrame_GIFUsesTheLogicalScreen(t *testing.T) {
	data := offsetFirstFrameGIF(t)

	plain, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if plain.Bounds().Dx() != 4 || plain.Bounds().Dy() != 3 {
		t.Fatalf("premise: image.Decode should return the 4x3 frame rectangle, got %v", plain.Bounds())
	}

	img, format, err := decodeFirstFrame(data)
	if err != nil {
		t.Fatal(err)
	}
	if format != "gif" {
		t.Fatalf("format %q, want gif", format)
	}
	b := img.Bounds()
	if b.Min != (image.Point{}) || b.Dx() != 12 || b.Dy() != 9 {
		t.Fatalf("bounds %v, want 0,0 12x9", b)
	}
	if _, _, _, a := img.At(0, 0).RGBA(); a != 0 {
		t.Fatal("outside the first frame the canvas must stay transparent")
	}
	if r, g, bl, a := img.At(4, 3).RGBA(); r>>8 != 255 || g != 0 || bl != 0 || a>>8 != 255 {
		t.Fatalf("inside the first frame the pixel must be red, got %v %v %v %v", r, g, bl, a)
	}
}

func TestDecodeFirstFrame_OtherFormatsAreUnchanged(t *testing.T) {
	var buf bytes.Buffer
	src := image.NewRGBA(image.Rect(0, 0, 5, 4))
	if err := encodePNGForTest(&buf, src); err != nil {
		t.Fatal(err)
	}
	img, format, err := decodeFirstFrame(buf.Bytes())
	if err != nil || format != "png" || img.Bounds().Dx() != 5 || img.Bounds().Dy() != 4 {
		t.Fatalf("got %v %q %v", img, format, err)
	}
	if _, _, err := decodeFirstFrame([]byte("not an image")); err == nil {
		t.Fatal("garbage must fail")
	}
}

func encodePNGForTest(buf *bytes.Buffer, img image.Image) error { return png.Encode(buf, img) }

// Only the first frame is decoded: a GIF whose later frames are corrupt still answers the
// composited first frame, which DecodeAll (every frame) could not.
func TestDecodeFirstFrame_GIFDoesNotDecodeLaterFrames(t *testing.T) {
	data := offsetFirstFrameGIF(t)
	if _, err := gif.DecodeAll(bytes.NewReader(data[:len(data)-12])); err == nil {
		t.Skip("premise: truncating the tail should break a full decode")
	}
	img, _, err := decodeFirstFrame(data[:len(data)-12])
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 12 || b.Dy() != 9 {
		t.Fatalf("bounds %v, want the 12x9 logical screen", b)
	}
}
