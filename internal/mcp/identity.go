package mcp

import (
	_ "embed"
	"encoding/base64"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/version"
)

// icon is the hub's mark (internal/ui/static/favicon.svg) as a 64-pixel PNG of 16 colours,
// the format every client shows. It travels in the answer itself, so no client fetches it
// from anywhere, and it's small: the SDK puts the hub's identity in every answer, a poll
// every 2 seconds among them. Drawn again from the SVG if the mark changes.
//
//go:embed icon.png
var icon []byte

// Identity is how the hub names itself to a client, which shows the title and icon in its
// list of servers. The stdio proxy names itself the same.
func Identity() *sdk.Implementation {
	return &sdk.Implementation{
		Name:        "hitokoma",
		Title:       "Hitokoma",
		Description: "Create and update interactive pages on your own machine, then share them with a link.",
		Version:     version.Version,
		WebsiteURL:  "https://hitokoma.dev",
		Icons: []sdk.Icon{{
			Source:   "data:image/png;base64," + base64.StdEncoding.EncodeToString(icon),
			MIMEType: "image/png",
			Sizes:    []string{"64x64"},
		}},
	}
}
