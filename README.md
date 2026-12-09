# UltraConsole

A free, self-hosted panel to run Minecraft servers on Linux: Paper, Purpur, Folia, Spigot, Velocity and BungeeCord, on one machine or several.

## Install

Download the binary for your machine from the [latest release](https://github.com/ultraconsole-org/ultraconsole/releases/latest) and run the installer:

```sh
curl -fLo ultraconsole https://github.com/ultraconsole-org/ultraconsole/releases/latest/download/ultraconsole-linux-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
chmod +x ultraconsole && sudo ./ultraconsole install
```

The installer asks for the owner account, how the panel is reached (IP and port, behind a reverse proxy, or HTTPS with Let's Encrypt) and where the servers live. It runs on amd64 and arm64 with systemd.

To manage another machine from the same panel, open Machines and add it: the panel gives you the command that installs the agent there.

## Updating

The panel checks for a new version every 6 hours. When there is one, Panel settings → Updates shows two commands for the machine's architecture: one downloads the binary from GitHub and the other runs it as the installer.

```sh
curl -fLo uc https://github.com/ultraconsole-org/ultraconsole/releases/download/<tag>/ultraconsole-linux-amd64
chmod +x uc && sudo ./uc install
```

The installer detects the installed version, shows what changed and asks before updating. It backs up the binary, configuration and database, and if the panel does not start with the new version it rolls back on its own. Remote machines are updated the same way, with the commands Machines shows for each one. To go back by hand: `sudo ultraconsole rollback`.

## Releases and verification

Every release is built by GitHub Actions from `master` and published under [Releases](https://github.com/ultraconsole-org/ultraconsole/releases) with:

- `manifest.json`: version, commit, changes and the SHA-256 of each binary.
- `manifest.json.sig`: Ed25519 signature of the manifest. The public key ships inside the binary, and the panel only trusts a manifest with a valid signature.
- GitHub build provenance (SLSA): `gh attestation verify ultraconsole-linux-amd64 --repo ultraconsole-org/ultraconsole`
- govulncheck and Trivy results, with links to the full reports.

To check a binary by hand:

```sh
sha256sum -c SHA256SUMS --ignore-missing
```

## Development

```sh
cd app
make build            # web UI + binary for this machine
make release          # linux-amd64 and linux-arm64 binaries
```

Branches: `develop` takes the work; `master` only changes through pull requests. A release is published when `VERSION` changes on `master`.
