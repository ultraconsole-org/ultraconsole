# UltraConsole

Panel autoalojado y gratuito para administrar servidores de Minecraft en Linux: Paper, Purpur, Folia, Spigot, Velocity y BungeeCord, en una o varias máquinas.

## Instalación

```sh
sudo ./ultraconsole install
```

El instalador pregunta la cuenta del propietario, cómo se accede al panel (IP y puerto, detrás de un proxy o con Let's Encrypt), la carpeta de los servidores y si las versiones nuevas se instalan solas. Funciona en amd64 y arm64 con systemd.

## Versiones y verificación

Cada versión se compila en GitHub Actions desde `master` y se publica en [Releases](https://github.com/ultraconsole-org/ultraconsole/releases) con:

- `manifest.json`: versión, compilación, commit, cambios y SHA-256 de cada binario.
- `manifest.json.sig`: firma Ed25519 del manifiesto. La clave pública va dentro del binario; el panel no instala nada cuya firma o SHA-256 no coincidan.
- Atestación de origen de GitHub (SLSA): `gh attestation verify ultraconsole-linux-amd64 --repo ultraconsole-org/ultraconsole`
- Resultados de VirusTotal, govulncheck y Trivy, con enlaces a los informes completos.

Para comprobar un binario a mano:

```sh
sha256sum -c SHA256SUMS
```

## Desarrollo

```sh
cd app
make build            # interfaz + binario de esta máquina
make release          # binarios linux-amd64 y linux-arm64
```

Ramas: `develop` recibe el trabajo; `master` solo cambia por pull request y cada cambio publica una versión.
