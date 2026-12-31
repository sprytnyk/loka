# How Loka devices talk

Loka finds devices with UDP multicast and transfers files, directories,
and text over HTTPS. For setup and commands, see the [README](README.md).

## Overview

```mermaid
sequenceDiagram
    participant S as Sending Loka
    participant R as Receiving or sharing Loka
    participant B as Browser

    opt Find a Loka device
        S->>R: Send a UDP multicast query
        R-->>S: Announce itself over UDP multicast
    end

    opt Send from Loka
        S->>R: Connect with TLS 1.3 and exchange device certificates
        S->>R: Offer files or text with a commitment
        R-->>S: Return the transfer ID, secret, and nonce
        S->>R: Reveal the sender nonce
        Note over S,R: Compare pairing codes on the first transfer
        Note over R: Ask for approval. If both devices remember<br/>each other, accept text automatically.
        S->>R: Poll for acceptance, then upload tar or UTF-8 text
        R-->>S: Confirm the transfer is complete
    end

    opt Open a browser link
        opt Link starts with HTTP
            B->>R: Load the check page and continue to HTTPS
        end
        B->>R: Connect over HTTPS
        R-->>B: Present a certificate for the IP address
        alt Receive link #r
            B->>R: Offer files or text with the receive token
            Note over R: Ask for file approval or accept text automatically
            B->>R: Upload once accepted
        else Download link #d or text link #t
            B->>R: Request the download with the link token
            R-->>B: Return a file, ZIP archive, or text
        end
    end
```

## Finding devices

Loka announces itself every 3 seconds to `239.255.45.87` on UDP port `45873`.

```json
{"service": "loka", "id": "DEVICE_ID", "name": "my-laptop", "port": 45873}
```

`name` is the device's hostname and `port` is its TCP port. Loka takes
the address from the UDP packet and stops listing the device after 12
seconds without an announcement. Anyone on the network can send an
announcement.

Loka sends a query to the same group at startup and when the CLI searches.

```json
{"service": "loka", "query": true, "id": "DEVICE_ID", "name": "", "port": 0}
```

Devices answer with an announcement if at least 200 ms has passed since
their last one. Loka repeats the query after 300 ms. The CLI listens
for 1 second.

If a saved address rejects an offer with `404` or `405`, `loka send`
searches again. It tries once at another IP address or port if the
device still matches the saved ID and certificate.

## Connections and certificates

Plain HTTP and HTTPS share TCP port `45873` by default. Loka checks the
first byte for TLS (`0x16`) and closes connections that send nothing for
10 seconds. When the count of connections from other devices exceeds
128, Loka closes the oldest counted connection. Active uploads and
downloads with valid secrets or tokens are exempt until they go idle.

Other devices can use plain HTTP for `GET /` and `GET /loka-ca.crt`.
A plain HTTP `POST /peer/offer` gets `426` on servers that receive
transfers. The desktop `/api/*` routes require a loopback client,
a loopback address or `localhost` in the `Host` header, and `X-Loka-Key`.

Loka stores its certificates under `sprytnyk.dev/Loka` in the user config
directory. The defaults are `~/.config` on Linux,
`~/Library/Application Support` on macOS, and `%AppData%` on Windows.

### Between Loka devices

Loka uses TLS 1.3 and sets the TLS server name to `peer.loka.invalid`.
Each side presents its self-signed certificate from `identity.pem`,
which has the device ID as its common name. Loka checks remembered
IDs against the fingerprints in `devices.json` and refuses a changed
certificate. The sender checks the selected device ID when it has one
and expects the same certificate throughout the transfer.

Compare the pairing codes before accepting a transfer from a new device.
The receiver remembers the sender on acceptance. The sender remembers
the receiver when it sees acceptance.

### Browser HTTPS

Loka uses TLS 1.2 or later and signs a certificate for the IP address
the browser connected to. It creates a new one on the next connection
after a restart or when the current certificate has a day or less left.
The certificate expires 397 days after creation or when the signing
certificate expires, whichever comes first.

Loka keeps the signing certificate and key in `ca.pem`. New signing
certificates last 10 years and cover the DNS name `invalid` and its
subdomains, plus the following IP ranges.

| IPv4 | IPv6 |
| --- | --- |
| `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10`, `169.254.0.0/16`, `127.0.0.0/8` | `fc00::/7`, `fe80::/10`, `::1/128` |

Loka serves the public signing certificate as `loka-ca.crt`. Before
trusting it, compare its SHA-256 fingerprint with the one Loka shows
on the computer. See [Browser links and certificates](README.md#browser-links-and-certificates).

## Sending

After the offer, the sender puts the reply's `secret` in the
`X-Transfer-Secret` header on every request for that transfer. An unknown
transfer ID or a wrong secret gets `404`.

| Request | Body or reply |
| --- | --- |
| `POST /peer/offer` | Send `name`, `items`, `size`, and the Loka `commitment` or browser `token`. The reply includes `id`, `secret`, the receiver's `name`, and a `nonce` for Loka senders. |
| `POST /peer/reveal/{id}` | Loka senders reveal their `nonce`. The reply is `{"ok": true}`. |
| `GET /peer/status/{id}` | Poll every second until `status` is `accepted` or the offer ends. Failed transfers include an `error`. |
| `POST /peer/upload/{id}` | Send the tar stream or UTF-8 text. Success returns `{"status": "complete"}`. File uploads include `speed_mbps`, the average speed in megabits per second. |
| `POST /peer/cancel/{id}` | Cancel the transfer. The reply is `{"ok": true}`. |

The receiver counts offers in `pairing` or `waiting`, text in `accepted`
or `receiving`, and unread text. It limits the total to 16, with 4 places
reserved for remembered devices. Offers over the limit get `503`. The
receiver allows one minute to answer an offer and another minute for the
sender to start the upload after acceptance.

### Files and directories

File offers always need approval. `items` lists up to 100 top-level
names for display, and `size` counts file bytes. The upload is one
uncompressed tar stream of regular files and directories. It ends with two
512-byte blocks of zeros. The sender and receiver stop the transfer after
about a minute without progress.

The receiver unpacks into a temporary `.loka-*` directory inside the
destination. It rejects unsafe paths and checks the byte count against
the offer before moving items into place. It also checks that the archive
ends properly and contains at least as many top-level items as the offer
lists, since empty files and directories add no bytes. Moving the staged
files keeps disk use to one copy. If a name is taken, Loka uses the first free
numbered name, such as `report (1).pdf`. Loka removes the temporary
directory when the upload ends. Interrupted uploads start over with
a new offer.

### Text

Set `"kind": "text"` and leave `items` empty or omit it. Set `size` to
the UTF-8 byte count, from 1 to 1,048,576. The receiver checks the
encoding and byte count and gives the upload one minute to finish.

The receiver automatically accepts text from browsers with the receive
token. A Loka sender that remembers the receiver sends
`"receiver_known": true` with its nonce. The receiver accepts
automatically if it also remembers the sender. Otherwise it shows the
pairing code and asks for approval.

The receiver keeps text in memory until the recipient dismisses it or
`loka receive` prints it. Older versions without text support return
`400` with `Invalid offer`.

## The pairing code

Both devices generate a nonce of 32 random bytes and encode it as 64
lowercase hex digits. The sender's `commitment` is the lowercase hex
SHA-256 of `loka commit`, one zero byte, and the sender's hex nonce.
The receiver rejects a commitment of the wrong length with `400`.

The receiver starts the offer in `pairing` and returns its own nonce.
The sender has 10 seconds to reveal the nonce it committed to. The
receiver recalculates the commitment and returns `400` on a mismatch.
A successful reveal moves the offer to `waiting` for approval, or
straight to `accepted` for text between remembered devices.

Both sides hash these values in order with SHA-256, with one zero byte
between each pair.

1. `loka code`
2. The sender's certificate fingerprint
3. The receiver's certificate fingerprint
4. The sender's hex nonce
5. The receiver's hex nonce

Each fingerprint is the SHA-256 of the certificate's DER bytes, in
lowercase hex. Read the first eight hash bytes as an unsigned big-endian
integer and take the remainder modulo 1,000,000. Display it as six
digits in two groups of three, such as `123 456`.

New devices share 10 pairing tries. Each remembered device has its own
10. An offer spends one try, acceptance returns it, and each used budget
recovers one try every 30 seconds. The receiver returns `429` when a
budget runs out.

## Browser links

Browser links use the root page with a token after `#`.

| Fragment | What the page does over HTTPS |
| --- | --- |
| `#r=TOKEN` | Offers a file or text upload with `token` in the offer. |
| `#d=TOKEN` | Opens `GET /download/{token}` to download files. |
| `#t=TOKEN` | Fetches `GET /download/{token}` and displays the `text/plain; charset=utf-8` response. |

The browser leaves the fragment out of the initial request. An
`http://` link loads a plain page that moves the browser to HTTPS.
Someone who can replace that first page can read the token. Open the
`https://` link directly once the browser trusts Loka's certificate.

Loka creates a new receive token on startup and returns `403` when a
browser's offer is missing the token or has the wrong one. Browser
offers skip pairing and use the browser's IP address as the sender name.
The browser packs files into the tar stream.

Anyone with a download token can use it while the link is active. A
single file supports HTTP range requests for resuming downloads. For a
directory or multiple files, Loka streams an uncompressed ZIP from the
current contents. A download gets `404` if a top-level shared file or
directory has been removed or replaced.

`loka share` serves the page, the certificate, and download links. It
prints a `curl` command with `--pinnedpubkey` to check the browser
certificate's public key. Loka uses that key for every address until
it restarts.
