package files

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	maxPreviewBytes = 200 * 1024
	maxReadBytes    = 256 * 1024
)

type Entry struct {
	Name    string `json:"name"`
	IsDir   bool   `json:"is_dir"`
	Size    int64  `json:"size"`
	Mode    string `json:"mode"`
	ModTime int64  `json:"mod_time"`
}

type Listing struct {
	Root    string  `json:"root"`
	Path    string  `json:"path"`
	Parent  string  `json:"parent"`
	Entries []Entry `json:"entries"`
}

type FileContent struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	Binary    bool   `json:"binary"`
	Truncated bool   `json:"truncated"`
	Content   string `json:"content"`
}

// Root returns the directory exposed by the file manager.
func Root() string {
	if v := strings.TrimSpace(os.Getenv("PIDECK_FILE_ROOT")); v != "" {
		if abs, err := filepath.Abs(v); err == nil {
			return abs
		}
		return v
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return "."
}

// resolve maps a relative, slash-separated path into an absolute path inside root.
func resolve(root, rel string) (string, string, error) {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", "", err
	}
	rel = strings.TrimSpace(rel)
	rel = strings.TrimPrefix(rel, "/")
	rel = strings.TrimPrefix(rel, `\`)
	target := filepath.Join(rootAbs, filepath.FromSlash(rel))

	check := func(base, candidate string) (string, error) {
		r, err := filepath.Rel(base, candidate)
		if err != nil {
			return "", errors.New("caminho inválido")
		}
		if r == ".." || strings.HasPrefix(r, ".."+string(os.PathSeparator)) || filepath.IsAbs(r) {
			return "", errors.New("acesso fora da raiz não permitido")
		}
		norm := filepath.ToSlash(r)
		if norm == "." {
			norm = ""
		}
		return norm, nil
	}

	normRel, err := check(rootAbs, target)
	if err != nil {
		return "", "", err
	}

	// Prevent symlinks from escaping the root.
	if realTarget, err := filepath.EvalSymlinks(target); err == nil {
		realRoot, err := filepath.EvalSymlinks(rootAbs)
		if err == nil {
			if _, err := check(realRoot, realTarget); err != nil {
				return "", "", err
			}
		}
	}
	return target, normRel, nil
}

// List returns the entries of a directory inside root, directories first.
func List(root, rel string) (Listing, error) {
	target, normRel, err := resolve(root, rel)
	if err != nil {
		return Listing{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return Listing{}, err
	}
	if !info.IsDir() {
		return Listing{}, errors.New("o caminho não é uma pasta")
	}

	dirEntries, err := os.ReadDir(target)
	if err != nil {
		return Listing{}, err
	}

	entries := make([]Entry, 0, len(dirEntries))
	for _, de := range dirEntries {
		fi, err := de.Info()
		if err != nil {
			continue
		}
		entries = append(entries, Entry{
			Name:    de.Name(),
			IsDir:   fi.IsDir(),
			Size:    fi.Size(),
			Mode:    fi.Mode().String(),
			ModTime: fi.ModTime().UnixMilli(),
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := ""
	if normRel != "" {
		parent = filepath.ToSlash(filepath.Dir(filepath.FromSlash(normRel)))
		if parent == "." {
			parent = ""
		}
	}

	return Listing{
		Root:    root,
		Path:    normRel,
		Parent:  parent,
		Entries: entries,
	}, nil
}

// Read returns a text preview of a file inside root.
func Read(root, rel string) (FileContent, error) {
	target, normRel, err := resolve(root, rel)
	if err != nil {
		return FileContent{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return FileContent{}, err
	}
	if info.IsDir() {
		return FileContent{}, errors.New("o caminho é uma pasta")
	}

	f, err := os.Open(target)
	if err != nil {
		return FileContent{}, err
	}
	defer f.Close()

	readLen := int64(maxReadBytes)
	if info.Size() < readLen {
		readLen = info.Size()
	}
	buf := make([]byte, readLen)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return FileContent{}, err
	}
	buf = buf[:n]

	res := FileContent{
		Path:      normRel,
		Name:      filepath.Base(target),
		Size:      info.Size(),
		Truncated: info.Size() > int64(maxPreviewBytes),
	}

	probeLen := len(buf)
	if probeLen > 8192 {
		probeLen = 8192
	}
	if !looksText(buf[:probeLen]) {
		res.Binary = true
		return res, nil
	}

	preview := buf
	if len(preview) > maxPreviewBytes {
		preview = preview[:maxPreviewBytes]
	}
	for len(preview) > 0 && !utf8.Valid(preview) {
		preview = preview[:len(preview)-1]
	}
	res.Content = string(preview)
	return res, nil
}

func looksText(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	if !utf8.Valid(data) {
		return false
	}
	for _, b := range data {
		if b == 0 {
			return false
		}
	}
	return true
}
