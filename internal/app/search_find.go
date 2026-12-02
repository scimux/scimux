package app

import (
	"github.com/scimux/scimux/internal/findindex"
)

// findRunner is the index the split runtime published, nil until it starts.
func (a *app) findRunner() *findindex.Runner { return nil }

// setFindRunner is the split runtime's hand-over of the index runner.
func (a *app) setFindRunner(r *findindex.Runner) {}
