# Exit codes and errors

| Code | Kind | Meaning |
|---|---|---|
| 0 | | Success (`ExitOK`) |
| 2 | `usage` | The command line is wrong, or `--yes` or `--insecure-send-password-in-clear` is missing (`ExitUsage`). Nothing was sent |
| 3 | `invalid_input` | A value, an address or the configuration file is wrong (`ExitInvalidInput`) |
| 4 | `transport` | No connection, or it was lost (`ExitTransport`) |
| 5 | `timeout` | No answer in time, or fewer samples than `--count` within `--duration` (`ExitTimeout`) |
| 6 | `protocol` | The device answered with an error, or with something that is not valid ADS (`ExitProtocol`) |
| 7 | `partial` | The output is incomplete (`ExitPartial`): `read` got some of the symbols, not all; an item of `sum read` or `sum write` failed; a part of the search of `discover` failed; or `watch --fail-on-overflow` lost a sample |
| 8 | `unsupported` | The device does not have the service, or adsctl does not support the type or size (`ExitUnsupported`) |
| 9 | `permission` | The device denied access (`ExitPermission`) |
| 10 | `internal` | The output could not be written, or a bug (`ExitInternal`). For a change, look at its [outcome](#did-the-write-happen) |
| 130 | `interrupted` | Ctrl-C or SIGTERM ended the command before it was done (`ExitInterrupted`). For `watch` without `--count`, and `serve`, that is the normal end: 0 |

An error is an `error:` line on stderr, and often a `hint:` line with the usual cause ([troubleshooting.md](troubleshooting.md)). With `--format json` it is a document on stdout ([json-output.md](json-output.md#errors)).

After Ctrl-C or SIGTERM, output that nobody reads is given up after a second, with code 10. A second signal ends adsctl at once.

## Error codes

| `code` | Kind | |
|---|---|---|
| `usage` | `usage` | |
| `confirmation_required` | `usage` | `--yes` is missing |
| `password_in_clear` | `usage` | `--insecure-send-password-in-clear` is missing |
| `invalid_value` | `invalid_input` | |
| `network` | `transport` | The connection could not be made |
| `connection_lost` | `transport` | Often a missing route |
| `timeout` | `timeout` | |
| `symbol_not_found` | `protocol` | ADS error 0x710 |
| `ads_error` | `protocol` | Any other ADS error; `adsError` has its number |
| `invalid_answer` | `protocol` | |
| `stale_types` | `protocol` | The PLC program changed after adsctl looked up the symbols or read the type table. Nothing was written. Not every device tells about an [online change](commands.md#online-changes) |
| `unsupported` | `unsupported` | ADS error 0x701 |
| `unsupported_type` | `unsupported` | |
| `no_handles` | `unsupported` | `sum write`: the device has no handles for symbols (ADS error 0x701 or 0x702). Nothing was written |
| `no_online_change_detection` | `unsupported` | `--require-online-change-detection`: the device does not tell about online changes. Nothing was written |
| `limit` | `unsupported` | Larger or deeper than go-ads allows |
| `overflow` | `partial` | `watch --fail-on-overflow` lost a sample |
| `access_denied` | `permission` | ADS error 0x723 |
| `output` | `internal` | |
| `internal` | `internal` | |
| `interrupted` | `interrupted` | |

## Did the write happen?

A timeout or a lost connection does not prove that nothing was written. Every error of `write`, `sum write`, `control`, `route add`, `route remove` and `route add-with-password` has an `outcome`, also on a line of its own in text. Only a command line that cannot be parsed has none: nothing was sent then.

| `outcome` | Meaning |
|---|---|
| `not_sent` | The change was not transmitted: `--yes` is missing, a value is wrong, no password was given, there was no connection, or a request before the change failed, such as the one that looks up the symbol |
| `unknown` | The device may have made the change. There was no valid answer, or the router or the device answered that its own request timed out or lost its connection (ADS errors 0x719 and 0x745, and the socket errors 10053, 10054 and 10060). Check before you repeat it |
| `refused` | The device answered with another ADS error. ADS does not promise that a refused request had no effect at all |
| `accepted` | The device answered with success. In an error: only the output failed. Do not repeat it |

A result has the `outcome` `accepted` too. It means that the device accepted the request. For `control` it does not mean that the device reached the state, and for a route it does not prove that the route is there or gone.

In a result of `sum write` each item has an outcome of its own. An error of `sum write` is about all items: with `unknown`, the device may have written all of them, some or none. When the output failed after items had different outcomes, it is `unknown` too.

adsctl never repeats a request by itself.
