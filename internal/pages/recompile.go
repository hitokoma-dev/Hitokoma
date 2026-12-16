package pages

import (
	"context"
	"errors"
	"fmt"

	"github.com/hitokoma-dev/hitokoma/internal/compile"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

// Marker names what a page's compiled code is for: the kit's modules and the names they
// export, and the compiler that wrote the code. A page compiled for another marker is
// compiled again.
func Marker(kitHash string) string { return kitHash + "+c" + compile.Revision }

// Recompile brings every page up to this hub's kit: a page compiled for another kit or by
// another compiler is compiled again from its source. The hub does this when it starts,
// before it serves, so an upgrade never leaves a page running code its kit no longer fits.
//
// A page that no longer compiles keeps its source, its data and its link, and says what's
// wrong: to its owner on the page, to its agent in get_page, and to a visitor only that
// it's unavailable. An edit that compiles clears it. Recompile reports how many pages it
// compiled again and how many of those failed; one page's failure never stops the others,
// or the hub.
func (s *Service) Recompile(ctx context.Context) (again, failed int, err error) {
	if s.Compiler == nil {
		return 0, 0, nil
	}
	stale, err := s.Store.StalePages(ctx, s.KitHash)
	if err != nil {
		return 0, 0, err
	}
	for _, id := range stale {
		if err := ctx.Err(); err != nil {
			return again, failed, err
		}
		p, err := s.Store.Page(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue // deleted meanwhile
		}
		if err != nil {
			return again, failed, err
		}
		// Compiled outside any transaction: the store has one connection, and a page
		// edited meanwhile isn't overwritten (see SaveRecompiled).
		js, cerr := s.Compiler.Compile(p.Source)
		reason := ""
		if cerr != nil {
			var ce *compile.Error
			if !errors.As(cerr, &ce) {
				return again, failed, fmt.Errorf("compile %s again: %w", p.Name, cerr)
			}
			reason = ce.Error()
		}
		saved, err := s.Store.SaveRecompiled(ctx, p.ID, p.LayoutRev, js, s.KitHash, reason)
		if err != nil {
			return again, failed, err
		}
		if !saved {
			continue // edited meanwhile
		}
		again++
		if reason != "" {
			failed++
			// The page is named; its source, which the reason quotes, is not for the log.
			if s.Log != nil {
				s.Log.Warn("a page no longer compiles with this hub's kit", "page", p.Name)
			}
		}
		s.bell().ring(pageBell(p.ID))
	}
	return again, failed, nil
}
