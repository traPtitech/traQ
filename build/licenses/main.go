package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/module"
)

type goModule struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *goModule
}

func main() {
	log.SetFlags(0)

	if len(os.Args) != 4 {
		log.Fatal("usage: go run ./build/licenses <output-directory> <goos> <goarch>")
	}

	if err := collect(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		log.Fatal(err)
	}
}

func collect(output, goos, goarch string) error {
	env := append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)

	rootCmd := exec.Command("go", "env", "GOROOT")
	rootCmd.Env = env
	rootCmd.Stderr = os.Stderr
	root, err := rootCmd.Output()
	if err != nil {
		return fmt.Errorf("finding Go toolchain root: %w", err)
	}

	cmd := exec.Command("go", "list", "-mod=readonly", "-deps", "-json=Dir,Module", ".")
	cmd.Env = env
	cmd.Stderr = os.Stderr
	data, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("listing dependencies: %w", err)
	}

	toolchain := goModule{Path: "go", Dir: strings.TrimRight(string(root), "\r\n")}
	dependencies := map[goModule]map[string]bool{}
	decoder := json.NewDecoder(bytes.NewReader(data))

	for decoder.More() {
		var pkg struct {
			Dir    string
			Module *goModule
		}

		if err := decoder.Decode(&pkg); err != nil {
			return err
		}

		dep := toolchain
		if pkg.Module != nil {
			dep = *pkg.Module
			if dep.Replace != nil {
				dep = *dep.Replace
			}
		}

		if dependencies[dep] == nil {
			dependencies[dep] = make(map[string]bool)
		}

		dirs := dependencies[dep]
		for dir := pkg.Dir; !dirs[dir]; dir = filepath.Dir(dir) {
			dirs[dir] = true

			if dir == dep.Dir {
				break
			}

			if filepath.Dir(dir) == dir {
				return fmt.Errorf("%s is outside dependency directory %s", pkg.Dir, dep.Dir)
			}
		}
	}

	if err := os.Mkdir(output, 0o755); err != nil {
		return err
	}

	var sources []string
	for dep, dirs := range dependencies {
		moduleOutput := output
		if !dep.Main {
			moduleOutput = filepath.Join(output, filepath.FromSlash(dep.Path))
		}

		foundLicense := false
		for dir := range dirs {
			relative, err := filepath.Rel(dep.Dir, dir)
			if err != nil {
				return err
			}

			destination := filepath.Join(moduleOutput, relative)
			found, err := copyNotices(dir, destination, !dep.Main)
			if err != nil {
				return err
			}

			foundLicense = foundLicense || found
		}

		if !foundLicense {
			return fmt.Errorf("no license found for %s", dep.Path)
		}

		if dep.Main || dep == toolchain {
			continue
		}

		source, err := sourceURL(dep)
		if err != nil {
			return err
		}

		sources = append(sources, fmt.Sprintf("%s %s\n  %s\n", dep.Path, dep.Version, source))
	}

	slices.Sort(sources)
	return os.WriteFile(filepath.Join(output, "SOURCES.txt"), []byte(strings.Join(sources, "\n")), 0o644)
}

func copyNotices(dir, destination string, includeLicenseDirs bool) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}

	foundLicense := false
	for _, entry := range entries {
		name := entry.Name()
		source := filepath.Join(dir, name)

		if entry.IsDir() {
			if !includeLicenseDirs || !strings.EqualFold(name, "licenses") {
				continue
			}

			if err := os.CopyFS(filepath.Join(destination, name), os.DirFS(source)); err != nil {
				return false, err
			}

			foundLicense = true
			continue
		}

		if filepath.Ext(name) == ".go" {
			continue
		}

		kind := strings.ToUpper(name)
		if index := strings.IndexAny(kind, ".-_"); index >= 0 {
			kind = kind[:index]
		}

		switch kind {
		case "LICENSE", "LICENCE", "COPYING", "UNLICENSE":
			foundLicense = true
		case "NOTICE", "COPYRIGHT", "PATENTS", "AUTHORS", "CONTRIBUTORS":
		default:
			continue
		}

		data, err := os.ReadFile(source)
		if err != nil {
			return false, err
		}

		if err := os.MkdirAll(destination, 0o755); err != nil {
			return false, err
		}

		if err := os.WriteFile(filepath.Join(destination, name), data, 0o644); err != nil {
			return false, err
		}
	}

	return foundLicense, nil
}

func sourceURL(dep goModule) (string, error) {
	path, err := module.EscapePath(dep.Path)
	if err != nil {
		return "", err
	}

	version, err := module.EscapeVersion(dep.Version)
	if err != nil {
		return "", fmt.Errorf("%s has no distributable module version: %w", dep.Path, err)
	}

	return "https://proxy.golang.org/" + path + "/@v/" + version + ".zip", nil
}
