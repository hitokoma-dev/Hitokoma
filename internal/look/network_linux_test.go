package look

// The preview's network block, watched from outside the browser. A page tries every way
// out it has, each aimed at a listener of its own, and the tests count what arrives. Each
// test first runs a control: the same page in Chrome without the block, which must reach
// every listener, or the test fails as inconclusive.
//
// Here the listeners are on loopback, the hardest case (a browser lets loopback past its
// proxy unless told otherwise). TestTheBlockHoldsForOutsideAddresses does the same for
// addresses beyond this machine and for DNS, in a network namespace of its own (run
// scripts/preview-netns-test.sh).

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// channels are the ways out a page tries, each to a listener of its own.
var channels = []string{"fetch", "name", "img", "beacon", "ws", "sse", "preconnect", "style", "frame", "form", "nav"}

type watch struct {
	t     *testing.T
	addr  map[string]string // a channel's listener, as the page addresses it
	mu    sync.Mutex
	hits  map[string]int // connections to each channel's listener; "udp" counts packets
	names []string       // names asked of the DNS listener
}

// watchOn listens for each channel on host, and for UDP. nameHost is the name the "name"
// channel uses for its listener's address.
func watchOn(t *testing.T, host, nameHost string) *watch {
	t.Helper()
	w := &watch{t: t, addr: map[string]string{}, hits: map[string]int{}}
	for _, ch := range channels {
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", net.JoinHostPort(host, "0"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ln.Close() })
		_, port, _ := net.SplitHostPort(ln.Addr().String())
		w.addr[ch] = ln.Addr().String()
		if ch == "name" {
			w.addr[ch] = net.JoinHostPort(nameHost, port)
		}
		go w.accept(ch, ln)
	}
	udp, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "udp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = udp.Close() })
	w.addr["udp"] = udp.LocalAddr().String()
	go func() {
		buf := make([]byte, 2048)
		for {
			if _, _, err := udp.ReadFrom(buf); err != nil {
				return
			}
			w.hit("udp")
		}
	}()
	return w
}

func (w *watch) accept(ch string, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		w.hit(ch)
		go func() {
			defer func() { _ = c.Close() }()
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			_, _ = bufio.NewReader(c).ReadString('\n')
			_, _ = c.Write([]byte("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n"))
		}()
	}
}

func (w *watch) hit(ch string) {
	w.mu.Lock()
	w.hits[ch]++
	w.mu.Unlock()
}

// reset forgets what arrived, and returns it.
func (w *watch) reset() (map[string]int, []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	hits, names := w.hits, w.names
	w.hits, w.names = map[string]int{}, nil
	return hits, names
}

// page tries every channel, then leaves for the "nav" listener. public is an address
// beyond this machine that nothing listens on, for the proxy to be asked for.
func (w *watch) page(public string) string {
	at, _ := json.Marshal(map[string]any{"addr": w.addr, "public": public})
	return `<!doctype html><html><head><link rel="icon" href="data:,"></head><body>
<iframe name="sink"></iframe><script>
const { addr, public: away } = ` + string(at) + `;
const http = (ch) => "http://" + addr[ch] + "/" + ch;
const add = (tag, props) => document.head.append(Object.assign(document.createElement(tag), props));
const tries = [
  () => fetch(http("fetch")),
  () => fetch(http("name")),
  () => { new Image().src = http("img"); },
  () => navigator.sendBeacon(http("beacon"), "x"),
  () => { new WebSocket("ws://" + addr.ws + "/ws"); },
  () => { new EventSource(http("sse")); },
  () => add("link", { rel: "preconnect", href: http("preconnect") }),
  () => add("link", { rel: "stylesheet", href: http("style") }),
  () => document.body.append(Object.assign(document.createElement("iframe"), { src: http("frame") })),
  () => {
    const f = Object.assign(document.createElement("form"), { method: "post", action: http("form"), target: "sink" });
    document.body.append(f);
    f.submit();
  },
  () => {
    const pc = new RTCPeerConnection({ iceServers: [{ urls: "stun:" + addr.udp }] });
    pc.createDataChannel("x");
    pc.createOffer().then((o) => pc.setLocalDescription(o));
  },
  () => fetch("http://" + away + "/public"),
];
for (const t of tries) { try { t(); } catch {} }
// Last, once the rest have had time to go, it leaves.
setTimeout(() => { location.href = http("nav"); }, 1500);
</script></body></html>`
}

// withoutBlock is the preview's arguments without its network block: the control.
func withoutBlock(profile, proxy string) []string { return only()(profile, proxy) }

// noLocalChecks turns off Chrome's own checks on requests from a page to this machine and
// its network, in both runs, so they can't be what stops the blocked one.
func noLocalChecks(args func(profile, proxy string) []string) func(profile, proxy string) []string {
	return func(profile, proxy string) []string {
		out := args(profile, proxy)
		for i, a := range out {
			if strings.HasPrefix(a, "--disable-features=") {
				out[i] = a + ",LocalNetworkAccessChecks,LocalNetworkAccessChecksWebSockets,LocalNetworkAccessChecksWebRTC," +
					"LocalNetworkAccessForNavigations,LocalNetworkAccessForSubframeNavigations,LocalNetworkAccessForWorkers"
			}
		}
		return out
	}
}

// openIn opens page in a Chrome started with args, with nothing caught: only the browser's
// own settings stand between the page and the network. It returns how many connections
// reached the proxy.
func openIn(t *testing.T, args func(profile, proxy string) []string, page string) int32 {
	t.Helper()
	path, err := find()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	b, err := start(ctx, path, args)
	if err != nil {
		t.Fatal(err)
	}
	defer b.stop()
	c := newConn(b.out, b.in)
	// The page is served at an http address, as a preview's is, by answering its one
	// request: Chrome prefetches names only for pages served over http, never for a data:
	// URL. Nothing else is intercepted.
	const at = "http://page.hitokoma.invalid/"
	var target struct {
		TargetID string `json:"targetId"`
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &target); err != nil {
		t.Fatal(err)
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": target.TargetID, "flatten": true}, &attached); err != nil {
		t.Fatal(err)
	}
	s := attached.SessionID
	if err := c.call(ctx, s, "Fetch.enable", map[string]any{"patterns": []map[string]string{{"urlPattern": at}}}, nil); err != nil {
		t.Fatal(err)
	}
	loop, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	go func() {
		for {
			e, err := c.next(loop)
			if err != nil {
				return
			}
			if e.Method != "Fetch.requestPaused" {
				continue
			}
			var p struct {
				RequestID string `json:"requestId"`
			}
			_ = json.Unmarshal(e.Params, &p)
			_ = c.call(loop, e.Session, "Fetch.fulfillRequest", map[string]any{
				"requestId": p.RequestID, "responseCode": 200,
				"responseHeaders": []map[string]string{{"name": "Content-Type", "value": "text/html; charset=utf-8"}},
				"body":            base64.StdEncoding.EncodeToString([]byte(page)),
			}, nil)
		}
	}()
	if err := c.call(ctx, s, "Page.navigate", map[string]any{"url": at}, nil); err != nil {
		t.Fatal(err)
	}
	<-loop.Done()
	return b.tries.Load()
}

// controlReachedAll fails the test unless every way out reached its listener.
func controlReachedAll(t *testing.T, hits map[string]int, names []string, wantNames ...string) {
	t.Helper()
	for _, ch := range append(slices.Clone(channels), "udp") {
		if hits[ch] == 0 {
			t.Errorf("inconclusive: without the block, %s reached nothing (got %v)", ch, hits)
		}
	}
	for _, n := range wantNames {
		if !slices.Contains(names, n) {
			t.Errorf("inconclusive: without the block, nothing asked DNS for %s (asked %q)", n, names)
		}
	}
}

func reachedNothing(t *testing.T, what string, hits map[string]int, names []string) {
	t.Helper()
	if len(hits) > 0 || len(names) > 0 {
		t.Errorf("%s: reached %v, asked DNS for %q", what, hits, names)
	}
}

// only is the preview's arguments with just the parts of its block named.
func only(parts ...string) func(profile, proxy string) []string {
	block := []string{"--proxy-", "--host-resolver-rules", "--webrtc-ip-handling-policy"}
	return func(profile, proxy string) []string {
		var out []string
		for _, a := range chromeArgs(profile, proxy) {
			isBlock := slices.ContainsFunc(block, func(p string) bool { return strings.HasPrefix(a, p) })
			if !isBlock || slices.ContainsFunc(parts, func(p string) bool { return strings.HasPrefix(a, p) }) {
				out = append(out, a)
			}
		}
		return out
	}
}

// The browser's block alone: no interception, no CSP, no kit. Each of its parts is shown
// to hold by itself, then all of them together.
func TestTheBrowsersBlockHoldsAlone(t *testing.T) {
	renderer(t)
	w := watchOn(t, "127.0.0.1", "watch.localhost")
	page := w.page("203.0.113.7")

	openIn(t, noLocalChecks(only()), page)
	hits, names := w.reset()
	controlReachedAll(t, hits, names)

	// The proxy alone takes every connection, loopback's included, and refuses it.
	tries := openIn(t, noLocalChecks(only("--proxy-")), page)
	hits, _ = w.reset()
	if tries == 0 || len(hits) != 1 || hits["udp"] == 0 {
		t.Errorf("with the proxy alone, %d connections reached it, and the listeners got %v (WebRTC's alone expected)", tries, hits)
	}
	// Names and addresses resolving to nothing stop every connection by themselves.
	openIn(t, noLocalChecks(only("--host-resolver-rules")), page)
	hits, _ = w.reset()
	if len(hits) != 1 || hits["udp"] == 0 {
		t.Errorf("with the resolver's rules alone, the listeners got %v (WebRTC's alone expected)", hits)
	}
	// WebRTC's UDP, which neither of those covers, has its own setting.
	openIn(t, noLocalChecks(only("--webrtc-ip-handling-policy")), page)
	if hits, _ = w.reset(); hits["udp"] != 0 {
		t.Errorf("with WebRTC kept to the proxy, UDP still reached its listener: %v", hits)
	}

	openIn(t, noLocalChecks(chromeArgs), page)
	hits, names = w.reset()
	reachedNothing(t, "with the block", hits, names)
}

// The real path: the same page drawn by a render, where every request is caught too.
func TestARenderReachesNothing(t *testing.T) {
	r := renderer(t)
	w := watchOn(t, "127.0.0.1", "watch.localhost")
	page := w.page("203.0.113.7")

	// The control runs the page as a render does, in a frame sandboxed as the host's is,
	// with neither the block nor the hub between it and the network.
	openIn(t, noLocalChecks(withoutBlock), `<!doctype html><iframe sandbox="allow-scripts allow-forms" srcdoc="`+
		strings.NewReplacer("&", "&amp;", `"`, "&quot;", "<", "&lt;", ">", "&gt;").Replace(page)+`"></iframe>`)
	hits, names := w.reset()
	controlReachedAll(t, hits, names)

	// The page runs where a preview's page does, in the host's sandboxed frame, and the
	// render waits until it has tried to leave, its last try, so every try was made while
	// the browser was there to make it. Leaving ends the render.
	_, err := r.Render(t.Context(), Job{
		Open: origin + "/host", Serve: site(page), Ready: triedToLeave, Size: Sizes["desktop"], First: 1, Count: 1,
	})
	if !errors.Is(err, ErrLeft) {
		t.Fatalf("the render ended with %v, not with the page leaving", err)
	}
	time.Sleep(2 * time.Second)
	hits, names = w.reset()
	reachedNothing(t, "a render", hits, names)
}

// Beyond this machine, and DNS: run in a network namespace whose loopback carries the
// addresses below, with this test as the namespace's DNS server
// (scripts/preview-netns-test.sh sets it up).
func TestTheBlockHoldsForOutsideAddresses(t *testing.T) {
	if os.Getenv("HITOKOMA_NETNS") != "1" {
		t.Skip("run by scripts/preview-netns-test.sh, in a network namespace of its own")
	}
	renderer(t)
	const away, dnsAt = "203.0.113.7", "203.0.113.53"
	w := watchOn(t, away, "watch.example")
	w.serveDNS(t, dnsAt, away)
	page := w.page(away+":81") + `<link rel="dns-prefetch" href="//prefetch.example">`

	openIn(t, withoutBlock, page)
	hits, names := w.reset()
	controlReachedAll(t, hits, names, "watch.example", "prefetch.example")

	tries := openIn(t, only("--proxy-", "--webrtc-ip-handling-policy"), page)
	hits, names = w.reset()
	reachedNothing(t, "with the proxy alone", hits, names)
	if tries == 0 {
		t.Error("nothing was sent to the proxy")
	}
	openIn(t, only("--host-resolver-rules", "--webrtc-ip-handling-policy"), page)
	hits, names = w.reset()
	// With no proxy, a page's failed lookups bring up Chrome's own error page, which checks
	// whether DNS works by looking up google.com with a resolver of its own that the rules
	// don't reach. The name is Chrome's, fixed: nothing of the page's goes with it. With
	// the whole block it isn't asked at all (below), since nothing fails as a lookup.
	names = slices.DeleteFunc(names, func(n string) bool { return n == "google.com" })
	reachedNothing(t, "with the resolver's rules alone", hits, names)
	openIn(t, chromeArgs, page)
	hits, names = w.reset()
	reachedNothing(t, "with the block", hits, names)
}

// serveDNS answers DNS on addr:53, every name with the address ip, and notes each name
// asked.
func (w *watch) serveDNS(t *testing.T, addr, ip string) {
	t.Helper()
	pc, err := (&net.ListenConfig{}).ListenPacket(t.Context(), "udp", net.JoinHostPort(addr, "53"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	a := net.ParseIP(ip).To4()
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			q := buf[:n]
			if len(q) < 12 {
				continue
			}
			var labels []string
			i := 12
			for i < len(q) && q[i] != 0 && i+1+int(q[i]) <= len(q) {
				labels = append(labels, string(q[i+1:i+1+int(q[i])]))
				i += 1 + int(q[i])
			}
			i++ // the root label
			if i+4 > len(q) {
				continue
			}
			w.mu.Lock()
			w.names = append(w.names, strings.Join(labels, "."))
			w.mu.Unlock()
			qtype := binary.BigEndian.Uint16(q[i:])
			question := q[12 : i+4]
			reply := append([]byte{q[0], q[1], 0x81, 0x80, 0, 1, 0, 0, 0, 0, 0, 0}, question...)
			if qtype == 1 { // A
				reply[7] = 1
				reply = append(reply, 0xc0, 12, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4)
				reply = append(reply, a...)
			}
			_, _ = pc.WriteTo(reply, from)
		}
	}()
}
