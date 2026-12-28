# Architecture

adsctl is a thin layer on [go-ads](https://github.com/otfabric/go-ads). go-ads has the protocol: frames, types, connections, the simulator. adsctl has the command line: flags, text and JSON, exit codes, and the rules for commands that change a device.

## Layout

| Path | Contents |
|---|---|
| `main.go` | Passes the build data to `cmd`, and ends the process with the exit code of `cmd.Execute` |
| `cmd` | Every command, in one package. `root.go` has the root command, the run and the report of an error. `device.go` has the connection flags and the connection. The other files have one group of commands each, such as `route.go`, `file.go`, `snapshot.go` or `ethercat.go`; `serve*.go` is the simulator |
| `cmd/service.go` | What the commands for the services of the system share |
| `internal/errs` | The kinds, error codes and exit codes, and the outcome of a change |
| `internal/output` | Results and records as text or JSON, tables, and the escaping of what comes from a device |
| `internal/buildinfo` | The version |
| `e2e` | Tests of the built binary |
| `interop` | Tests against the reference implementations, with the build tag `interop` |

`cmd` imports `internal/errs`, `internal/output`, `internal/buildinfo` and go-ads. The `internal` packages do not import `cmd`.

## A run

`cmd.Execute` makes a context that ends with Ctrl-C or SIGTERM, and calls `Run`. `Run` makes an `app`, which has the input, the two outputs and the global flags, builds the command tree with `newRoot`, and executes it. Both outputs are wrapped in `output.Bounded`: after the signal, a write that nobody reads fails after one second, so a full pipe cannot keep the process alive. A second signal ends the process at once.

There is no global state: a test makes its own `app` and runs a whole command in the process.

## A command

A command is a function `new...Cmd(a *app) *cobra.Command`, added to the tree in `newRoot` or in the function of its group.

1. It declares its flags. A command that connects has a `target`, whose `flags` method adds the [connection flags](docs/commands.md#flags-of-the-commands-that-connect).
2. It checks its arguments before it connects, so that a wrong command line sends nothing.
3. It calls `a.connect`, which dials within `--timeout` and runs the requests.
4. It writes one result with `a.result`: a text, or with `--format json` a document with the name of the command ([docs/json-output.md](docs/json-output.md)).
5. It returns an error, or nil. It never ends the process and never prints an error itself.

Results go to stdout. Warnings, the log and errors go to stderr. Names, types, comments and strings of a device pass `output.Safe` before they reach a terminal.

The commands for the services of the system are built with two helpers of `cmd/service.go`. `asks` makes a command that reads: it parses, connects, asks, and prints. `changes` makes one that changes something: the same, with `--yes` and an outcome. `partly` collects answers of which a device may refuse some, for the commands that end with exit code 7.

## Commands that change a device

Every one of them has the flag `--yes`. The rule is the same in all:

1. The arguments are parsed, and `confirmed` refuses the command without `--yes`. Nothing was sent then.
2. The command runs inside `change`, which gets a flag `sent`. The command sets it just before the request that changes the device.
3. An error before `sent` gets the outcome `not_sent`.
4. An error after it goes through `errs.Changed`: `refused` when the device answered with an ADS error, and `unknown` when there was no valid answer, or the error says that the device's own request timed out or lost its connection.
5. A success is written with `a.accepted`. When that write fails, the error has the outcome `accepted`, so nobody repeats a change that was made.

`call` uses `errs.Called` in place of `errs.Changed`: no answer proves that a method did not run, so it never says `refused`. A command with several items, such as `sum write` or `snapshot restore`, gives each item an outcome of its own and ends with exit code 7 when not all were accepted.

adsctl never repeats a request that changes a device. The meaning of each outcome for the user is in [docs/exitcodes.md](docs/exitcodes.md#did-the-write-happen).

## Long-running commands

`watch`, `state --watch`, `log watch`, `axis watch` and `serve` run until something ends them. They write one record on each line with `a.record`, not one result.

| What ends it | Exit code |
|---|---|
| `--count` is reached, or `--duration` ends without `--count` | 0 |
| Ctrl-C or SIGTERM, without `--count` | 0 |
| `--duration` ends before `--count` is reached | 5 |
| Ctrl-C or SIGTERM before `--count` is reached | 130 |
| The connection is lost | 4, unless `watch --reconnect` goes on |
| `watch --fail-on-overflow` or `--fail-on-gap` | 7 |

The signal cancels the context of the command. The command then ends its subscriptions and returns; `watch` prints its summary first. `watch --reconnect` connects again with a growing wait and prints a gap record for each time that samples may be missing. `serve` closes its router and waits until that is done.

## Goroutines

go-ads starts the goroutines of a connection, and ends them when the connection is closed. adsctl starts these itself:

| Where | What it does | When it ends |
|---|---|---|
| `serve` | Takes connections (`router.Serve`), answers searches (`--discovery`), keeps the place at the broker (`--mqtt`) and prints the events of the broker | Before `serve` returns: it closes each of them and waits |
| `watch` | One for each subscription, which waits for its end | When the subscription is removed, which `watch` does before it returns |
| `output.Bounded` | One for each write to stdout or stderr | With the write |
| `route add-with-password`, `route add-secure` | Reads the password from the terminal or from stdin | With the read |

Two of them can end only with the process, because Go cannot interrupt what they wait for:

- The write of `output.Bounded` that nobody reads. After a signal and one second, `Bounded` gives the write up and reports `ErrBlocked`. The goroutine stays in the write, and starts no other.
- The read of a password that a signal interrupted. The command returns, and the goroutine stays in the read.

Both happen at most once in a process, just before it ends. Everything else is gone when `Run` returns. `TestGoroutinesEnd` and `TestMain` of `cmd`, and `TestBoundedGoroutines` of `internal/output`, check that.

## Errors and exit codes

A command returns any error. `Run` turns it into the exit code:

- `errs.ErrPartial`: the result is written and some items failed, 7. `errs.ErrStopped` is the same after a signal, 130.
- `errs.ErrFindings`: the result is written and it reports a problem, such as another state or a difference, 1.
- Anything else goes through `errs.Classify`, which gives it a kind, a stable code, and for an ADS error the number and a hint. The kind selects the exit code.
- An error of the command line that cobra found is `usage`, 2.

The error is printed once: as `error:`, `outcome:`, `file:` and `hint:` lines on stderr, or with `--format json` as one document on stdout. The table of kinds, codes and exit codes is [docs/exitcodes.md](docs/exitcodes.md), and docsync compares it with `internal/errs`.
