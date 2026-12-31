package appstate

// ProgressResult describes local processing, not delivery to event handlers.
type ProgressResult string

const (
	ProgressStored      ProgressResult = "stored"
	ProgressMismatch    ProgressResult = "stored_mismatch"
	ProgressSnapshot    ProgressResult = "snapshot"
	ProgressFailed      ProgressResult = "apply_failed"
	ProgressFetchFailed ProgressResult = "fetch_failed"
)

// ProgressLogger may be implemented by the AppState sublogger or client logger.
// The sublogger takes precedence. Version is the
// last fully processed version, including on a partial batch failure. Callers
// must not reenter the client or block on network I/O from this callback.
type ProgressLogger interface {
	LogAppStateProgress(name WAPatchName, version uint64, result ProgressResult)
}
