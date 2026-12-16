package pages

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// EditIn is one exact replacement in a page's source.
type EditIn struct {
	Old string `json:"old" jsonschema:"text to replace, copied exactly from the page's source, spaces and line breaks included; it must appear there once, so include a nearby line if it's short"`
	New string `json:"new" jsonschema:"the text to put in its place; empty deletes it"`
}

// UpdateIn is a change to a page: the revision it was built on, and only what changes.
// It's what PATCH /api/v1/pages/{name} takes.
type UpdateIn struct {
	BaseRevision int             `json:"base_revision" jsonschema:"the revision you read and are changing: revision from your last create_page, update_page or get_page result. If another edit arrived since, the hub refuses, so nothing is overwritten"`
	Title        *string         `json:"title,omitempty" jsonschema:"a new title"`
	Style        *string         `json:"style,omitempty" jsonschema:"a new style, only if the page's job changed"`
	Source       *string         `json:"source,omitempty" jsonschema:"the whole revised TSX file, for a large change. For a small one send edits instead"`
	Edits        []EditIn        `json:"edits,omitempty" jsonschema:"a small change to the source as exact replacements, the quickest way to change a page. Each old is copied exactly from the page's source (the one you sent, or get_page's) and appears there once; all apply together. Don't send source with edits"`
	DataSchema   json.RawMessage `json:"data_schema,omitempty" jsonschema:"a revised JSON Schema for the page's data"`
	SampleData   json.RawMessage `json:"sample_data,omitempty" jsonschema:"revised sample data; must match the schema"`
	Data         json.RawMessage `json:"data,omitempty" jsonschema:"the page's data in the new shape, when data_schema changes so that its current data no longer fits. Saved together with the edit, so the page is never blank"`
	DataAsOf     string          `json:"data_as_of,omitempty" jsonschema:"when data was true: \"now\" for data that's true as you send it, or when it was gathered, as an RFC 3339 time; required with data"`
	ClearData    bool            `json:"clear_data,omitempty" jsonschema:"when data_schema changes so the page's current data no longer fits and you have no data to send: clear it, and the page shows its sample until the next push"`
	ClearState   bool            `json:"clear_state,omitempty" jsonschema:"clear what the page's code kept for its owner (get_page's state), when the new code reads it differently: the page starts again from its usePageState defaults"`
}

// UpdatePageIn is update_page's input: the page, and the change.
type UpdatePageIn struct {
	Name string `json:"name" jsonschema:"the page's name"`
	UpdateIn
}

// Update changes a page. What the change leaves out stays as it is; the result is compiled
// and checked like a new page, and is live at once.
//
// A page with real data is never left blank by accident: if the change makes the data
// shape one the page's data no longer fits, it's refused unless it brings data in the new
// shape or says to clear it.
func (s *Service) Update(ctx context.Context, name string, in UpdateIn) (PageOut, error) {
	in0 := in
	if in.Title == nil && in.Style == nil && in.Source == nil && len(in.Edits) == 0 &&
		!sent(in.DataSchema) && !sent(in.SampleData) && !sent(in.Data) && !in.ClearData && !in.ClearState {
		return PageOut{}, inputErr("send at least one of title, style, source, edits, data_schema, sample_data or clear_state")
	}
	if in.Source != nil && len(in.Edits) > 0 {
		return PageOut{}, inputErr("send source or edits, not both: edits change the page's source, source replaces it")
	}
	p, err := s.Page(ctx, name)
	if err != nil {
		return PageOut{}, err
	}
	switch {
	case in.BaseRevision < 1:
		return PageOut{}, inputErr("base_revision is required: the revision you read and changed "+
			"(revision from get_page, now %d)", p.LayoutRev)
	case in.BaseRevision != p.LayoutRev:
		return PageOut{}, inputErr("revision %d is the page's, not %d: another edit arrived after the one "+
			"you read. Call get_page, then make your change again on revision %d",
			p.LayoutRev, in.BaseRevision, p.LayoutRev)
	}

	d := draft{Title: p.Title, Style: p.Style, Source: p.Source, DataSchema: p.DataSchema, SampleData: p.SampleData}
	if len(in.Edits) > 0 {
		edits := make([]Edit, len(in.Edits))
		for i, e := range in.Edits {
			edits[i] = Edit(e)
		}
		if d.Source, err = ApplyEdits(p.Source, edits, p.LayoutRev); err != nil {
			return PageOut{}, err
		}
	}
	if in.Title != nil {
		d.Title = *in.Title
	}
	if in.Style != nil {
		d.Style = *in.Style
	}
	if in.Source != nil {
		d.Source = *in.Source
	}
	if sent(in.DataSchema) {
		d.DataSchema = schemaJSON(in.DataSchema)
	}
	if sent(in.SampleData) {
		d.SampleData = in.SampleData
	}
	layout, err := s.prepare(d)
	if err != nil {
		var in *InputError
		if sent(in0.DataSchema) && !sent(in0.SampleData) && errors.As(err, &in) && strings.HasPrefix(in.Msg, "sample_data doesn't match") {
			return PageOut{}, &InputError{Msg: "the page's sample no longer fits the new data_schema: send sample_data " +
				"in the new shape with it.\n" + strings.TrimPrefix(in.Msg, "sample_data doesn't match data_schema:\n")}
		}
		return PageOut{}, err
	}
	schema, err := ParseSchema(layout.DataSchema)
	if err != nil {
		return PageOut{}, err
	}

	change := store.LayoutChange{Layout: layout, Clear: in.ClearData, ClearState: in.ClearState}
	if sent(in.Data) {
		u, err := parsePush(PushIn{Data: in.Data, DataAsOf: in.DataAsOf})
		if err != nil {
			return PageOut{}, err
		}
		var bad *DataError
		if err := validate(schema, u.Data); errors.As(err, &bad) {
			return PageOut{}, inputErr("data doesn't match the new data_schema:\n- %s", strings.Join(bad.Reasons, "\n- "))
		}
		change.Data = &u
	} else if !in.ClearData {
		// Said here, with the reasons, before anything is written. The store checks again
		// as it writes, in case data arrived in between.
		if cur, err := s.Store.PageData(ctx, p.ID); err == nil && cur.Data != nil {
			var bad *DataError
			if errors.As(validate(schema, cur.Data), &bad) {
				return PageOut{}, unfit(bad.Reasons)
			}
		} else if err != nil && !errors.Is(err, store.ErrNotFound) {
			return PageOut{}, err
		}
	}
	fits := func(raw json.RawMessage) bool { return validate(schema, raw) == nil }
	updated, data, found, err := s.Store.UpdateLayout(ctx, p.ID, p.LayoutRev, change, fits)
	switch {
	case errors.Is(err, store.ErrConflict):
		return PageOut{}, inputErr("another edit to this page arrived first. Call get_page to see it, " +
			"then make your change again")
	case errors.Is(err, store.ErrDataUnfit):
		return PageOut{}, unfit(nil)
	case errors.Is(err, store.ErrNotFound): // deleted while it compiled
		return PageOut{}, noPage(name)
	case err != nil:
		return PageOut{}, err
	}
	s.bell().ring(pageBell(p.ID)) // pages open on it load the new layout

	hasData := found && data.Data != nil
	cleared := found && data.ClearedAtRev == updated.LayoutRev
	warnings := s.lint(updated.Layout)
	if change.Data != nil {
		warnings = append(warnings, oldData(change.Data.DataAsOf, data.ReceivedAt)...)
	}
	next := "The change is live at page_url, for the owner and for anyone they shared the page with. " +
		"Tell the owner what changed."
	if cleared {
		next = "The change is live, and the page's data, which no longer fit, was cleared: the page shows " +
			"its sample to the owner and waits for data elsewhere. Send data in the new shape with push_data, " +
			"or from the agent's code as send_data shows."
	}
	if !hasData && !cleared {
		next += " The page still shows its sample, and a shared link waits for data: send the data with " +
			"push_data once it's real (an app's starting content is)."
	}
	if data.State.State != nil {
		next += " What the page's code kept for its owner (get_page's state) was kept: if the new code reads " +
			"it differently, send clear_state: true."
	}
	if len(warnings) > 0 {
		next += " If a warning points at a real problem you haven't tried to fix yet, fix it in one more " +
			"update_page; leave the rest and mention them."
	}
	return PageOut{PageRef: s.ref(updated, hasData), Warnings: warnings, Next: next}, nil
}

// unfit refuses an edit that would leave a page with data blank, and says both ways out.
func unfit(reasons []string) error {
	msg := "this change makes data_schema one the page's current data no longer fits"
	if len(reasons) > 0 {
		msg += ":\n- " + strings.Join(reasons, "\n- ") + "\n"
	} else {
		msg += ". "
	}
	return &InputError{Msg: msg + "Send the data in the new shape as data, with data_as_of, in the same call, " +
		"and the page changes whole. Or send clear_data: true, and the page shows its sample until the next push."}
}

// Delete removes a page for good, with its data and messages. id is the hidden id of the
// page the caller was looking at: if the name now belongs to another page (this one was
// deleted and a new one made under its name), nothing is deleted.
// OwnersPage returns the page named name if it's still the one the owner's screen was
// showing: id is the hidden id that screen had. A page deleted since, its name taken by
// another, is refused, so a dialog left open never acts on, or shows, the page that took
// the name.
func (s *Service) OwnersPage(ctx context.Context, name, id string) (store.Page, error) {
	p, err := s.Page(ctx, name)
	if err != nil {
		return store.Page{}, err
	}
	if id == "" || p.ID != id {
		return store.Page{}, inputErr("this isn't the page you were looking at: it was deleted, and another page now has its name. Reload to see it")
	}
	return p, nil
}

func (s *Service) Delete(ctx context.Context, name, id string) error {
	p, err := s.OwnersPage(ctx, name, id)
	if err != nil {
		return err
	}
	if err := s.Store.DeletePage(ctx, p.ID); err != nil {
		return storeNotFound(err)
	}
	s.bell().ring(pageBell(p.ID))  // pages open on it find it gone
	s.bell().ring(inboxBell(p.ID)) // and so does an agent waiting for its messages
	return nil
}
