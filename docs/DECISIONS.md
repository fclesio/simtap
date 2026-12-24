# Decisions

Why SimTap is the way it is. Each decision says what was chosen, why, and what was measured. SimTap is the public successor of a private collector that recorded real races from November to December 2026; the numbers below come from those recordings.

## 1. Record raw; decode in the receiver

**Chosen:** SimTap sends the bytes the game wrote, and nothing else. Decoding structs, units and race rules live in the receiver.
**Why:** an offset or a unit read wrong at record time ruins the recording forever. Read wrong in the receiver, it is fixed and old recordings are decoded again. It also keeps the logic in one place.

## 2. Never touch the game

**Chosen:** shared memory opened with `OpenFileMappingW` and `FILE_MAP_READ`, existing maps only; `GET` only to the local API on `127.0.0.1`; one subscription message on the interface websocket. Never `OpenProcess`, never a control map, never a plugin, never a file of the game written.
**Why:** a recorder must not be able to change a race, crash the game or look like a cheat. Everything a driver needs to change, SimTap tells them to change.

## 3. Read fast, store on change

**Chosen:** a 200 Hz loop. A rFactor 2 plugin map is stored when its version counter changes; a whole map (`LMU_Data`, `$pcars2$`) when its content changes, read at most 50 times a second.
**Why:** each update of the game is stored once. A fixed sample rate loses or duplicates frames.
**Measured:** LMU publishes `LMU_Data` at about 36 Hz (80% of reads at the 50 Hz cap found a new frame); 565,000 frames with no torn frame; the loop ran at 199.8 Hz. SimTap's first race on Windows (1 h 46 min): `LMU_Data` stored at 41.5 Hz, 265,000 frames, none torn, none dropped, the loop at 199.6 Hz and 10.9% CPU. Reads were scheduled from "now", which stretched the 50 Hz cap to 44 Hz while 94% of reads found a new frame; reads are now scheduled from the previous deadline and reach the cap.

## 4. Two equal copies make a whole frame

**Chosen:** a whole map is copied twice; equal copies are a whole frame. Otherwise up to three tries, then the frame is stored marked TORN for the receiver to keep or drop.
**Why:** without the game's lock a copy can land in the middle of a write. Comparing two copies needs no knowledge of the game's structures.

## 5. Everything the game publishes, cut later with numbers

**Chosen:** every read-only source of each game: LMU's memory, the rF2 plugin maps when present, every read-only route of the LMU REST catalogue, the LiveStandings websocket, the results files; AMS2's memory. A source is cut only after it was measured.
**Why:** what is not recorded cannot be analysed later. The REST, for example, gave the virtual energy, the pit menu and the setup, which memory does not.

## 6. The LMU REST is called gently

**Chosen:**
- outside a session only a few routes run (the rest lock the API);
- a route that does not answer waits longer each time (10 s up to 5 min) instead of being dropped for the session;
- with the driver in the car, only what a receiver reads often runs at 1–5 s, everything else every 30 s, and a route slower than 300 ms waits until the driver leaves the car;
- the vehicle condition route runs only while driving;
- the routes that hold secrets, personal data or act on the game are never called (`simtap dictionary`, `never_called`).

**Why:** the API runs on the game's thread.
**Measured:**
- some routes called in the menus locked the API, and the game crashed seconds later, twice;
- about 16 GETs a second while racing slowed the game, and two routes froze it for about 0.6 s each;
- a route dropped after one slow answer cost the damage data of a whole qualifying and race;
- routes that answer but refuse (a co-op screen outside co-op answers 404, a strategy page 400) were called every 5 s, up to 136 times a session; now they wait longer each time too, and come back at full rate with the first good answer.

## 7. One format for file and network

**Chosen:** the same record (a 40-byte header and the payload) is written to the file and sent over UDP. Over UDP a record is split into datagrams of at most 1200 bytes, with no acknowledgement and no retransmission.
**Why:** recording and sending are the same thing, so `simtap listen` writes the same file a recording would. 1200 bytes avoids IP fragmentation on Wi-Fi; a lost packet is replaced by the next one a few milliseconds later.

## 8. Memory goes as a delta

**Chosen:** a memory frame goes as XOR with the previous frame of the same source, then zlib; a whole key frame at least every second.
**Why:** most of a 325 KB map does not change between frames.
**Measured:** about 5 times smaller on real races; with the fake game, 43 MB of raw frames stored in 0.1 MB. JSON records (REST, websocket) are zlib level 6 too: on real races the websocket came out 15–17% smaller and the REST 12–20% smaller than at level 1, the same format.

## 9. Find the receiver by itself

**Chosen:** a broadcast hello on UDP 5609; the first receiver to answer gets the data. Virtual network adapters (Hyper-V, WSL, VMs, VPNs) are skipped. `--receiver` pins an address and turns the broadcast off.
**Why:** no settings in the normal case. The answer arrives on the socket that sent the hello, so the Windows firewall lets it in.
**Measured:** the first race sent through discovery (Automobilista 2, Wi-Fi) lost 23.5% of its frames, in 40 gaps (one of two minutes): the keep-alive hello was a broadcast, which Wi-Fi neither acknowledges nor resends, so two lost hellos in a row dropped the receiver and stopped the data. Now the keep-alive goes to the receiver itself (unicast), and a silent receiver keeps getting the data while SimTap searches again.
**Trade-off:** anyone on the local network can answer (TRUST.md).

## 10. One profile per game

**Chosen:** each game is a profile (its maps, the map that proves data, its health line, its executables, its hints, its extras). The core only walks the profiles.
**Why:** adding a game means writing a profile, not changing the core.

## 11. One small program, the standard library only

**Chosen:** Go, one executable, no third-party code; Windows calls through `syscall`. The first version was Python with its standard library; the Go version writes the same records (checked on real recordings in both directions) and reads them about 35% faster.
**Why:** nothing to install, nothing to update but one file, no licence to check but Go's, a small attack surface.

## 12. The promises are tests

**Chosen:** every socket goes through `internal/netscope` and every write through `internal/files`; a test runs a recording with both logged and fails on anything outside this PC and the local network, or outside SimTap's folders, and a scan fails on code that goes around them.
**Why:** "never" is easy to write in a README and hard to keep; a test keeps it.

## 13. Not yet

- **Waiting on the game's update event** instead of the 200 Hz loop, for `LMU_Data`: about 80% of reads find nothing new. To be measured (CPU, frames, delay) before it changes.
- **A tray icon, a window, an installer and one-click updates:** 0.2.0.
- **Code signing:** later.
