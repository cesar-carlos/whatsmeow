package whatsmeow

import (
	"context"

	waBinary "go.mau.fi/whatsmeow/binary"
)

// GroupRetryLogger observes native receipts for incoming group key failures.
// submitted means the local send succeeded, without implying peer delivery.
// Attempt is 0 before counting (including skipped), 1..4 for requests and 5 for the limit.
// Implementations must be concurrency safe and must not block the ACK path.
type GroupRetryLogger interface {
	LogGroupRetry(cause, result string, attempt int, prekeyFailed bool)
}

// A single receipt, never shared between retries. Clients without the hook
// retain the original log path, as do unrelated decryption failures.
type retryReceiptSender struct {
	client       *Client
	sendNode     func(context.Context, waBinary.Node) error
	observer     GroupRetryLogger
	cause        string
	attempt      int
	prekeyFailed bool
}

func newRetryReceiptSender(cli *Client, cause string) retryReceiptSender {
	r := retryReceiptSender{client: cli, sendNode: cli.sendNode, cause: cause}
	if cause != "" {
		r.observer, _ = cli.Log.(GroupRetryLogger)
	}
	return r
}

func (r retryReceiptSender) report(result string) bool {
	if r.observer == nil {
		return false
	}
	r.observer.LogGroupRetry(r.cause, result, min(5, max(0, r.attempt)), r.prekeyFailed)
	return true
}
