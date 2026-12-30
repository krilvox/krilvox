// Package embedded хранит файлы движков (wintun.dll и geo-ассеты Xray),
// встроенные в бинарник релизной сборки, и раскладывает их при первом запуске.
// Сам Xray-core собирается в бинарник как Go-модуль.
package embedded

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"krilvox/internal/store"
)

//go:embed all:files
var files embed.FS

func isPlaceholder(name string) bool {
	return name == ".gitkeep" || name == "README.txt"
}

// Extract копирует недостающие встроенные файлы движков в каталоги движков.
// Существующие файлы не перезаписываются: обновления движков ставит updater.
func Extract(paths store.AppPaths) error {
	return extractFS(files, "files", paths)
}

func extractFS(fsys fs.FS, root string, paths store.AppPaths) error {
	entries, err := fs.ReadDir(fsys, root)
	if err != nil {
		return err
	}
	for _, comp := range entries {
		if !comp.IsDir() {
			continue
		}
		target := paths.EngineDir(comp.Name())
		err := fs.WalkDir(fsys, root+"/"+comp.Name(), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if isPlaceholder(d.Name()) {
				return nil
			}
			rel, err := filepath.Rel(root+"/"+comp.Name(), p)
			if err != nil {
				return err
			}
			dst := filepath.Join(target, rel)
			if st, err := os.Stat(dst); err == nil && !st.IsDir() {
				return nil
			}
			data, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return err
			}
			perm := os.FileMode(0o644)
			if strings.HasSuffix(strings.ToLower(d.Name()), ".exe") || d.Name() == "xray" {
				perm = 0o755
			}
			tmp := dst + ".tmp"
			if err := os.WriteFile(tmp, data, perm); err != nil {
				return err
			}
			_ = os.Remove(dst)
			return os.Rename(tmp, dst)
		})
		if err != nil {
			return err
		}
	}
	return nil
}
