param(
    [Parameter(Mandatory)][string]$FoCodecs,
    [Parameter(Mandatory)][string]$NativeDll
)

$ErrorActionPreference = 'Stop'
$source = (Resolve-Path -LiteralPath $FoCodecs).Path
$dll = (Resolve-Path -LiteralPath $NativeDll).Path
$import = [IO.Path]::ChangeExtension($dll, 'lib')
if (!(Test-Path -LiteralPath $import)) { throw "Missing import library $import" }
$common = Join-Path $source 'Native/Common'
$openjpeg = Join-Path $common 'OpenJPEG'
$project = Get-Item -LiteralPath (Join-Path $PSScriptRoot '../..')
$out = Join-Path $project.FullName '.cache/benchmarks/native'
New-Item -ItemType Directory -Force -Path $out | Out-Null

$components = @(
    'bio', 'cio', 'dwt', 'event', 'function_list', 'ht_dec', 'image', 'invert',
    'j2k', 'jp2', 'mct', 'mqc', 'openjpeg', 'opj_clock', 'opj_malloc', 'pi',
    'sparse_array', 't1', 't2', 'tcd', 'tgt', 'thread'
)
$sources = $components | ForEach-Object { Join-Path $openjpeg "$_.c" }
$objects = $components | ForEach-Object { Join-Path $out "$_.obj" }

Push-Location -LiteralPath $out
try {
    & cl.exe /nologo /c /O2 /MD /utf-8 /DOPJ_STATIC /DWIN32 /DMUTEX_win32 /DNDEBUG /D_CRT_SECURE_NO_WARNINGS @sources
    if ($LASTEXITCODE -ne 0) { throw 'OpenJPEG build failed' }
    $buildArgs = @(
        '/nologo', '/O2', '/MD', '/EHsc', '/utf-8', '/std:c++17', '/DOPJ_STATIC', '/DCHARLS_STATIC', '/DNDEBUG',
        "/I$openjpeg", "/I$common/libjpeg-turbo", "/I$common/CharLS", "/I$common/OpenJPH",
        "/I$common/OpenJPH/openjph",
        (Join-Path $PSScriptRoot 'native.cpp')
    )
    & cl.exe @buildArgs @objects $import "/Fe:$(Join-Path $out 'dicom-native-bench.exe')"
    if ($LASTEXITCODE -ne 0) { throw 'Reference build failed' }
    Copy-Item -LiteralPath $dll -Destination $out
} finally {
    Pop-Location
}
