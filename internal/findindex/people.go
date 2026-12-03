package findindex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/scimux/scimux/internal/team"
)

// peopleRef names a People chat by its copy identity. No session log or node
// has that UID, so a People chat never collides with a chat of this seat.
func peopleRef(id team.CopyID) ChatRef {
	return ChatRef{UID: "team:" + id.Server + "/" + id.Owner + "/" + id.Chat + "/" + id.Generation}
}

// PeopleChatRef names the People chat of a copy identity: the ref its rows carry.
func PeopleChatRef(id team.CopyID) ChatRef { return peopleRef(id) }

// PeopleCopy returns the copy identity a People chat's ref names; false for any
// other chat.
func (c ChatRef) PeopleCopy() (team.CopyID, bool) {
	rest, ok := strings.CutPrefix(c.UID, "team:")
	if !ok {
		return team.CopyID{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 4 {
		return team.CopyID{}, false
	}
	return team.CopyID{Server: parts[0], Owner: parts[1], Chat: parts[2], Generation: parts[3]}, true
}

// peopleScope says what kind of People chat a copy is: a group (a server's group
// chat), this seat's own share, or a shared chat received from a sharer. The
// server's general channel and its direct chats are not groups.
func peopleScope(src PeopleSource) string {
	switch {
	case team.KindOf(src.ID.Server, src.ID.Owner, src.ID.Chat) == "group":
		return "group"
	case src.Access == "owner":
		return "own"
	}
	return "shared"
}

// peopleMember reports whether an item belongs to a People key. "people" names
// the human-written People messages: comments, the sharer's typed turns and
// files a seat attached, never forwarded or agent text. "group" names the group
// messages only.
func peopleMember(it Item, key string) bool {
	if it.People == "" || (key == "group" && it.People != "group") {
		return false
	}
	switch it.Kind {
	case KindComment, KindFile:
		return true
	case KindMessage:
		return it.Role == "user" && it.Provenance == ""
	}
	return false
}

// peopleState is one People copy's projection: its readers, the fold that
// replays its comments, and its items. A copy this seat owns is read for its
// comments only: its transcript is already a session log.
type peopleState struct {
	src          PeopleSource
	ref          ChatRef
	scope        string
	mirror       *team.CopyCursor // nil for an own share
	comments     *team.CopyCursor
	mirrorMark   cursorMark // the mirror cursor's position as the last pass left it
	commentsMark cursorMark // the comments cursor's position as the last pass left it
	fold         *team.CopyFold
	set          itemSet
}

// cursorMark is a copy cursor's stored position: the offset after its last
// accepted record, that record's sequence number and the head and tail
// fingerprints of the bytes before the offset. A restart resumes a cursor only
// where the file still holds those bytes.
type cursorMark struct {
	Offset int64  `json:"offset"`
	Last   uint64 `json:"last"`
	Head   uint64 `json:"head"`
	Tail   uint64 `json:"tail"`
}

// errStale says a stored position no longer matches its copy file.
var errStale = errors.New("findindex: a stored People position no longer matches its copy")

// copyOpen and copyStat open a copy log and size it for its fingerprint. Tests
// replace them to make the I/O fail, as the snapshot's steps are replaced.
var (
	copyOpen = os.Open
	copyStat = func(f *os.File) (fs.FileInfo, error) { return f.Stat() }
)

// fingerprintAt fingerprints the copy log's bytes before off and reports the
// file's size. A log that does not exist yet has size 0 and zero fingerprints.
func fingerprintAt(dir string, id team.CopyID, log string, off int64) (head, tail uint64, size int64, err error) {
	path, err := team.CopyLogFile(dir, id, log)
	if err != nil {
		return 0, 0, 0, err
	}
	f, err := copyOpen(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, 0, 0, nil
	}
	if err != nil {
		return 0, 0, 0, err
	}
	defer f.Close()
	fi, err := copyStat(f)
	if err != nil {
		return 0, 0, 0, err
	}
	head, tail, _, err = fingerprint(f, off)
	return head, tail, fi.Size(), err
}

// markCursor is the stored position of a cursor as it stands now.
func markCursor(dir string, id team.CopyID, log string, cur *team.CopyCursor) (cursorMark, error) {
	off, last := cur.Position()
	head, tail, _, err := fingerprintAt(dir, id, log, off)
	return cursorMark{Offset: off, Last: last, Head: head, Tail: tail}, err
}

// resumeCursor reopens a stored position. The file must still reach the offset
// and hold the same head and tail bytes; otherwise the copy is read again.
func resumeCursor(dir string, subs []team.Subscription, id team.CopyID, log string, m cursorMark) (*team.CopyCursor, error) {
	head, tail, size, err := fingerprintAt(dir, id, log, m.Offset)
	if err != nil {
		return nil, err
	}
	if size < m.Offset || head != m.Head || tail != m.Tail {
		return nil, errStale
	}
	return team.ResumeCopyCursor(dir, id, log, subs, m.Offset, m.Last)
}

// openPeople starts a copy's projection at the beginning of its files.
func openPeople(dir string, subs []team.Subscription, src PeopleSource) (*peopleState, error) {
	st := &peopleState{src: src, ref: peopleRef(src.ID), scope: peopleScope(src), fold: team.NewCopyFold(), set: newItemSet()}
	var err error
	if src.Access != "owner" {
		if st.mirror, err = team.OpenCopyCursor(dir, src.ID, team.MirrorLog, subs); err != nil {
			return nil, err
		}
	}
	if st.comments, err = team.OpenCopyCursor(dir, src.ID, team.CommentsLog, subs); err != nil {
		return nil, err
	}
	return st, nil
}

// clone copies the projection so that a pass which fails leaves the old one.
func (st *peopleState) clone() *peopleState {
	c := *st
	c.set = st.set.clone()
	c.fold = st.fold.Clone()
	if st.mirror != nil {
		m := *st.mirror
		c.mirror = &m
	}
	m := *st.comments
	c.comments = &m
	return &c
}

// syncPeople brings one copy's projection up to its files. It returns the
// projection to keep and whether any of its items changed. The old projection
// is never changed: the pass works on a clone. admit, when set, admits the
// attachment manifest of each comment.
func syncPeople(dir string, subs []team.Subscription, src PeopleSource, admit func(team.MirrorRecord) (PeopleComment, bool), old *peopleState) (*peopleState, bool, error) {
	var st *peopleState
	if old == nil {
		var err error
		if st, err = openPeople(dir, subs, src); err != nil {
			return nil, false, err
		}
	} else {
		st = old.clone()
	}
	changed := false
	read := func(log string, cur *team.CopyCursor) error {
		if cur == nil {
			return nil
		}
		_, err := cur.Read(func(rec team.MirrorRecord) error {
			entry, ok := st.fold.Feed(log, rec)
			if !ok {
				return nil
			}
			var files []PeopleFile
			if entry.Kind == team.CopyComment && admit != nil {
				if c, admitted := admit(rec); admitted {
					entry.Text, files = c.Text, c.Files
				}
			}
			st.apply(log, entry)
			st.applyFiles(entry, files)
			changed = true
			return nil
		})
		return err
	}
	if err := read(team.MirrorLog, st.mirror); err != nil {
		return nil, false, err
	}
	if err := read(team.CommentsLog, st.comments); err != nil {
		return nil, false, err
	}
	if err := st.mark(dir); err != nil {
		return nil, false, err
	}
	return st, changed, nil
}

// mark records each cursor's position for the snapshot.
func (st *peopleState) mark(dir string) error {
	var err error
	if st.mirror != nil {
		if st.mirrorMark, err = markCursor(dir, st.src.ID, team.MirrorLog, st.mirror); err != nil {
			return err
		}
	}
	st.commentsMark, err = markCursor(dir, st.src.ID, team.CommentsLog, st.comments)
	return err
}

// snapPeople is one People copy as the snapshot holds it: its facts, its cursor
// positions, the fold's comment targets and its items, text included.
type snapPeople struct {
	Src      PeopleSource      `json:"src"`
	Mirror   *cursorMark       `json:"mirror,omitempty"`
	Comments cursorMark        `json:"comments"`
	Targets  []team.FoldTarget `json:"targets,omitempty"`
	Items    []Item            `json:"items"`
}

// snap returns the copy's persisted state.
func (st *peopleState) snap() snapPeople {
	d := snapPeople{Src: st.src, Comments: st.commentsMark, Targets: st.fold.Targets(), Items: st.set.items}
	if st.mirror != nil {
		m := st.mirrorMark
		d.Mirror = &m
	}
	return d
}

// resumePeople rebuilds one copy's projection from its snapshot. It fails when
// a stored position does not match its file, or the copy's shape (mirror or own
// share) differs; the copy is then read from its start.
func resumePeople(dir string, subs []team.Subscription, src PeopleSource, d snapPeople) (*peopleState, error) {
	st := &peopleState{src: src, ref: peopleRef(src.ID), scope: peopleScope(src), fold: team.NewCopyFoldFrom(d.Targets), set: newItemSet()}
	for _, it := range d.Items {
		st.set.upsert(it)
	}
	var err error
	switch {
	case src.Access == "owner" && d.Mirror == nil:
	case src.Access != "owner" && d.Mirror != nil:
		if st.mirror, err = resumeCursor(dir, subs, src.ID, team.MirrorLog, *d.Mirror); err != nil {
			return nil, err
		}
		st.mirrorMark = *d.Mirror
	default:
		return nil, errStale
	}
	if st.comments, err = resumeCursor(dir, subs, src.ID, team.CommentsLog, d.Comments); err != nil {
		return nil, err
	}
	st.commentsMark = d.Comments
	return st, nil
}

// restoredCopy takes the snapshot's projection of one copy, once. It is used
// only when the snapshot described the same facts and its positions still hold.
func (m *Maintainer) restoredCopy(in Input, key string, src PeopleSource) *peopleState {
	d, ok := m.restored[key]
	if !ok {
		return nil
	}
	if d.Src != src {
		return nil
	}
	st, err := resumePeople(in.PeopleDir, in.Subs, src, d)
	if err != nil {
		return nil
	}
	return st
}

// apply folds one searchable record into the projection. An edit replaces the
// text of its comment's item, which keeps its identity and its place.
func (st *peopleState) apply(log string, e team.CopyEntry) {
	switch e.Kind {
	case team.CopyComment:
		st.set.upsert(Item{Kind: KindComment, ID: st.itemID(log, e.Seq), Chat: st.ref, Time: e.At, Body: e.Text,
			Author: e.Author, Address: Address{Log: log, Seq: e.Seq}, People: st.scope})
	case team.CopyEdit:
		if i, ok := st.set.pos[st.itemID(team.CommentsLog, e.Target)]; ok {
			it := st.set.items[i]
			it.Body = e.Text
			st.set.upsert(it)
		}
	default:
		it := Item{Kind: KindMessage, ID: st.itemID(log, e.Seq), Chat: st.ref, Time: e.At, Body: e.Text,
			Address: Address{Log: log, Seq: e.Seq}, People: st.scope, Role: "user"}
		switch e.Kind {
		case team.CopyForwarded:
			it.Provenance = "forwarded"
		case team.CopyAssistant:
			it.Role, it.Provenance, it.Agent = "assistant", "agent", e.Agent
		}
		st.set.upsert(it)
	}
}

// applyFiles adds one file row per admitted attachment of a comment. A file row
// names its comment as its owner, so it opens that comment's turn, and carries
// the comment's text as its context. Availability follows the seat's read
// access to the copy.
func (st *peopleState) applyFiles(e team.CopyEntry, files []PeopleFile) {
	addr := Address{Log: team.CommentsLog, Seq: e.Seq}
	av := AvailMissing
	if st.src.Readable {
		av = AvailPresent
	}
	for _, f := range files {
		st.set.upsert(Item{Kind: KindFile, ID: st.itemID(team.CommentsLog, e.Seq) + "|file|" + f.ID, Chat: st.ref, Time: e.At,
			Title: f.Name, Context: e.Text, Address: addr, Owner: &addr, Author: e.Author, People: st.scope,
			File: &FileInfo{AssetID: f.ID, Version: f.SHA256, Availability: av}})
	}
}

// itemID is the stable identity of one copy record's item.
func (st *peopleState) itemID(log string, seq uint64) string {
	return fmt.Sprintf("people|%s|%s|%d", st.ref.Key(), log, seq)
}

// chatItem is the People chat's title item.
func (st *peopleState) chatItem() Item {
	return Item{Kind: KindChat, ID: "chat|" + st.ref.Key(), Chat: st.ref, Time: st.src.Created, Title: st.src.Title, People: st.scope}
}

// segments returns the projection's index segments; the first carries its chat item.
func (st *peopleState) segments() []*Index { return st.set.segments(st.chatItem()) }

// peopleStale reports whether an error means the copy must leave the answer
// (it is no longer listed, or another generation replaced it), as opposed to
// a damaged copy, which keeps its last good projection.
func peopleStale(err error) bool {
	return errors.Is(err, team.ErrCopyNotListed) || errors.Is(err, team.ErrCopySuperseded)
}

// syncAllPeople brings every People copy of in up to date. A copy that has left
// the subscription list drops out and its text is purged at once (rep.Purged); a
// copy that cannot be read is kept as it was and reported in Skipped. A copy
// whose facts changed is read again from its start. The returned states are in
// input order.
func (m *Maintainer) syncAllPeople(in Input, sw Sweep, rep *Report) (map[string]*peopleState, []*peopleState, bool) {
	next := make(map[string]*peopleState, len(in.People))
	var out []*peopleState
	changed := false
	for _, src := range in.People {
		key := peopleRef(src.ID).Key()
		old := m.people[key]
		switch {
		case old == nil:
			old = m.restoredCopy(in, key, src)
		case old.src != src:
			old = nil // the copy's facts changed: read it again
		}
		if old != nil && sw.PeopleDue != nil && !sw.PeopleDue(key) {
			next[key] = old
			out = append(out, old)
			continue
		}
		rep.PeopleExamined = append(rep.PeopleExamined, key)
		st, moved, err := syncPeople(in.PeopleDir, in.Subs, src, in.PeopleFiles, old)
		switch {
		case peopleStale(err):
			changed = changed || old != nil
			continue
		case err != nil:
			rep.Skipped = append(rep.Skipped, key)
			if old != nil {
				next[key] = old
				out = append(out, old)
			}
			continue
		}
		changed = changed || moved || old == nil
		next[key] = st
		out = append(out, st)
	}
	for key := range m.people {
		if next[key] == nil {
			changed = true // the copy left the input
			rep.Purged = true
		}
	}
	for key := range m.restored {
		if next[key] == nil {
			changed = true // a snapshot copy that no longer stands: its text leaves disk now
			rep.Purged = true
		}
	}
	m.restored = nil
	return next, out, changed
}

// copyStampOf is the size and modification time of a copy's two logs, as stat
// reports them. A log that does not exist has the zero stamp.
func copyStampOf(dir string, id team.CopyID) copyStamp {
	var st copyStamp
	for i, log := range []string{team.MirrorLog, team.CommentsLog} {
		path, err := team.CopyLogFile(dir, id, log)
		if err != nil {
			continue
		}
		if fi, err := os.Stat(path); err == nil {
			st[i] = fileStamp{fi.Size(), fi.ModTime().UnixNano()}
		}
	}
	return st
}

// stampCopies stats every People copy of in, keyed by chat key. The stamps are
// taken before any copy is read, so a write made during a read is seen next time.
func stampCopies(in Input) map[string]copyStamp {
	out := make(map[string]copyStamp, len(in.People))
	for _, src := range in.People {
		out[peopleRef(src.ID).Key()] = copyStampOf(in.PeopleDir, src.ID)
	}
	return out
}
