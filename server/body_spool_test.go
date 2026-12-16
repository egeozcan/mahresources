package server

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testSpooler(t *testing.T, perRequestMem, totalMem, totalDisk int64) *bodySpooler {
	t.Helper()
	return &bodySpooler{perRequestMemory: perRequestMem, totalMemory: totalMem, totalDisk: totalDisk, dir: t.TempDir()}
}

func readAllSpooled(t *testing.T, s *spooledBody) string {
	t.Helper()
	b, err := io.ReadAll(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func spillFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "mahresources-body-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestSpoolerKeepsASmallBodyInMemory(t *testing.T) {
	sp := testSpooler(t, 1024, 4096, 1<<20)
	s, err := sp.spool(strings.NewReader("hello"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if s.file != nil || s.size != 5 || readAllSpooled(t, s) != "hello" {
		t.Fatalf("small body: file=%v size=%d", s.file, s.size)
	}
	if got := sp.memoryInUse(); got != 5 {
		t.Fatalf("memory in use %d, want 5", got)
	}
	_ = s.Close()
	if got := sp.memoryInUse(); got != 0 {
		t.Fatalf("memory in use after close %d, want 0", got)
	}
}

// Bodies held at once share one memory budget: once it is spent, the next
// body spills to disk instead of growing the heap.
func TestSpoolerSpillsWhenTheSharedMemoryBudgetIsSpent(t *testing.T) {
	sp := testSpooler(t, 1024, 1500, 1<<20)
	first, err := sp.spool(bytes.NewReader(bytes.Repeat([]byte("a"), 1000)), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := sp.spool(bytes.NewReader(bytes.Repeat([]byte("b"), 1000)), 0)
	if err != nil {
		t.Fatal(err)
	}
	if second.file == nil {
		t.Fatal("the second body stayed in memory past the shared budget")
	}
	if got := readAllSpooled(t, second); got != strings.Repeat("b", 1000) {
		t.Fatalf("spilled body read back wrong (%d bytes)", len(got))
	}
	if sp.memoryInUse() > 1500 {
		t.Fatalf("memory in use %d exceeds the budget", sp.memoryInUse())
	}
	_ = second.Close()
	if n := len(spillFiles(t, sp.dir)); n != 0 {
		t.Fatalf("%d spill files left after close", n)
	}
	if sp.diskInUse() != 0 {
		t.Fatalf("disk in use after close %d, want 0", sp.diskInUse())
	}
}

// Spilled bytes of all bodies held at once share a disk budget; a body that
// would pass it is refused as busy and leaves nothing behind.
func TestSpoolerRefusesPastTheSharedDiskBudget(t *testing.T) {
	sp := testSpooler(t, 100, 100, 1000)
	held, err := sp.spool(bytes.NewReader(bytes.Repeat([]byte("a"), 800)), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	_, err = sp.spool(bytes.NewReader(bytes.Repeat([]byte("b"), 800)), 0)
	if !errors.Is(err, errSpoolBusy) {
		t.Fatalf("spool past the disk budget = %v, want errSpoolBusy", err)
	}
	if n := len(spillFiles(t, sp.dir)); n != 1 {
		t.Fatalf("%d spill files, want only the held one", n)
	}
	if sp.diskInUse() != 800 {
		t.Fatalf("disk in use %d, want 800 (the held body only)", sp.diskInUse())
	}
}

// A request with no limit of its own is capped per request.
func TestSpoolerRefusesABodyPastTheRequestCap(t *testing.T) {
	sp := testSpooler(t, 100, 1000, 1<<20)
	_, err := sp.spool(bytes.NewReader(bytes.Repeat([]byte("a"), 501)), 500)
	if !errors.Is(err, errSpoolTooLarge) {
		t.Fatalf("spool past the request cap = %v, want errSpoolTooLarge", err)
	}
	if sp.memoryInUse() != 0 || sp.diskInUse() != 0 || len(spillFiles(t, sp.dir)) != 0 {
		t.Fatalf("a refused body left mem=%d disk=%d files=%d", sp.memoryInUse(), sp.diskInUse(), len(spillFiles(t, sp.dir)))
	}
	s, err := sp.spool(bytes.NewReader(bytes.Repeat([]byte("a"), 500)), 500)
	if err != nil {
		t.Fatalf("a body exactly at the cap: %v", err)
	}
	_ = s.Close()
}

// A read error from the client releases everything.
func TestSpoolerReleasesOnReadError(t *testing.T) {
	sp := testSpooler(t, 100, 1000, 1<<20)
	boom := errors.New("boom")
	_, err := sp.spool(io.MultiReader(bytes.NewReader(bytes.Repeat([]byte("a"), 300)), errReader{boom}), 0)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if sp.memoryInUse() != 0 || sp.diskInUse() != 0 || len(spillFiles(t, sp.dir)) != 0 {
		t.Fatalf("a failed body left mem=%d disk=%d files=%d", sp.memoryInUse(), sp.diskInUse(), len(spillFiles(t, sp.dir)))
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// Plugin endpoints read at most 1 MiB, so their spool is capped there and stays
// in memory; the batch block render has no limit of its own.
func TestPluginRoutesHaveABodyLimit(t *testing.T) {
	if got := routeBodyLimit("/v1/plugins/someplugin/api/upload"); got != pluginBodyLimit {
		t.Fatalf("plugin api limit = %d, want %d", got, pluginBodyLimit)
	}
	if got := routeBodyLimit("/v1/plugins/block/render-batch"); got != 0 {
		t.Fatalf("render-batch limit = %d, want none", got)
	}
}

var _ = os.Remove
