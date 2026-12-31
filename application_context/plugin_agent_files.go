package application_context

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/disintegration/imaging"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"

	"mahresources/contracts"
)

// What a person attaches to an agent task, as it may go to a provider
// (docs/plans/2026-12-30-plugin-agent.md, "A request and its states"). A file is
// typed by its bytes and never by its name. A picture is measured from its header,
// decoded and encoded again, which drops EXIF, GPS and whatever was appended to it.

const (
	pluginAgentMaxFiles         = 10
	pluginAgentMaxUploadBytes   = 24 << 20
	pluginAgentMaxPDFBytes      = 10 << 20
	pluginAgentMaxTextBytes     = 200 << 10
	pluginAgentMaxPixels        = 50_000_000
	pluginAgentMaxEdge          = 2048
	pluginAgentJPEGQuality      = 85
	pluginAgentPDFMaxObjects    = 200_000
	pluginAgentPictureMediaType = "image/jpeg"
)

// pluginAgentMaxDecodedBytes bounds one full-size decode by Go, measured from the
// header: a 48 megapixel phone photo (baseline JPEG, 3 bytes per pixel) fits.
// A variable only so a test can lower it.
var pluginAgentMaxDecodedBytes int64 = 200 << 20

// The kinds of file a task can take.
const (
	PluginAgentImage = "image"
	PluginAgentPDF   = "pdf"
	PluginAgentText  = "text"
)

// PluginAgentProblem is a refusal in a sentence for the person who asked.
type PluginAgentProblem struct {
	// Code is what the page can act on (docs: the prepare route's codes).
	Code    string
	Message string
}

func (e *PluginAgentProblem) Error() string { return e.Message }

// The codes of a PluginAgentProblem.
const (
	PluginAgentNotAvailable = "not_available"
	PluginAgentExpired      = "expired"
	PluginAgentLimited      = "limit"
	PluginAgentTooLarge     = "too_large"
	PluginAgentRefused      = "refused"
	PluginAgentAuthorError  = "author"
	PluginAgentBusy         = "busy"
)

func pluginAgentRefusal(format string, args ...any) error {
	return &PluginAgentProblem{Code: PluginAgentRefused, Message: fmt.Sprintf(format, args...)}
}

// PluginAgentFile is one file or resource as it goes out.
type PluginAgentFile struct {
	Field, Name, Kind string
	// Size is that of the file as it came, before a picture was encoded again.
	Size          int64
	Width, Height int
	// Pages is a PDF's page count where the file tells it, else 0.
	Pages int
	// Text is a text file's content; Data the picture or PDF as it goes out.
	Text      string
	MediaType string
	Data      []byte
	// ResourceID, ContentType and Owner are set for a resource of the library.
	ResourceID  uint
	ContentType string
	Owner       string
}

// PreparePluginAgentFile types data by its bytes and turns it into what may go out.
func PreparePluginAgentFile(ctx context.Context, field, name string, data []byte) (*PluginAgentFile, error) {
	file := &PluginAgentFile{Field: field, Name: name, Size: int64(len(data))}
	if len(data) == 0 {
		return nil, pluginAgentRefusal("%q is empty.", name)
	}
	if format := pluginAgentPictureFormat(data); format != "" {
		file.Kind, file.MediaType = PluginAgentImage, pluginAgentPictureMediaType
		out, w, h, err := encodePluginAgentPicture(ctx, format, data)
		if err != nil {
			var problem *PluginAgentProblem
			if errors.As(err, &problem) || ctx.Err() != nil {
				return nil, err
			}
			log.Printf("plugin agent: a %s picture could not be read: %v", format, err)
			return nil, pluginAgentRefusal("%q could not be read as a picture.", name)
		}
		file.Data, file.Width, file.Height = out, w, h
		return file, nil
	}
	if bytes.HasPrefix(data, []byte("%PDF-")) || bytes.Contains(data[:min(len(data), 1024)], []byte("%PDF-")) && !isPlainText(data) {
		if len(data) > pluginAgentMaxPDFBytes {
			return nil, &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("%q is larger than %d MB, the most a PDF may have here.", name, pluginAgentMaxPDFBytes>>20)}
		}
		file.Kind, file.MediaType, file.Data, file.Pages = PluginAgentPDF, "application/pdf", data, pdfPageCount(data)
		return file, nil
	}
	if isPlainText(data) {
		if len(data) > pluginAgentMaxTextBytes {
			return nil, &PluginAgentProblem{Code: PluginAgentTooLarge, Message: fmt.Sprintf("%q is longer than %d KB, the most a text may have here.", name, pluginAgentMaxTextBytes>>10)}
		}
		file.Kind, file.MediaType = PluginAgentText, "text/plain"
		file.Text = strings.TrimPrefix(string(data), "\ufeff")
		return file, nil
	}
	return nil, pluginAgentRefusal("%q is neither a picture, a PDF nor a text in the encoding UTF-8.", name)
}

// isPlainText reports whether data is UTF-8 without the control characters no
// text file has.
func isPlainText(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}
	for _, r := range string(data) {
		if unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' && r != '\f' {
			return false
		}
	}
	return true
}

// pluginAgentPictureFormat names a picture's format by its first bytes, or "".
func pluginAgentPictureFormat(data []byte) string {
	has := func(at int, magic string) bool {
		return len(data) >= at+len(magic) && string(data[at:at+len(magic)]) == magic
	}
	switch {
	case has(0, "\xff\xd8\xff"):
		return "jpeg"
	case has(0, "\x89PNG\r\n\x1a\n"):
		return "png"
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return "gif"
	case has(0, "RIFF") && has(8, "WEBP"):
		return "webp"
	case isTIFF(data):
		return "tiff"
	case has(0, "BM") && len(data) > 26 && binary.LittleEndian.Uint32(data[14:]) <= 124:
		return "bmp"
	case has(0, "\xff\x0a"), has(0, "\x00\x00\x00\x0cJXL \r\n\x87\n"):
		return "jxl"
	}
	if has(4, "ftyp") {
		// The major brand, or one of the compatible ones: an iPhone writes heic, an
		// AVIF sequence avis, and both may stand behind mif1.
		size := min(int(binary.BigEndian.Uint32(data)), len(data), 128)
		for at := 8; at+4 <= size; at += 4 {
			switch string(data[at : at+4]) {
			case "heic", "heix", "heim", "heis", "hevc", "hevx":
				return "heic"
			case "avif", "avis":
				return "avif"
			}
		}
	}
	return ""
}

// encodePluginAgentPicture decodes a picture, scales it to pluginAgentMaxEdge at
// most, turns it upright, lays it on white and encodes it as a JPEG. It shares the
// two slots of the display converter, so a picture never costs more than those.
func encodePluginAgentPicture(ctx context.Context, format string, data []byte) (out []byte, width, height int, err error) {
	select {
	case displaySlots <- struct{}{}:
		defer func() { <-displaySlots }()
	case <-ctx.Done():
		return nil, 0, 0, ctx.Err()
	}

	orientation := 1
	var img image.Image
	switch format {
	case "jpeg", "png", "gif", "webp":
		if err := measurePluginAgentPicture(format, data); err != nil {
			return nil, 0, 0, err
		}
		if img, err = decodePluginAgentPicture(format, data); err != nil {
			return nil, 0, 0, err
		}
		if format == "jpeg" {
			orientation = exifOrientation(data)
		}
	default:
		if img, err = convertPluginAgentPicture(ctx, format, data); err != nil {
			return nil, 0, 0, err
		}
	}

	b := img.Bounds()
	if b.Dx() <= 0 || b.Dy() <= 0 {
		return nil, 0, 0, errors.New("empty picture")
	}
	if b.Dx() > pluginAgentMaxEdge || b.Dy() > pluginAgentMaxEdge {
		img = imaging.Fit(img, pluginAgentMaxEdge, pluginAgentMaxEdge, imaging.Lanczos)
	}
	img = makeUpright(img, orientation)
	b = img.Bounds()
	flat := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, b.Min, draw.Over)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flat, &jpeg.Options{Quality: pluginAgentJPEGQuality}); err != nil {
		return nil, 0, 0, err
	}
	return buf.Bytes(), b.Dx(), b.Dy(), nil
}

// measurePluginAgentPicture refuses a picture whose header promises more than one
// decode may cost.
func measurePluginAgentPicture(format string, data []byte) error {
	var cfg image.Config
	var err error
	r := bytes.NewReader(data)
	switch format {
	case "jpeg":
		cfg, err = jpeg.DecodeConfig(r)
	case "png":
		cfg, err = png.DecodeConfig(r)
	case "gif":
		cfg, err = gif.DecodeConfig(r)
	case "webp":
		cfg, err = webp.DecodeConfig(r)
	}
	if err != nil {
		return err
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if pixels <= 0 {
		return errors.New("empty picture")
	}
	cost := pixels * pluginAgentBytesPerPixel(cfg.ColorModel)
	if format == "jpeg" && isProgressiveJPEG(data) {
		// Go keeps every coefficient (4 bytes each) until the last scan.
		cost *= 5
	}
	if pixels > pluginAgentMaxPixels || cost > pluginAgentMaxDecodedBytes {
		return pluginAgentPictureTooLarge()
	}
	return nil
}

func pluginAgentPictureTooLarge() error {
	return &PluginAgentProblem{Code: PluginAgentTooLarge, Message: "This picture is too large to read here. Use a smaller copy."}
}

// pluginAgentBytesPerPixel is displayBytesPerPixel for the models of the formats a
// browser draws too.
func pluginAgentBytesPerPixel(m color.Model) int64 {
	switch m {
	case color.YCbCrModel:
		return 3
	case color.NYCbCrAModel:
		return 4
	}
	return displayBytesPerPixel(m)
}

func decodePluginAgentPicture(format string, data []byte) (image.Image, error) {
	r := bytes.NewReader(data)
	switch format {
	case "jpeg":
		return jpeg.Decode(r)
	case "png":
		return png.Decode(r)
	case "gif":
		return gif.Decode(r) // the first frame
	case "webp":
		return webp.Decode(r)
	}
	return nil, fmt.Errorf("no decoder for %q", format)
}

// convertPluginAgentPicture reads the formats browsers may not, by the converters
// of the lightbox's preview. Their result is small and already upright.
func convertPluginAgentPicture(ctx context.Context, coder string, data []byte) (image.Image, error) {
	if coder == "tiff" || coder == "bmp" {
		var cfg image.Config
		var err error
		if coder == "tiff" {
			cfg, err = tiff.DecodeConfig(bytes.NewReader(data))
		} else {
			cfg, err = bmp.DecodeConfig(bytes.NewReader(data))
		}
		if err == nil && int64(cfg.Width)*int64(cfg.Height) > pluginAgentMaxPixels {
			return nil, pluginAgentPictureTooLarge()
		}
		if out, goErr := displayWithGo(coder, data); goErr == nil {
			return decodeConverted(out)
		}
	}
	out, err := displayWithImageMagick(ctx, coder, func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(data)), nil
	})
	if err != nil {
		var refusal *contracts.DisplayError
		if errors.As(err, &refusal) {
			log.Printf("plugin agent: %s picture: %v", coder, refusal)
			return nil, pluginAgentRefusal("This kind of picture cannot be read here. Use a JPEG or PNG.")
		}
		return nil, err
	}
	if int64(out.OriginalWidth)*int64(out.OriginalHeight) > pluginAgentMaxPixels {
		return nil, pluginAgentPictureTooLarge()
	}
	return decodeConverted(out)
}

func decodeConverted(out *contracts.DisplayImage) (image.Image, error) {
	img, _, err := image.Decode(bytes.NewReader(out.Data))
	return img, err
}

// isProgressiveJPEG reads the frame header. A file that hides it is reported as
// progressive, the dearer one.
func isProgressiveJPEG(data []byte) bool {
	for at := 2; at+4 <= len(data); {
		if data[at] != 0xff {
			return true
		}
		marker := data[at+1]
		switch {
		case marker == 0xff:
			at++
			continue
		case marker == 0xc0 || marker == 0xc1:
			return false
		case marker == 0xc2 || marker == 0x00: // decoders read on after 0x00, where this would skip a segment
			return true
		case marker == 0x01 || marker >= 0xd0 && marker <= 0xd8:
			at += 2
			continue
		case marker == 0xda || marker == 0xd9:
			return true
		}
		at += 2 + int(binary.BigEndian.Uint16(data[at+2:]))
	}
	return true
}

// pdfObject finds the objects of a PDF and, among them, the pages.
var pdfObject = regexp.MustCompile(`(\d+)\s+\d+\s+obj\b|/Type\s*/Page([^s\w])`)

// pdfPageCount counts the page objects of a PDF that keeps them in the open, each
// number once: a file saved again carries the old version of a page as well. One
// that packs objects into streams tells no count here, and the window says nothing.
func pdfPageCount(data []byte) int {
	if bytes.Contains(data, []byte("/ObjStm")) {
		return 0
	}
	pages := map[string]bool{}
	object := ""
	for _, m := range pdfObject.FindAllSubmatchIndex(data, pluginAgentPDFMaxObjects) {
		if m[2] >= 0 {
			object = string(data[m[2]:m[3]])
		} else if object != "" {
			pages[object] = true
		}
	}
	return len(pages)
}
