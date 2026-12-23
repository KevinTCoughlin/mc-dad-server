package management

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

func TestFindWorldDirs(t *testing.T) {
	dir := t.TempDir()

	// No world dirs yet
	if dirs := findWorldDirs(dir); len(dirs) != 0 {
		t.Errorf("expected no dirs, got %v", dirs)
	}

	// Create some world dirs
	if err := os.Mkdir(filepath.Join(dir, "world"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "world_nether"), 0o755); err != nil {
		t.Fatal(err)
	}

	dirs := findWorldDirs(dir)
	if len(dirs) != 2 {
		t.Fatalf("expected 2 dirs, got %d: %v", len(dirs), dirs)
	}
	if dirs[0] != "world" || dirs[1] != "world_nether" {
		t.Errorf("unexpected dirs: %v", dirs)
	}
}

func TestFindWorldDirs_IgnoresFiles(t *testing.T) {
	dir := t.TempDir()
	// Create "world" as a file, not a directory
	if err := os.WriteFile(filepath.Join(dir, "world"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	if dirs := findWorldDirs(dir); len(dirs) != 0 {
		t.Errorf("expected no dirs (file should be ignored), got %v", dirs)
	}
}

func TestFormatSize(t *testing.T) {
	tests := []struct {
		bytes int64
		want  string
	}{
		{0, "0.0 KB"},
		{1024, "1.0 KB"},
		{512 * 1024, "512.0 KB"},
		{1024 * 1024, "1.0 MB"},
		{5 * 1024 * 1024, "5.0 MB"},
		{1536 * 1024, "1.5 MB"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			if got := formatSize(tt.bytes); got != tt.want {
				t.Errorf("formatSize(%d) = %q, want %q", tt.bytes, got, tt.want)
			}
		})
	}
}

func TestRotateBackups(t *testing.T) {
	dir := t.TempDir()

	// Create 5 backup files
	for _, name := range []string{
		"world_20250101_000000.tar.gz",
		"world_20250102_000000.tar.gz",
		"world_20250103_000000.tar.gz",
		"world_20250104_000000.tar.gz",
		"world_20250105_000000.tar.gz",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Keep 3 — should remove oldest 2
	rotateBackups(dir, 3, ui.New(false))

	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("expected 3 files after rotation, got %d", len(entries))
	}

	// Oldest files should be gone
	for _, removed := range []string{"world_20250101_000000.tar.gz", "world_20250102_000000.tar.gz"} {
		if _, err := os.Stat(filepath.Join(dir, removed)); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed", removed)
		}
	}
}

// recordingManager is a ServerManager that reports itself running and records
// every console command it is asked to send.
type recordingManager struct {
	commands []string
}

func (m *recordingManager) IsRunning(context.Context) bool { return true }

func (m *recordingManager) SendCommand(_ context.Context, cmd string) error {
	m.commands = append(m.commands, cmd)
	return nil
}

func (m *recordingManager) Launch(context.Context) error { return nil }
func (m *recordingManager) Stop(context.Context) error   { return nil }
func (m *recordingManager) Session() string              { return "test" }

func (m *recordingManager) sent(cmd string) bool {
	return slices.Contains(m.commands, cmd)
}

func TestBackupReenablesAutoSave(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "world"), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := &recordingManager{}
	if err := Backup(context.Background(), dir, 3, mgr, ui.New(false)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !mgr.sent("save-off") {
		t.Fatal("expected save-off to be sent")
	}
	if !mgr.sent("save-on") {
		t.Fatal("expected save-on to be sent")
	}
}

func TestBackupReenablesAutoSaveWhenArchivingFails(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "world"), 0o755); err != nil {
		t.Fatal(err)
	}
	// tar cannot archive a socket, so this makes createTarGz fail after
	// auto-save has already been turned off.
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "unix", filepath.Join(dir, "world", "s.sock"))
	if err != nil {
		t.Skipf("unix sockets unavailable: %v", err)
	}
	defer func() { _ = ln.Close() }()

	mgr := &recordingManager{}
	if err := Backup(context.Background(), dir, 3, mgr, ui.New(false)); err == nil {
		t.Fatal("expected the backup to fail")
	}

	if !mgr.sent("save-off") {
		t.Fatalf("expected save-off to be sent, got %v", mgr.commands)
	}
	if !mgr.sent("save-on") {
		t.Fatalf("failed backup left auto-save disabled; sent %v", mgr.commands)
	}

	// The half-written archive must not survive to be rotated in later.
	entries, err := os.ReadDir(filepath.Join(dir, "backups"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected no archive to be left behind, got %v", entries)
	}
}

// exportingManager is a recordingManager whose worlds live elsewhere, as a
// container's do: it implements WorldExporter.
type exportingManager struct {
	recordingManager
	export func(w io.Writer) error
}

func (m *exportingManager) ExportWorlds(_ context.Context, w io.Writer) error { return m.export(w) }

func tarOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBackupArchivesWorldsTheManagerExports(t *testing.T) {
	// In container mode the worlds are in a volume, not the server directory.
	dir := t.TempDir()
	stream := tarOf(t, map[string]string{"./world/level.dat": "lvl", "./parkour/level.dat": "pk"})
	mgr := &exportingManager{export: func(w io.Writer) error {
		_, err := w.Write(stream)
		return err
	}}

	if err := Backup(context.Background(), dir, 3, mgr, ui.New(false)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	archives, _ := filepath.Glob(filepath.Join(dir, "backups", "world_*.tar.gz"))
	if len(archives) != 1 {
		t.Fatalf("expected one archive, got %v", archives)
	}
	f, err := os.Open(archives[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, stream) {
		t.Fatal("archive does not hold the exported worlds")
	}
	if !mgr.sent("save-off") || !mgr.sent("save-on") {
		t.Fatalf("expected save-off then save-on, got %v", mgr.commands)
	}
}

func TestBackupRemovesTheArchiveWhenExportFails(t *testing.T) {
	dir := t.TempDir()
	mgr := &exportingManager{export: func(w io.Writer) error {
		_, _ = w.Write([]byte("partial"))
		return errors.New("container went away")
	}}

	if err := Backup(context.Background(), dir, 3, mgr, ui.New(false)); err == nil {
		t.Fatal("expected the backup to fail")
	}

	if !mgr.sent("save-on") {
		t.Fatalf("failed backup left auto-save disabled; sent %v", mgr.commands)
	}
	if entries, _ := os.ReadDir(filepath.Join(dir, "backups")); len(entries) != 0 {
		t.Fatalf("expected no archive to be left behind, got %v", entries)
	}
}

func TestBackupWithNoWorldsFailsBeforeTouchingTheServer(t *testing.T) {
	dir := t.TempDir()
	mgr := &recordingManager{}

	if err := Backup(context.Background(), dir, 3, mgr, ui.New(false)); err == nil {
		t.Fatal("expected an error when there is nothing to back up")
	}

	if len(mgr.commands) != 0 {
		t.Fatalf("expected no console commands, got %v", mgr.commands)
	}
}

func TestFindWorldDirsFollowsLevelNameAndLevelDat(t *testing.T) {
	dir := t.TempDir()
	props := "motd=hi\nlevel-name=survival\n"
	if err := os.WriteFile(filepath.Join(dir, "server.properties"), []byte(props), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"survival", "survival_nether", "world", "parkour", "plugins"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// parkour is a Multiverse world; world is an empty leftover, plugins no world.
	if err := os.WriteFile(filepath.Join(dir, "parkour", "level.dat"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := findWorldDirs(dir)

	want := []string{"survival", "survival_nether", "parkour"}
	if !slices.Equal(got, want) {
		t.Fatalf("findWorldDirs = %v, want %v", got, want)
	}
}

func TestLevelNameRejectsPathsOutsideTheServerDir(t *testing.T) {
	for props, want := range map[string]string{
		"":                                     "world",
		"level-name=\n":                        "world",
		"level-name=../etc\n":                  "world",
		"level-name=a/b\n":                     "world",
		"level-name=/\n":                       "world",
		"level-name= hub \n":                   "hub",
		"level-name=a\nlevel-name=b\n":         "b",
		"level-name = survival\n":              "survival",
		"level-name:survival\n":                "survival",
		"level-name survival\n":                "survival",
		"level-name=dad\\:world\n":             "dad:world",
		"level-name=world\\=2\n":               "world=2",
		"level-name=surv\\\n  ival\n":          "survival",
		"level-name=caf\\u00e9\n":              "café",
		"level-name=..\\u002fetc\n":            "world",
		"level-name=foo\\u005cbar\n":           "world",
		"level-name=\\u00zz\n":                 "world",
		"#level-name=ignored\nlevel-name=ok\n": "ok",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "server.properties"), []byte(props), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := levelName(dir); got != want {
			t.Errorf("levelName(%q) = %q, want %q", props, got, want)
		}
	}
}

func TestRotateParkourIgnoresAnOutOfRangeState(t *testing.T) {
	for _, state := range []string{"5", "-1", "99999"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "rotation-state.txt"), []byte(state+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		mgr := &recordingManager{}
		if err := RotateParkour(context.Background(), dir, mgr, ui.New(false)); err != nil {
			t.Fatalf("state %s: %v", state, err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "rotation-state.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(string(data)); got != "1" {
			t.Errorf("state %s: next index %s, want 1", state, got)
		}
	}
}

// archiveNames lists the entries of the one backup in dir/backups, each with
// its link target, if any.
func archiveNames(t *testing.T, dir string) map[string]string {
	t.Helper()
	archives, _ := filepath.Glob(filepath.Join(dir, "backups", "world_*.tar.gz"))
	if len(archives) != 1 {
		t.Fatalf("expected one archive, got %v", archives)
	}
	f, err := os.Open(archives[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names[filepath.ToSlash(h.Name)] = h.Linkname
	}
}

// A world kept on another disk, linked into the server directory, is backed
// up: its files, under the world's name. A link inside a world is kept as a
// link. Before, the archive took the link's header and then the folder or
// file it points to as its data, so the backup failed.
func TestBackupFollowsALinkedWorldAndKeepsLinksInIt(t *testing.T) {
	dir := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "world")
	if err := os.MkdirAll(filepath.Join(elsewhere, "region"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "level.dat"), []byte("lvl"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(elsewhere, "level.dat"), filepath.Join(elsewhere, "level.dat_link")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "world")); err != nil {
		t.Fatal(err)
	}

	if err := Backup(context.Background(), dir, 3, &recordingManager{}, ui.New(false)); err != nil {
		t.Fatalf("backing up a linked world: %v", err)
	}
	names := archiveNames(t, dir)
	for _, want := range []string{"world", "world/level.dat", "world/region"} {
		if _, ok := names[want]; !ok {
			t.Errorf("archive lacks %s: %v", want, names)
		}
	}
	if got := names["world/level.dat_link"]; got != filepath.Join(elsewhere, "level.dat") {
		t.Errorf("link in the world archived with target %q, want %q", got, filepath.Join(elsewhere, "level.dat"))
	}
}

// A Multiverse or parkour world symlinked into serverDir (discovered via
// level.dat rather than level-name) must be found and archived just like a
// symlinked primary world.
func TestBackupFollowsALinkedMultiverseWorld(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "world"), 0o755); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(t.TempDir(), "parkour-spiral")
	if err := os.MkdirAll(filepath.Join(elsewhere, "region"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "level.dat"), []byte("pk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(dir, "parkour-spiral")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	got := findWorldDirs(dir)
	if !slices.Contains(got, "parkour-spiral") {
		t.Fatalf("findWorldDirs = %v, want it to include symlinked world parkour-spiral", got)
	}

	if err := Backup(context.Background(), dir, 3, &recordingManager{}, ui.New(false)); err != nil {
		t.Fatalf("backing up with a linked Multiverse world: %v", err)
	}
	names := archiveNames(t, dir)
	for _, want := range []string{"world", "parkour-spiral", "parkour-spiral/level.dat", "parkour-spiral/region"} {
		if _, ok := names[want]; !ok {
			t.Errorf("archive lacks %s: %v", want, names)
		}
	}
}

// A named pipe in a world fails the backup at once. Opening one waits for a
// writer that never comes, so the backup hung with auto-save off.
func TestBackupDoesNotHangOnANamedPipe(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "world"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mkfifo(filepath.Join(dir, "world", "pipe")); err != nil {
		t.Skipf("named pipes unavailable: %v", err)
	}
	mgr := &recordingManager{}
	done := make(chan error, 1)
	go func() { done <- Backup(context.Background(), dir, 3, mgr, ui.New(false)) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected the backup to fail on a named pipe")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("backup hung on a named pipe, with auto-save off")
	}
	if !mgr.sent("save-on") {
		t.Fatalf("failed backup left auto-save disabled; sent %v", mgr.commands)
	}
}

// rotateBackups with a count below 1 removes nothing. Before, 0 removed every
// backup, the new one included, and a negative count panicked.
func TestRotateBackupsKeepsAllForACountBelowOne(t *testing.T) {
	for _, keep := range []int{0, -1} {
		dir := t.TempDir()
		for _, name := range []string{"world_20250101_000000.tar.gz", "world_20250102_000000.tar.gz"} {
			if err := os.WriteFile(filepath.Join(dir, name), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		rotateBackups(dir, keep, ui.New(false))
		if entries, _ := os.ReadDir(dir); len(entries) != 2 {
			t.Errorf("keep %d: %d backups left, want 2", keep, len(entries))
		}
	}
}

// Whatever server.properties holds, the main world's name is one folder
// inside the server directory.
func FuzzLevelName(f *testing.F) {
	for _, s := range []string{"level-name=world\n", "level-name=/\n", "level-name=../x\n", "level-name=a\\\\b\r\n", "level-name= \nlevel-name=..\n", "level-name=\x00\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, props string) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "server.properties"), []byte(props), 0o644); err != nil {
			t.Fatal(err)
		}
		name := levelName(dir)
		if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || filepath.Base(name) != name {
			t.Fatalf("levelName = %q", name)
		}
		if rel, err := filepath.Rel(dir, filepath.Join(dir, name)); err != nil || rel != name {
			t.Fatalf("levelName %q leaves the server directory (%q, %v)", name, rel, err)
		}
	})
}
