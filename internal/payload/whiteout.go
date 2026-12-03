package payload

import (
	"path"
	"strings"
)

// Deletions are recorded in the layer that makes them, as marker files
// a lower layer knows nothing about. Reading an image from the top
// down means carrying them along: a binary a build removed must not
// come back from the layer that installed it.
const (
	whiteoutPrefix = ".wh."
	opaqueMarker   = ".wh..wh..opq"
)

// whiteouts tracks what the layers already read have deleted.
type whiteouts struct {
	files map[string]bool
	// dirs are directories emptied of everything below them.
	dirs []string
}

func newWhiteouts() *whiteouts {
	return &whiteouts{files: map[string]bool{}}
}

// record notes a deletion marker and reports whether file was one, in
// which case it is not an image file at all.
func (w *whiteouts) record(file string) bool {
	name := path.Base(file)
	switch {
	case name == opaqueMarker:
		w.dirs = append(w.dirs, path.Dir(file))
		return true
	case strings.HasPrefix(name, whiteoutPrefix):
		w.files[path.Join(path.Dir(file), strings.TrimPrefix(name, whiteoutPrefix))] = true
		return true
	}
	return false
}

// covers reports whether a layer above has deleted this file.
func (w *whiteouts) covers(file string) bool {
	if w.files[file] {
		return true
	}
	for _, dir := range w.dirs {
		if dir == "." || strings.HasPrefix(file, dir+"/") {
			return true
		}
	}
	return false
}
