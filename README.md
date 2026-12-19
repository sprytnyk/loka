# Loka

[![Latest release](https://img.shields.io/github/v/release/sprytnyk/loka?label=release)](https://github.com/sprytnyk/loka/releases/latest)
[![Platforms: Linux, Windows, and macOS](https://img.shields.io/badge/platform-Linux%2C_Windows%2C_macOS-blue)](#install)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
![Made in Ukraine](https://img.shields.io/badge/made_in-Ukraine-ffd700.svg?labelColor=0057b7)
[![Linux test coverage](https://codecov.io/gh/sprytnyk/loka/branch/main/graph/badge.svg)](https://codecov.io/gh/sprytnyk/loka)
![AI-assisted](https://img.shields.io/badge/AI-assisted-orange)

Share files, directories, and text on your local network. Use a browser or CLI
for encrypted transfers. Loka runs as a single executable on Linux, Windows,
and macOS. On a phone, just open a Loka link in your browser.

<picture>
  <source media="(prefers-reduced-motion: reduce) and (prefers-color-scheme: dark)" srcset="docs/loka.png">
  <source media="(prefers-reduced-motion: reduce)" srcset="docs/loka-light.png">
  <source media="(prefers-color-scheme: dark)" srcset="docs/demo.gif">
  <img src="docs/demo-light.gif" alt="Sending files to a nearby device in Loka">
</picture>

## Install

Download the archive for your computer from
[Releases](https://github.com/sprytnyk/loka/releases) and unpack it.
On Windows, double-click `loka.exe`. On Linux or macOS, run `./loka` from
the unpacked directory. To run `loka` from any directory, put the
executable in a directory on your `PATH`.

> [!NOTE]
> If macOS blocks Loka because it doesn't recognise the developer, run
> `xattr -d com.apple.quarantine loka` once from the unpacked directory.

If you have Go, you can install Loka with
`go install github.com/sprytnyk/loka@latest`.

Run `loka -h` to list terminal commands. Add `-h` after a command to see its
options, for example `loka send -h`.

Run `loka me` to see this computer's name, two-word ID and local addresses.
`loka receive` (or `loka r`) shows the same name and ID while it waits for
transfers. Two devices can share an ID like `red-fox`, so check the pairing
code the first time you send.

## Send and receive

Run `loka` on both computers. It opens in your browser.

1. Choose files or a directory, drop them on the page, or enter a path.
2. Select the receiving device. If it doesn't show up, enter its address and
   port.
3. On the receiving computer, choose an existing directory and accept within
   a minute. On the first transfer, check that both computers show the same
   pairing code before you accept.

If the connection drops during a transfer, send the files again.

> [!TIP]
> If the computers can't see each other, the Wi-Fi network may block
> connections between devices. On Windows, allow Loka through the firewall when
> asked.

## From a phone

On the computer, select **Receive from a phone**. Scan the QR code for the
phone's network or open the link in its browser. If you restart Loka, use the
new link or QR code.

Choose files or a directory and send them. The computer asks you to accept.
On iPhone and iPad, choose files because their browsers can't select directories.
To send text, switch to **Text** and paste it. See [Text](#text).

## Download links

Add what you want to share and select **Create link**. Send the link or select
**QR code** for the recipient to scan. Anyone with the link can open it while
you're sharing. Select **Stop sharing** to close the link.

## Text

In **Items to share**, select **Text** and type or paste a message. Choose a
device to send it or select **Create link**. The recipient can select **Copy**
in their browser. Run `loka receive` to read incoming text in the terminal.

## Browser links and certificates

An `http://` link loads an unencrypted page before switching to HTTPS.
Someone who can change traffic on the network could replace that page and
steal the link.

Open the `https://` version of a phone or download link directly. To make
the QR code open that version, turn on **The phone has Loka's certificate**
in the QR code window.

To let the browser verify the computer, open the phone link and select
**Install certificate**. Before trusting it, compare the SHA-256 fingerprint
in the phone's settings with the one under **?** on the computer's Loka page.
`loka receive` and `loka share` also print it.

You can open an `https://` link without installing the certificate if the
browser lets you continue past its warning. The connection is encrypted and
the browser can't verify which computer answered.

See [PROTOCOL.md](PROTOCOL.md) for how transfers, pairing, and encryption work.

## How Loka compares

| Tool | What you run on a computer | Browser on another device | Where it works | File encryption |
| --- | --- | --- | --- | --- |
| **[Loka](https://github.com/sprytnyk/loka/releases/latest)** | One file with a built-in web page and terminal commands | Send and receive in a browser on the same network. You accept each upload to the computer. | Finds other Loka devices on the same network. Works without internet access. | End-to-end encrypted |
| [croc](https://github.com/schollz/croc) | One terminal program | Use a code to send or receive on the [croc website](https://getcroc.com/). | Local terminal transfers work without internet access. The website and some internet transfers use a remote server to forward files. | End-to-end encrypted |
| [st](https://github.com/chyok/st) | One terminal program | Send and receive in a browser on the same network. st saves uploads automatically. | Finds other st devices on the same network. Works without internet access. | Plain HTTP |
| [LocalSend](https://localsend.org/) | Desktop app or separate terminal tool | Send and receive in a browser on the same network. LocalSend also has a separate [web app](https://github.com/localsend/web). | Desktop and phone apps work on the same network without internet access. By default, the web app uses a remote server to connect devices. | Encrypts app transfers by default |
| [Flashbyte](https://github.com/iamsami101/Flashbyte) | Desktop app | Flashbyte app on both devices | Local network. Works offline. | Supports TLS |
| [Upgopher](https://wanetty.github.io/upgopher/) | One file with a built-in web page | Upload and download from the shared directory. | Connect to the computer on your local network. You can also set up access over the internet. | Optional HTTPS and browser file encryption |
| [Dropwire](https://muhamadjawdatsalemalakoum.github.io/dropwire/) | Desktop app | Dropwire app on both devices | Finds devices on the same network and can send over the internet. A public server forwards files when a direct connection fails. | End-to-end encrypted |
| [PeerPayload Connect](https://github.com/Aditya-Karn234/PeerPayload) | Windows or Linux app | Connect app on both devices. It also has an Android app. | Works on the same network or over the internet. A server helps devices connect. If they can't connect directly, a server forwards the files. | End-to-end encrypted |

## Development

Run `make check` to lint and test the code. The lint check needs
[golangci-lint](https://golangci-lint.run/docs/welcome/install/) v2. Run
`make format` to format the code. `make test-large` sends a file over 8 GiB
and needs at least that much free disk space.

`make build` puts the executable for your computer in `dist/loka`.
`make release` checks that the build for your computer runs and puts the
release archives in `dist/`.
`make clean` removes the executable, release archives, and checksums directly
in `dist/`.

`make screens` generates the English and Ukrainian screenshots in both
themes. It needs Node.js and Chromium.
`make gif` also records the README demos and needs ffmpeg.
