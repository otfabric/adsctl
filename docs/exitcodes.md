# Exit codes and errors

| Code | Kind | Meaning |
|---|---|---|
| 0 | | Success (`ExitOK`) |
| 1 | `findings` | The command was carried out, the output is the usual one, and it reports a problem (`ExitFindings`). `state --is`: the device has another state. `snapshot diff`: something differs. `snapshot validate`: a variable stops a restore, or the PLC is in a state in which none is possible. `project diff`: something differs. `project validate`: a file stops a restore. No error follows |
| 2 | `usage` | The command line is wrong, or `--yes` or `--insecure-send-password-in-clear` is missing (`ExitUsage`). Nothing was sent |
| 3 | `invalid_input` | A value, an address or the configuration file is wrong (`ExitInvalidInput`) |
| 4 | `transport` | No connection, or it was lost, also when a router says so about its connection to the device (`ExitTransport`) |
| 5 | `timeout` | No answer in time, also when a router or the device says so about a request of its own (ADS errors 0x719 and 0x745, socket error 10060), or fewer samples than `--count` within `--duration` (`ExitTimeout`) |
| 6 | `protocol` | The device answered with an error, or with something that is not valid ADS (`ExitProtocol`) |
| 7 | `partial` | The output is incomplete (`ExitPartial`): `read` got some of the symbols, not all; an item of `sum read` or `sum write`, or a member of `write --members`, failed; the device did not tell the size of every area of `memory`, or everything for `system info`, `realtime status`, `license system`, `axis list` or `axis status`; the device acknowledged a `call`, but its result cannot be shown; a part of the search of `discover` failed; `file find` could not list every directory; `registry export` left something out, or `registry import` stopped before its end; `project backup` could not read every file, or the files changed meanwhile; not everything of `project restore` is written and verified; `realtime reset-latency all` did not reset every core; `snapshot save` could not save every variable, `snapshot inspect` left out values that were too long, or not everything of `snapshot restore` is written and verified; the file changed during `file read`; `watch --fail-on-overflow` lost a sample; or `watch --fail-on-gap` found that samples may be missing |
| 8 | `unsupported` | The device does not have the service, or adsctl does not support the type or size (`ExitUnsupported`) |
| 9 | `permission` | The device denied access, or its router refused the certificate (`ExitPermission`) |
| 10 | `internal` | The output could not be written, or a bug (`ExitInternal`). For a change, look at its [outcome](#did-the-write-happen) |
| 130 | `interrupted` | Ctrl-C or SIGTERM ended the command before it was done (`ExitInterrupted`). For `watch` without `--count`, and `serve`, that is the normal end: 0. A write with `--single-requests` still prints the outcome of each item |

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
| `connection_lost` | `transport` | Often a missing route. `watch --reconnect` goes on after it |
| `device_unreachable` | `transport` | The router says that it has no connection to the device, or lost it: ADS error 0x1B, socket errors 10053 and 10054 |
| `route_missing` | `transport` | `doctor`: the router took the connection and nothing came back for any port |
| `port_refused` | `transport` | [`--local-router`](commands.md#on-the-machine-of-the-router): the router gives no AMS port |
| `other_device` | `protocol` | The device has another AMS NetID than the one in `--target` |
| `no_fingerprint` | `unsupported` | `fingerprint`: the device answered without one |
| `no_restart_counter` | `unsupported` | `system restart`: the device does not count its starts. Nothing was sent |
| `tls_untrusted` | `transport` | [Secure ADS](commands.md#secure-ads): the certificate of the router is not the one that was named. Nothing was sent. With `--mqtt` the same for the certificate of the broker |
| `broker_refused` | `permission` | The MQTT broker does not accept the login or the certificate |
| `tls_no_common_version` | `transport` | Secure ADS: the router refused every version and cipher suite of TLS that adsctl has |
| `login_refused` | `permission` | `route add-with-password`: the device answered the login with ADS error 0x704. The user name or the password is wrong, or the user may not add routes |
| `tls_refused` | `permission` | Secure ADS: the router does not trust the certificate of adsctl, or has no route for it |
| `timeout` | `timeout` | No answer within `--timeout`. With `adsError`: the router or the device says that a request of its own had no answer in time (ADS errors 0x719 and 0x745, socket error 10060) |
| `symbol_not_found` | `protocol` | ADS error 0x710 |
| `method_not_found` | `protocol` | The device does not list this method for the type of the instance. Nothing was called |
| `ads_error` | `protocol` | Any other ADS error; `adsError` has its number |
| `invalid_answer` | `protocol` | |
| `slaves_changed` | `protocol` | `ethercat slaves`: the slaves were not the same before and after the list. Run the command again |
| `no_state` | `protocol` | `state --watch`: the device ended the subscription, so its state is not known |
| `stale_types` | `protocol` | The PLC program changed after adsctl looked up the symbols or read the type table. Nothing was written. Not every device tells about an [online change](commands.md#online-changes) |
| `unsupported` | `unsupported` | ADS error 0x701, or 0x713 for a way to send notifications that the device does not have |
| `unsupported_type` | `unsupported` | |
| `no_handles` | `unsupported` | `sum write`: the device has no handles for symbols (ADS error 0x701 or 0x702). Nothing was written |
| `no_online_change_detection` | `unsupported` | The device does not tell about online changes, and `--require-online-change-detection` was given, or `call` or `snapshot restore` without `--allow-undetected-online-change`. Nothing was written or called |
| `limit` | `unsupported` | Larger or deeper than go-ads allows |
| `result_unavailable` | `partial` | `call`: the device acknowledged the call, and its result cannot be shown. [Do not take it for a call that failed](#did-the-method-run) |
| `skipped` | `partial` | `sum write` and `write --members` with `--single-requests`: the item was not sent, because an earlier one had no answer or its handle became invalid |
| `file_not_found` | `protocol` | `file`: ADS error 0x70C, no such file or directory |
| `file_exists` | `protocol` | `file write`, `file rename`: the file exists, and `--overwrite` was not given |
| `is_directory` | `protocol` | `file`: the path is a directory |
| `file_content` | `protocol` | `file write`, `file append`: the device does not have the content that was sent |
| `file_changed` | `partial` | `file read`: the size or the time of the file changed meanwhile |
| `snapshot_file` | `invalid_input` | `snapshot`: the file is no snapshot, or was damaged or changed |
| `project_file` | `invalid_input` | `project`: the file is no archive, or was damaged or changed |
| `no_match` | `invalid_input` | `snapshot`: a pattern matches no variable. `project`: there is no file with the path of `--exclude` |
| `not_restorable` | `invalid_input` | `snapshot restore`: some variables cannot be restored, and nothing was written. `snapshot validate` shows them. `project restore`: the same for files |
| `snapshot_overlap` | `invalid_input` | `snapshot restore`: two variables share bytes and contradict each other. Nothing was written |
| `snapshot_other_device` | `usage` | `snapshot restore`: `--other-device` is missing |
| `project_other_device` | `usage` | `project restore`: `--other-device` is missing |
| `system_state` | `usage` | `project restore`: TwinCAT is not in Config, does not tell about its starts, or changed meanwhile |
| `plc_state` | `usage` | `snapshot restore`: the PLC is not in Stop, and `--while-running` is missing or does not fit |
| `depth` | `unsupported` | `file find`: a directory was not followed, because it is deeper than `--max-depth` allows. It is the `error` of a directory in the result |
| `stopped` | `unsupported` | `file find`: a directory was not listed, because the search stopped before |
| `path` | `unsupported` | `file find`: a directory was not followed, because a request cannot carry its path |
| `local_file` | `invalid_input` | `file`, `snapshot`, `project`: the local file cannot be read or made |
| `local_file_exists` | `invalid_input` | `file read`, `snapshot save`: the local file exists, and `--overwrite` was not given. `project backup`: the same. `snapshot restore`, `project restore`: the backup file exists |
| `overflow` | `partial` | `watch --fail-on-overflow` lost a sample |
| `gap` | `partial` | `watch --fail-on-gap`: the connection was lost, or the device ended a subscription |
| `invalidated` | `protocol` | The device ended a subscription, as after a download of the PLC program. It is the `reason` of a gap |
| `access_denied` | `permission` | ADS error 0x723 |
| `output` | `internal` | |
| `internal` | `internal` | |
| `interrupted` | `interrupted` | |

## Did the write happen?

A timeout or a lost connection does not prove that nothing was written. Every error of a command that needs `--yes` has an `outcome`, also on a line of its own in text. Only a command line that cannot be parsed has none: nothing was sent then.

| `outcome` | Meaning |
|---|---|
| `not_sent` | The change was not transmitted: `--yes` is missing, a value is wrong, no password was given, there was no connection, or a request before the change failed, such as the one that looks up the symbol |
| `unknown` | The device may have made the change. There was no valid answer, or the router or the device answered that its own request timed out or lost its connection (ADS errors 0x719 and 0x745, and the socket errors 10053, 10054 and 10060). Check before you repeat it |
| `refused` | The device answered with another ADS error. ADS does not promise that a refused request had no effect at all |
| `accepted` | The device answered with success. In an error, something after that failed: the output, or the result of a `call`. Do not repeat it |

A result has the `outcome` `accepted` too. It means that the device accepted the request. For `control` it does not mean that the device reached the state, and for a route it does not prove that the route is there or gone.

In a result of `sum write` each item has an outcome of its own, and so has each member of `write --members`, each variable of `snapshot restore`, and each file of `project restore`. An error of the whole command is about all items: with `unknown`, the device may have written all of them, some or none. When the output failed after items had different outcomes, it is `unknown` too.

### Did the method run?

An error of `call` never has the outcome `refused`. Beckhoff documents what the ADS errors mean, and not that a method did not run.

| `outcome` | `code` | What happened | Before you call again |
|---|---|---|---|
| `not_sent` | any | The method was not called | Correct what the message says |
| `unknown` | `timeout`, `connection_lost`, `interrupted`, `invalid_answer` | The call was sent, and there was no valid answer. The method may have run | Look at the state of the machine |
| `unknown` | `ads_error` | The device answered with an ADS error, whichever it is. The method may have run, wholly or in part | Look at the state of the machine |
| `accepted` | `result_unavailable` | The device acknowledged the call. The PLC program changed, or may have changed, since then, or the result cannot be read or is too long to show | Look at the state of the machine |
| `accepted` | `output` | The device acknowledged the call, and adsctl could not write the result | Look at the state of the machine |

### What happened to the file?

A change of a file takes several requests. An error of `file write`, `file append`, `file rename` and `file delete` has a `file` in its JSON, once adsctl was connected. Its `target` is about the file that you named, or for a rename about both names. Go by that:

| `target` | What is known | `outcome` |
|---|---|---|
| `unchanged` | No request was sent that can change the file, or the device refused it with a code that is published to mean that it was not carried out. You can try again | `not_sent`, or `refused` when an ADS error ended the command |
| `changed` | The file was changed, by this command or at the same time, and not as it should be | `unknown` |
| `unknown` | A request that can change it was sent, and its effect is not known. An ADS error does not prove that nothing happened | `unknown` |

Without `--format json`, the line `file:` on stderr has the same. When the output fails after a successful `file write` or `file append`, the outcome is `accepted` and the error has the whole report: do not repeat the command. `temporary` is the path of a file on the device that may be left. `acknowledged` counts bytes for which the device sent no error, which does not say that they are in the file: TwinCAT is documented to report a success on a full disk.

adsctl never repeats a request by itself.
