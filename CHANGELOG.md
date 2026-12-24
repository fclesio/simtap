# Changelog

## 0.1.0 (2026-12-24)

The first public version: a rewrite in Go of a private collector that has recorded real races since November 2026, writing the same records (checked on real recordings, in both directions).

- Records Le Mans Ultimate (`LMU_Data`, the rFactor 2 plugin maps, the local REST, the LiveStandings websocket, the results files) and Automobilista 2 (`$pcars2$`), raw, on change.
- Sends live to a receiver on the local network, found by itself, or pinned with `--receiver`.
- The STP1 format (the earlier LDE1 under its own name; both are read) and `.simtap` recordings.
- `simtap doctor`, `report`, `read` (with `--extract`), `listen` and `dictionary`.
- One program, no installer, no dependencies, no internet needed; the promises are tests.
- Tested on real races on Windows amd64. The Windows arm64, Mac and Linux builds have not recorded a real race.
- Not code-signed yet: Windows may warn at the first start. Check the download with `SHA256SUMS`.
