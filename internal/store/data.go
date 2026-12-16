package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Run statuses: how the agent's last run went.
const (
	RunComplete = "complete"
	RunPartial  = "partial"
	RunFailed   = "failed"
)

// DataUpdate is one push from an agent's run.
type DataUpdate struct {
	Data          json.RawMessage // nil for a failed run
	DataAsOf      time.Time       // zero for a failed run
	RunStatus     string
	NextUpdateDue time.Time // zero if none
	ChangeNote    string
}

// PageData is a page's latest data and how its last run went.
type PageData struct {
	Data          json.RawMessage // nil until the first good push, or after an edit cleared it
	DataAsOf      time.Time
	RunStatus     string
	ReceivedAt    time.Time
	NextUpdateDue time.Time
	ChangeNote    string
	// ClearedAtRev is nonzero when the edit that made that layout revision cleared data
	// that no longer fit.
	ClearedAtRev int
	// Revision rises with every push and every clearing, so an open page can tell its data
	// changed.
	Revision int64
	// State is what the page's code keeps for its owner. A page has it with or without
	// data, so it's filled in either way.
	State PageState
}

// PutData stores a push that was checked against the page's layout at layoutRev. If the
// layout changed since (so the check used the wrong shape), it returns ErrConflict. A
// failed run updates only how the run went: the page keeps its last good data and that
// data's data_as_of.
func (s *Store) PutData(ctx context.Context, pageID string, layoutRev int, u DataUpdate) (PageData, error) {
	var stored PageData
	err := s.inTx(ctx, func(tx *sql.Tx) error {
		var rev int
		err := tx.QueryRowContext(ctx, `SELECT layout_rev FROM pages WHERE id = ?`, pageID).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if rev != layoutRev {
			return ErrConflict
		}
		if err := putData(ctx, tx, pageID, u); err != nil {
			return err
		}
		// Read the result back in the same transaction, so a push that commits right
		// after this one can't leak into this answer.
		stored, err = readPageData(ctx, tx, pageID)
		return err
	})
	if err != nil {
		return PageData{}, err
	}
	return stored, nil
}

func putData(ctx context.Context, tx *sql.Tx, pageID string, u DataUpdate) error {
	ts := now()
	if u.RunStatus == RunFailed {
		_, err := tx.ExecContext(ctx, `INSERT INTO page_data
			(page_id, run_status, received_at, next_update_due, change_note, revision) VALUES (?, ?, ?, ?, ?, 1)
			ON CONFLICT (page_id) DO UPDATE SET run_status = excluded.run_status,
				received_at = excluded.received_at, next_update_due = excluded.next_update_due,
				change_note = excluded.change_note, revision = page_data.revision + 1`,
			pageID, u.RunStatus, ts, timeOrNull(u.NextUpdateDue), textOrNull(u.ChangeNote))
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO page_data
		(page_id, data, data_as_of, run_status, received_at, next_update_due, change_note, revision)
		VALUES (?, ?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (page_id) DO UPDATE SET data = excluded.data, data_as_of = excluded.data_as_of,
			run_status = excluded.run_status, received_at = excluded.received_at,
			next_update_due = excluded.next_update_due, change_note = excluded.change_note,
			cleared_at_rev = NULL, revision = page_data.revision + 1`,
		pageID, string(u.Data), formatTime(u.DataAsOf), u.RunStatus, ts,
		timeOrNull(u.NextUpdateDue), textOrNull(u.ChangeNote))
	return err
}

// PageData returns a page's latest data, or ErrNotFound if nothing arrived yet.
func (s *Store) PageData(ctx context.Context, pageID string) (PageData, error) {
	return readPageData(ctx, s.db, pageID)
}

// Stamp says which page an address names, which revision of its layout is current, which
// revision of its data and of its state is latest, and whether it has data.
type Stamp struct {
	PageID    string
	LayoutRev int
	DataRev   int64
	StateRev  int64
	// VisitorStateRev is the state's revision as a visitor is told it (Page.VisitorStateRev).
	VisitorStateRev int64
	// HasData says the page has data: until then a visitor is shown nothing of its state.
	HasData bool
}

// StampOf reads a page's stamp in one query: what an open page compares to know it should
// load the layout or fetch the data again.
func (s *Store) StampOf(ctx context.Context, pageID string) (Stamp, error) {
	st := Stamp{PageID: pageID}
	err := s.db.QueryRowContext(ctx, `SELECT p.layout_rev, coalesce(d.revision, 0), coalesce(k.revision, 0),
		p.visitor_state_rev, d.data IS NOT NULL
		FROM pages p LEFT JOIN page_data d ON d.page_id = p.id LEFT JOIN page_state k ON k.page_id = p.id
		WHERE p.id = ?`, pageID).
		Scan(&st.LayoutRev, &st.DataRev, &st.StateRev, &st.VisitorStateRev, &st.HasData)
	if errors.Is(err, sql.ErrNoRows) {
		return Stamp{}, ErrNotFound
	}
	return st, err
}

// PageWithData returns a page and its latest data in one read, so data is never paired
// with a layout made just before or after it. found is false while no data has arrived;
// the page's state is filled in either way.
func (s *Store) PageWithData(ctx context.Context, name string) (Page, PageData, bool, error) {
	return readPageWithData(ctx, s.db, `name = ?`, name)
}

func readPageWithData(ctx context.Context, q querier, where string, arg any) (p Page, d PageData, found bool, err error) {
	var schema, sample, collected, created, updated string
	var data, asOf, run, received, due, note sql.NullString
	var cleared, revision sql.NullInt64
	var state, stateAt sql.NullString
	var stateRev sql.NullInt64
	err = q.QueryRowContext(ctx, `SELECT `+pageCols+`, d.page_id IS NOT NULL, d.data, d.data_as_of,
		d.run_status, d.received_at, d.next_update_due, d.change_note, d.cleared_at_rev, d.revision,
		k.state, k.revision, k.saved_at
		FROM pages LEFT JOIN page_data d ON d.page_id = pages.id LEFT JOIN page_state k ON k.page_id = pages.id
		WHERE `+where, arg).
		Scan(&p.ID, &p.Name, &p.Agent, &p.Title, &p.Style, &p.Source, &p.CompiledJS, &p.KitHash,
			&schema, &sample, &p.LayoutRev, &p.CompileError, &p.shareToken, &p.ShowsState, &p.ShareLegacy,
			&p.ShareRev, &p.VisitorStateRev, &collected, &created, &updated, &found, &data, &asOf, &run, &received, &due, &note, &cleared, &revision,
			&state, &stateRev, &stateAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Page{}, PageData{}, false, ErrNotFound
	}
	if err != nil {
		return Page{}, PageData{}, false, err
	}
	p.DataSchema, p.SampleData = json.RawMessage(schema), json.RawMessage(sample)
	p.CollectedAt = parseTime(collected)
	p.CreatedAt, p.UpdatedAt = parseTime(created), parseTime(updated)
	d.State = PageState{Revision: stateRev.Int64, SavedAt: parseTime(stateAt.String)}
	if state.Valid {
		d.State.State = json.RawMessage(state.String)
	}
	if !found {
		return p, PageData{State: d.State}, false, nil
	}
	if data.Valid {
		d.Data = json.RawMessage(data.String)
	}
	d.RunStatus, d.ChangeNote = run.String, note.String
	d.DataAsOf, d.ReceivedAt, d.NextUpdateDue = parseTime(asOf.String), parseTime(received.String), parseTime(due.String)
	d.ClearedAtRev, d.Revision = int(cleared.Int64), revision.Int64
	return p, d, true, nil
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readPageData(ctx context.Context, q querier, pageID string) (PageData, error) {
	var d PageData
	var data sql.NullString
	var asOf, received, due string
	err := q.QueryRowContext(ctx, `SELECT data, coalesce(data_as_of, ''), run_status, received_at,
		coalesce(next_update_due, ''), coalesce(change_note, ''), coalesce(cleared_at_rev, 0), revision
		FROM page_data WHERE page_id = ?`, pageID).
		Scan(&data, &asOf, &d.RunStatus, &received, &due, &d.ChangeNote, &d.ClearedAtRev, &d.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return PageData{}, ErrNotFound
	}
	if err != nil {
		return PageData{}, err
	}
	if data.Valid {
		d.Data = json.RawMessage(data.String)
	}
	d.DataAsOf, d.ReceivedAt, d.NextUpdateDue = parseTime(asOf), parseTime(received), parseTime(due)
	return d, nil
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func timeOrNull(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return formatTime(t)
}

func textOrNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}
