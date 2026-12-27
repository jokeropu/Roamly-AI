# Creates .env with random secrets. It never overwrites an existing file.
$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$target = Join-Path $root '.env'
if (Test-Path -LiteralPath $target) {
    Write-Output '.env already exists, so nothing was changed.'
    exit 0
}

$rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
function New-Secret {
    $bytes = New-Object byte[] 24
    $rng.GetBytes($bytes)
    -join ($bytes | ForEach-Object { $_.ToString('x2') })
}

$text = [System.IO.File]::ReadAllText((Join-Path $root '.env.example')) -replace "`r`n", "`n"
foreach ($name in 'POSTGRES_PASSWORD', 'AGENT_DB_PASSWORD', 'AGENT_TOKEN', 'TOOLS_TOKEN') {
    $text = $text -replace "(?m)^$name=$", "$name=$(New-Secret)"
}
# Docker Compose needs UTF-8 without a byte order mark, which Set-Content adds in Windows PowerShell.
[System.IO.File]::WriteAllText($target, $text, (New-Object System.Text.UTF8Encoding $false))
Write-Output 'Created .env. Start Roamly with: docker compose up --build'
