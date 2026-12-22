package server

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// EULAURL is the Minecraft EULA the operator agrees to by installing.
const EULAURL = "https://aka.ms/MinecraftEULA"

// AcceptEULA writes eula.txt accepting the Minecraft EULA.
func AcceptEULA(serverDir string) error {
	return EnsureEULA(serverDir, true)
}

// EnsureEULA checks eula.txt. When the EULA is already accepted it returns
// nil. When accept is false and the file does not agree, it returns an error
// that names the EULA and the flag that records agreement. When accept is
// true it writes eula=true atomically. A scan error is returned, so a file
// that could not be read is not treated as declined and rewritten.
func EnsureEULA(serverDir string, accept bool) error {
	path := filepath.Join(serverDir, "eula.txt")
	accepted, err := eulaAccepted(path)
	if err != nil {
		return err
	}
	if accepted {
		return nil
	}
	if !accept {
		return fmt.Errorf("the Minecraft EULA is not accepted. Read %s, then rerun with --accept-eula", EULAURL)
	}
	body := fmt.Sprintf("# By changing the setting below to TRUE you are indicating your agreement to the Minecraft EULA (%s).\n# Written by mc-dad-server.\neula=true\n", EULAURL)
	if err := platform.WriteAtomic(path, []byte(body), 0o644); err != nil {
		return fmt.Errorf("could not write %s to accept the Minecraft EULA (%s): %w", path, EULAURL, err)
	}
	return nil
}

func eulaAccepted(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("could not read %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()

	accepted := false
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(key), "eula") {
			accepted = strings.EqualFold(strings.TrimSpace(value), "true")
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("could not read %s: %w", path, err)
	}
	return accepted, nil
}
