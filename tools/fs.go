package tools

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/dector/pibox"
)

type limits struct{ bytes, results int }

// FSOption configures filesystem tools.
type FSOption func(*limits)

// WithMaxReadBytes limits text and path payloads per result (default 64 KiB).
func WithMaxReadBytes(n int) FSOption {
	return func(l *limits) {
		if n > 0 {
			l.bytes = n
		}
	}
}

// WithMaxResults limits entries returned by ls, find and grep (default 100).
func WithMaxResults(n int) FSOption {
	return func(l *limits) {
		if n > 0 {
			l.results = n
		}
	}
}

// ReadOnlyFS registers read, ls, find and grep below root.
func ReadOnlyFS(root string, opts ...FSOption) pibox.Option {
	return pibox.Options(Read(root, opts...), Ls(root, opts...), Find(root, opts...), Grep(root, opts...))
}

// FS registers ReadOnlyFS plus write and edit, never bash.
func FS(root string, opts ...FSOption) pibox.Option {
	return pibox.Options(ReadOnlyFS(root, opts...), Write(root), Edit(root))
}

func rooted[I any](root string, opts []FSOption, tool pibox.Tool, fn func(context.Context, *os.Root, limits, I) (object, error)) pibox.Option {
	l := limits{defaultBytes, 100}
	for _, opt := range opts {
		opt(&l)
	}
	return pibox.WithTool(tool, func(ctx context.Context, in I) (object, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r, err := os.OpenRoot(root)
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return fn(ctx, r, l, in)
	})
}

const maxFile = 8 << 20

var errLarge = errors.New("file exceeds 8 MiB")
var errBinary = errors.New("expected UTF-8 text without NUL bytes")

func load(r *os.Root, path string) (string, error) {
	info, err := r.Stat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("expected a regular file")
	}
	if info.Size() > maxFile {
		return "", errLarge
	}
	f, err := r.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFile+1))
	if err != nil {
		return "", err
	}
	if len(b) > maxFile {
		return "", errLarge
	}
	if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return "", errBinary
	}
	return string(b), nil
}

const filePath = "File path relative to the workspace root"

type readInput struct {
	Path          string
	Offset, Limit *int
}

// Read registers read for line ranges of regular UTF-8 files.
func Read(root string, opts ...FSOption) pibox.Option {
	tool := spec("read", "Read a text file (up to 8 MiB).", object{
		"path":   str(filePath),
		"offset": object{"type": "integer", "minimum": 1, "description": "First line (1-based)"},
		"limit":  object{"type": "integer", "minimum": 1, "description": "Maximum lines"},
	}, "path")
	return rooted(root, opts, tool, read)
}

func read(ctx context.Context, r *os.Root, l limits, in readInput) (object, error) {
	start := 1
	if in.Offset != nil {
		start = *in.Offset
	}
	if start < 1 || in.Limit != nil && *in.Limit < 1 {
		return nil, errors.New("offset and limit must be positive")
	}
	text, err := load(r, in.Path)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	line := 0
	for s := range strings.Lines(text) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		line++
		if line < start {
			continue
		}
		if in.Limit != nil && line-start >= *in.Limit || len(s) > l.bytes-out.Len() {
			if out.Len() == 0 {
				return nil, errors.New("line exceeds read byte limit")
			}
			return object{"text": out.String(), "truncated": true, "nextOffset": line}, nil
		}
		out.WriteString(s)
	}
	return object{"text": out.String(), "truncated": false}, nil
}

type writeInput struct {
	Path    string
	Content *string
}

// Write registers write, which creates parent directories and replaces whole files.
func Write(root string) pibox.Option {
	tool := spec("write", "Create or overwrite a text file, creating missing directories.", object{
		"path":    str(filePath),
		"content": str("Full new text"),
	}, "path", "content")
	return rooted(root, nil, tool, write)
}

func write(ctx context.Context, r *os.Root, _ limits, in writeInput) (object, error) {
	if in.Content == nil {
		return nil, errors.New("content is required")
	}
	return save(ctx, r, in.Path, *in.Content)
}

type editInput struct {
	Path, OldText string
	NewText       *string
}

// Edit registers edit, replacing a single unique literal match.
func Edit(root string) pibox.Option {
	tool := spec("edit", "Replace one unique exact occurrence in a text file.", object{
		"path":    str(filePath),
		"oldText": str("Nonempty unique text"),
		"newText": str("Replacement, empty to delete"),
	}, "path", "oldText", "newText")
	return rooted(root, nil, tool, edit)
}

func edit(ctx context.Context, r *os.Root, _ limits, in editInput) (object, error) {
	if in.OldText == "" || in.NewText == nil {
		return nil, errors.New("nonempty oldText and newText are required")
	}
	text, err := load(r, in.Path)
	if err != nil {
		return nil, err
	}
	i := strings.Index(text, in.OldText)
	if i < 0 || i != strings.LastIndex(text, in.OldText) {
		return nil, errors.New("oldText must match exactly once")
	}
	return save(ctx, r, in.Path, strings.Replace(text, in.OldText, *in.NewText, 1))
}

func save(ctx context.Context, r *os.Root, name, text string) (object, error) {
	if len(text) > maxFile {
		return nil, errLarge
	}
	if strings.IndexByte(text, 0) >= 0 {
		return nil, errBinary
	}
	if !fs.ValidPath(name) || name == "." {
		return nil, fs.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := r.Stat(name)
	if errors.Is(err, fs.ErrNotExist) {
		if i := strings.LastIndexByte(name, '/'); i >= 0 {
			if err := r.MkdirAll(name[:i], 0755); err != nil {
				return nil, err
			}
		}
	} else if err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, errors.New("expected a regular file")
	}
	if err := r.WriteFile(name, []byte(text), 0644); err != nil {
		return nil, err
	}
	return object{"bytesWritten": len(text)}, nil
}
