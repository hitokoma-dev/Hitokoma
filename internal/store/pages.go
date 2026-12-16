package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrNameTaken means another page already has the name.
var ErrNameTaken = errors.New("a page with that name already exists")

// Layout is what a page looks like: the source a model wrote, its compiled form, and the
// shape of the data it shows.
type Layout struct {
	Title      string
	Style      string
	Source     string
	CompiledJS string
	KitHash    string // the kit the source was compiled against
	DataSchema json.RawMessage
	SampleData json.RawMessage
}

// Page is one page an agent made.
type Page struct {
	// ID is hidden and never reused; Name is the address, which a later page can take
	// again after a delete.
	ID    string
	Name  string
	Agent string // who made it, as the page says
	Layout
	// LayoutRev rises with every edit. An edit names the one it was built on.
	LayoutRev int
	// CompileError is why the source no longer compiles against this hub's kit, after an
	// upgrade; empty when it does.
	CompileError string
	// shareToken is the secret in the page's share link, empty unless it's shared. It's
	// not exported, so nothing that writes a page out can carry it by accident; see
	// share.go for the three things that may be done with it.
	shareToken string
	// ShowsState says the page's visitors see what its owner did on it (usePageState). It's
	// the owner's choice, and off unless they made it.
	ShowsState bool
	// ShareLegacy says the page's link was shared before that was a choice: its visitors
	// have seen the owner's state since, and still do until the owner chooses.
	ShareLegacy bool
	// ShareRev rises with every change to the page's sharing: a dialog names the one it
	// showed, so it never changes a link or a choice that changed under it.
	ShareRev int64
	// VisitorStateRev is the revision of the page's state as visitors are told it. It
	// moves only when what they're shown of it changes: see ShowsState.
	VisitorStateRev int64
	// CollectedAt is when an agent first collected this page's messages; zero until then.
	CollectedAt time.Time
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

const pageCols = `id, name, agent, title, style, source, compiled_js, kit_hash, data_schema, sample_data,
	layout_rev, coalesce(compile_error, ''), coalesce(share_token, ''), share_state, share_state_legacy,
	share_rev, visitor_state_rev, coalesce(collected_at, ''), created_at, updated_at`

func scanPage(row scanner) (Page, error) {
	var p Page
	var schema, sample, collected, created, updated string
	err := row.Scan(&p.ID, &p.Name, &p.Agent, &p.Title, &p.Style, &p.Source, &p.CompiledJS, &p.KitHash,
		&schema, &sample, &p.LayoutRev, &p.CompileError, &p.shareToken, &p.ShowsState, &p.ShareLegacy,
		&p.ShareRev, &p.VisitorStateRev, &collected, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Page{}, ErrNotFound
	}
	if err != nil {
		return Page{}, err
	}
	p.DataSchema, p.SampleData = json.RawMessage(schema), json.RawMessage(sample)
	p.CollectedAt = parseTime(collected)
	p.CreatedAt, p.UpdatedAt = parseTime(created), parseTime(updated)
	return p, nil
}

// CreatePage stores a new page. A name already in use is ErrNameTaken.
func (s *Store) CreatePage(ctx context.Context, name, agent string, l Layout) (Page, error) {
	p, _, err := s.CreatePageWithData(ctx, name, agent, l, nil)
	return p, err
}

// CreatePageWithData stores a new page and, when its agent already has the data, that data
// with it, in one transaction: nobody sees the page without its data, and a page whose
// data can't be stored isn't made. It answers with what it wrote, read through the
// transaction as UpdateLayout does: the store has one connection, so a read beside the
// transaction would wait on it for ever, and one after it could see a later edit.
func (s *Store) CreatePageWithData(ctx context.Context, name, agent string, l Layout, first *DataUpdate) (p Page, d PageData, err error) {
	id, ts := randomID("pg_"), now()
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO pages
			(id, name, agent, title, style, source, compiled_js, kit_hash, data_schema, sample_data, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, name, agent, l.Title, l.Style, l.Source, l.CompiledJS, l.KitHash,
			string(l.DataSchema), string(l.SampleData), ts, ts)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return ErrNameTaken
			}
			return err
		}
		if first != nil {
			if err := putData(ctx, tx, id, *first); err != nil {
				return err
			}
		}
		p, d, _, err = readPageWithData(ctx, tx, `pages.id = ?`, id)
		return err
	})
	if err != nil {
		return Page{}, PageData{}, err
	}
	return p, d, nil
}

// Page returns a page by its hidden id.
func (s *Store) Page(ctx context.Context, id string) (Page, error) {
	return scanPage(s.db.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE id = ?`, id))
}

// PageByName returns a page by its address.
func (s *Store) PageByName(ctx context.Context, name string) (Page, error) {
	return scanPage(s.db.QueryRowContext(ctx, `SELECT `+pageCols+` FROM pages WHERE name = ?`, name))
}

// PageIDByName is the hidden id of the page under name, and nothing else of it: for a
// question asked every few seconds.
func (s *Store) PageIDByName(ctx context.Context, name string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT id FROM pages WHERE name = ?`, name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return id, err
}

// Listed is a page as a list shows it: no source or compiled code, and of its data only
// how it stands and its headline.
type Listed struct {
	ID         string
	Name       string
	Agent      string
	Title      string
	Style      string
	LayoutRev  int
	Shared     bool
	CreatedAt  time.Time
	UpdatedAt  time.Time
	HasData    bool
	DataAsOf   time.Time
	RunStatus  string // empty until the agent's code first sends anything
	ReceivedAt time.Time
	// NextUpdateDue is when the agent said its next run would send data; zero if it didn't.
	NextUpdateDue time.Time
	// Headline is the current data's top-level headline when it's text, at most
	// MaxListedHeadline characters; the sample's while the page has no data yet.
	Headline string
	// Waiting is the number of the owner's messages no agent has answered.
	Waiting int
}

// MaxListedHeadline is how much of a page's headline a list shows.
const MaxListedHeadline = 200

// ListPages lists every page, newest first, then by id, so ties sort the same way whatever
// else changes.
func (s *Store) ListPages(ctx context.Context) ([]Listed, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, p.agent, p.title, p.style, p.layout_rev,
			p.share_token IS NOT NULL, p.created_at, p.updated_at,
			coalesce(d.data IS NOT NULL, 0), coalesce(d.data_as_of, ''), coalesce(d.run_status, ''),
			coalesce(d.received_at, ''), coalesce(d.next_update_due, ''),
			CASE WHEN json_type(coalesce(d.data, p.sample_data), '$.headline') = 'text'
				THEN substr(json_extract(coalesce(d.data, p.sample_data), '$.headline'), 1, ?) ELSE '' END,
			(SELECT count(*) FROM messages m WHERE m.page_id = p.id AND m.role = 'owner' AND m.answered_at IS NULL)
		FROM pages p LEFT JOIN page_data d ON d.page_id = p.id
		ORDER BY p.created_at DESC, p.id`, MaxListedHeadline)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []Listed
	for rows.Next() {
		var l Listed
		var created, updated, asOf, received, due string
		if err := rows.Scan(&l.ID, &l.Name, &l.Agent, &l.Title, &l.Style, &l.LayoutRev, &l.Shared, &created, &updated,
			&l.HasData, &asOf, &l.RunStatus, &received, &due, &l.Headline, &l.Waiting); err != nil {
			return nil, err
		}
		l.CreatedAt, l.UpdatedAt = parseTime(created), parseTime(updated)
		l.DataAsOf, l.ReceivedAt, l.NextUpdateDue = parseTime(asOf), parseTime(received), parseTime(due)
		out = append(out, l)
	}
	return out, rows.Err()
}

// ErrDataUnfit means an edit changed the data's shape so that the page's data no longer
// fits, and didn't say what to do about it.
var ErrDataUnfit = errors.New("the page's data doesn't fit the new data shape")

// LayoutChange is an edit to a page: its new layout, and what becomes of its data.
type LayoutChange struct {
	Layout Layout
	// Data replaces the page's data with data in the new shape, sent with the edit.
	Data *DataUpdate
	// Clear lets the edit clear data that no longer fits; without it, such an edit is
	// refused (ErrDataUnfit).
	Clear bool
	// ClearState empties what the page's code kept for its owner, for new code that reads
	// it differently.
	ClearState bool
}

// UpdateLayout stores an edit built on layout revision base, in one transaction. If
// another edit landed since, it's ErrConflict, so two edits built on the same layout
// can't silently undo each other. fits checks the page's data against the new data shape:
// data that doesn't fit is replaced by c.Data, cleared when c.Clear says so, or the edit
// is refused. So a page with data is never left blank by accident.
//
// It returns the page and its data as the edit left them, read in the same transaction, so
// the answer describes this edit and no later one.
func (s *Store) UpdateLayout(ctx context.Context, pageID string, base int, c LayoutChange, fits func(json.RawMessage) bool) (p Page, d PageData, found bool, err error) {
	err = s.inTx(ctx, func(tx *sql.Tx) error {
		if err := updateLayout(ctx, tx, pageID, base, c, fits); err != nil {
			return err
		}
		var err error
		p, d, found, err = readPageWithData(ctx, tx, `pages.id = ?`, pageID)
		return err
	})
	if err != nil {
		return Page{}, PageData{}, false, err
	}
	return p, d, found, nil
}

func updateLayout(ctx context.Context, tx *sql.Tx, pageID string, base int, c LayoutChange, fits func(json.RawMessage) bool) error {
	var rev int
	err := tx.QueryRowContext(ctx, `SELECT layout_rev FROM pages WHERE id = ?`, pageID).Scan(&rev)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if rev != base {
		return ErrConflict
	}
	l := c.Layout
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET title = ?, style = ?, source = ?, compiled_js = ?,
		kit_hash = ?, data_schema = ?, sample_data = ?, layout_rev = ?, compile_error = NULL, updated_at = ?
		WHERE id = ?`, l.Title, l.Style, l.Source, l.CompiledJS, l.KitHash,
		string(l.DataSchema), string(l.SampleData), base+1, now(), pageID); err != nil {
		return err
	}
	if c.ClearState {
		if err := clearState(ctx, tx, pageID); err != nil {
			return err
		}
	}
	if c.Data != nil {
		return putData(ctx, tx, pageID, *c.Data)
	}
	var data sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT data FROM page_data WHERE page_id = ?`, pageID).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !data.Valid) {
		return nil // nothing to keep or clear
	}
	if err != nil {
		return err
	}
	if fits(json.RawMessage(data.String)) {
		return nil
	}
	if !c.Clear {
		return ErrDataUnfit
	}
	// The run's note and its promise of a next update go with its data: the page would
	// otherwise call a sample late.
	_, err = tx.ExecContext(ctx, `UPDATE page_data SET data = NULL, data_as_of = NULL, next_update_due = NULL,
		change_note = NULL, cleared_at_rev = ?, revision = revision + 1 WHERE page_id = ?`, base+1, pageID)
	return err
}

// StalePages lists, by hidden id, the pages to compile again for marker: those compiled
// for another kit or compiler, and those marked as not compiling. The second kind is tried
// at every start, so a page that failed under one kit works again under another, a hub
// put back to an earlier version among them. Only ids are listed: sources are read one at
// a time, so a large hub doesn't hold them all at once.
func (s *Store) StalePages(ctx context.Context, marker string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM pages WHERE kit_hash <> ? OR compile_error IS NOT NULL ORDER BY id`, marker)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SaveRecompiled records what compiling a page again gave: its new code and marker, or,
// with compileErr, why it no longer compiles (its old code and marker stay, so a later hub
// tries again). It applies only if the page's layout is still at rev: an edit made
// meanwhile was compiled for this hub already and wins.
//
// The layout's revision moves on when what a reader would get changed: new code, or an
// error that wasn't there before. So a tab left open looks again, and a page that fails
// at every start isn't given a new revision each time.
func (s *Store) SaveRecompiled(ctx context.Context, id string, rev int, js, marker, compileErr string) (bool, error) {
	var res sql.Result
	var err error
	if compileErr == "" {
		// The revision moves on unless nothing a reader gets changed: the same code for the
		// same kit, with no error to clear (a failed page that was never broken for this kit).
		res, err = s.db.ExecContext(ctx, `UPDATE pages SET
			layout_rev = layout_rev + (compiled_js <> ? OR kit_hash <> ? OR compile_error IS NOT NULL),
			compiled_js = ?, kit_hash = ?, compile_error = NULL WHERE id = ? AND layout_rev = ?`,
			js, marker, js, marker, id, rev)
	} else {
		res, err = s.db.ExecContext(ctx, `UPDATE pages SET compile_error = ?,
			layout_rev = layout_rev + (coalesce(compile_error, '') <> ?) WHERE id = ? AND layout_rev = ?`,
			compileErr, compileErr, id, rev)
	}
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// DeletePage removes a page and, by cascade, its data and messages. It's named by its
// hidden id, never by its name: a screen left open on a page that was since deleted and
// made again under the same name deletes nothing.
func (s *Store) DeletePage(ctx context.Context, pageID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM pages WHERE id = ?`, pageID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
