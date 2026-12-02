// Command gallery validates the failure-gallery cases under lab/gallery
// (schema, id, sealed file inventory) without a database. The cases are
// rehearsed by the integration test in this package:
//
//	go test -tags integration ./lab/cmd/gallery
//
// See .ai/specs/2026-12-01-failure-gallery.md.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	root := flag.String("root", "lab/gallery", "gallery root")
	flag.Parse()
	cases, err := LoadAll(*root)
	for _, c := range cases {
		state := "reproducible"
		if !c.Reproducible {
			state = "page only"
		}
		fmt.Printf("gallery: %s valid (%s)\n", c.ID, state)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
