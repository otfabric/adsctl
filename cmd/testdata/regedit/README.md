# Files of the registry editor of Windows

`make.ps1` made these files on Windows Server 2025 (`windows.txt` has the versions), on a runner of GitHub. It writes the values with the registry API of .NET, so that neither a `.reg` file nor code of adsctl is involved.

| File | Made by |
|---|---|
| `version5.reg` | `regedit /e` of those values, in UTF-16 |
| `regedit4.reg` | `regedit /ea` of the same |
| `version5-imported.reg` | `regedit /e` after regedit read its own `version5.reg`. The value `lines` is lost: regedit does not read a text with ends of lines, though it writes them |
| `adsctl.reg` | `adsctl registry export` of the same values |
| `adsctl-imported.reg` | `regedit /e` after regedit read `adsctl.reg` |
| `other-type.reg` | `regedit /e` of a REG_DWORD_BIG_ENDIAN, which adsctl refuses |
| `not-ascii.reg` | `regedit /e` of a text with an accent, which adsctl refuses |

The registry behind adsctl in the tests is the one of go-ads. These files say what regedit reads and writes, and nothing about how a TwinCAT device gives a value over ADS.
