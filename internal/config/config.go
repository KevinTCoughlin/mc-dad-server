package config

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// BedrockPort is the default Geyser/Bedrock cross-play port.
const BedrockPort = 19132

// ServerConfig holds all configuration for a Minecraft server install.
type ServerConfig struct {
	Edition      string `json:"edition"`
	Dir          string `json:"dir"`
	Port         int    `json:"port"`
	Memory       string `json:"memory"`
	ServerType   string `json:"server_type"`
	MOTD         string `json:"motd"`
	MaxPlayers   int    `json:"max_players"`
	Difficulty   string `json:"difficulty"`
	GameMode     string `json:"gamemode"`
	GCType       string `json:"gc_type"`
	Whitelist    bool   `json:"whitelist"`
	ChatFilter   bool   `json:"chat_filter"`
	EnablePlayit bool   `json:"enable_playit"`
	EnableBun    bool   `json:"enable_bun"`
	Version      string `json:"version"`
	PaperBuild   int    `json:"paper_build,omitempty"`
	SessionName  string `json:"session_name"`
	MaxBackups   int    `json:"max_backups"`
	VoteDuration int    `json:"vote_duration"`
	VoteChoices  int    `json:"vote_choices"`

	// ContainerLimit is the cgroup memory limit written by setup-container
	// and generate-compose. Empty means the limit is Memory plus 1 GiB.
	ContainerLimit string `json:"-"`
	// HeapPercent, when set, sizes the JVM with InitialRAMPercentage and
	// MaxRAMPercentage instead of a fixed -Xmx. The percentage is of
	// ContainerLimit. Memory stays a sized value so Validate still accepts it.
	HeapPercent int `json:"-"`

	// PaperExperimental makes generate-compose ask the server image for
	// Paper's experimental channel, which is where alpha builds are published.
	PaperExperimental bool `json:"-"`

	// Generated at runtime
	RCONPassword string `json:"-"`
}

// DefaultConfig returns a ServerConfig with sensible defaults matching install.sh.
func DefaultConfig() *ServerConfig {
	return &ServerConfig{
		Edition:      "java",
		Dir:          "",
		Port:         25565,
		Memory:       "2G",
		ServerType:   "paper",
		MOTD:         "Dads Minecraft Server",
		MaxPlayers:   20,
		Difficulty:   "normal",
		GameMode:     "survival",
		GCType:       "g1gc",
		Whitelist:    true,
		ChatFilter:   true,
		EnablePlayit: true,
		EnableBun:    false,
		Version:      "26.3",
		SessionName:  "minecraft",
		MaxBackups:   5,
		VoteDuration: 30,
		VoteChoices:  5,
	}
}

var (
	validEditions     = map[string]bool{"java": true, "bedrock": true}
	validServerTypes  = map[string]bool{"paper": true, "fabric": true, "vanilla": true}
	validDifficulties = map[string]bool{"peaceful": true, "easy": true, "normal": true, "hard": true}
	validGameModes    = map[string]bool{"survival": true, "creative": true, "adventure": true}
	validGCTypes      = map[string]bool{"g1gc": true, "zgc": true}
)

// memoryPattern matches a JVM heap size such as "2G" or "2048M". The suffix is
// required because computeMemoryMax derives the container memory limit from it.
// At most seven digits: a larger value overflowed the container limit computed
// from it (9223372036854775807G gave -9223372036854775808G).
// motdEscapes accepts a MOTD whose every backslash starts a \uXXXX escape.
// server.properties is read by Java's Properties.load: a trailing backslash
// joined the next property onto the MOTD, and "\user" threw on load.
var motdEscapes = regexp.MustCompile(`^(?:[^\\]|\\u[0-9A-Fa-f]{4})*$`)

var memoryPattern = regexp.MustCompile(`^[1-9]\d{0,6}[MmGg]$`)

// sessionNamePattern restricts the screen session / container name to
// characters that are safe to embed in the generated systemd unit, which puts
// the name inside a shell command.
var sessionNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// hasControlChars reports whether s contains any control character. Values
// carrying one can break out of their line in server.properties, a systemd
// unit, or a shell assignment in the generated start script.
func hasControlChars(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}

// Validate checks that all config values are valid.
func (c *ServerConfig) Validate() error {
	if !validEditions[c.Edition] {
		return fmt.Errorf("invalid edition %q: must be java or bedrock", c.Edition)
	}
	if !validServerTypes[c.ServerType] {
		return fmt.Errorf("invalid server type %q: must be paper, fabric, or vanilla", c.ServerType)
	}
	if !validDifficulties[c.Difficulty] {
		return fmt.Errorf("invalid difficulty %q: must be peaceful, easy, normal, or hard", c.Difficulty)
	}
	if !validGameModes[c.GameMode] {
		return fmt.Errorf("invalid gamemode %q: must be survival, creative, or adventure", c.GameMode)
	}
	gc := strings.ToLower(c.GCType)
	if !validGCTypes[gc] {
		return fmt.Errorf("invalid gc type %q: must be g1gc or zgc", c.GCType)
	}
	c.GCType = gc

	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("invalid port %d: must be 1-65535", c.Port)
	}
	if c.MaxPlayers < 1 {
		return fmt.Errorf("invalid max players %d: must be >= 1", c.MaxPlayers)
	}
	if c.MaxBackups < 1 {
		return fmt.Errorf("invalid max backups %d: must be >= 1", c.MaxBackups)
	}
	if c.Dir == "" {
		return fmt.Errorf("server directory must be set")
	}

	// Free-form values below are interpolated into server.properties, the
	// generated start script, and the systemd/Quadlet units. Reject anything
	// that could terminate the line or argument it lands in.
	if hasControlChars(c.Dir) {
		return fmt.Errorf("server directory must not contain control characters")
	}
	if hasControlChars(c.MOTD) {
		return fmt.Errorf("motd must not contain control characters (newlines would inject server.properties entries)")
	}
	if hasControlChars(c.Version) {
		return fmt.Errorf("version must not contain control characters (newlines would inject .env entries)")
	}
	if !motdEscapes.MatchString(c.MOTD) {
		return fmt.Errorf(`motd may use a backslash only in a \uXXXX escape such as \u00a7 (server.properties reads a lone backslash as an escape)`)
	}
	if !memoryPattern.MatchString(c.Memory) {
		return fmt.Errorf("invalid memory %q: must be a number followed by M or G (e.g. 2G, 2048M)", c.Memory)
	}
	if c.SessionName == "" {
		return fmt.Errorf("session name must be set")
	}
	if !sessionNamePattern.MatchString(c.SessionName) {
		return fmt.Errorf("invalid session name %q: use only letters, digits, dot, dash, or underscore", c.SessionName)
	}

	return nil
}
