package team

import "sort"

// FoldTarget is one valid comment a later edit may change: its sequence number,
// its author and whether it stores files. It is everything the fold keeps about
// a comment, so a fold can be resumed without the comment's text.
type FoldTarget struct {
	Seq      uint64 `json:"seq"`
	Author   string `json:"author"`
	HasFiles bool   `json:"has_files,omitempty"`
}

// Targets returns the fold's comment targets in sequence order.
func (f *CopyFold) Targets() []FoldTarget {
	out := make([]FoldTarget, 0, len(f.targets))
	for seq, t := range f.targets {
		out = append(out, FoldTarget{Seq: seq, Author: t.author, HasFiles: t.hasFiles})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

// NewCopyFoldFrom returns a fold holding the given targets, as Targets returned them.
func NewCopyFoldFrom(targets []FoldTarget) *CopyFold {
	f := NewCopyFold()
	for _, t := range targets {
		f.targets[t.Seq] = foldTarget{author: t.Author, hasFiles: t.HasFiles}
	}
	return f
}

// CopyLogFile returns the path of one copy log of an identity. It reads nothing
// and creates nothing.
func CopyLogFile(dataDir string, id CopyID, log string) (string, error) {
	return copyLogPath(dataDir, id, log)
}

// ResumeCopyCursor starts a read of one copy log at a stored position: the byte
// offset after its last accepted record and that record's sequence number. The
// copy must be the generation the subscription list names. The position is not
// checked against the file; the caller verifies it.
func ResumeCopyCursor(dataDir string, id CopyID, log string, subs []Subscription, offset int64, last uint64) (*CopyCursor, error) {
	c, err := OpenCopyCursor(dataDir, id, log, subs)
	if err != nil {
		return nil, err
	}
	c.offset, c.last = offset, last
	return c, nil
}
