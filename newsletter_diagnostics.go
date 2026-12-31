package whatsmeow

import (
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

// NewsletterIssueLogger receives only bounded categories. It does not handle
// ACKs or event delivery. In particular, no deletion is inferred from silence.
type NewsletterIssueLogger interface {
	LogNewsletterIssue(stanza, edit, reason string)
}

func (cli *Client) reportNewsletterIssue(info *types.MessageInfo, content any, malformed bool) {
	stanza := "unknown"
	switch info.StanzaTag {
	case "message", "status":
		stanza = info.StanzaTag
	}
	edit := "unknown"
	switch info.Edit {
	case types.EditAttributeEmpty:
		edit = "none"
	case types.EditAttributeMessageEdit, types.EditAttributeAdminEdit:
		edit = "edit"
	case types.EditAttributeSenderRevoke, types.EditAttributeAdminRevoke:
		edit = "revoke"
	}
	reason := "unexpected_type"
	switch content.(type) {
	case nil:
		reason = "missing_content"
	case []waBinary.Node:
		reason = "nested_content"
	}
	if malformed {
		reason = "invalid_protobuf"
	}
	if observer, ok := cli.Log.(NewsletterIssueLogger); ok {
		observer.LogNewsletterIssue(stanza, edit, reason)
		return
	}
	write := cli.Log.Warnf
	if stanza == "message" && edit == "revoke" && reason == "missing_content" {
		write = cli.Log.Debugf
	}
	write("Newsletter skipped stanza=%s edit=%s reason=%s", stanza, edit, reason)
}
