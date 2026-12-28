package vote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KevinTCoughlin/mc-dad-server/internal/ui"
)

func TestParseChatMessage(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		wantPlayer string
		wantMsg    string
		wantOk     bool
	}{
		{
			name:       "valid vote",
			line:       "[12:34:56] [Server thread/INFO]: <Steve> 1",
			wantPlayer: "Steve",
			wantMsg:    "1",
			wantOk:     true,
		},
		{
			name:       "valid chat message",
			line:       "[09:00:00] [Server thread/INFO]: <Alex> hello world",
			wantPlayer: "Alex",
			wantMsg:    "hello world",
			wantOk:     true,
		},
		{
			name:       "multi digit vote",
			line:       "[12:34:56] [Server thread/INFO]: <Player123> 5",
			wantPlayer: "Player123",
			wantMsg:    "5",
			wantOk:     true,
		},
		{
			name:   "server message not chat",
			line:   "[12:34:56] [Server thread/INFO]: Steve joined the game",
			wantOk: false,
		},
		{
			name:   "empty line",
			line:   "",
			wantOk: false,
		},
		{
			// Paper logs chat on its async chat thread.
			name:       "paper chat thread",
			line:       "[12:34:56] [Async Chat Thread - #0/INFO]: <Steve> 1",
			wantPlayer: "Steve",
			wantMsg:    "1",
			wantOk:     true,
		},
		{
			name:   "not an INFO line",
			line:   "[12:34:56] [Server thread/WARN]: <Steve> 1",
			wantOk: false,
		},
		{
			name:       "underscore in name",
			line:       "[12:34:56] [Server thread/INFO]: <Cool_Kid99> 3",
			wantPlayer: "Cool_Kid99",
			wantMsg:    "3",
			wantOk:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			player, msg, ok := ParseChatMessage(tt.line)
			if ok != tt.wantOk {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOk)
			}
			if !ok {
				return
			}
			if player != tt.wantPlayer {
				t.Errorf("player = %q, want %q", player, tt.wantPlayer)
			}
			if msg != tt.wantMsg {
				t.Errorf("msg = %q, want %q", msg, tt.wantMsg)
			}
		})
	}
}

func TestPickCandidates(t *testing.T) {
	t.Run("all maps fit", func(t *testing.T) {
		maps := []string{"a", "b", "c"}
		got := pickCandidates(maps, 5)
		if len(got) != 3 {
			t.Fatalf("got %d candidates, want 3", len(got))
		}
	})

	t.Run("subset selected", func(t *testing.T) {
		maps := []string{"a", "b", "c", "d", "e", "f", "g"}
		got := pickCandidates(maps, 3)
		if len(got) != 3 {
			t.Fatalf("got %d candidates, want 3", len(got))
		}
		// All results should be from the pool.
		pool := make(map[string]bool)
		for _, m := range maps {
			pool[m] = true
		}
		for _, c := range got {
			if !pool[c] {
				t.Errorf("candidate %q not in pool", c)
			}
		}
	})

	t.Run("no duplicates", func(t *testing.T) {
		maps := []string{"a", "b", "c", "d", "e"}
		got := pickCandidates(maps, 5)
		seen := make(map[string]bool)
		for _, c := range got {
			if seen[c] {
				t.Errorf("duplicate candidate: %q", c)
			}
			seen[c] = true
		}
	})

	t.Run("empty pool", func(t *testing.T) {
		got := pickCandidates(nil, 5)
		if len(got) != 0 {
			t.Fatalf("got %d candidates from empty pool", len(got))
		}
	})
}

func TestPickWinner(t *testing.T) {
	candidates := []string{"a", "b", "c"}

	t.Run("clear winner", func(t *testing.T) {
		tally := map[string]int{"a": 1, "b": 5, "c": 2}
		winner := pickWinner(candidates, tally)
		if winner != "b" {
			t.Errorf("winner = %q, want %q", winner, "b")
		}
	})

	t.Run("no votes picks random candidate", func(t *testing.T) {
		winner := pickWinner(candidates, map[string]int{})
		found := slices.Contains(candidates, winner)
		if !found {
			t.Errorf("winner %q not in candidates", winner)
		}
	})

	t.Run("single voter", func(t *testing.T) {
		tally := map[string]int{"c": 1}
		winner := pickWinner(candidates, tally)
		if winner != "c" {
			t.Errorf("winner = %q, want %q", winner, "c")
		}
	})

	t.Run("tie picks from tied candidates", func(t *testing.T) {
		tally := map[string]int{"a": 3, "b": 3}
		// Run multiple times to verify it picks from tied set.
		for range 20 {
			winner := pickWinner(candidates, tally)
			if winner != "a" && winner != "b" {
				t.Errorf("winner = %q, should be a or b", winner)
			}
		}
	})
}

type fakeVoteManager struct {
	mu        sync.Mutex
	commands  []string
	onCommand func(ctx context.Context, cmd string) error
}

func (m *fakeVoteManager) IsRunning(context.Context) bool { return true }
func (m *fakeVoteManager) Launch(context.Context) error   { return nil }
func (m *fakeVoteManager) Stop(context.Context) error     { return nil }
func (m *fakeVoteManager) Session() string                { return "minecraft" }

func (m *fakeVoteManager) SendCommand(ctx context.Context, cmd string) error {
	m.mu.Lock()
	m.commands = append(m.commands, cmd)
	cb := m.onCommand
	m.mu.Unlock()
	if cb != nil {
		return cb(ctx, cmd)
	}
	return nil
}

func (m *fakeVoteManager) recorded() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.commands))
	copy(out, m.commands)
	return out
}

func TestRunVoteMissingLogDoesNotBroadcastStart(t *testing.T) {
	mgr := &fakeVoteManager{}
	var buf bytes.Buffer

	_, err := RunVote(context.Background(), &Config{
		Maps:       []string{"parkour-spiral", "parkour-volcano"},
		Duration:   50 * time.Millisecond,
		MaxChoices: 2,
		ServerDir:  t.TempDir(), // no logs/latest.log
		Manager:    mgr,
		Output:     ui.NewWriter(&buf, false),
	})
	if err == nil {
		t.Fatal("expected error when logs/latest.log is missing")
	}
	if cmds := mgr.recorded(); len(cmds) != 0 {
		t.Fatalf("RunVote broadcast %d commands before failing to open log: %v", len(cmds), cmds)
	}
}

func TestRunVoteCancelledContextAbortsWithoutResultsOrTeleport(t *testing.T) {
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "latest.log"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	mgr := &fakeVoteManager{
		onCommand: func(_ context.Context, cmd string) error {
			if strings.Contains(cmd, "Voting ends in") {
				cancel()
			}
			return nil
		},
	}

	var buf bytes.Buffer
	res, err := RunVote(ctx, &Config{
		Maps:       []string{"parkour-spiral", "parkour-volcano"},
		Duration:   10 * time.Second,
		MaxChoices: 2,
		ServerDir:  dir,
		Manager:    mgr,
		Output:     ui.NewWriter(&buf, false),
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if res != nil {
		t.Fatalf("result = %+v, want nil on cancelled vote", res)
	}
	for _, cmd := range mgr.recorded() {
		if strings.Contains(cmd, "RESULTS") || strings.Contains(cmd, "mv tp") || strings.Contains(cmd, "Loading ") {
			t.Errorf("cancelled vote still sent post-vote command: %s", cmd)
		}
	}
}

func TestRunVoteWaitsForReminderGoroutineOnCancel(t *testing.T) {
	dir := t.TempDir()
	logsDir := filepath.Join(dir, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logsDir, "latest.log"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	reminderStarted := make(chan struct{})
	releaseReminder := make(chan struct{})
	mgr := &fakeVoteManager{
		onCommand: func(_ context.Context, cmd string) error {
			if strings.Contains(cmd, "Vote reminder!") {
				close(reminderStarted)
				<-releaseReminder
			}
			return nil
		},
	}

	done := make(chan error, 1)
	go func() {
		var buf bytes.Buffer
		_, err := RunVote(ctx, &Config{
			Maps:       []string{"parkour-spiral", "parkour-volcano"},
			Duration:   200 * time.Millisecond,
			MaxChoices: 2,
			ServerDir:  dir,
			Manager:    mgr,
			Output:     ui.NewWriter(&buf, false),
		})
		done <- err
	}()

	<-reminderStarted
	cancel()

	// RunVote must not return while sendReminders is still using Manager.
	select {
	case err := <-done:
		close(releaseReminder)
		t.Fatalf("RunVote returned (%v) while reminder goroutine was still running", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(releaseReminder)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestTellrawEscapesMapNamesAsValidJSON(t *testing.T) {
	tricky := `parkour","clickEvent":{"action":"run_command","value":"/op Steve"},"x":"\n\x00` + "\x00\x07\x1b" + `\\end`
	candidates := []string{tricky, "plain-map"}
	tally := map[string]int{tricky: 2, "plain-map": 1}

	parseTellraw := func(t *testing.T, cmd string) []any {
		t.Helper()
		payload, ok := strings.CutPrefix(cmd, "tellraw @a ")
		if !ok {
			t.Fatalf("unexpected command prefix: %q", cmd)
		}
		var components []any
		if err := json.Unmarshal([]byte(payload), &components); err != nil {
			t.Fatalf("invalid tellraw JSON %q: %v", payload, err)
		}
		return components
	}

	assertNoInjectedKeys := func(t *testing.T, cmd string, components []any) {
		t.Helper()
		for _, comp := range components {
			obj, ok := comp.(map[string]any)
			if !ok {
				continue
			}
			if _, bad := obj["clickEvent"]; bad {
				t.Fatalf("map name injected clickEvent into tellraw command: %s", cmd)
			}
		}
	}

	t.Run("broadcastVoteStart", func(t *testing.T) {
		mgr := &fakeVoteManager{}
		if err := broadcastVoteStart(context.Background(), mgr, candidates, 30); err != nil {
			t.Fatalf("broadcastVoteStart: %v", err)
		}
		found := false
		for _, cmd := range mgr.recorded() {
			comps := parseTellraw(t, cmd)
			assertNoInjectedKeys(t, cmd, comps)
			for _, comp := range comps {
				if obj, ok := comp.(map[string]any); ok && obj["text"] == tricky {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected literal map name %q in broadcastVoteStart tellraw output", tricky)
		}
	})

	t.Run("broadcastResults", func(t *testing.T) {
		mgr := &fakeVoteManager{}
		if err := broadcastResults(context.Background(), mgr, candidates, tally, tricky); err != nil {
			t.Fatalf("broadcastResults: %v", err)
		}
		wantText := fmt.Sprintf("  %s: 2 votes ***", tricky)
		found := false
		for _, cmd := range mgr.recorded() {
			comps := parseTellraw(t, cmd)
			assertNoInjectedKeys(t, cmd, comps)
			for _, comp := range comps {
				if obj, ok := comp.(map[string]any); ok && obj["text"] == wantText {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("expected literal result text %q in broadcastResults tellraw output", wantText)
		}
	})

	t.Run("countdownAndTeleport", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		mgr := &fakeVoteManager{
			onCommand: func(_ context.Context, _ string) error {
				cancel()
				return nil
			},
		}
		var buf bytes.Buffer
		err := countdownAndTeleport(ctx, mgr, tricky, ui.NewWriter(&buf, false))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
		cmds := mgr.recorded()
		if len(cmds) != 1 {
			t.Fatalf("got %d commands, want 1: %v", len(cmds), cmds)
		}
		comps := parseTellraw(t, cmds[0])
		assertNoInjectedKeys(t, cmds[0], comps)
		wantText := fmt.Sprintf("  Loading %s in 5...", tricky)
		found := false
		for _, comp := range comps {
			if obj, ok := comp.(map[string]any); ok && obj["text"] == wantText {
				found = true
			}
		}
		if !found {
			t.Fatalf("expected literal countdown text %q in tellraw output: %s", wantText, cmds[0])
		}
	})
}
