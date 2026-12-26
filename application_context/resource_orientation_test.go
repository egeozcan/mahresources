package application_context

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"testing"

	"github.com/disintegration/imaging"

	"mahresources/models"
)

var (
	cornerRed    = color.RGBA{R: 230, A: 255}
	cornerGreen  = color.RGBA{G: 200, A: 255}
	cornerBlue   = color.RGBA{B: 230, A: 255}
	cornerYellow = color.RGBA{R: 230, G: 220, A: 255}
)

// uprightCorners is what the person should see: top left, top right, bottom
// left, bottom right.
var uprightCorners = [4]color.RGBA{cornerRed, cornerGreen, cornerBlue, cornerYellow}

// storedSource maps a stored pixel to the upright picture it shows, from the
// EXIF table (which upright edge row 0 and column 0 of the stored pixels are).
// It is written out here so the tests do not share the code under test. w and h
// are the upright size.
func storedSource(orientation, sx, sy, w, h int) (int, int) {
	switch orientation {
	case 2: // row 0 is the top, column 0 the right
		return w - 1 - sx, sy
	case 3: // bottom, right
		return w - 1 - sx, h - 1 - sy
	case 4: // bottom, left
		return sx, h - 1 - sy
	case 5: // row 0 is the left, column 0 the top
		return sy, sx
	case 6: // right, top
		return w - 1 - sy, sx
	case 7: // right, bottom
		return w - 1 - sy, h - 1 - sx
	case 8: // left, bottom
		return sy, h - 1 - sx
	}
	return sx, sy
}

// photoJPEG is a camera's file: the pixels as stored for a picture that is w x h
// when upright, and the orientation tag (none for 0).
func photoJPEG(t *testing.T, w, h, orientation int) []byte {
	t.Helper()
	storedW, storedH := w, h
	if orientation >= 5 {
		storedW, storedH = h, w
	}
	img := image.NewRGBA(image.Rect(0, 0, storedW, storedH))
	for sy := 0; sy < storedH; sy++ {
		for sx := 0; sx < storedW; sx++ {
			x, y := storedSource(orientation, sx, sy, w, h)
			corner := 0
			if x >= w/2 {
				corner++
			}
			if y >= h/2 {
				corner += 2
			}
			img.Set(sx, sy, uprightCorners[corner])
		}
	}
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, img, imaging.JPEG, imaging.JPEGQuality(95)); err != nil {
		t.Fatal(err)
	}
	if orientation == 0 {
		return buf.Bytes()
	}
	tiff := []byte{'M', 'M', 0, 42, 0, 0, 0, 8, // big endian, IFD0 at 8
		0, 1, // one entry
		0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, byte(orientation), 0, 0, // Orientation, SHORT, 1
		0, 0, 0, 0} // no next IFD
	return withExifSegment(buf.Bytes(), tiff)
}

// withExifSegment puts an APP1 segment with this TIFF block after the SOI.
func withExifSegment(jpeg, tiff []byte) []byte {
	payload := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{}, jpeg[:2]...)
	out = append(out, 0xFF, 0xE1)
	out = binary.BigEndian.AppendUint16(out, uint16(len(payload)+2))
	out = append(out, payload...)
	return append(out, jpeg[2:]...)
}

// assertPicture checks the size and the color of each quarter.
func assertPicture(t *testing.T, data []byte, wantW, wantH int, corners [4]color.RGBA) {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	b := img.Bounds()
	if b.Dx() != wantW || b.Dy() != wantH {
		t.Errorf("size %dx%d, want %dx%d", b.Dx(), b.Dy(), wantW, wantH)
	}
	for i, want := range corners {
		x := b.Min.X + b.Dx()*(1+2*(i%2))/4
		y := b.Min.Y + b.Dy()*(1+2*(i/2))/4
		got := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
		if !colorClose(got, want, 40) {
			t.Errorf("quarter %d is %v, want %v", i, got, want)
		}
	}
}

func addPhoto(t *testing.T, ctx *MahresourcesContext, name string, data []byte) *models.Resource {
	t.Helper()
	owner := &models.Group{Name: name + " owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatal(err)
	}
	res, err := ctx.AddResource(newBytesFile(data), name+".jpg", makeCreator(owner.ID, name))
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	return res
}

func loadPreview(t *testing.T, ctx *MahresourcesContext, id, w, h uint) *models.Preview {
	t.Helper()
	p, err := ctx.LoadOrCreateThumbnailForResource(id, w, h, context.Background())
	if err != nil || p == nil {
		t.Fatalf("preview %dx%d: %v, %v", w, h, p, err)
	}
	return p
}

func previewRows(t *testing.T, ctx *MahresourcesContext, id uint) []models.Preview {
	t.Helper()
	var rows []models.Preview
	if err := ctx.db.Where("resource_id = ?", id).Order("id").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

// oldPreview stores a preview row as the server wrote it before previews were
// turned: the stored pixels, resized, with no orientation recorded.
func oldPreview(t *testing.T, ctx *MahresourcesContext, res *models.Resource, file []byte, w, h int) *models.Preview {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(file))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := imaging.Encode(&buf, imaging.Resize(img, w, h, imaging.Lanczos), imaging.JPEG); err != nil {
		t.Fatal(err)
	}
	row := &models.Preview{ResourceId: &res.ID, Width: uint(w), Height: uint(h), ContentType: "image/jpeg", Data: buf.Bytes()}
	if err := ctx.db.Create(row).Error; err != nil {
		t.Fatal(err)
	}
	return row
}

func TestPreviewIsUpright(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_upright")
	for orientation := 0; orientation <= 8; orientation++ {
		t.Run(fmt.Sprint(orientation), func(t *testing.T) {
			res := addPhoto(t, ctx, fmt.Sprintf("photo%d", orientation), photoJPEG(t, 120, 160, orientation))
			wantW, wantH := uint(120), uint(160)
			if orientation >= 5 {
				wantW, wantH = 160, 120
			}
			if res.Width != wantW || res.Height != wantH {
				t.Errorf("resource is %dx%d, want the stored %dx%d", res.Width, res.Height, wantW, wantH)
			}
			for _, c := range []struct{ reqW, reqH, w, h uint }{
				{60, 0, 60, 80}, {0, 40, 30, 40}, {50, 50, 50, 50}, {0, 0, 120, 160},
				// The stored shape of 5 to 8, asked for by name: also the size the width-only
				// request would have if the tag were ignored.
				{80, 60, 80, 60}, {80, 0, 80, 107},
			} {
				first := loadPreview(t, ctx, res.ID, c.reqW, c.reqH)
				assertPicture(t, first.Data, int(c.w), int(c.h), uprightCorners)
				if again := loadPreview(t, ctx, res.ID, c.reqW, c.reqH); again.ID != first.ID {
					t.Errorf("%dx%d was made twice", c.reqW, c.reqH)
				}
			}
		})
	}
}

// Unknown stored dimensions: the shape comes from the decoded picture.
func TestPreviewIsUprightWithoutStoredDimensions(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_no_dims")
	res := addPhoto(t, ctx, "nodims", photoJPEG(t, 120, 160, 6))
	if err := ctx.db.Model(&models.Resource{}).Where("id = ?", res.ID).Updates(map[string]any{"width": 0, "height": 0}).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ reqW, reqH, w, h uint }{{60, 0, 60, 80}, {0, 40, 30, 40}, {0, 0, 120, 160}} {
		assertPicture(t, loadPreview(t, ctx, res.ID, c.reqW, c.reqH).Data, int(c.w), int(c.h), uprightCorners)
	}
}

func TestSidewaysCachedPreviewIsReplaced(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_stale")
	for orientation := 2; orientation <= 8; orientation++ {
		for _, c := range []struct {
			name               string
			w, h               int
			reqW, reqH         uint
			oldW, oldH         int
			uprightW, uprightH int
		}{
			{"square", 100, 100, 50, 0, 50, 50, 50, 50},
			{"both axes", 120, 160, 80, 60, 80, 60, 80, 60},
			{"width", 180, 240, 60, 0, 60, map[bool]int{false: 80, true: 45}[orientation >= 5], 60, 80},
		} {
			t.Run(fmt.Sprintf("%d %s", orientation, c.name), func(t *testing.T) {
				file := photoJPEG(t, c.w, c.h, orientation)
				res := addPhoto(t, ctx, fmt.Sprintf("stale%d%s", orientation, c.name), file)
				old := oldPreview(t, ctx, res, file, c.oldW, c.oldH)

				got := loadPreview(t, ctx, res.ID, c.reqW, c.reqH)
				assertPicture(t, got.Data, c.uprightW, c.uprightH, uprightCorners)
				rows := previewRows(t, ctx, res.ID)
				if len(rows) != 1 || rows[0].ID == old.ID {
					t.Errorf("rows after the repair: %d, want only the new one", len(rows))
				}
				if again := loadPreview(t, ctx, res.ID, c.reqW, c.reqH); again.ID != got.ID {
					t.Error("the new preview was not reused")
				}
			})
		}
	}
}

// An old preview of a picture that needs no turn is kept, and the file is opened
// for it once.
func TestOldUprightPreviewIsKept(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_keep")
	for orientation := 0; orientation <= 1; orientation++ {
		file := photoJPEG(t, 120, 160, orientation)
		res := addPhoto(t, ctx, fmt.Sprintf("keep%d", orientation), file)
		old := oldPreview(t, ctx, res, file, 60, 80)
		if got := loadPreview(t, ctx, res.ID, 60, 0); got.ID != old.ID {
			t.Errorf("orientation %d: the old preview was replaced", orientation)
		}
		if rows := previewRows(t, ctx, res.ID); len(rows) != 1 || rows[0].Orientation != 1 {
			t.Errorf("orientation %d: rows %d, orientation %d, want one marked 1", orientation, len(rows), rows[0].Orientation)
		}
	}
}

func TestCachedPreviewDoesNotNeedTheFile(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_no_file")
	photo := addPhoto(t, ctx, "gone", photoJPEG(t, 120, 160, 6))
	cached := loadPreview(t, ctx, photo.ID, 60, 0)

	oldFile := photoJPEG(t, 120, 160, 1)
	unchecked := addPhoto(t, ctx, "gone unchecked", oldFile)
	old := oldPreview(t, ctx, unchecked, oldFile, 60, 80)

	for _, res := range []*models.Resource{photo, unchecked} {
		if err := ctx.fs.Remove(res.GetCleanLocation()); err != nil {
			t.Fatal(err)
		}
	}
	if got := loadPreview(t, ctx, photo.ID, 60, 0); got.ID != cached.ID {
		t.Error("the cached preview was not served")
	}
	// A preview that cannot be checked is served, and stays unchecked.
	if got := loadPreview(t, ctx, unchecked.ID, 60, 0); got.ID != old.ID {
		t.Error("the unchecked preview was not served")
	}
	if rows := previewRows(t, ctx, unchecked.ID); rows[0].Orientation != 0 {
		t.Error("a preview was marked as checked without its file")
	}
}

func TestBrokenExifIsIgnored(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_broken")
	plain := photoJPEG(t, 120, 160, 0)
	for name, tiff := range map[string][]byte{
		"empty":                  {},
		"garbage":                []byte("not a tiff block"),
		"cut off":                {'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12},
		"out of range":           {'M', 'M', 0, 42, 0, 0, 0, 8, 0, 1, 0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, 9, 0, 0, 0, 0, 0, 0},
		"directory past the end": {'M', 'M', 0, 42, 0xFF, 0xFF, 0xFF, 0xFF},
		// Two empty directories, each naming the other as the next.
		"endless": {'M', 'M', 0, 42, 0, 0, 0, 8, 0, 0, 0, 0, 0, 14, 0, 0, 0, 0, 0, 8},
	} {
		t.Run(name, func(t *testing.T) {
			res := addPhoto(t, ctx, name, withExifSegment(plain, tiff))
			assertPicture(t, loadPreview(t, ctx, res.ID, 60, 0).Data, 60, 80, uprightCorners)
		})
	}
}

func TestCustomThumbnailIsUprightAndSurvives(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_custom")
	// The resource itself is a sideways photo, so a mix-up of the two sources shows.
	res := addPhoto(t, ctx, "custom", photoJPEG(t, 100, 100, 6))
	for orientation := 1; orientation <= 8; orientation++ {
		if err := ctx.SetCustomThumbnail(context.Background(), res.ID, bytes.NewReader(photoJPEG(t, 120, 160, orientation))); err != nil {
			t.Fatal(err)
		}
		for range 2 { // the second time from the cache
			assertPicture(t, loadPreview(t, ctx, res.ID, 60, 0).Data, 60, 80, uprightCorners)
			assertPicture(t, loadPreview(t, ctx, res.ID, 50, 50).Data, 50, 50, uprightCorners)
		}
		rows := previewRows(t, ctx, res.ID)
		if len(rows) != 3 || rows[0].Width != 0 || rows[0].Height != 0 {
			t.Fatalf("orientation %d: %d rows, want the 0x0 row and two sizes", orientation, len(rows))
		}
		assertPicture(t, rows[0].Data, 120, 160, uprightCorners)
	}
}

func TestVersionThumbnailIsUpright(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_version")
	res := addPhoto(t, ctx, "version", photoJPEG(t, 120, 160, 6))
	var version models.ResourceVersion
	if err := ctx.db.Where("resource_id = ?", res.ID).First(&version).Error; err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ reqW, reqH, w, h uint }{{60, 0, 60, 80}, {0, 40, 30, 40}, {50, 50, 50, 50}, {0, 0, 120, 160}} {
		data, err := ctx.LoadVersionThumbnail(version.ID, c.reqW, c.reqH, context.Background())
		if err != nil {
			t.Fatal(err)
		}
		assertPicture(t, data, int(c.w), int(c.h), uprightCorners)
	}
}

func storedFile(t *testing.T, ctx *MahresourcesContext, id uint) (*models.Resource, []byte) {
	t.Helper()
	res, err := ctx.GetResourceByID(id)
	if err != nil {
		t.Fatal(err)
	}
	f, err := ctx.fs.Open(res.GetCleanLocation())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(f); err != nil {
		t.Fatal(err)
	}
	return res, buf.Bytes()
}

// The new file has no tag, so its pixels must be what the user asked for: one
// quarter turn from the upright picture.
func TestRotateStartsFromTheUprightPicture(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_rotate")
	turned := [4]color.RGBA{cornerBlue, cornerRed, cornerYellow, cornerGreen}
	for orientation := 1; orientation <= 8; orientation++ {
		res := addPhoto(t, ctx, fmt.Sprintf("rotate%d", orientation), photoJPEG(t, 120, 160, orientation))
		loadPreview(t, ctx, res.ID, 80, 0)
		if err := ctx.RotateResource(context.Background(), res.ID, 90); err != nil {
			t.Fatal(err)
		}
		after, data := storedFile(t, ctx, res.ID)
		assertPicture(t, data, 160, 120, turned)
		if after.Width != 160 || after.Height != 120 {
			t.Errorf("orientation %d: resource is %dx%d, want 160x120", orientation, after.Width, after.Height)
		}
		assertPicture(t, loadPreview(t, ctx, res.ID, 80, 0).Data, 80, 60, turned)
	}
}

// The crop dialog measures in the browser's pixels, which are upright.
func TestCropMeasuresInTheUprightPicture(t *testing.T) {
	ctx := newThumbnailTestContext(t, "orientation_crop")
	for orientation := 1; orientation <= 8; orientation++ {
		res := addPhoto(t, ctx, fmt.Sprintf("crop%d", orientation), photoJPEG(t, 120, 160, orientation))
		// The lower right quarter, outside the stored bounds of 5 to 8.
		if err := ctx.CropResource(context.Background(), res.ID, 64, 88, 48, 64, ""); err != nil {
			t.Fatalf("orientation %d: %v", orientation, err)
		}
		_, data := storedFile(t, ctx, res.ID)
		assertPicture(t, data, 48, 64, [4]color.RGBA{cornerYellow, cornerYellow, cornerYellow, cornerYellow})
	}
}
