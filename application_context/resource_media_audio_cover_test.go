package application_context

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mahresources/models"
	"mahresources/models/query_models"
)

const (
	audioWithCoverFixture    = "../e2e/test-assets/sample-audio-cover.mp3"
	audioWithoutCoverFixture = "../e2e/test-assets/sample-audio-nocover.mp3"
	oggWithoutCoverFixture   = "../e2e/test-assets/sample-audio-nocover.ogg"
)

// newAudioCoverContext is a thumbnail test context wired to the real ffmpeg, or a skip.
// The ffmpeg it runs is a wrapper that appends a line to the returned log per
// invocation, so a test can count how often the extraction ran.
func newAudioCoverContext(t *testing.T, name string) (*MahresourcesContext, string) {
	t.Helper()
	real, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH, skipping audio cover test")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "invocations.log")
	wrapper := filepath.Join(dir, "ffmpeg")
	script := fmt.Sprintf("#!/bin/sh\necho run >> %q\nexec %q \"$@\"\n", logPath, real)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx := newThumbnailTestContext(t, name)
	ctx.Config.FfmpegPath = wrapper
	ctx.Config.VideoThumbnailTimeout = 20 * time.Second
	ctx.Config.VideoThumbnailLockTimeout = 30 * time.Second
	return ctx, logPath
}

func ffmpegRuns(t *testing.T, logPath string) int {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Fields(string(data)))
}

func addAudioResource(t *testing.T, ctx *MahresourcesContext, fixture string, name string, extra ...byte) *models.Resource {
	t.Helper()
	data, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, extra...)
	owner := &models.Group{Name: name + "-owner"}
	if err := ctx.db.Create(owner).Error; err != nil {
		t.Fatalf("create owner: %v", err)
	}
	res, err := ctx.AddResource(newBytesFile(data), name+filepath.Ext(fixture), &query_models.ResourceCreator{
		ResourceQueryBase: query_models.ResourceQueryBase{Name: name, OwnerId: owner.ID},
	})
	if err != nil {
		t.Fatalf("AddResource: %v", err)
	}
	return res
}

func nullPreviewRows(t *testing.T, ctx *MahresourcesContext, id uint) int64 {
	t.Helper()
	var n int64
	if err := ctx.db.Model(&models.Preview{}).Where("resource_id = ? AND width = 0 AND height = 0", id).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAudioCover_ExtractsEmbeddedCoverAndStoresCanonicalRow(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_extract")
	res := addAudioResource(t, ctx, audioWithCoverFixture, "tune")

	preview, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 48, 0, context.Background())
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if preview == nil {
		t.Fatal("expected a preview for an MP3 with embedded cover art, got nil")
	}
	if w, _ := decodeJPEGOrFail(t, preview.Data); w == 0 || w > 48 {
		t.Fatalf("preview width = %d, want 1..48", w)
	}

	var null models.Preview
	if err := ctx.db.Where("resource_id = ? AND width = 0 AND height = 0", res.ID).First(&null).Error; err != nil {
		t.Fatalf("expected the canonical (0,0) row: %v", err)
	}
	if null.ContentType != "image/jpeg" {
		t.Fatalf("canonical row content type = %q, want image/jpeg", null.ContentType)
	}
	if w, h := decodeJPEGOrFail(t, null.Data); w != 96 || h != 96 {
		t.Fatalf("canonical row is %dx%d, want the embedded 96x96 cover", w, h)
	}

	// A different size now resizes from the canonical row.
	other, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 32, 0, context.Background())
	if err != nil || other == nil {
		t.Fatalf("second size: %v, %v", other, err)
	}
}

func TestAudioCover_CoverlessFileCreatesNoRowAndIsNegativeCached(t *testing.T) {
	for _, fixture := range []string{audioWithoutCoverFixture, oggWithoutCoverFixture} {
		t.Run(filepath.Base(fixture), func(t *testing.T) {
			ctx, logPath := newAudioCoverContext(t, "audio_cover_none_"+filepath.Ext(fixture))
			clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
			ctx.audioCoverMisses.now = func() time.Time { return clock }
			res := addAudioResource(t, ctx, fixture, "coverless")

			for i := 0; i < 2; i++ {
				preview, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background())
				if err != nil || preview != nil {
					t.Fatalf("attempt %d: preview=%v err=%v, want nil, nil", i, preview, err)
				}
			}
			if n := nullPreviewRows(t, ctx, res.ID); n != 0 {
				t.Fatalf("a coverless file left %d (0,0) rows; the answer must live in memory only", n)
			}
			var total int64
			ctx.db.Model(&models.Preview{}).Where("resource_id = ?", res.ID).Count(&total)
			if total != 0 {
				t.Fatalf("a coverless file left %d preview rows", total)
			}
			if got := ffmpegRuns(t, logPath); got != 1 {
				t.Fatalf("ffmpeg ran %d times for two previews inside the TTL, want 1", got)
			}

			// Past the 24 h "no cover" TTL it runs again, and is cached again.
			clock = clock.Add(24*time.Hour + time.Minute)
			if p, _ := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background()); p != nil {
				t.Fatal("expected still no preview")
			}
			if got := ffmpegRuns(t, logPath); got != 2 {
				t.Fatalf("ffmpeg ran %d times after the TTL, want 2", got)
			}
		})
	}
}

func TestAudioCover_UnavailableFfmpegIsCachedForTenMinutes(t *testing.T) {
	ctx, logPath := newAudioCoverContext(t, "audio_cover_unavailable")
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	ctx.audioCoverMisses.now = func() time.Time { return clock }
	res := addAudioResource(t, ctx, audioWithCoverFixture, "no-ffmpeg")

	// A generation error: the binary exits non-zero only for ffmpeg-level failures,
	// but a missing binary is an "unavailable" outcome, not "no cover".
	good := ctx.Config.FfmpegPath
	ctx.Config.FfmpegPath = filepath.Join(t.TempDir(), "missing-ffmpeg")
	if p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background()); err != nil || p != nil {
		t.Fatalf("preview=%v err=%v, want nil, nil", p, err)
	}
	ctx.Config.FfmpegPath = good

	// Inside 10 minutes the miss still answers, without running the real binary.
	clock = clock.Add(9 * time.Minute)
	if p, _ := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background()); p != nil {
		t.Fatal("expected the unavailable answer to be cached")
	}
	if got := ffmpegRuns(t, logPath); got != 0 {
		t.Fatalf("ffmpeg ran %d times inside the unavailable TTL, want 0", got)
	}

	// After it the file is retried, and now succeeds.
	clock = clock.Add(2 * time.Minute)
	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background())
	if err != nil || p == nil {
		t.Fatalf("preview=%v err=%v, want a cover after the TTL", p, err)
	}
}

func TestAudioCover_ChangedContentIsNotShadowedByAStaleMiss(t *testing.T) {
	cache := newAudioCoverMissCache(8)
	cache.add(1, "hash-a", coverMissNone)
	if !cache.has(1, "hash-a") {
		t.Fatal("expected a hit for the same resource and hash")
	}
	if cache.has(1, "hash-b") {
		t.Fatal("a new file hash must not inherit the old file's miss")
	}
}

func TestAudioCover_MissCacheIsBoundedOldestFirst(t *testing.T) {
	cache := newAudioCoverMissCache(3)
	for i := uint(1); i <= 5; i++ {
		cache.add(i, "h", coverMissNone)
	}
	if cache.has(1, "h") || cache.has(2, "h") {
		t.Fatal("the two oldest entries should have been evicted")
	}
	for _, id := range []uint{3, 4, 5} {
		if !cache.has(id, "h") {
			t.Fatalf("entry %d should have survived", id)
		}
	}
	if got := cache.len(); got != 3 {
		t.Fatalf("len = %d, want 3", got)
	}
}

func TestAudioCover_TwentyConcurrentPreviewsAllComplete(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_concurrent")
	ids := make([]uint, 0, 20)
	for i := 0; i < 20; i++ {
		fixture := audioWithCoverFixture
		if i%2 == 1 {
			fixture = audioWithoutCoverFixture
		}
		// A trailing byte keeps each file's hash unique so none is deduplicated.
		res := addAudioResource(t, ctx, fixture, fmt.Sprintf("many-%d", i), byte(i+1))
		ids = append(ids, res.ID)
	}

	var wg sync.WaitGroup
	type outcome struct {
		cover bool
		err   error
	}
	results := make([]outcome, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id uint) {
			defer wg.Done()
			p, err := ctx.LoadOrCreateThumbnailForResource(id, 600, 0, context.Background())
			results[i] = outcome{cover: p != nil, err: err}
		}(i, id)
	}
	wg.Wait()

	for i, r := range results {
		if r.err != nil {
			t.Fatalf("preview %d failed: %v", i, r.err)
		}
		if want := i%2 == 0; r.cover != want {
			t.Fatalf("preview %d: cover=%v, want %v", i, r.cover, want)
		}
	}
}

func TestAudioCover_ThumbnailUnavailableTellsNoPictureFromAFailure(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_reason")
	coverless := addAudioResource(t, ctx, audioWithoutCoverFixture, "reason-none")
	if p, err := ctx.LoadOrCreateThumbnailForResource(coverless.ID, 600, 0, context.Background()); p != nil || err != nil {
		t.Fatalf("coverless: %v, %v", p, err)
	}
	if ctx.ThumbnailUnavailable(coverless.ID, coverless.Hash) {
		t.Error("a coverless file has no picture; it is not unavailable")
	}

	good := ctx.Config.FfmpegPath
	ctx.Config.FfmpegPath = filepath.Join(t.TempDir(), "missing-ffmpeg")
	broken := addAudioResource(t, ctx, audioWithCoverFixture, "reason-unavailable")
	if p, err := ctx.LoadOrCreateThumbnailForResource(broken.ID, 600, 0, context.Background()); p != nil || err != nil {
		t.Fatalf("no ffmpeg: %v, %v", p, err)
	}
	ctx.Config.FfmpegPath = good
	if !ctx.ThumbnailUnavailable(broken.ID, broken.Hash) {
		t.Error("a missing ffmpeg should be reported as unavailable")
	}
	if ctx.ThumbnailUnavailable(broken.ID, "another-hash") {
		t.Error("a different file hash must not inherit the miss")
	}
}

func TestAudioCover_MissCacheKeepsItsKindAndTTL(t *testing.T) {
	cache := newAudioCoverMissCache(8)
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	cache.now = func() time.Time { return clock }
	cache.add(1, "h", coverMissUnavailable)
	cache.add(2, "h", coverMissNone)
	if k, ok := cache.lookup(1, "h"); !ok || k != coverMissUnavailable {
		t.Fatalf("lookup(1) = %v, %v", k, ok)
	}
	clock = clock.Add(11 * time.Minute)
	if cache.has(1, "h") {
		t.Error("an unavailable miss should expire after 10 minutes")
	}
	if k, ok := cache.lookup(2, "h"); !ok || k != coverMissNone {
		t.Errorf("a no-picture miss should outlive 11 minutes: %v, %v", k, ok)
	}
	// Re-adding with another kind replaces both kind and expiry.
	cache.add(2, "h", coverMissUnavailable)
	if k, _ := cache.lookup(2, "h"); k != coverMissUnavailable {
		t.Errorf("kind after re-add = %v", k)
	}
}

// A transient failure on a video (here: ffmpeg outlives the run timeout) must not pin the placeholder:
// the next request runs ffmpeg again and gets the frame. A definitive rejection of the file stays cached
// (api_tests TestPreviewFallbackNoneSaysUnavailableForAVideoFFmpegFailsOn).
func TestVideoThumbnail_TransientFailureIsNotCached(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "video_thumb_transient")
	res := addAudioResource(t, ctx, "../e2e/test-assets/sample-video.mp4", "transient-video")

	good := ctx.Config.FfmpegPath
	broken := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(broken, []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx.Config.FfmpegPath = broken
	ctx.Config.VideoThumbnailTimeout = 300 * time.Millisecond
	if p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background()); p != nil || err == nil {
		t.Fatalf("preview=%v err=%v, want nil and an error from the timed-out ffmpeg", p, err)
	}
	ctx.Config.VideoThumbnailTimeout = 20 * time.Second
	if ctx.audioCoverMisses.has(res.ID, res.Hash) {
		t.Fatal("a transient video failure was remembered in the shared miss cache")
	}

	ctx.Config.FfmpegPath = good
	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 600, 0, context.Background())
	if err != nil || p == nil {
		t.Fatalf("preview=%v err=%v, want a thumbnail on the retry", p, err)
	}
}
