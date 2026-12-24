# STP1: the SimTap record format

The same records go to the recording file (`capture.simtap`) and over UDP to the receiver. This is everything a receiver needs; [`internal/record`](../internal/record/record.go) is the reference implementation and `simtap read` the reference reader.

## The record

A 40-byte header, little-endian, then the payload:

| Offset | Size | Field | |
|---|---|---|---|
| 0 | 4 | magic | `STP1` (`LDE1`, its earlier name, is the same layout; readers accept both) |
| 4 | 1 | version | 2 (version 1 had no delta flag; readers accept 1 and 2) |
| 5 | 1 | source | the source id, below |
| 6 | 1 | flags | below |
| 7 | 1 | reserved | 0 |
| 8 | 4 | run_id | random per run of SimTap |
| 12 | 4 | seq | per source, from 0, wraps at 2³² |
| 16 | 8 | t_mono_ns | monotonic time since the run started |
| 24 | 8 | t_wall_ns | wall clock (Unix ns) |
| 32 | 2 | frag_index | 0 in a file |
| 34 | 2 | frag_count | 1 in a file |
| 36 | 4 | total_len | payload length (of the whole record) |

**In a file** each record is whole (fragment 0 of 1), one after another. A record cut at the end (a crash) is ignored by readers.

**Over UDP** a record larger than 1160 bytes is split into fragments: datagrams of at most 1200 bytes, each with the same header (only `frag_index` changes) and its slice of the payload. A receiver joins them by `(run_id, source, seq)` and drops a record still incomplete after one second.

## Flags

| Bit | Name | Meaning |
|---|---|---|
| 0x01 | ZLIB | the payload is zlib-compressed |
| 0x02 | TORN | the frame changed while it was copied (two copies disagreed three times); keep or drop |
| 0x04 | UNVERIFIED | reserved |
| 0x08 | JSON | the payload is a JSON object |
| 0x10 | DELTA | the payload is XOR with the previous frame of the same run and source (`seq − 1`), same length |

**Delta frames.** Memory maps (sources 1–8) go as a delta when possible: a whole *key frame* at least every second, on the first frame, when the size changes, or when the previous frame was dropped; otherwise `frame XOR previous`, then zlib. To decode, keep the last decoded frame per `(run_id, source)`: when a delta's base is missing (lost datagram), skip frames until the next key frame (at most one second).

## Sources

| Id | Name | Payload |
|---|---|---|
| 1 | LMU_Data | LMU's own shared memory, whole, raw |
| 2–7 | rF2 Telemetry, Scoring, Rules, Extended, Weather, PitInfo | the rFactor 2 plugin maps, raw; Telemetry and Scoring cut at the number of cars |
| 8 | AMS2 $pcars2$ | AMS2's shared memory, whole, raw |
| 10–14 | REST standings, strategy/usage, GetGameState, getPlayerGarageData, swagger-schema | JSON: `{"status", "ms", "bytes", "body", "error"?, "path"}`; `status` null when the API did not answer |
| 15 | REST extra | the same JSON for every other GET; the path is in the record |
| 16 | WS LiveStandings | JSON: `{"gap_ms", "bytes", "body"}`, one websocket message |
| 30 | START | JSON: SimTap's version, the run id, arguments (home folder as `~`), platform, rates, the games, the LMU build |
| 31 | STATUS | JSON: a source changed state (`open`, `live`, `stale`, `waiting`, `paused`, `dropped`) |
| 32 | STATS | JSON: SimTap's health every 5 s and at the end |
| 33 | SDK_FILE | JSON: `{"name", "size", "sha256", "b64"?}`; the game's SDK header is listed without content |
| 34 | RESULTS_FILE | JSON: `{"name", "size", "mtime_ns", "b64"}`, a results XML the game wrote |

`simtap dictionary` prints this table, with the REST paths and their rates, as JSON.

## Discovery

SimTap broadcasts a hello to UDP **5609** every 2 s until a receiver answers, then every 5 s:

```json
{"simtap": "hello", "version": "0.1.0", "run_id": 123456789}
```

A receiver answers the sender (unicast, to the port the hello came from):

```json
{"receiver": "my-receiver 1.0", "name": "my-mac", "port": 5607, "status": "Spa · GT3 · Practice"}
```

The first receiver to answer gets the records at `port` (default **5607**). From then on the hello goes to that receiver only (unicast), every 5 s. With no answer for 10 s SimTap searches again, but keeps sending the records to the last receiver: a lost hello must never stop the data. `--receiver HOST[:PORT]` skips discovery.

## Ping

A receiver may measure the round trip: it sends 12 bytes, `STPP` and an 8-byte nonce, to the address the records come from; SimTap answers `STPQ` and the same nonce (`LDEP`/`LDEQ` are answered too).
