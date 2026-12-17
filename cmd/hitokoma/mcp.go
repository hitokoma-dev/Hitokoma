package main

// `hitokoma mcp`: MCP over stdin and stdout, passed on to the hub running on this machine.
// An assistant starts it (hitokoma setup tells each one how), so connecting one takes no
// address and no key to paste: both are read from the hub's data folder. A hub that isn't
// running is started, so nobody has to keep a terminal open for it.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	hubmcp "github.com/hitokoma-dev/hitokoma/internal/mcp"
	"github.com/hitokoma-dev/hitokoma/internal/version"
)

func mcpCommand(args []string, stdin io.ReadCloser, stdout io.WriteCloser, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprint(stderr, "Usage: hitokoma mcp [flags]\n\nSpeaks MCP over stdin and stdout for the hub "+
			"on this machine, and starts the hub if it isn't running. An assistant starts it:\n"+
			"hitokoma setup connects the ones on this machine, and by hand it's\n\n"+
			"  claude mcp add -s user hitokoma -- hitokoma mcp\n\nFlags:\n")
		fs.PrintDefaults()
	}
	dataDir := config.DataDirFlag(fs, os.Getenv)
	firstRun := fs.Bool("first-run", false, "set a hub up if none has ever run in the data folder: start it, and open "+
		"its sign-in page in the browser once (env HITOKOMA_NO_OPEN: don't). For an assistant that installs "+
		"Hitokoma itself, such as Claude Desktop from the bundle")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	dir, err := config.ResolveDataDir(*dataDir)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	hub, err := local.Read(dir)
	if errors.Is(err, local.ErrNoURL) && *firstRun {
		var set bool
		if hub, set, err = setUpFirst(dir, stderr); err == nil && !set {
			err = local.ErrNoURL
		}
	}
	switch {
	case errors.Is(err, local.ErrNoURL):
		_, _ = fmt.Fprintf(stderr, "No hub has run on %s.\nStart the hub first (hitokoma setup), or point at its data with -data-dir.\n", dir)
		return 1
	case errors.Is(err, local.ErrNoKey):
		_, _ = fmt.Fprintf(stderr, "The hub's key isn't in %s: this hub made its key before it kept one there.\n"+
			"Run this once (agents that use the old key will need the new one):\n\n  %s\n", dir, command(dir, "key"))
		return 1
	case err != nil:
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// A hub that others reach is its owner's to start: explain says how.
	if addr := hostPort(hub.URL); !listening(addr) {
		if public, known := publicElsewhere(dir); known && public == "" {
			if err := startHub(dir, addr, ""); err != nil {
				_, _ = fmt.Fprintf(stderr, "Couldn't start the hub: %v\nTo see why, start it yourself: %s\n", err, startLine(dir))
				return 1
			}
		}
	}
	// The key goes to the hub alone: another program listening where the hub last ran, such
	// as a web server someone is developing, gets nothing.
	if addr := hostPort(hub.URL); listening(addr) {
		switch runs, answered := hubVersion(hub.URL, startWithin); {
		case !answered:
			_, _ = fmt.Fprintf(stderr, "The hub at %s didn't answer in %s. Is something else listening there?\n"+
				"Stop that program, or move the hub to a free port: %s -addr 127.0.0.1:8181\n", hub.URL, startWithin, command(dir, "setup"))
			return 1
		case runs == "":
			_, _ = fmt.Fprintf(stderr, "Something other than the hub is listening at %s, so the hub's key wasn't sent there.\n"+
				"Stop that program, or move the hub to a free port: %s -addr 127.0.0.1:8181\n", hub.URL, command(dir, "setup"))
			return 1
		case runs != version.Version:
			// It works, with that hub's tools.
			_, _ = fmt.Fprintln(stderr, otherVersion(dir, runs))
		}
	}
	link := &hubLink{dir: dir, key: hub.Key}
	if err := forward(ctx, hub.URL, link, stdin, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, explain(err, link, hub.URL, dir))
		return 1
	}
	return 0
}

// otherVersion says what to do about a running hub of another version than this program's.
// Restarting an older one is the owner's to do, since other assistants use it too: setup
// does. A newer one stays: an older program may not open its database.
func otherVersion(dir, runs string) string {
	said := fmt.Sprintf("The running hub is Hitokoma %s, and this is %s.", runs, version.Version)
	switch {
	case version.Newer(version.Version, runs):
		bring := command(dir, "setup")
		if public, known := publicElsewhere(dir); known && public != "" {
			bring = startLine(dir)
		}
		return said + " To bring the hub to this version, run: " + bring
	case version.Newer(runs, version.Version):
		return said + " Update this one: the hub is newer."
	}
	return said
}

// explain says what to do about a hub that couldn't be reached or refused the key. It goes
// by what the connection itself reported, never by words found in an error: a port number
// can read like a status code.
func explain(err error, link *hubLink, hubURL, dir string) string {
	switch {
	case link.refused.Load():
		return fmt.Sprintf("The hub at %s refused the key in %s.\nFor a key the two agree on, run: %s",
			hubURL, dir, command(dir, "key"))
	case errors.Is(err, context.Canceled):
		return "stopped"
	case link.unreachable.Load():
		return fmt.Sprintf("The hub isn't running at %s.\nStart it first: %s", hubURL, startLine(dir))
	case errors.Is(err, errSlowStart):
		return fmt.Sprintf("The hub at %s didn't answer in %s. Is something else listening there?", hubURL, startWithin)
	}
	return fmt.Sprintf("Couldn't reach the hub at %s: %v", hubURL, err)
}

// hubLink carries requests to the hub on this machine: with its key, straight to it, and
// nowhere else.
type hubLink struct {
	dir string
	key string // the key as first read, if the file can't be read again
	// What the connection last reported, for explain.
	refused, unreachable atomic.Bool
}

// direct reaches the hub without a proxy. Go leaves proxies out for this machine's own
// addresses, but a hub bound to one of the machine's network addresses isn't one of
// those, and a proxy named in the environment would be handed the key.
var direct = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	return t
}()

func (l *hubLink) RoundTrip(r *http.Request) (*http.Response, error) {
	// The key is read for each request, so a key replaced with `hitokoma key` is picked up
	// by an assistant that's already connected.
	key := l.key
	if hub, err := local.Read(l.dir); err == nil {
		key = hub.Key
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+key)
	if err := nameEvent(r); err != nil {
		return nil, err
	}
	res, err := direct.RoundTrip(r)
	if err != nil {
		// The hub may have restarted. Discard other idle connections to the old
		// process. A call may already have taken effect, so never replay it.
		direct.CloseIdleConnections()
	}
	l.unreachable.Store(err != nil)
	l.refused.Store(err == nil && res.StatusCode == http.StatusUnauthorized)
	return res, err
}

// startWithin is how long the hub has to answer when the command starts. Tool calls
// afterwards wait as long as they need: a wait for a message is most of a minute.
var startWithin = 15 * time.Second

var errSlowStart = errors.New("the hub didn't answer in time")

// forward serves MCP on in and out, passing everything to the hub: its tools as it lists
// them, its prompts, its instructions and its events. Each side speaks the protocol version its own
// peer asked for.
//
// A call is one request to the hub and is never sent twice: if the hub restarts while a
// call is on its way, that call fails and the next one works.
func forward(ctx context.Context, hubURL string, link *hubLink, in io.ReadCloser, out io.WriteCloser) error {
	type started struct {
		up      *sdk.ClientSession
		tools   []*sdk.Tool
		prompts []*sdk.Prompt
		err     error
	}
	begun := make(chan started, 1)
	go func() {
		var st started
		client := sdk.NewClient(&sdk.Implementation{Name: "hitokoma-mcp", Version: version.Version}, nil)
		if st.err = sendsEvents(client); st.err != nil {
			begun <- st
			return
		}
		st.up, st.err = client.Connect(ctx, &sdk.StreamableClientTransport{
			Endpoint: hubURL + "/mcp",
			HTTPClient: &http.Client{
				Transport: link,
				// The key never follows a redirect.
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			},
			// The hub keeps no session and sends nothing by itself, and a call cut off is
			// never taken up again.
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
			// No cap on an answer's size: this is the machine's own hub, reached with its
			// key, and get_page at the hub's limits can be over the library's 16 MiB once
			// its JSON is escaped twice (in the structured content and in the text).
			MaxEventSize: -1,
		}, nil)
		if st.err == nil {
			var tools *sdk.ListToolsResult
			if tools, st.err = st.up.ListTools(ctx, nil); st.err == nil {
				st.tools = tools.Tools
			}
		}
		if st.err == nil {
			var prompts *sdk.ListPromptsResult
			if prompts, st.err = st.up.ListPrompts(ctx, nil); st.err == nil {
				st.prompts = prompts.Prompts
			}
		}
		begun <- st
	}()
	// Something that accepts the connection and then says nothing isn't a hub to wait on.
	var st started
	select {
	case st = <-begun:
	case <-time.After(startWithin):
		return errSlowStart
	case <-ctx.Done():
		return ctx.Err()
	}
	if st.up != nil {
		defer func() { _ = st.up.Close() }()
	}
	if st.err != nil {
		return st.err
	}
	up := st.up

	var instructions string
	if init := up.InitializeResult(); init != nil {
		instructions = init.Instructions
	}
	// Tools and prompts are listed as they're added; events only if the hub offers them, as
	// an older hub doesn't. No logging: nothing sends log messages.
	caps := &sdk.ServerCapabilities{}
	events := hubOffersEvents(up)
	if events {
		caps.AddExtension(hubmcp.EventsExtension, nil)
	}
	server := sdk.NewServer(hubmcp.Identity(),
		&sdk.ServerOptions{Instructions: instructions, Capabilities: caps})
	if events {
		if err := passEvents(server, up); err != nil {
			return err
		}
	}
	for _, tool := range st.tools {
		server.AddTool(tool, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			// The arguments go on as they came, unread: the hub checks them.
			res, err := up.CallTool(ctx, &sdk.CallToolParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
			if err != nil {
				return nil, err
			}
			return exactly(res), nil
		})
	}
	for _, prompt := range st.prompts {
		server.AddPrompt(prompt, func(ctx context.Context, req *sdk.GetPromptRequest) (*sdk.GetPromptResult, error) {
			return up.GetPrompt(ctx, &sdk.GetPromptParams{Name: req.Params.Name, Arguments: req.Params.Arguments})
		})
	}
	return server.Run(ctx, &sdk.IOTransport{Reader: in, Writer: out})
}

// exactly keeps a result's structured content as the hub wrote it. Read into Go values
// and written out again, a number past 2^53 would be rounded and an object's keys
// reordered; the hub sends the same JSON as the result's text, so that text is what goes
// on.
func exactly(res *sdk.CallToolResult) *sdk.CallToolResult {
	if res.StructuredContent == nil || len(res.Content) != 1 {
		return res
	}
	text, ok := res.Content[0].(*sdk.TextContent)
	if !ok || !json.Valid([]byte(text.Text)) {
		return res
	}
	res.StructuredContent = json.RawMessage(text.Text)
	return res
}
