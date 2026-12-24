# Trust

SimTap runs on the PC where you race, next to a game you paid for. This page says what it touches, what it sends, and how you can check it yourself.

## What SimTap touches

| | Reads | Writes |
|---|---|---|
| Game shared memory | yes, read-only (`FILE_MAP_READ`, existing maps only) | never |
| Game local API (`127.0.0.1`) | `GET` only, slower while you are on track | never |
| Game folders | the game version, the official SDK header (name, size and SHA-256 only), the plugin settings file, the race results files | never |
| Your disk | — | only `Documents\SimTap` (recordings, logs) or the folder you choose with `--out` |
| Other programs | the list of running programs, to tell you "the game is open but sends no data" | never; SimTap never opens, changes or stops another process |

## What SimTap sends

| Where | What | When |
|---|---|---|
| Your local network | a short "hello" broadcast to find your receiver | until a receiver answers, and again if it goes silent; never if you set `--receiver` |
| Your receiver | the game data, as recorded | while the game sends data |
| Your other apps | a game's own UDP packets, unchanged | only if you set `--forward-udp` |
| The internet | **nothing** | never on its own; only if you set `--receiver` or `--forward-udp` to an address outside your network |

Recordings include what the game shows, which can contain **other players' names**. Treat a recording like a replay file before sharing it.

## How you can check

- **Read the code.** It is all here, under Apache-2.0, built only on the Go standard library.
- **Run the tests.** `go test -p 1 ./...` (with SimTap closed) runs a recording with fake game data while every network action and every disk write is logged, and fails if any of them leaves this PC and the local network, or SimTap's folders. A scan of the source fails if code opens the network or writes to disk without those two doors, or calls anything that could change another process (`internal/collect/promises_test.go`).
- **Check the download.** Every release has a `SHA256SUMS` file. On Windows: `certutil -hashfile simtap-<version>-windows-amd64.zip SHA256`, and compare.
- **Watch the network.** Any firewall or network monitor will show SimTap talking only to your local network, unless you set an address outside it.
- **Release hygiene.** Releases are built with `-trimpath` and checked for user names and build paths before they are published.

## What we do not promise yet

- **The program is not code-signed yet.** Windows may show a SmartScreen warning. Check the SHA-256 instead.
- **The local stream is not encrypted.** On your home network that is fine. On a public network (hotel, café), set `--receiver <address>` so SimTap does not broadcast, and allow it only on private networks in the Windows firewall.
- **Anyone on your local network can answer the hello** and receive the data. Use `--receiver` to pin the address if you share the network.
- **A receiver outside your local network** (if you set one with `--receiver` or `--forward-udp`) gets the data over the internet, unencrypted. SimTap warns you on screen when that happens; use a private network (a VPN) instead.

## Reporting a problem

See [SECURITY.md](SECURITY.md).
