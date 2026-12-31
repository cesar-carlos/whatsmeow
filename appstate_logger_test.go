package whatsmeow

import (
	"testing"

	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/store"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type progressReceiver struct {
	waLog.Logger
	calls int
}

func (l *progressReceiver) LogAppStateProgress(appstate.WAPatchName, uint64, appstate.ProgressResult) {
	l.calls++
}

type moduleReceiver struct {
	*progressReceiver
	module *progressReceiver
}

func (l *moduleReceiver) Sub(name string) waLog.Logger {
	if name == "AppState" {
		return l.module
	}
	return l.Logger.Sub(name)
}

func TestAppStateLoggerInheritance(t *testing.T) {
	root := &progressReceiver{Logger: waLog.Noop}
	module := &progressReceiver{Logger: waLog.Noop}
	for _, log := range []waLog.Logger{root, &moduleReceiver{root, module}} {
		cli := NewClient(&store.Device{}, log)
		observer, ok := cli.appStateProc.Log.(appstate.ProgressLogger)
		if !ok {
			t.Fatal("lost progress observer")
		}
		observer.LogAppStateProgress(appstate.WAPatchRegularLow, 1, appstate.ProgressStored)
	}
	if root.calls != 1 || module.calls != 1 {
		t.Fatal("incorrect observer precedence")
	}
	if _, ok := NewClient(&store.Device{}, nil).appStateProc.Log.(appstate.ProgressLogger); ok {
		t.Fatal("unexpected opt-in")
	}
}
