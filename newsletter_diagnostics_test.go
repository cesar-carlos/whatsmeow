package whatsmeow

import (
	"context"
	"strings"
	"testing"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func TestNewsletterIssueShapes(t *testing.T) {
	for _, tag := range []string{"message", "status"} {
		for _, tc := range []struct {
			name                                   string
			content                                any
			wantEvent, wantNonBytes, wantMalformed int
		}{
			{"nil", nil, 0, 1, 0},
			{"string", "private-value", 0, 1, 0},
			{"children", []waBinary.Node{{Tag: "meta"}}, 0, 1, 0},
			{"empty_bytes", []byte{}, 1, 0, 0},
			{"bad_protobuf", []byte{0xff}, 0, 0, 1},
		} {
			t.Run(tag+"/"+tc.name, func(t *testing.T) {
				own := types.NewJID("101", types.DefaultUserServer)
				log := &statusAckLogger{Logger: waLog.Noop}
				cli := NewClient(&store.Device{ID: &own}, log)
				cli.SynchronousAck = true
				got := 0
				cli.AddEventHandler(func(evt any) {
					if _, ok := evt.(*events.Message); ok {
						got++
					}
				})
				cli.nodeHandlers[tag](context.Background(), &waBinary.Node{
					Tag:     tag,
					Attrs:   waBinary.Attrs{"from": types.NewJID("202", types.NewsletterServer), "id": "fixture", "type": "text", "t": "1700000001"},
					Content: []waBinary.Node{{Tag: "plaintext", Content: tc.content}},
				})
				nonBytes, decodeFail, ack := 0, 0, 0
				for _, s := range log.warnings {
					if strings.Contains(s, "Newsletter skipped") && !strings.Contains(s, "invalid_protobuf") {
						nonBytes++
					}
					if strings.Contains(s, "private") || strings.Contains(s, "@newsletter") {
						t.Fatal("unsafe diagnostic")
					}
					if strings.Contains(s, "invalid_protobuf") {
						decodeFail++
					}
					if strings.Contains(s, "Failed to send acknowledgement") {
						ack++
					}
				}
				if got != tc.wantEvent || nonBytes != tc.wantNonBytes || decodeFail != tc.wantMalformed || ack != 1 {
					t.Errorf("messages=%d typeWarn=%d decodeFail=%d ackAttempts=%d", got, nonBytes, decodeFail, ack)
				}
			})
		}
	}
}

type newsletterCapture struct {
	waLog.Logger
	got []string
}

func (l *newsletterCapture) LogNewsletterIssue(tag, edit, reason string) {
	l.got = append(l.got, tag+" "+edit+" "+reason)
}

func TestNewsletterRevokeDiagnostic(t *testing.T) {
	log := &statusAckLogger{Logger: waLog.Noop}
	cli := &Client{Log: log}
	info := &types.MessageInfo{StanzaTag: "message", Edit: types.EditAttributeAdminRevoke}
	node := &waBinary.Node{Content: []waBinary.Node{{Tag: "plaintext"}}}
	if cli.handlePlaintextMessage(t.Context(), info, node) || len(log.warnings) != 0 {
		t.Fatal("unexpected revoke warning or ACK cancellation")
	}
	info.StanzaTag = "status"
	cli.handlePlaintextMessage(t.Context(), info, node)
	if len(log.warnings) != 1 {
		t.Fatal("status warning hidden")
	}
	capture := &newsletterCapture{Logger: waLog.Noop}
	cli.Log = capture
	info.StanzaTag = "message"
	cli.handlePlaintextMessage(t.Context(), info, node)
	info.Edit = types.EditAttributeAdminEdit
	cli.reportNewsletterIssue(info, []waBinary.Node{}, false)
	info.Edit = "private-edit"
	info.StanzaTag = "private-tag"
	cli.reportNewsletterIssue(info, "private", false)
	if strings.Join(capture.got, ",") != "message revoke missing_content,message edit nested_content,unknown unknown unexpected_type" {
		t.Fatal("incorrect classifications")
	}
}
