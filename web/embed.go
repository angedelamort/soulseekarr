package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed assets
var built embed.FS

func Handler() http.Handler {
	files, err := fs.Sub(built, "assets")
	if err != nil {
		panic(err)
	}
	if _, err := fs.Stat(files, "build/index.html"); err == nil {
		files, err = fs.Sub(files, "build")
		if err != nil {
			panic(err)
		}
	}
	static := http.FileServerFS(files)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			// Hashed filenames are safe to cache; index.html must not be, or a
			// normal refresh keeps pointing at a stale JS bundle after rebuilds.
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-store")
		}
		static.ServeHTTP(w, r)
	})
}
