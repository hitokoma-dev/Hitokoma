package pages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// MaxState is the most a page keeps with usePageState, in bytes of JSON: plenty for a
// list's ticks or a game's guesses, and small enough that the hub's page can still save
// it as a tab closes (browsers allow 64 KB for that, in all).
const MaxState = 32 << 10

// ErrStateStale says a save came from a frame running a layout the page no longer has.
var ErrStateStale = errors.New("this page was changed while it was open, so what was just done on it wasn't kept: " +
	"it reloads with the new version")

// StateIn is a save of what a page's code keeps for its owner, from the owner's screen.
type StateIn struct {
	// ID is the hidden id of the page the owner's screen shows.
	ID string `json:"id"`
	// LayoutRev is the layout the frame that saved it runs.
	LayoutRev int `json:"layout_rev"`
	// State is the JSON the page's code wrote, as text: kept exactly as it is.
	State string `json:"state"`
}

// StateOut is the answer to a save: the state's revision now.
type StateOut struct {
	StateRev int64 `json:"state_rev"`
}

// SaveState keeps what a page's code keeps for its owner (usePageState): one JSON object
// for the page, which only the owner's screen saves. It works while the page shows its
// sample too, so a page no agent sends data to still keeps what its owner did on it.
func (s *Service) SaveState(ctx context.Context, name string, in StateIn) (StateOut, error) {
	p, err := s.OwnersPage(ctx, name, in.ID)
	if err != nil {
		return StateOut{}, err
	}
	raw := json.RawMessage(in.State)
	switch {
	case len(raw) > MaxState:
		return StateOut{}, inputErr("this page keeps %d KB, over the %d KB a page can: it should keep less with usePageState "+
			"(what the agent sends belongs in its data)", (len(raw)+1023)/1024, MaxState>>10)
	case !json.Valid(raw) || !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")):
		return StateOut{}, inputErr("state must be a JSON object, as usePageState writes it")
	case tooDeep(raw):
		return StateOut{}, inputErr("state is nested more than %d deep: keep it flatter", MaxJSONDepth)
	}
	rev, err := s.Store.PutState(ctx, p.ID, in.LayoutRev, raw)
	switch {
	case errors.Is(err, store.ErrConflict):
		return StateOut{}, ErrStateStale
	case errors.Is(err, store.ErrNotFound): // deleted meanwhile
		return StateOut{}, noPage(name)
	case err != nil:
		return StateOut{}, err
	}
	s.bell().ring(pageBell(p.ID)) // the owner's other tabs, and visitors, show it
	return StateOut{StateRev: rev}, nil
}
