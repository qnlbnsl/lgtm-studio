# Exercise the installer with disposable files and an isolated per-run registry key.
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
$key = "Software\LGTM-Installer-Test-$($work.Name)"
$registry = "HKCU:\$key"
$registeredInstaller = Join-Path $work 'registration.exe'
$shortcut = Join-Path $install 'LGTM Studio.lnk'

function Invoke-UpgradeProbe {
    $process = Start-Process -FilePath $installer -ArgumentList '/S /PROBE' -PassThru -Wait
    return $process.ExitCode
}

function Invoke-RegisteredInstall {
    $process = Start-Process -FilePath $registeredInstaller -ArgumentList '/S' -PassThru -Wait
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

    # Run the real registration path without touching the user's app or Start menu.
    $fixture = Join-Path $work 'registration.nsi'
    $script = Get-Content -Raw -LiteralPath $recipe
    $script = $script.Replace('$LOCALAPPDATA\Programs\LGTM Studio', '$EXEDIR\installation')
    $script = $script.Replace('$SMPROGRAMS', '$INSTDIR')
    $script = $script.Replace('Software\Microsoft\Windows\CurrentVersion\Uninstall\LGTM Studio', $key)
    if (!$script.Contains('InstallDir "$EXEDIR\installation"') -or
        !$script.Contains('CreateShortCut "$INSTDIR\LGTM Studio.lnk"') -or
        !$script.Contains('!define REGKEY "' + $key + '"') -or
        $script -match '\$LOCALAPPDATA|\$SMPROGRAMS|CurrentVersion\\Uninstall') {
        throw 'The registration fixture could not isolate all installation targets.'
    }
    Set-Content -LiteralPath $fixture -Value $script -Encoding utf8
    & $compiler /V2 /NOCONFIG "/DAPP=$source" "/DOUTPUT=$registeredInstaller" /DVERSION=1.2.3 $fixture
    if ($LASTEXITCODE) { throw 'Could not compile the registration fixture.' }

    # Deny shortcut creation after the registry writes, first without a prior install.
    New-Item -ItemType Directory -Path $install -Force | Out-Null
    $handle = [IO.File]::Open($shortcut, 'Create', 'Write', 'None')
    try {
        if ((Invoke-RegisteredInstall) -eq 0 -or (Test-Path $registry) -or (Test-Path $app)) {
            throw 'A failed first install left the new app or its registration behind.'
        }
        New-Item -ItemType Directory -Path $app | Out-Null
        Set-Content $program 'previous'
        New-Item -Path $registry | Out-Null
        $previous = @{
            DisplayName = 'Previous'
            DisplayVersion = '1.0.0'
            UninstallString = 'previous.exe'
            Other = 'keep'
        }
        foreach ($name in $previous.Keys) {
            New-ItemProperty -Path $registry -Name $name -Value $previous[$name] -PropertyType String | Out-Null
        }
        if ((Invoke-RegisteredInstall) -eq 0 -or (Get-Content $program) -ne 'previous') {
            throw 'A failed upgrade did not restore the previous app.'
        }
        $values = Get-ItemProperty -LiteralPath $registry
        foreach ($name in $previous.Keys) {
            if ($values.$name -cne $previous[$name]) { throw "Rollback changed $name." }
        }
        Remove-ItemProperty -LiteralPath $registry -Name DisplayVersion
        if ((Invoke-RegisteredInstall) -eq 0 -or (Get-Content $program) -ne 'previous' -or
            (Get-Item -LiteralPath $registry).GetValueNames() -contains 'DisplayVersion') {
            throw 'A failed upgrade added a version to an unversioned installation.'
        }
    } finally {
        $handle.Dispose()
    }
    Remove-Item -LiteralPath $shortcut

    # A surviving backup after interrupted rotation is only cleaned up after activation.
    Move-Item $app $old
    Set-Content $locked 'old'
    $handle = [IO.File]::Open($locked, 'Open', 'Read', 'None')
    try {
        if ((Invoke-RegisteredInstall) -ne 0 -or !(Test-Path $locked) -or
            (Get-Content $program) -ne 'new' -or !(Test-Path $shortcut)) {
            throw 'A locked backup after activation must leave the new install active and report success.'
        }
        $values = Get-ItemProperty -LiteralPath $registry
        if ($values.DisplayVersion -ne '1.2.3' -or $values.DisplayName -ne 'LGTM Studio' -or
            $values.UninstallString -ne ('"' + $uninstaller + '"') -or $values.Other -ne 'keep') {
            throw 'A backup cleanup warning left an incorrect uninstall registration.'
        }
    } finally {
        $handle.Dispose()
    }
    if ((Invoke-RegisteredInstall) -ne 0 -or (Test-Path $old)) {
        throw 'A subsequent upgrade did not remove the unlocked backup.'
    }
    $process = Start-Process -FilePath $uninstaller -ArgumentList "/S _?=$install" -Wait -PassThru
    if ($process.ExitCode -ne 0 -or (Test-Path $registry) -or (Test-Path $shortcut) -or (Test-Path $app)) {
        throw 'Uninstall left the registered application, its shortcut or its registration behind.'
    }
} finally {
    if (Test-Path $registry) { Remove-Item -LiteralPath $registry -Recurse -Force }
    Remove-Item -LiteralPath $work.FullName -Recurse -Force
}
