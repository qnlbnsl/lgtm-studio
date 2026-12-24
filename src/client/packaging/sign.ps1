param([Parameter(Mandatory)][string]$Path)
$ErrorActionPreference = 'Stop'

# Use the native Windows SDK for SHA-256 Authenticode and RFC 3161 timestamps.
$kits = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows Kits\Installed Roots').KitsRoot10
$tool = Get-ChildItem "$kits\bin\*\x64\signtool.exe" |
    Sort-Object { [version]$_.Directory.Parent.Name } -Descending | Select-Object -First 1
if (!$tool) { throw 'The Windows SDK signing tool is missing.' }
$key = Join-Path ([IO.Path]::GetTempPath()) "$([guid]::NewGuid()).pfx"
try {
    [IO.File]::WriteAllBytes($key, [Convert]::FromBase64String($env:WINDOWS_CERTIFICATE_BASE64))
    & $tool.FullName sign /f $key /p $env:WINDOWS_CERTIFICATE_PASSWORD /fd SHA256 /td SHA256 /tr $env:WINDOWS_TIMESTAMP_URL $Path
    if ($LASTEXITCODE) { throw 'Authenticode signing failed.' }
    & $tool.FullName verify /pa /tw $Path
    if ($LASTEXITCODE) { throw 'Authenticode verification failed.' }
} finally {
    Remove-Item -LiteralPath $key -Force -ErrorAction SilentlyContinue
}
