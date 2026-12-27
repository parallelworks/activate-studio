//go:build unix

package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
)

// chatInAddress is the chat ID at the end of a Studio page's address
// (…#chat=ID), as the page writes it.
var chatInAddress = regexp.MustCompile(`#chat=([0-9A-Za-z-]+)$`)

// pikoIDOf is the ID -r was given, or the chat ID at the end of the
// page's address pasted as it is.
func pikoIDOf(arg string) string {
	arg = strings.TrimSpace(arg)
	if m := chatInAddress.FindStringSubmatch(arg); m != nil {
		return m[1]
	}
	return arg
}

// keptChat is what piko in a terminal reads of a chat in the Studio's
// record of chats: its ID, where its piko session is, and what answers it.
type keptChat struct {
	ID       string                  `json:"id"`
	Engine   string                  `json:"engine"`
	Messages []conversations.Message `json:"messages"`
	PWCode   *struct {
		Site        string `json:"site"`
		Session     string `json:"session"`
		Relay       bool   `json:"relay"`
		Machine     string `json:"machine"`
		MachineName string `json:"machineName"`
		Continued   bool   `json:"continued"`
	} `json:"pwcode"`
}

// answeredBy is what answers the chat, as the Studio decides it
// (conversations.Conversation.AnsweredBy).
func (c keptChat) answeredBy() string {
	conv := conversations.Conversation{Engine: c.Engine, Messages: c.Messages}
	if c.PWCode != nil && c.PWCode.Continued {
		conv.PWCode = &conversations.PWCodeLink{Continued: true}
	}
	return conv.AnsweredBy()
}

// errPikoNotYet: piko has not answered in the chat, as where its only
// message was refused, so the chat has no piko session to continue.
var errPikoNotYet = errors.New("piko has not answered in this chat yet, so there is nothing to continue. Send a message in it in the Studio, or start piko with `activate-studio piko`.")

// errNoSuchChat: the Studio's record of chats has no chat by that ID.
var errNoSuchChat = errors.New("no such chat")

// pikoChatSession is the piko session of chat id in the Studio's record of
// chats (conversations.json in indexBase), read only, whether the Studio
// is open or not. errNoSuchChat where the record has no such chat (or
// there is no record); otherwise an error that says why the chat is not
// opened here: the Studio answered it, piko has not answered in it yet,
// or its session is on another machine.
func pikoChatSession(indexBase, id string) (string, error) {
	b, err := os.ReadFile(filepath.Join(indexBase, "conversations.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "", errNoSuchChat
	}
	if err != nil {
		return "", errors.New("The Studio's chats cannot be read: " + err.Error())
	}
	var all []keptChat
	if err := json.Unmarshal(b, &all); err != nil {
		return "", errors.New("The Studio's chats cannot be read: " + err.Error())
	}
	for _, c := range all {
		if c.ID != id {
			continue
		}
		l := c.PWCode
		if l == nil || l.Session == "" {
			if by := c.answeredBy(); by != "pwcode" && by != "" {
				return "", errors.New("This chat was answered by the Studio, not by piko.")
			}
			return "", errPikoNotYet
		}
		if l.Relay || (l.Site != "" && l.Site != agentsites.Local) {
			where := l.MachineName
			if where == "" {
				where = l.Machine
			}
			if where == "" {
				where = strings.TrimPrefix(l.Site, "relay:")
			}
			return "", errors.New("This chat's piko session (" + l.Session + ") is on " + where + ", not on this computer, so it is not opened here.")
		}
		return l.Session, nil
	}
	return "", errNoSuchChat
}
