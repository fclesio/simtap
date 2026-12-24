# Principles

How SimTap is built: what it always does, what it never does. Any change is judged against these; a change that breaks one changes the principle first, in the open, or does not go in.

1. **Never touch the game.** Read only: memory maps opened with `FILE_MAP_READ`, HTTP `GET` to `127.0.0.1`, the local websocket subscription. Never write to the game's folders or its config files, never install plugins, never open the game's process, never use a control channel. If the game needs a setting changed, tell the driver what to change.
2. **Capture raw, decide later.** Bytes go out as the game wrote them; decoding, units and race logic live in the receiver. A decoding bug is fixed later and old recordings are decoded again; a conversion done at record time ruins the recording forever.
3. **Capture everything, cut with numbers.** All read-only sources of each game, all cars. Something is cut only after it has been measured (cost, repetition, game impact).
4. **Record on change, not on a clock.** Read fast, store a frame only when the source changed. A fixed sample rate both loses and duplicates frames, and tempts you to interpolate, which invents data.
5. **Absent is not zero.** A value the game does not give is missing, never written as 0. A 0 the game does give stays 0.
6. **One record, one time.** Each record carries its own source and timestamp. Sources that update at different rates are never paired by position in a list.
7. **The data belongs to the driver.** It stays on their PC and goes only to the receiver they run on their own network, or to an address they set themselves. No account, no cloud, no upload unless the driver does it.
8. **No telemetry about the user.** No analytics, no heartbeat, no crash upload, no log upload. Personal data (e-mail, PC name, user paths) never leaves the machine.
9. **Never the game's online side.** No online backend, no credentials, no tokens, no Steam ticket. The local REST stays light while the driver is on track.
10. **Clean licences.** Permissive dependencies only (today: none, only the Go standard library); no GPL, AGPL or unlicensed code, and no copied SDK headers. Ideas from other projects are rewritten from the idea, never translated from their code.
11. **Small and fast.** One small program, starting at once, with low CPU while the game runs. Size and CPU are measured and compared with the previous release.
12. **Plain words, each with a next step.** Every state and error is a sentence a driver understands, and says what to do: "AMS2: turn on Shared Memory in Options → System". No codes, no stack traces in the normal view.
13. **No settings in the normal case.** It finds the game and the receiver by itself. Options exist for the unusual case only.
14. **Heal and explain.** A failed start, a missing source or a busy file is detected, explained and retried by itself; nothing is silently lost.
15. **One at a time, politely.** Only one SimTap runs on a machine. A second one says so and exits; it never kills the other.
16. **Spec first, then code.** The documents say what SimTap does; reality that differs changes the documents first.
17. **Verify what comes in, clean what goes out.** Nothing is downloaded or run from an unknown source. Releases carry no build paths, user names or debug symbols, and ship with SHA-256 sums.
18. **Outside the game's process.** SimTap is a separate program. Nothing of ours runs inside the game, so a bug of ours can never end a race.
19. **Live next to the driver's other tools.** Never take a port or a file another tool needs; a game's UDP can be passed on unchanged to where it went before.
