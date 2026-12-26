# Nainstaluje nebo aktualizuje hikconv pro přihlášeného uživatele (Windows). Nepotřebuje práva správce.
# Spuštění: powershell -ExecutionPolicy Bypass -File install.ps1
$ErrorActionPreference = 'Stop'

# Jazyk se vybírá stejně jako v programu.
$language = if ($env:HIKCONV_LANG -in 'cs', 'en') { $env:HIKCONV_LANG } else { (Get-UICulture).TwoLetterISOLanguageName }
function T($cs, $en) { if ($language -eq 'cs') { $cs } else { $en } }

$source = @("$PSScriptRoot\hikconv.exe", "$PSScriptRoot\dist\hikconv.exe") |
    Where-Object { Test-Path -LiteralPath $_ } | Select-Object -First 1
if (-not $source) {
    Write-Host (T 'Vedle skriptu chybí hikconv.exe.' 'hikconv.exe is missing next to the script.')
    exit 1
}
$app = Join-Path $env:LOCALAPPDATA 'Programs\hikconv'
$exe = Join-Path $app 'hikconv.exe'
$envFile = Join-Path $app '.env'

New-Item -ItemType Directory -Force -Path $app | Out-Null
try {
    Copy-Item -LiteralPath $source -Destination $exe -Force
} catch {
    Write-Host (T "Program nejde uložit do $exe. Jestli právě běží (třeba z Claude), ukonči ho a zkus to znovu." "The program cannot be saved to $exe. If it is running (for example from Claude), quit it and try again.")
    Write-Host $_.Exception.Message
    exit 1
}
Write-Host (T "Nainstalováno: $(& $exe --version), $exe" "Installed: $(& $exe --version), $exe")

if (Test-Path -LiteralPath $envFile) {
    Write-Host (T "Klíč zůstává beze změny: $envFile" "The key stays as it is: $envFile")
} else {
    $secure = Read-Host (T 'Šifrovací klíč z NVR (nezobrazuje se, Enter = doplnit později)' 'Encryption key of the NVR (not shown, Enter = fill in later)') -AsSecureString
    $key = (New-Object System.Net.NetworkCredential('', $secure)).Password
    if ($key) {
        # Set-Content by podle verze PowerShellu zapsal různé kódování.
        [IO.File]::WriteAllText($envFile, "SIFROVACI_KLIC=`"$key`"`r`n")
        Write-Host (T "Klíč uložen: $envFile" "Key saved: $envFile")
    } else {
        Write-Host (T "Klíč doplníš do souboru $envFile jako řádek SIFROVACI_KLIC=tvůj klíč" "Put the key into the file $envFile as the line SIFROVACI_KLIC=your key")
    }
}

# Čte se nerozvinutá hodnota, aby se v PATH neztratily odkazy jako %USERPROFILE%.
$registry = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
$path = [string]$registry.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
if (($path -split ';') -notcontains $app) {
    $registry.SetValue('Path', (@($path.TrimEnd(';'), $app) | Where-Object { $_ }) -join ';', 'ExpandString')
    # Zápis přes .NET dá ostatním programům vědět, že se prostředí změnilo.
    [Environment]::SetEnvironmentVariable('HIKCONV_INSTALL', $null, 'User')
    Write-Host (T "Složka přidána do PATH: $app" "Folder added to PATH: $app")
}
$registry.Close()

if (-not ((Get-Command ffmpeg -ErrorAction SilentlyContinue) -and (Get-Command ffprobe -ErrorAction SilentlyContinue))) {
    if (Get-Command winget -ErrorAction SilentlyContinue) {
        if ((Read-Host (T 'Chybí ffmpeg. Nainstalovat ho přes winget? (a/n)' 'ffmpeg is missing. Install it with winget? (y/n)')) -in 'a', 'y', 'ano', 'yes') {
            winget install --exact --id Gyan.FFmpeg
            if ($LASTEXITCODE -ne 0) { Write-Host (T 'Instalace ffmpeg se nepovedla.' 'The installation of ffmpeg failed.') }
        } else {
            Write-Host (T 'Bez ffmpeg program nepoběží. Doinstaluješ ho příkazem: winget install Gyan.FFmpeg' 'The program does not work without ffmpeg. Install it with: winget install Gyan.FFmpeg')
        }
    } else {
        Write-Host (T "Chybí ffmpeg. Stáhni ho z https://ffmpeg.org/download.html a dej ffmpeg.exe a ffprobe.exe do $app" "ffmpeg is missing. Download it from https://ffmpeg.org/download.html and put ffmpeg.exe and ffprobe.exe into $app")
    }
}
Write-Host (T 'Hotovo. Otevři nové okno PowerShellu a zkus: hikconv --help' 'Done. Open a new PowerShell window and try: hikconv --help')
