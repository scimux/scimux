package findindex

import (
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/scimux/scimux/internal/asset"
	"github.com/scimux/scimux/internal/sessionlog"
)

func inlineAsset(id, name, data string, at string) sessionlog.Event {
	ev := sessionlog.NewAsset(sessionlog.AssetEvent{
		ID: id, Name: name, Storage: "inline", Size: int64(len(data)),
		Bytes:      base64.StdEncoding.EncodeToString([]byte(data)),
		SHA256:     sessionlog.SHA256Hex([]byte(data)),
		SourceKind: "upload",
	})
	ev.Time = at
	return ev
}

func TestFileVersionsKeepIdentityAvailabilityAndSourceContext(t *testing.T) {
	assetsRoot := t.TempDir()
	const node = "poller-timeout"
	blobData := []byte("blob-two bytes")
	rel, err := asset.WriteBlob(assetsRoot, node, "as002", "build.log", blobData)
	if err != nil {
		t.Fatal(err)
	}
	missing := sessionlog.NewAsset(sessionlog.AssetEvent{
		ID: "as003", Name: "build.log", Storage: "blob", BlobPath: node + "/as003-build.log",
		SourceKind: "upload",
	})
	missing.Time = at3
	backed := sessionlog.NewAsset(sessionlog.AssetEvent{
		ID: "as007", Name: "again.log", BackingID: "as001", SourceKind: "upload",
	})
	backed.Time = at3
	blob := sessionlog.NewAsset(sessionlog.AssetEvent{
		ID: "as002", Name: "build.log", Storage: "blob", BlobPath: rel,
		SHA256: sessionlog.SHA256Hex(blobData), SourceKind: "upload",
	})
	blob.Time = at2

	// Records: meta 0; seam 1 opens segment 1. Segment 2 starts after the
	// clear seam at record 7, and segment 3 after the one at record 10.
	path := writeLog(t,
		metaEv(node, uidA),
		seamEv(),
		turnEv("user", at1, "Ada: attach the build log"),     // 2
		inlineAsset("as001", "build.log", "inline-one", at1), // 3: owner is record 2
		turnEv("assistant", at2, "Agent: got it"),            // 4
		blob,     // 5: owner is record 4
		missing,  // 6: owner is record 4, bytes never written
		seamEv(), // 7: clear
		inlineAsset("as004", "notes.md", "notes", at2), // 8: forward owner is record 9
		turnEv("user", at3, "Ben: see the notes"),      // 9
		seamEv(), // 10: clear
		inlineAsset("as005", "orphan.csv", "a,b", at3), // 11: no turn in segment 3
		inlineAsset("as001", "dup.log", "dup", at3),    // 12: repeated id, ignored
		backed, // 13: stored as a backing reference to as001
	)

	archived := writeLog(t, metaEv("poller-timeout", uidB), seamEv(),
		turnEv("user", at1, "Chen: archived upload"),
		inlineAsset("as101", "archived.log", "old", at1))

	items := mustProject(t, Input{Chats: []ChatSource{
		{Path: path, Node: node, Title: "poller timeout", Created: at0, AssetsRoot: assetsRoot},
		{Path: archived, Title: "poller timeout", Created: at0, Archived: true},
	}})
	files := ofKind(items, KindFile)
	if len(files) != 7 {
		t.Fatalf("got %d file items, want 7: %+v", len(files), files)
	}
	byAsset := map[string]Item{}
	for _, f := range files {
		byAsset[f.File.AssetID] = f
	}

	check := func(id, name, ctx, avail, version string, seg, rec int) {
		t.Helper()
		f, ok := byAsset[id]
		if !ok {
			t.Fatalf("no file item for %s", id)
		}
		if f.Title != name || f.Context != ctx {
			t.Errorf("%s: name %q context %q, want %q %q", id, f.Title, f.Context, name, ctx)
		}
		if f.File.Availability != Availability(avail) || f.File.Version != version {
			t.Errorf("%s: availability %q version %q, want %q %q", id, f.File.Availability, f.File.Version, avail, version)
		}
		if f.Address.Segment != seg || f.Address.Record != rec {
			t.Errorf("%s: address (%d,%d), want (%d,%d)", id, f.Address.Segment, f.Address.Record, seg, rec)
		}
		if f.Chat.UID != uidA || f.Archived {
			t.Errorf("%s: chat %+v archived %v", id, f.Chat, f.Archived)
		}
		if want := fmt.Sprintf("file|%s|%d|%d", uidA, seg, rec); f.ID != want {
			t.Errorf("%s: id %q, want %q", id, f.ID, want)
		}
	}
	sha := sessionlog.SHA256Hex([]byte("inline-one"))
	check("as001", "build.log", "Ada: attach the build log", "present", sha, 1, 3)
	check("as002", "build.log", "Agent: got it", "present", sessionlog.SHA256Hex(blobData), 1, 5)
	check("as003", "build.log", "Agent: got it", "missing", "", 1, 6)
	check("as004", "notes.md", "Ben: see the notes", "present", sessionlog.SHA256Hex([]byte("notes")), 2, 8)
	check("as005", "orphan.csv", "", "present", sessionlog.SHA256Hex([]byte("a,b")), 3, 11)
	check("as007", "again.log", "", "present", sha, 3, 13)

	// Same filename, different bytes: distinct items and distinct versions.
	if byAsset["as001"].ID == byAsset["as002"].ID || byAsset["as001"].File.Version == byAsset["as002"].File.Version {
		t.Errorf("two versions of build.log share identity")
	}

	arch, ok := byAsset["as101"]
	if !ok {
		t.Fatalf("archived upload missing")
	}
	if arch.File.Availability != AvailArchived || !arch.Archived || arch.Context != "Chen: archived upload" {
		t.Errorf("archived file = %+v", arch)
	}
}

func TestFileBlobOutsideTheNodeDirectoryIsMissing(t *testing.T) {
	// A blob path that escapes the node's directory is never served as present.
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: escaped path"),
		sessionlog.NewAsset(sessionlog.AssetEvent{ID: "as900", Name: "x.bin", Storage: "blob", BlobPath: "../other/as900-x.bin"}),
	)
	files := ofKind(mustProject(t, Input{Chats: []ChatSource{
		{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0, AssetsRoot: t.TempDir()},
	}}), KindFile)
	if len(files) != 1 || files[0].File.Availability != AvailMissing {
		t.Fatalf("escaped blob = %+v, want one missing file", files)
	}
}

func TestFileDedupReferenceToUnknownBackingIsMissing(t *testing.T) {
	// BackingID names a record this log never wrote: the reference has no bytes.
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: dangling reference"),
		sessionlog.NewAsset(sessionlog.AssetEvent{ID: "as008", Name: "ghost.log", BackingID: "as999", SourceKind: "upload"}),
	)
	files := ofKind(mustProject(t, Input{Chats: []ChatSource{
		{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0, AssetsRoot: t.TempDir()},
	}}), KindFile)
	if len(files) != 1 || files[0].File.Availability != AvailMissing || files[0].File.Version != "" {
		t.Fatalf("dangling dedup reference = %+v, want one missing file with no version", files)
	}
}

func TestAssetRecordsWithoutPayloadOrIdentityAreNotFiles(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: records without an asset"),
		sessionlog.Event{T: "asset", Time: at1},                                                           // no payload at all
		sessionlog.NewAsset(sessionlog.AssetEvent{Name: "unnamed.bin", Storage: "inline", Bytes: "eA=="}), // no id
	)
	files := ofKind(mustProject(t, Input{Chats: []ChatSource{
		{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0, AssetsRoot: t.TempDir()},
	}}), KindFile)
	if len(files) != 0 {
		t.Fatalf("got %d file items from records with no identity: %+v", len(files), files)
	}
}

func TestFileAvailabilityNeedsRecordedBytesAndAnAssetsRoot(t *testing.T) {
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: availability cases"),
		sessionlog.NewAsset(sessionlog.AssetEvent{ID: "as201", Name: "empty.log", Storage: "inline", SourceKind: "upload"}),
		sessionlog.NewAsset(sessionlog.AssetEvent{ID: "as202", Name: "rooted.log", Storage: "blob", BlobPath: "poller-timeout/as202-rooted.log", SourceKind: "upload"}),
		sessionlog.NewAsset(sessionlog.AssetEvent{ID: "as203", Name: "unknown.log", Storage: "carrier-pigeon", SourceKind: "upload"}),
	)
	// A live chat with no assets root cannot resolve any blob.
	files := ofKind(mustProject(t, Input{Chats: []ChatSource{
		{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0},
	}}), KindFile)
	if len(files) != 3 {
		t.Fatalf("got %d file items, want 3", len(files))
	}
	for _, f := range files {
		if f.File.Availability != AvailMissing {
			t.Errorf("%s availability = %q, want missing", f.File.AssetID, f.File.Availability)
		}
	}
}

func TestDedupReferenceWithItsOwnStorageKeepsItsOwnBytes(t *testing.T) {
	// A record that carries its own storage is not a dedup reference, even
	// when it also names a backing id.
	own := []byte("own bytes")
	path := writeLog(t, metaEv("poller-timeout", uidA), seamEv(),
		turnEv("user", at1, "Ada: own storage wins"),
		sessionlog.NewAsset(sessionlog.AssetEvent{
			ID: "as301", Name: "own.txt", Storage: "inline", BackingID: "as999",
			Bytes: base64Of(own), SHA256: sessionlog.SHA256Hex(own), SourceKind: "upload",
		}),
	)
	files := ofKind(mustProject(t, Input{Chats: []ChatSource{
		{Path: path, Node: "poller-timeout", Title: "poller timeout", Created: at0},
	}}), KindFile)
	if len(files) != 1 || files[0].File.Availability != AvailPresent || files[0].File.Version != sessionlog.SHA256Hex(own) {
		t.Fatalf("own-storage record = %+v, want present with its own version", files)
	}
}

func base64Of(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
