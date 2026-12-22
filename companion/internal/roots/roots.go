// Package roots enforces the one rule every job follows: the companion only touches paths
// inside folders the user approved on this computer. Paths are resolved (symlinks, "..") before
// the check, so a link inside a root cannot point outside it.
package roots

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"releasemakercommunity/companion/internal/config"
)

// ErrOutside is returned for a path that is not inside any approved folder.
var ErrOutside = errors.New("this path is outside the folders approved in the companion")

// Set is the list of approved folders, resolved once.
type Set struct {
	roots    []config.Root
	resolved []string
}

// New resolves the roots; a root that no longer exists is kept but matches nothing.
func New(list []config.Root) *Set {
	s := &Set{roots: list}
	for _, r := range list {
		real, err := resolve(r.Path)
		if err != nil {
			real = ""
		}
		s.resolved = append(s.resolved, real)
	}
	return s
}

// Roots returns the approved folders.
func (s *Set) Roots() []config.Root { return s.roots }

func resolve(p string) (string, error) {
	if p == "" || !filepath.IsAbs(p) {
		return "", fmt.Errorf("%q is not an absolute path", p)
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(real), nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func within(path, root string) bool {
	if root == "" {
		return false
	}
	if samePath(path, root) {
		return true
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	// Rel is case-sensitive; on case-insensitive systems check the prefix too.
	prefix := root
	if !strings.HasSuffix(prefix, string(filepath.Separator)) {
		prefix += string(filepath.Separator)
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.HasPrefix(strings.ToLower(path), strings.ToLower(prefix))
	}
	return strings.HasPrefix(path, prefix)
}

// Check resolves p and returns the resolved path and the root that contains it.
func (s *Set) Check(p string) (string, config.Root, error) {
	real, err := resolve(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", config.Root{}, os.ErrNotExist
		}
		return "", config.Root{}, ErrOutside
	}
	if isProtected(real) {
		return "", config.Root{}, ErrOutside
	}
	for i, root := range s.resolved {
		if within(real, root) {
			return real, s.roots[i], nil
		}
	}
	return "", config.Root{}, ErrOutside
}

// Contains reports whether p is inside an approved folder.
func (s *Set) Contains(p string) bool {
	_, _, err := s.Check(p)
	return err == nil
}

// Add appends a folder to cfg after checking it exists; it returns the new root.
func Add(cfg *config.Config, path, name string) (config.Root, error) {
	real, err := resolve(path)
	if err != nil {
		return config.Root{}, fmt.Errorf("folder not found: %s", path)
	}
	info, err := os.Stat(real)
	if err != nil || !info.IsDir() {
		return config.Root{}, fmt.Errorf("not a folder: %s", path)
	}
	if err := Shareable(real); err != nil {
		return config.Root{}, err
	}
	for _, r := range cfg.Roots {
		if existing, err := resolve(r.Path); err == nil && samePath(existing, real) {
			return r, nil
		}
	}
	if name == "" {
		name = filepath.Base(real)
	}
	root := config.Root{ID: config.NewRootID(), Name: name, Path: real}
	cfg.Roots = append(cfg.Roots, root)
	return root, nil
}

// Remove drops the root whose id, name or path matches key.
func Remove(cfg *config.Config, key string) bool {
	// The same folder may be typed another way (a Windows short name, a symlink).
	realKey, _ := resolve(key)
	for i, r := range cfg.Roots {
		if r.ID == key || r.Name == key || samePath(filepath.Clean(r.Path), filepath.Clean(key)) ||
			(realKey != "" && samePath(filepath.Clean(r.Path), realKey)) {
			cfg.Roots = append(cfg.Roots[:i], cfg.Roots[i+1:]...)
			return true
		}
	}
	return false
}

// IsRoot reports whether the resolved path is one of the approved folders itself.
func (s *Set) IsRoot(real string) bool {
	for _, root := range s.resolved {
		if root != "" && samePath(real, root) {
			return true
		}
	}
	return false
}
