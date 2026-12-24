# Exit codes and errors

| Code | Kind | Meaning |
|---|---|---|
| 0 | | Success (`ExitOK`) |
| 2 | `usage` | The command line is wrong, or `--yes` is missing (`ExitUsage`). Nothing was sent |
| 3 | `invalid_input` | A value, an address or the configuration file is wrong (`ExitInvalidInput`) |
| 4 | `transport` | No connection, or it was lost (`ExitTransport`) |
| 5 | `timeout` | No answer in time, or fewer samples than `--count` within `--duration` (`ExitTimeout`) |
| 6 | `protocol` | The device answered with an error, or with something that is not valid ADS (`ExitProtocol`) |
| 7 | | `read` got some of the symbols, not all (`ExitPartial`). The output has both |
| 8 | `unsupported` | The device does not have the service, or adsctl does not support the type or size (`ExitUnsupported`) |
| 9 | `permission` | The device denied access (`ExitPermission`) |
| 10 | `internal` | The output could not be written, or a bug (`ExitInternal`) |
| 130 | `interrupted` | Ctrl-C or SIGTERM ended the command before it was done (`ExitInterrupted`). For `watch` without `--count`, and `serve`, that is the normal end: 0 |

An error is an `error:` line on stderr, and often a `hint:` line with the usual cause ([troubleshooting.md](troubleshooting.md)). With `--format json` it is a document on stdout ([json-output.md](json-output.md#errors)).

## Error codes

| `code` | Kind | |
|---|---|---|
| `usage` | `usage` | |
| `confirmation_required` | `usage` | `--yes` is missing |
| `invalid_value` | `invalid_input` | |
| `network` | `transport` | The connection could not be made |
| `connection_lost` | `transport` | Often a missing route |
| `timeout` | `timeout` | |
| `symbol_not_found` | `protocol` | ADS error 0x710 |
| `ads_error` | `protocol` | Any other ADS error; `adsError` has its number |
| `invalid_answer` | `protocol` | |
| `unsupported` | `unsupported` | ADS error 0x701 |
| `unsupported_type` | `unsupported` | |
| `limit` | `unsupported` | Larger than go-ads allows |
| `access_denied` | `permission` | ADS error 0x723 |
| `output` | `internal` | |
| `internal` | `internal` | |
| `interrupted` | `interrupted` | |

## Did the write happen?

A timeout or a lost connection does not prove that nothing was written. The error of a request has an `outcome`:

| `outcome` | Meaning |
|---|---|
| `not_sent` | The device did not get the request. Nothing changed |
| `unknown` | The request was sent, or partly, and there is no valid answer. The device may have carried it out: read the value before you repeat the write |
| `refused` | The device answered with an error |

In text, the message has `outcome unknown` or `not sent`. adsctl never repeats a request by itself.
