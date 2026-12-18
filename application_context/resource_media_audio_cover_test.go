package application_context

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/afero"

	"mahresources/idlock"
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
	return newAudioCoverContextFrom(t, func() *MahresourcesContext { return newThumbnailTestContext(t, name) })
}

func newAudioCoverContextFrom(t *testing.T, newCtx func() *MahresourcesContext) (*MahresourcesContext, string) {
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
	ctx := newCtx()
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
	ctx, _ := newAudioCoverContextFrom(t, func() *MahresourcesContext { return newThumbnailTestContextOnWALFile(t) })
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

// writeAudioWrapper installs an ffmpeg stand-in script and points the context at it.
func writeAudioWrapper(t *testing.T, ctx *MahresourcesContext, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx.Config.FfmpegPath = path
}

func TestAudioCover_LocalFileIsReadInPlace(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_inplace")
	dir := t.TempDir()
	argsLog := filepath.Join(t.TempDir(), "args.log")
	real, _ := exec.LookPath("ffmpeg")
	writeAudioWrapper(t, ctx, fmt.Sprintf("echo \"$@\" >> %q\nexec %q \"$@\"\n", argsLog, real))
	data, err := os.ReadFile(audioWithCoverFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tune.mp3"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	res := &models.Resource{Location: "/tune.mp3"}
	png, err := ctx.extractAudioCoverPNG(context.Background(), afero.NewBasePathFs(afero.NewOsFs(), dir), res)
	if err != nil || len(png) == 0 {
		t.Fatalf("extract: %d bytes, %v", len(png), err)
	}
	logged, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(logged), filepath.Join(dir, "tune.mp3")) || strings.Contains(string(logged), "audio-cover-") {
		t.Fatalf("ffmpeg should read the stored file in place, args: %s", logged)
	}
}

func TestAudioCover_OversizedOutputIsUnavailableNotNoCover(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_bigout")
	old := audioCoverMaxBytes
	audioCoverMaxBytes = 16
	t.Cleanup(func() { audioCoverMaxBytes = old })
	res := addAudioResource(t, ctx, audioWithCoverFixture, "bigout")

	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 48, 0, context.Background())
	if err != nil || p != nil {
		t.Fatalf("want no preview and no error, got %v, %v", p, err)
	}
	if n := nullPreviewRows(t, ctx, res.ID); n != 0 {
		t.Fatalf("an oversized cover must not be stored, got %d rows", n)
	}
	if kind, ok := ctx.audioCoverMisses.lookup(res.ID, res.Hash); !ok || kind != coverMissUnavailable {
		t.Fatalf("miss = %v/%v, want unavailable", kind, ok)
	}
}

func TestAudioCover_OversizedPixelsAreRefusedBeforeDecode(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_bigpix")
	old := audioCoverMaxPixels
	audioCoverMaxPixels = 100 // the fixture cover is 96x96
	t.Cleanup(func() { audioCoverMaxPixels = old })
	res := addAudioResource(t, ctx, audioWithCoverFixture, "bigpix")

	p, err := ctx.LoadOrCreateThumbnailForResource(res.ID, 48, 0, context.Background())
	if err != nil || p != nil {
		t.Fatalf("want no preview and no error, got %v, %v", p, err)
	}
	if n := nullPreviewRows(t, ctx, res.ID); n != 0 {
		t.Fatalf("a too-large cover must not be stored, got %d rows", n)
	}
}

func TestAudioCover_GlobalConcurrencyBoundHolds(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "audio_cover_bound")
	ctx.locks.VideoThumbnailGenerationLock = idlock.New[uint](2, nil)
	real, _ := exec.LookPath("ffmpeg")
	state := t.TempDir()
	// Each run registers itself, records how many are registered, lingers, then leaves.
	writeAudioWrapper(t, ctx, fmt.Sprintf(`mkdir -p %[1]q/run
touch %[1]q/run/$$
ls %[1]q/run | wc -l >> %[1]q/count.log
sleep 0.3
%[2]q "$@"
rc=$?
rm -f %[1]q/run/$$
exit $rc
`, state, real))

	var ids []uint
	for i := 0; i < 8; i++ {
		ids = append(ids, addAudioResource(t, ctx, audioWithCoverFixture, fmt.Sprintf("bound-%d", i), byte(i+1)).ID)
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id uint) {
			defer wg.Done()
			// The shared-cache test DB can refuse a concurrent save; only the
			// number of simultaneous ffmpeg runs is under test here.
			_, _ = ctx.LoadOrCreateThumbnailForResource(id, 48, 0, context.Background())
		}(id)
	}
	wg.Wait()

	raw, err := os.ReadFile(filepath.Join(state, "count.log"))
	if err != nil {
		t.Fatal(err)
	}
	peak := 0
	for _, f := range strings.Fields(string(raw)) {
		var n int
		fmt.Sscan(f, &n)
		if n > peak {
			peak = n
		}
	}
	if peak == 0 || peak > 2 {
		t.Fatalf("peak concurrent ffmpeg runs = %d, want 1..2", peak)
	}
}

// Every ffmpeg that reads a stored file names the protocols it may open, ahead of -i, so a
// crafted file that probes as a playlist cannot make ffmpeg fetch anything but local files.
func TestFfmpegReadsOfStoredFilesAreProtocolWhitelisted(t *testing.T) {
	ctx, _ := newAudioCoverContext(t, "ffmpeg_protocol_whitelist")
	real, _ := exec.LookPath("ffmpeg")
	argsLog := filepath.Join(t.TempDir(), "args.log")
	writeAudioWrapper(t, ctx, fmt.Sprintf("echo \"$@\" >> %q\nexec %q \"$@\"\n", argsLog, real))

	lastArgs := func(t *testing.T) string {
		t.Helper()
		data, err := os.ReadFile(argsLog)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(data)), "\n")
		return lines[len(lines)-1]
	}
	assertWhitelisted := func(t *testing.T, args string) {
		t.Helper()
		w := strings.Index(args, "-protocol_whitelist ")
		i := strings.Index(args, "-i ")
		if w < 0 || i < 0 || w > i {
			t.Fatalf("-protocol_whitelist must precede -i, args: %s", args)
		}
		if strings.Contains(args[w:], "http") || strings.Contains(args[w:], "tcp") {
			t.Fatalf("the whitelist admits a network protocol, args: %s", args)
		}
	}

	t.Run("audio cover from a stored file", func(t *testing.T) {
		dir := t.TempDir()
		data, err := os.ReadFile(audioWithCoverFixture)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "tune.mp3"), data, 0o644); err != nil {
			t.Fatal(err)
		}
		png, err := ctx.extractAudioCoverPNG(context.Background(), afero.NewBasePathFs(afero.NewOsFs(), dir), &models.Resource{Location: "/tune.mp3"})
		if err != nil || len(png) == 0 {
			t.Fatalf("extract: %d bytes, %v", len(png), err)
		}
		assertWhitelisted(t, lastArgs(t))
	})

	video, err := os.ReadFile("../e2e/test-assets/sample-video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	t.Run("video thumbnail from a file path", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "clip.mp4")
		if err := os.WriteFile(path, video, 0o644); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := ctx.createThumbFromVideoFileAtTime(context.Background(), path, &out, 0); err != nil || out.Len() == 0 {
			t.Fatalf("thumbnail: %d bytes, %v", out.Len(), err)
		}
		assertWhitelisted(t, lastArgs(t))
	})
	t.Run("video thumbnail from stdin", func(t *testing.T) {
		var out bytes.Buffer
		if err := ctx.createThumbFromVideoAtGivenTime(context.Background(), bytes.NewReader(video), &out, 0); err != nil || out.Len() == 0 {
			t.Fatalf("thumbnail: %d bytes, %v", out.Len(), err)
		}
		assertWhitelisted(t, lastArgs(t))
	})
}

// ffprobe opens the stored file too, so it takes the same whitelist: a file that probes as a
// playlist must not be able to name an http or tcp target.
func TestFfprobeReadsOfStoredFilesAreProtocolWhitelisted(t *testing.T) {
	realProbe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe not found in PATH")
	}
	ctx, _ := newAudioCoverContext(t, "ffprobe_protocol_whitelist")
	video, err := os.ReadFile("../e2e/test-assets/sample-video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	fs, err := ctx.GetFsForStorageLocation(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := afero.WriteFile(fs, "/probe-whitelist.mp4", video, 0o644); err != nil {
		t.Fatal(err)
	}
	row := &models.Resource{Name: "probe-whitelist.mp4", Location: "/probe-whitelist.mp4", ContentType: "video/mp4"}
	if err := ctx.db.Create(row).Error; err != nil {
		t.Fatal(err)
	}

	// ffprobePath() swaps "ffmpeg" for "ffprobe" in the configured path's base name.
	argsLog := filepath.Join(t.TempDir(), "args.log")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ffprobe"), []byte(fmt.Sprintf("#!/bin/sh\necho \"$@\" >> %q\nexec %q \"$@\"\n", argsLog, realProbe)), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx.Config.FfmpegPath = filepath.Join(dir, "ffmpeg")

	if _, err := ctx.ProbeMedia(context.Background(), row.ID); err != nil {
		t.Fatalf("probe: %v", err)
	}
	data, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	args := string(data)
	w := strings.Index(args, "-protocol_whitelist ")
	if w < 0 || !strings.Contains(args[w:], ffmpegLocalInputProtocols) {
		t.Fatalf("ffprobe ran without the local-input whitelist, args: %s", args)
	}
	if strings.Contains(args[w:], "http") || strings.Contains(args[w:], "tcp") {
		t.Fatalf("the whitelist admits a network protocol, args: %s", args)
	}
}
