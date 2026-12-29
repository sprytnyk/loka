<p align="center">
  <img src="docs/assets/icon.svg" width="80" height="80" alt="">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/wordmark-dark.svg">
    <img src="docs/wordmark.svg" height="80" alt="Loka">
  </picture>
</p>

<h1 align="center">Encrypted local file sharing</h1>

<p align="center">
  <a href="https://github.com/sprytnyk/loka/releases/latest"><img src="https://img.shields.io/github/v/release/sprytnyk/loka?label=release&amp;color=007ec6" alt="Latest release"></a>
  <a href="#install"><img src="https://img.shields.io/badge/platforms-Linux_%7C_macOS_%7C_Windows-6a737d" alt="Platforms: Linux, macOS, Windows"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-6a737d" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/AI-assisted-8250df" alt="AI-assisted">
  <img src="https://img.shields.io/badge/made_in-Ukraine-ffd700.svg?labelColor=0057b7" alt="Made in Ukraine">
  <br>
  <a href="https://github.com/sprytnyk/loka/actions/workflows/go.yml"><img src="https://img.shields.io/github/actions/workflow/status/sprytnyk/loka/go.yml?branch=main&amp;label=CI" alt="CI status"></a>
  <a href="https://github.com/sprytnyk/loka/actions/workflows/release.yml"><img src="https://img.shields.io/github/actions/workflow/status/sprytnyk/loka/release.yml?event=push&amp;label=release%20builds" alt="Release build status"></a>
  <a href="https://codecov.io/gh/sprytnyk/loka"><img src="https://codecov.io/gh/sprytnyk/loka/branch/main/graph/badge.svg" alt="Linux test coverage"></a>
</p>

Share files, directories and text on your local network. Transfers between
computers are encrypted. Loka works offline on Linux, Windows and macOS.
On a phone, all you need is a browser.

[Install](#install) · [Terminal](#terminal) ·
[FAQ](https://sprytnyk.github.io/loka/#faq) ·
[Compare tools](https://sprytnyk.github.io/loka/#compare)

<picture>
  <source media="(prefers-reduced-motion: reduce) and (prefers-color-scheme: dark)" srcset="docs/loka.png">
  <source media="(prefers-reduced-motion: reduce)" srcset="docs/loka-light.png">
  <source media="(prefers-color-scheme: dark)" srcset="docs/demo.gif">
  <img src="docs/demo-light.gif" alt="Sending files to a nearby device in Loka">
</picture>

## Install

[Download Loka](https://github.com/sprytnyk/loka/releases/latest) and unpack
the archive. Double-click `loka.exe` on Windows or run `./loka` on Linux or
macOS. Loka opens in your browser.

With Go, run `go install github.com/sprytnyk/loka@latest`.

<details>
<summary>Verify a download</summary>

Put `SHA256SUMS` and `SHA256SUMS.asc` from the same release alongside the
archive. With the signing key in your GnuPG keyring, run this command
from that directory using GNU `sha256sum`.

```sh
gpg --verify SHA256SUMS.asc SHA256SUMS && sha256sum --ignore-missing -c SHA256SUMS
```

</details>

## Send and receive

1. Open Loka on both computers.
2. Drop files or a directory onto the page, or select **Text** and paste a
   message. Choose the receiving device.
3. Before accepting the first transfer, check that both computers show the
   same pairing code. Two devices can share a two-word ID.
4. For files, choose a destination directory on the receiving computer and
   accept within a minute.

If the device is missing, enter its address and port. Some guest Wi-Fi
networks block connections between devices.

### From a phone

Select **Receive from a phone** on the computer. Scan the QR code, then
choose files or paste text on your phone. Accept files on the computer.
Text arrives automatically. Scan again after restarting Loka.

### Download links

Choose files, a directory or text and select **Create link**. Anyone with
the link can open it until you select **Stop sharing** or quit Loka.

## Terminal

| Command | What it does |
| --- | --- |
| `loka me` | Show this computer's name, two-word ID and local addresses. |
| `loka r` or `loka receive` | Show the name and ID, then wait for transfers. |
| `loka s report.pdf` | Choose a device and send the file. |
| `loka share report.pdf` | Print a download link. |

Run `loka -h` for all commands or `loka send -h` for send options.

## Browser links and certificates

Transfers between computers running Loka are encrypted. For phone and
download links, open `https://` directly. An `http://` link first loads a
page that someone on the network could replace to steal the link.

To let your phone verify the computer, open the phone link and select
**Install certificate**. Before trusting it, compare the SHA-256 fingerprint
in your phone's settings with the one under **?** on the computer.
`loka receive` and `loka share` also print it.

After installing the certificate, select **The phone has Loka's certificate**
in the QR code window to open HTTPS directly.

## Development

`make build` writes `dist/loka`. Run `make check` for lint and race tests
with [golangci-lint v2](https://golangci-lint.run/docs/welcome/install/).
See the [Makefile](Makefile) for other commands and [PROTOCOL.md](PROTOCOL.md)
for discovery, pairing and encryption.
