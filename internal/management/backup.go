package management

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

// Backup creates a compressed backup of the server's worlds with rotation.
// The archive goes to <serverDir>/backups. A manager that implements
// WorldExporter (a container) supplies the worlds; otherwise they are read
// from serverDir.
func Backup(ctx context.Context, serverDir string, maxBackups int, mgr ServerManager, output *ui.UI) error {
	exporter, exporting := mgr.(WorldExporter)
	var worlds []string
	if !exporting {
		// Check before announcing anything in game: with nothing to back up
		// the command fails rather than reporting a backup it did not make.
		worlds = findWorldDirs(serverDir)
		if len(worlds) == 0 {
			return fmt.Errorf("no world directories found in %s", serverDir)
		}
	}

	backupDir := filepath.Join(serverDir, "backups")
	if err := os.MkdirAll(backupDir, 0o755); err != nil {
		return fmt.Errorf("creating backup dir: %w", err)
	}

	timestamp := time.Now().Format("20060102_150405")
	backupFile := filepath.Join(backupDir, fmt.Sprintf("world_%s.tar.gz", timestamp))

	// Notify server and save. Auto-save is re-enabled from a defer so that a
	// failed or aborted backup can never leave the live server with
	// save-off still in effect.
	if mgr.IsRunning(ctx) {
		_ = mgr.SendCommand(ctx, "say Backup starting...")
		_ = mgr.SendCommand(ctx, "save-all")
		_ = Sleep(ctx, 3)
		_ = mgr.SendCommand(ctx, "save-off")
		_ = Sleep(ctx, 1)

		defer func() {
			// Use a fresh context: the caller's may already be cancelled,
			// and re-enabling auto-save must still be attempted.
			restoreCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			_ = mgr.SendCommand(restoreCtx, "save-on")
		}()
	}

	// Create backup
	output.Info("Creating backup: %s", backupFile)
	var err error
	if exporting {
		err = writeGzip(backupFile, func(w io.Writer) error { return exporter.ExportWorlds(ctx, w) })
	} else {
		err = createTarGz(backupFile, serverDir, worlds)
	}
	if err != nil {
		// Don't leave a half-written archive behind — a later run would
		// otherwise rotate good backups out in favour of a corrupt one.
		_ = os.Remove(backupFile)
		return fmt.Errorf("creating backup archive: %w", err)
	}

	if mgr.IsRunning(ctx) {
		_ = mgr.SendCommand(ctx, "say Backup complete!")
	}

	// Rotate old backups
	rotateBackups(backupDir, maxBackups, output)

	// Print size
	info, err := os.Stat(backupFile)
	if err == nil {
		output.Success("Backup complete: %s (%s)", backupFile, formatSize(info.Size()))
	}

	return nil
}

// findWorldDirs returns the world directories in serverDir: the main world
// named by level-name in server.properties ("world" by default) with its
// legacy _nether and _the_end directories, then any other directory holding
// a level.dat, such as a Multiverse world.
func findWorldDirs(serverDir string) []string {
	level := levelName(serverDir)
	var found []string
	seen := map[string]bool{}
	for _, name := range []string{level, level + "_nether", level + "_the_end"} {
		if info, err := os.Stat(filepath.Join(serverDir, name)); err == nil && info.IsDir() {
			found = append(found, name)
			seen[name] = true
		}
	}

	entries, err := os.ReadDir(serverDir)
	if err != nil {
		return found
	}
	for _, e := range entries { // ReadDir sorts by name
		if seen[e.Name()] {
			continue
		}
		isDir := e.IsDir()
		if !isDir && e.Type()&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(serverDir, e.Name())); err == nil {
				isDir = info.IsDir()
			}
		}
		if !isDir {
			continue
		}
		if _, err := os.Stat(filepath.Join(serverDir, e.Name(), "level.dat")); err == nil {
			found = append(found, e.Name())
		}
	}
	return found
}

// levelName returns level-name from serverDir/server.properties, or "world".
func levelName(serverDir string) string {
	data, err := os.ReadFile(filepath.Join(serverDir, "server.properties"))
	if err != nil {
		return "world"
	}
	name := ""
	for line := range strings.SplitSeq(string(data), "\n") {
		if after, ok := strings.CutPrefix(strings.TrimSpace(line), "level-name="); ok {
			name = strings.TrimSpace(after) // the last one wins, as in Java's Properties
		}
	}
	// A level-name that leaves serverDir is not a directory to back up.
	// "/" passes the Base check (Base("/") is "/") and made the server
	// directory itself, backups included, the world to archive.
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return "world"
	}
	return name
}

// createTarGz writes dirs (relative to baseDir) into a gzipped tar at dest.
func createTarGz(dest, baseDir string, dirs []string) error {
	return writeGzip(dest, func(w io.Writer) error {
		tw := tar.NewWriter(w)
		if err := writeTarEntries(tw, baseDir, dirs); err != nil {
			_ = tw.Close()
			return err
		}
		if err := tw.Close(); err != nil {
			return fmt.Errorf("finalizing tar: %w", err)
		}
		return nil
	})
}

// writeGzip creates dest and gzips into it what fill writes. The writers are
// closed explicitly so that a flush failure surfaces as an error instead of
// silently producing a truncated archive.
func writeGzip(dest string, fill func(io.Writer) error) (err error) {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil && err == nil {
			err = fmt.Errorf("closing backup archive: %w", closeErr)
		}
	}()

	gz := gzip.NewWriter(f)
	if err := fill(gz); err != nil {
		_ = gz.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("finalizing gzip: %w", err)
	}
	return nil
}

func writeTarEntries(tw *tar.Writer, baseDir string, dirs []string) error {
	for _, dir := range dirs {
		// A world may be a link to a folder elsewhere (another disk), which
		// findWorldDirs follows. Walk does not follow its root, so it would
		// archive only the link: walk the folder it names instead, and name
		// the entries after the world.
		dirPath, err := filepath.EvalSymlinks(filepath.Join(baseDir, dir))
		if err != nil {
			return err
		}
		err = filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}

			relPath, err := filepath.Rel(dirPath, path)
			if err != nil {
				return err
			}

			// A link inside a world is archived as a link. Anything else
			// that is not a file or a folder (a named pipe, a socket) is
			// refused before it is opened: opening a named pipe waits for a
			// writer, and the backup would hang with auto-save off.
			link := ""
			switch mode := info.Mode(); {
			case mode&os.ModeSymlink != 0:
				if link, err = os.Readlink(path); err != nil {
					return err
				}
			case !mode.IsRegular() && !mode.IsDir():
				return fmt.Errorf("%s is not a regular file or folder (%v)", path, mode.Type())
			}

			header, err := tar.FileInfoHeader(info, link)
			if err != nil {
				return err
			}
			header.Name = filepath.Join(dir, relPath)

			if err := tw.WriteHeader(header); err != nil {
				return err
			}

			if !info.Mode().IsRegular() {
				return nil
			}

			file, err := os.Open(path)
			if err != nil {
				return err
			}

			_, copyErr := io.Copy(tw, file)
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			return closeErr
		})
		if err != nil {
			return err
		}
	}

	return nil
}

func rotateBackups(backupDir string, maxBackups int, output *ui.UI) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}

	var backups []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "world_") && strings.HasSuffix(e.Name(), ".tar.gz") {
			backups = append(backups, filepath.Join(backupDir, e.Name()))
		}
	}

	// Fewer than one to keep would remove the backup just made (and below
	// zero, slice past the list): keep them all.
	if maxBackups < 1 || len(backups) <= maxBackups {
		return
	}

	sort.Strings(backups) // Sorted by timestamp in name
	toRemove := backups[:len(backups)-maxBackups]
	for _, f := range toRemove {
		_ = os.Remove(f)
	}
	output.Info("Rotated old backups (keeping %d)", maxBackups)
}

func formatSize(bytes int64) string {
	const mb = 1024 * 1024
	if bytes >= mb {
		return fmt.Sprintf("%.1f MB", float64(bytes)/float64(mb))
	}
	return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
}
