package pkgcmd

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode/utf16"

	"github.com/ekesti/etch/cmd/etch/internal/appconfig"
)

// InstallPS1Name is the Windows PowerShell installer script filename.
const InstallPS1Name = "install.ps1"

// WriteInstallPS1 writes install.ps1 into dir and returns its path.
func WriteInstallPS1(c *appconfig.Config, dir string) (string, error) {
	p := filepath.Join(dir, InstallPS1Name)
	return p, os.WriteFile(p, []byte(RenderInstallPS1(c)), 0o644)
}

// RenderInstallPS1 renders the PowerShell user-level installer script for Windows.
func RenderInstallPS1(c *appconfig.Config) string {
	u := c.Updates
	title := strings.Join(strings.Fields(c.WindowsDisplayName()), " ")
	if strings.ContainsFunc(title, func(r rune) bool { return r >= 0x7f }) {
		title = "the app"
	}
	data := map[string]string{
		"Title":      title,
		"Name":       c.WindowsDisplayName(),
		"Exe":        c.ExecutableName() + ".exe",
		"Folder":     c.InstallDirName(),
		"Setup":      InstallerPrefix(c.Slug),
		"Identifier": c.ID,
		"Env":        EnvVarPrefix(c.Slug),
		"Releases":   "",
		"API":        "",
		"TagPrefix":  "",
		"Assets":     "",
		"GitHub":     "",
		"Irm":        "",
	}
	if u != nil {
		switch {
		case u.Tagged():
			data["Releases"] = "https://github.com/" + u.GitHub + "/releases/download/"
			data["API"] = GitHubAPIBase + "/repos/" + u.GitHub + "/releases?per_page=100"
			data["TagPrefix"] = u.TagPrefix
			data["Assets"] = GitHubAPIBase + "/repos/" + u.GitHub + "/releases/tags/"
			data["GitHub"] = "1"
			data["Irm"] = releaseFileURL(c, InstallPS1Name, false)
		case u.GitHub != "":
			data["Releases"] = releaseFileURL(c, "", true)
			data["Assets"] = GitHubAPIBase + "/repos/" + u.GitHub + "/releases/latest"
			data["GitHub"] = "1"
			data["Irm"] = releaseFileURL(c, InstallPS1Name, true)
		default:
			base := strings.ReplaceAll(u.EffectiveArtifacts(), "{version}", url.PathEscape(c.Version))
			data["Releases"] = strings.TrimSuffix(base, "/") + "/"
			data["Irm"] = releaseFileURL(c, InstallPS1Name, true)
		}
	}
	var b strings.Builder
	if err := installPS1Tmpl.Execute(&b, data); err != nil {
		panic(err)
	}
	return b.String()
}

func psQuote(s string) string {
	var parts []string
	ascii := ""
	for _, u := range utf16.Encode([]rune(s)) {
		if u >= 0x20 && u < 0x7f {
			ascii += string(rune(u))
			continue
		}
		if ascii != "" {
			parts = append(parts, "'"+strings.ReplaceAll(ascii, "'", "''")+"'")
			ascii = ""
		}
		parts = append(parts, fmt.Sprintf("[char]0x%04X", u))
	}
	if len(parts) == 0 {
		return "'" + strings.ReplaceAll(ascii, "'", "''") + "'"
	}
	if ascii != "" {
		parts = append(parts, "'"+strings.ReplaceAll(ascii, "'", "''")+"'")
	}
	return "(''" + " + " + strings.Join(parts, " + ") + ")"
}

var installPS1Tmpl = template.Must(template.New("install.ps1").Funcs(template.FuncMap{"q": psQuote}).Parse(`# Installs {{.Title}} for the current user: the installer of the latest version
# for this PC, its SHA-256 checked against SHA256SUMS of its release, run
# silently. Made by etch build.
#
#   irm {{.Irm}} | iex

& {
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'

$appName = {{q .Name}}
$exeName = {{q .Exe}}
$setupPrefix = {{q .Setup}}
$identifier = {{q .Identifier}}
$defaultFolder = Join-Path $env:LOCALAPPDATA ('Programs\' + {{q .Folder}})
$releases = {{q .Releases}}
$api = {{q .API}}
$tagPrefix = {{q .TagPrefix}}
$github = {{if .GitHub}}$true{{else}}$false{{end}}
$assetsApi = {{q .Assets}}
$downloadUrl = $env:{{.Env}}_DOWNLOAD_URL
$noOpen = $env:{{.Env}}_NO_OPEN
if ($downloadUrl) {
	$releases = $downloadUrl.TrimEnd('/') + '/'
	$api = ''
	$github = $false
}

function Get-Arch {
	$arch = $env:PROCESSOR_ARCHITEW6432
	if (-not $arch) { $arch = $env:PROCESSOR_ARCHITECTURE }
	if ($arch -eq 'AMD64') {
		try {
			if ((Get-CimInstance Win32_Processor -ErrorAction Stop | Select-Object -First 1).Architecture -eq 12) { $arch = 'ARM64' }
		} catch {}
	}
	switch ($arch) {
		'ARM64' { return 'arm64' }
		'AMD64' { return 'amd64' }
		default { throw "$appName is not made for $arch" }
	}
}

function Get-File([string]$url, [string]$path) {
	Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $path
}

function Get-LatestTag {
	for ($page = 1; $page -le 10; $page++) {
		$list = @(Invoke-RestMethod -UseBasicParsing -Uri "$api&page=$page" | ForEach-Object { $_ })
		foreach ($r in $list) {
			if (-not $r.draft -and -not $r.prerelease -and $r.tag_name.StartsWith($tagPrefix)) { return $r.tag_name }
		}
		if ($list.Count -lt 100) { break }
	}
	throw "no release of $appName is published"
}

function Get-AppProcess([string]$folder) {
	$dir = $folder.TrimEnd('\') + '\'
	Get-CimInstance Win32_Process -Property ProcessId, ExecutablePath -ErrorAction SilentlyContinue | Where-Object {
		$_.ExecutablePath -and $_.ProcessId -ne $PID -and $_.ExecutablePath.StartsWith($dir, [StringComparison]::OrdinalIgnoreCase)
	} | ForEach-Object { Get-Process -Id $_.ProcessId -ErrorAction SilentlyContinue }
}

function Wait-Exit($processes, [int]$seconds) {
	$deadline = (Get-Date).AddSeconds($seconds)
	foreach ($p in $processes) {
		$left = [int]($deadline - (Get-Date)).TotalMilliseconds
		if ($left -lt 0) { $left = 0 }
		try { [void]$p.WaitForExit($left) } catch {}
	}
}

function Install-App {
	try {
		[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
	} catch {}
	$arch = Get-Arch
	$base = $releases
	$assets = $assetsApi
	if ($api) {
		$tag = Get-LatestTag
		$base = $releases + [uri]::EscapeDataString($tag) + '/'
		$assets = $assetsApi + [uri]::EscapeDataString($tag)
	}
	$work = Join-Path ([IO.Path]::GetTempPath()) ([IO.Path]::GetRandomFileName())
	New-Item -ItemType Directory -Path $work | Out-Null
	try {
		$sumsFile = Join-Path $work 'SHA256SUMS'
		Get-File ($base + 'SHA256SUMS') $sumsFile
		$sum = $null
		$name = $null
		$pattern = '^([0-9a-fA-F]{64}) [ *](' + [regex]::Escape($setupPrefix) + '(\S+)-' + $arch + '\.exe)$'
		foreach ($line in [IO.File]::ReadAllLines($sumsFile)) {
			if ($line.TrimEnd() -match $pattern) {
				$sum = $Matches[1]
				$name = $Matches[2]
				$version = $Matches[3]
				break
			}
		}
		if (-not $name) { throw "the release has no installer of $appName for $arch" }

		Write-Host "Downloading $appName $version for $arch"
		$setup = Join-Path $work ($name -replace ' ', '.')
		if ($github) {
			try {
				Get-File ($base + ($name -replace ' ', '.')) $setup
			} catch {
				$key = $name -replace '[^0-9A-Za-z]', ''
				$asset = (Invoke-RestMethod -UseBasicParsing -Uri $assets).assets |
					Where-Object { ($_.name -replace '[^0-9A-Za-z]', '') -eq $key } | Select-Object -First 1
				if (-not $asset) { throw }
				Get-File $asset.browser_download_url $setup
			}
		} else {
			Get-File ($base + [uri]::EscapeDataString($name)) $setup
		}
		$actual = (Get-FileHash -Algorithm SHA256 -Path $setup).Hash
		if ($actual -ne $sum.ToUpperInvariant()) {
			throw "$name does not have the SHA-256 of SHA256SUMS: not installing it"
		}

		$folder = $defaultFolder
		$uninstallKey = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Uninstall\' + $identifier
		$location = (Get-ItemProperty -Path $uninstallKey -ErrorAction SilentlyContinue).InstallLocation
		if ($location) { $folder = $location.TrimEnd('\') }

		$running = @(Get-AppProcess $folder)
		if ($running.Count -gt 0) {
			Write-Host "Quitting $appName"
			foreach ($p in $running) { try { [void]$p.CloseMainWindow() } catch {} }
			Wait-Exit $running 10
			$running = @(Get-AppProcess $folder)
			if ($running.Count -gt 0) {
				$running | Stop-Process -Force -ErrorAction SilentlyContinue
				Wait-Exit $running 10
				if (@(Get-AppProcess $folder).Count -gt 0) { throw "$appName is still running: quit it and run this again" }
			}
		}

		Write-Host "Installing $appName in $folder"
		$process = Start-Process -FilePath $setup -ArgumentList "/S /D=$folder" -Wait -PassThru
		if ($process.ExitCode -ne 0) { throw "the installer of $appName failed with exit code $($process.ExitCode)" }
		$exe = Join-Path $folder $exeName
		if (-not (Test-Path -LiteralPath $exe)) { throw "the installer did not install $exe" }
		if (-not $noOpen) { Start-Process -FilePath $exe }
		Write-Host "Installed $appName $version in $folder"
	} finally {
		Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
	}
}

try {
	Install-App
} catch {
	Write-Host "install.ps1: $_" -ForegroundColor Red
}
}
`))
