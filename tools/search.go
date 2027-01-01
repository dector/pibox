package tools

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/dector/pibox"
)

const dirPath = "Relative directory to search (default .)"

// Ls registers ls, listing direct children of a directory.
func Ls(root string, opts ...FSOption) pibox.Option {
	tool := spec("ls", "List direct children of a directory.", object{
		"path": str(dirPath),
	})
	return rooted(root, opts, tool, ls)
}

func ls(ctx context.Context, r *os.Root, l limits, in struct{ Path string }) (object, error) {
	return walk(ctx, r, l, in.Path, nil)
}

type searchInput struct{ Path, Pattern string }

// Find registers find, recursively matching file basenames with a glob.
func Find(root string, opts ...FSOption) pibox.Option {
	tool := spec("find", "Recursively find regular files by basename.", object{
		"path":    str(dirPath),
		"pattern": str("Go path.Match glob, e.g. *.go"),
	}, "pattern")
	return rooted(root, opts, tool, find)
}

func find(ctx context.Context, r *os.Root, l limits, in searchInput) (object, error) {
	if in.Pattern == "" {
		return nil, errors.New("pattern is required")
	}
	if _, err := path.Match(in.Pattern, ""); err != nil {
		return nil, err
	}
	return walk(ctx, r, l, in.Path, func(name string, out *results) error {
		if ok, _ := path.Match(in.Pattern, path.Base(name)); ok {
			return out.add(len(name), object{"path": name})
		}
		return nil
	})
}

// Grep registers grep, recursively matching text lines with Go regular expressions.
func Grep(root string, opts ...FSOption) pibox.Option {
	tool := spec("grep", "Search UTF-8 files recursively, skipping binary files and files over 8 MiB.", object{
		"path":    str(dirPath),
		"pattern": str("Go regular expression matched against each line"),
	}, "pattern")
	return rooted(root, opts, tool, grep)
}

func grep(ctx context.Context, r *os.Root, l limits, in searchInput) (object, error) {
	if in.Pattern == "" {
		return nil, errors.New("pattern is required")
	}
	re, err := regexp.Compile(in.Pattern)
	if err != nil {
		return nil, err
	}
	return walk(ctx, r, l, in.Path, func(name string, out *results) error {
		text, err := load(r, name)
		if errors.Is(err, errBinary) || errors.Is(err, errLarge) {
			out.skipped++
			return nil
		}
		if err != nil {
			return err
		}
		i := 0
		for line := range strings.Lines(text) {
			if err := ctx.Err(); err != nil {
				return err
			}
			i++
			line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
			if re.MatchString(line) {
				// Do not retain the entire file for a single matching line.
				if err := out.add(len(name)+len(line), object{"path": name, "line": i, "text": strings.Clone(line)}); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

type results struct {
	limits
	items     []object
	truncated bool
	skipped   int
}

func (out *results) add(size int, item object) error {
	if len(out.items) >= out.results || size > out.bytes {
		out.truncated = true
		return fs.SkipAll
	}
	out.bytes -= size
	out.items = append(out.items, item)
	return nil
}

func walk(ctx context.Context, r *os.Root, l limits, dir string, visit func(string, *results) error) (object, error) {
	if dir == "" {
		dir = "."
	}
	out := results{limits: l, items: []object{}}
	err := fs.WalkDir(r.FS(), dir, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if dir == name {
			if !d.IsDir() {
				return errors.New("expected a directory")
			}
			return nil
		}
		if visit == nil {
			if err := out.add(len(name), object{"path": name, "directory": d.IsDir()}); err != nil {
				return err
			}
			if d.IsDir() {
				return fs.SkipDir
			}
		} else if d.Type().IsRegular() {
			return visit(name, &out)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return object{"items": out.items, "truncated": out.truncated, "skipped": out.skipped}, nil
}
