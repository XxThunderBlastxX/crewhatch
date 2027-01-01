// Command licences writes web/dist/licences.txt: Crewhatch's own licence, and
// those of everything built into the server, the runner and the web app. They
// have to come with every copy. Run it after building the web app.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const (
	fromWeb = "web/dist/licences-web.txt" // written by web/licences.ts
	out     = "web/dist/licences.txt"
	intro   = `Crewhatch
Copyright (C) 2026 Koustav Mondal

Crewhatch is free software: you can redistribute it and/or modify it under the
terms of the GNU Affero General Public License, version 3, as published by the
Free Software Foundation. It comes without any warranty. Its source code is at
https://github.com/XxThunderBlastxX/crewhatch

The licence follows, and after it those of the many other works Crewhatch is
built with.
`
)

var line = "\n" + strings.Repeat("=", 78) + "\n"

func main() {
	log.SetFlags(0)
	own, err := os.ReadFile("LICENSE")
	if err != nil {
		log.Fatal(err)
	}
	web, err := os.ReadFile(fromWeb)
	if err != nil {
		log.Fatal("build the web app first: ", err)
	}
	names := map[string][]string{} // licence text: everything it covers
	// The runner is made for every system, and each brings some parts of its own.
	for _, system := range []string{"linux", "darwin", "windows"} {
		if err := collect(system, names); err != nil {
			log.Fatal(err)
		}
	}
	texts := make([]string, 0, len(names))
	for text, covers := range names {
		slices.Sort(covers)
		texts = append(texts, text)
	}
	slices.SortFunc(texts, func(a, b string) int { return strings.Compare(names[a][0]+a, names[b][0]+b) })

	var b bytes.Buffer
	b.WriteString(intro + line + string(own))
	for _, text := range texts {
		b.WriteString(line + strings.Join(names[text], "\n") + "\n" + strings.Repeat("-", 78) + "\n" + text + "\n")
	}
	b.Write(web)
	if err := os.WriteFile(out, b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
}

func collect(system string, names map[string][]string) error {
	cmd := exec.Command("go", "list", "-deps", "-json=Dir,Standard,Module", "./cmd/...")
	cmd.Env = append(os.Environ(), "GOOS="+system, "CGO_ENABLED=0")
	cmd.Stderr = os.Stderr
	list, err := cmd.Output()
	if err != nil {
		return err
	}
	root, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	if _, err := add(names, strings.TrimSpace(string(root)), "The Go standard library"); err != nil {
		return err
	}
	covered := map[string]bool{}
	for d := json.NewDecoder(bytes.NewReader(list)); ; {
		var p struct {
			Dir      string
			Standard bool
			Module   *struct {
				Path, Version, Dir string
				Main               bool
			}
		}
		if err := d.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		if p.Standard || p.Module == nil || p.Module.Main {
			continue
		}
		// A folder inside a module can hold other people's code under its own licence.
		name := p.Module.Path + " " + p.Module.Version
		for dir := p.Dir; strings.HasPrefix(dir, p.Module.Dir); dir = filepath.Dir(dir) {
			found, err := add(names, dir, name)
			if err != nil {
				return err
			}
			covered[name] = covered[name] || found
		}
		if !covered[name] {
			return fmt.Errorf("%s comes without a licence. Find out what it allows", name)
		}
	}
	return nil
}

// add notes the licence files directly in a folder.
func add(names map[string][]string, dir, name string) (bool, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	found := false
	for _, f := range files {
		n := strings.ToUpper(f.Name())
		if !f.Type().IsRegular() || strings.HasSuffix(n, ".GO") || !slices.ContainsFunc([]string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "UNLICENSE"}, func(s string) bool { return strings.HasPrefix(n, s) }) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			return false, err
		}
		found = true
		if text := strings.TrimSpace(string(data)); !slices.Contains(names[text], name) {
			names[text] = append(names[text], name)
		}
	}
	return found, nil
}
