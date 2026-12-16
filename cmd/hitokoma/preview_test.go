package main

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/hitokoma-dev/hitokoma/internal/local"
	"github.com/hitokoma-dev/hitokoma/internal/look"
	"github.com/hitokoma-dev/hitokoma/internal/pages"
	"github.com/hitokoma-dev/hitokoma/internal/store"
)

func TestThePreviewCommand(t *testing.T) {
	dir := t.TempDir()
	if code, said, _ := runCmd("preview", "status", "-data-dir", dir); code != 0 || !strings.Contains(said, "is off") ||
		!strings.Contains(said, "preview on -data-dir") {
		t.Errorf("status: %d %q", code, said)
	}
	// The command the hub prints works as printed, and so does one with the flags first.
	if code, said, errOut := runCmd(printed(t, previewLine(dir))...); code != 0 || !strings.Contains(said, "is on") ||
		!local.PreviewOn(dir) {
		t.Errorf("the printed command: %d %q %q", code, said, errOut)
	}
	if code, said, _ := runCmd("preview", "-data-dir", dir, "off"); code != 0 || !strings.Contains(said, "is off") || local.PreviewOn(dir) {
		t.Errorf("flags first: %d %q", code, said)
	}
	if code, _, errOut := runCmd("preview", "on", "-data-dir", dir, "off"); code != 2 || !strings.Contains(errOut, "unexpected") {
		t.Errorf("two words: %d %q", code, errOut)
	}
	if code, said, _ := runCmd("preview", "on", "-data-dir", dir); code != 0 || !strings.Contains(said, "is on") || !local.PreviewOn(dir) {
		t.Errorf("on: %d %q", code, said)
	}
	// Windows keeps a file private by its folder, not by these permission bits.
	if info, err := os.Stat(filepath.Join(dir, local.PreviewFile)); err != nil ||
		(runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Errorf("the switch: %v, %v", info, err)
	}
	if code, said, _ := runCmd("preview", "status", "-data-dir", dir); code != 0 || !strings.Contains(said, "is on") {
		t.Errorf("status when on: %d %q", code, said)
	}
	if code, said, _ := runCmd("preview", "off", "-data-dir", dir); code != 0 || !strings.Contains(said, "is off") || local.PreviewOn(dir) {
		t.Errorf("off: %d %q", code, said)
	}
	if code, _, _ := runCmd("preview", "off", "-data-dir", dir); code != 0 {
		t.Error("off twice")
	}
	if code, _, errOut := runCmd("preview", "maybe", "-data-dir", dir); code != 2 || !strings.Contains(errOut, "on, off or status") {
		t.Errorf("an unknown word: %d %q", code, errOut)
	}
	if code, _, _ := runCmd("preview"); code != 2 {
		t.Error("no word")
	}
	if code, _, errOut := runCmd("preview", "on", "-data-dir", filepath.Join(dir, "none")); code != 1 || !strings.Contains(errOut, "start it once") {
		t.Errorf("no hub there: %d %q", code, errOut)
	}
}

type picture struct{ jpeg []byte }

func (picture) Ready() error { return nil }

func (p picture) Draw(context.Context, store.Page, pages.View, look.Size, int, int, func() error) (look.Result, error) {
	return look.Result{Screens: 1, Shots: []look.Shot{{Screen: 1, JPEG: p.jpeg}}}, nil
}

// An assistant connected by `hitokoma mcp` gets the pictures as the hub sent them.
func TestThePicturesReachAnAssistant(t *testing.T) {
	h := startLocalHub(t)
	h.CreatePage(t, "signups")
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 16, 9)), nil); err != nil {
		t.Fatal(err)
	}
	if err := local.SetPreview(h.dir, true); err != nil {
		t.Fatal(err)
	}
	h.Pages.PreviewFile, h.Pages.Preview = filepath.Join(h.dir, local.PreviewFile), picture{b.Bytes()}

	res, err := assistant(t, h.dir).CallTool(t.Context(), &sdk.CallToolParams{Name: "view_page", Arguments: map[string]any{"name": "signups"}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	var got []byte
	for _, c := range res.Content {
		if img, ok := c.(*sdk.ImageContent); ok {
			got = img.Data
		}
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(got))
	if err != nil || !bytes.Equal(got, b.Bytes()) || cfg.Width != 16 {
		t.Errorf("the picture arrived as %d bytes: %v", len(got), err)
	}
}

// printed is the arguments of the hitokoma command at the end of a line the hub prints,
// after "run: ", split as a shell would split them (words, and "quoted" words).
func printed(t *testing.T, line string) []string {
	t.Helper()
	_, cmd, ok := strings.Cut(line, "run: ")
	if !ok {
		t.Fatalf("no command in %q", line)
	}
	var args []string
	for cmd != "" {
		cmd = strings.TrimLeft(cmd, " ")
		if strings.HasPrefix(cmd, `"`) {
			end := strings.Index(cmd[1:], `"`)
			args, cmd = append(args, cmd[1:end+1]), cmd[end+2:]
			continue
		}
		word, rest, _ := strings.Cut(cmd, " ")
		args, cmd = append(args, word), rest
	}
	return args[1:] // the program's own name
}
