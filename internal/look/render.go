package look

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// What the page's own messages may take up in a result, in all and each.
const (
	maxMessages = 2 << 10
	maxMessage1 = 300
)

// autoAttach pauses every new target, a page's frames and workers included, until it has
// been attached to and its requests are caught.
var autoAttach = map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}

// catchAll catches every request a target makes, before it's sent.
var catchAll = map[string]any{"patterns": []map[string]any{{"urlPattern": "*", "requestStage": "Request"}}}

// frame is a frame running in a process of its own: its session, and the frame it's in.
type frame struct{ session, parent string }

type rendering struct {
	c   *conn
	b   *browser
	job Job

	mu       sync.Mutex
	pages    map[string]string // a page target's id: its session
	frames   map[string]frame  // an out-of-process frame's id: its session and parent
	ours     map[string]bool   // the sessions of the page opened and of the frames in it
	top      string            // the page opened: its target, whose id is its main frame's
	attached chan struct{}     // has a value after any target is attached
	fatal    error             // why the render can't go on
	dead     chan struct{}     // closed once fatal is set
	errs     int
	blocked  int
	messages []string
	said     int  // bytes of messages kept
	cut      bool // messages were left out
	strayNav bool // a frame went somewhere it wasn't sent
}

func render(ctx context.Context, chrome string, job Job) (Result, error) {
	if job.Width <= 0 || job.Height <= 0 || job.Scale <= 0 || float64(job.Width)*job.Scale > MaxWidth {
		return Result{}, fmt.Errorf("a frame of %dx%d at %gx is more than the preview takes", job.Width, job.Height, job.Scale)
	}
	b, err := start(ctx, chrome, chromeArgs)
	if err != nil {
		return Result{}, fmt.Errorf("chrome didn't start: %w", err)
	}
	r := &rendering{c: newConn(b.out, b.in), b: b, job: job, pages: map[string]string{},
		frames: map[string]frame{}, ours: map[string]bool{}, attached: make(chan struct{}, 1), dead: make(chan struct{})}
	// The render's own context: the budget's watch cancels it with ErrTooBig.
	runCtx, cancelRun := context.WithCancelCause(ctx)
	defer cancelRun(nil)
	go b.watch(runCtx, cancelRun)
	loopDone := make(chan struct{})
	go func() {
		defer close(loopDone)
		r.loop(runCtx)
	}()
	defer func() {
		cancelRun(nil)
		b.stop() // first: the loop may be waiting on the browser
		<-loopDone
	}()
	res, err := r.run(runCtx)
	if cause := context.Cause(runCtx); errors.Is(cause, ErrTooBig) || errors.Is(err, ErrTooBig) {
		return Result{}, ErrTooBig
	}
	r.mu.Lock()
	strayed := r.strayNav
	r.mu.Unlock()
	// Whatever was pictured, it isn't the page: an error page, or nothing.
	if strayed && ctx.Err() == nil {
		return Result{}, ErrLeft
	}
	return res, err
}

func (r *rendering) run(ctx context.Context) (Result, error) {
	c, job := r.c, r.job
	if err := c.call(ctx, "", "Target.setAutoAttach", autoAttach, nil); err != nil {
		return Result{}, err
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &created); err != nil {
		return Result{}, err
	}
	r.mu.Lock()
	r.top = created.TargetID
	r.mu.Unlock()
	page, err := r.waitPage(ctx, created.TargetID)
	if err != nil {
		return Result{}, err
	}
	// The page is laid out at a scale of 1 and pictured at job.Scale (the clip below): Chrome
	// lays a sandboxed frame, which runs in a process of its own, out at the wrong size when
	// the scale isn't 1.
	if err := c.call(ctx, page, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width": job.Width, "height": job.Height, "deviceScaleFactor": 1, "mobile": job.Mobile,
	}, nil); err != nil {
		return Result{}, err
	}
	if job.Mobile {
		if err := c.call(ctx, page, "Emulation.setTouchEmulationEnabled",
			map[string]any{"enabled": true, "maxTouchPoints": 5}, nil); err != nil {
			return Result{}, err
		}
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if err := c.call(ctx, page, "Page.navigate", map[string]any{"url": job.Open}, &nav); err != nil {
		return Result{}, err
	}
	if nav.ErrorText != "" {
		return Result{}, fmt.Errorf("the preview's page didn't open: %s", nav.ErrorText)
	}

	res := Result{}
	res.NotReady = !r.poll(ctx, page, job.Ready, readyWithin)
	if err := r.failed(); err != nil {
		return Result{}, err
	}
	session, world, err := r.frameWorld(ctx, page, created.TargetID)
	if err != nil {
		return Result{}, err
	}
	var size struct {
		Settled bool    `json:"settled"`
		H       float64 `json:"h"`
		W       float64 `json:"w"`
		IH      float64 `json:"ih"`
		IW      float64 `json:"iw"`
	}
	if err := r.eval(ctx, session, world, settle, &size); err != nil {
		return Result{}, err
	}
	res.Unsettled = !size.Settled
	// The page's own figures, from its own document: bounded before they're used.
	ih := clamp(size.IH, 1, 10000)
	res.Screens = int(clamp(math.Ceil(clamp(size.H, 0, 1e6)/ih), 1, 1000))
	res.WiderBy = int(clamp(size.W-size.IW, 0, 1e6))

	last := min(job.First+job.Count-1, res.Screens, job.First+MaxScreens-1)
	for screen := job.First; screen <= last; screen++ {
		if err := r.eval(ctx, session, world, fmt.Sprintf(scrollTo, screen-1), nil); err != nil {
			return Result{}, err
		}
		var shot struct {
			Data string `json:"data"`
		}
		if err := c.call(ctx, page, "Page.captureScreenshot",
			map[string]any{"format": "jpeg", "quality": 80, "clip": map[string]any{
				"x": 0, "y": 0, "width": job.Width, "height": job.Height, "scale": job.Scale,
			}}, &shot); err != nil {
			return Result{}, err
		}
		jpeg, err := base64.StdEncoding.DecodeString(shot.Data)
		if err != nil {
			return Result{}, err
		}
		res.Shots = append(res.Shots, Shot{Screen: screen, JPEG: jpeg})
	}
	if err := r.failed(); err != nil {
		return Result{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	res.Errors, res.Blocked = r.errs, r.blocked
	res.Messages = append([]string(nil), r.messages...)
	if r.cut {
		res.Messages = append(res.Messages, "(more, left out)")
	}
	return res, nil
}

// settle waits, in the page's frame, for its fonts and for its height to stop changing,
// up to about four seconds. It runs in a world of the hub's own beside the page's, so the
// page's code can't change what it reads; the figures are still the page's to make up.
const settle = `(async () => {
  try { await document.fonts.ready; } catch {}
  const frame = () => new Promise((r) => requestAnimationFrame(() => setTimeout(r, 100)));
  let last = -1, still = 0;
  for (let i = 0; i < 40 && still < 3; i++) {
    await frame();
    const h = document.documentElement.scrollHeight;
    still = h === last ? still + 1 : 0;
    last = h;
  }
  const d = document.documentElement;
  return { settled: still >= 3, h: d.scrollHeight, w: d.scrollWidth, ih: innerHeight, iw: innerWidth };
})()`

// scrollTo shows the frame's screen n (from 0), and waits for it to be drawn.
const scrollTo = `(async () => {
  scrollTo(0, %d * innerHeight);
  await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(r, 150))));
})()`

// loop handles what the browser reports, one event at a time, until the render ends.
func (r *rendering) loop(ctx context.Context) {
	for {
		e, err := r.c.next(ctx)
		if err != nil {
			return
		}
		r.mu.Lock()
		ours := r.ours[e.Session]
		r.mu.Unlock()
		// What other targets say is Chrome's, not the page's: only their requests are
		// handled, and refused.
		if !ours && e.Method != "Target.attachedToTarget" && e.Method != "Fetch.requestPaused" {
			continue
		}
		switch e.Method {
		case "Target.attachedToTarget":
			r.attach(ctx, e)
		case "Fetch.requestPaused":
			r.answer(ctx, e)
		case "Runtime.exceptionThrown":
			var p struct {
				Details struct {
					Text      string `json:"text"`
					Exception struct {
						Description string `json:"description"`
					} `json:"exception"`
				} `json:"exceptionDetails"`
			}
			_ = json.Unmarshal(e.Params, &p)
			text := p.Details.Exception.Description
			if text == "" {
				text = p.Details.Text
			}
			r.note(true, "threw: "+text)
		case "Runtime.consoleAPICalled":
			var p struct {
				Type string `json:"type"`
				Args []struct {
					Value       any    `json:"value"`
					Description string `json:"description"`
				} `json:"args"`
			}
			_ = json.Unmarshal(e.Params, &p)
			if p.Type != "error" && p.Type != "warning" && p.Type != "assert" {
				continue
			}
			var parts []string
			for _, a := range p.Args {
				if a.Description != "" {
					parts = append(parts, a.Description)
				} else if a.Value != nil {
					parts = append(parts, fmt.Sprint(a.Value))
				}
			}
			r.note(p.Type != "warning", "console."+map[string]string{"error": "error", "warning": "warn", "assert": "assert"}[p.Type]+
				": "+strings.Join(parts, " "))
		case "Log.entryAdded":
			var p struct {
				Entry struct {
					Source string `json:"source"`
					Level  string `json:"level"`
					Text   string `json:"text"`
				} `json:"entry"`
			}
			_ = json.Unmarshal(e.Params, &p)
			// Requests refused here are counted as they're refused; the browser's word for
			// them would count them twice.
			if p.Entry.Level != "error" || p.Entry.Source == "network" {
				continue
			}
			if strings.Contains(p.Entry.Text, "Content Security Policy") {
				r.mu.Lock()
				r.blocked++
				r.mu.Unlock()
				r.note(false, "blocked: "+p.Entry.Text)
			} else {
				r.note(true, p.Entry.Text)
			}
		case "Inspector.targetCrashed":
			r.stop(ErrCrashed)
		}
	}
}

// attach sets up a target the browser paused at its start: its requests are caught before
// it's let go. A page or frame that can't be set up ends the render.
func (r *rendering) attach(ctx context.Context, e event) {
	var p struct {
		SessionID  string `json:"sessionId"`
		TargetInfo struct {
			TargetID      string `json:"targetId"`
			Type          string `json:"type"`
			ParentFrameID string `json:"parentFrameId"`
		} `json:"targetInfo"`
	}
	if json.Unmarshal(e.Params, &p) != nil {
		return
	}
	s, kind := p.SessionID, p.TargetInfo.Type
	type step struct {
		method string
		params any
	}
	steps := []step{{"Fetch.enable", catchAll}, {"Runtime.enable", nil}, {"Log.enable", nil}}
	if kind == "page" || kind == "iframe" {
		steps = append(steps, step{"Page.enable", nil}, step{"Target.setAutoAttach", autoAttach})
	}

	for _, step := range steps {
		if err := r.c.call(ctx, s, step.method, step.params, nil); err != nil {
			if step.method == "Fetch.enable" || kind == "page" || kind == "iframe" {
				r.stop(fmt.Errorf("a %s of the page couldn't be watched: %w", kind, err))
				return
			}
		}
	}
	r.mu.Lock()
	switch kind {
	case "page":
		r.pages[p.TargetInfo.TargetID] = s
	case "iframe":
		r.frames[p.TargetInfo.TargetID] = frame{s, p.TargetInfo.ParentFrameID}
		// A frame in the page opened, or in one of its frames, is the page's own.
		if parent := p.TargetInfo.ParentFrameID; parent == r.top || r.ours[r.frames[parent].session] {
			r.ours[s] = true
		}
	}
	r.mu.Unlock()
	select {
	case r.attached <- struct{}{}:
	default:
	}
	_ = r.c.call(ctx, s, "Runtime.runIfWaitingForDebugger", nil, nil)
}

// answer gives the browser what the job serves for a request, or fails it.
func (r *rendering) answer(ctx context.Context, e event) {
	var p struct {
		RequestID    string `json:"requestId"`
		ResourceType string `json:"resourceType"`
		Request      struct {
			URL    string `json:"url"`
			Method string `json:"method"`
		} `json:"request"`
	}
	if json.Unmarshal(e.Params, &p) != nil {
		return
	}
	a, ok := Answer{}, false
	if p.Request.Method == "GET" {
		a, ok = r.job.Serve(p.Request.URL)
	}
	if ok && a.Status >= 300 && a.Status < 400 {
		ok = false // a redirect would lead somewhere the job didn't choose
	}
	if !ok {
		// Counted for the page and its frame alone: Chrome's own workers ask for things too.
		r.mu.Lock()
		if r.ours[e.Session] {
			r.blocked++
			// A document refused: a frame tried to go to an address it wasn't given.
			if p.ResourceType == "Document" {
				r.strayNav = true
			}
		}
		r.mu.Unlock()
		_ = r.c.call(ctx, e.Session, "Fetch.failRequest",
			map[string]any{"requestId": p.RequestID, "errorReason": "BlockedByClient"}, nil)
		return
	}
	var headers []map[string]string
	for name, values := range a.Header {
		for _, v := range values {
			headers = append(headers, map[string]string{"name": name, "value": v})
		}
	}
	_ = r.c.call(ctx, e.Session, "Fetch.fulfillRequest", map[string]any{
		"requestId": p.RequestID, "responseCode": a.Status, "responseHeaders": headers,
		"body": base64.StdEncoding.EncodeToString(a.Body),
	}, nil)
}

// note keeps one of the page's messages, trimmed, while there's room. Its spacing is
// made plain, and control and direction characters become "?", so it can't change how a
// terminal or a reader shows what's around it.
func (r *rendering) note(isError bool, text string) {
	text = strings.Join(strings.Fields(strings.ToValidUTF8(text, "?")), " ")
	text = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
			return '?'
		}
		return c
	}, text)
	if len(text) > maxMessage1 {
		cut := maxMessage1
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut] + "…"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if isError {
		r.errs++
	}
	if r.said+len(text) > maxMessages {
		r.cut = true
		return
	}
	r.said += len(text)
	r.messages = append(r.messages, text)
}

func (r *rendering) stop(err error) {
	r.mu.Lock()
	if r.fatal == nil {
		r.fatal = err
		close(r.dead)
	}
	r.mu.Unlock()
}

func (r *rendering) failed() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fatal
}

// waitPage waits for the page target made for the render to be attached.
func (r *rendering) waitPage(ctx context.Context, id string) (string, error) {
	for {
		r.mu.Lock()
		s, ok := r.pages[id]
		fatal := r.fatal
		r.mu.Unlock()
		if fatal != nil {
			return "", fatal
		}
		if ok {
			r.mu.Lock()
			r.ours[s] = true
			r.mu.Unlock()
			return s, nil
		}
		select {
		case <-r.attached:
		case <-r.dead:
		case <-r.c.done: // the browser went away
			return "", r.c.closedErr()
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
}

// poll runs a script in the opened page until it says true, or for up to d.
func (r *rendering) poll(ctx context.Context, page, script string, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		var done bool
		if err := r.eval(ctx, page, 0, script, &done); err == nil && done {
			return true
		}
		if r.failed() != nil {
			return false
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-r.c.done: // the browser went away
			return false
		case <-ctx.Done():
			return false
		}
	}
	return false
}

// frameWorld finds the frame the opened page holds, and makes a world of the hub's own in
// it: its session (the page's, unless the frame runs in a process of its own) and the
// world's id. top is the page's target, whose id is its main frame's.
func (r *rendering) frameWorld(ctx context.Context, page, top string) (string, int, error) {
	var tree struct {
		FrameTree struct {
			ChildFrames []struct {
				Frame struct {
					ID string `json:"id"`
				} `json:"frame"`
			} `json:"childFrames"`
		} `json:"frameTree"`
	}
	if err := r.c.call(ctx, page, "Page.getFrameTree", nil, &tree); err != nil {
		return "", 0, err
	}
	// Chrome runs a sandboxed frame in a process of its own: it's then missing from the
	// page's tree, and attached as a target whose parent is the page.
	var ids []string
	for _, f := range tree.FrameTree.ChildFrames {
		ids = append(ids, f.Frame.ID)
	}
	r.mu.Lock()
	for id, f := range r.frames {
		if f.parent == top && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	session := page
	if len(ids) == 1 {
		if f, ok := r.frames[ids[0]]; ok {
			session = f.session
		}
	}
	r.mu.Unlock()
	if len(ids) != 1 {
		return "", 0, errors.New("the preview's page didn't hold exactly one frame")
	}
	id := ids[0]
	var world struct {
		ID int `json:"executionContextId"`
	}
	err := r.c.call(ctx, session, "Page.createIsolatedWorld",
		map[string]any{"frameId": id, "worldName": "hitokoma-preview"}, &world)
	return session, world.ID, err
}

// eval runs a script in a session's world (0: its page's own) and decodes what it returns.
func (r *rendering) eval(ctx context.Context, session string, world int, script string, out any) error {
	params := map[string]any{"expression": script, "awaitPromise": true, "returnByValue": true}
	if world != 0 {
		params["contextId"] = world
	}
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := r.c.call(ctx, session, "Runtime.evaluate", params, &res); err != nil {
		return err
	}
	if res.Exception != nil {
		return fmt.Errorf("the preview's script failed: %s", res.Exception.Text)
	}
	if out == nil || len(res.Result.Value) == 0 {
		return nil
	}
	return json.Unmarshal(res.Result.Value, out)
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	return math.Max(lo, math.Min(hi, v))
}
