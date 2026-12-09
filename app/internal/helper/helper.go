// Package helper es el ayudante con permisos de root. Corre aparte del panel, solo cuando el panel lo llama
// (systemd lo arranca al abrirse el socket y se cierra solo al quedarse sin trabajo), y sabe hacer pocas cosas:
// explorar y leer carpetas de servidores, respaldarlas, detener un servidor que corre fuera del panel,
// pasar una carpeta al usuario del panel e instalar git. Solo acepta llamadas del usuario del panel o de root.
package helper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"ultraconsole/internal/install"
)

const Socket = "/run/ultraconsole/helper.sock"

// Request es una llamada al ayudante.
type Request struct {
	Op   string `json:"op"`
	Path string `json:"path,omitempty"`
	Dest string `json:"dest,omitempty"`
	By   string `json:"by,omitempty"` // quién lo pidió en el panel, para el registro
	// HTTPS del panel: auto (Let's Encrypt) o proxy, y el dominio.
	Mode   string `json:"mode,omitempty"`
	Domain string `json:"domain,omitempty"`
}

type Response struct {
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// UserError es un fallo que se puede mostrar tal cual en el panel.
type UserError struct{ Msg string }

func (e *UserError) Error() string { return e.Msg }

func userErr(f string, a ...any) error { return &UserError{fmt.Sprintf(f, a...)} }

/* ---------- Servidor (root) ---------- */

type Server struct {
	// Usuario del panel: el único (además de root) que puede llamar.
	User string
	Log  *slog.Logger

	uid, gid int
	mu       sync.Mutex
	last     time.Time
	busy     int
}

// Serve atiende el socket. Con activación por socket de systemd usa el que le pasan; si no, crea path.
// Termina tras `idle` sin llamadas.
func (s *Server) Serve(ctx context.Context, path string, idle time.Duration) error {
	u, err := user.Lookup(s.User)
	if err != nil {
		return fmt.Errorf("no existe el usuario %s", s.User)
	}
	s.uid, _ = strconv.Atoi(u.Uid)
	s.gid, _ = strconv.Atoi(u.Gid)

	l, err := activated()
	if err != nil {
		return err
	}
	if l == nil {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.Remove(path)
		ul, err := net.Listen("unix", path)
		if err != nil {
			return err
		}
		os.Chown(path, 0, s.gid)
		os.Chmod(path, 0o660)
		l = ul
	}
	defer l.Close()
	s.last = time.Now()

	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				l.Close()
				return
			case <-t.C:
				s.mu.Lock()
				quiet := s.busy == 0 && time.Since(s.last) > idle
				s.mu.Unlock()
				if idle > 0 && quiet {
					l.Close()
					return
				}
			}
		}
	}()
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		go s.handle(ctx, c.(*net.UnixConn))
	}
}

// activated devuelve el socket que pasó systemd (LISTEN_FDS), o nil.
func activated() (net.Listener, error) {
	if os.Getenv("LISTEN_PID") != strconv.Itoa(os.Getpid()) {
		return nil, nil
	}
	if n, _ := strconv.Atoi(os.Getenv("LISTEN_FDS")); n < 1 {
		return nil, nil
	}
	f := os.NewFile(3, "helper.sock")
	return net.FileListener(f)
}

func peerUID(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return -1, err
	}
	uid := -1
	var cerr error
	raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		if err != nil {
			cerr = err
			return
		}
		uid = int(cred.Uid)
	})
	return uid, cerr
}

func (s *Server) handle(ctx context.Context, c *net.UnixConn) {
	defer c.Close()
	uid, err := peerUID(c)
	if err != nil || (uid != 0 && uid != s.uid) {
		s.Log.Warn("llamada rechazada", "uid", uid)
		return
	}
	s.mu.Lock()
	s.busy++
	s.last = time.Now()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.busy--
		s.last = time.Now()
		s.mu.Unlock()
	}()

	var req Request
	if err := json.NewDecoder(io.LimitReader(c, 64<<10)).Decode(&req); err != nil {
		return
	}
	data, err := s.dispatch(ctx, req)
	res := Response{OK: err == nil}
	if err != nil {
		var ue *UserError
		if errors.As(err, &ue) {
			res.Error = ue.Msg
		} else {
			res.Error = "El ayudante no pudo completar la operación: " + err.Error()
		}
		s.Log.Warn("operación fallida", "op", req.Op, "path", req.Path, "by", req.By, "err", err)
	} else if req.Op != "ping" && req.Op != "list" && req.Op != "detect" {
		s.Log.Info("operación", "op", req.Op, "path", req.Path, "dest", req.Dest, "by", req.By)
	}
	if data != nil {
		res.Data, _ = json.Marshal(data)
	}
	w := bufio.NewWriter(c)
	json.NewEncoder(w).Encode(res)
	w.Flush()
}

func (s *Server) dispatch(ctx context.Context, r Request) (any, error) {
	switch r.Op {
	case "ping":
		return map[string]bool{"ok": true}, nil
	case "list":
		return s.list(r.Path)
	case "detect":
		return s.detect(r.Path)
	case "backup":
		return s.backup(ctx, r.Path, r.Dest)
	case "stop":
		return s.stop(ctx, r.Path)
	case "adopt":
		return s.adopt(ctx, r.Path, r.Dest)
	case "git":
		return nil, installGit(ctx)
	case "https":
		return s.https(r)
	case "upgrade", "rollback":
		return s.upgrade(ctx, r)
	}
	return nil, userErr("Operación desconocida.")
}

/* ---------- Cliente (panel) ---------- */

// Client habla con el ayudante desde el panel.
type Client struct{ Path string }

// Available dice si el ayudante está instalado y responde.
func (c *Client) Available(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return c.Call(ctx, Request{Op: "ping"}, nil) == nil
}

var ErrUnavailable = &UserError{"El ayudante de UltraConsole no está instalado o no responde. Se instala con: sudo ultraconsole update"}

func (c *Client) Call(ctx context.Context, req Request, out any) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", c.Path)
	if err != nil {
		return ErrUnavailable
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		conn.SetDeadline(dl)
	}
	stop := context.AfterFunc(ctx, func() { conn.SetDeadline(time.Now()) })
	defer stop()
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return ErrUnavailable
	}
	var res Response
	if err := json.NewDecoder(conn).Decode(&res); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return ErrUnavailable
	}
	if !res.OK {
		return &UserError{res.Error}
	}
	if out != nil && len(res.Data) > 0 {
		return json.Unmarshal(res.Data, out)
	}
	return nil
}

/* ---------- Rutas permitidas ---------- */

var denied = []string{"/proc", "/sys", "/dev", "/etc", "/boot", "/root", "/run", "/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/snap", "/var/lib", "/var/log", "/var/cache", "/var/spool", "/lost+found"}

// cleanPath resuelve enlaces y rechaza las carpetas del sistema.
func cleanPath(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", userErr("La ruta tiene que ser absoluta.")
	}
	real, err := filepath.EvalSymlinks(filepath.Clean(p))
	if err != nil {
		if os.IsNotExist(err) {
			return "", userErr("No existe %s.", p)
		}
		return "", err
	}
	for _, d := range denied {
		if real == d || strings.HasPrefix(real, d+"/") {
			return "", userErr("UltraConsole no abre carpetas del sistema (%s).", d)
		}
	}
	return real, nil
}

// isHome dice si la carpeta es el home de algún usuario: esas nunca se mueven.
func isHome(p string) bool {
	b, err := os.ReadFile("/etc/passwd")
	if err != nil {
		return true
	}
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(l, ":")
		if len(f) > 5 && filepath.Clean(f[5]) == p {
			return true
		}
	}
	return p == "/" || p == "/home" || p == "/srv" || p == "/opt" || p == "/var" || p == "/mnt" || p == "/media" || p == "/tmp"
}

// https cambia cómo llega el HTTPS al panel. La comprobación es inmediata (el error vuelve al panel); el
// cambio sigue en segundo plano, porque reinicia el panel que hizo la llamada.
func (s *Server) https(r Request) (any, error) {
	old, next, err := install.PrepareHTTPS(r.Mode, r.Domain)
	if err != nil {
		if install.IsUserError(err) {
			return nil, userErr("%s", err.Error())
		}
		return nil, err
	}
	s.mu.Lock()
	s.busy++ // que el ayudante no se cierre por inactividad a mitad del cambio
	s.mu.Unlock()
	go func() {
		defer func() {
			s.mu.Lock()
			s.busy--
			s.last = time.Now()
			s.mu.Unlock()
		}()
		time.Sleep(1500 * time.Millisecond) // que la respuesta llegue antes de reiniciar el panel
		install.RunHTTPS(old, next, r.By)
	}()
	return map[string]string{"url": next.PublicURL}, nil
}
