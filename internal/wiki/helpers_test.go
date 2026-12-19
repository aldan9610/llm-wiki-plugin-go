package wiki

import (
	"os"
	"path/filepath"
)

// writeFile creates rel under root with the given content.
func writeFile(root, rel, content string) error {
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// osStat is a tiny alias to keep os.Stat out of hot test paths.
func osStat(path string) (os.FileInfo, error) {
	return os.Stat(path)
}
