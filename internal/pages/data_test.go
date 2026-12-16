package pages_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
	"github.com/hitokoma-dev/hitokoma/internal/testutil"
)

const asOf = "2026-11-16T09:00:00Z"

func push(n string) pages.PushIn {
	return pages.PushIn{Data: json.RawMessage(`{"n":` + n + `}`), DataAsOf: asOf}
}

func TestPush(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")

	out, err := hub.Pages.Push(ctx, "signups", pages.PushIn{
		Data: json.RawMessage(`{"n":57}`), DataAsOf: asOf, NextUpdateDue: "2026-11-23T09:00:00+01:00",
		ChangeNote: "  9 more than last week.  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	f := out.Freshness
	if out.Name != "signups" || f.DataAsOf != asOf || f.RunStatus != "complete" ||
		f.NextUpdateDue != "2026-11-23T08:00:00Z" || f.ChangeNote != "9 more than last week." {
		t.Errorf("the push's answer: %+v", out)
	}
	got, _ := hub.Pages.Get(ctx, "signups")
	if string(got.Data) != `{"n":57}` || got.DataAsOf != asOf || got.ShowsSample {
		t.Errorf("get_page after a push: %s %s %v", got.Data, got.DataAsOf, got.ShowsSample)
	}

	// A partial run says so; a failed run keeps the last good data and when it was from.
	if out, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"n":58}`), DataAsOf: asOf, RunStatus: "partial"}); err != nil || out.Freshness.RunStatus != "partial" {
		t.Errorf("a partial run: %+v, %v", out, err)
	}
	out, err = hub.Pages.Push(ctx, "signups", pages.PushIn{RunStatus: "failed", ChangeNote: "The source was down."})
	if err != nil || out.Freshness.RunStatus != "failed" || out.Freshness.DataAsOf != asOf {
		t.Errorf("a failed run: %+v, %v", out, err)
	}
	if got, _ := hub.Pages.Get(ctx, "signups"); string(got.Data) != `{"n":58}` {
		t.Errorf("a failed run should keep the last good data, got %s", got.Data)
	}
}

// Data dated days before its push is stored, and the answer asks whether that's right:
// often it was written now and stamped with a date from inside it.
func TestPushWarnsAboutOldData(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")
	at := func(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }

	out, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"n":57}`), DataAsOf: at(76 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "data_as_of is 3 days before this push") ||
		!strings.Contains(out.Warnings[0], "so the page shows this data as of ") ||
		!strings.Contains(out.Warnings[0], `Keep it if that's when the data was gathered. If the data is current, send it again with push_data and data_as_of "now"`) {
		t.Errorf("a push from 3 days ago: %q", out.Warnings)
	}
	if got, _ := hub.Pages.Get(ctx, "signups"); string(got.Data) != `{"n":57}` {
		t.Errorf("old data is still stored, got %s", got.Data)
	}
	for name, in := range map[string]pages.PushIn{
		"stamped now":       {Data: json.RawMessage(`{"n":58}`), DataAsOf: at(0)},
		"gathered at night": {Data: json.RawMessage(`{"n":58}`), DataAsOf: at(9 * time.Hour)},
		"a failed run":      {RunStatus: "failed"},
	} {
		if out, err := hub.Pages.Push(ctx, "signups", in); err != nil || len(out.Warnings) != 0 {
			t.Errorf("%s: %q, %v", name, out.Warnings, err)
		}
	}
	// update_page with data says the same.
	got, _ := hub.Pages.Get(ctx, "signups")
	edited, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{
		BaseRevision: got.Revision, Title: ptr("Signups"), Data: json.RawMessage(`{"n":59}`), DataAsOf: at(30 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(edited.Warnings, func(w string) bool { return strings.Contains(w, "data_as_of is 30 hours before this push") }) {
		t.Errorf("update_page with old data: %q", edited.Warnings)
	}
}

// "now" is an agent with no clock saying its data is true as it sends it: the hub stamps
// the time, so the page never shows it as old.
func TestPushNow(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")
	before := time.Now().Truncate(time.Second)
	out, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"n":57}`), DataAsOf: "now"})
	if err != nil {
		t.Fatal(err)
	}
	asOf, err := time.Parse(time.RFC3339, out.Freshness.DataAsOf)
	if err != nil || asOf.Before(before) || asOf.After(time.Now()) || len(out.Warnings) != 0 {
		t.Errorf("a push as of now: %+v, %v", out, err)
	}
	// update_page takes it too: data dated days ago is replaced by data as of now.
	if _, err := hub.Pages.Push(ctx, "signups", push("57")); err != nil {
		t.Fatal(err)
	}
	got, _ := hub.Pages.Get(ctx, "signups")
	before = time.Now().Truncate(time.Second)
	if _, err := hub.Pages.Update(ctx, "signups", pages.UpdateIn{
		BaseRevision: got.Revision, Title: ptr("Signups"), Data: json.RawMessage(`{"n":58}`), DataAsOf: "now",
	}); err != nil {
		t.Fatalf("update_page with data as of now: %v", err)
	}
	got, _ = hub.Pages.Get(ctx, "signups")
	if asOf, err := time.Parse(time.RFC3339, got.DataAsOf); err != nil || asOf.Before(before) || string(got.Data) != `{"n":58}` {
		t.Errorf("after update_page with data as of now: %s as of %s", got.Data, got.DataAsOf)
	}
	// Only the one word: anything else that isn't a time is refused, saying both forms.
	for _, word := range []string{"Now", "today", " now"} {
		_, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"n":1}`), DataAsOf: word})
		var in *pages.InputError
		if !errors.As(err, &in) || !strings.Contains(in.Msg, "data_as_of must be an RFC 3339 time") ||
			!strings.Contains(in.Msg, `or "now"`) {
			t.Errorf("data_as_of %q: %v", word, err)
		}
	}
}

func TestPushRefuses(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")
	if _, err := hub.Pages.Push(ctx, "signups", push("57")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		in   pages.PushIn
		want string
	}{
		"no data":                   {pages.PushIn{DataAsOf: asOf}, `data is required unless run_status is "failed"`},
		"null data":                 {pages.PushIn{Data: json.RawMessage(`null`), DataAsOf: asOf}, "data is required"},
		"no time":                   {pages.PushIn{Data: json.RawMessage(`{"n":1}`)}, "data_as_of is required"},
		"a time with no zone":       {pages.PushIn{Data: json.RawMessage(`{"n":1}`), DataAsOf: "2026-11-16T09:00:00"}, "data_as_of must be an RFC 3339 time with a time zone"},
		"a due time that isn't one": {pages.PushIn{Data: json.RawMessage(`{"n":1}`), DataAsOf: asOf, NextUpdateDue: "tomorrow"}, "next_update_due must be"},
		"a failed run with data":    {pages.PushIn{Data: json.RawMessage(`{"n":1}`), RunStatus: "failed"}, "a failed run sends no data"},
		"an unknown status":         {pages.PushIn{Data: json.RawMessage(`{"n":1}`), DataAsOf: asOf, RunStatus: "done"}, "run_status must be"},
		"a long note":               {pages.PushIn{Data: json.RawMessage(`{"n":1}`), DataAsOf: asOf, ChangeNote: strings.Repeat("x", 501)}, "change_note must be at most 500"},
		"data nested too deeply":    {pages.PushIn{Data: json.RawMessage(`{"n":1,"d":` + strings.Repeat("[", 101) + strings.Repeat("]", 101) + `}`), DataAsOf: asOf}, "nested more than 100 levels"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := hub.Pages.Push(ctx, "signups", tc.in)
			var in *pages.InputError
			if !errors.As(err, &in) || !strings.Contains(in.Msg, tc.want) {
				t.Errorf("want an input error containing %q, got %v", tc.want, err)
			}
		})
	}
	// Data that doesn't match the shape is refused with readable reasons.
	_, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"n":"many"}`), DataAsOf: asOf})
	var bad *pages.DataError
	if !errors.As(err, &bad) || len(bad.Reasons) != 1 || !strings.HasPrefix(bad.Reasons[0], "n: ") {
		t.Errorf("data of the wrong shape: %v %+v", err, bad)
	}
	if _, err := hub.Pages.Push(ctx, "nope", push("1")); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a push to no page: %v", err)
	}
	// Nothing refused changed what the page shows.
	if got, _ := hub.Pages.Get(ctx, "signups"); string(got.Data) != `{"n":57}` {
		t.Errorf("after refused pushes the page shows %s", got.Data)
	}
}

func update(t *testing.T, hub *testutil.Hub, in pages.UpdateIn) (pages.PageOut, error) {
	t.Helper()
	return hub.Pages.Update(t.Context(), "signups", in)
}

func ptr[T any](v T) *T { return &v }

func TestUpdate(t *testing.T) {
	hub := testutil.New(t)
	hub.CreatePage(t, "signups")

	out, err := update(t, hub, pages.UpdateIn{BaseRevision: 1, Edits: []pages.EditIn{
		{Old: "return <p>{d.n}</p>", New: "return <p>{d.n} signups</p>"},
	}})
	if err != nil {
		t.Fatalf("an edit: %v", err)
	}
	if out.Revision != 2 || out.Name != "signups" || !strings.Contains(out.Next, "live") {
		t.Errorf("the edit's answer: %+v", out)
	}
	// The page has no data yet, so the answer still says to send it once it's real.
	if !strings.Contains(out.Next, "still shows its sample") || !strings.Contains(out.Next, "push_data") {
		t.Errorf("an edit to a page on its sample should say to send its data: %s", out.Next)
	}
	got, _ := hub.Pages.Get(t.Context(), "signups")
	if !strings.Contains(got.Source, "{d.n} signups") || got.Title != "Test page" || got.Revision != 2 {
		t.Errorf("the page after an edit: %+v", got.PageRef)
	}
	// Only what's sent changes.
	if out, err := update(t, hub, pages.UpdateIn{BaseRevision: 2, Title: ptr("Signups"), Style: ptr("monitor")}); err != nil || out.Title != "Signups" || out.Revision != 3 {
		t.Errorf("a new title and style: %+v, %v", out, err)
	}
	if got, _ := hub.Pages.Get(t.Context(), "signups"); got.Style != "monitor" || !strings.Contains(got.Source, "{d.n} signups") {
		t.Errorf("a title change touched the source: %+v", got)
	}
}

func TestUpdateRefuses(t *testing.T) {
	hub := testutil.New(t)
	hub.CreatePage(t, "signups")
	if _, err := update(t, hub, pages.UpdateIn{BaseRevision: 1, Title: ptr("Signups")}); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		in   pages.UpdateIn
		want string
	}{
		"nothing to change":                {pages.UpdateIn{BaseRevision: 2}, "send at least one of"},
		"no base":                          {pages.UpdateIn{Title: ptr("x")}, "base_revision is required: the revision you read and changed (revision from get_page, now 2)"},
		"a stale base":                     {pages.UpdateIn{BaseRevision: 1, Title: ptr("x")}, "revision 2 is the page's, not 1: another edit arrived"},
		"a base from the future":           {pages.UpdateIn{BaseRevision: 9, Title: ptr("x")}, "revision 2 is the page's, not 9"},
		"source and edits":                 {pages.UpdateIn{BaseRevision: 2, Source: ptr(testutil.PageSource), Edits: []pages.EditIn{{Old: "a", New: "b"}}}, "send source or edits, not both"},
		"an edit that isn't in the source": {pages.UpdateIn{BaseRevision: 2, Edits: []pages.EditIn{{Old: "nowhere", New: "x"}}}, "its old text isn't in revision 2's source"},
		"an edit that breaks the page":     {pages.UpdateIn{BaseRevision: 2, Edits: []pages.EditIn{{Old: "return <p>", New: "return <p"}}}, "the page doesn't compile"},
		"an edit that uses storage": {pages.UpdateIn{BaseRevision: 2, Edits: []pages.EditIn{{Old: "return <p>", New: `return <p ref={() => localStorage.clear()}>`}}},
			"the page uses localStorage, which a sealed page doesn't have"},
		"an unknown style":            {pages.UpdateIn{BaseRevision: 2, Style: ptr("classic")}, "style must be one of"},
		"a sample the schema refuses": {pages.UpdateIn{BaseRevision: 2, SampleData: json.RawMessage(`{"n":"many"}`)}, "sample_data doesn't match data_schema"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := update(t, hub, tc.in)
			var in *pages.InputError
			if !errors.As(err, &in) || !strings.Contains(in.Msg, tc.want) {
				t.Errorf("want an input error containing %q, got %v", tc.want, err)
			}
		})
	}
	if _, err := hub.Pages.Update(t.Context(), "nope", pages.UpdateIn{BaseRevision: 1, Title: ptr("x")}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("an edit to no page: %v", err)
	}
	if got, _ := hub.Pages.Get(t.Context(), "signups"); got.Revision != 2 {
		t.Errorf("a refused edit changed the page: revision %d", got.Revision)
	}
}

// A page with data is never left blank by accident: an edit that changes the data's shape
// so the data no longer fits must bring data in the new shape, or say to clear it.
func TestAnEditNeverBlanksAPageByAccident(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")
	const newShape = `{"type":"object","properties":{"count":{"type":"number"}},"required":["count"]}`
	const newSource = `import { usePageData } from "hitokoma";
export default function Page() { const d = usePageData<{ count: number }>(); return <p>{d.count}</p>; }`
	change := pages.UpdateIn{
		BaseRevision: 1, Source: ptr(newSource),
		DataSchema: json.RawMessage(newShape), SampleData: json.RawMessage(`{"count":1}`),
	}

	// While the page shows only its sample, the shape changes freely.
	out, err := update(t, hub, change)
	if err != nil || out.Revision != 2 || !out.ShowsSample {
		t.Fatalf("a shape change on a page with no data: %+v, %v", out, err)
	}
	if _, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"count":57}`), DataAsOf: asOf}); err != nil {
		t.Fatal(err)
	}

	// With data, a change the data doesn't fit is refused, with why and both ways out.
	back := pages.UpdateIn{
		BaseRevision: 2, Source: ptr(testutil.PageSource),
		DataSchema: json.RawMessage(testutil.PageSchema), SampleData: json.RawMessage(testutil.PageSample),
	}
	_, err = update(t, hub, back)
	var in *pages.InputError
	if !errors.As(err, &in) {
		t.Fatalf("a shape change that orphans the data: %v", err)
	}
	for _, want := range []string{"no longer fits", "n", "data_as_of", "clear_data: true"} {
		if !strings.Contains(in.Msg, want) {
			t.Errorf("the refusal should mention %q: %s", want, in.Msg)
		}
	}
	if got, _ := hub.Pages.Get(ctx, "signups"); got.Revision != 2 || string(got.Data) != `{"count":57}` {
		t.Errorf("a refused edit changed the page: %+v %s", got.PageRef, got.Data)
	}

	// Data in the new shape goes in with the layout: the page is never without data.
	withData := back
	withData.Data, withData.DataAsOf = json.RawMessage(`{"n":58}`), "2026-11-17T09:00:00Z"
	out, err = update(t, hub, withData)
	if err != nil || out.Revision != 3 || out.ShowsSample || strings.Contains(out.Next, "still shows its sample") {
		t.Fatalf("an edit that brings its data: %+v, %v", out, err)
	}
	got, _ := hub.Pages.Get(ctx, "signups")
	if string(got.Data) != `{"n":58}` || got.DataAsOf != "2026-11-17T09:00:00Z" {
		t.Errorf("the data after the edit: %s %s", got.Data, got.DataAsOf)
	}
	// That data must fit the new shape, and say when it was true.
	bad := change
	bad.BaseRevision, bad.Data, bad.DataAsOf = 3, json.RawMessage(`{"count":"many"}`), asOf
	if _, err := update(t, hub, bad); !errors.As(err, &in) || !strings.Contains(in.Msg, "data doesn't match the new data_schema") {
		t.Errorf("data that doesn't fit the new shape: %v", err)
	}
	bad.Data, bad.DataAsOf = json.RawMessage(`{"count":1}`), ""
	if _, err := update(t, hub, bad); !errors.As(err, &in) || !strings.Contains(in.Msg, "data_as_of is required") {
		t.Errorf("data with no time: %v", err)
	}

	// Told to clear, the edit goes through: the owner sees the sample again, a visitor waits.
	cleared := change
	cleared.BaseRevision, cleared.ClearData = 3, true
	out, err = update(t, hub, cleared)
	if err != nil || out.Revision != 4 || !out.ShowsSample || !strings.Contains(out.Next, "cleared") ||
		strings.Contains(out.Next, "still shows its sample") {
		t.Fatalf("an edit told to clear says so, once: %+v, %v", out, err)
	}
	_, owner, _ := hub.Pages.ViewOf(ctx, "signups", true)
	_, visitor, _ := hub.Pages.ViewOf(ctx, "signups", false)
	if !owner.Sample || string(owner.Delivery.Data) != `{"count":1}` {
		t.Errorf("the owner after a clearing: %+v", owner)
	}
	if !visitor.Delivery.Waiting || visitor.Delivery.Reason != "new_layout" || visitor.Delivery.Data != nil {
		t.Errorf("a visitor after a clearing: %+v", visitor.Delivery)
	}
	// clear_data on an edit the data still fits clears nothing.
	if _, err := hub.Pages.Push(ctx, "signups", pages.PushIn{Data: json.RawMessage(`{"count":60}`), DataAsOf: asOf}); err != nil {
		t.Fatal(err)
	}
	if out, err := update(t, hub, pages.UpdateIn{BaseRevision: 4, Title: ptr("Signups"), ClearData: true}); err != nil || out.ShowsSample {
		t.Errorf("clear_data when the data still fits: %+v, %v", out, err)
	}
}

func TestDelete(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	first := hub.CreatePage(t, "signups")
	var in *pages.InputError
	for _, id := range []string{"", "pg_another"} {
		if err := hub.Pages.Delete(ctx, "signups", id); !errors.As(err, &in) {
			t.Errorf("deleting with the id %q: %v", id, err)
		}
	}
	if err := hub.Pages.Delete(ctx, "signups", first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.Pages.Get(ctx, "signups"); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the page after deleting it: %v", err)
	}
	if err := hub.Pages.Delete(ctx, "signups", first.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("deleting it twice: %v", err)
	}
	// A screen left open on the deleted page can't delete the page that took its name,
	// though the name and the title are the same.
	second := hub.CreatePage(t, "signups")
	if err := hub.Pages.Delete(ctx, "signups", first.ID); !errors.As(err, &in) || !strings.Contains(in.Msg, "isn't the page you were looking at") {
		t.Errorf("a stale delete: %v", err)
	}
	if got, err := hub.Pages.Get(ctx, "signups"); err != nil || got.Name != "signups" {
		t.Errorf("the new page should still be there: %v", err)
	}
	_ = second
}

// An open page waits here for its stamp to change: a push, an edit or a delete wakes it at
// once, and with nothing to say it returns when its time is up.
func TestWaitChange(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	p := hub.CreatePage(t, "signups")
	now, err := hub.Pages.WaitChange(ctx, p.ID, store.Stamp{}, time.Second, anyone)
	if err != nil || now != (store.Stamp{PageID: p.ID, LayoutRev: 1}) {
		t.Fatalf("the first look: %+v, %v", now, err)
	}

	woken := func(change func()) (store.Stamp, time.Duration, error) {
		t.Helper()
		type result struct {
			st  store.Stamp
			err error
		}
		done := make(chan result, 1)
		start := time.Now()
		go func() {
			st, err := hub.Pages.WaitChange(ctx, p.ID, now, 5*time.Second, anyone)
			done <- result{st, err}
		}()
		time.Sleep(50 * time.Millisecond) // let it start waiting
		change()
		select {
		case r := <-done:
			return r.st, time.Since(start), r.err
		case <-time.After(3 * time.Second):
			t.Fatal("the wait wasn't woken")
			return store.Stamp{}, 0, nil
		}
	}

	st, took, err := woken(func() { _, _ = hub.Pages.Push(ctx, "signups", push("57")) })
	if err != nil || st.DataRev != 1 || st.LayoutRev != 1 || took > 2*time.Second {
		t.Errorf("after a push: %+v, %v, in %v", st, err, took)
	}
	now = st
	st, _, err = woken(func() { _, _ = update(t, hub, pages.UpdateIn{BaseRevision: 1, Title: ptr("Signups")}) })
	if err != nil || st.LayoutRev != 2 {
		t.Errorf("after an edit: %+v, %v", st, err)
	}
	now = st

	// Nothing changes: it returns the same stamp when its time is up.
	start := time.Now()
	st, err = hub.Pages.WaitChange(ctx, p.ID, now, 150*time.Millisecond, anyone)
	if err != nil || st != now || time.Since(start) < 100*time.Millisecond {
		t.Errorf("a wait with nothing to say: %+v, %v, after %v", st, err, time.Since(start))
	}

	_, _, err = woken(func() { _ = hub.Pages.Delete(ctx, "signups", p.ID) })
	if !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("after a delete: %v, want not found", err)
	}

	// A hub that's stopping ends every wait.
	p2 := hub.CreatePage(t, "other")
	now, _ = hub.Pages.WaitChange(ctx, p2.ID, store.Stamp{}, time.Second, anyone)
	done := make(chan error, 1)
	go func() {
		_, err := hub.Pages.WaitChange(ctx, p2.ID, now, 5*time.Second, anyone)
		done <- err
	}()
	time.Sleep(50 * time.Millisecond)
	hub.Pages.CloseWaits()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("a wait when the hub stops: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("closing the waits didn't end the wait")
	}
}

// A new data shape needs a sample that fits it, and the refusal says which to send.
func TestANewShapeNeedsANewSample(t *testing.T) {
	hub := testutil.New(t)
	hub.CreatePage(t, "signups")
	_, err := update(t, hub, pages.UpdateIn{
		BaseRevision: 1,
		DataSchema:   json.RawMessage(`{"type":"object","properties":{"count":{"type":"number"}},"required":["count"]}`),
	})
	var in *pages.InputError
	if !errors.As(err, &in) || !strings.HasPrefix(in.Msg, "the page's sample no longer fits the new data_schema: send sample_data") ||
		!strings.Contains(in.Msg, "count") {
		t.Errorf("a new shape with the old sample: %v", err)
	}
}

// Clearing a page's data clears what its last run said about the next one: the owner sees
// the sample again, and a sample is never late.
func TestClearingDataClearsItsRun(t *testing.T) {
	hub := testutil.New(t)
	ctx := t.Context()
	hub.CreatePage(t, "signups")
	if _, err := hub.Pages.Push(ctx, "signups", pages.PushIn{
		Data: json.RawMessage(`{"n":57}`), DataAsOf: asOf, NextUpdateDue: "2026-11-16T10:00:00Z", ChangeNote: "Seven this week.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := update(t, hub, pages.UpdateIn{
		BaseRevision: 1, ClearData: true,
		Source:     ptr(`import { usePageData } from "hitokoma"; export default () => <p>{usePageData<{ count: number }>().count}</p>;`),
		DataSchema: json.RawMessage(`{"type":"object","properties":{"count":{"type":"number"}},"required":["count"]}`),
		SampleData: json.RawMessage(`{"count":1}`),
	}); err != nil {
		t.Fatal(err)
	}
	_, view, _ := hub.Pages.ViewOf(ctx, "signups", true)
	f := view.Freshness
	if !view.Sample || view.Title != "Test page" || f == nil || f.DataAsOf != "" || f.NextUpdateDue != "" || f.ChangeNote != "" {
		t.Errorf("the owner's view after a clearing: %+v, freshness %+v", view, f)
	}
	// A run that fails after the clearing is still told.
	if _, err := hub.Pages.Push(ctx, "signups", pages.PushIn{RunStatus: "failed", ChangeNote: "The source was down."}); err != nil {
		t.Fatal(err)
	}
	if _, view, _ = hub.Pages.ViewOf(ctx, "signups", true); !view.Sample || view.Freshness == nil || view.Freshness.RunStatus != "failed" {
		t.Errorf("a failed run after a clearing: %+v, freshness %+v", view, view.Freshness)
	}
	listed, _ := hub.Store.ListPages(ctx)
	if l := listed[0]; l.HasData || !l.NextUpdateDue.IsZero() {
		t.Errorf("the list after a clearing: %+v", l)
	}
}
