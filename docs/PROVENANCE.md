# Provenance

Where every fact SimTap uses about the games comes from. SimTap decodes nothing (principle 2), so it needs very few facts, and none of them is copied code.

| Fact | Where it comes from |
|---|---|
| The map names `LMU_Data`, `$pcars2$` and `$rFactor2SMMP_*$` | the names the running games create; visible to any program on the PC |
| Read-only access to existing maps (`OpenFileMappingW`, `FILE_MAP_READ`, `VirtualQuery` for the size) | the Windows API documentation |
| The rF2 version counter (begin at byte 0, end at byte 4) and the vehicle count and size used to cut Telemetry (count at 12, 1888-byte vehicles from 16) and Scoring (count at 116, 584-byte vehicles from 560) | facts of the mapped bytes, checked against real recordings (no frame lost, no torn frame); no header file is copied or included |
| The LMU REST routes and which ones are excluded | the game's own catalogue (`/swagger-schema.json`, served by the game) and measurements of its behaviour |
| The websocket address and the `LiveStandings` subscription message | the game's interface, observed on the local machine |
| The LMU install (Steam registry key, `libraryfolders.vdf`, `appmanifest_2399420.acf`) | Steam's own files on the PC |
| The AMS2 setting (Shared Memory = Project CARS 2) | the game's options menu |

**Game SDKs.** The LMU shared-memory header that ships with the game may not be redistributed: SimTap never copies it, never includes it and never puts its content in a recording (only its name, size and SHA-256, so a receiver knows which version was installed). The AMS2/Project CARS 2 header is not used.

**Third-party code.** None. SimTap is built on the Go standard library only ([THIRD_PARTY_NOTICES.md](../THIRD_PARTY_NOTICES.md)).

**Clean room.** SimTap was written from these facts and from its own specification. Ideas seen in other sim-racing tools were rewritten from the idea; no code of theirs was copied or translated, and no GPL or AGPL code was read into this repository.
