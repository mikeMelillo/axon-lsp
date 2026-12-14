package review

import (
	"os"
	"path/filepath"
	"strings"
)

type propsRoot struct {
	path, props string
}

func absoluteFrom(base, entry string) string {
	if filepath.IsAbs(entry) {
		return filepath.Clean(entry)
	}
	return filepath.Join(base, entry)
}

// Match the editor's props discovery: the nearest xeto.props wins before
// considering fan.props, and only the first literal path= entry is read.
func propsRoots(dirs []string) ([]string, []propsRoot) {
	files := []string{}
	var roots []propsRoot
	seenFiles, seenRoots := map[string]bool{}, map[string]bool{}
	for _, dir := range dirs {
		file := findProps(dir)
		if file == "" || seenFiles[file] {
			continue
		}
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		seenFiles[file] = true
		files = append(files, file)
		base := filepath.Dir(file)
		entries := []string{base}
		for line := range strings.SplitSeq(string(data), "\n") {
			if value, ok := strings.CutPrefix(strings.TrimSpace(line), "path="); ok {
				for entry := range strings.SplitSeq(value, ";") {
					if entry = strings.TrimSpace(entry); entry != "" {
						entries = append(entries, absoluteFrom(base, entry))
					}
				}
				break
			}
		}
		for _, entry := range entries {
			for _, folder := range []string{"src", "lib"} {
				root := filepath.Join(entry, folder, "xeto")
				if !seenRoots[root] {
					seenRoots[root] = true
					roots = append(roots, propsRoot{path: root, props: file})
				}
			}
		}
	}
	return files, roots
}

func findProps(dir string) string {
	for _, name := range []string{"xeto.props", "fan.props"} {
		for parent := dir; ; parent = filepath.Dir(parent) {
			candidate := filepath.Join(parent, name)
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				return candidate
			}
			if filepath.Dir(parent) == parent {
				break
			}
		}
	}
	return ""
}
