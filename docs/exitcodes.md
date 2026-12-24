# Process exit codes

An error is one `error:` line on stderr.

| Code | Meaning |
|---|---|
| 0 | Success (`ExitOK`) |
| 2 | Usage (`ExitUsage`): an unknown command or flag, or an extra argument |
| 10 | Internal (`ExitInternal`): the result could not be written |

The other codes of the OT Fabric CLI table keep their meaning and come with the commands that need them.
