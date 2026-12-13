/**
 * Persisted opencode-go cost history of one opencode.db.
 *
 * Each poll recomputes the estimate from the complete event list. The state
 * holds the format version, the absolute database path, the file fingerprint,
 * and every timestamped cost in scan order. It does not store a read time, a
 * scan bound, or a month anchor. Database access lives in opencodegodb_io.go,
 * disk access in opencodegostate_io.go.
 */
package limits

// openCodeGoStateVersion is the on-disk shape. Unversioned bounded state and
// any other version are ignored.
const openCodeGoStateVersion = 1

// openCodeDBFingerprint identifies one state of the database files. In WAL
// mode a write lands in the -wal file and reaches the main file only at a
// checkpoint, so both files are part of it. HasWAL is false when the -wal
// file is absent.
type openCodeDBFingerprint struct {
	DBSize   int64 `json:"dbSize"`
	DBModNs  int64 `json:"dbModNs"`
	HasWAL   bool  `json:"hasWAL"`
	WALSize  int64 `json:"walSize"`
	WALModNs int64 `json:"walModNs"`
}

// openCodeGoStoredEvent is a stored CostEvent; its provider is always
// opencode-go.
type openCodeGoStoredEvent struct {
	CreatedMs int64   `json:"createdMs"`
	CostUSD   float64 `json:"costUSD"`
}

// openCodeGoState is what is persisted per database path.
// Events is present even when empty; a missing events field is not this shape.
type openCodeGoState struct {
	Version int    `json:"version"`
	DBPath  string `json:"dbPath"`
	// Fingerprint is the state of the files before the read began, so a
	// write that landed during the read leaves a mismatch behind.
	Fingerprint openCodeDBFingerprint   `json:"fingerprint"`
	Events      []openCodeGoStoredEvent `json:"events"`
}
