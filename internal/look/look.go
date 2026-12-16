// Package look draws a page in a headless Chrome on the hub's machine, so an agent can see
// what it made: view_page. It's off unless the hub's owner turns it on.
//
// A page is code written by AI, and here the hub runs it, so each render is held apart:
//
//   - Its own Chrome, with a profile made for it and removed after, stopped and waited for
//     when the render ends, however it ends. Renders share nothing.
//   - The browser gets nothing it isn't given: every request it makes is caught before it
//     leaves (the DevTools Fetch domain, on before anything loads, in every frame), and
//     answered only from Job.Serve. Everything else fails.
//   - Beneath that, the browser has no network: all its traffic goes to a proxy the hub
//     holds for the render, which refuses every connection, loopback's included; every
//     host name resolves to nothing; and WebRTC may use only the proxy.
//   - Chrome's own sandbox runs. It's never switched off, so a render refuses to run as
//     root, where Chrome won't start with it.
//
// Only Linux is supported for now: it's where the network block is shown to hold.
package look

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// Limits on what renders may take.
const (
	maxRunning = 2    // renders at a time, each in its own Chrome
	maxWaiting = 4    // renders waiting for a turn; more are refused
	MaxScreens = 3    // screens taken in one render
	MaxWidth   = 1600 // pixels: the widest picture taken
)

// Variables, for tests that can't wait as long.
var (
	renderTime  = 20 * time.Second // for one render, the browser's start included, and as long again for a turn
	readyWithin = 6 * time.Second  // for the page to say it's ready, before it's pictured as it is
)

// ErrBusy means every turn is taken and the queue is full.
var ErrBusy = errors.New("the hub is drawing other pages: try again in a few seconds")

// ErrLeft means the page went to another address while it was drawn.
var ErrLeft = errors.New("the page tried to go to another address, or to load itself again, while it was " +
	"drawn, so nothing was taken: a page stays at its own address and doesn't reload; for a link, use an " +
	"<a href> the owner clicks, which the hub opens for them")

// ErrCrashed means the page's tab crashed while it was drawn.
var ErrCrashed = errors.New("the page crashed the browser's tab while it was drawn, so nothing was taken: " +
	"a page that uses too much memory, or calls itself without end, does this")

// ErrTooBig means the page took more of the machine than a preview allows.
var ErrTooBig = errors.New("the page used more memory or disk, or logged more, than a preview allows, so it " +
	"was stopped and nothing was taken: look for a loop that keeps logging, or adding to a list, a string " +
	"or a canvas")

// ErrStopping means the hub is stopping, and draws nothing more.
var ErrStopping = errors.New("the hub is stopping: try again once it's back")

// ErrTimeout means the render took longer than it may.
var ErrTimeout = errors.New("the page took more than 20 seconds to draw, so nothing was taken: " +
	"look for a loop that never ends, or something it waits for that never comes")

// Answer is what the browser is given for one request.
type Answer struct {
	Status int
	Header http.Header
	Body   []byte
}

// Job is one render.
type Job struct {
	// Open is the address the browser opens: the page that holds the sealed frame.
	Open string
	// Serve answers the browser's requests, and is the only thing that does. ok false fails
	// the request. It's asked only for GET requests; anything else fails.
	Serve func(url string) (a Answer, ok bool)
	// Ready is a script for the opened page: true once it has handed its frame the data.
	Ready string
	Size
	// First is the first screen to take, counting from 1 at the top; Count is how many.
	First, Count int
	// Allowed, when set, is asked once the render's turn comes, before the browser starts:
	// an error from it ends the render with that error.
	Allowed func() error
}

// Size is the frame a page is drawn in: Width and Height in CSS pixels, Scale device
// pixels to one of those, and Mobile to emulate a phone (touch, a phone's viewport).
type Size struct {
	Width, Height int
	Scale         float64
	Mobile        bool
}

// Sizes are the frames view_page offers, each the size of the sealed frame inside the
// hub's own page, as measured: in a phone's window 390 px wide, and in a laptop's of
// 1280 by 800.
var Sizes = map[string]Size{
	"desktop": {Width: 1238, Height: 628, Scale: 1},
	"phone":   {Width: 388, Height: 645, Scale: 2, Mobile: true},
}

// Shot is one screen of the page, as a JPEG.
type Shot struct {
	Screen int
	JPEG   []byte
}

// Result is what a render found. Messages are the page's own words, and the browser's
// about what it refused the page: untrusted, trimmed, never to be logged.
type Result struct {
	Shots []Shot
	// Screens is how many screens tall the page is.
	Screens int
	// WiderBy is how many CSS pixels the page is wider than its frame; 0 when it fits.
	WiderBy int
	// Errors counts what the page threw, and what it logged as an error.
	Errors int
	// Blocked counts requests the page made that were refused.
	Blocked  int
	Messages []string
	// Unsettled says the page was still changing its layout when the pictures were taken.
	Unsettled bool
	// NotReady says the page never said it was ready, so it was never handed its data.
	NotReady bool
}

// Renderer draws pages, a few at a time.
type Renderer struct {
	chrome string
	why    error // why nothing can be drawn here; nil when it can

	slots  chan struct{}
	inside atomic.Int32 // renders running or waiting

	base   context.Context
	stop   context.CancelFunc
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

// New finds Chrome and says whether this machine can draw pages: Ready reports it.
func New() *Renderer {
	r := &Renderer{slots: make(chan struct{}, maxRunning)}
	r.base, r.stop = context.WithCancel(context.Background())
	r.chrome, r.why = find()
	if r.why == nil {
		sweep()
	}
	return r
}

// Ready says why pages can't be drawn here, or nil when they can.
func (r *Renderer) Ready() error {
	if r == nil {
		return errors.New("this hub was started without the preview")
	}
	return r.why
}

// Close stops every render and waits for its browser to exit.
func (r *Renderer) Close() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.stop()
	r.wg.Wait()
}

// Render draws a page and takes the screens job asks for.
func (r *Renderer) Render(ctx context.Context, job Job) (Result, error) {
	if err := r.Ready(); err != nil {
		return Result{}, err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return Result{}, ErrStopping
	}
	r.wg.Add(1)
	r.mu.Unlock()
	defer r.wg.Done()
	if r.inside.Add(1) > maxRunning+maxWaiting {
		r.inside.Add(-1)
		return Result{}, ErrBusy
	}
	defer r.inside.Add(-1)

	// A turn is waited for apart from the render, which has all its time once it starts.
	wait, stopWaiting := context.WithTimeout(ctx, renderTime)
	defer stopWaiting()
	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-wait.Done():
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, ErrBusy
	case <-r.base.Done():
		return Result{}, ErrStopping
	}
	if job.Allowed != nil {
		if err := job.Allowed(); err != nil {
			return Result{}, err
		}
	}
	ctx, cancel := context.WithTimeoutCause(ctx, renderTime, ErrTimeout)
	defer cancel()
	stopWith := context.AfterFunc(r.base, cancel)
	defer stopWith()
	res, err := render(ctx, r.chrome, job)
	if err != nil && ctx.Err() != nil {
		if r.base.Err() != nil {
			return Result{}, ErrStopping
		}
		return Result{}, context.Cause(ctx)
	}
	return res, err
}

// The names Chrome and Chromium go by on PATH.
var chromeNames = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome"}

// find says which Chrome renders pages here, or why none can.
func find() (string, error) {
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("the preview runs on Linux for now: on %s, the hub hasn't been shown to keep "+
			"the browser off the network yet", runtime.GOOS)
	}
	if os.Geteuid() == 0 {
		return "", errors.New("the hub runs as root, where Chrome won't start with its sandbox, and the preview " +
			"never runs without it: run the hub as an ordinary user")
	}
	if p := os.Getenv("HITOKOMA_CHROME"); p != "" {
		if _, err := exec.LookPath(p); err != nil {
			return "", fmt.Errorf("HITOKOMA_CHROME is %q, which isn't a program that can run here", p)
		}
		return p, nil
	}
	for _, name := range chromeNames {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("no Chrome or Chromium was found on PATH: install one, or set HITOKOMA_CHROME " +
		"to the path of its program, and start the hub again")
}
