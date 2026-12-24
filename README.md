# SimTap

**SimTap records Le Mans Ultimate and Automobilista 2 on the PC where you race, and sends the raw data to a receiver on your network.** One small program, no installer, no account, no internet needed. It only reads the game; it never changes it.

- **What it records:** everything the games publish for other programs: the shared memory (LMU's `LMU_Data` and the rFactor 2 plugin maps; AMS2's `$pcars2$`), LMU's local REST API and its interface websocket (the live standings), the game version and the race results files LMU writes.
- **Where it goes:** a recording on your PC (`Documents\SimTap\recordings`), and, live, to a receiver on your network that speaks the [STP1 format](docs/PROTOCOL.md). SimTap finds the receiver by itself.
- **How:** raw, exactly as the game wrote it. Decoding, units and race logic belong to the receiver, so a decoding bug can be fixed later and old recordings read again.

## What it is for

You race on one PC, and you want the data somewhere else, or later. SimTap is the part in the middle: it collects, and leaves the use of the data to you.

- **Feed your own live tool.** Build a pit wall, a dashboard, an overlay or a race engineer that runs on another computer. SimTap finds it on the network and sends it everything the game publishes, so your tool needs nothing installed in the game.
- **Keep a race to study later.** Record the whole session and go back to it for lap times, tyre wear, fuel, strategy or traffic, with every car on the grid that the game shows.
- **Develop without the game open.** `simtap read --extract` turns a recording into plain files, so you can write and test a decoder on any computer, on real race data, as many times as you like.
- **Compare before and after a game update.** Recordings hold the raw bytes and the game's version, so you can see what changed in the data.

SimTap has no charts, no lap analysis and no advice of its own: it is for people who build those tools, or who use one that reads the [STP1 format](docs/PROTOCOL.md).

## What SimTap will never do

SimTap reads your game and sends the data to a receiver you run. That is all it does. These are promises, and each one links to the test or the rule that keeps it true.

- **Never run inside your game.** SimTap is a separate program. No plugin, no DLL in the game's folder, nothing loaded by the game. A bug in SimTap can never end your race. ([principle 18](docs/PRINCIPLES.md))
- **Never write to your game.** It opens the game's shared memory read-only and only sends `GET` requests to the game's local API. It never edits the game's config or plugin files and never touches your setups. Every write SimTap makes goes through one door that refuses any folder but its own, and a test fails the build if code goes around it. ([principle 1](docs/PRINCIPLES.md), [the test](internal/collect/promises_test.go))
- **Never send anything about you.** No analytics, no heartbeat, no crash upload, no log upload, no account. SimTap never goes to the internet on its own: every connection goes through one door, and a test fails if a recording reaches anything beyond this PC and your local network. The only exception is one you make yourself: if you point `--receiver` or `--forward-udp` at an address outside your network, the race data goes there, unencrypted, and SimTap warns you on screen. ([principle 8](docs/PRINCIPLES.md), [the test](internal/collect/promises_test.go))
- **Never keep your data somewhere else.** Recordings stay on your PC as open files, and the live stream goes only to a receiver on your network, or to the address you set. The file format is documented, so you can read it without us. ([principle 7](docs/PRINCIPLES.md), [protocol](docs/PROTOCOL.md))
- **Never download or run unchecked code.** SimTap downloads nothing and runs no other program. Releases ship with a `SHA256SUMS` file. ([principle 17](docs/PRINCIPLES.md))
- **Never weaken your system.** No installer, no admin rights, no changed permissions, no disabled OS protections.
- **Never ship someone else's code under the wrong licence.** Apache-2.0, built only on the Go standard library: no third-party code, no GPL or AGPL, no copied SDK headers. ([principle 10](docs/PRINCIPLES.md), [provenance](docs/PROVENANCE.md))
- **Never fight your other tools.** One SimTap at a time, never killing another program, never taking a port another tool needs; a game's UDP can be passed on unchanged. ([principles 15 and 19](docs/PRINCIPLES.md))

Want to check? Everything above is in the source. See [TRUST.md](TRUST.md) for how to verify it and what we do not promise yet.

## Quick start (Windows)

1. Download `simtap-<version>-windows-amd64.zip` from the releases and check it (see [TRUST.md](TRUST.md)). Unzip it anywhere.
2. **Automobilista 2 only:** in the game, Options → System → Shared Memory = **Project CARS 2**.
3. Double-click `simtap.exe`. Windows may warn that the program is not signed: "More info" → "Run anyway". The first time, Windows Firewall asks about networks: allow **private networks** only.
4. Start a session in the game. The window shows the game, the receiver and the recording:

   ```
   SimTap 0.1.0
   ✓ Le Mans Ultimate
   ✓ Sending to my-mac (192.168.1.20)
   LMU 36 Hz · network 120 kB/s
   ● Recording 12:34 · 210 MB
   ```

5. Close the window (or press Ctrl+C) when you are done. The recording is saved in `Documents\SimTap\recordings\lmu_<date>` (or `ams2_<date>`).

**No receiver yet?** SimTap records just the same. To receive on another computer with SimTap itself, run `simtap listen` there and start SimTap on the game PC with `--receiver <that computer's address>` (`listen` does not answer the automatic search). To write your own receiver, see [PROTOCOL.md](docs/PROTOCOL.md).

Something not working? Run `simtap doctor` in a terminal: it checks everything in a few seconds and says what to do.

## Commands

| Command | What it does |
|---|---|
| `simtap` | Record and send (the default; a double-click does this) |
| `simtap doctor` | Check that everything is ready |
| `simtap report` | A zip with the logs, the versions and the doctor's lines, for whoever helps you (no recording, home folder hidden, nothing sent) |
| `simtap read FILE` | A summary of a recording (any OS); `--json` for machines; `--extract DIR` writes every frame as a `.bin` file and every REST and websocket answer as `.jsonl` |
| `simtap listen` | Receive on this computer, record and measure the network (loss, jitter, round trip) |
| `simtap dictionary` | Every source and record SimTap writes, as JSON |

Options: `--receiver HOST` sends to a fixed address (and stops broadcasting), `--no-record` sends without saving, `--verbose` shows the log. `simtap --help-all` lists the technical ones.

## How it works

![SimTap: how the data flows](docs/simtap-architecture.svg)

SimTap reads each game's shared memory read-only (a 200 Hz loop that stores a frame only when it changed), polls LMU's local API with `GET` only, listens to LMU's interface websocket and watches the results files. Everything goes through one queue that numbers, delta-encodes and compresses the records, then to the recording on disk and, as UDP datagrams, to the receiver it found on the network. Only two packages may touch the network and the disk, and tests hold them to it. The editable source of the diagram is [docs/simtap-architecture.drawio](docs/simtap-architecture.drawio) (open it in draw.io or diagrams.net).

## Data dictionary

SimTap decodes nothing: it records what each game publishes, as the game wrote it, and a receiver decodes it with the game's own layout. This is the dictionary of **what is recorded**, per game, with the numbers measured on real races (Windows, December 2026). `simtap dictionary` prints the same, as JSON, with every REST route and its rate.

### Le Mans Ultimate

| Id | Record | What it holds | Size | Rate (measured) |
|---|---|---|---|---|
| 1 | `LMU_Data` (shared memory) | The game's own map, as laid out by the SDK header that ships with the game: telemetry of every car (position, speeds, inputs, engine, tyres, brakes), scoring (positions, laps, sectors, pit state), session, flags and weather | 327,680 B map; stored as a delta (≈ 16 KB per frame on average) | ~36–42 Hz while driving; nothing in loading screens |
| 2 | rF2 Telemetry | The rFactor 2 plugin's telemetry map, cut after the last car | 16 B + 1,888 B per car | ~50 Hz (only with the plugin installed) |
| 3 | rF2 Scoring | The plugin's scoring map, cut after the last car | 560 B + 584 B per car | ~5 Hz |
| 4–7 | rF2 Rules, Extended, Weather, PitInfo | The plugin's other maps, whole | the map's size | on change |
| 10 | REST standings | `GET /rest/watch/standings`: the classification with gaps, classes, virtual energy | JSON: status, time, size, body | 1 s; 2 s while driving |
| 11 | REST strategy/usage | Fuel and virtual energy per lap and stint, per driver | JSON | 1 s; 2 s while driving |
| 12 | REST GetGameState | Whether the game is in a session and the driver is in the car (it gates every other route) | JSON | 1 s |
| 13 | REST getPlayerGarageData | The player's whole setup (172 items) | JSON | 1 s; 5 s while driving |
| 14 | REST swagger-schema | The game's catalogue of routes | JSON | once per run |
| 15 | REST extra | 54 more read-only routes, each with its path: car condition and damage, tyres, brakes, pit menu and estimate, hud, session info, weather, incidents, track map, opponents, setup screens… | JSON | 1 s to 30 s, or once per session; while driving only a few at 1–5 s, the rest every 30 s |
| 16 | WS LiveStandings | Each message of the interface websocket: the whole grid with penalties | JSON: gap since the previous message, size, body | ~7 messages/s |
| 33 | SDK_FILE | The official SDK header (name, size, SHA-256: never its content) and the plugin settings file (whole) | JSON | once per run |
| 34 | RESULTS_FILE | The results XML the game writes per session: every lap of every driver, sectors, stops, incidents, penalties | JSON with the file in base64 | once per session |

A race on Windows (1 h 46 min): 265,000 `LMU_Data` frames, none torn, none dropped; 59 REST routes; 43,254 websocket messages; about **3 GB per hour** on disk; SimTap at **10.9% CPU** with the loop at 199.6 Hz.

**Never called** (the reasons are in `simtap dictionary`): the Steam ticket, the account profile and Steam status, the game's command line, chat, replays and their folder, the livery editor, sound and haptics device names, the save file, anything that acts on the game, and routes with parameters.

### Automobilista 2

| Id | Record | What it holds | Size | Rate (measured) |
|---|---|---|---|---|
| 8 | `$pcars2$` (shared memory) | The game's map in the Project CARS 2 layout: telemetry of the player and every participant, timing and laps, session state, weather, tyres and damage | 24,576 B map (the layout uses 20,700 B); stored as a delta (≈ 1.3 KB per frame) | ~40 Hz in a session; it does not change in the menus |

Turn it on in the game: Options → System → Shared Memory = **Project CARS 2**. When a session changes, AMS2 writes the map in two steps: for a frame or two the session is already set while the track name is still empty ([DATA-SOURCES.md](docs/DATA-SOURCES.md)); a receiver should wait for the track name. AMS2's own UDP (port 5606) is not recorded; `--forward-udp 5606=HOST:PORT` passes it on unchanged to other apps. A 41-minute session: 60,851 frames, 9 torn (0.015%: AMS2 has no lock on its map), about **115 MB per hour**, SimTap at **2% CPU**.

### Both games

| Id | Record | What it holds |
|---|---|---|
| 30 | START | SimTap's version, the run id, the arguments (home folder as `~`), the platform, the loop rates, the games, LMU's build and exe version |
| 31 | STATUS | A source changed state: `open`, `live`, `stale` (no new frame for 10 s), `waiting`, `paused`, `dropped` |
| 32 | STATS | SimTap's health every 5 s and at the end: rate and torn frames per map, how many reads found a new frame, REST timings, the loop's rate and lag, records, drops, datagrams, CPU |

Every record carries its source, a sequence number per source, a monotonic time and the wall clock ([PROTOCOL.md](docs/PROTOCOL.md)). Next to each recording, `summary.json` holds the START, the game and the final STATS.

## What a recording contains

A recording holds what the game publishes, **including other players' names and teams** in online races (standings, live timing, results). Treat it like a replay file before you share it. The game's API has a `steamID` field for each driver; in the online race we checked (December 2026) it was always 0, but that is up to the game, not SimTap. It also holds your LMU plugin settings file and the game's version. It never holds your Steam ticket, account, chat, replays folder or hardware names: those API routes are never called ([DATA-SOURCES.md](docs/DATA-SOURCES.md)).

## Tested on

Windows on amd64, on real races in both games. The Windows arm64, Mac and Linux builds are compiled from the same code but have not recorded a real race; on Mac and Linux, SimTap is for `read` and `listen`, since the games' memory exists only on Windows.

## Build

Go 1.24 or newer, nothing else:

```
make test           # go vet and every test, with the race detector
make release        # dist/: the Windows zips, Mac and Linux builds, SHA256SUMS
```

How to contribute, and how every function is documented: [CONTRIBUTING.md](CONTRIBUTING.md). The format: [docs/PROTOCOL.md](docs/PROTOCOL.md). What is read from each game: [docs/DATA-SOURCES.md](docs/DATA-SOURCES.md).

## Licence

Apache-2.0. Copyright (c) 2026 fclesio. See [LICENSE](LICENSE) and [NOTICE](NOTICE).

SimTap is not affiliated with Studio 397, Motorsport Games or Reiza Studios. "Le Mans Ultimate", "Automobilista 2", "rFactor 2" and "Project CARS" are named only to say what SimTap works with.
