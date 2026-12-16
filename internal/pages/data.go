package pages

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// MaxChangeNote caps the agent's note about a run.
const MaxChangeNote = 500

// PushIn is one data update from an agent's run: what push_data and PUT …/data take.
type PushIn struct {
	Data          json.RawMessage `json:"data,omitempty" jsonschema:"this run's data, matching the page's data_schema, with a fresh headline (none for an app or a freeform page). Left out for a failed run"`
	DataAsOf      string          `json:"data_as_of,omitempty" jsonschema:"when the data was true: \"now\" for data that's true as you send it (the hub stamps the time), or for data gathered earlier, when it was gathered, as an RFC 3339 time with a time zone, such as 2026-11-16T09:00:00Z. Required with data"`
	RunStatus     string          `json:"run_status,omitempty" jsonschema:"complete (the default), partial (the page shows a warning), or failed with no data: the page keeps its last good data"`
	NextUpdateDue string          `json:"next_update_due,omitempty" jsonschema:"when the next run should send data; the page says so, and says late once it has passed"`
	ChangeNote    string          `json:"change_note,omitempty" jsonschema:"what changed this run, up to 500 characters; shown above the page"`
}

// PushDataIn is push_data's input: the page, and the update.
type PushDataIn struct {
	Name string `json:"name" jsonschema:"the page's name"`
	PushIn
}

// PushOut is the answer to a data update.
type PushOut struct {
	Name      string    `json:"name"`
	PageURL   string    `json:"page_url"`
	Freshness Freshness `json:"freshness" jsonschema:"what the page now says about its data"`
	Warnings  []string  `json:"warnings,omitempty" jsonschema:"what looks wrong about the data, though it was stored, such as a data_as_of days before the push"`
}

// OldData is how long before its push data can be dated before the answer asks whether
// that's right: a run usually sends what it has just found.
const OldData = 24 * time.Hour

// oldData warns about data dated well before the hub received it. That's often data
// written now and stamped with a date from inside it, so the page calls new data old. It
// never refuses: a run may send data it gathered earlier.
func oldData(asOf, received time.Time) []string {
	age := received.Sub(asOf)
	if asOf.IsZero() || age <= OldData {
		return nil
	}
	ago := fmt.Sprintf("%d hours", int(age.Hours()))
	if age >= 48*time.Hour {
		ago = fmt.Sprintf("%d days", int(age.Hours()/24))
	}
	return []string{fmt.Sprintf("data_as_of is %s before this push, so the page shows this data as of %s. "+
		`Keep it if that's when the data was gathered. If the data is current, send it again with push_data `+
		`and data_as_of "now".`, ago, asOf.UTC().Format("Jan 2, 15:04 UTC"))}
}

// DataError means the data doesn't match the page's data shape.
type DataError struct{ Reasons []string }

// Error is the summary; the reasons travel separately, so clients don't print them twice.
func (e *DataError) Error() string { return "the data doesn't match the page's data shape" }

// ErrLayoutChanged means the page was edited while a push was being checked, twice over.
var ErrLayoutChanged = errors.New("the page was edited while this data was being checked; send it again")

// Push checks a data update against the page's data shape and stores it. Open pages show
// it at once.
func (s *Service) Push(ctx context.Context, name string, in PushIn) (PushOut, error) {
	u, err := parsePush(in)
	if err != nil {
		return PushOut{}, err
	}
	// The check is made against the layout as read; the store refuses the write if an edit
	// landed meanwhile, and then it's checked again against the new layout, once.
	for range 2 {
		p, err := s.Page(ctx, name)
		if err != nil {
			return PushOut{}, err
		}
		if u.RunStatus != store.RunFailed {
			schema, err := ParseSchema(p.DataSchema)
			if err != nil {
				return PushOut{}, err
			}
			if err := validate(schema, u.Data); err != nil {
				return PushOut{}, err
			}
		}
		d, err := s.Store.PutData(ctx, p.ID, p.LayoutRev, u)
		if errors.Is(err, store.ErrConflict) {
			continue
		}
		if errors.Is(err, store.ErrNotFound) { // deleted while it was checked
			return PushOut{}, noPage(name)
		}
		if err != nil {
			return PushOut{}, err
		}
		s.bell().ring(pageBell(p.ID)) // pages open on it fetch the new data
		return PushOut{
			Name: p.Name, PageURL: s.PageURL(p.Name), Freshness: *FreshnessOf(d),
			Warnings: oldData(u.DataAsOf, d.ReceivedAt),
		}, nil
	}
	return PushOut{}, ErrLayoutChanged
}

// parsePush checks the fields of a push. Errors are worded for the agent's developer.
func parsePush(p PushIn) (store.DataUpdate, error) {
	u := store.DataUpdate{RunStatus: p.RunStatus}
	if u.RunStatus == "" {
		u.RunStatus = store.RunComplete
	}
	switch u.RunStatus {
	case store.RunFailed:
		if sent(p.Data) {
			return u, inputErr(`a failed run sends no data; send run_status "partial" if some of it is usable`)
		}
	case store.RunComplete, store.RunPartial:
		if !sent(p.Data) {
			return u, inputErr("data is required unless run_status is \"failed\"")
		}
		raw := p.Data
		if len(raw) > MaxJSONBytes {
			return u, inputErr("data is over %d KB", MaxJSONBytes>>10)
		}
		if tooDeep(raw) {
			return u, inputErr("data is nested more than %d levels deep", MaxJSONDepth)
		}
		// Never now by default: old data would look fresh. "now" is the agent saying so, for
		// an agent with no clock to read.
		t := time.Now()
		if p.DataAsOf != "now" {
			var err error
			if t, err = parseTime(p.DataAsOf, "data_as_of"); err != nil {
				return u, inputErr(`%s, or "now" for data that's true as you send it`, err)
			}
		}
		if t.IsZero() {
			return u, inputErr(`data_as_of is required: "now" for data that's true as you send it, or when ` +
				"it was gathered, such as 2026-11-16T09:00:00Z")
		}
		u.Data, u.DataAsOf = raw, t
	default:
		return u, inputErr(`run_status must be "complete", "partial" or "failed"`)
	}
	due, err := parseTime(p.NextUpdateDue, "next_update_due")
	if err != nil {
		return u, err
	}
	u.NextUpdateDue = due
	u.ChangeNote = strings.TrimSpace(p.ChangeNote)
	if utf8.RuneCountInString(u.ChangeNote) > MaxChangeNote {
		return u, inputErr("change_note must be at most %d characters", MaxChangeNote)
	}
	return u, nil
}

// parseTime reads an RFC 3339 time, which always carries a time zone. Empty is zero.
func parseTime(s, field string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, inputErr("%s must be an RFC 3339 time with a time zone, such as 2026-11-16T09:00:00Z", field)
	}
	return t, nil
}

// validate checks data against a schema, returning a DataError with the reasons.
func validate(schema *jsonschema.Resolved, raw json.RawMessage) error {
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return &DataError{Reasons: []string{fmt.Sprintf("the data isn't valid JSON: %v", err)}}
	}
	if err := schema.Validate(v); err != nil {
		var reasons []string
		for line := range strings.Lines(err.Error()) {
			if line = strings.TrimSpace(line); line != "" {
				reasons = append(reasons, tidyReason(line))
			}
		}
		return &DataError{Reasons: reasons}
	}
	return nil
}

// tidyReason makes a validator message readable. The validator nests every step
// ("validating root: validating /properties/a: …: type: x has type …"); keep the
// innermost location, written like a[].b, and its message.
func tidyReason(s string) string {
	loc := ""
	for {
		rest, ok := strings.CutPrefix(s, "validating ")
		if !ok {
			break
		}
		path, msg, ok := strings.Cut(rest, ": ")
		if !ok {
			break
		}
		loc, s = path, msg
	}
	s = strings.TrimPrefix(s, "type: ")
	if where := readablePath(loc); where != "" {
		return where + ": " + s
	}
	return s
}

// readablePath turns a schema location such as /properties/items/items/properties/price
// into items[].price. Definitions restart the path at their name.
func readablePath(p string) string {
	var b strings.Builder
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i := 0; i < len(parts); i++ {
		switch parts[i] {
		case "properties":
			if i+1 < len(parts) {
				if b.Len() > 0 {
					b.WriteByte('.')
				}
				b.WriteString(parts[i+1])
				i++
			}
		case "items", "additionalItems", "prefixItems":
			b.WriteString("[]")
		case "$defs", "definitions":
			if i+1 < len(parts) {
				b.Reset()
				b.WriteString(parts[i+1])
				i++
			}
		}
	}
	return b.String()
}

// bell returns the service's bell, made on first use.
func (s *Service) bell() *bell {
	s.bellOnce.Do(func() { s.bellV = newBell() })
	return s.bellV
}

// CloseWaits ends every wait for good, so a hub shutting down doesn't wait for them.
func (s *Service) CloseWaits() { s.bell().close() }

// WaitChange waits until a page's stamp differs from seen, its bell rings, or max passes,
// and returns the stamp as it then stands: what an open page compares to know it should
// load the layout or fetch the data again. A ring ends the wait even when the stamp is as
// it was, since what changed may be who can open the page.
//
// allowed says whether the one waiting may still see the page. It's asked once the wait is
// listening for the bell, so access that ends between the question and the wait rings a
// bell that's heard; asked any earlier, that ring would be missed and the wait would sleep
// on. To someone who may not see it, and when it's gone, the page is ErrNotFound.
func (s *Service) WaitChange(ctx context.Context, pageID string, seen store.Stamp, max time.Duration, allowed func() bool) (store.Stamp, error) {
	// No transaction is held while waiting.
	changed := s.bell().watch(pageBell(pageID))
	if !allowed() {
		return store.Stamp{}, ErrNotFound
	}
	st, err := s.stamp(ctx, pageID)
	if err != nil || st != seen {
		return st, err
	}
	timer := time.NewTimer(max)
	defer timer.Stop()
	select {
	case <-changed:
		return s.stamp(ctx, pageID)
	case <-timer.C:
		return st, nil
	case <-ctx.Done():
		return st, ctx.Err()
	case <-s.bell().closed:
		return st, context.Canceled
	}
}

func (s *Service) stamp(ctx context.Context, pageID string) (store.Stamp, error) {
	st, err := s.Store.StampOf(ctx, pageID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Stamp{}, ErrNotFound
	}
	return st, err
}
