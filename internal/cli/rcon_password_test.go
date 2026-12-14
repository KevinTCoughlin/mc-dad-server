package cli

import (
	"regexp"
	"testing"
)

// The password lands in server.properties, container .env files and the
// start script's environment, so it must stay free of shell, YAML and
// properties-file metacharacters.
var rconPasswordShape = regexp.MustCompile(`^[A-Za-z0-9]{24,}$`)

func TestGenerateRCONPasswordShape(t *testing.T) {
	seen := make(map[string]bool)
	for range 100 {
		p := generateRCONPassword()
		if !rconPasswordShape.MatchString(p) {
			t.Fatalf("password %q is not 24+ alphanumeric characters", p)
		}
		if seen[p] {
			t.Fatalf("password %q repeated", p)
		}
		seen[p] = true
	}
}
