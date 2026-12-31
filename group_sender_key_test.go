package whatsmeow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"go.mau.fi/libsignal/groups"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/signalerror"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type groupTestStore struct {
	store.NoopStore
	data []byte
}

func (s *groupTestStore) GetSenderKey(context.Context, string, string) ([]byte, error) {
	return s.data, nil
}

func (s *groupTestStore) PutSenderKey(_ context.Context, _, _ string, data []byte) error {
	s.data = data
	return nil
}

func TestMissingGroupSenderKey(t *testing.T) {
	ctx := t.Context()
	chat := types.NewJID("123", types.GroupServer)
	from := types.NewJID("678", types.HiddenUserServer)
	name := protocol.NewSenderKeyName(chat.String(), from.SignalAddress())
	sender := &store.Device{SenderKeys: &groupTestStore{}}
	builder := groups.NewGroupSessionBuilder(sender, pbSerializer)
	distribution, err := builder.Create(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	encrypted, err := groups.NewGroupCipher(builder, name, sender).Encrypt(ctx, padMessage([]byte("fixture")))
	if err != nil {
		t.Fatal(err)
	}
	child := waBinary.Node{Tag: "enc", Attrs: waBinary.Attrs{"v": "2", "type": "skmsg"}, Content: encrypted.SignedSerialize()}
	recorder := &groupRetryRecorder{Logger: waLog.Noop}
	cli := NewClient(&store.Device{SenderKeys: &groupTestStore{}, PreKeys: &store.NoopStore{Error: errors.New("offline")}}, recorder)
	info := types.MessageInfo{MessageSource: types.MessageSource{Chat: chat, Sender: from, IsGroup: true}, ID: "fixture-id", StanzaTag: "message"}
	var got *events.UndecryptableMessage
	cli.AddEventHandlerWithSuccessStatus(func(evt any) bool {
		got, _ = evt.(*events.UndecryptableMessage)
		return false // stop before any transport operation
	})
	cli.decryptMessages(ctx, &info, &waBinary.Node{Tag: "message", Content: []waBinary.Node{child}})
	if got == nil || !got.IsUnavailable {
		t.Fatal("expected missing distribution")
	}
	encoded, err := json.Marshal(got)
	if err != nil || strings.Contains(string(encoded), "MissingGroupSenderKey") {
		t.Fatal("private diagnosis leaked")
	}
	if !got.MissingGroupSenderKey {
		t.Fatal("missing typed group cause")
	}
	recorder.check(t, "missing_sender_key", "handler_failed", 0, false)
	cli.RemoveEventHandlers()
	// An ignored group still reaches the event handler and gets an ACK.
	// Neither ACK mode should consume the first retry or require a prekey.
	for _, syncAck := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			ack := &statusAckLogger{Logger: waLog.Noop}
			log := &groupRetryRecorder{Logger: ack}
			ignored := NewClient(&store.Device{SenderKeys: &groupTestStore{}}, log)
			ignored.SynchronousAck = syncAck
			ignored.SkipGroupKeyRetry = func() bool { return true }
			var dispatched bool
			ignored.AddEventHandler(func(evt any) {
				e, ok := evt.(*events.UndecryptableMessage)
				dispatched = ok && e.MissingGroupSenderKey
			})
			node := &waBinary.Node{Tag: "message", Attrs: waBinary.Attrs{"id": info.ID, "from": chat}, Content: []waBinary.Node{child}}
			ignored.decryptMessages(t.Context(), &info, node)
			synctest.Wait()
			log.check(t, "missing_sender_key", "skipped", 0, false)
			if !dispatched || len(ignored.messageRetries) != 0 {
				t.Fatal("skipping group retry changed event dispatch or consumed retry budget")
			}
			want := "Failed to send acknowledgement for message " + info.ID + ": " + ErrNotConnected.Error()
			if strings.Count(strings.Join(ack.warnings, "\n"), want) != 1 {
				t.Fatal("missing ACK attempt for ignored group")
			}
		})
	}
	cli.SynchronousAck = true
	cli.decryptMessages(ctx, &info, &waBinary.Node{Tag: "message", Attrs: waBinary.Attrs{"id": info.ID, "from": chat}, Content: []waBinary.Node{child}})
	recorder.check(t, "missing_sender_key", "send_failed", 1, true)
	cli.handleSenderKeyDistributionMessage(ctx, chat, from, distribution.Serialize())
	plain, _, err := cli.decryptGroupMsg(ctx, &child, from, chat, time.Time{})
	if err != nil || string(plain) != "fixture" {
		t.Fatalf("retry after distribution failed: %v", err)
	}
}

func TestGroupKeyClassification(t *testing.T) {
	for _, tc := range []struct {
		server, kind string
		err          error
		want         bool
	}{
		{types.GroupServer, "skmsg", signalerror.ErrNoSenderKeyForUser, true},
		{types.GroupServer, "skmsg", signalerror.ErrNoSenderKeyStateForID, true},
		{types.BroadcastServer, "skmsg", signalerror.ErrNoSenderKeyForUser, false},
		{types.DefaultUserServer, "skmsg", signalerror.ErrNoSenderKeyForUser, false},
		{types.GroupServer, "pkmsg", signalerror.ErrNoSenderKeyForUser, false},
		{types.GroupServer, "skmsg", errors.New(signalerror.ErrNoSenderKeyForUser.Error()), false},
		{types.GroupServer, "skmsg", signalerror.ErrOldCounter, false},
	} {
		info := types.MessageInfo{MessageSource: types.MessageSource{Chat: types.NewJID("123", tc.server), IsGroup: true}}
		if (groupKeyFailure(&info, tc.kind, fmt.Errorf("wrapped: %w", tc.err)) != "") != tc.want {
			t.Errorf("unexpected classification for %s %s %v", tc.server, tc.kind, tc.err)
		}
	}
}
