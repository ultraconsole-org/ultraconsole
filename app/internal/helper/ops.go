package helper

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"ultraconsole/internal/mc"
)

func (s *Server) list(path string) ([]mc.Entry, error) {
	p, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	ents, err := mc.List(p)
	if err != nil {
		return nil, err
	}
	out := ents[:0]
	for _, e := range ents {
		if _, err := cleanPath(e.Path); err == nil {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Server) detect(path string) (*mc.Detected, error) {
	p, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	d, err := mc.Detect(p)
	if err != nil {
		return nil, err
	}
	if procs := mc.FindProcesses(p); len(procs) > 0 {
		d.Running = &procs[0]
	}
	return d, nil
}

// ownedByPanel: el destino tiene que estar dentro de una carpeta del usuario del panel.
func (s *Server) ownedByPanel(dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return userErr("No existe %s.", dir)
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !ok || !st.IsDir() || int(sys.Uid) != s.uid {
		return userErr("%s no es una carpeta de UltraConsole.", dir)
	}
	return nil
}

// backup empaqueta la carpeta en dest (un .tar.gz nuevo dentro de una carpeta del panel).
func (s *Server) backup(ctx context.Context, path, dest string) (map[string]int64, error) {
	p, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(dest, ".tar.gz") || !filepath.IsAbs(dest) {
		return nil, userErr("Destino de respaldo no válido.")
	}
	if err := s.ownedByPanel(filepath.Dir(dest)); err != nil {
		return nil, err
	}
	size, err := TarGz(ctx, p, dest)
	if err != nil {
		os.Remove(dest)
		return nil, err
	}
	os.Chown(dest, s.uid, s.gid)
	return map[string]int64{"size": size}, nil
}

// TarGz comprime src en dest y devuelve el tamaño del archivo. Lo usa también el panel para sus propias carpetas.
func TarGz(ctx context.Context, src, dest string) (int64, error) {
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return 0, err
	}
	gz, _ := gzip.NewWriterLevel(f, gzip.BestSpeed)
	tw := tar.NewWriter(gz)
	base := filepath.Base(src)
	err = filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info, err := e.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(src, p)
		name := filepath.ToSlash(filepath.Join(base, rel))
		link := ""
		if info.Mode()&fs.ModeSymlink != 0 {
			link, _ = os.Readlink(p)
		} else if !info.Mode().IsRegular() && !info.IsDir() {
			return nil
		}
		h, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return nil
		}
		h.Name = name
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			in, err := os.Open(p)
			if err != nil {
				return nil
			}
			_, err = io.CopyN(tw, in, h.Size)
			in.Close()
			if err != nil && !errors.Is(err, io.EOF) {
				return err
			}
		}
		return nil
	})
	if cerr := tw.Close(); err == nil {
		err = cerr
	}
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, err
	}
	st, err := os.Stat(dest)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// stop detiene el Java que corre en esa carpeta. Si lo mantiene vivo un servicio de systemd, se detiene
// y se desactiva ese servicio (si no, lo volvería a encender). Primero SIGTERM, que en Minecraft guarda el mundo.
func (s *Server) stop(ctx context.Context, path string) (map[string]any, error) {
	p, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	procs := mc.FindProcesses(p)
	if len(procs) == 0 {
		return map[string]any{"stopped": 0}, nil
	}
	var units []string
	for _, pr := range procs {
		if pr.Unit != "" {
			units = append(units, pr.Unit)
		}
	}
	for _, u := range units {
		exec.CommandContext(ctx, "systemctl", "disable", u).Run()
		exec.CommandContext(ctx, "systemctl", "stop", "--no-block", u).Run()
	}
	for _, pr := range procs {
		syscall.Kill(pr.PID, syscall.SIGTERM)
	}
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		if len(mc.FindProcesses(p)) == 0 {
			return map[string]any{"stopped": len(procs), "units": units}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	for _, pr := range mc.FindProcesses(p) {
		syscall.Kill(pr.PID, syscall.SIGKILL)
	}
	time.Sleep(time.Second)
	return map[string]any{"stopped": len(procs), "units": units, "killed": true}, nil
}

// adopt pasa la carpeta de un servidor a UltraConsole: la mueve a dest (dentro de la carpeta de servidores
// del panel), la deja con dueño el usuario del panel y pone en la ruta vieja un enlace a la nueva, así lo que
// apuntaba a la ruta de antes (scripts, copias de seguridad) la sigue encontrando.
func (s *Server) adopt(ctx context.Context, path, dest string) (map[string]string, error) {
	p, err := cleanPath(path)
	if err != nil {
		return nil, err
	}
	if isHome(p) {
		return nil, userErr("%s es una carpeta personal o del sistema: elige la carpeta del servidor que está dentro.", p)
	}
	d, err := mc.Detect(p)
	if err != nil {
		return nil, err
	}
	if d.Kind == "" {
		return nil, userErr("%s no parece la carpeta de un servidor de Minecraft.", p)
	}
	if len(mc.FindProcesses(p)) > 0 {
		return nil, userErr("El servidor de %s sigue encendido.", p)
	}
	if !filepath.IsAbs(dest) || filepath.Clean(dest) != dest {
		return nil, userErr("Destino no válido.")
	}
	if err := s.ownedByPanel(filepath.Dir(dest)); err != nil {
		return nil, err
	}
	if _, err := os.Lstat(dest); err == nil {
		return nil, userErr("Ya existe %s.", dest)
	}
	if err := os.Rename(p, dest); err != nil {
		var le *os.LinkError
		if !errors.As(err, &le) || !errors.Is(le.Err, syscall.EXDEV) {
			return nil, err
		}
		// Otro disco: se copia y, solo si la copia terminó bien, se borra el original.
		if err := copyTree(ctx, p, dest); err != nil {
			os.RemoveAll(dest)
			return nil, fmt.Errorf("copiar a %s: %w", dest, err)
		}
		if err := os.RemoveAll(p); err != nil {
			return nil, fmt.Errorf("se copió a %s pero no se pudo quitar %s: %w", dest, p, err)
		}
	}
	if err := chownTree(dest, s.uid, s.gid); err != nil {
		return nil, err
	}
	os.Chmod(dest, 0o750)
	if err := os.Symlink(dest, p); err != nil {
		s.Log.Warn("no se pudo dejar el enlace", "path", p, "err", err)
	}
	return map[string]string{"dir": dest}, nil
}

func chownTree(root string, uid, gid int) error {
	return filepath.WalkDir(root, func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(p, uid, gid)
	})
}

func copyTree(ctx context.Context, src, dst string) error {
	return filepath.WalkDir(src, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := e.Info()
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case info.Mode()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, target)
		case info.Mode().IsRegular():
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
			return os.Chtimes(target, info.ModTime(), info.ModTime())
		}
		return nil
	})
}

// installGit instala git con el gestor de paquetes de la distribución (lo necesita BuildTools).
func installGit(ctx context.Context) error {
	if _, err := exec.LookPath("git"); err == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	type pm struct {
		bin  string
		args [][]string
	}
	for _, m := range []pm{
		{"apt-get", [][]string{{"update", "-q"}, {"install", "-y", "-q", "git"}}},
		{"dnf", [][]string{{"install", "-y", "-q", "git"}}},
		{"yum", [][]string{{"install", "-y", "-q", "git"}}},
		{"zypper", [][]string{{"--non-interactive", "install", "git"}}},
		{"pacman", [][]string{{"-S", "--noconfirm", "--needed", "git"}}},
		{"apk", [][]string{{"add", "git"}}},
	} {
		if _, err := exec.LookPath(m.bin); err != nil {
			continue
		}
		for _, a := range m.args {
			cmd := exec.CommandContext(ctx, m.bin, a...)
			cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
			if out, err := cmd.CombinedOutput(); err != nil {
				return fmt.Errorf("%s %s: %s", m.bin, strings.Join(a, " "), lastLines(string(out), 3))
			}
		}
		return nil
	}
	return userErr("No se encontró un gestor de paquetes para instalar git. Instálalo a mano y vuelve a intentar.")
}

func lastLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > n {
		l = l[len(l)-n:]
	}
	return strings.Join(l, " · ")
}
