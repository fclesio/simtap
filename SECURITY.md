# Security

## Reporting

Please report a security problem privately, through GitHub's "Report a vulnerability" (Security → Advisories) on this repository. Do not open a public issue for it. You will get an answer, and a fix in a release, before anything is made public.

## What SimTap does, for a security review

- **Reads only.** Shared memory is opened read-only and only if it already exists; the game's local API gets `GET` requests on `127.0.0.1` only; the websocket gets one subscription message. SimTap never opens the game's process and never writes to the game's folders.
- **Writes only its own folders** (`Documents\SimTap`, or `--out`). One package (`internal/files`) is the only way to write, and refuses any other folder.
- **Never the internet on its own.** One package (`internal/netscope`) is the only way to the network; it logs every destination for the tests. The game API client refuses any host but this PC, any method but `GET`, and any proxy.
- **Trusts the local network.** Discovery is a broadcast: anyone on the LAN can answer the hello and receive the data, and the stream is not encrypted. `--receiver` pins the address and turns the broadcast off. A `--receiver` or `--forward-udp` address outside the local network is allowed (it may be a VPN address) with a warning on screen; a host given by name is looked up by the system's resolver.
- **Runs no other program and downloads nothing.** The list of running programs is read through a process snapshot, without opening any process.
- **No dependencies.** Only the Go standard library.

See [TRUST.md](TRUST.md) for the promises and how to check them.
