package pages

import (
	"context"
	"errors"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// Sharing a page. Only the hub's owner can: an agent never turns it on and never sees the
// link, so none of this is in Ops. A shared page can be opened, read-only, by anyone who
// has its link.

// ErrNotShared means a new link was asked for a page that isn't shared.
var ErrNotShared = errors.New("this page isn't shared any more, so there's no link to replace: share it again for a new one")

// ShareState says whether a page is shared and, if so, the link that opens it.
type ShareState struct {
	Shared bool   `json:"shared"`
	URL    string `json:"url,omitempty"`
}

// ShareOf says how a page's sharing stands, for its owner.
func (s *Service) ShareOf(p store.Page) ShareState { return s.shareState(p.Name, p.ShareToken()) }

// The link is the page's address with the token after a #, the one part of an address a
// browser never sends: so the token is in no request line, no proxy's log, no redirect
// and no link preview. The page the link opens hands it to the hub (see OpenShared).
func (s *Service) shareState(name, token string) ShareState {
	if token == "" {
		return ShareState{}
	}
	return ShareState{Shared: true, URL: s.PublicURL + "/s/" + name + "#" + token}
}

// SetShare changes a page's sharing: "on" shares it (a page already shared keeps its
// link), "new" gives a shared page a new link and stops the old one, "off" stops sharing.
// id is the hidden id of the page the owner was looking at (see OwnersPage). Every open
// tab is told to look again, and one whose link stopped working finds the page closed.
func (s *Service) SetShare(ctx context.Context, name, id, action string) (ShareState, error) {
	p, err := s.OwnersPage(ctx, name, id)
	if err != nil {
		return ShareState{}, err
	}
	var token string
	switch action {
	case "on", "new":
		token, err = s.Store.Share(ctx, p.ID, action == "new")
	case "off":
		err = s.Store.Unshare(ctx, p.ID)
	default:
		return ShareState{}, inputErr(`action must be "on", "new" or "off"`)
	}
	if errors.Is(err, store.ErrNotShared) {
		return ShareState{}, ErrNotShared
	}
	if err != nil {
		return ShareState{}, storeNotFound(err)
	}
	s.bell().ring(pageBell(p.ID))
	// The answer is this change's own result, whatever another change does after it.
	return s.shareState(p.Name, token), nil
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
