# Exercise the actual installer with tiny disposable files and no registry writes.
$ErrorActionPreference = 'Stop'
$compiler = Join-Path ${env:ProgramFiles(x86)} 'NSIS\makensis.exe'
$recipe = Join-Path $PSScriptRoot '..\..\src\desktop\packaging\installer.nsi'
$work = New-Item -ItemType Directory -Path (Join-Path $env:RUNNER_TEMP ([guid]::NewGuid().ToString()))
$source = Join-Path $work 'source'
$installer = Join-Path $work 'test.exe'
$install = Join-Path $work 'installation'
$app = Join-Path $install 'lgtm-studio-app'
$old = Join-Path $install 'lgtm-studio-old'
$program = Join-Path $app 'LGTM Studio.exe'

function Invoke-UpgradeProbe {
    $process = Start-Process -FilePath $installer -ArgumentList '/S /PROBE' -PassThru -Wait
    return $process.ExitCode
}

try {
    New-Item -ItemType Directory -Path $source, $app, $old | Out-Null
    Set-Content (Join-Path $source 'LGTM Studio.exe') 'new'
    Set-Content $program 'current'
    $locked = Join-Path $old 'leftover.dll'
    Set-Content $locked 'old'
    & $compiler /V2 /NOCONFIG "/DAPP=$source" "/DOUTPUT=$installer" /DVERSION=1.2.3 $recipe
    if ($LASTEXITCODE) { throw 'Could not compile the installer fixture.' }

    $handle = [IO.File]::Open($locked, 'Open', 'Read', 'None')
    try {
        if ((Invoke-UpgradeProbe) -eq 0 -or (Get-Content $program) -ne 'current') {
            throw 'A locked backup must stop the upgrade before the current app is moved.'
        }
    } finally {
        $handle.Dispose()
    }
    if ((Invoke-UpgradeProbe) -ne 0 -or (Test-Path $old) -or (Get-Content $program) -ne 'new') {
        throw 'Retry after the lock was released did not complete the upgrade.'
    }

    # Reproduce interruption between moving the app aside and activating its replacement.
    Move-Item $app $old
    Set-Content (Join-Path $old 'LGTM Studio.exe') 'previous'
    if ((Invoke-UpgradeProbe) -ne 0 -or (Test-Path $old) -or (Get-Content $program) -ne 'new') {
        throw 'An interrupted upgrade could not be resumed.'
    }

    New-Item -ItemType Directory -Path $old | Out-Null
    Set-Content $locked 'old'
    $uninstaller = Join-Path $install 'Uninstall.exe'
    $process = Start-Process -FilePath $uninstaller -ArgumentList "/S _?=$install" -Wait -PassThru
    if ($process.ExitCode -ne 0 -or (Test-Path $old) -or (Test-Path $app)) {
        throw 'Uninstall left an old application directory.'
    }
} finally {
    Remove-Item -LiteralPath $work.FullName -Recurse -Force
}
