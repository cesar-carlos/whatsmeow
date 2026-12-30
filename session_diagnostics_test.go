// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package whatsmeow

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.mau.fi/libsignal/signalerror"
	"google.golang.org/protobuf/proto"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type sessionTestLog struct {
	waLog.Logger
	results []string
}

func (l *sessionTestLog) LogSessionDecryption(scope, reason string, recovered bool) {
	l.results = append(l.results, fmt.Sprintf("%s/%s/%t", scope, reason, recovered))
}

func TestSessionDiagnosticsDelayedMessage(t *testing.T) {
	for _, failCommit := range []bool{false, true} {
		t.Run(fmt.Sprintf("commitFailure=%t", failCommit), func(t *testing.T) {
			mem := &hostedSessionStore{}
			cli := mem.client()
			log := &sessionTestLog{Logger: waLog.Noop}
			cli.Log = log
			peer := (&hostedSessionStore{}).client()
			from := types.NewADJID("20002", types.LIDDomain, 1)
			to := cli.getOwnID()
			bundle, err := nodeToPreKeyBundle(uint32(to.Device), waBinary.Node{Content: hostedTestKeys(cli)})
			if err != nil {
				t.Fatal(err)
			}
			data, err := proto.Marshal(&waE2E.Message{Conversation: proto.String("fixture")})
			if err != nil {
				t.Fatal(err)
			}
			encrypt := func(fresh bool) *waBinary.Node {
				keys := bundle
				if !fresh {
					keys = nil
				}
				enc, _, err := peer.encryptMessageForDevice(t.Context(), data, to, keys, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				return enc
			}
			var delivered int
			cli.AddEventHandler(func(evt any) {
				if _, ok := evt.(*events.Message); ok {
					delivered++
				}
			})
			deliver := func(id string, enc *waBinary.Node) {
				cli.handleEncryptedMessage(t.Context(), &waBinary.Node{
					Tag: "message", Attrs: waBinary.Attrs{"from": from, "id": id, "t": "123", "type": "text"},
					Content: []waBinary.Node{*enc},
				})
			}
			deliver("first", encrypt(true))
			delayed := encrypt(false)
			deliver("fresh", encrypt(true))
			if delivered != 2 || len(log.results) != 0 {
				t.Fatalf("ordinary sessions: delivered=%d results=%v", delivered, log.results)
			}
			if failCommit {
				mem.fail = "commit"
				cli.EnableDecryptedEventBuffer = true
				obs := &observedSessionStore{}
				_, _, err = cli.decryptObservedDM(t.Context(), delayed, from, true, time.Time{}, obs)
				if err == nil || !obs.report(log, &types.MessageInfo{}, err) || !slices.Equal(log.results, []string{"direct/recovery_failed/false"}) {
					t.Fatalf("failed commit: results=%v", log.results)
				}
				return
			}
			deliver("delayed", delayed)
			if delivered != 3 || !slices.Equal(log.results, []string{"direct/previous_session/true"}) {
				t.Fatalf("delayed: delivered=%d results=%v", delivered, log.results)
			}
		})
	}
}

func TestSessionDiagnosticsOutcomes(t *testing.T) {
	log := &sessionTestLog{Logger: waLog.Noop}
	obs := &observedSessionStore{}
	for _, tc := range []struct {
		chat       types.JID
		tag        string
		newsletter bool
		err        error
		want       string
	}{
		{types.StatusBroadcastJID, "message", false, signalerror.ErrNoValidSessions, "personal_status/no_valid_session/false"},
		{types.EmptyJID, "status", false, signalerror.ErrBadMAC, "personal_status/verification_failed/false"},
		{types.EmptyJID, "status", true, signalerror.ErrNoSessionForUser, "newsletter/missing_session/false"},
		{types.NewJID("1", types.GroupServer), "message", false, signalerror.ErrNoValidSessions, "group/no_valid_session/false"},
		{types.NewJID("2", types.BroadcastServer), "message", false, signalerror.ErrNoValidSessions, "broadcast/no_valid_session/false"},
	} {
		info := &types.MessageInfo{StanzaTag: tc.tag, IsNewsletterStatus: tc.newsletter}
		info.Chat = tc.chat
		log.results = nil
		if !obs.report(log, info, fmt.Errorf("private: %w", tc.err)) || !slices.Equal(log.results, []string{tc.want}) {
			t.Fatalf("expected %s, got %v", tc.want, log.results)
		}
	}
	obs.promoted = true
	for _, err := range []error{context.Canceled, context.DeadlineExceeded, ErrEventAlreadyProcessed, signalerror.ErrOldCounter, signalerror.ErrUntrustedIdentity} {
		if obs.report(log, &types.MessageInfo{}, err) {
			t.Fatal("handled unrelated error")
		}
	}
}
