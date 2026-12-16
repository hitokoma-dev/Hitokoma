package licenses_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hitokoma-dev/hitokoma/internal/licenses"
)

// The binary carries the licences of what it's made of, as their own texts: a list of
// names wouldn't meet the terms they're used under.
func TestTheLicencesTravelWithTheProgram(t *testing.T) {
	var b bytes.Buffer
	if err := licenses.Write(&b); err != nil {
		t.Fatal(err)
	}
	text := b.String()
	for name, want := range map[string]string{
		"Hitokoma's own":                  "Apache License, Version 2.0",
		"Go's":                            "Copyright 2009 The Go Authors",
		"a Go module's":                   "modernc.org/sqlite",
		"SQLite's own notice":             "LICENSE-SQLITE",
		"a package the kit bundles":       "\nreact ",
		"the words of the MIT licence":    "Permission is hereby granted, free of charge",
		"the words of a BSD licence":      "Redistribution and use in source and binary forms",
		"the pages' font":                 "Geist",
		"the font licence's own words":    "SIL OPEN FONT LICENSE",
		"a font of the hub's own screens": "LICENSE-MPLUSRounded1c.txt",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("%s licence is missing (looked for %q)", name, want)
		}
	}
	if strings.Contains(text, "not generated yet") {
		t.Error("the Go modules' licences were never generated: run make notices")
	}
}
