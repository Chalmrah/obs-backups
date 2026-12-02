// OBSBackups makes a zip archive of an OBS Studio profile/scene configuration.
//
// Caches and other churn OBS regenerates on its own are left out of the
// archive. They are not deleted from disk unless -clean is given.
package main

import (
	"archive/zip"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"
	"time"
)

// Directories left out of the archive, relative to the OBS config directory.
// OBS regenerates all of these, so they add size without adding anything worth
// restoring.
//
// Deliberately absent are the browser source's "Local Storage", "Session
// Storage" and "Service Worker" folders: those hold per-source state that some
// stream widgets rely on, so they are archived rather than excluded.
var excludeDirs = []string{
	filepath.Join("plugin_config", "obs-browser", "Cache"),
	filepath.Join("plugin_config", "obs-browser", "Code Cache"),
	filepath.Join("plugin_config", "obs-browser", "GPUCache"),
	filepath.Join("plugin_config", "obs-browser", "blob_storage"),
	filepath.Join("plugin_config", "obs-browser", "Crashpad"),
	filepath.Join("plugin_config", "obs-browser", "DawnCache"),
	filepath.Join("plugin_config", "obs-browser", "DawnGraphiteCache"),
	filepath.Join("plugin_config", "obs-browser", "DawnWebGPUCache"),
	filepath.Join("plugin_config", "obs-browser", "GrShaderCache"),
	filepath.Join("plugin_config", "obs-browser", "ShaderCache"),
	"crashes",
	"logs",
	"profiler_data",
	"updates",
}

// Build metadata, set by the GitHub Actions build through -ldflags "-X main.…".
// A plain local go build keeps these defaults; buildDate is then Ada
// Lovelace's birthday, so a binary that didn't come from CI is obvious.
var (
	buildVersion = "dev"
	buildCommit  = ""
	buildDate    = "1815-12-10"
)

const (
	zipPrefix = "OBS-Backup-"
	zipStamp  = "2006-01-02_15-04-05"
)

func main() {
	var (
		src    = flag.String("src", "", "OBS Studio config directory (default: auto-detect)")
		out    = flag.String("out", ".", "directory to write the zip file into")
		keep   = flag.Int("keep", 0, "keep only the N newest backups in -out (0 = keep all)")
		clean  = flag.Bool("clean", false, "also delete the excluded cache/log folders from disk")
		dryRun = flag.Bool("dry-run", false, "report what would happen, change nothing")
		ver    bool
	)
	flag.BoolVar(&ver, "v", false, "print version and exit")
	flag.BoolVar(&ver, "version", false, "print version and exit")
	flag.Parse()

	if ver {
		fmt.Printf("OBSBackups  %s\n- commit hash: %s\n- build date: %s\n- go version: %s\n",
			buildVersion, commit(), buildDate, runtime.Version())
		return
	}

	if err := run(*src, *out, *keep, *clean, *dryRun); err != nil {
		fmt.Fprintf(os.Stderr, "\nError: %v\n", err)
		os.Exit(1)
	}
}

// commit returns the injected commit hash or, for a local build, the revision
// the Go toolchain stamped from the working tree.
func commit() string {
	if buildCommit != "" {
		return buildCommit
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	var rev, dirty string
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			if s.Value == "true" {
				dirty = "-dirty"
			}
		}
	}
	if rev == "" {
		return "unknown"
	}
	if len(rev) > 8 {
		rev = rev[:8]
	}
	return rev + dirty
}

func run(src, out string, keep int, clean, dryRun bool) error {
	how := "-src"
	if src == "" {
		detected, found, err := detectConfigDir()
		if err != nil {
			return err
		}
		src, how = detected, found
	}
	src, err := filepath.Abs(src)
	if err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("OBS config directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", src)
	}

	out, err = filepath.Abs(out)
	if err != nil {
		return err
	}
	if !dryRun {
		if err := os.MkdirAll(out, 0o755); err != nil {
			return err
		}
	}

	fmt.Println("Performing backup")
	if dryRun {
		fmt.Println(" (dry run - nothing will be written or deleted)")
	}
	fmt.Printf("Source is %s (%s)\n", src, how)

	for _, rel := range excludeDirs {
		fmt.Printf("Excluding %s\n", filepath.Join(src, rel))
		if !isDir(filepath.Join(src, rel)) {
			fmt.Println(" Folder does not exist. Skipping")
			continue
		}
		if clean {
			if err := clearDir(filepath.Join(src, rel), dryRun); err != nil {
				return err
			}
		}
	}

	zipPath := uniquePath(filepath.Join(out, zipPrefix+time.Now().Format(zipStamp)+".zip"))
	fmt.Printf("Zip file name is %s\n", filepath.Base(zipPath))
	if !dryRun {
		count, skipped, size, err := writeZip(zipPath, src)
		if err != nil {
			return err
		}
		fmt.Printf(" %d files archived, %s written\n", count, humanBytes(size))
		if err := verifyZip(zipPath, count); err != nil {
			return fmt.Errorf("archive failed verification: %w", err)
		}
		fmt.Println(" Archive verified")
		if skipped > 0 {
			fmt.Printf(" WARNING: %d file(s) could not be read and are missing from the archive.\n", skipped)
			fmt.Println(" This usually means OBS is running. Close it and run again for a complete backup.")
		}

		if keep > 0 {
			if err := prune(out, keep); err != nil {
				return err
			}
		}
	}

	fmt.Println("Operation complete")
	return nil
}

// detectConfigDir finds the OBS Studio config directory without relying on any
// hardcoded user name or install path. It considers both a normal install
// (%APPDATA%\obs-studio, ~/.config/obs-studio, ~/Library/Application
// Support/obs-studio) and a portable install, which keeps its config in
// <install>\config\obs-studio next to obs64.exe.
//
// A portable install marked with portable_mode.txt wins outright: when that
// marker is present OBS ignores the per-user directory entirely, so backing up
// the per-user copy would archive stale settings. Otherwise the per-user
// directory is preferred, and a portable layout is used only as a fallback.
// The second return value describes how the directory was found.
func detectConfigDir() (string, string, error) {
	var probed []string

	userDir, userErr := os.UserConfigDir()
	if userErr == nil {
		userDir = filepath.Join(userDir, "obs-studio")
		probed = append(probed, userDir)
	}

	var marked, unmarked string
	for _, install := range installDirs() {
		cfg := filepath.Join(install, "config", "obs-studio")
		probed = append(probed, cfg)
		if !isDir(cfg) {
			continue
		}
		if isPortableMarked(install) {
			if marked == "" {
				marked = cfg
			}
		} else if unmarked == "" {
			unmarked = cfg
		}
	}

	switch {
	case marked != "":
		return marked, "portable install (portable_mode.txt found)", nil
	case userErr == nil && isDir(userDir):
		return userDir, "per-user config directory", nil
	case unmarked != "":
		return unmarked, "portable-style config directory", nil
	}

	if userErr != nil {
		return "", "", fmt.Errorf("cannot locate user config directory: %w", userErr)
	}
	return "", "", fmt.Errorf("no OBS Studio config directory found; looked in:\n  %s\nuse -src to point at it directly",
		strings.Join(probed, "\n  "))
}

// installDirs lists plausible OBS install locations to probe for a portable
// config, starting with this program's own directory so that dropping the
// executable into a portable OBS folder just works.
func installDirs() []string {
	var dirs []string
	add := func(d string) {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		add(exeDir)
		add(filepath.Dir(exeDir)) // executable dropped in the bin/ subfolder
	}
	if wd, err := os.Getwd(); err == nil {
		add(wd)
	}
	// Standard install roots, read from the environment rather than assumed.
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		if base := os.Getenv(env); base != "" {
			add(filepath.Join(base, "obs-studio"))
		}
	}
	return dirs
}

// isPortableMarked reports whether dir holds the marker file that tells OBS to
// run portable. OBS accepts either spelling.
func isPortableMarked(dir string) bool {
	for _, name := range []string{"portable_mode.txt", "obs_portable_mode.txt", "portable_mode"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

func isDir(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

// isExcluded reports whether rel, a path relative to the config directory, is
// one of the excluded folders or lives inside one. Comparison is
// case-insensitive because Windows paths are.
func isExcluded(rel string) bool {
	for _, ex := range excludeDirs {
		if strings.EqualFold(rel, ex) || strings.HasPrefix(strings.ToLower(rel), strings.ToLower(ex)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// clearDir removes everything inside dir but leaves dir itself in place, since
// OBS expects to find it. Only reached with -clean.
func clearDir(dir string, dryRun bool) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		fmt.Println(" Folder is already empty")
		return nil
	}
	if dryRun {
		fmt.Printf(" Would delete %d item(s) from disk\n", len(entries))
		return nil
	}

	var failed int
	for _, e := range entries {
		// A file held open by a running OBS cannot be removed on Windows;
		// that is not worth aborting the backup over.
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			fmt.Printf(" Could not delete %s: %v\n", e.Name(), err)
			failed++
		}
	}
	fmt.Printf(" Deleted %d of %d item(s) from disk\n", len(entries)-failed, len(entries))
	return nil
}

// writeZip archives srcDir into zipPath, rooted at a single top-level folder
// named after srcDir, leaving out the excluded folders. It writes to a
// temporary file first so an interrupted run never leaves a truncated archive
// behind. skipped counts files that could not be read.
func writeZip(zipPath, srcDir string) (files, skipped int, size int64, err error) {
	tmpPath := zipPath + ".partial"
	f, err := os.Create(tmpPath)
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(f)
	root := filepath.Base(srcDir)

	err = filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// An unreadable subtree should not sink the whole backup.
			fmt.Printf(" Skipping %s: %v\n", p, walkErr)
			skipped++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == tmpPath || p == zipPath {
			// The archive is being written inside the tree it archives.
			return nil
		}
		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if isExcluded(rel) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := path.Join(root, filepath.ToSlash(rel))

		switch {
		case d.IsDir():
			_, err := zw.Create(name + "/")
			return err
		case !d.Type().IsRegular():
			fmt.Printf(" Skipping %s: not a regular file\n", rel)
			return nil
		}

		info, err := d.Info()
		if err != nil {
			fmt.Printf(" Skipping %s: %v\n", rel, err)
			skipped++
			return nil
		}
		// Open before creating the entry: a file locked by a running OBS is
		// then left out of the archive entirely rather than recorded as a
		// zero-byte entry that would look like a successful backup.
		in, err := os.Open(p)
		if err != nil {
			fmt.Printf(" Skipping %s: %v\n", rel, err)
			skipped++
			return nil
		}
		defer func() { _ = in.Close() }()

		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		hdr.Name = name
		hdr.Method = zip.Deflate

		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		if _, err := io.Copy(w, in); err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		files++
		return nil
	})
	if err != nil {
		return 0, 0, 0, err
	}

	if err = zw.Close(); err != nil {
		return 0, 0, 0, err
	}
	if err = f.Close(); err != nil {
		return 0, 0, 0, err
	}
	if err = os.Rename(tmpPath, zipPath); err != nil {
		return 0, 0, 0, err
	}

	st, err := os.Stat(zipPath)
	if err != nil {
		return 0, 0, 0, err
	}
	return files, skipped, st.Size(), nil
}

// uniquePath appends a counter if p is taken, so two runs within the same
// second cannot overwrite each other's backup.
func uniquePath(p string) string {
	if _, err := os.Stat(p); errors.Is(err, fs.ErrNotExist) {
		return p
	}
	base := strings.TrimSuffix(p, ".zip")
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s_%d.zip", base, i)
		if _, err := os.Stat(candidate); errors.Is(err, fs.ErrNotExist) {
			return candidate
		}
	}
}

// verifyZip reopens the finished archive and reads every entry back, so a
// corrupt backup is reported now rather than discovered on the day it is
// needed. wantFiles is the number of files the writer believes it stored.
func verifyZip(zipPath string, wantFiles int) error {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()

	var got int
	for _, e := range zr.File {
		if strings.HasSuffix(e.Name, "/") {
			continue
		}
		rc, err := e.Open()
		if err != nil {
			return fmt.Errorf("%s: %w", e.Name, err)
		}
		// Reading to EOF makes the reader check the entry's CRC32.
		if _, err := io.Copy(io.Discard, rc); err != nil {
			_ = rc.Close()
			return fmt.Errorf("%s: %w", e.Name, err)
		}
		_ = rc.Close()
		got++
	}
	if got != wantFiles {
		return fmt.Errorf("archive holds %d files, expected %d", got, wantFiles)
	}
	return nil
}

// prune deletes all but the keep newest backups in dir. Only files this program
// could have produced are considered.
func prune(dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var backups []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasPrefix(n, zipPrefix) && strings.HasSuffix(n, ".zip") {
			stamp := strings.TrimSuffix(strings.TrimPrefix(n, zipPrefix), ".zip")
			if len(stamp) > len(zipStamp) {
				stamp = stamp[:len(zipStamp)] // trim the _N collision suffix
			}
			if _, err := time.Parse(zipStamp, stamp); err == nil {
				backups = append(backups, n)
			}
		}
	}
	// Names are sortable by timestamp, so lexical order is chronological.
	sort.Strings(backups)

	for i := 0; i < len(backups)-keep; i++ {
		fmt.Printf("Removing old backup %s\n", backups[i])
		if err := os.Remove(filepath.Join(dir, backups[i])); err != nil {
			return err
		}
	}
	return nil
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
