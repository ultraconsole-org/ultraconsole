// Package web sirve la interfaz (compilada con Vite e incluida en el binario) y la API.
package web

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"golang.org/x/crypto/acme/autocert"

	"ultraconsole/internal/account"
	"ultraconsole/internal/config"
	"ultraconsole/internal/nodes"
	"ultraconsole/internal/servers"
	"ultraconsole/internal/store"
	"ultraconsole/internal/updater"
)

//go:embed all:dist
var dist embed.FS

type Server struct {
	Cfg      *config.Config
	Store    *store.Store
	Accounts *account.Service
	Servers  *servers.Manager
	Hub      *nodes.Hub
	Version  string
	Log      *slog.Logger
	Updater  *updater.Service
}

// AgentHandler es la API que sirve un agente por su túnel: la de los servidores, sin cuentas ni ajustes del
// panel. No escucha en ningún puerto: solo la usa el panel vinculado.
func AgentHandler(m *servers.Manager, version string, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	(&serversAPI{m: m, log: log, agent: true, version: version}).register(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]string{"error": "not_found", "message": "No existe."})
	})
	return mux
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		if err := s.Store.DB.PingContext(r.Context()); err != nil {
			writeJSON(w, 503, map[string]any{"ok": false, "error": "base de datos"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "version": updater.Current.Version, "build": updater.Current.Build})
	})
	acc := &accountAPI{
		svc:         s.Accounts,
		log:         s.Log,
		secure:      s.Cfg.HTTPS != config.HTTPSNone,
		behindProxy: s.Cfg.HTTPS == config.HTTPSProxy,
	}
	if s.Servers != nil {
		acc.knownServer = func(r *http.Request, id string) bool {
			sv, err := s.Servers.Reg.Get(r.Context(), id)
			if err == nil && sv != nil {
				return true
			}
			return s.Hub != nil && s.Hub.NodeOf(id) != ""
		}
	}
	acc.register(mux)
	if s.Servers != nil {
		sa := &serversAPI{m: s.Servers, acc: acc, log: s.Log, hub: s.Hub, version: s.Version, upd: s.Updater}
		sa.register(mux)
		if s.Updater != nil {
			sa.registerUpdates(mux)
		}
		if s.Hub != nil {
			sa.registerNodes(mux)
			s.Servers.Peers = netPeers{a: sa}
		}
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 404, map[string]string{"error": "not_found", "message": "No existe."})
	})
	mux.Handle("/", spa())
	return secure(sameOrigin(mux))
}

// spa sirve los archivos de la interfaz. Cualquier ruta que no sea un archivo devuelve index.html,
// porque las rutas (/usuarios, /s/red/archivos…) las resuelve React en el navegador.
func spa() http.Handler {
	root, _ := fs.Sub(dist, "dist")
	files := http.FileServerFS(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p != "" {
			if f, err := root.Open(p); err == nil {
				st, _ := f.Stat()
				f.Close()
				if !st.IsDir() {
					if strings.HasPrefix(p, "assets/") {
						// Los nombres llevan hash: se pueden guardar para siempre.
						w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
					}
					files.ServeHTTP(w, r)
					return
				}
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, root, "index.html")
	})
}

func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}

// Run escucha hasta que ctx se cancele. Con HTTPS automático usa 80 (desafío y redirección) y 443.
func (s *Server) Run(ctx context.Context) error {
	h := s.routes()
	var servers []*http.Server
	errc := make(chan error, 2)

	if s.Cfg.HTTPS == config.HTTPSAuto {
		m := &autocert.Manager{
			Prompt:     autocert.AcceptTOS,
			HostPolicy: autocert.HostWhitelist(s.Cfg.Domain),
			Cache:      autocert.DirCache(s.Cfg.DataDir + "/certs"),
		}
		redirect := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/health" {
				h.ServeHTTP(w, r)
				return
			}
			http.Redirect(w, r, "https://"+s.Cfg.Domain+r.URL.RequestURI(), http.StatusMovedPermanently)
		})
		servers = append(servers,
			&http.Server{Addr: ":80", Handler: m.HTTPHandler(redirect), ReadHeaderTimeout: 10 * time.Second},
			&http.Server{Addr: ":443", Handler: h, TLSConfig: m.TLSConfig(), ReadHeaderTimeout: 10 * time.Second},
		)
		go func() { errc <- servers[0].ListenAndServe() }()
		go func() { errc <- servers[1].ListenAndServeTLS("", "") }()
	} else {
		servers = append(servers, &http.Server{Addr: s.Cfg.Listen, Handler: h, ReadHeaderTimeout: 10 * time.Second})
		go func() { errc <- servers[0].ListenAndServe() }()
	}
	s.Log.Info("panel escuchando", "listen", s.Cfg.Listen, "url", s.Cfg.PublicURL, "https", s.Cfg.HTTPS)

	select {
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, srv := range servers {
			srv.Shutdown(sctx)
		}
		return nil
	}
}
