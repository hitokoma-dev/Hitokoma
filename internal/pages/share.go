package pages

import (
	"context"
	"errors"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// Sharing a page. Only the hub's owner can: an agent never turns it on and never sees the
// link, so none of this is in Ops. A shared page can be opened, read-only, by anyone who
// has its link.

// ErrNotShared means a new link, or a change to what visitors see, was asked for a page
// that isn't shared.
var ErrNotShared = errors.New("this page isn't shared any more, so there's no link to change: share it again for a new one")

// ErrShareChanged means the owner's screen asked for a change to a page's sharing that had
// changed since it looked.
var ErrShareChanged = errors.New("this page's sharing was changed in another tab, so nothing was changed here: " +
	"look again at how it stands now, then choose")

// ShareState says whether a page is shared and, if so, the link that opens it and what its
// visitors see.
type ShareState struct {
	Shared bool   `json:"shared"`
	URL    string `json:"url,omitempty"`
	// ShowState says visitors see what the owner did on the page (usePageState): ticks,
	// picks, what was typed into its forms. Off unless the owner chose it.
	ShowState bool `json:"show_state"`
	// SharedBeforeChoice says the link was shared before what visitors see of the owner's
	// state was a choice: they've seen it since, and still do until the owner chooses.
	SharedBeforeChoice bool `json:"shared_before_choice,omitempty"`
	// ShareRev is the sharing as the owner's screen saw it: a change to what visitors see
	// names it, and is refused if the sharing has changed since.
	ShareRev int64 `json:"share_rev"`
}

// ShareChange is what the owner's Share dialog asks for.
type ShareChange struct {
	// Action is "on" (share; a page already shared keeps its link and its choice), "new"
	// (a new link for a shared page; the old one stops), "off" (stop sharing), or
	// "show_state" (change what visitors see).
	Action string `json:"action"`
	// ID is the hidden id of the page the owner was looking at (see OwnersPage).
	ID string `json:"id"`
	// ShowState, with "on", is whether visitors of a new link see what the owner did on the
	// page (off when left out); with "show_state", whether they see it from now on.
	ShowState *bool `json:"show_state,omitempty"`
	// ShareRev, with "show_state", is the sharing the owner's screen showed (ShareState).
	ShareRev *int64 `json:"share_rev,omitempty"`
}

// ShareOf says how a page's sharing stands, for its owner.
func (s *Service) ShareOf(p store.Page) ShareState {
	st := s.shareState(p.Name, p.ShareToken())
	if st.Shared {
		st.ShowState, st.SharedBeforeChoice = p.ShowsState, p.ShareLegacy
	}
	st.ShareRev = p.ShareRev
	return st
}

// The link is the page's address with the token after a #, the one part of an address a
// browser never sends: so the token is in no request line, no proxy's log, no redirect
// and no link preview. The page the link opens hands it to the hub (see OpenShared).
func (s *Service) shareState(name, token string) ShareState {
	if token == "" {
		return ShareState{}
	}
	return ShareState{Shared: true, URL: s.PublicURL + "/s/" + name + "#" + token}
}

// SetShare changes a page's sharing as c asks. Every open tab is told to look again: one
// whose link stopped working finds the page closed, and a visitor's sees the owner's state
// appear or go.
func (s *Service) SetShare(ctx context.Context, name string, c ShareChange) (ShareState, error) {
	p, err := s.OwnersPage(ctx, name, c.ID)
	if err != nil {
		return ShareState{}, err
	}
	show := c.ShowState != nil && *c.ShowState
	var after store.Page
	switch c.Action {
	case "on", "new":
		after, err = s.Store.Share(ctx, p.ID, c.Action == "new", show)
	case "off":
		after, err = s.Store.Unshare(ctx, p.ID)
	case "show_state":
		if c.ShowState == nil || c.ShareRev == nil {
			return ShareState{}, inputErr(`"show_state" needs show_state (true or false) and share_rev, ` +
				`as the hub last said how the page's sharing stands`)
		}
		after, err = s.Store.ShowState(ctx, p.ID, show, *c.ShareRev)
	default:
		return ShareState{}, inputErr(`action must be "on", "new", "off" or "show_state"`)
	}
	switch {
	case errors.Is(err, store.ErrNotShared):
		return ShareState{}, ErrNotShared
	case errors.Is(err, store.ErrShareChanged):
		return ShareState{}, ErrShareChanged
	case err != nil:
		return ShareState{}, storeNotFound(err)
	}
	s.bell().ring(pageBell(p.ID))
	// The answer is this change's own result, read in its transaction, whatever another
	// change does after it.
	return s.ShareOf(after), nil
}

// OpenShared returns the page named name if token is its share link's token now. Anything
// else is ErrNotFound: a wrong token, a page that isn't shared and a name no page has
// can't be told apart.
func (s *Service) OpenShared(ctx context.Context, name, token string) (store.Page, error) {
	p, err := s.Page(ctx, name)
	if err != nil {
		return store.Page{}, err
	}
	if !p.OpensWith(token) {
		return store.Page{}, ErrNotFound
	}
	return p, nil
}
