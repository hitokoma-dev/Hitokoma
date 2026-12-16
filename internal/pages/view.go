package pages

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// View is what a page shows now, as the hub's own page fetches it before handing the data
// to the sealed frame.
type View struct {
	// PageID and LayoutRev name the layout this data belongs with. The frame's address
	// carries both, and the hub serves the frame only while they're current.
	PageID    string `json:"page_id"`
	LayoutRev int    `json:"layout_rev"`
	DataRev   int64  `json:"data_rev"`
	// Title is the page's title now: an edit can change it under an open tab.
	Title string `json:"title"`
	// Sample says the data is the page's sample: nothing real has arrived, or an edit
	// cleared what had. Only the owner is shown the sample.
	Sample   bool     `json:"sample"`
	Delivery Delivery `json:"delivery"`
	// State is what the page's code keeps for its owner, and StateRev its revision: the
	// hub's page hands it to the frame apart from the data, which it never counts as. A
	// visitor gets it only if the owner chose to show it when sharing, and only once the
	// page has data, as they get nothing of the sample. Their StateRev is the one they're
	// told (Page.VisitorStateRev): it rises when the state is hidden, with State empty, so
	// an open tab clears what it showed.
	State     json.RawMessage `json:"state,omitempty"`
	StateRev  int64           `json:"state_rev,omitempty"`
	Freshness *Freshness      `json:"freshness,omitempty"`
	// Broken says the page's code no longer compiles with this hub's kit, after an
	// upgrade, so there's nothing to show. CompileError says why, to the owner alone.
	Broken       bool   `json:"broken,omitempty"`
	CompileError string `json:"compile_error,omitempty"`
}

// Delivery is what goes into the sealed frame: the data, or why there's none. Never
// freshness, which the hub shows in its own bar.
type Delivery struct {
	Data    json.RawMessage `json:"data,omitempty"`
	Waiting bool            `json:"waiting,omitempty"`
	// Reason is "new_layout" when an edit changed the data's shape and cleared the data.
	Reason string `json:"reason,omitempty"`
	// ReadOnly tells the page its buttons can't answer: the view is a shared one.
	ReadOnly bool `json:"readOnly,omitempty"`
}

// Freshness says when a page's data is from and how its last run went.
type Freshness struct {
	DataAsOf      string `json:"data_as_of,omitempty"`
	RunStatus     string `json:"run_status"`
	ReceivedAt    string `json:"received_at"`
	NextUpdateDue string `json:"next_update_due,omitempty"`
	ChangeNote    string `json:"change_note,omitempty"`
}

// FreshnessOf describes stored data's freshness.
func FreshnessOf(d store.PageData) *Freshness {
	return &Freshness{
		DataAsOf: timeString(d.DataAsOf), RunStatus: d.RunStatus, ReceivedAt: timeString(d.ReceivedAt),
		NextUpdateDue: timeString(d.NextUpdateDue), ChangeNote: d.ChangeNote,
	}
}

func timeString(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// ViewOf returns the page named name with what it shows now. The owner sees the sample
// until data arrives; a visitor with a share link waits for the real thing.
func (s *Service) ViewOf(ctx context.Context, name string, owner bool) (store.Page, View, error) {
	if !IsName(name) {
		return store.Page{}, View{}, ErrNotFound
	}
	p, d, found, err := s.Store.PageWithData(ctx, name)
	if errors.Is(err, store.ErrNotFound) {
		return store.Page{}, View{}, ErrNotFound
	}
	if err != nil {
		return store.Page{}, View{}, err
	}
	v := View{PageID: p.ID, LayoutRev: p.LayoutRev, DataRev: d.Revision, Title: p.Title}
	if p.CompileError != "" {
		v.Broken = true
		if owner {
			v.CompileError = p.CompileError
		}
	}
	if found {
		v.Freshness = FreshnessOf(d)
	}
	switch {
	case found && d.Data != nil:
		v.Delivery.Data = d.Data
	case owner:
		v.Sample = true
		v.Delivery.Data = p.SampleData
	default:
		v.Delivery.Waiting = true
		if d.ClearedAtRev != 0 {
			v.Delivery.Reason = "new_layout"
		}
	}
	v.Delivery.ReadOnly = !owner
	switch {
	case owner:
		v.State, v.StateRev = d.State.State, d.State.Revision
	case found && d.Data != nil:
		v.StateRev = p.VisitorStateRev
		if p.ShowsState {
			v.State = d.State.State
		}
	}
	return p, v, nil
}
