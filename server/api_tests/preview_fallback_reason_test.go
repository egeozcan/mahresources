package api_tests

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mahresources/application_context"
)

// /v1/resource/preview?fallback=none answers 404 with a JSON body that says why,
// so the viewer can tell "this file has no picture" from "try again later":
// {"reason":"no-picture"} (ffmpeg ran and found nothing) or
// {"reason":"unavailable"} (ffmpeg missing, timed out or failed).

const (
	coverlessMP3 = "../../e2e/test-assets/sample-audio-nocover.mp3"
)

// ffmpegWrapper installs a script as the configured ffmpeg that logs each run to
// the returned file and then execs body ("exec real-ffmpeg \"$@\"", or a sleep).
func ffmpegWrapper(t *testing.T, body string) (path, runLog string) {
	t.Helper()
	dir := t.TempDir()
	runLog = filepath.Join(dir, "runs.log")
	path = filepath.Join(dir, "ffmpeg")
	script := fmt.Sprintf("#!/bin/sh\necho run >> %q\n%s\n", runLog, body)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, runLog
}

func realFFmpeg(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found in PATH")
	}
	return p
}

func ffmpegRuns(t *testing.T, runLog string) int {
	t.Helper()
	data, err := os.ReadFile(runLog)
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(strings.Fields(string(data)))
}

func envWithFFmpeg(t *testing.T, ffmpeg string, timeout time.Duration) *TestContext {
	t.Helper()
	return setupTestEnvWithConfig(t, func(c *application_context.MahresourcesConfig) {
		c.FfmpegPath = ffmpeg
		c.VideoThumbnailTimeout = timeout
		c.VideoThumbnailLockTimeout = 30 * time.Second
	})
}

func previewNone(t *testing.T, tc *TestContext, id uint) (status int, reason string, header http.Header) {
	t.Helper()
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/preview?id=%d&width=600&fallback=none", id), nil)
	if rr.Code != http.StatusNotFound {
		return rr.Code, "", rr.Header()
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatalf("the 404 body is not JSON: %q (%v)", rr.Body.String(), err)
	}
	return rr.Code, body.Reason, rr.Header()
}

func requireNoPreview(t *testing.T, tc *TestContext, id uint, wantReason string) {
	t.Helper()
	status, reason, h := previewNone(t, tc, id)
	if status != http.StatusNotFound || reason != wantReason {
		t.Fatalf("status %d reason %q, want 404 %q", status, reason, wantReason)
	}
	if got := h.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := h.Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", got)
	}
	if h.Get("Etag") != "" {
		t.Errorf("a 404 must not carry an ETag, got %q", h.Get("Etag"))
	}
}

func TestPreviewFallbackNoneSaysNoPictureForACoverlessAudioFile(t *testing.T) {
	ffmpeg, runLog := ffmpegWrapper(t, fmt.Sprintf("exec %q \"$@\"", realFFmpeg(t)))
	tc := envWithFFmpeg(t, ffmpeg, 20*time.Second)
	data, err := os.ReadFile(coverlessMP3)
	if err != nil {
		t.Fatal(err)
	}
	res := displayResource(t, tc, "coverless.mp3", "audio/mpeg", data, nil)

	requireNoPreview(t, tc, res.ID, "no-picture")
	runs := ffmpegRuns(t, runLog)
	if runs == 0 {
		t.Fatal("ffmpeg never ran")
	}
	requireNoPreview(t, tc, res.ID, "no-picture")
	if got := ffmpegRuns(t, runLog); got != runs {
		t.Errorf("the negative cache should answer the second request: ffmpeg ran %d times, then %d", runs, got)
	}
}

func TestPreviewFallbackNoneSaysUnavailableWithoutFFmpeg(t *testing.T) {
	tc := envWithFFmpeg(t, filepath.Join(t.TempDir(), "no-such-ffmpeg"), 20*time.Second)
	data, err := os.ReadFile(coverlessMP3)
	if err != nil {
		t.Fatal(err)
	}
	res := displayResource(t, tc, "no-ffmpeg.mp3", "audio/mpeg", data, nil)
	requireNoPreview(t, tc, res.ID, "unavailable")
	// Remembered for ten minutes as unavailable, not as "no picture".
	requireNoPreview(t, tc, res.ID, "unavailable")
}

func TestPreviewFallbackNoneSaysUnavailableOnATimeout(t *testing.T) {
	ffmpeg, runLog := ffmpegWrapper(t, "exec sleep 30")
	tc := envWithFFmpeg(t, ffmpeg, 300*time.Millisecond)
	data, err := os.ReadFile(coverlessMP3)
	if err != nil {
		t.Fatal(err)
	}
	res := displayResource(t, tc, "slow.mp3", "audio/mpeg", data, nil)
	requireNoPreview(t, tc, res.ID, "unavailable")
	runs := ffmpegRuns(t, runLog)
	requireNoPreview(t, tc, res.ID, "unavailable")
	if got := ffmpegRuns(t, runLog); got != runs {
		t.Errorf("the timeout is remembered: ffmpeg ran %d times, then %d", runs, got)
	}
}

// A file labelled video/* that only has audio is a file with no picture, not a
// broken one, and ffmpeg does not run again for it.
func TestPreviewFallbackNoneSaysNoPictureForAnAudioOnlyVideo(t *testing.T) {
	real := realFFmpeg(t)
	ffmpeg, runLog := ffmpegWrapper(t, fmt.Sprintf("exec %q \"$@\"", real))
	tc := envWithFFmpeg(t, ffmpeg, 20*time.Second)

	webm := filepath.Join(t.TempDir(), "audio.webm")
	out, err := exec.Command(real, "-v", "error", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", "-c:a", "libopus", webm).CombinedOutput()
	if err != nil {
		t.Skipf("this ffmpeg cannot write an Opus WebM: %v: %s", err, out)
	}
	data, err := os.ReadFile(webm)
	if err != nil {
		t.Fatal(err)
	}
	res := displayResource(t, tc, "audio-only.webm", "video/webm", data, nil)

	requireNoPreview(t, tc, res.ID, "no-picture")
	runs := ffmpegRuns(t, runLog)
	if runs == 0 {
		t.Fatal("ffmpeg never ran")
	}
	requireNoPreview(t, tc, res.ID, "no-picture")
	if got := ffmpegRuns(t, runLog); got != runs {
		t.Errorf("an audio-only video re-ran ffmpeg: %d runs, then %d", runs, got)
	}
}

// A video ffmpeg cannot read is "unavailable" (it may be a transient failure),
// remembered for ten minutes so the same file does not run ffmpeg per view.
func TestPreviewFallbackNoneSaysUnavailableForAVideoFFmpegFailsOn(t *testing.T) {
	ffmpeg, runLog := ffmpegWrapper(t, fmt.Sprintf("exec %q \"$@\"", realFFmpeg(t)))
	tc := envWithFFmpeg(t, ffmpeg, 20*time.Second)
	res := displayResource(t, tc, "garbage.mp4", "video/mp4", []byte("definitely not a video container"), nil)

	requireNoPreview(t, tc, res.ID, "unavailable")
	runs := ffmpegRuns(t, runLog)
	requireNoPreview(t, tc, res.ID, "unavailable")
	if got := ffmpegRuns(t, runLog); got != runs {
		t.Errorf("a failed video re-ran ffmpeg: %d runs, then %d", runs, got)
	}
}

// Without the flag the answer is unchanged: the placeholder redirect.
func TestPreviewWithoutFallbackNoneStillRedirects(t *testing.T) {
	tc := envWithFFmpeg(t, filepath.Join(t.TempDir(), "no-such-ffmpeg"), 20*time.Second)
	data, _ := os.ReadFile(coverlessMP3)
	res := displayResource(t, tc, "plain.mp3", "audio/mpeg", data, nil)
	rr := displayGet(tc, fmt.Sprintf("/v1/resource/preview?id=%d&width=600", res.ID), nil)
	if rr.Code != http.StatusTemporaryRedirect {
		t.Fatalf("status %d, want the placeholder redirect", rr.Code)
	}
}
