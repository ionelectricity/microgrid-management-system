package api

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// static mounts the built web applications. A path that is not a file gets
// the application's index.html, so client-side routes work on reload.
func (srv *Server) static() {
	mounts := srv.s.Config.Server.Web
	root := false
	for _, m := range mounts {
		dir := srv.s.Config.Resolve(m.Dir)
		srv.mux.Handle("GET "+m.Path, spa(m.Path, dir))
		if m.Path == "/" {
			root = true
			continue
		}
		target := m.Path
		srv.mux.HandleFunc("GET "+strings.TrimSuffix(m.Path, "/"), func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target, http.StatusMovedPermanently)
		})
	}
	if root {
		return
	}
	srv.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if len(mounts) > 0 {
			http.Redirect(w, r, mounts[0].Path, http.StatusFound)
			return
		}
		_ = writeJSON(w, http.StatusOK, map[string]any{"name": "dc-ems", "version": srv.s.Version, "api": "/api/v1", "health": "/health"})
	})
}

func spa(prefix, dir string) http.Handler {
	index := filepath.Join(dir, "index.html")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rel := path.Clean("/" + strings.TrimPrefix(r.URL.Path, prefix))
		if rel != "/" && !strings.Contains(rel, "\x00") {
			p := filepath.Join(dir, filepath.FromSlash(rel))
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				if strings.HasPrefix(rel, "/assets/") {
					// Vite puts content hashes in asset names.
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				serveFile(w, r, p, st.ModTime())
				return
			}
			if path.Ext(rel) != "" {
				http.NotFound(w, r)
				return
			}
		}
		st, err := os.Stat(index)
		if err != nil {
			http.Error(w, "the web application is not installed in "+dir, http.StatusNotFound)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		serveFile(w, r, index, st.ModTime())
	})
}

func serveFile(w http.ResponseWriter, r *http.Request, p string, mod time.Time) {
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	http.ServeContent(w, r, filepath.Base(p), mod, f)
}
