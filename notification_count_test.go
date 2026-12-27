package whatsmeow

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

type encryptNotificationLog struct {
	waLog.Logger
	debug, info, warnings []string
}

func (l *encryptNotificationLog) Debugf(format string, args ...any) {
	l.debug = append(l.debug, fmt.Sprintf(format, args...))
}

func (l *encryptNotificationLog) Infof(format string, args ...any) {
	l.info = append(l.info, fmt.Sprintf(format, args...))
}

func (l *encryptNotificationLog) Warnf(format string, args ...any) {
	l.warnings = append(l.warnings, fmt.Sprintf(format, args...))
}

func TestServerEncryptNotificationCounts(t *testing.T) {
	pq := waBinary.Node{Tag: "pq_count"}
	count := waBinary.Node{Tag: "count", Attrs: waBinary.Attrs{"value": strconv.Itoa(MinPreKeyCount + 1)}}
	for _, tc := range []struct {
		name     string
		children []waBinary.Node
		want     string
	}{
		{"empty pq marker", []waBinary.Node{pq}, "debug"},
		{"empty pq child list", []waBinary.Node{{Tag: "pq_count", Content: []waBinary.Node{}}}, "debug"},
		{"regular count", []waBinary.Node{count}, "info"},
		{"both", []waBinary.Node{pq, count}, "info"},
		{"invalid regular count", []waBinary.Node{pq, {Tag: "count", Attrs: waBinary.Attrs{"value": "bad"}}}, "warn"},
		{"missing value", []waBinary.Node{{Tag: "count"}}, "warn"},
		{"no children", nil, "warn"},
		{"unrecognized sibling", []waBinary.Node{pq, {Tag: "other"}}, "warn"},
		{"duplicate marker", []waBinary.Node{pq, pq}, "warn"},
		{"unexpected attributes", []waBinary.Node{{Tag: "pq_count", Attrs: waBinary.Attrs{"value": "1"}}}, "warn"},
		{"unexpected content", []waBinary.Node{{Tag: "pq_count", Content: []byte("test")}}, "warn"},
		{"unexpected child", []waBinary.Node{{Tag: "pq_count", Content: []waBinary.Node{count}}}, "warn"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &encryptNotificationLog{Logger: waLog.Noop}
			client := &Client{Log: log}
			client.handleEncryptNotification(t.Context(), &waBinary.Node{
				Tag:     "notification",
				Attrs:   waBinary.Attrs{"from": types.ServerJID, "type": "encrypt", "id": "fixture-id"},
				Content: tc.children,
			})
			if len(log.debug)+len(log.info)+len(log.warnings) != 1 {
				t.Fatal("expected one diagnostic")
			}
			switch tc.want {
			case "debug":
				if len(log.debug) != 1 || !strings.Contains(log.debug[0], "pq_count") || strings.Contains(log.debug[0], "fixture-id") {
					t.Fatal("expected a pq_count debug diagnostic without the notification ID")
				}
			case "info":
				if len(log.info) != 1 || !strings.HasPrefix(log.info[0], "Got prekey count") {
					t.Fatal("regular count was not processed")
				}
			case "warn":
				if len(log.warnings) != 1 || !strings.Contains(log.warnings[0], "number of OTKs") {
					t.Fatal("missing warning for invalid count")
				}
			}
		})
	}
}
