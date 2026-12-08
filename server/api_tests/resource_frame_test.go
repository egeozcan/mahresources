package api_tests

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"mime/multipart"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"mahresources/models"
)

// seedFrameVideo creates a video Resource row with tags, groups and a category.
// Saving a frame never reads the video's bytes, so no file is written.
func seedFrameVideo(t *testing.T, tc *TestContext, name string) *models.Resource {
	t.Helper()
	owner := tc.CreateDummyGroup("frame-owner-" + t.Name())
	extra := tc.CreateDummyGroup("frame-extra-" + t.Name())
	tag := &models.Tag{Name: "frame-tag-" + t.Name()}
	require.NoError(t, tc.DB.Create(tag).Error)
	category := &models.ResourceCategory{Name: "frame-cat-" + t.Name()}
	require.NoError(t, tc.DB.Create(category).Error)

	video := &models.Resource{
		Name:               name,
		Hash:               "f1a3e0000000000000000000000000000000" + fmt.Sprint(len(t.Name())),
		HashType:           "SHA1",
		Location:           "/resources/fr/am/e0/" + name,
		ContentType:        "video/mp4",
		OwnerId:            &owner.ID,
		ResourceCategoryId: category.ID,
	}
	require.NoError(t, tc.DB.Create(video).Error)
	require.NoError(t, tc.DB.Model(video).Association("Tags").Append(tag))
	require.NoError(t, tc.DB.Model(video).Association("Groups").Append(extra))
	return video
}

// pngHeader is a PNG signature and IHDR claiming the given size, with no pixel
// data: enough for image.DecodeConfig, which is all the size cap reads.
func pngHeader(w, h uint32) []byte {
	ihdr := []byte{0, 0, 0, 0, 0, 0, 0, 0, 8, 6, 0, 0, 0}
	binary.BigEndian.PutUint32(ihdr[0:4], w)
	binary.BigEndian.PutUint32(ihdr[4:8], h)
	chunk := append([]byte("IHDR"), ihdr...)
	out := append([]byte("\x89PNG\r\n\x1a\n"), 0, 0, 0, 13)
	out = append(out, chunk...)
	crc := make([]byte, 4)
	binary.BigEndian.PutUint32(crc, crc32.ChecksumIEEE(chunk))
	return append(out, crc...)
}

type frameResult struct {
	code int
	body []byte
}

func postFrame(tc *TestContext, id uint, time string, frame []byte, headers map[string]string) frameResult {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("id", fmt.Sprint(id))
	if time != "" {
		_ = w.WriteField("time", time)
	}
	if frame != nil {
		part, _ := w.CreateFormFile("frame", "frame.png")
		_, _ = part.Write(frame)
	}
	_ = w.Close()
	h := map[string]string{"Content-Type": w.FormDataContentType(), "Accept": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	rr := doReq(tc, http.MethodPost, "/v1/resources/frame", h, nil, &buf)
	return frameResult{code: rr.Code, body: rr.Body.Bytes()}
}

func frameID(t *testing.T, res frameResult) uint {
	t.Helper()
	require.Equal(t, http.StatusOK, res.code, string(res.body))
	var body struct {
		Ok bool `json:"ok"`
		ID uint `json:"id"`
	}
	require.NoError(t, json.Unmarshal(res.body, &body))
	require.True(t, body.Ok)
	require.NotZero(t, body.ID)
	return body.ID
}

func TestSaveVideoFrame_CreatesImageResourceThatInheritsTheVideo(t *testing.T) {
	tc := SetupTestEnv(t)
	video := seedFrameVideo(t, tc, "holiday.mp4")

	id := frameID(t, postFrame(tc, video.ID, "83.4567", createTestPNG(t, 64, 36), nil))

	var created models.Resource
	require.NoError(t, tc.DB.Preload("Tags").Preload("Groups").First(&created, id).Error)
	assert.Equal(t, "image/png", created.ContentType)
	assert.Equal(t, uint(64), created.Width)
	assert.Equal(t, uint(36), created.Height)
	assert.Equal(t, "holiday (frame 1:23.457)", created.Name)
	assert.Equal(t, "holiday-frame-1m23.457s.png", created.OriginalName)
	assert.Contains(t, created.Description, "Frame at 1:23.457 of holiday.mp4 (#")
	require.NotNil(t, created.OwnerId)
	assert.Equal(t, *video.OwnerId, *created.OwnerId)
	assert.Equal(t, video.ResourceCategoryId, created.ResourceCategoryId)
	require.Len(t, created.Tags, 1)
	assert.Equal(t, "frame-tag-"+t.Name(), created.Tags[0].Name)
	require.Len(t, created.Groups, 1)
	assert.Equal(t, "frame-extra-"+t.Name(), created.Groups[0].Name)

	var versions int64
	require.NoError(t, tc.DB.Model(&models.ResourceVersion{}).Where("resource_id = ?", video.ID).Count(&versions).Error)
	assert.Zero(t, versions, "the video must not be versioned")
}

func TestSaveVideoFrame_HourLongTimestamps(t *testing.T) {
	tc := SetupTestEnv(t)
	video := seedFrameVideo(t, tc, "lecture.webm")

	id := frameID(t, postFrame(tc, video.ID, "3723.04", createTestPNG(t, 8, 8), nil))

	var created models.Resource
	require.NoError(t, tc.DB.First(&created, id).Error)
	assert.Equal(t, "lecture (frame 1:02:03.040)", created.Name)
	assert.Equal(t, "lecture-frame-1h02m03.040s.png", created.OriginalName)
}

func TestSaveVideoFrame_DuplicateFrameNamesTheExistingResource(t *testing.T) {
	tc := SetupTestEnv(t)
	video := seedFrameVideo(t, tc, "dup.mp4")
	frame := createTestPNG(t, 20, 20)

	first := frameID(t, postFrame(tc, video.ID, "1", frame, nil))
	res := postFrame(tc, video.ID, "1", frame, nil)
	require.Equal(t, http.StatusConflict, res.code, string(res.body))
	var body struct {
		Error      string `json:"error"`
		ExistingID uint   `json:"existingId"`
	}
	require.NoError(t, json.Unmarshal(res.body, &body))
	assert.Equal(t, first, body.ExistingID)
	assert.Contains(t, body.Error, "already exists")
}

func TestSaveVideoFrame_Rejections(t *testing.T) {
	tc := SetupTestEnv(t)
	video := seedFrameVideo(t, tc, "reject.mp4")
	image := &models.Resource{Name: "still.png", Location: "/x/still.png", ContentType: "image/png", Hash: "f1a3e-still"}
	require.NoError(t, tc.DB.Create(image).Error)
	png := createTestPNG(t, 10, 10)

	cases := []struct {
		name string
		res  frameResult
		code int
	}{
		{"not a video", postFrame(tc, image.ID, "1", png, nil), http.StatusBadRequest},
		{"missing frame", postFrame(tc, video.ID, "1", nil, nil), http.StatusBadRequest},
		{"frame is not an image", postFrame(tc, video.ID, "1", []byte("hello, not a png"), nil), http.StatusBadRequest},
		{"negative time", postFrame(tc, video.ID, "-1", png, nil), http.StatusBadRequest},
		{"time is not a number", postFrame(tc, video.ID, "NaN", png, nil), http.StatusBadRequest},
		{"unknown video", postFrame(tc, 9999999, "1", png, nil), http.StatusNotFound},
		{"too many pixels", postFrame(tc, video.ID, "1", pngHeader(20000, 20000), nil), http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.code, c.res.code, string(c.res.body))
		})
	}

	huge := postFrame(tc, video.ID, "1", pngHeader(20000, 20000), nil)
	assert.Contains(t, string(huge.body), "pixels", "the size cap, not the format check, must refuse it")

	var count int64
	require.NoError(t, tc.DB.Model(&models.Resource{}).Where("name LIKE ?", "%(frame %").Count(&count).Error)
	assert.Zero(t, count, "no rejected request may create a resource")
}

func TestSaveVideoFrame_ScopeAndRole(t *testing.T) {
	tc := setupAuthEnv(t)
	f := buildScopingFixture(t, tc)
	for _, id := range []uint{f.rInID, f.rOutID} {
		require.NoError(t, tc.DB.Model(&models.Resource{ID: id}).Update("content_type", "video/mp4").Error)
	}
	require.NoError(t, tc.DB.Model(&models.Resource{ID: f.rInID}).Association("Groups").
		Append([]*models.Group{{ID: f.childID}, {ID: f.outsideID}}))
	scoped := map[string]string{"Authorization": f.bearer}

	// Outside the subtree: not found, nothing created.
	res := postFrame(tc, f.rOutID, "1", createTestPNG(t, 12, 12), scoped)
	require.Equal(t, http.StatusNotFound, res.code, string(res.body))

	// Inside: the frame keeps only the groups the caller can see.
	id := frameID(t, postFrame(tc, f.rInID, "1", createTestPNG(t, 13, 13), scoped))
	var created models.Resource
	require.NoError(t, tc.DB.Preload("Groups").First(&created, id).Error)
	require.NotNil(t, created.OwnerId)
	assert.Equal(t, f.childID, *created.OwnerId)
	require.Len(t, created.Groups, 1)
	assert.Equal(t, f.childID, created.Groups[0].ID)

	// A guest cannot save frames.
	guest := map[string]string{"Authorization": roleBearer(t, tc, models.RoleGuest)}
	res = postFrame(tc, f.rInID, "2", createTestPNG(t, 14, 14), guest)
	require.Equal(t, http.StatusForbidden, res.code, string(res.body))
}
