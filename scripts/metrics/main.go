package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"
)

func main() {
	base, err := testBaseline(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "metrics: cannot read base tests: %s\n", escapeData.Replace(err.Error()))
		os.Exit(1)
	}
	issues, err := scan(os.DirFS("."))
	if err != nil {
		fmt.Fprintf(os.Stderr, "metrics: %s\n", escapeData.Replace(err.Error()))
		os.Exit(1)
	}
	count := report(os.Stdout, issues, base, os.Getenv("GITHUB_ACTIONS") == "true")
	if count > 0 {
		fmt.Fprintf(os.Stderr, "Go metric violations: %d. See AGENTS.md and run 'make metrics' locally.\n", count)
		os.Exit(1)
	}
	fmt.Println("Go metrics passed (AGENTS.md)")
}

func testBaseline(input io.Reader) (map[target]int, error) {
	data, err := io.ReadAll(input)
	if err != nil {
		return nil, err
	}
	tree, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	issues, err := scan(tree)
	if err != nil {
		return nil, err
	}
	base := make(map[target]int)
	for _, v := range issues {
		if strings.HasSuffix(v.path, "_test.go") {
			base[v.target] = v.value
		}
	}
	return base, nil
}

func scan(tree fs.FS) ([]violation, error) {
	var issues []violation
	err := fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if skipDir(path, entry.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		data, err := fs.ReadFile(tree, path)
		if err != nil {
			return err
		}
		found, err := analyze(path, data)
		issues = append(issues, found...)
		return err
	})
	return issues, err
}

func skipDir(path, name string) bool {
	return path == ".git" || path == "bin" ||
		name == "vendor" || name == "third_party" || name == ".gomodcache"
}

var escapeData = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
var escapeProperty = strings.NewReplacer(":", "%3A", ",", "%2C")

func report(out io.Writer, issues []violation, base map[target]int, actions bool) int {
	count := 0
	for _, v := range issues {
		previous := base[v.target]
		if v.value <= previous {
			continue
		}
		count++
		message := fmt.Sprintf("%s: %d exceeds limit %d", v.label, v.value, v.limit)
		if v.name != "" {
			message = v.name + ": " + message
		}
		if previous > 0 {
			message += fmt.Sprintf(" (was %d on base)", previous)
		}
		if actions {
			path := escapeProperty.Replace(escapeData.Replace(v.path))
			fmt.Fprintf(out, "::error file=%s,line=%d,title=Go metrics (AGENTS.md)::%s\n", path, v.line, escapeData.Replace(message))
		} else {
			fmt.Fprintf(out, "%s:%d: %s\n", v.path, v.line, message)
		}
	}
	return count
}
