package application_context

import (
	"bytes"
	"image"
	"image/draw"
	"image/gif"
)

// decodeFirstFrame is image.Decode for the pixel editors (rotate, crop). For a GIF, image.Decode
// returns the first frame's own rectangle, which in an optimized animation is often smaller than
// the picture and offset from its corner, so an edit used the wrong size and the wrong
// coordinates. This returns the first frame composited onto a transparent canvas of the
// logical-screen size, which is what the viewer shows and what the cropper measures. Every other
// format is image.Decode unchanged.
func decodeFirstFrame(data []byte) (image.Image, string, error) {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil || format != "gif" {
		return img, format, err
	}
	all, gifErr := gif.DecodeAll(bytes.NewReader(data))
	if gifErr != nil || len(all.Image) == 0 {
		return img, format, nil
	}
	w, h := all.Config.Width, all.Config.Height
	if w <= 0 || h <= 0 {
		return img, format, nil
	}
	canvas := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(canvas, all.Image[0].Bounds(), all.Image[0], all.Image[0].Bounds().Min, draw.Over)
	return canvas, format, nil
}
