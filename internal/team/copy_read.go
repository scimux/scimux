package team

import "errors"

// Refusals of the read-only copy cursor.
var (
	ErrCopySuperseded = errors.New("team: mirror copy belongs to a superseded generation")
	ErrCopyNotListed  = errors.New("team: mirror copy has no subscription")
)

// CopyCursor reads one copy log forward. It is read-only: a torn final line is
// left for the writer, and a damaged copy is reported and never rewritten.
type CopyCursor struct{}

// OpenCopyCursor starts a read of one copy log at its beginning. The copy must
// belong to the current generation the subscription list names for its chat.
func OpenCopyCursor(dataDir string, id CopyID, log string, subs []Subscription) (*CopyCursor, error) {
	return &CopyCursor{}, nil
}

// Position returns the byte offset after the last accepted record and that
// record's sequence number.
func (c *CopyCursor) Position() (int64, uint64) { return 0, 0 }

// Read calls fn for each complete, accepted record after the cursor, in order.
// torn reports an unterminated final line, which is not consumed.
func (c *CopyCursor) Read(fn func(MirrorRecord) error) (bool, error) { return false, nil }
