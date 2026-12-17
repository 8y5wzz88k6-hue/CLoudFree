# CLoudFree Windows x64 one-click bootstrap.
$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath (Split-Path -Parent $PSScriptRoot)
$env:PYTHONUTF8='1'
$env:PYTHONPATH=(Get-Location).Path
$env:APPDATA=(New-Item -ItemType Directory -Force -Path 'build\profile').FullName
function Install-BuildTool([string]$Id) {
    if (!(Get-Command winget.exe -ErrorAction SilentlyContinue)) {throw "Install $Id manually, then run build.cmd again."}
    & winget.exe install --id $Id --exact --source winget
    if ($LASTEXITCODE -ne 0) {throw "Cannot install $Id"}
    $env:Path = [Environment]::GetEnvironmentVariable('Path','Machine') + ';' + [Environment]::GetEnvironmentVariable('Path','User') + ';' + $env:Path
}
function Find-Python314 {
    foreach ($candidate in @("$env:LOCALAPPDATA\Programs\Python\Python314\python.exe", "$env:ProgramFiles\Python314\python.exe", 'python.exe', 'py.exe')) {
        $command=Get-Command $candidate -ErrorAction SilentlyContinue
        if (!$command -or ($candidate -eq 'python.exe' -and $command.Source -like '*\WindowsApps\*')) {continue}
        $options = @()
        if ($candidate -eq 'py.exe') {$options = @('-3.14')}
        $result = & $command.Source @options -c "import struct,sys;assert sys.version_info[:2]==(3,14) and struct.calcsize('P')==8;print(sys.executable)"
        if ($LASTEXITCODE -eq 0) {return $result}
    }
}
$py=Find-Python314
if (!$py) {Install-BuildTool 'Python.Python.3.14'; $py=Find-Python314}
if (!$py) {throw 'Python 3.14 x64 required'}
if (!(Get-Command go.exe -ErrorAction SilentlyContinue)) {Install-BuildTool 'GoLang.Go'}
if (!(Test-Path -LiteralPath '.venv\Scripts\python.exe')) {
    & $py -m venv .venv
    if ($LASTEXITCODE -ne 0) {throw 'venv failed'}
}
& .\.venv\Scripts\python.exe -m pip install --disable-pip-version-check -r requirements.txt
if ($LASTEXITCODE -ne 0) {throw 'pip failed'}
& .\.venv\Scripts\python.exe tools\build.py
if ($LASTEXITCODE -ne 0) {throw 'CLoudFree build failed'}
Write-Host 'Packages: dist\release'
