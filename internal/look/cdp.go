package look

// The DevTools protocol over Chrome's debugging pipe: JSON messages, each ended by a NUL
// byte, commands written to the browser's fd 3 and answers and events read from its fd 4.
// One connection serves every target: a target's commands and events carry its session id
// (flattened sessions).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
)

// maxMessage is the largest message read from the browser. A screenshot is the largest the
// hub asks for; a page that makes the browser send more is stopped.
const maxMessage = 32 << 20

// What the events not yet handled may hold, in all: a page that makes the browser report
// faster than the render takes the reports, such as by logging in a loop, is stopped
// before the hub's memory fills.
const (
	maxQueued      = 64 << 20
	maxQueuedCount = 20000
)

// errClosed means the browser went away: it exited, crashed, or was stopped.
var errClosed = errors.New("the browser closed")

type message struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// event is something the browser reported without being asked, from one session.
type event struct {
	Method  string
	Session string
	Params  json.RawMessage
}

type conn struct {
	w      io.Writer
	wmu    sync.Mutex
	nextID atomic.Int64

	mu      sync.Mutex
	pending map[int64]chan message
	queue   []event       // events not yet taken; the reader never waits on whoever takes them
	queued  int           // bytes of params in queue
	ready   chan struct{} // has a value while queue isn't empty
	err     error         // why the connection ended, once it has
	done    chan struct{}
}

func newConn(r io.Reader, w io.Writer) *conn {
	c := &conn{w: w, pending: map[int64]chan message{}, ready: make(chan struct{}, 1), done: make(chan struct{})}
	go c.read(r)
	return c
}

func (c *conn) read(r io.Reader) {
	br := bufio.NewReaderSize(r, 64<<10)
	var buf []byte
	fail := func(err error) {
		c.mu.Lock()
		c.end(err)
		c.mu.Unlock()
	}
	for {
		chunk, err := br.ReadSlice(0)
		buf = append(buf, chunk...)
		if len(buf) > maxMessage {
			fail(fmt.Errorf("the browser sent a message over %d MB", maxMessage>>20))
			return
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil {
			fail(errClosed)
			return
		}
		var m message
		if json.Unmarshal(buf[:len(buf)-1], &m) == nil && !c.dispatch(m) {
			return
		}
		buf = buf[:0]
	}
}

// end closes the connection for err, once: every call waiting gets err. c.mu is held.
func (c *conn) end(err error) {
	if c.err != nil {
		return
	}
	c.err = err
	for id, ch := range c.pending {
		close(ch)
		delete(c.pending, id)
	}
	c.queue, c.queued = nil, 0
	close(c.done)
}

// dispatch hands an answer to its call and queues an event. It returns false once the
// connection has ended, so the reader stops.
func (c *conn) dispatch(m message) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return false
	}
	if m.ID != 0 {
		if ch, ok := c.pending[m.ID]; ok {
			ch <- m
			delete(c.pending, m.ID)
		}
		return true
	}
	if m.Method == "" {
		return true
	}
	if len(c.queue) >= maxQueuedCount || c.queued+len(m.Params) > maxQueued {
		c.end(ErrTooBig)
		return false
	}
	c.queue = append(c.queue, event{m.Method, m.SessionID, m.Params})
	c.queued += len(m.Params)
	select {
	case c.ready <- struct{}{}:
	default:
	}
	return true
}

// next waits for the next event, in the order the browser sent them. A render that has
// ended takes no more of them.
func (c *conn) next(ctx context.Context) (event, error) {
	for {
		if err := ctx.Err(); err != nil {
			return event{}, err
		}
		c.mu.Lock()
		if len(c.queue) > 0 {
			e := c.queue[0]
			c.queue[0] = event{}
			c.queue = c.queue[1:]
			c.queued -= len(e.Params)
			c.mu.Unlock()
			return e, nil
		}
		err := c.err
		c.mu.Unlock()
		if err != nil {
			return event{}, err
		}
		select {
		case <-c.ready:
		case <-c.done:
		case <-ctx.Done():
			return event{}, ctx.Err()
		}
	}
}

// call sends a command to a session ("" is the browser itself) and waits for its answer,
// which it decodes into out when out isn't nil.
func (c *conn) call(ctx context.Context, session, method string, params, out any) error {
	id := c.nextID.Add(1)
	m := message{ID: id, Method: method, SessionID: session}
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		m.Params = b
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ch := make(chan message, 1)
	c.mu.Lock()
	if c.err != nil {
		err := c.err
		c.mu.Unlock()
		return err
	}
	c.pending[id] = ch
	c.mu.Unlock()

	c.wmu.Lock()
	_, err = c.w.Write(append(b, 0))
	c.wmu.Unlock()
	if err != nil {
		c.forget(id)
		return errClosed
	}
	select {
	case reply, ok := <-ch:
		if !ok {
			return c.closedErr()
		}
		if reply.Error != nil {
			return fmt.Errorf("%s: %s", method, reply.Error.Message)
		}
		if out != nil && len(reply.Result) > 0 {
			return json.Unmarshal(reply.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.forget(id)
		return ctx.Err()
	}
}

func (c *conn) forget(id int64) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *conn) closedErr() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	return errClosed
}
