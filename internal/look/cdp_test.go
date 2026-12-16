package look

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// sendEvent writes one event as the browser would, with params of about n bytes.
func sendEvent(t *testing.T, w io.Writer, n int) {
	t.Helper()
	msg := fmt.Sprintf(`{"method":"Runtime.consoleAPICalled","params":{"text":"%s"}}`, strings.Repeat("x", n)) + "\x00"
	if _, err := io.WriteString(w, msg); err != nil {
		t.Fatal(err)
	}
}

// A browser that reports faster than the render takes the reports fills a queue of a set
// size, then the connection ends with ErrTooBig: the hub's memory doesn't fill instead.
func TestTheBrowsersReportsAreBounded(t *testing.T) {
	r, w := io.Pipe()
	c := newConn(r, io.Discard)
	var sent atomic.Int32
	go func() { // the browser, reporting until nothing reads
		msg := fmt.Sprintf(`{"method":"Runtime.consoleAPICalled","params":{"text":"%s"}}`, strings.Repeat("x", 1<<20)) + "\x00"
		for {
			if _, err := io.WriteString(w, msg); err != nil {
				return
			}
			sent.Add(1)
		}
	}()
	t.Cleanup(func() { _ = r.Close() }) // ends the browser's last write
	// The wait only catches a queue that never fills: with the race detector on a slow
	// machine, reading 64 events of 1 MB can take several seconds.
	select {
	case <-c.done:
	case <-time.After(60 * time.Second):
		t.Fatalf("after %d events of 1 MB, the connection is still open", sent.Load())
	}
	if _, err := c.next(t.Context()); !errors.Is(err, ErrTooBig) {
		t.Errorf("next: %v", err)
	}
	if err := c.call(t.Context(), "", "Page.enable", nil, nil); !errors.Is(err, ErrTooBig) {
		t.Errorf("call: %v", err)
	}
	if n := int(sent.Load()); n > maxQueued/(1<<20)+2 {
		t.Errorf("%d events of 1 MB were taken before it ended", n)
	}
}

// Events taken leave the queue's count, so a render that keeps up is never stopped.
func TestAQueueThatIsTakenNeverFills(t *testing.T) {
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	c := newConn(r, io.Discard)
	for range maxQueued/(1<<20) + 20 {
		sendEvent(t, w, 1<<20)
		if _, err := c.next(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// A render that has ended takes no more events, even with some waiting.
func TestNextStopsFirst(t *testing.T) {
	r, w := io.Pipe()
	t.Cleanup(func() { _ = w.Close() })
	c := newConn(r, io.Discard)
	sendEvent(t, w, 10)
	sendEvent(t, w, 10)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.next(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
}

// A render waiting for its page to be attached hears at once that the browser went away,
// or that setting it up failed: it doesn't wait out its time.
func TestWaitingForThePageEndsWithTheBrowser(t *testing.T) {
	for name, end := range map[string]func(r *rendering, w *io.PipeWriter){
		"the browser went away": func(_ *rendering, w *io.PipeWriter) { _ = w.Close() },
		"setting it up failed":  func(r *rendering, _ *io.PipeWriter) { r.stop(errors.New("a page of the page couldn't be watched")) },
	} {
		t.Run(name, func(t *testing.T) {
			pr, pw := io.Pipe()
			t.Cleanup(func() { _ = pw.Close() })
			r := &rendering{c: newConn(pr, io.Discard), pages: map[string]string{}, ours: map[string]bool{},
				attached: make(chan struct{}, 1), dead: make(chan struct{})}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := r.waitPage(ctx, "the page")
				done <- err
			}()
			time.Sleep(100 * time.Millisecond)
			end(r, pw)
			select {
			case err := <-done:
				if err == nil || errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("got %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("still waiting")
			}
		})
	}
}

// What a page logs is made plain: no control or direction characters reach a terminal.
func TestWhatAPageSaysIsMadePlain(t *testing.T) {
	r := &rendering{}
	r.note(true, "\x1b[2J\x1b]0;title\x07cleared \u202eevil\u202c \u0085 next\tline\r\n")
	got := r.messages[0]
	for _, c := range []string{"\x1b", "\x07", "\u202e", "\u202c", "\u0085", "\t", "\r", "\n"} {
		if strings.Contains(got, c) {
			t.Errorf("%q still has %q", got, c)
		}
	}
	if !strings.Contains(got, "cleared") || !strings.Contains(got, "next line") {
		t.Errorf("the words went too: %q", got)
	}
}
