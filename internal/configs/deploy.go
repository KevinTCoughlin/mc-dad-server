package configs

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/platform"
)

// Deployer writes the embedded config files, templates, and unit files to
// disk. It holds the embedded filesystem explicitly rather than through
// package-level state, so callers pass it the same way they pass a
// CommandRunner or a UI.
type Deployer struct {
	fsys fs.FS
}

// NewDeployer returns a Deployer reading from fsys, which must contain the
// "embedded/" tree (mcdadserver.Embedded in the binary).
func NewDeployer(fsys fs.FS) *Deployer {
	return &Deployer{fsys: fsys}
}

func (d *Deployer) readEmbedded(name string) ([]byte, error) {
	return fs.ReadFile(d.fsys, name)
}

// Deploy writes all embedded config files to the server directory,
// performing template substitution on server.properties.
func (d *Deployer) Deploy(cfg *config.ServerConfig) error {
	// Base configs (server root)
	baseConfigs := []string{"server.properties", "bukkit.yml", "spigot.yml"}
	for _, name := range baseConfigs {
		data, err := d.readEmbedded("embedded/configs/" + name)
		if err != nil {
			return fmt.Errorf("reading embedded %s: %w", name, err)
		}
		dest := filepath.Join(cfg.Dir, name)
		content := string(data)

		if name == "server.properties" {
			content = substituteProperties(content, cfg)
		}

		if err := platform.WriteAtomic(dest, []byte(content), configFileMode(name)); err != nil {
			return fmt.Errorf("writing %s: %w", dest, err)
		}
	}

	// Paper configs go in config/ subdirectory
	configDir := filepath.Join(cfg.Dir, "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return fmt.Errorf("creating config dir: %w", err)
	}

	paperConfigs := []string{"paper-global.yml", "paper-world-defaults.yml"}
	for _, name := range paperConfigs {
		data, err := d.readEmbedded("embedded/configs/" + name)
		if err != nil {
			return fmt.Errorf("reading embedded %s: %w", name, err)
		}
		dest := filepath.Join(configDir, name)
		if err := platform.WriteAtomic(dest, data, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", dest, err)
		}
	}

	// Parkour plugin config (Paper only)
	if cfg.ServerType == "paper" {
		parkourDir := filepath.Join(cfg.Dir, "plugins", "Parkour")
		if err := os.MkdirAll(parkourDir, 0o755); err != nil {
			return fmt.Errorf("creating Parkour config dir: %w", err)
		}
		data, err := d.readEmbedded("embedded/configs/parkour-config.yml")
		if err != nil {
			return fmt.Errorf("reading embedded parkour config: %w", err)
		}
		dest := filepath.Join(parkourDir, "config.yml")
		if err := platform.WriteAtomic(dest, data, 0o644); err != nil {
			return fmt.Errorf("writing %s: %w", dest, err)
		}
	}

	return nil
}

// configFileMode keeps server.properties, which holds the RCON password,
// unreadable by users outside the owner and group. Other configs are not secrets.
func configFileMode(name string) os.FileMode {
	if name == "server.properties" {
		return 0o640
	}
	return 0o644
}

func substituteProperties(content string, cfg *config.ServerConfig) string {
	replacer := strings.NewReplacer(
		"%%MC_PORT%%", fmt.Sprintf("%d", cfg.Port),
		"%%MC_MOTD%%", propertyValue(cfg.MOTD),
		"%%MC_DIFFICULTY%%", cfg.Difficulty,
		"%%MC_GAMEMODE%%", cfg.GameMode,
		"%%MC_MAX_PLAYERS%%", fmt.Sprintf("%d", cfg.MaxPlayers),
		"%%MC_WHITELIST%%", fmt.Sprintf("%v", cfg.Whitelist),
		"%%MC_RCON_PASSWORD%%", propertyValue(cfg.RCONPassword),
	)
	return replacer.Replace(content)
}

// yamlQuote renders s as a YAML double-quoted scalar. A JSON string is one,
// with every quote, backslash and control character escaped: a MOTD of
// `The "Coughlin" Server` or `C:\temp` broke or changed compose.yml.
func yamlQuote(s string) (string, error) {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(b.String(), "\n"), nil
}

// propertyValue makes a free-form string safe to place on the right-hand side
// of a server.properties entry. A control character — a newline above all —
// would end the entry early and let the remainder be read as further
// properties. config.Validate rejects these up front; this is the backstop for
// any caller that skips validation.
func propertyValue(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// DeployBlockedWords writes the embedded blocked words list to the server directory.
func (d *Deployer) DeployBlockedWords(serverDir string) error {
	data, err := d.readEmbedded("embedded/blocked-words.txt")
	if err != nil {
		return fmt.Errorf("reading embedded blocked-words.txt: %w", err)
	}
	return platform.WriteAtomic(filepath.Join(serverDir, "blocked-words.txt"), data, 0o644)
}

// DeployChatSentryConfig writes the ChatSentry config to the plugins directory.
func (d *Deployer) DeployChatSentryConfig(serverDir string) error {
	sentryDir := filepath.Join(serverDir, "plugins", "ChatSentry")
	if err := os.MkdirAll(sentryDir, 0o755); err != nil {
		return err
	}

	data, err := d.readEmbedded("embedded/configs/chatsentry-config.yml")
	if err != nil {
		return fmt.Errorf("reading embedded chatsentry config: %w", err)
	}
	return platform.WriteAtomic(filepath.Join(sentryDir, "config.yml"), data, 0o644)
}

// DeployCompose renders and writes a compose.yml file for Docker / Podman Compose.
func (d *Deployer) DeployCompose(cfg *config.ServerConfig, destDir string) error {
	data, err := d.readEmbedded("embedded/templates/compose.yml.tmpl")
	if err != nil {
		return fmt.Errorf("reading compose.yml template: %w", err)
	}

	tmpl, err := template.New("compose.yml").Funcs(template.FuncMap{"yq": yamlQuote}).Parse(string(data))
	if err != nil {
		return fmt.Errorf("parsing compose.yml template: %w", err)
	}

	serverType := strings.ToUpper(cfg.ServerType)
	jvmMemory, memoryLimit := containerMemory(cfg)

	dest := filepath.Join(destDir, "compose.yml")
	return executeAtomic(tmpl, dest, 0o644, map[string]any{
		"Port":          cfg.Port,
		"BedrockPort":   config.BedrockPort,
		"ServerType":    serverType,
		"Version":       cfg.Version,
		"PaperBuild":    cfg.PaperBuild,
		"PaperChannel":  paperChannel(cfg),
		"Memory":        jvmMemory,
		"MemoryLimit":   memoryLimit,
		"MOTD":          cfg.MOTD,
		"MaxPlayers":    cfg.MaxPlayers,
		"Difficulty":    cfg.Difficulty,
		"GameMode":      cfg.GameMode,
		"Whitelist":     cfg.Whitelist,
		"UseAikarFlags": cfg.GCType == "g1gc",
	})
}

// DeployContainerEnv renders and writes the .env file for Quadlet.
func (d *Deployer) DeployContainerEnv(cfg *config.ServerConfig, destDir string) error {
	if strings.ContainsFunc(cfg.Version, unicode.IsControl) {
		return fmt.Errorf("version must not contain control characters")
	}
	if strings.ContainsFunc(cfg.RCONPassword, unicode.IsControl) {
		return fmt.Errorf("rcon password must not contain control characters")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("creating env dir: %w", err)
	}

	data, err := d.readEmbedded("embedded/templates/container.env.tmpl")
	if err != nil {
		return fmt.Errorf("reading container.env template: %w", err)
	}

	tmpl, err := template.New("container.env").Parse(string(data))
	if err != nil {
		return fmt.Errorf("parsing container.env template: %w", err)
	}

	dest := filepath.Join(destDir, ".env")
	return executeAtomic(tmpl, dest, 0o600, map[string]any{
		"RCONPassword": cfg.RCONPassword,
		"Port":         cfg.Port,
		"BedrockPort":  config.BedrockPort,
		"Version":      cfg.Version,
	})
}

// DeployQuadlet renders and writes the Quadlet systemd unit file.
func (d *Deployer) DeployQuadlet(cfg *config.ServerConfig, envFile, destDir string) error {
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("creating quadlet dir: %w", err)
	}
	jvmMemory, memoryLimit := containerMemory(cfg)
	return d.renderTemplate("minecraft.container.tmpl", filepath.Join(destDir, "minecraft.container"), 0o644, map[string]any{
		"Port":        cfg.Port,
		"BedrockPort": config.BedrockPort,
		"Memory":      jvmMemory,
		"MemoryLimit": memoryLimit,
		"GCType":      cfg.GCType,
		"Difficulty":  cfg.Difficulty,
		"GameMode":    cfg.GameMode,
		"MaxPlayers":  cfg.MaxPlayers,
		"MOTD":        cfg.MOTD,
		"Whitelist":   cfg.Whitelist,
		"EnvFile":     envFile,
	})
}

// AppleContainerPaths locates the files written for the Apple container
// runtime on macOS.
type AppleContainerPaths struct {
	EnvFile    string // .env passed via --env-file
	ScriptPath string // run script launched by the launchd agent
	PlistPath  string // launchd agent plist (~/Library/LaunchAgents/...)
	LogDir     string // launchd stdout/stderr destination
}

// AppleContainerImage is the image tag the Apple container run script uses.
// `container build -t mc-dad-server:latest .` produces it.
const AppleContainerImage = "mc-dad-server:latest"

// DeployAppleContainer renders the run script and launchd agent that manage
// the server under Apple's `container` runtime — the macOS counterpart to
// DeployQuadlet. label is the launchd agent label.
func (d *Deployer) DeployAppleContainer(cfg *config.ServerConfig, p *AppleContainerPaths, label string) error {
	for _, dir := range []string{filepath.Dir(p.ScriptPath), filepath.Dir(p.PlistPath), p.LogDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("creating %s: %w", dir, err)
		}
	}

	jvmMemory, memoryLimit := containerMemory(cfg)
	vars := map[string]any{
		"Label":       label,
		"Image":       AppleContainerImage,
		"Port":        cfg.Port,
		"BedrockPort": config.BedrockPort,
		"Memory":      jvmMemory,
		"MemoryLimit": memoryLimit,
		"GCType":      cfg.GCType,
		"Difficulty":  cfg.Difficulty,
		"GameMode":    cfg.GameMode,
		"MaxPlayers":  cfg.MaxPlayers,
		"MOTD":        cfg.MOTD,
		"Whitelist":   cfg.Whitelist,
		"EnvFile":     p.EnvFile,
		"ScriptPath":  p.ScriptPath,
		"PlistPath":   p.PlistPath,
		"LogDir":      p.LogDir,
	}
	if err := d.renderTemplate("apple-container-run.sh.tmpl", p.ScriptPath, 0o755, vars); err != nil {
		return err
	}
	return d.renderTemplate("apple-container.plist.tmpl", p.PlistPath, 0o644, vars)
}

// shellQuote single-quotes s for safe use as one POSIX shell word.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// systemdQuote double-quotes s as one systemd unit-file value: backslashes
// and double quotes are escaped, and %% stops specifier expansion.
func systemdQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "\n", " ")
	return `"` + r.Replace(s) + `"`
}

// xmlEscape escapes s for safe placement inside an XML element body (such as
// a launchd plist <string> value).
func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// xmlComment makes s safe to place inside an XML comment (<!-- ... -->).
// XML 1.0 §2.5 forbids "--" anywhere in a comment and a trailing "-" before
// "-->"; control characters are replaced with spaces to keep the header clean.
func xmlComment(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "- -")
	}
	if strings.HasSuffix(s, "-") {
		s += " "
	}
	return s
}

// renderTemplate executes embedded/templates/<name> into dest.
func (d *Deployer) renderTemplate(name, dest string, perm os.FileMode, vars map[string]any) error {
	data, err := d.readEmbedded("embedded/templates/" + name)
	if err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	tmpl, err := template.New(name).Option("missingkey=error").
		Funcs(template.FuncMap{"sq": shellQuote, "sdq": systemdQuote, "xml": xmlEscape, "xmlComment": xmlComment}).Parse(string(data))
	if err != nil {
		return fmt.Errorf("parsing %s: %w", name, err)
	}
	if err := executeAtomic(tmpl, dest, perm, vars); err != nil {
		return fmt.Errorf("writing %s: %w", name, err)
	}
	return nil
}

func executeAtomic(tmpl *template.Template, dest string, perm os.FileMode, vars any) error {
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, vars); err != nil {
		return fmt.Errorf("rendering %s: %w", dest, err)
	}
	return platform.WriteAtomic(dest, buf.Bytes(), perm)
}

// paperChannel returns the PAPER_CHANNEL value for the itzg/minecraft-server
// image. The image only selects default-channel builds unless it is told to
// use "experimental", which is where Paper publishes alpha builds.
func paperChannel(cfg *config.ServerConfig) string {
	if cfg.PaperExperimental {
		return "experimental"
	}
	return ""
}

// containerMemory returns the MEMORY value written into the container
// (a fixed heap, or a percentage of the limit) and the container limit.
func containerMemory(cfg *config.ServerConfig) (jvmMemory, limit string) {
	limit = cfg.ContainerLimit
	if limit == "" {
		limit = computeMemoryMax(cfg.Memory)
	}
	if cfg.HeapPercent > 0 {
		return fmt.Sprintf("%d%%", cfg.HeapPercent), limit
	}
	return cfg.Memory, limit
}

// computeMemoryMax adds 1G headroom to the configured memory for JVM overhead.
func computeMemoryMax(memory string) string {
	return config.MemoryLimitForHeap(memory)
}

// DeployStartScript renders and writes the start.sh script.
func (d *Deployer) DeployStartScript(cfg *config.ServerConfig) error {
	return d.renderTemplate("start.sh.tmpl", filepath.Join(cfg.Dir, "start.sh"), 0o750, map[string]any{
		"Memory":    cfg.Memory,
		"GCType":    cfg.GCType,
		"EnableBun": cfg.EnableBun,
	})
}
