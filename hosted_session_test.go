package whatsmeow

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// Record the address used by the real session store adapter, using one synthetic peer.
type hostedSessionStore struct {
	identityRetryStore
	checked, stored string
	lidLookups      int
}

func (s *hostedSessionStore) HasSession(_ context.Context, address string) (bool, error) {
	s.checked = address
	return s.session != nil && address == s.stored, nil
}

func (s *hostedSessionStore) PutSession(ctx context.Context, address string, data []byte) error {
	s.stored = address
	return s.identityRetryStore.PutSession(ctx, address, data)
}

func (s *hostedSessionStore) GetLIDForPN(_ context.Context, pn types.JID) (types.JID, error) {
	s.lidLookups++
	return types.JID{User: "20002", Server: types.HiddenUserServer, Device: pn.Device}, nil
}

func (s *hostedSessionStore) client() *Client {
	device := s.device()
	device.ID = new(types.NewADJID("10001", types.WhatsAppDomain, 1))
	device.LID = types.NewADJID("20001", types.LIDDomain, 1)
	device.Sessions = s
	device.LIDs = s
	cli := NewClient(device, nil)
	cli.SynchronousAck = true
	return cli
}

func hostedTestKeys(cli *Client) []waBinary.Node {
	return []waBinary.Node{
		{Tag: "registration", Content: []byte{0, 0, 0, 1}},
		{Tag: "keys", Content: []waBinary.Node{
			{Tag: "identity", Content: cli.Store.IdentityKey.Pub[:]},
			preKeyToNode(cli.Store.SignedPreKey),
		}},
	}
}

func TestHostedPreKeyResponse(t *testing.T) {
	from := types.NewADJID("20001", types.HostedLIDDomain, 99)
	public := types.NewADJID("20001", types.LIDDomain, 99)
	node := &waBinary.Node{Attrs: waBinary.Attrs{"from": from}}
	sender := sessionSender(public, node)
	keys := hostedTestKeys((&hostedSessionStore{}).client())
	bundle, err := nodeToPreKeyBundle(uint32(from.Device), waBinary.Node{Content: keys})
	if err != nil {
		t.Fatal(err)
	}
	response := map[types.JID]preKeyResp{from: {bundle: bundle}}
	fetch := func(_ context.Context, devices []types.JID) (map[types.JID]preKeyResp, error) {
		if len(devices) != 1 || devices[0] != from {
			t.Fatal("did not request the original hosted device")
		}
		return response, nil
	}
	if got, err := fetchRetryPreKey(t.Context(), sender, fetch); err != nil || got != bundle {
		t.Fatalf("hosted response was not matched: %v", err)
	}
	for _, other := range []types.JID{
		public,
		types.NewADJID("20001", types.HostedLIDDomain, 98),
		types.NewADJID("20002", types.HostedLIDDomain, 99),
	} {
		response = map[types.JID]preKeyResp{other: {bundle: bundle}}
		if got, err := fetchRetryPreKey(t.Context(), sender, fetch); err == nil || got != nil {
			t.Fatal("accepted a bundle for a different address")
		}
	}
	response = map[types.JID]preKeyResp{from: {err: context.Canceled}}
	if _, err := fetchRetryPreKey(t.Context(), sender, fetch); !errors.Is(err, context.Canceled) {
		t.Fatal("lost the per-device error")
	}
}

func TestHostedSessionSenderMismatch(t *testing.T) {
	sender := types.NewADJID("20001", types.LIDDomain, 99)
	for _, from := range []types.JID{
		types.NewADJID("20001", types.HostedLIDDomain, 98),
		types.NewADJID("20002", types.HostedLIDDomain, 99),
		types.NewADJID("20001", types.HostedDomain, 99),
		types.NewJID("30001", types.GroupServer),
		types.StatusBroadcastJID,
		types.EmptyJID,
	} {
		node := &waBinary.Node{Attrs: waBinary.Attrs{"from": from, "participant": sender}}
		if sessionSender(sender, node) != sender {
			t.Fatal("unrelated source replaced the participant address")
		}
	}
}

func TestHostedRetrySession(t *testing.T) {
	for _, tc := range []struct {
		name         string
		from, public types.JID
		own          bool
	}{
		{"linked LID", types.NewADJID("20001", types.HostedLIDDomain, 99), types.NewADJID("20001", types.LIDDomain, 99), true},
		{"remote PN", types.NewADJID("10002", types.HostedDomain, 99), types.NewADJID("10002", types.WhatsAppDomain, 99), false},
		{"ordinary LID", types.NewADJID("20002", types.LIDDomain, 99), types.NewADJID("20002", types.LIDDomain, 99), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			mem := &hostedSessionStore{}
			cli := mem.client()
			retry := waBinary.Node{Tag: "retry", Attrs: waBinary.Attrs{"id": "test", "t": "123", "count": "1"}}
			node := &waBinary.Node{
				Tag:     "receipt",
				Attrs:   waBinary.Attrs{"from": tc.from, "type": "retry", "t": "123", "id": "test"},
				Content: []waBinary.Node{retry},
			}
			chat := tc.public.ToNonAD()
			if tc.own {
				chat = types.NewJID("20003", types.HiddenUserServer)
				node.Attrs["recipient"] = chat
			}
			receipt, _, err := cli.parseReceipt(node)
			if err != nil {
				t.Fatal(err)
			}
			if err = cli.addRecentMessage(ctx, chat, "test", &waE2E.Message{Conversation: proto.String("fixture")}, nil); err != nil {
				t.Fatal(err)
			}
			// Without inline keys, a disconnected client stops at the prekey request.
			err = cli.handleRetryReceipt(ctx, receipt, node)
			if !errors.Is(err, ErrNotConnected) {
				t.Fatalf("expected offline prekey request, got %v", err)
			}
			if mem.checked != tc.from.SignalAddress().String() || cli.sessionRecreateHistory[tc.from].IsZero() {
				t.Errorf("session lookup used %q instead of the original device", mem.checked)
			}

			// With inline keys, encryption finishes before the disconnected send.
			node.Content = append([]waBinary.Node{retry}, hostedTestKeys((&hostedSessionStore{}).client())...)
			err = cli.handleRetryReceipt(ctx, receipt, node)
			if !errors.Is(err, ErrNotConnected) || mem.stored != tc.from.SignalAddress().String() || mem.lidLookups != 0 {
				t.Errorf("retry session=%q PN lookups=%d error=%v", mem.stored, mem.lidLookups, err)
			}
			if receipt.Sender != tc.public || receipt.Chat != chat || receipt.IsFromMe != tc.own || node.Attrs["from"] != tc.from {
				t.Fatal("public receipt or original sender changed")
			}
		})
	}
}

func TestHostedIncomingSession(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		from, public, session types.JID
		lookups               int
	}{
		{"hosted PN", types.NewADJID("10002", types.HostedDomain, 99), types.NewADJID("10002", types.WhatsAppDomain, 99), types.NewADJID("10002", types.HostedDomain, 99), 0},
		{"hosted LID", types.NewADJID("20002", types.HostedLIDDomain, 99), types.NewADJID("20002", types.LIDDomain, 99), types.NewADJID("20002", types.HostedLIDDomain, 99), 0},
		{"ordinary PN", types.NewADJID("10002", types.WhatsAppDomain, 99), types.NewADJID("10002", types.WhatsAppDomain, 99), types.NewADJID("20002", types.LIDDomain, 99), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := &hostedSessionStore{}
			cli := mem.client()
			peer := (&hostedSessionStore{}).client()
			to := cli.getOwnID()
			bundle, err := nodeToPreKeyBundle(uint32(to.Device), waBinary.Node{Content: hostedTestKeys(cli)})
			if err != nil {
				t.Fatal(err)
			}
			data, err := proto.Marshal(&waE2E.Message{Conversation: proto.String("fixture")})
			if err != nil {
				t.Fatal(err)
			}
			enc, _, err := peer.encryptMessageForDevice(t.Context(), data, to, bundle, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			var received *events.Message
			cli.AddEventHandler(func(evt any) {
				if msg, ok := evt.(*events.Message); ok {
					received = msg
				}
			})
			node := &waBinary.Node{
				Tag:     "message",
				Attrs:   waBinary.Attrs{"from": tc.from, "id": "test", "t": "123", "type": "text"},
				Content: []waBinary.Node{*enc},
			}
			cli.handleEncryptedMessage(t.Context(), node)
			if mem.stored != tc.session.SignalAddress().String() || mem.lidLookups != tc.lookups {
				t.Errorf("incoming session=%q PN lookups=%d", mem.stored, mem.lidLookups)
			}
			if received == nil || received.Info.Sender != tc.public || received.Info.Chat != tc.public.ToNonAD() {
				t.Fatal("missing message or incorrect public sender")
			}
		})
	}
}
