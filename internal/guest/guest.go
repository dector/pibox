// Package guest embeds the pibox runtime and its user-facing ESM imports.
package guest

import (
	"compress/gzip"
	_ "embed"
	"io"
	"strings"
	"sync"
)

//go:generate bash ../../scripts/bundle-moejs.sh --embed

//go:embed guest.js.gz
var compressed string

var source = sync.OnceValues(func() (string, error) {
	r, err := gzip.NewReader(strings.NewReader(compressed))
	if err != nil {
		return "", err
	}
	defer r.Close()
	var js strings.Builder
	if _, err := io.Copy(&js, r); err != nil {
		return "", err
	}
	return js.String(), nil
})

// Source returns the decompressed ESM entry point shared by all boxes.
func Source() (string, error) { return source() }
