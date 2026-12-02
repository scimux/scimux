package findindex

import "os"

// renameSnapshot publishes a written snapshot; tests replace it to simulate a
// crash before the rename.
var renameSnapshot = os.Rename

// Persisted reports the last persistence failure, or nil. Step 2 of G4b-2 is not
// built yet: the red commit declares the API only.
func (r *Runner) Persisted() error { return nil }
