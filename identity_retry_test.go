package whatsmeow

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.mau.fi/libsignal/ecc"
	"go.mau.fi/libsignal/keys/identity"
	"go.mau.fi/libsignal/keys/prekey"
	"go.mau.fi/libsignal/signalerror"
	"go.mau.fi/libsignal/util/optional"

	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/keys"
	waLog "go.mau.fi/whatsmeow/util/log"
)

var errIdentityTestCommit = errors.New("private transaction detail")

// One synthetic peer per device, no network or persistent keys.
type identityRetryStore struct {
	store.NoopStore
	session []byte
	known   *[32]byte
	clears  int
	fail    string
}

func (s *identityRetryStore) IsTrustedIdentity(_ context.Context, _ string, key [32]byte) (bool, error) {
	return s.known == nil || *s.known == key, nil
}

func (s *identityRetryStore) PutIdentity(_ context.Context, _ string, key [32]byte) error {
	s.known = &key
	return nil
}

func (s *identityRetryStore) DeleteIdentity(context.Context, string) error {
	s.clears++
	if s.fail == "clear" {
		return errors.New("private store detail")
	}
	if s.fail != "retry" {
		s.known = nil
	}
	return nil
}

func (s *identityRetryStore) PutSession(_ context.Context, _ string, data []byte) error {
	s.session = data
	return nil
}

func (s *identityRetryStore) GetSession(context.Context, string) ([]byte, error) {
	return s.session, nil
}

func (s *identityRetryStore) DoDecryptionTxn(ctx context.Context, fn func(context.Context) error) error {
	if err := fn(ctx); err != nil {
		return err
	}
	if s.fail == "commit" {
		return errIdentityTestCommit
	}
	return nil
}

func (s *identityRetryStore) device() *store.Device {
	d := &store.Device{RegistrationID: 1, IdentityKey: keys.NewKeyPair(), Identities: s, Sessions: s, EventBuffer: s, PreKeys: s}
	d.SignedPreKey = d.IdentityKey.CreateSignedPreKey(1)
	return d
}

func TestIncomingPreKeyIdentityOutcome(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		auto, changed, buffer bool
		fail                  string
	}{
		{"unchanged", true, false, false, ""},
		{"strict", false, true, false, ""},
		{"recovered", true, true, false, ""},
		{"buffered", true, true, true, ""},
		{"clear failed", true, true, false, "clear"},
		{"still untrusted", true, true, false, "retry"},
		{"commit failed", true, true, true, "commit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			from := types.NewJID("10001", types.DefaultUserServer)
			to := types.NewJID("10002", types.DefaultUserServer)
			alice := &Client{Store: (&identityRetryStore{}).device(), Log: waLog.Noop}
			mem := &identityRetryStore{fail: tc.fail}
			if tc.changed {
				mem.known = keys.NewKeyPair().Pub
			}
			bob := mem.device()
			key := bob.SignedPreKey
			bundle := prekey.NewBundle(bob.RegistrationID, uint32(to.Device), optional.NewEmptyUint32(), key.KeyID,
				nil, ecc.NewDjbECPublicKey(*key.Pub), *key.Signature,
				identity.NewKey(ecc.NewDjbECPublicKey(*bob.IdentityKey.Pub)))
			node, _, err := alice.encryptMessageForDevice(ctx, []byte("fixture"), to, bundle, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			log := &encryptNotificationLog{Logger: waLog.Noop}
			client := &Client{Store: bob, Log: log, AutoTrustIdentity: tc.auto, EnableDecryptedEventBuffer: tc.buffer}
			changed := make(chan *events.IdentityChange, 1)
			client.AddEventHandler(func(evt any) {
				if v, ok := evt.(*events.IdentityChange); ok {
					changed <- v
				}
			})
			plain, _, err := client.decryptDM(ctx, node, from, true, time.Time{})
			retry := tc.auto && tc.changed
			failed := tc.fail != "" || (!tc.auto && tc.changed)
			if (err != nil) != failed || (!failed && string(plain) != "fixture") {
				t.Fatalf("unexpected decrypt result: %v", err)
			}
			if (!tc.auto || tc.fail == "retry") && !errors.Is(err, signalerror.ErrUntrustedIdentity) {
				t.Fatal("expected original trust error")
			}
			if tc.fail == "commit" && !errors.Is(err, errIdentityTestCommit) {
				t.Fatal("expected transaction error")
			}
			if retry {
				if mem.clears != 1 {
					t.Fatalf("clears=%d", mem.clears)
				}
				if tc.fail != "clear" {
					select {
					case evt := <-changed:
						if evt.JID != from || !evt.Implicit {
							t.Fatal("wrong identity change")
						}
					case <-time.After(2 * time.Second):
						t.Fatal("missing identity change")
					}
				}
			} else if mem.clears != 0 {
				t.Fatal("unexpected identity reset")
			}
			if retry && !failed {
				if len(log.info) != 1 || log.info[0] != "Sender identity changed: prekey decryption succeeded on retry" || len(log.warnings) != 0 {
					t.Fatal("expected only a sanitized recovery notice")
				}
			} else if retry {
				if len(log.warnings) != 1 || log.warnings[0] != "Sender identity changed: prekey recovery failed" || len(log.info) != 0 {
					t.Fatal("expected a sanitized failure warning")
				}
			} else if len(log.warnings)+len(log.info) != 0 {
				t.Fatal("unexpected automatic recovery diagnostic")
			}
		})
	}
}
