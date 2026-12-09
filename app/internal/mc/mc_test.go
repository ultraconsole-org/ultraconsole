package mc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	ordered := []string{"1.8.8", "1.12.2", "1.20.4", "1.20.6", "1.21", "1.21.4", "26.1-rc-1", "26.1", "26.1.1", "26.4-rc-1"}
	for i := 1; i < len(ordered); i++ {
		if CompareVersions(ordered[i-1], ordered[i]) >= 0 {
			t.Errorf("%s debería ir antes que %s", ordered[i-1], ordered[i])
		}
		if CompareVersions(ordered[i], ordered[i-1]) <= 0 {
			t.Errorf("%s debería ir después de %s", ordered[i], ordered[i-1])
		}
	}
	if CompareVersions("1.21.4", "1.21.4") != 0 {
		t.Error("iguales")
	}
}

func TestFamily(t *testing.T) {
	cases := map[string]string{"1.21.4": "1.21", "1.8": "1.8", "26.1.2": "26.1", "26.4-rc-1": "26.4", "nada": ""}
	for in, want := range cases {
		if got := Family(in); got != want {
			t.Errorf("Family(%q) = %q, quería %q", in, got, want)
		}
	}
}

func TestJavaGuess(t *testing.T) {
	cases := map[string]int{"1.8.8": 8, "1.16.5": 8, "1.17.1": 16, "1.18.2": 17, "1.20.4": 17, "1.20.5": 21, "1.21.4": 21, "26.1": 25}
	for in, want := range cases {
		if got := JavaGuess(in); got != want {
			t.Errorf("JavaGuess(%q) = %d, quería %d", in, got, want)
		}
	}
}

func TestPropsKeepsCommentsAndOrder(t *testing.T) {
	src := "#Minecraft server properties\n#fecha\nmotd=Hola\nserver-port=25565\nonline-mode=true\n"
	p := ParseProps(src)
	if v, _ := p.Get("server-port"); v != "25565" {
		t.Fatalf("puerto leído: %q", v)
	}
	p.Set("server-port", "25570")
	p.Set("server-ip", "127.0.0.1")
	out := p.String()
	if !strings.HasPrefix(out, "#Minecraft server properties\n#fecha\nmotd=Hola\nserver-port=25570\n") {
		t.Errorf("se perdió el orden o los comentarios:\n%s", out)
	}
	if !strings.Contains(out, "server-ip=127.0.0.1\n") {
		t.Errorf("falta la clave nueva:\n%s", out)
	}
	if p.Value("falta", "x") != "x" {
		t.Error("valor por defecto")
	}
}

func TestJoinProxyModern(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "server.properties"), []byte("server-port=25565\nonline-mode=true\nmotd=X\n"), 0o640)
	if err := JoinProxy(dir, Backend{Port: 25566, Forwarding: "modern", Secret: "abc123", Version: "1.21.4", Software: Paper}); err != nil {
		t.Fatal(err)
	}
	p, _ := ReadProps(filepath.Join(dir, "server.properties"))
	for k, want := range map[string]string{"server-ip": "127.0.0.1", "server-port": "25566", "online-mode": "false", "motd": "X"} {
		if v, _ := p.Get(k); v != want {
			t.Errorf("%s = %q, quería %q", k, v, want)
		}
	}
	g, err := os.ReadFile(filepath.Join(dir, "config", "paper-global.yml"))
	if err != nil {
		t.Fatal("no se escribió paper-global.yml:", err)
	}
	if !strings.Contains(string(g), "abc123") || !strings.Contains(string(g), "enabled: true") {
		t.Errorf("paper-global.yml sin el secreto:\n%s", g)
	}
}

func TestJoinProxyBungeeGuard(t *testing.T) {
	dir := t.TempDir()
	if err := JoinProxy(dir, Backend{Port: 25567, Forwarding: "bungeeguard", Secret: "tok", Version: "1.12.2", Software: Spigot}); err != nil {
		t.Fatal(err)
	}
	s, _ := os.ReadFile(filepath.Join(dir, "spigot.yml"))
	if !strings.Contains(string(s), "bungeecord: true") {
		t.Errorf("spigot.yml:\n%s", s)
	}
	bg, _ := os.ReadFile(filepath.Join(dir, "plugins", "BungeeGuard", "config.yml"))
	if !strings.Contains(string(bg), `"tok"`) {
		t.Errorf("token de BungeeGuard:\n%s", bg)
	}
}

func TestWriteVelocityKeepsUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	orig := "config-version = \"2.7\"\nbind = \"0.0.0.0:25577\"\nmotd = \"viejo\"\nshow-max-players = 100\nonline-mode = true\nplayer-info-forwarding-mode = \"none\"\nmi-clave = 7\n\n[servers]\nlobby = \"127.0.0.1:30000\"\ntry = [\"lobby\"]\n\n[forced-hosts]\n\n[advanced]\ncompression-threshold = 128\n"
	os.WriteFile(filepath.Join(dir, "velocity.toml"), []byte(orig), 0o640)
	err := WriteVelocity(dir, Network{
		Port: 25565, Online: true, Forwarding: "modern", Secret: "s3cr3t", Motd: "nuevo", ShowMax: 200,
		Servers: []ProxyServer{{Name: "survival", Host: "127.0.0.1", Port: 25566}},
		Try:     []string{"survival"},
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "velocity.toml"))
	out := string(b)
	for _, want := range []string{`bind = "0.0.0.0:25565"`, `player-info-forwarding-mode = "modern"`, "mi-clave = 7", "compression-threshold = 128", `survival = "127.0.0.1:25566"`, `try = ["survival"]`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if strings.Contains(out, "lobby =") {
		t.Errorf("el servidor quitado sigue declarado:\n%s", out)
	}
	sec, _ := os.ReadFile(filepath.Join(dir, "forwarding.secret"))
	if string(sec) != "s3cr3t" {
		t.Errorf("forwarding.secret = %q", sec)
	}
}

func TestDetectServerFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "server.properties"), []byte("server-port=25570\nmax-players=40\nonline-mode=true\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "eula.txt"), []byte("eula=true\n"), 0o640)
	os.WriteFile(filepath.Join(dir, "start.sh"), []byte("#!/bin/sh\njava -Xms2G -Xmx4G -jar server.jar nogui\n"), 0o750)
	os.WriteFile(filepath.Join(dir, "server.jar"), []byte("no es un zip"), 0o640)
	os.MkdirAll(filepath.Join(dir, "world"), 0o750)
	os.WriteFile(filepath.Join(dir, "world", "level.dat"), []byte("x"), 0o640)
	os.MkdirAll(filepath.Join(dir, "plugins"), 0o750)
	os.WriteFile(filepath.Join(dir, "plugins", "ViaVersion-5.2.1.jar"), []byte("x"), 0o640)

	d, err := Detect(dir)
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != "server" || d.Port != 25570 || d.MaxPlayers != 40 || !d.EULA {
		t.Errorf("detectado: kind=%q port=%d max=%d eula=%v", d.Kind, d.Port, d.MaxPlayers, d.EULA)
	}
	if d.Jar != "server.jar" {
		t.Errorf("jar = %q", d.Jar)
	}
	if d.Start == nil || d.Start.RAMMB != 4096 {
		t.Errorf("script de arranque: %+v", d.Start)
	}
	if len(d.Worlds) != 1 || d.Worlds[0].Name != "world" {
		t.Errorf("mundos: %+v", d.Worlds)
	}
}
