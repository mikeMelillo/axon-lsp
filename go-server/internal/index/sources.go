package index

import "os"

// SourceState records the files a root scan would consider, using the same
// traversal and depth limits as indexing.
type SourceState map[string]os.FileInfo

func SnapshotSources(roots []ScanRoot) SourceState {
	state := SourceState{}
	for _, root := range roots {
		walkSourceFiles(root.Path, func(path string) {
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				state[path] = info
			}
		})
	}
	return state
}

func (state SourceState) SameAs(other SourceState) bool {
	if len(state) != len(other) {
		return false
	}
	for path, info := range state {
		previous := other[path]
		if previous == nil || info.Size() != previous.Size() ||
			!info.ModTime().Equal(previous.ModTime()) || !os.SameFile(info, previous) {
			return false
		}
	}
	return true
}

// SourceURI formats a filesystem path the same way as the index.
func SourceURI(path string) string { return fileURI(path) }
