# OBSBackups

Zips up an OBS Studio configuration. Caches and other churn OBS regenerates on
its own are left out of the archive; they are **not** deleted from disk unless
you ask with `-clean`.

## Build

Release builds come from GitHub Actions (`.github/workflows/build.yaml`).
Every push and pull request runs gofmt, `go vet` and golangci-lint, then builds
`OBSBackups-windows-amd64.exe` and `OBSBackups-linux-amd64`, which are kept as
workflow artifacts for 30 days. Pushing a `vX.Y.Z` tag also attaches both
binaries to a GitHub release; a tag with a suffix such as `v1.3.0-rc1` is
marked pre-release.

For a local build:

```
GOOS=windows GOARCH=amd64 go build -o OBSBackups.exe .
```

To stamp a local build the way CI does:

```
go build -ldflags "-X main.buildVersion=$(sh scripts/version.sh) \
  -X main.buildCommit=$(git rev-parse --short=8 HEAD) \
  -X main.buildDate=$(date -u +%Y-%m-%d)" -o OBSBackups.exe .
```

## Version

`-v` or `--version` prints the version, commit, build date and Go version:

```
OBSBackups  v1.2.4-dev.3
- commit hash: 71ae960c
- build date: 2026-10-16
- go version: go1.24.9
```

The version comes from `scripts/version.sh`, which CI runs on a full clone. On a commit tagged `vX.Y.Z` it is
the tag. Anywhere else it is the nearest stable tag with the patch bumped and
the number of commits since it appended, so three commits past `v1.2.3` is
`v1.2.4-dev.3`. Pre-release tags like `v1.3.0-rc1` are ignored, and with no
tags the base is `v0.0.0`. To cut a release, tag and push:

```
git tag v1.3.0 && git push origin v1.3.0
```

A local `go build` isn't stamped, so it reports version `dev` and a build date
of `1815-12-10`, Ada Lovelace's birthday, which marks it as not built by CI. The
commit is still read from the git checkout it was built in.

## Use

```
OBSBackups.exe
```

With no flags it finds the OBS config itself and writes
`OBS-Backup-YYYY-MM-DD_HH-MM-SS.zip` into the current directory.

| Flag | Default | Meaning |
| --- | --- | --- |
| `-src` | auto | OBS config directory, if auto-detection picks wrong. |
| `-out` | `.` | Directory the zip is written to. Created if missing. |
| `-keep` | `0` | Keep only the N newest `OBS-Backup-*.zip` files in `-out`; `0` keeps all. |
| `-clean` | off | Also delete the excluded cache/log folders from disk. |
| `-dry-run` | off | Report what would happen; nothing is written or deleted. |
| `-v`, `--version` | | Print version, commit, build date and Go version, then exit. |

Examples:

```
OBSBackups.exe -out D:\Backups -keep 10
OBSBackups.exe -dry-run
```

## Detection

Nothing is tied to a user name or install path. Checked in order:

1. A portable install carrying `portable_mode.txt` — its
   `<install>\config\obs-studio` wins outright, because OBS in portable mode
   ignores the per-user directory entirely.
2. The per-user directory: `%APPDATA%\obs-studio` on Windows,
   `~/.config/obs-studio` on Linux, `~/Library/Application Support/obs-studio`
   on macOS.
3. Any `config\obs-studio` found next to the executable, in the working
   directory, or under `%ProgramFiles%\obs-studio`.

Install locations are read from the environment, never assumed. The run prints
which directory it chose and why; if none is found it lists everywhere it
looked and exits 1.

## Excluded from the archive

`crashes`, `logs`, `profiler_data`, `updates`, and the browser source's
`Cache`, `Code Cache`, `GPUCache`, `GrShaderCache`, `ShaderCache`, `DawnCache`,
`DawnGraphiteCache`, `DawnWebGPUCache`, `Crashpad` and `blob_storage`.

The browser source's `Local Storage`, `Session Storage` and `Service Worker`
folders are **kept** — some stream widgets store login state and settings there.

## Notes

- Archive entries are rooted at a top-level `obs-studio/` folder, so extracting
  won't scatter files. To restore, close OBS and unzip over `%APPDATA%`.
- The archive is reopened and read back after writing, CRC included, so a
  corrupt backup is reported now rather than discovered on the day it's needed.
- Files locked by a running OBS are reported and omitted, and the run ends with
  a warning naming the count — an incomplete backup never looks like a clean
  one. For a complete backup, close OBS first.
- The zip is written to a `.partial` file and renamed on success, so an
  interrupted run never leaves a truncated archive.
- Two runs in the same second get `_2`, `_3` suffixes rather than overwriting.
- Exit code is 0 on success, 1 on failure.

## What this does *not* back up

- **Media referenced by your scenes** — images, video, overlays, LUTs, fonts.
  Scene collections store absolute paths to these; the config alone will
  restore scenes whose sources point at files that aren't there.
- **Plugins.** These install outside the config directory (into the OBS program
  folder). A scene using a plugin source won't load correctly until the plugin
  is reinstalled.
