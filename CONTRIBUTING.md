# Contributing

Thank you for helping. A change is welcome when it keeps SimTap's [principles](docs/PRINCIPLES.md) and its [promises](TRUST.md). Contributions are under the project's licence (Apache-2.0, section 5); there is nothing else to sign.

## Before you open a pull request

```
make test           # go vet (Mac/Linux and Windows) and every test, with the race detector
```

All of it must pass. Three tests guard the rules below and fail the build when one is broken:

- `internal/collect/promises_test.go`: nothing leaves this PC and the local network, nothing is written outside SimTap's folders, and nothing in the source goes around the two doors (`internal/netscope`, `internal/files`) or calls what could change another process.
- `internal/doccheck`: every function is documented as below.
- `internal/record`, `internal/output`: the format reads back exactly what was written.

## Rules

- **Go standard library only.** No third-party module (principle 10). Windows calls go through `syscall`.
- **Read only.** Never write to the game, never open its process, `GET` only to its local API (principle 1).
- **Network through `internal/netscope`, disk through `internal/files`.** Nothing else opens a socket or writes a file.
- **English everywhere**: code, comments, messages, documents, commits.
- **Plain words for the driver.** Every message on screen says what happened and what to do (principle 12).
- **The format is a contract.** A change to records goes into [docs/PROTOCOL.md](docs/PROTOCOL.md) in the same pull request, and old recordings stay readable.

## How functions are documented

Every function, exported or not, in code and in tests, has a GoDoc comment in this order (`internal/doccheck` checks it):

1. **Summary**: starts with the function's name and says what it does.
2. **Details**: how it behaves: important logic, assumptions, edge cases.
3. **Parameters**: name, type and purpose of each (when it has any).
4. **Returns**: every returned value and when an error comes back (when it returns anything).
5. **Side effects**: files, network, goroutines, global state (when there are any).
6. **Example**: a short use, where it helps.

```go
// Probe sends one hello and waits for the first answer.
//
// doctor uses it to say whether a receiver is reachable, and collect to check
// that a pinned receiver answers.
//
// Parameters:
//   - timeout (time.Duration): how long to wait.
//   - target (*net.UDPAddr): one address to ask, or nil to broadcast.
//
// Returns:
//   - *Found: the receiver that answered, or nil.
//
// Side effects: sends hellos on the network for up to timeout.
//
// Example:
//
//	if f := discovery.Probe(3*time.Second, nil); f != nil {
//		fmt.Println("receiver on", f.Name)
//	}
func Probe(timeout time.Duration, target *net.UDPAddr) *Found {
```

`go doc ./internal/discovery Probe` shows it as a reader will see it.

## Adding a game

A game is a profile in [`internal/games`](internal/games/games.go) plus its maps in [`internal/sources`](internal/sources/sources.go): the core (the memory loop, the format, sending, discovery, the health line, the hints, the folder name) only walks the profiles. Record the new facts and where they come from in [docs/PROVENANCE.md](docs/PROVENANCE.md).
