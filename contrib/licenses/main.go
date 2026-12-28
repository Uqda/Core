// Command licenses writes THIRD_PARTY_LICENSES.txt: the full license, copyright
// and notice text of every third-party component compiled into Uqda's release
// files, on every supported system. MIT, BSD, ISC and Apache licenses require
// these texts to travel with the binaries.
//
// Run it from the repository root:
//
//	go run ./contrib/licenses          # rewrite the file
//	go run ./contrib/licenses -check   # fail if it is out of date (CI)
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const output = "THIRD_PARTY_LICENSES.txt"

var (
	// iOS builds use the same modules as darwin.
	systems     = []string{"linux", "windows", "darwin", "freebsd", "openbsd", "android"}
	programs    = []string{"./cmd/uqda", "./cmd/uqdactl", "./cmd/genkeys", "./contrib/mobile"}
	licenseFile = regexp.MustCompile(`(?i)^(LICEN[CS]E|COPYING|COPYRIGHT|NOTICE|PATENTS)([.-].*)?$`)
)

type pkg struct {
	ImportPath string
	Dir        string
	Standard   bool
	Module     *struct {
		Path string
		Dir  string
		Main bool
	}
}

func main() {
	check := flag.Bool("check", false, "compare with the committed file instead of writing it")
	flag.Parse()
	if err := run(*check); err != nil {
		fmt.Fprintln(os.Stderr, "licenses:", err)
		os.Exit(1)
	}
}

func run(check bool) error {
	texts, err := collect()
	if err != nil {
		return err
	}
	want := render(texts)
	if !check {
		return os.WriteFile(output, want, 0o644) // #nosec G306 -- a public document.
	}
	have, err := os.ReadFile(output)
	if err != nil {
		return err
	}
	if !bytes.Equal(normalise(have), want) {
		return errors.New(output + " is out of date; run: go run ./contrib/licenses")
	}
	return nil
}

// collect maps "component: file" to the text of that license file.
func collect() (map[string][]byte, error) {
	outputs := make([][]byte, len(systems))
	failures := make([]error, len(systems))
	var running sync.WaitGroup
	for i, system := range systems {
		running.Go(func() { outputs[i], failures[i] = listPackages(system) })
	}
	running.Wait()
	if err := errors.Join(failures...); err != nil {
		return nil, err
	}
	texts := map[string][]byte{}
	for _, out := range outputs {
		decoder := json.NewDecoder(bytes.NewReader(out))
		for {
			var p pkg
			if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, err
			}
			if p.Standard || p.Module == nil || p.Module.Main {
				continue
			}
			if err := addModule(texts, p); err != nil {
				return nil, err
			}
		}
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"LICENSE", "PATENTS"} {
		text, err := os.ReadFile(filepath.Join(strings.TrimSpace(string(root)), name)) // #nosec G304 -- the Go toolchain's own files.
		if err != nil {
			return nil, err
		}
		texts["Go standard library and golang.org/x/mobile: "+name] = normalise(text)
	}
	return texts, nil
}

func listPackages(system string) ([]byte, error) {
	args := append([]string{"list", "-deps", "-json=ImportPath,Dir,Standard,Module"}, programs...)
	cmd := exec.Command("go", args...) // #nosec G204 -- fixed arguments.
	cmd.Env = append(os.Environ(), "GOOS="+system, "GOARCH=arm64", "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list packages for %s: %w", system, err)
	}
	return out, nil
}

// addModule records license files from a package's directory up to its module
// root, so a package with its own license inside a module is not missed.
func addModule(texts map[string][]byte, p pkg) error {
	found := false
	for dir := p.Dir; ; dir = filepath.Dir(dir) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.IsDir() || !licenseFile.MatchString(entry.Name()) {
				continue
			}
			text, err := os.ReadFile(filepath.Join(dir, entry.Name())) // #nosec G304 -- files of downloaded modules.
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(p.Module.Dir, dir)
			if err != nil {
				return err
			}
			component := p.Module.Path
			if relative != "." {
				component += "/" + filepath.ToSlash(relative)
			}
			texts[component+": "+entry.Name()] = normalise(text)
			found = true
		}
		if dir == p.Module.Dir {
			break
		}
	}
	if !found {
		return fmt.Errorf("no license file found for %s", p.ImportPath)
	}
	return nil
}

func normalise(text []byte) []byte {
	text = bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n"))
	return append(bytes.TrimRight(text, "\n \t"), '\n')
}

func render(texts map[string][]byte) []byte {
	var b bytes.Buffer
	b.WriteString("THIRD-PARTY LICENSE TEXTS\n\n" +
		"Uqda Core itself is licensed under the terms in LICENSE. Its release files also\n" +
		"contain the components below, each under its own license, reproduced in full.\n" +
		"THIRD_PARTY_LICENSES.md is the overview. Source code, including Uqda's changes to\n" +
		"MPL-2.0 components: https://github.com/Uqda/Core\n\n" +
		"Generated by contrib/licenses. Do not edit.\n")
	// Components that share an identical text are listed together above it.
	byText := map[string][]string{}
	for name, text := range texts {
		byText[string(text)] = append(byText[string(text)], name)
	}
	var groups [][]string
	textOf := map[string]string{}
	for text, names := range byText {
		slices.Sort(names)
		groups = append(groups, names)
		textOf[names[0]] = text
	}
	slices.SortFunc(groups, func(a, b []string) int { return strings.Compare(a[0], b[0]) })
	for _, names := range groups {
		b.WriteString("\n" + strings.Repeat("=", 79) + "\n")
		for _, name := range names {
			b.WriteString(name + "\n")
		}
		b.WriteString(strings.Repeat("=", 79) + "\n\n" + textOf[names[0]])
	}
	return b.Bytes()
}
