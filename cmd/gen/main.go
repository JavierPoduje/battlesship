// Command gen turns the design source of truth (design/*.json) into code for
// both clients: Go for the terminal UI and TypeScript + CSS for the web.
//
//	go run ./cmd/gen          write the generated files
//	go run ./cmd/gen -check   fail if any generated file is stale (used in CI)
//
// Keeping one source means the terminal and the browser cannot drift apart:
// a color, glyph or sentence changes in one place and both clients follow.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"go/format"
	"os"
	"path/filepath"
)

// output is one generated file: where it goes and what it contains.
type output struct {
	path    string
	content []byte
}

func main() {
	check := flag.Bool("check", false, "verify generated files are up to date instead of writing them")
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	outs, err := generate(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}

	stale := 0
	for _, o := range outs {
		full := filepath.Join(*root, o.path)
		if *check {
			current, err := os.ReadFile(full)
			if err != nil || !bytes.Equal(current, o.content) {
				fmt.Fprintf(os.Stderr, "gen: %s is stale; run `make gen`\n", o.path)
				stale++
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, "gen:", err)
			os.Exit(1)
		}
		if err := os.WriteFile(full, o.content, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "gen:", err)
			os.Exit(1)
		}
	}
	if stale > 0 {
		os.Exit(1)
	}
}

// generate builds every output in memory so -check and write share one path.
func generate(root string) ([]output, error) {
	design, err := loadDesign(filepath.Join(root, "design"))
	if err != nil {
		return nil, err
	}

	goSrc, err := renderGo(design)
	if err != nil {
		return nil, err
	}
	formatted, err := format.Source(goSrc)
	if err != nil {
		return nil, fmt.Errorf("format generated Go: %w\n%s", err, goSrc)
	}

	protoTS, err := renderProtoTS()
	if err != nil {
		return nil, fmt.Errorf("proto: %w", err)
	}

	return []output{
		{path: "internal/design/tokens_gen.go", content: formatted},
		{path: "web/src/design/tokens.gen.ts", content: renderTS(design)},
		{path: "web/src/styles/tokens.gen.css", content: renderCSS(design)},
		{path: "web/src/proto/proto.gen.ts", content: protoTS},
	}, nil
}
