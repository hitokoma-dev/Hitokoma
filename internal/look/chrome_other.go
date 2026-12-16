//go:build !linux

package look

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
)

// browser is never started off Linux: find refuses first.
type browser struct {
	in    io.WriteCloser
	out   io.ReadCloser
	tries atomic.Int32
}

func start(context.Context, string, func(profile, proxy string) []string) (*browser, error) {
	return nil, errors.New("the preview runs on Linux for now")
}

func (b *browser) stop() {}

func (b *browser) watch(context.Context, context.CancelCauseFunc) {}

func sweep() {}

func chromeArgs(string, string) []string { return nil }
