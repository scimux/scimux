package app

import (
	"github.com/scimux/scimux/internal/findindex"
	"github.com/scimux/scimux/internal/team"
)

// findPeopleJSON is the People part of a find row: the copy the row belongs to,
// its scope, the author (the writer's id and, resolved at answer time, the name)
// and the message's provenance (G13b-S5c red: declarations only).
type findPeopleJSON struct {
	Scope      string `json:"scope"`
	Server     string `json:"server"`
	Owner      string `json:"owner"`
	Chat       string `json:"chat"`
	Generation string `json:"generation"`
	Author     string `json:"author,omitempty"`
	AuthorName string `json:"author_name,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	Agent      string `json:"agent,omitempty"`
}

// subsReader returns the subscription list of dataDir (red stub).
func subsReader(dataDir string) func() []team.Subscription {
	return func() []team.Subscription { return nil }
}

// peopleFilesOf admits a comment's attachment manifest (red stub).
func peopleFilesOf(rec team.MirrorRecord) (findindex.PeopleComment, bool) {
	return findindex.PeopleComment{}, false
}

// peopleSources names the People copies a subscription list holds (red stub).
func peopleSources(subs []team.Subscription) []findindex.PeopleSource { return nil }
