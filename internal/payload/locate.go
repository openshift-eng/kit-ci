package payload

import (
	"path"
	"sort"
	"strings"
)

// Test binaries ship under no uniform name, but every extension in the
// payload today is gzipped, ends in -ext or -tests, and sits at the
// filesystem root or in /usr/bin. It is a guess: an image that does
// otherwise declares its path instead, and what a candidate really is
// gets settled by running it.
var (
	binaryDirs     = []string{".", "usr/bin"}
	binarySuffixes = []string{"-ext", "-tests"}
)

// IsCandidate reports whether an in-image path looks like a test
// extension binary.
func IsCandidate(file string) bool {
	file = normalize(file)
	if file == "" {
		return false
	}

	dir := path.Dir(file)
	known := false
	for _, candidate := range binaryDirs {
		if dir == candidate {
			known = true
			break
		}
	}
	if !known {
		return false
	}

	name, compressed := strings.CutSuffix(path.Base(file), ".gz")
	if !compressed {
		return false
	}
	for _, suffix := range binarySuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// Candidates returns the paths that look like test extension binaries,
// sorted.
func Candidates(files []string) []string {
	var found []string
	for _, file := range files {
		if IsCandidate(file) {
			found = append(found, normalize(file))
		}
	}
	sort.Strings(found)
	return found
}

// normalize turns the spellings a tar entry or a configuration may use
// into one form: a slash-separated path relative to the image root.
func normalize(file string) string {
	file = strings.TrimPrefix(file, "./")
	file = strings.TrimPrefix(file, "/")
	if file == "" {
		return ""
	}
	cleaned := path.Clean(file)
	if cleaned == "." || strings.HasPrefix(cleaned, "..") {
		return ""
	}
	return cleaned
}
