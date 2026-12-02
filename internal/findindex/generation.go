package findindex

import (
	"context"

	"github.com/scimux/scimux/internal/findquery"
)

// Stubs for the G4a part 2 red run: zero values, no behaviour yet.

const (
	DefaultLimit = 20
	MaxLimit     = 50
	MaxHeld      = 4
)

// Generation is one immutable answer state.
type Generation struct {
	ID      uint64
	Partial bool
}

// Search answers q from this generation.
func (g *Generation) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return Result{}, nil
}

// Report says what one Update did.
type Report struct {
	Published bool
	Gen       uint64
	Skipped   []string
	Failed    string
}

// Maintainer keeps the answer state current.
type Maintainer struct{}

// NewMaintainer returns an empty maintainer.
func NewMaintainer() *Maintainer { return &Maintainer{} }

// Update brings the state to in.
func (m *Maintainer) Update(in Input) (Report, error) { return Report{}, nil }

// Search answers q from the current generation or a held one.
func (m *Maintainer) Search(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return Result{}, nil
}

// Current is the generation new queries read.
func (m *Maintainer) Current() *Generation { return &Generation{} }

// SearchCtx is Search with a context; the index is one generation.
func (ix *Index) SearchCtx(ctx context.Context, q findquery.Query, opt Options) (Result, error) {
	return Result{}, nil
}
