package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"

	"ultraconsole/internal/account"
)

const maxBody = 64 << 10

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if v != nil {
		json.NewEncoder(w).Encode(v)
	}
}

// writeError responde con el mensaje si es un error pensado para el usuario; si no, lo registra y da uno genérico.
func writeError(w http.ResponseWriter, log *slog.Logger, err error) {
	var e *account.Error
	if errors.As(err, &e) {
		if e.RetryAfter > 0 {
			w.Header().Set("Retry-After", fmt.Sprint(int(math.Ceil(e.RetryAfter.Seconds()))))
		}
		writeJSON(w, e.Status, map[string]string{"error": e.Code, "message": e.Message})
		return
	}
	log.Error("error interno", "err", err)
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal", "message": "Algo falló en el servidor. Revisa el registro del panel."})
}

func decode(r *http.Request, v any) error { return decodeN(r, v, maxBody) }

// decodeN es decode con otro límite (guardar un archivo desde el editor).
func decodeN(r *http.Request, v any, limit int64) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, limit))
	if err := dec.Decode(v); err != nil {
		return &account.Error{Status: http.StatusBadRequest, Code: "bad_json", Message: "La petición no es válida."}
	}
	return nil
}

// isFilesUpload reconoce /api/servers/{id}/files/upload y /datapacks/upload: el archivo va tal cual en el cuerpo.
func isFilesUpload(p string) bool {
	parts := strings.Split(p, "/")
	return len(parts) == 6 && parts[1] == "api" && parts[2] == "servers" && parts[3] != "" && (parts[4] == "files" || parts[4] == "datapacks") && parts[5] == "upload"
}

// sameOrigin bloquea peticiones que cambian algo y vienen de otro sitio (CSRF).
// Además exige JSON: un formulario HTML de otra página no puede enviar ese tipo sin permiso del navegador.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		if o := r.Header.Get("Origin"); o != "" {
			u, err := url.Parse(o)
			if err != nil || u.Host != r.Host {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin", "message": "Origen no permitido."})
				return
			}
		}
		if r.URL.Path == "/api/uploads" || isFilesUpload(r.URL.Path) {
			// Archivos: van tal cual en el cuerpo. El navegador siempre manda Origin en un POST con fetch.
			if r.Header.Get("Origin") == "" {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "origin", "message": "Origen no permitido."})
				return
			}
			next.ServeHTTP(w, r)
			return
		}
		if r.ContentLength != 0 {
			if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "content_type", "message": "Se esperaba JSON."})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// clientOf obtiene la IP real. Solo se cree a X-Forwarded-For cuando el panel está detrás de un proxy,
// porque si no cualquiera podría inventarse la IP y saltarse los límites de intentos.
func clientOf(r *http.Request, behindProxy bool) account.Client {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	if behindProxy {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			ip = strings.TrimSpace(strings.Split(xff, ",")[0])
		} else if xr := r.Header.Get("X-Real-IP"); xr != "" {
			ip = strings.TrimSpace(xr)
		}
	}
	ua := r.UserAgent()
	if len(ua) > 300 {
		ua = ua[:300]
	}
	return account.Client{IP: ip, Agent: ua}
}
