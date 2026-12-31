package appstate

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.mau.fi/whatsmeow/proto/waServerSync"
	"go.mau.fi/whatsmeow/store"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type progressEvent struct {
	name    WAPatchName
	version uint64
	result  ProgressResult
}

type progressLog struct {
	waLog.Logger
	events []progressEvent
}

func (l *progressLog) LogAppStateProgress(name WAPatchName, version uint64, result ProgressResult) {
	l.events = append(l.events, progressEvent{name, version, result})
}

type progressStore struct {
	store.AppStateStore
	fail bool
}

func (s *progressStore) PutAppStateVersion(context.Context, string, uint64, [128]byte) error {
	return nil
}

func (s *progressStore) DeleteAppStateMutationMACs(context.Context, string, [][]byte) error {
	return nil
}

func (s *progressStore) PutAppStateMutationMACs(context.Context, string, uint64, []store.AppStateMutationMAC) error {
	if s.fail {
		return errors.New("write failed")
	}
	return nil
}

func TestAppStateProgress(t *testing.T) {
	const name = WAPatchRegularLow
	log := &progressLog{Logger: waLog.Noop}
	db := &progressStore{}
	p := NewProcessor(&store.Device{AppState: db}, log)
	keys := expandAppStateKeys([]byte("test fixture"))
	p.keyCache[""] = keys
	initial := HashState{Version: 1, Hash: [128]byte{1}}
	patch := func(v uint64, mismatch bool) *waServerSync.SyncdPatch {
		state := initial
		state.Version = v
		if mismatch {
			state.Hash[0] = 2
		}
		item := &waServerSync.SyncdPatch{Version: &waServerSync.SyncdVersion{Version: &v}, SnapshotMAC: state.generateSnapshotMAC(name, keys.SnapshotMAC)}
		item.PatchMAC = generatePatchMAC(item, name, keys.PatchMAC, v)
		return item
	}
	invalid := patch(4, false)
	invalid.PatchMAC = nil
	list := &PatchList{Name: name, Patches: []*waServerSync.SyncdPatch{patch(2, true), patch(3, false), invalid}}
	_, state, err := p.DecodePatches(t.Context(), list, initial, true)
	want := []progressEvent{{name, 2, ProgressMismatch}, {name, 3, ProgressStored}, {name, 3, ProgressFailed}}
	if !errors.Is(err, ErrMismatchingPatchMAC) || state.Version != 3 || !slices.Equal(log.events, want) {
		t.Fatalf("wrong partial outcome %v %v", log.events, err)
	}
	log.events = nil
	list.Patches = list.Patches[:1]
	db.fail = true
	_, _, err = p.DecodePatches(t.Context(), list, initial, true)
	if err == nil || !slices.Equal(log.events, []progressEvent{{name, 1, ProgressFailed}}) {
		t.Fatal("premature progress before final store")
	}
	db.fail = false
	log.events = nil
	list.Patches = []*waServerSync.SyncdPatch{patch(3, true)}
	_, _, err = p.DecodePatches(t.Context(), list, initial, true)
	if !errors.Is(err, ErrMismatchingLTHash) || !slices.Equal(log.events, []progressEvent{{name, 1, ProgressFailed}}) {
		t.Fatal("gap was accepted")
	}
	log.events = nil
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = p.DecodePatches(ctx, list, initial, true)
	if err == nil || len(log.events) != 0 {
		t.Fatal("reported canceled failure")
	}
	list.Patches = nil
	list.Snapshot = &waServerSync.SyncdSnapshot{Version: patch(4, false).Version, Mac: patch(4, false).SnapshotMAC}
	_, _, err = p.DecodePatches(t.Context(), list, initial, true)
	if err != nil || !slices.Equal(log.events, []progressEvent{{name, 4, ProgressSnapshot}}) {
		t.Fatal("snapshot was not reported")
	}
}
