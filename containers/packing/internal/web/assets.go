package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
)

// assetURLs maps a static file name to a URL carrying a hash of its contents.
// A deploy that changes a file changes its URL, so neither the browser nor
// Cloudflare can pair fresh HTML with a stale stylesheet or script.
type assetURLs map[string]string

func hashAssets(fsys fs.FS, dir string) (assetURLs, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("web: list assets: %w", err)
	}
	urls := make(assetURLs, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		content, err := fs.ReadFile(fsys, path.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("web: read asset %q: %w", entry.Name(), err)
		}
		sum := sha256.Sum256(content)
		urls[entry.Name()] = "/static/" + entry.Name() + "?v=" + hex.EncodeToString(sum[:6])
	}
	return urls, nil
}

func (a assetURLs) url(name string) (string, error) {
	url, ok := a[name]
	if !ok {
		return "", fmt.Errorf("web: unknown asset %q", name)
	}
	return url, nil
}
