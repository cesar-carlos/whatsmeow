package whatsmeow

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"go.mau.fi/libsignal/signalerror"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type groupRetryRecorder struct {
	waLog.Logger
	cause, result  string
	attempt, calls int
	degraded       bool
}

func (r *groupRetryRecorder) LogGroupRetry(cause, result string, attempt int, degraded bool) {
	r.calls++
	r.cause, r.result, r.attempt, r.degraded = cause, result, attempt, degraded
}

func (r *groupRetryRecorder) check(t *testing.T, cause, result string, attempt int, degraded bool) {
	t.Helper()
	if r.calls != 1 || r.cause != cause || r.result != result || r.attempt != attempt || r.degraded != degraded {
		t.Errorf("unexpected group retry report: %d %q %q %d %v", r.calls, r.cause, r.result, r.attempt, r.degraded)
	}
	r.calls = 0
}

func TestGroupRetryReceiptOutcomes(t *testing.T) {
	recorder := &groupRetryRecorder{Logger: waLog.Noop}
	cli := NewClient(&store.Device{PreKeys: &store.NoopStore{Error: errors.New("private store error")}}, recorder)
	cli.SynchronousAck = true
	info := &types.MessageInfo{ID: "private-id", MessageSource: types.MessageSource{Chat: types.NewJID("123", types.GroupServer), IsGroup: true}}
	node := &waBinary.Node{Tag: "message", Attrs: waBinary.Attrs{"id": info.ID, "from": info.Chat}}
	cause := groupKeyFailure(info, "skmsg", fmt.Errorf("private context: %w", signalerror.ErrNoSenderKeyStateForID))
	r := newRetryReceiptSender(cli, cause)
	sends := 0
	r.sendNode = func(_ context.Context, out waBinary.Node) error {
		sends++
		if out.Tag != "receipt" || out.Attrs["type"] != "retry" || out.Attrs["id"] != info.ID ||
			out.Attrs["to"] != info.Chat || out.GetChildByTag("retry").Attrs["count"] != sends {
			t.Fatal("unexpected retry payload")
		}
		if sends == 3 {
			return errors.New("private transport error")
		}
		return nil
	}
	ignore := true
	cli.SkipGroupKeyRetry = func() bool { return ignore }
	r.send(t.Context(), node, info, true)
	recorder.check(t, "missing_key_state", "skipped", 0, false)
	if sends != 0 || len(cli.messageRetries) != 0 {
		t.Fatal("ignored group attempted a send or consumed a retry")
	}
	ignore = false
	for i, result := range []string{"submitted", "submitted", "send_failed", "submitted", "limit", "limit"} {
		r.send(t.Context(), node, info, false)
		recorder.check(t, "missing_key_state", result, min(5, i+1), i >= 1 && i < 4)
	}
	if sends != 4 {
		t.Fatal("changed retry budget")
	}
	// The legacy entry point has no typed group diagnosis.
	cli.sendRetryReceipt(t.Context(), node, info, false)
	if recorder.calls != 0 || newRetryReceiptSender(NewClient(&store.Device{}, waLog.Noop), cause).observer != nil {
		t.Fatal("unexpected observer for unclassified failure or default logger")
	}
}

func TestGroupRetryPolicyLeavesOtherReceiptsAlone(t *testing.T) {
	for _, tc := range []struct {
		server, kind string
		group        bool
	}{
		{types.DefaultUserServer, "msg", false},
		{types.HiddenUserServer, "pkmsg", false},
		{types.GroupServer, "pkmsg", true},
		{types.BroadcastServer, "skmsg", true},
	} {
		cli := NewClient(&store.Device{}, waLog.Noop)
		cli.SynchronousAck = true
		cli.SkipGroupKeyRetry = func() bool {
			t.Error("group policy consulted for unrelated receipt")
			return true
		}
		info := &types.MessageInfo{ID: "fixture", MessageSource: types.MessageSource{
			Chat: types.NewJID("123", tc.server), IsGroup: tc.group,
		}}
		node := &waBinary.Node{Tag: "message", Attrs: waBinary.Attrs{"id": info.ID, "from": info.Chat}}
		r := newRetryReceiptSender(cli, groupKeyFailure(info, tc.kind, signalerror.ErrNoSenderKeyForUser))
		sent := 0
		r.sendNode = func(_ context.Context, out waBinary.Node) error {
			if out.Attrs["type"] == "retry" && out.Attrs["to"] == info.Chat {
				sent++
			}
			return nil
		}
		r.send(t.Context(), node, info, false)
		if sent != 1 {
			t.Errorf("%s %s sent %d receipts, want one", tc.server, tc.kind, sent)
		}
	}
}
