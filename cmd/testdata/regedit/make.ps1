# Makes the files of this directory with the registry editor of Windows. It writes the values with
# the registry API of .NET, so that no .reg file and no code of adsctl is involved, and has regedit
# export them. Then it has regedit import adsctl.reg, which adsctl exported, and export that.
#
#   powershell -File make.ps1 <directory for the results>
param([Parameter(Mandatory)][string]$Out)
$ErrorActionPreference = 'Stop'
$here = Split-Path -Parent $MyInvocation.MyCommand.Path
$name = 'Software\adsctl-golden'
$full = "HKEY_CURRENT_USER\$name"
New-Item -ItemType Directory -Force $Out | Out-Null
$Out = (Resolve-Path $Out).Path

function Regedit([string[]]$Arguments) {
    $p = Start-Process regedit.exe -ArgumentList $Arguments -PassThru
    if (-not $p.WaitForExit(30000)) { $p.Kill(); throw "regedit $Arguments does not end" }
}
function Remove-Golden { [Microsoft.Win32.Registry]::CurrentUser.DeleteSubKeyTree($name, $false) }
function Export([string]$File) {
    Regedit @('/e', "`"$Out\$File`"", "`"$full`"")
    if (-not (Test-Path "$Out\$File")) { throw "no $File" }
}

Remove-Golden
$k = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($name)
$k.SetValue('', 'the "default" \ value', 'String')
$k.SetValue('text', 'plain', 'String')
$k.SetValue('empty', '', 'String')
$k.SetValue('a "b" \c', 0x12345678, 'DWord')
$k.SetValue('zero', 0, 'DWord')
$k.SetValue('all', -1, 'DWord')
$k.SetValue('qword', 0x1122334455667788, 'QWord')
$k.SetValue('binary', [byte[]](0..79), 'Binary')
$k.SetValue('no bytes', [byte[]]@(), 'Binary')
$k.SetValue('none', [byte[]]@(), 'None')
$k.SetValue('none with bytes', [byte[]](1, 255), 'None')
$k.SetValue('expand', '%SystemRoot%\a path that is long enough for two lines', 'ExpandString')
$k.SetValue('multi', [string[]]('one', 'two and three'), 'MultiString')
$k.SetValue('no texts', [string[]]@(), 'MultiString')
$k.SetValue('; [x]', '; no comment', 'String')
$k.SetValue(' = ', ' 1=2 ', 'String')
$k.SetValue('tab', "a`tb", 'String')
$k.SetValue('lines', "a`r`n[b]`r`n`"c`"", 'String')
$k.CreateSubKey('without values').Close()
$s = $k.CreateSubKey('sub\deep [1]'); $s.SetValue('n', 1, 'DWord'); $s.Close()
$k.Close()
Export 'version5.reg'
Regedit @('/ea', "`"$Out\regedit4.reg`"", "`"$full`"")

# What regedit makes of its own files.
Remove-Golden
Regedit @('/s', "`"$Out\version5.reg`"")
Export 'version5-imported.reg'
Remove-Golden
Regedit @('/s', "`"$Out\regedit4.reg`"")
Export 'regedit4-imported.reg'

# What adsctl exported, after regedit read it.
Remove-Golden
Regedit @('/s', "`"$here\adsctl.reg`"")
Export 'adsctl-imported.reg'

# A type that adsctl does not write, and characters beyond ASCII.
Remove-Golden
reg.exe add $full /v big /t REG_DWORD_BIG_ENDIAN /d 1 /f | Out-Null
Export 'other-type.reg'
Remove-Golden
$k = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey($name)
$k.SetValue('text', "caf$([char]0xE9)", 'String')
$k.Close()
Export 'not-ascii.reg'
Remove-Golden
(Get-CimInstance Win32_OperatingSystem | ForEach-Object { "$($_.Caption) $($_.Version)" }) + ', regedit.exe ' + (Get-Item "$env:SystemRoot\regedit.exe").VersionInfo.FileVersion | Set-Content "$Out\windows.txt"
