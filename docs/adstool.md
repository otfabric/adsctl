# adsctl and adstool

A comparison with [adstool](https://github.com/Beckhoff/ADS/tree/86429369ae9ab01c51ab12c551fb72a7a7caa398/AdsTool), the command-line program that Beckhoff has with AdsLib: version 113.0.39-1, commit 86429369 of 20 December 2026, which was the newest on 28 December 2026. It was made from the source of adstool. "Same" means that both send a request for the same thing. The output is not the same text, and neither are the flags.

adsctl asks for `--yes` before every change, never repeats a request, and has `--format json` everywhere.

## Commands

| adstool | adsctl | |
|---|---|---|
| `addroute` | `route add-with-password` | Same. The password comes from a prompt or stdin, and not from an argument |
| `dc-diag activate`, `deactivate`, `clear` | `ethercat clocks start`, `stop`, `clear` | Same |
| `dc-diag print` | `ethercat clocks` | Same |
| `ecat list-masters` | `ethercat masters` | Same, with other I/O devices too |
| `ecat list-slaves` | `ethercat slaves` | Same, with the identity of each slave |
| `file read` | `file read` | Same. adsctl fails when the file changed meanwhile |
| `file write` | `file write` | adsctl replaces a file only with `--overwrite`, and reads it back |
| `file write --append` | `file append` | Same |
| `file delete` | `file delete` | Same |
| `file rename [--overwrite]` | `file rename [--overwrite]` | Same |
| `file find [--maxdepth]` | `file find [--max-depth]` | Same. adsctl also has a limit of entries, and says what is missing |
| `fingerprint` | `discover --format json` with an address | **In part**: `fingerprint` in the JSON, from the same answer of the device. The text output does not have it |
| `license onlineinfo` | `license list` | Same |
| `license platformid`, `systemid`, `volumeno` | `license system` | Same, all three together |
| `netid` | `discover` with an address | Same |
| `pciscan` | `router pci` | Same |
| `plc read-symbol` | `read` | adsctl also reads structures, arrays and enumerations |
| `plc write-symbol` | `write` | adsctl also writes structures, arrays and enumerations |
| `plc show-symbols` | `symbols --format json` | Same. The JSON has other names |
| `raw --read=n` | `read --group --offset --length` | Same, in hex and not as bytes |
| `raw` with stdin | `write --group --offset --hex` | Same, in hex and not as bytes |
| `raw --read=n` with stdin | `request` | Same, in hex and not as bytes |
| `registry export` | `registry export` | [Other files](#files-of-the-registry) |
| `registry import` | `registry import` | [Other files](#files-of-the-registry) |
| `registry verify` (not in its help) | `registry import` without `--yes` | It checks the file and sends nothing: exit code 3 for a wrong file, and 2, for the missing `--yes`, for one that could be imported. adstool also prints what it read |
| `rtime read-latency` | `realtime status` | Same, with the load |
| `rtime reset-latency` | `realtime reset-latency` | **In part**: for one processor core, where adstool does all |
| `rtime set-shared-cores` | `system shared-cores` | Same. `reset` stands for 0xffffffff |
| `startprocess` | `system start-program` | Same |
| `state` | `state`, `system state` | Same |
| `state <value>` | `control` | **In part**: run, stop, reset, config and reconfig, and no other number |
| `state --compare` | – | **Missing**: an exit code for a state. `state --format json` has the state |
| `sysserv reconfig` | `system restart --config` | Same. Both wait until it is done |
| `var` | `read`, `write` | Same. adsctl takes the type from the device |

## Options

| adstool | adsctl | |
|---|---|---|
| target, `--gw` | `--target`, `--host` | Same |
| `--localams` | `--source` | Same |
| `--connect-timeout` | `--timeout` | Of connecting and of each request |
| `--retry` | – | **Not planned** for a command that changes something: a repeated write is a second write. To wait for a state, it is **missing** with `state --compare` |
| `--log-level` | `--quiet`, `--verbose` | Same |
| `--tls-gw`, `--tls-ca`, `--tls-cert`, `--tls-fingerprint` | `--host` with `--tls-cert`, `--tls-ca`, `--tls-fingerprint` | Same. **Missing**: a key in a TPM or on a token through OpenSSL |
| `--tls-credentials` | `route add-secure` | A command of its own. The password comes from a prompt or stdin, not from a file |

adsctl has a lot that adstool has not, such as `watch`, `sum`, `methods`, `call`, `doctor`, `log`, `diagnosis`, the counters of EtherCAT, the objects of its slaves, and `serve`: [commands.md](commands.md).

## Files of the registry

Both write what a key has to a `.reg` file. The files are not the same.

| | adsctl | adstool |
|---|---|---|
| First line of an export | `REGEDIT4` | `Windows Registry Editor Version 5.00` |
| Files that an import takes | Both, in UTF-16 or bytes, with both ends of lines | The second only, and neither UTF-16 nor CR LF: a file of regedit has to be converted first |
| `dword` in an export | As regedit: the number | **The bytes the other way round**: the number 0x12345678 is `dword:78563412` |
| `dword` in an import | The number | The number. So an export and an import with adstool change it |
| `hex(2)` and `hex(7)` in an export | One byte for a character, which is what `REGEDIT4` means | One byte for a character, where regedit takes two with that first line |
| `hex(2)` and `hex(7)` in an import | Two bytes for a character become one with the second first line | The bytes as they are |
| `hex(0)` without bytes | Read | Refused, though adstool writes it |
| Text with an end of line | `hex(1)`, which regedit reads. An import also reads the form of regedit, which regedit does not | In quotes as it is, over several lines, which its import refuses |

**Do not import a file of adstool with adsctl**, or with regedit: each `dword` would be another number, and nothing in the file tells. The files of adsctl are for adsctl and regedit, and adstool refuses them for their first line.

The rows about regedit are from files that regedit made on Windows Server 2025: [cmd/testdata/regedit](../cmd/testdata/regedit/README.md). Those about adstool are from its source, and from its `registry verify` with those files. What a TwinCAT device does with them was not tested.
