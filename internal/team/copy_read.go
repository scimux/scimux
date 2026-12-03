package team

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Refusals of the read-only copy cursor.
var (
	ErrCopySuperseded = errors.New("team: mirror copy belongs to a superseded generation")
	ErrCopyNotListed  = errors.New("team: mirror copy has no subscription")
)

// CopyCursor reads one copy log forward. It is read-only: a torn final line is
// left for the writer, and a damaged copy is reported and never rewritten.
type CopyCursor struct {
	path   string
	offset int64  // end of the last accepted line
	last   uint64 // sequence number of the last accepted record
}

// OpenCopyCursor starts a read of one copy log at its beginning. The copy must
// be the generation the subscription list names for its chat.
func OpenCopyCursor(dataDir string, id CopyID, log string, subs []Subscription) (*CopyCursor, error) {
	path, err := copyLogPath(dataDir, id, log)
	if err != nil {
		return nil, err
	}
	if err := listedCopy(id, subs); err != nil {
		return nil, err
	}
	return &CopyCursor{path: path}, nil
}

// listedCopy accepts a copy whose exact generation is listed. Another
// generation of the same chat means this copy was superseded.
func listedCopy(id CopyID, subs []Subscription) error {
	superseded := false
	for _, s := range subs {
		if s.Server != id.Server || s.Owner != id.Owner || s.Chat != id.Chat {
			continue
		}
		if s.Generation == id.Generation {
			return nil
		}
		superseded = true
	}
	if superseded {
		return ErrCopySuperseded
	}
	return ErrCopyNotListed
}

// Position returns the byte offset after the last accepted record and that
// record's sequence number.
func (c *CopyCursor) Position() (int64, uint64) { return c.offset, c.last }

// Read calls fn for each complete, accepted record after the cursor, in order.
// torn reports an unterminated final line, which is not consumed. A line that
// does not continue the sequence stops the read with ErrCopyDamaged. The copy
// lock is held so an appender's partial write is never read.
func (c *CopyCursor) Read(fn func(MirrorRecord) error) (bool, error) {
	unlock := lockCopy(filepath.Dir(c.path))
	defer unlock()
	f, err := copyOps.open(c.path, os.O_RDONLY, 0)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if info.Size() < c.offset {
		return false, ErrCopyDamaged
	}
	r := bufio.NewReaderSize(io.NewSectionReader(copyReaderAt{f}, c.offset, info.Size()-c.offset), 4096)
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return len(line) > 0, nil
		}
		if err != nil {
			return false, err
		}
		rec, ok := acceptLine(line[:len(line)-1], c.last+1)
		if !ok {
			return false, ErrCopyDamaged
		}
		if err := fn(rec); err != nil {
			return false, err
		}
		c.offset += int64(len(line))
		c.last = rec.Seq
	}
}
