package mcp

import (
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
)

// An assistant answers the owner over MCP: it waits for a message, replies, and is told
// to keep waiting.
func TestAnsweringOverMCP(t *testing.T) {
	hub, s, _ := setup(t)
	p := hub.CreatePage(t, "signups")

	// Nothing yet: an empty list and what to do, not an error.
	var none WaitOut
	into(t, call(t, s, "wait_for_messages", map[string]any{"page": "signups", "seconds": 0}), &none)
	if none.Messages == nil || len(none.Messages) != 0 || !strings.Contains(none.Next, "wait_for_messages again") ||
		!strings.Contains(none.Next, "If page_message woke you, or you have just subscribed to it, stop here") {
		t.Errorf("with nothing to answer: %+v", none)
	}

	// A call that waits is answered when the owner writes.
	type result struct {
		out WaitOut
		at  time.Time
	}
	done := make(chan result, 1)
	go func() {
		var out WaitOut
		into(t, call(t, s, "wait_for_messages", map[string]any{"page": "signups", "seconds": 5}), &out)
		done <- result{out, time.Now()}
	}()
	time.Sleep(100 * time.Millisecond)
	sent, err := hub.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "Why did it drop?"})
	if err != nil {
		t.Fatal(err)
	}
	sentAt := time.Now()
	var got WaitOut
	select {
	case r := <-done:
		got = r.out
		if r.at.Sub(sentAt) > 2*time.Second {
			t.Errorf("the wait took %v after the message was sent", r.at.Sub(sentAt))
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the wait wasn't woken")
	}
	if len(got.Messages) != 1 || got.Messages[0].ID != sent.ID || got.Messages[0].Text != "Why did it drop?" ||
		got.Messages[0].Page != "signups" || !strings.Contains(got.Next, "reply") {
		t.Fatalf("the message: %+v", got)
	}

	var replied ReplyOut
	into(t, call(t, s, "reply", map[string]any{"message_id": sent.ID, "text": "The campaign ended."}), &replied)
	if replied.ReplyTo != sent.ID || replied.Page != "signups" || !strings.Contains(replied.Next, "wait_for_messages again") {
		t.Errorf("the reply: %+v", replied)
	}
	// The tool's answer got lost and the model calls it again: the same reply, stored once.
	var again ReplyOut
	into(t, call(t, s, "reply", map[string]any{"message_id": sent.ID, "text": "The campaign ended."}), &again)
	if again.ID != replied.ID {
		t.Errorf("the same reply sent again: %+v, want the first, %+v", again, replied)
	}
	chat, _ := hub.Pages.ChatOf(t.Context(), "signups", p.ID, 0)
	if len(chat.Messages) != 2 || chat.Messages[1].Text != "The campaign ended." || chat.Waiting != 0 {
		t.Errorf("the owner's chat: %+v", chat)
	}

	// Refusals reach the model as a tool's error, in words it can act on.
	for name, c := range map[string]struct {
		tool string
		args map[string]any
		say  string
	}{
		"a second reply":           {"reply", map[string]any{"message_id": sent.ID, "text": "Again"}, "already answered"},
		"a reply to no message":    {"reply", map[string]any{"message_id": 99999, "text": "Hello"}, "wait_for_messages gives the ids"},
		"waiting on no page":       {"wait_for_messages", map[string]any{"page": "nope", "seconds": 0}, "list_pages"},
		"an action that isn't one": {"wait_for_messages", map[string]any{"page": "signups", "action": "Do It", "seconds": 0}, "action"},
	} {
		res := call(t, s, c.tool, c.args)
		if !res.IsError || !strings.Contains(text(res), c.say) {
			t.Errorf("%s: error %v, %q, want it to say %q", name, res.IsError, text(res), c.say)
		}
	}
}

// The hub's key replaced while an assistant waits: its wait ends with a refusal and takes
// nothing with it.
func TestAWaitOverMCPEndsWhenTheKeyIsReplaced(t *testing.T) {
	hub, s, _ := setup(t)
	p := hub.CreatePage(t, "signups")
	done := make(chan string, 1)
	go func() {
		res, err := s.CallTool(t.Context(), &sdk.CallToolParams{Name: "wait_for_messages", Arguments: map[string]any{"page": "signups", "seconds": 5}})
		if err != nil {
			done <- "error: " + err.Error()
			return
		}
		done <- text(res)
	}()
	time.Sleep(100 * time.Millisecond)
	fresh, err := hub.Store.ReplaceKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	sent, _ := hub.Pages.Send(t.Context(), "signups", pages.SendIn{ID: p.ID, Key: "m-1", Text: "For the new key"})
	select {
	case said := <-done:
		if !strings.Contains(said, "key was replaced") || strings.Contains(said, "For the new key") {
			t.Errorf("the old key's wait said: %s", said)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("the wait didn't end")
	}
	got, err := hub.Pages.Collect(t.Context(), fresh, "signups", pages.CollectIn{})
	if err != nil || len(got) != 1 || got[0].ID != sent.ID {
		t.Errorf("the new key right after: %+v, %v", got, err)
	}
}
