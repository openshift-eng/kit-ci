package payload

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/spf13/afero"
)

// Cache takes test binaries out of images and keeps them, so a payload
// is downloaded once. It is keyed by the digest the content came from,
// so a moving tag can never serve stale content:
//
//	<dir>/<algorithm>/<hex>/files/<path inside the image>
//	<dir>/<algorithm>/<hex>/candidates
//
// candidates is written last, once every binary it names is in place,
// so its presence means a convention lookup is complete.
type Cache struct {
	// Fs is where extracted content lands.
	Fs afero.Fs
	// Dir is the cache root. Pointing it at a throwaway directory
	// turns caching off.
	Dir string
}

// Extract implements Extractor, serving what it already holds.
func (e *Cache) Extract(img v1.Image, file string) ([]string, error) {
	if e.Fs == nil {
		return nil, fmt.Errorf("no filesystem to extract into")
	}
	if e.Dir == "" {
		return nil, fmt.Errorf("no extraction directory")
	}
	digest, err := img.Digest()
	if err != nil {
		return nil, fmt.Errorf("resolving image digest: %w", err)
	}
	base := filepath.Join(e.Dir, digest.Algorithm, digest.Hex)
	filesDir := filepath.Join(base, "files")
	candidatesFile := filepath.Join(base, "candidates")

	want := ""
	if file != "" {
		if want = normalize(file); want == "" {
			return nil, fmt.Errorf("invalid path %q", file)
		}
	}

	if cached, ok := e.cached(filesDir, candidatesFile, want); ok {
		return cached, nil
	}

	match := IsCandidate
	if want != "" {
		match = func(name string) bool { return name == want }
	}

	var extracted []string
	err = findFiles(img, match, func(name string, content io.Reader) (bool, error) {
		local, err := writeBinary(e.Fs, filesDir, name, content)
		if err != nil {
			return true, err
		}
		extracted = append(extracted, local)
		// An explicit path names one file: once it is out, there is
		// nothing left to look for.
		return want != "", nil
	})
	if err != nil {
		return nil, err
	}

	if len(extracted) == 0 {
		if want != "" {
			// Echoed as the caller spelled it, not as it was
			// normalized, so the message matches the configuration.
			return nil, fmt.Errorf("the image carries no %s", file)
		}
		return nil, fmt.Errorf("the image carries no test binary under %s with a name ending in %s "+
			"(set the path explicitly if it ships one somewhere else)",
			strings.Join(displayDirs(), " or "), strings.Join(displaySuffixes(), " or "))
	}
	sort.Strings(extracted)

	if want == "" {
		if err := writeCandidates(e.Fs, candidatesFile, filesDir, extracted); err != nil {
			return nil, err
		}
	}
	return extracted, nil
}

// cached returns the already extracted binaries, if this image has
// been extracted before under the same selection.
func (e *Cache) cached(filesDir, candidatesFile, want string) ([]string, bool) {
	if want != "" {
		local := localPath(filesDir, want)
		if isFile(e.Fs, local) {
			return []string{local}, true
		}
		return nil, false
	}

	data, err := afero.ReadFile(e.Fs, candidatesFile)
	if err != nil {
		return nil, false
	}
	var cached []string
	scanner := bufio.NewScanner(strings.NewReader(string(data)))
	for scanner.Scan() {
		name := strings.TrimSpace(scanner.Text())
		if name == "" {
			continue
		}
		local := filepath.Join(filesDir, filepath.FromSlash(name))
		if !isFile(e.Fs, local) {
			return nil, false
		}
		cached = append(cached, local)
	}
	if len(cached) == 0 {
		return nil, false
	}
	sort.Strings(cached)
	return cached, true
}

// writeCandidates records the convention lookup, after every binary it
// names is in place.
func writeCandidates(fs afero.Fs, candidatesFile, filesDir string, extracted []string) error {
	var lines []string
	for _, local := range extracted {
		rel, err := filepath.Rel(filesDir, local)
		if err != nil {
			return err
		}
		lines = append(lines, filepath.ToSlash(rel))
	}
	return writeAtomic(fs, candidatesFile, 0o644, func(w io.Writer) error {
		_, err := io.WriteString(w, strings.Join(lines, "\n")+"\n")
		return err
	})
}

// writeBinary writes one binary out of the image, decompressing it
// when the image ships it gzipped, and returns its local path.
func writeBinary(fs afero.Fs, filesDir, name string, content io.Reader) (string, error) {
	local := localPath(filesDir, name)
	if err := fs.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		return "", err
	}
	err := writeAtomic(fs, local, 0o755, func(w io.Writer) error {
		// Decompressing follows the content, not the name: a declared
		// path can point at either, and the two are known to disagree.
		buffered := bufio.NewReader(content)
		var reader io.Reader = buffered
		if compressed(buffered) {
			unzipped, err := gzip.NewReader(buffered)
			if err != nil {
				return fmt.Errorf("decompressing %s: %w", name, err)
			}
			defer func() { _ = unzipped.Close() }()
			reader = unzipped
		}
		if _, err := io.Copy(w, reader); err != nil {
			return fmt.Errorf("writing %s: %w", name, err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return local, nil
}

// gzipMagic opens every gzip stream, member header included.
var gzipMagic = []byte{0x1f, 0x8b}

// compressed reports whether what is about to be read is a gzip
// stream, without consuming it.
func compressed(reader *bufio.Reader) bool {
	header, err := reader.Peek(len(gzipMagic))
	if err != nil {
		return false
	}
	return bytes.Equal(header, gzipMagic)
}

// localPath is where a file of the image lands locally. The directory
// structure is kept so that two binaries with the same name, one at
// the root and one in /usr/bin, do not collide.
func localPath(filesDir, name string) string {
	return filepath.Join(filesDir, filepath.FromSlash(strings.TrimSuffix(name, ".gz")))
}

// writeAtomic writes a file through a temporary one, so an interrupted
// extraction never leaves a truncated binary behind that a later run
// would take for a cache hit.
func writeAtomic(fs afero.Fs, dest string, mode os.FileMode, write func(io.Writer) error) error {
	if err := fs.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := afero.TempFile(fs, filepath.Dir(dest), "."+filepath.Base(dest)+".*")
	if err != nil {
		return err
	}
	// The name is captured now and the cleanup disarmed on success:
	// after the rename the handle reports the destination, and
	// removing that is removing the file just written.
	name := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = fs.Remove(name)
		}
	}()

	if err := write(tmp); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := fs.Chmod(name, mode); err != nil {
		return err
	}
	if err := fs.Rename(name, dest); err != nil {
		return err
	}
	renamed = true
	return nil
}

func isFile(fs afero.Fs, path string) bool {
	info, err := fs.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// displaySuffixes spells the names the convention accepts, for
// diagnostics.
func displaySuffixes() []string {
	display := make([]string, 0, len(binarySuffixes))
	for _, suffix := range binarySuffixes {
		display = append(display, suffix+".gz")
	}
	return display
}

// displayDirs spells the convention's directories the way a user wrote
// them, for diagnostics.
func displayDirs() []string {
	display := make([]string, 0, len(binaryDirs))
	for _, dir := range binaryDirs {
		if dir == "." {
			display = append(display, "/")
			continue
		}
		display = append(display, "/"+path.Clean(dir))
	}
	return display
}
