// Package kit embeds the page kit that kit/build.mjs writes to dist/ and serves it at
// /kit/<version>/. Sealed pages import kit modules by bare name through an import map.
package kit

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"strings"
)

func init() {
	_ = mime.AddExtensionType(".woff2", "font/woff2")
}

// Version is the kit version new pages are compiled against.
const Version = "v1"

//go:embed all:dist
var files embed.FS

// Licences is the licences of everything the kit bundles, as their own texts, written by
// the kit's build.
func Licences() (string, error) {
	b, err := files.ReadFile("dist/" + Version + "/LICENSES.txt")
	return string(b), err
}

// Kit is the loaded kit: its files, import map, export lists and theme.
type Kit struct {
	files     fs.FS
	importMap map[string]string // bare specifier -> path under /kit/
	exports   map[string][]string
	theme     string
	styles    string // the styles' file name, with a hash of their content (kit.json)
	hash      string
}

// ErrNotBuilt means dist/ is empty: run `make kit`.
var ErrNotBuilt = errors.New("the page kit isn't built; run make kit")

// Load reads the embedded kit.
func Load() (*Kit, error) {
	sub, err := fs.Sub(files, "dist/"+Version)
	if err != nil {
		return nil, err
	}
	return LoadFS(sub)
}

// LoadFS reads a kit from a file system laid out like dist/<version>/. Tests use it.
func LoadFS(sub fs.FS) (*Kit, error) {
	var im struct {
		Imports map[string]string `json:"imports"`
	}
	raw, err := fs.ReadFile(sub, "importmap.json")
	if err != nil {
		return nil, ErrNotBuilt
	}
	if err := json.Unmarshal(raw, &im); err != nil {
		return nil, fmt.Errorf("kit import map: %w", err)
	}
	k := &Kit{files: sub, importMap: im.Imports}
	if raw, err = fs.ReadFile(sub, "exports.json"); err != nil {
		return nil, ErrNotBuilt
	}
	if err := json.Unmarshal(raw, &k.exports); err != nil {
		return nil, fmt.Errorf("kit exports: %w", err)
	}
	sum := sha256.Sum256(raw)
	k.hash = hex.EncodeToString(sum[:8])
	theme, err := fs.ReadFile(sub, "theme.css")
	if err != nil {
		return nil, ErrNotBuilt
	}
	k.theme = string(theme)
	// The styles' name comes from kit.json; a kit without one (tests' small kits) uses the
	// plain name.
	k.styles = "styles.css"
	if raw, err := fs.ReadFile(sub, "kit.json"); err == nil {
		var manifest struct {
			Styles string `json:"styles"`
		}
		if err := json.Unmarshal(raw, &manifest); err != nil {
			return nil, fmt.Errorf("kit manifest: %w", err)
		}
		if manifest.Styles != "" {
			k.styles = manifest.Styles
		}
	}
	return k, nil
}

// StylesURL is the address of the page styles under base (the hub's public URL).
func (k *Kit) StylesURL(base string) string {
	return strings.TrimSuffix(base, "/") + "/kit/" + Version + "/" + k.styles
}

// Hash names what this kit offers pages: its modules and every name they export. A page
// is compiled against those names, so a page compiled against another hash is compiled
// again.
func (k *Kit) Hash() string { return k.hash }

// Exports maps each bare specifier a page may import to the names it exports.
func (k *Kit) Exports() map[string][]string { return k.exports }

// Theme is the CSS inlined into every sealed page for Tailwind's in-browser build.
func (k *Kit) Theme() string { return k.theme }

// ImportMap returns the import map JSON with absolute URLs under base (the hub's public
// URL). A frame with no origin of its own can't resolve "/kit/..." against the hub.
func (k *Kit) ImportMap(base string) string {
	abs := make(map[string]string, len(k.importMap))
	for spec, p := range k.importMap {
		abs[spec] = strings.TrimSuffix(base, "/") + p
	}
	b, _ := json.Marshal(map[string]any{"imports": abs})
	return string(b)
}

// Handler serves the kit files for /kit/<version>/. They're public and readable from
// frames with no origin. The modules' names carry a hash of their content, so they're
// cacheable forever. The other files (Tailwind, the font) keep their names across
// releases, so browsers check them again after a day.
func (k *Kit) Handler() http.Handler {
	prefix := "/kit/" + Version
	hashed := make(map[string]bool, len(k.importMap)+1)
	for _, p := range k.importMap {
		hashed[p] = true
	}
	if k.styles != "styles.css" {
		hashed[prefix+"/"+k.styles] = true // named for their content, like the modules
	}
	files := http.StripPrefix(prefix, http.FileServerFS(k.files))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		if hashed[r.URL.Path] || strings.HasPrefix(r.URL.Path, prefix+"/chunks/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}
