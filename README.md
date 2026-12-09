# UltraConsole

Panel autoalojado y gratuito para administrar servidores de Minecraft en Linux: Paper, Purpur, Folia, Spigot, Velocity y BungeeCord, en una o varias máquinas.

## Instalación

```sh
sudo ./ultraconsole install
```

El instalador pregunta la cuenta del propietario, cómo se accede al panel (IP y puerto, detrás de un proxy o con Let's Encrypt), la carpeta de los servidores y si las versiones nuevas se instalan solas. Funciona en amd64 y arm64 con systemd.

## Actualizar

El panel revisa cada 6 horas si hay una versión nueva. Si la hay, la descarga y la verifica (o lo hace al pulsar "Descargar" en Ajustes del panel → Actualizaciones) y muestra el comando para instalarla:

```sh
sudo ultraconsole verify-update /var/lib/ultraconsole/updates/staged/<versión> && sudo sh -c 'cd /var/backups/ultraconsole/incoming && chmod 700 ultraconsole-linux-amd64 && ./ultraconsole-linux-amd64 install'
```

El UltraConsole instalado vuelve a verificar la versión descargada en una carpeta de root. Después, el binario nuevo detecta la instalación, muestra los cambios y pregunta si actualizar. Respalda binario, configuración y base de datos, y si el panel no arranca con la versión nueva vuelve solo a la anterior. Para volver atrás a mano: `sudo ultraconsole rollback`.

## Versiones y verificación

Cada versión se compila en GitHub Actions desde `master` y se publica en [Releases](https://github.com/ultraconsole-org/ultraconsole/releases) con:

- `manifest.json`: versión, compilación, commit, cambios y SHA-256 de cada binario.
- `manifest.json.sig`: firma Ed25519 del manifiesto. La clave pública va dentro del binario; el panel no instala nada cuya firma o SHA-256 no coincidan.
- Atestación de origen de GitHub (SLSA): `gh attestation verify ultraconsole-linux-amd64 --repo ultraconsole-org/ultraconsole`
- Resultados de govulncheck y Trivy, con enlaces a los informes completos.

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
