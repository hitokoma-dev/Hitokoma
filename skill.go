// Package hitokoma carries the skill in SKILLS/hitokoma, so `hitokoma setup` can give
// each assistant the copy that matches this program.
package hitokoma

import (
	"embed"
	"io/fs"
)

// Folders and files whose names start with . or _ stay out, __pycache__ among them.
//
//go:embed SKILLS/hitokoma
var skill embed.FS

// Skill is the skill's own folder: SKILL.md at its top, with references/ and scripts/.
func Skill() fs.FS {
	sub, err := fs.Sub(skill, "SKILLS/hitokoma")
	if err != nil {
		panic(err) // the path above is fixed, and the build fails without it
	}
	return sub
}
