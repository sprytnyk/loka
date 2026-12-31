# Working on Loka

[main.go](main.go) passes the build version, settings opener and device search
function to the CLI. A command opens settings only when it needs them. Tests
can run two controllers with separate settings directories and discovery results
in the same process.

## Where to make a change

| Change | Start here |
| --- | --- |
| Commands, prompts and exit codes | [controller](internal/controller/cli.go) parses arguments and prints results. |
| Desktop API, phone uploads and download URLs | [server](internal/server/routes.go) checks access and translates HTTP requests and replies. |
| Pairing, approvals and offer limits | [service](internal/service/inbox.go) applies the same rules for the terminal and browser. |
| Saved addresses and retries | [targets.go](internal/service/targets.go) selects a device. [peer](internal/peer/client.go) connects to it and checks its certificate. |
| Settings on disk | [repository](internal/repository/identity.go) opens the identity and locks device updates. [trust](internal/trust/devices.go) decides which changes to accept. |
| Transfer progress and file handling | [transfer](internal/transfer/transfer.go) owns each transfer's state. [receive.go](internal/transfer/receive.go) stages the files and [publish.go](internal/transfer/publish.go) picks unused names. |

## Follow an incoming transfer

The HTTP server and the terminal receive loop share one
[session](internal/service/session.go). The session checks an offer and records
it in [Transfers](internal/repository/transfers.go). Counting pending offers
and admitting one happen under the same lock. The registry holds pointers so
the prompt, HTTP requests and upload worker all see the same transfer.

Both interfaces call `Session.Accept` to accept an offer and `Transfer.Decline`
to turn it down. Only the first answer counts. The terminal moves on when
the browser answers. Cancel can still stop an active transfer.

The upload handler moves an accepted transfer to receiving once.
Shutdown blocks new uploads, cancels incoming
transfers and waits for active handlers to clean up their staging directories.
[The shutdown test](internal/server/send_test.go) stops the server during a
stalled upload and checks the destination.

## Check compatibility

When changing [peer messages](internal/peer/messages.go), check the
[browser code](internal/server/index.html) and [protocol](PROTOCOL.md).
[The phone test](internal/server/protocol_test.go) sends JSON independently
of the Go peer client. For storage changes, [the device compatibility
test](internal/repository/devices_test.go) opens an existing device list
and checks what gets written back.

Run `make check` for lint and race tests. The optional `make test-large`
writes over 8 GiB to temporary storage.
