// Package pages holds the rules for pages: making and changing them, checking their data,
// who may open them, and the messages between a page's owner and its agent. MCP and the
// HTTP API both go through it, so what a tool can do a plain request can do too.
package pages

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// Limits on what a model or agent may send.
const (
	MaxTitle     = 200
	MaxName      = 63
	MaxAgent     = 60
	MaxJSONBytes = 1 << 20
	// MaxJSONDepth is how deeply a page's data may nest. The database reads a page's
	// headline out of its data and stops at 1,000 levels, failing every list of pages
	// past that. No page's data comes near this.
	MaxJSONDepth = 100
)

// ErrNotFound covers pages that don't exist and pages the caller may not see.
var ErrNotFound = errors.New("page not found")

// ErrKitNotBuilt means the hub was built without the page kit.
var ErrKitNotBuilt = errors.New("this hub was built without the page kit; run make kit and rebuild")

// InputError is a problem with what the caller sent, worded so a model can fix it.
type InputError struct{ Msg string }

func (e *InputError) Error() string { return e.Msg }

func inputErr(format string, args ...any) error {
	return &InputError{Msg: fmt.Sprintf(format, args...)}
}

// Service applies the page rules on top of the store.
type Service struct {
	Store    *store.Store
	Compiler *compile.Compiler // nil when the kit isn't built
	// KitHash names the kit pages are compiled against. A page compiled against another is
	// compiled again (Recompile).
	KitHash string
	// KeyFile is where the agents' key is kept on the hub's machine, for the words that
	// tell an agent how its code sends data; empty in tests.
	KeyFile   string
	PublicURL string
	// Log records what goes wrong in the background.
	Log *slog.Logger
	// Preview draws pages for view_page, and PreviewFile is the file whose presence says the
	// owner allows it (internal/local.PreviewFile): looked for on every call, so turning it
	// on or off takes effect at once. Either empty, view_page says how to turn it on.
	Preview     Drawer
	PreviewFile string

	bellOnce sync.Once
	bellV    *bell // wakes requests waiting for a page to change
}

// Styles are the looks a page can choose, one per job a page does. The hub applies the
// style (kit/src/styles.css); the guide for each is in internal/guide/text/. A freeform
// page takes only the hub's base (its fonts, and its colours until it sets its own) and
// styles itself. The order is the order the guide lists them in.
var Styles = []string{"brief", "report", "monitor", "records", "decision", "app", "freeform"}

// IsStyle reports whether s is a style a page may have.
func IsStyle(s string) bool { return slices.Contains(Styles, s) }

func checkStyle(style string) error {
	if !IsStyle(style) {
		return inputErr("style must be one of %s: choose the one for the page's job "+
			"(page_guide describes each)", strings.Join(Styles, ", "))
	}
	return nil
}

// A page's name is its address (/p/<name>) and how tools and code name it. It also names
// the page's share cookie and its downloads, so it's kept to what is safe in all three.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

const nameRule = "lower-case letters, digits and hyphens, at most 63 characters, such as open-incidents"

// IsName reports whether s could be a page's name.
func IsName(s string) bool { return namePattern.MatchString(s) }

// pageName checks the name a caller chose, or makes one from the title when they chose
// none: "Open incidents" becomes open-incidents.
func pageName(name, title string) (string, error) {
	name = strings.TrimSpace(name)
	if name != "" {
		if !IsName(name) {
			return "", inputErr("name must be %s", nameRule)
		}
		return name, nil
	}
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
		if b.Len() >= MaxName {
			break
		}
	}
	made := strings.Trim(b.String(), "-")
	if !IsName(made) {
		return "", inputErr("send a name for the page: %s", nameRule)
	}
	return made, nil
}

// agentNamed is how a page's agent should be named, for the errors that refuse one. It gives
// no name to copy: models send an example name as their own.
const agentNamed = "the name of the code or job that sends the page's data, or your own name when you " +
	`send it yourself; the page shows it as "Ask" and that name`

// generic are names that say nothing about who made a page: "Ask agent" tells the owner
// nothing, and every page would say it.
var generic = map[string]bool{"agent": true, "assistant": true, "ai": true, "bot": true, "model": true}

// agentLabel is the name a page shows for whoever made it ("Ask incident-tracker"). It's
// shown on the hub's own screens, so it's kept to one short line of plain text.
func agentLabel(agent string) (string, error) {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return "", inputErr("send agent: %s", agentNamed)
	}
	if generic[strings.ToLower(agent)] {
		return "", inputErr("agent %q doesn't say who made the page: send %s", agent, agentNamed)
	}
	if utf8.RuneCountInString(agent) > MaxAgent {
		return "", inputErr("agent must be at most %d characters: a short name", MaxAgent)
	}
	for _, r := range agent {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == ' ' || r == ' ' {
			return "", inputErr("agent must be plain text on one line: a short name")
		}
	}
	return agent, nil
}

// draft is a layout as a caller sent it.
type draft struct {
	Title      string
	Style      string
	Source     string
	DataSchema json.RawMessage
	SampleData json.RawMessage
}

func checkTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > MaxTitle {
		return "", inputErr("title is required and must be at most %d characters", MaxTitle)
	}
	return title, nil
}

// prepare checks the title, compiles the source and checks the schema and the sample data,
// when the draft has a sample.
func (s *Service) prepare(d draft) (store.Layout, error) {
	var err error
	if d.Title, err = checkTitle(d.Title); err != nil {
		return store.Layout{}, err
	}
	if err := checkStyle(d.Style); err != nil {
		return store.Layout{}, err
	}
	if s.Compiler == nil {
		return store.Layout{}, ErrKitNotBuilt
	}
	js, err := s.Compiler.Compile(d.Source)
	if err != nil {
		var ce *compile.Error
		if errors.As(err, &ce) {
			return store.Layout{}, inputErr("the page doesn't compile:\n%s", ce.Error())
		}
		return store.Layout{}, err
	}
	// Refused rather than warned about: such a page fails as it opens, for everyone, and the
	// fix is always the same. The frame stops it either way; this tells the agent first.
	if found := storage(stripComments(js)); len(found) > 0 {
		return store.Layout{}, inputErr("the page uses %s, which a sealed page doesn't have, so it would fail "+
			"as it opens. Keep what the owner does on the page with usePageState from \"hitokoma\" instead (it "+
			"survives a reload and shows in their other tabs), and send the page again", strings.Join(found, " and "))
	}
	schema, err := ParseSchema(d.DataSchema)
	if err != nil {
		return store.Layout{}, err
	}
	// A page made from its real data alone brings no sample: Create checks that data as it
	// was sent and keeps it as the sample. Every other draft has one.
	if len(d.SampleData) > 0 {
		if err := Check(schema, d.SampleData, "sample_data"); err != nil {
			// Small models often send the sample as a string holding JSON. Decode it only
			// when the schema refuses it as sent and accepts what it holds: a string can be
			// valid sample data in its own right.
			inner, ok := JSONInString(d.SampleData)
			if !ok || Check(schema, inner, "sample_data") != nil {
				return store.Layout{}, err
			}
			d.SampleData = inner
		}
	}
	return store.Layout{
		Title: d.Title, Style: d.Style, Source: d.Source, CompiledJS: js, KitHash: s.KitHash,
		DataSchema: d.DataSchema, SampleData: d.SampleData,
	}, nil
}

// JSONInString reports whether raw is a JSON string whose content is a JSON object or
// list, and returns that content: what a model sends when it wraps JSON in quotes.
func JSONInString(raw json.RawMessage) (json.RawMessage, bool) {
	var inner string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &inner) != nil {
		return nil, false
	}
	trimmed := strings.TrimSpace(inner)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') || !json.Valid([]byte(trimmed)) {
		return nil, false
	}
	return json.RawMessage(trimmed), true
}

// ParseSchema reads a JSON Schema and prepares it for validation.
func ParseSchema(raw json.RawMessage) (*jsonschema.Resolved, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, inputErr("data_schema is required: a JSON Schema describing the page's data")
	}
	if len(raw) > MaxJSONBytes {
		return nil, inputErr("data_schema is over %d KB", MaxJSONBytes>>10)
	}
	switch strings.TrimSpace(string(raw))[0] {
	case 'n':
		return nil, inputErr("data_schema must be a JSON Schema, not null")
	case '"', '[':
		return nil, inputErr(`data_schema must be a JSON Schema object, such as {"type": "object", ` +
			`"properties": {...}}, sent as an object, not as a string or a list`)
	}
	if err := checkRefs(raw); err != nil {
		var ie *InputError
		if errors.As(err, &ie) {
			return nil, err
		}
		return nil, inputErr("data_schema isn't valid JSON: %v", err)
	}
	var sch jsonschema.Schema
	if err := json.Unmarshal(raw, &sch); err != nil {
		return nil, inputErr("data_schema isn't a valid JSON Schema: %v", err)
	}
	resolved, err := sch.Resolve(nil)
	if err != nil {
		return nil, inputErr("data_schema can't be used: %v", err)
	}
	return resolved, nil
}

// Check validates data against a schema. field names the input in error messages.
func Check(schema *jsonschema.Resolved, raw json.RawMessage, field string) error {
	if len(raw) == 0 {
		return inputErr("%s is required", field)
	}
	if len(raw) > MaxJSONBytes {
		return inputErr("%s is over %d KB", field, MaxJSONBytes>>10)
	}
	if tooDeep(raw) {
		return inputErr("%s is nested more than %d levels deep", field, MaxJSONDepth)
	}
	if !json.Valid(raw) {
		return inputErr("%s isn't valid JSON", field)
	}
	// The reasons, which quote the data, go on lines of their own: the log keeps only a
	// refusal's first line.
	var bad *DataError
	if err := validate(schema, raw); errors.As(err, &bad) {
		return inputErr("%s doesn't match data_schema:\n- %s", field, strings.Join(bad.Reasons, "\n- "))
	}
	return nil
}

// tooDeep reports whether JSON nests objects and lists more than MaxJSONDepth deep.
func tooDeep(raw json.RawMessage) bool {
	depth, inString, escaped := 0, false, false
	for _, c := range raw {
		switch {
		case escaped:
			escaped = false
		case inString:
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			if depth++; depth > MaxJSONDepth {
				return true
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return false
}

// DecodeJSON reads a request's JSON into v, for both doors. A field the request doesn't
// take is refused, so a misspelled one isn't silently dropped.
//
// A page's data, its sample and its data shape are kept as json.RawMessage: exactly the
// text that was sent. Decoding them into Go values and writing them back would sort their
// keys, which are a table's columns in the order the agent chose, and round numbers past
// 2^53, which are often ids.
func DecodeJSON(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return inputErr("the request isn't the JSON this takes: %v", err)
	}
	if dec.More() {
		return inputErr("the request has something after its JSON")
	}
	return nil
}

// sent reports whether a request carried a JSON value in a field: something other than
// nothing at all or null.
func sent(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) > 0 && string(t) != "null"
}

// storeNotFound turns the store's "no such row" into the page rules' ErrNotFound.
func storeNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotFound
	}
	return err
}

// PageURL is the link the hub's owner opens.
func (s *Service) PageURL(name string) string { return s.PublicURL + "/p/" + name }

// DataURL is where an agent's code sends a page's data.
func (s *Service) DataURL(name string) string { return s.PublicURL + "/api/v1/pages/" + name + "/data" }
