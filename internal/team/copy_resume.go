package team

import "errors"

// errNotYet is the placeholder of a declared, not yet implemented read-only
// accessor (G13b-S3a red).
var errNotYet = errors.New("team: not implemented")

// FoldTarget is one valid comment a later edit may change: its sequence number,
// its author and whether it stores files.
type FoldTarget struct {
	Seq      uint64
	Author   string
	HasFiles bool
}

// Targets returns the fold's comment targets in sequence order.
func (f *CopyFold) Targets() []FoldTarget { return nil }

// NewCopyFoldFrom returns a fold holding the given targets, as Targets returned them.
func NewCopyFoldFrom(targets []FoldTarget) *CopyFold { return NewCopyFold() }

// CopyLogFile returns the path of one copy log of an identity.
func CopyLogFile(dataDir string, id CopyID, log string) (string, error) { return "", errNotYet }

// ResumeCopyCursor starts a read of one copy log at a stored position.
func ResumeCopyCursor(dataDir string, id CopyID, log string, subs []Subscription, offset int64, last uint64) (*CopyCursor, error) {
	return nil, errNotYet
}
