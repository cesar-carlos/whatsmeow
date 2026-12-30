// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at http://mozilla.org/MPL/2.0/.

package whatsmeow

import (
	"context"
	"errors"
	"slices"

	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/signalerror"
	"go.mau.fi/libsignal/state/record"
	signalStore "go.mau.fi/libsignal/state/store"

	"go.mau.fi/whatsmeow/types"
)

// SessionDecryptionLogger is an optional extension of the client's logger.
// It receives only fixed classifications, never addresses, IDs, errors or key
// material. Ordinary successful decryptions and buffered replays are silent.
type SessionDecryptionLogger interface {
	LogSessionDecryption(scope, reason string, recovered bool)
}

// observedSessionStore lives for one incoming encrypted element. libsignal
// v0.2.3 promotes the exact archived state on fallback. A new prekey session
// can also change the current state, so a changed pointer alone isn't enough.
type observedSessionStore struct {
	signalStore.SignalProtocol
	current  *record.State
	previous []*record.State
	promoted bool
}

func (s *observedSessionStore) LoadSession(ctx context.Context, addr *protocol.SignalAddress) (*record.Session, error) {
	rec, err := s.SignalProtocol.LoadSession(ctx, addr)
	s.promoted, s.current, s.previous = false, nil, nil
	if err == nil && rec != nil {
		// The library can rearrange the slice in place. Copy references only.
		s.current = rec.SessionState()
		s.previous = slices.Clone(rec.PreviousSessionStates())
	}
	return rec, err
}

func (s *observedSessionStore) StoreSession(ctx context.Context, addr *protocol.SignalAddress, rec *record.Session) error {
	s.promoted = rec.SessionState() != s.current && slices.Contains(s.previous, rec.SessionState())
	return s.SignalProtocol.StoreSession(ctx, addr, rec)
}

func decryptionScope(info *types.MessageInfo) string {
	switch {
	case info.IsNewsletterStatus || info.Chat.Server == types.NewsletterServer:
		return "newsletter"
	case info.StanzaTag == "status" || info.Chat == types.StatusBroadcastJID:
		return "personal_status"
	case info.Chat.Server == types.GroupServer:
		return "group"
	case info.Chat.Server == types.BroadcastServer:
		return "broadcast"
	default:
		return "direct"
	}
}

// Report only after the store transaction and unpadding have finished. Leave
// duplicate, cancellation, identity and other errors to their existing handlers.
func (s *observedSessionStore) report(log SessionDecryptionLogger, info *types.MessageInfo, err error) bool {
	switch {
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded),
		errors.Is(err, ErrEventAlreadyProcessed), errors.Is(err, signalerror.ErrOldCounter),
		errors.Is(err, signalerror.ErrUntrustedIdentity):
		return false
	case err == nil && s.promoted:
		log.LogSessionDecryption(decryptionScope(info), "previous_session", true)
	case s.promoted:
		log.LogSessionDecryption(decryptionScope(info), "recovery_failed", false)
	case errors.Is(err, signalerror.ErrNoValidSessions):
		log.LogSessionDecryption(decryptionScope(info), "no_valid_session", false)
	case errors.Is(err, signalerror.ErrNoSessionForUser):
		log.LogSessionDecryption(decryptionScope(info), "missing_session", false)
	case errors.Is(err, signalerror.ErrBadMAC):
		log.LogSessionDecryption(decryptionScope(info), "verification_failed", false)
	default:
		return false
	}
	return true
}
