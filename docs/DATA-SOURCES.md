# Data sources

Everything SimTap reads, per game. The machine-readable version is `simtap dictionary`; the table of the code is [`internal/sources`](../internal/sources/sources.go).

## Le Mans Ultimate

**Shared memory** (read-only, existing maps only):
- `LMU_Data`: the game's own map, whole (about 325 KB). Read at most 50 times a second (`--native-hz`), stored only when it changed; two equal copies in a row make a whole frame.
- The rFactor 2 plugin maps (`$rFactor2SMMP_Telemetry$`, `_Scoring$`, `_Rules$`, `_Extended$`, `_Weather$`, `_PitInfo$`), if the plugin is installed: read at 200 Hz through their version counter, stored on change; Telemetry and Scoring cut at the number of cars. SimTap never installs the plugin.

**Local REST API** (`http://127.0.0.1:6397`, `GET` only, `--no-rest` turns it off): every read-only route of the game's own catalogue, at 1 to 30 s or once per session. While the driver is on track the API runs on the game's thread, so only a few routes are called (2–5 s) and the rest wait; a route slower than 300 ms while driving waits for the driver to leave the car. Routes outside a session are not called (they can lock the API). The full list with rates is in `simtap dictionary`.

**Never called**, on purpose: the Steam authentication ticket, the account profile, the Steam status, the game's command line, chat, the replays folder and files, livery editor, sound and haptics device names, the UI referrer, the save file, anything that acts on the game (VR recentre, joining a server, control assignment), routes with parameters, and a route known to freeze the game. The reasons are in `simtap dictionary` under `never_called`.

**Interface websocket** (`ws://127.0.0.1:6398/websocket/ui`, `--no-ws` turns it off): one subscription to the `LiveStandings` topic, the whole grid with penalties. The only message SimTap sends is that subscription (and the pongs and close the protocol requires).

**Files** (read only): the game version (Steam build and exe version), the official SDK header manifest (name, size, SHA-256; never the content), the plugin settings file (`CustomPluginVariables.JSON`, copied into the recording), and each race results XML the game writes during the run.

## Automobilista 2

**Shared memory:** `$pcars2$`, whole (24,576 B), like `LMU_Data`. It exists only with Options → System → Shared Memory = **Project CARS 2**. It changes about 40 times a second in a session and not at all in the menus.

**How AMS2 writes it when a session changes** (seen on real recordings, December 2026): leaving a session, the game zeroes the game, session and race states and clears only the **first character** of the track name (`VeloCitta` becomes `\0eloCitta`); starting the next one, it sets the session state a frame or two **before** it writes the track name back. SimTap records those frames as they are (they are not torn: the game wrote them that way). A receiver should not take a session's track and type from its first frame: wait until the track name is there. SimTap does not read AMS2's UDP; `--forward-udp` can pass it on unchanged to other apps.

## Both games

While one game is sending data, or while only the other game's program runs (its menus, where its memory stands still), the extras of the other (LMU's REST and websocket) pause, so nothing knocks on a closed game. The recording folder is named after the game that sent the most data.
