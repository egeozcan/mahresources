package server

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync/atomic"
)

// Bounds on the request bodies the account recheck reads ahead of their
// handler (withAccountRecheckAfterBody). Every one of these bodies comes from an
// authenticated account; the bounds keep a burst of them, or one very large
// one, from exhausting memory or the temporary directory.
const (
	// spoolPerRequestMemory is the most of one body held in memory. A larger
	// body spills to a temporary file.
	spoolPerRequestMemory = 8 << 20
	// spoolTotalMemory is the most memory all bodies held at once may use. A
	// body that arrives when it is spent spills to disk.
	spoolTotalMemory = 64 << 20
	// spoolTotalDisk is the most temporary-file space all spilled bodies held
	// at once may use. A body that would pass it is answered 503.
	spoolTotalDisk = 1 << 30
	// spoolRequestMax caps one body on a route that has no limit of its own
	// (routeBodyLimit); a larger one is answered 413. The large-upload routes
	// stream instead (streamingRecheckRoutes) and are not capped here.
	spoolRequestMax = 64 << 20
)

// errSpoolBusy refuses a body because the bodies already held use the whole
// temporary-file budget. It is answered 503 with Retry-After.
var errSpoolBusy = errors.New("the server is holding too many request bodies; try again")

// errSpoolTooLarge refuses a body past spoolRequestMax. It is answered 413.
var errSpoolTooLarge = errors.New("request body too large")

// requestBodySpooler holds the bodies of every request served. Spilled bodies
// go to the operating system's temporary directory (TMPDIR on Unix).
var requestBodySpooler = &bodySpooler{
	perRequestMemory: spoolPerRequestMemory,
	totalMemory:      spoolTotalMemory,
	totalDisk:        spoolTotalDisk,
}

// bodySpooler reads request bodies in full within shared memory and disk
// budgets.
type bodySpooler struct {
	perRequestMemory int64
	totalMemory      int64
	totalDisk        int64
	// dir is where spilled bodies go; empty is os.TempDir().
	dir string

	mem  atomic.Int64
	disk atomic.Int64
}

func (sp *bodySpooler) memoryInUse() int64 { return sp.mem.Load() }
func (sp *bodySpooler) diskInUse() int64   { return sp.disk.Load() }

// reserve adds n to c unless that would pass max.
func reserve(c *atomic.Int64, max, n int64) bool {
	for {
		cur := c.Load()
		if cur+n > max {
			return false
		}
		if c.CompareAndSwap(cur, cur+n) {
			return true
		}
	}
}

// spooledBody is a fully read request body: in memory, or in a temporary file.
// Close releases its share of the budgets and removes the file.
type spooledBody struct {
	io.Reader
	size     int64
	file     *os.File
	sp       *bodySpooler
	memHeld  int64
	diskHeld int64
}

func (s *spooledBody) Close() error {
	var err error
	if s.file != nil {
		f := s.file
		s.file = nil
		_ = f.Close()
		err = os.Remove(f.Name())
	}
	s.sp.mem.Add(-s.memHeld)
	s.sp.disk.Add(-s.diskHeld)
	s.memHeld, s.diskHeld = 0, 0
	return err
}

const spoolChunk = 32 << 10

// spool reads all of src. requestMax, when above 0, refuses a body past it with
// errSpoolTooLarge. A body past the disk budget is refused with errSpoolBusy.
// On any error nothing is held.
func (sp *bodySpooler) spool(src io.Reader, requestMax int64) (*spooledBody, error) {
	s := &spooledBody{sp: sp}
	fail := func(err error) (*spooledBody, error) {
		_ = s.Close()
		return nil, err
	}
	var buf bytes.Buffer
	chunk := make([]byte, spoolChunk)
	var total int64
	for {
		n, rerr := src.Read(chunk)
		if n > 0 {
			total += int64(n)
			if requestMax > 0 && total > requestMax {
				return fail(errSpoolTooLarge)
			}
			if s.file == nil && int64(buf.Len()+n) <= sp.perRequestMemory && reserve(&sp.mem, sp.totalMemory, int64(n)) {
				s.memHeld += int64(n)
				buf.Write(chunk[:n])
			} else {
				if s.file == nil {
					if err := s.spill(&buf); err != nil {
						return fail(err)
					}
				}
				if !reserve(&sp.disk, sp.totalDisk, int64(n)) {
					return fail(errSpoolBusy)
				}
				s.diskHeld += int64(n)
				if _, err := s.file.Write(chunk[:n]); err != nil {
					return fail(err)
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fail(rerr)
		}
	}
	s.size = total
	if s.file == nil {
		s.Reader = bytes.NewReader(buf.Bytes())
		return s, nil
	}
	if _, err := s.file.Seek(0, io.SeekStart); err != nil {
		return fail(err)
	}
	s.Reader = s.file
	return s, nil
}

// spill moves what buf holds into a new temporary file, giving back its memory.
func (s *spooledBody) spill(buf *bytes.Buffer) error {
	n := int64(buf.Len())
	if !reserve(&s.sp.disk, s.sp.totalDisk, n) {
		return errSpoolBusy
	}
	s.diskHeld += n
	f, err := os.CreateTemp(s.sp.dir, "mahresources-body-*")
	if err != nil {
		return err
	}
	s.file = f
	if _, err := f.Write(buf.Bytes()); err != nil {
		return err
	}
	s.sp.mem.Add(-s.memHeld)
	s.memHeld = 0
	*buf = bytes.Buffer{}
	return nil
}

// holdInMemory reads all of src into memory, counting it against the same total
// memory budget as spool, for a reader that needs the whole body as bytes (the
// CSRF check parses an urlencoded form for its token). A body past max is
// refused with errSpoolTooLarge; one that does not fit in what is left of the
// memory budget is refused with errSpoolBusy, as it cannot spill to disk. On any
// error nothing is held.
//
// The returned body replays the bytes and holds their share of the budget until
// Close. withAccountRecheckAfterBody adopts it as the request's spooled body
// instead of reading it a second time.
func (sp *bodySpooler) holdInMemory(src io.Reader, max int64) (*spooledBody, []byte, error) {
	s := &spooledBody{sp: sp}
	fail := func(err error) (*spooledBody, []byte, error) {
		_ = s.Close()
		return nil, nil, err
	}
	var buf bytes.Buffer
	chunk := make([]byte, spoolChunk)
	for {
		n, rerr := src.Read(chunk)
		if n > 0 {
			if int64(buf.Len()+n) > max {
				return fail(errSpoolTooLarge)
			}
			if !reserve(&sp.mem, sp.totalMemory, int64(n)) {
				return fail(errSpoolBusy)
			}
			s.memHeld += int64(n)
			buf.Write(chunk[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return fail(rerr)
		}
	}
	s.size = int64(buf.Len())
	s.Reader = bytes.NewReader(buf.Bytes())
	return s, buf.Bytes(), nil
}

// heldInMemory reports whether body is a body sp already holds in full in
// memory (holdInMemory), which the account recheck can use without reading it
// again.
func (sp *bodySpooler) heldInMemory(body io.Reader) (*spooledBody, bool) {
	s, ok := body.(*spooledBody)
	if !ok || s.sp != sp || s.file != nil {
		return nil, false
	}
	// Only a body nothing has read from yet stands for the whole request.
	if r, ok := s.Reader.(*bytes.Reader); !ok || int64(r.Len()) != s.size {
		return nil, false
	}
	return s, true
}
