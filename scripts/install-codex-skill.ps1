# Run in a trusted host PowerShell 7 session, with the intended CLI on PATH.
[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Connection,
    [switch]$EnableBrokerStart,
    [switch]$Update
)
$ErrorActionPreference = 'Stop'
if (-not $IsWindows) { throw 'Use host PowerShell 7 on Windows.' }
if ($Connection -notmatch '^[A-Za-z]:[\\/]' -or $Connection -match '[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\u2018\u2019`]') {
    throw 'Supply an absolute local application connection path.'
}
$connectionPath = [IO.Path]::GetFullPath($Connection)
$exe = (Get-Command sjtu.exe -CommandType Application -ErrorAction Stop).Source
# Only the Bridge client opens the file. An old offline-only doctor can return
# exit code zero even with an invalid connection, so verify the response too.
$probe = if ($EnableBrokerStart) {
    & $exe broker ensure --connection $connectionPath --json
} else {
    & $exe doctor --connection $connectionPath --json
}
if ($LASTEXITCODE -ne 0) { throw 'Broker verification failed. Skill unchanged.' }
$health = $probe | ConvertFrom-Json
if ($health.connection -ne 'authenticated' -or !$health.cli.status_paging -or !$health.broker.status_paging) {
    throw 'Upgrade the CLI and restart the matching Broker before installation.'
}

$homeDir = if ($env:CODEX_HOME) { $env:CODEX_HOME } else { Join-Path $HOME '.codex' }
$target = Join-Path $homeDir 'skills\sjtu-bridge'
$source = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..\skills\sjtu-bridge')).ProviderPath
if ([IO.Path]::GetFullPath($target) -eq $source) { throw 'Choose a Codex home outside the source tree.' }
$utf = [Text.UTF8Encoding]::new($false, $true)
$template = [IO.File]::ReadAllText((Join-Path $source 'SKILL.md'), $utf)
$quoted = $connectionPath.Replace("'", "''")
$note = @'
## 本机 Codex 连接

PowerShell 发现和调用均使用 `--connection '__CONNECTION__'`。固定安装时的绝对路径，不在沙箱中重新展开 LOCALAPPDATA。此环境可能隔离 Broker 管道，使用 Codex 正式的宿主执行权限（`sandbox_permissions: require_escalated`，说明具体用途）调用同一 sjtu CLI。未获准时说明限制，不规避沙箱。不得读取或展示连接文件内容。
'@
if ($EnableBrokerStart) {
    $note += @'

本机用户已允许按需启动 Broker。宿主端首次遇到 `BROKER_UNAVAILABLE` 时，主动执行一次 `sjtu broker ensure --connection '__CONNECTION__' --json`。成功后只重试原只读操作一次。不要手动结束进程或重试写操作。
'@
}
$marker = '## 选择入口'
if (!$template.Contains($marker)) { throw 'Unexpected skill template.' }
$skill = $template.Replace($marker, $note.Replace('__CONNECTION__', $quoted) + "`n`n" + $marker)
$scriptDir = Join-Path $target 'scripts'
$dest = Join-Path $target 'SKILL.md'
$helper = Join-Path $scriptDir 'pptx_text.py'
foreach ($path in $target, $scriptDir, $dest, $helper) {
    if ((Test-Path -LiteralPath $path) -and ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Refusing to update a linked skill path.'
    }
}
if ((Test-Path -LiteralPath $dest) -or (Test-Path -LiteralPath $helper)) {
    if (!$Update) { throw 'Skill exists. Use -Update to back up and replace the two managed files.' }
    $backup = Join-Path $homeDir ('backups\sjtu-bridge-' + [guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($backup)
    foreach ($path in $dest, $helper) {
        if (Test-Path -LiteralPath $path -PathType Leaf) { Copy-Item -LiteralPath $path -Destination $backup }
    }
    Write-Output "Backup: $backup"
}
[void][IO.Directory]::CreateDirectory($scriptDir)
Copy-Item -LiteralPath (Join-Path $source 'scripts\pptx_text.py') -Destination $helper -Force
[IO.File]::WriteAllText($dest, $skill, $utf)
Write-Output 'Installed sjtu-bridge skill with a verified connection.'
