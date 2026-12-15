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
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		static.ServeHTTP(w, r)
	})
}
