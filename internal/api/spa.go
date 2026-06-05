package api

import (
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// spaHandler serves the embedded single-page app, falling back to index.html
// for client-side routes.
func (s *Server) spaHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.webFS == nil {
			http.Error(w, "web UI not bundled", http.StatusNotFound)
			return
		}
		upath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if upath == "" {
			upath = "index.html"
		}
		if f, err := s.webFS.Open(upath); err == nil {
			f.Close()
			http.FileServer(http.FS(s.webFS)).ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for SPA routing.
		data, err := fs.ReadFile(s.webFS, "index.html")
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	})
}
