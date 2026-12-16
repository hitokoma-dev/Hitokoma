package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/hitokoma-dev/hitokoma/internal/config"
	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/look"
)

const previewAbout = `Lets the agents connected to this hub see the pages they make (view_page): the hub draws a
page in Chrome or Chromium on this machine and sends them pictures of it. That runs the page's
code here, in a browser the hub keeps off the network. It stays off until you turn it on, and
takes effect at once, with no restart.

  on      let agents see their pages
  off     stop it
  status  say whether it's on, and whether pages can be drawn here`

// previewLine is what setup says about the preview, which it never turns on.
func previewLine(dir string) string {
	return "To let your agents see the pages they make, drawn in Chrome on this machine, run: " +
		command(dir, "preview on")
}

func previewCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("preview", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		_, _ = fmt.Fprintf(stderr, "Usage: hitokoma preview on|off|status [flags]\n\n%s\n\nFlags:\n", previewAbout)
		fs.PrintDefaults()
	}
	dataDir := config.DataDirFlag(fs, os.Getenv)
	if len(args) == 0 || isHelp(args[0]) {
		fs.Usage()
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	// The word comes first, as the hub prints it, or after the flags.
	word, rest, wordFirst := args[0], args[1:], true
	if len(word) > 1 && word[0] == '-' {
		word, rest, wordFirst = "", args, false
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	left := fs.Args()
	if !wordFirst && len(left) > 0 {
		word, left = left[0], left[1:]
	}
	if len(left) != 0 {
		_, _ = fmt.Fprintf(stderr, "unexpected arguments: %v\n", left)
		return 2
	}
	dir, err := config.ResolveDataDir(*dataDir)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 2
	}
	switch word {
	case "on":
		if _, err := os.Stat(dir); err != nil {
			_, _ = fmt.Fprintf(stderr, "There's no hub at %s yet: start it once first, with: %s\n", dir, command(dir, "setup"))
			return 1
		}
		if err := local.SetPreview(dir, true); err != nil {
			_, _ = fmt.Fprintln(stderr, "turn the preview on:", err)
			return 1
		}
		_, _ = fmt.Fprintf(stdout, "The preview is on: agents can ask this hub to draw their pages. To turn it off: %s\n",
			command(dir, "preview off"))
		sayReady(stdout)
	case "off":
		if err := local.SetPreview(dir, false); err != nil {
			_, _ = fmt.Fprintln(stderr, "turn the preview off:", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdout, "The preview is off: agents can't ask this hub to draw their pages.")
	case "status":
		if !local.PreviewOn(dir) {
			_, _ = fmt.Fprintf(stdout, "The preview is off. To turn it on: %s\n", command(dir, "preview on"))
			return 0
		}
		_, _ = fmt.Fprintln(stdout, "The preview is on.")
		sayReady(stdout)
	default:
		_, _ = fmt.Fprintf(stderr, "hitokoma preview takes on, off or status, not %q\n", word)
		return 2
	}
	return 0
}

// sayReady says whether pages can be drawn on this machine, and what's missing if not.
func sayReady(stdout io.Writer) {
	if err := look.New().Ready(); err != nil {
		_, _ = fmt.Fprintf(stdout, "But pages can't be drawn here yet: %v.\n", err)
		return
	}
	_, _ = fmt.Fprintln(stdout, "Pages can be drawn here.")
}
