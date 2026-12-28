package configs

import (
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	mcdadserver "github.com/KevinTCoughlin/mc-dad-server"

	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
)

// setupTestFS returns a Deployer over the tree the binary embeds, so these tests
// exercise the files that ship.
func setupTestFS(t *testing.T) *Deployer {
	t.Helper()
	return NewDeployer(mcdadserver.Embedded)
}

func TestDeploy(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Port = 25565
	cfg.MOTD = "Test Server"
	cfg.Difficulty = "normal"
	cfg.GameMode = "survival"
	cfg.MaxPlayers = 10
	cfg.Whitelist = true
	cfg.RCONPassword = "testpass123"

	if err := d.Deploy(cfg); err != nil {
		t.Fatalf("d.Deploy() error: %v", err)
	}

	// Check server.properties was written with substitutions
	data, err := os.ReadFile(filepath.Join(dir, "server.properties"))
	if err != nil {
		t.Fatalf("reading server.properties: %v", err)
	}
	content := string(data)

	if strings.Contains(content, "%%MC_PORT%%") {
		t.Error("server.properties still contains %%MC_PORT%% placeholder")
	}
	if !strings.Contains(content, "server-port=25565") {
		t.Error("server.properties missing server-port=25565")
	}
	if !strings.Contains(content, "motd=Test Server") {
		t.Error("server.properties missing motd substitution")
	}
	if !strings.Contains(content, "rcon.password=testpass123") {
		t.Error("server.properties missing rcon password")
	}
	if runtime.GOOS != "windows" {
		info, statErr := os.Stat(filepath.Join(dir, "server.properties"))
		if statErr != nil {
			t.Fatalf("stat server.properties: %v", statErr)
		}
		if info.Mode().Perm() != 0o640 {
			t.Errorf("server.properties mode = %o, want 640 (RCON password is not world-readable)", info.Mode().Perm())
		}
	}

	// Check paper configs in config/ subdir
	for _, name := range []string{"paper-global.yml", "paper-world-defaults.yml"} {
		if _, err := os.Stat(filepath.Join(dir, "config", name)); err != nil {
			t.Errorf("missing config/%s: %v", name, err)
		}
	}

	// Check bukkit.yml and spigot.yml
	for _, name := range []string{"bukkit.yml", "spigot.yml"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}

	// Check parkour config
	parkourCfg := filepath.Join(dir, "plugins", "Parkour", "config.yml")
	if _, err := os.Stat(parkourCfg); err != nil {
		t.Errorf("missing parkour config: %v", err)
	}
}

func TestDeployStartScript(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Memory = "4G"
	cfg.GCType = "zgc"

	if err := d.DeployStartScript(cfg); err != nil {
		t.Fatalf("d.DeployStartScript() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "start.sh"))
	if err != nil {
		t.Fatalf("reading start.sh: %v", err)
	}
	content := string(data)

	if !strings.Contains(content, "4G") {
		t.Error("start.sh missing memory setting")
	}
	if !strings.Contains(content, "-XX:+ExitOnOutOfMemoryError") {
		t.Error("start.sh missing ExitOnOutOfMemoryError")
	}
	if strings.Contains(content, "-XX:+ZGenerational") {
		t.Error("start.sh still passes removed ZGenerational")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "start.sh"))
		if err != nil {
			t.Fatalf("stat start.sh: %v", err)
		}
		if info.Mode().Perm() != 0o750 {
			t.Errorf("start.sh mode = %o, want 750", info.Mode().Perm())
		}
	}
}

func TestDeployCompose(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Port = 25565
	cfg.Memory = "4G"
	cfg.ServerType = "paper"
	cfg.MOTD = "My Test Server"
	cfg.MaxPlayers = 15
	cfg.Difficulty = "hard"
	cfg.GameMode = "creative"
	cfg.GCType = "g1gc"
	cfg.Whitelist = true
	cfg.Version = "26.3"
	cfg.PaperBuild = 237

	if err := d.DeployCompose(cfg, dir); err != nil {
		t.Fatalf("d.DeployCompose() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatalf("reading compose.yml: %v", err)
	}
	content := string(data)

	checks := []struct {
		desc string
		want string
	}{
		{"port mapping", "25565:25565"},
		{"bedrock UDP port", "19132:19132/udp"},
		{"server type uppercase", `TYPE: "PAPER"`},
		{"memory", `MEMORY: "4G"`},
		{"memory limit", `mem_limit: "5G"`},
		{"MOTD", `MOTD: "My Test Server"`},
		{"max players", `MAX_PLAYERS: "15"`},
		{"difficulty", `DIFFICULTY: "hard"`},
		{"game mode", `MODE: "creative"`},
		{"whitelist enabled", `ENABLE_WHITELIST: "true"`},
		{"aikar flags", `USE_AIKAR_FLAGS: "true"`},
		{"volume mount", "minecraft_data:/data"},
		{"volume definition", "minecraft_data:"},
		{"restart policy", "restart: unless-stopped"},
		{"paper version", `VERSION: "26.3"`},
		{"paper build", `PAPER_BUILD: "237"`},
	}
	for _, c := range checks {
		if !strings.Contains(content, c.want) {
			t.Errorf("compose.yml missing %s (%q)", c.desc, c.want)
		}
	}
}

func TestDeployComposePaperChannel(t *testing.T) {
	d := setupTestFS(t)

	render := func(experimental bool) string {
		t.Helper()
		dir := t.TempDir()
		cfg := config.DefaultConfig()
		cfg.Dir = dir
		cfg.Memory = "4G"
		cfg.ServerType = "paper"
		cfg.Version = "26.4"
		cfg.PaperBuild = 62
		cfg.PaperExperimental = experimental
		if err := d.DeployCompose(cfg, dir); err != nil {
			t.Fatalf("d.DeployCompose() error: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
		if err != nil {
			t.Fatalf("reading compose.yml: %v", err)
		}
		return string(data)
	}

	if got := render(false); strings.Contains(got, "PAPER_CHANNEL") {
		t.Errorf("compose.yml sets PAPER_CHANNEL without an alpha build:\n%s", got)
	}
	got := render(true)
	for _, want := range []string{`PAPER_BUILD: "62"`, `PAPER_CHANNEL: "experimental"`, `MEMORY: "4G"`} {
		if !strings.Contains(got, want) {
			t.Errorf("compose.yml missing %q:\n%s", want, got)
		}
	}
}

func TestDeployComposeZGC(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.GCType = "zgc"

	if err := d.DeployCompose(cfg, dir); err != nil {
		t.Fatalf("d.DeployCompose() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatalf("reading compose.yml: %v", err)
	}

	// With ZGC, Aikar flags should be disabled.
	if !strings.Contains(string(data), `USE_AIKAR_FLAGS: "false"`) {
		t.Error("compose.yml should have USE_AIKAR_FLAGS false for ZGC")
	}
}

func TestDeployContainerEnv(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Port = 25565
	cfg.RCONPassword = "secret123"
	cfg.Version = "1.21.4"

	if err := d.DeployContainerEnv(cfg, dir); err != nil {
		t.Fatalf("d.DeployContainerEnv() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, ".env"))
	if err != nil {
		t.Fatalf("reading .env: %v", err)
	}
	content := string(data)

	checks := []struct {
		desc string
		want string
	}{
		{"rcon password", "RCON_PASSWORD=secret123"},
		{"port", "PORT=25565"},
		{"bedrock port", "BEDROCK_PORT=19132"},
		{"version", "MC_VERSION=1.21.4"},
	}
	for _, c := range checks {
		if !strings.Contains(content, c.want) {
			t.Errorf(".env missing %s (%q)", c.desc, c.want)
		}
	}

	// Verify template placeholders are not present
	if strings.Contains(content, "{{") {
		t.Error(".env still contains unsubstituted template placeholders")
	}
}

func TestDeployContainerEnvRejectsControlChars(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		mutate  func(*config.ServerConfig)
		wantErr string
	}{
		{
			name:    "version with newline",
			mutate:  func(c *config.ServerConfig) { c.Version = "1.21.4\nRCON_PASSWORD=injected" },
			wantErr: "version must not contain control characters",
		},
		{
			name:    "version with carriage return",
			mutate:  func(c *config.ServerConfig) { c.Version = "1.21.4\rPORT=1234" },
			wantErr: "version must not contain control characters",
		},
		{
			name:    "rcon password with newline",
			mutate:  func(c *config.ServerConfig) { c.RCONPassword = "secret\nMC_VERSION=evil" },
			wantErr: "rcon password must not contain control characters",
		},
	}

	d := setupTestFS(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			cfg := config.DefaultConfig()
			cfg.Dir = dir
			cfg.RCONPassword = "secret"
			cfg.Version = "1.21.4"
			tt.mutate(cfg)

			err := d.DeployContainerEnv(cfg, dir)
			if err == nil {
				data, _ := os.ReadFile(filepath.Join(dir, ".env"))
				t.Fatalf("expected error from DeployContainerEnv, wrote:\n%s", data)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.wantErr)
			}
			if _, statErr := os.Stat(filepath.Join(dir, ".env")); !os.IsNotExist(statErr) {
				t.Fatalf(".env should not be written on error (stat err: %v)", statErr)
			}
		})
	}
}

func TestDeployQuadlet(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Port = 25565
	cfg.Memory = "4G"
	cfg.GCType = "g1gc"

	cfg.MOTD = `Dad's "100%" server`
	envFile := "/home/user/.config/mc-dad-server/.env"

	if err := d.DeployQuadlet(cfg, envFile, dir); err != nil {
		t.Fatalf("d.DeployQuadlet() error: %v", err)
	}

	data, err := os.ReadFile(filepath.Join(dir, "minecraft.container"))
	if err != nil {
		t.Fatalf("reading minecraft.container: %v", err)
	}
	content := string(data)

	checks := []struct {
		desc string
		want string
	}{
		{"java port", "25565:25565/tcp"},
		{"bedrock port", "19132:19132/udp"},
		{"memory env", "MEMORY=4G"},
		{"memory max", "MemoryMax=5G"},
		{"gc type env", "GC_TYPE=g1gc"},
		{"port env", "Environment=PORT=25565"},
		{"motd env quoted", `Environment="MOTD=Dad's \"100%%\" server"`},
		{"difficulty env", `Environment="DIFFICULTY=`},
		{"env file", "EnvironmentFile=" + envFile},
		{"unit description", "Minecraft Paper Server"},
		{"cpu quota comment", "CPUQuota: 200% = 2 CPU cores"},
	}
	for _, c := range checks {
		if !strings.Contains(content, c.want) {
			t.Errorf("minecraft.container missing %s (%q)", c.desc, c.want)
		}
	}
	// Single-file config binds crash Paper (it rewrites them by atomic rename).
	if strings.Contains(content, "server.properties:") || strings.Contains(content, "paper-global.yml:") {
		t.Error("minecraft.container must not bind-mount config files")
	}
}

func TestDeployContainerMemoryPercentage(t *testing.T) {
	d := setupTestFS(t)
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.Memory = "6G"
	cfg.ContainerLimit = "6G"
	cfg.HeapPercent = 75
	cfg.GCType = "g1gc"

	if err := d.DeployCompose(cfg, dir); err != nil {
		t.Fatal(err)
	}
	compose, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(compose), `MEMORY: "75%"`) || !strings.Contains(string(compose), `mem_limit: "6G"`) {
		t.Fatalf("compose.yml = %s", compose)
	}
	if strings.Contains(string(compose), `MEMORY: "6G"`) {
		t.Fatalf("compose.yml used the limit as a fixed heap: %s", compose)
	}

	if err := d.DeployQuadlet(cfg, "/tmp/mc.env", dir); err != nil {
		t.Fatal(err)
	}
	unit, err := os.ReadFile(filepath.Join(dir, "minecraft.container"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(unit), "MEMORY=75%%") || !strings.Contains(string(unit), "MemoryMax=6G") {
		t.Fatalf("quadlet = %s", unit)
	}

	paths := AppleContainerPaths{
		EnvFile:    "/tmp/mc.env",
		ScriptPath: filepath.Join(dir, "run.sh"),
		PlistPath:  filepath.Join(dir, "agent.plist"),
		LogDir:     filepath.Join(dir, "logs"),
	}
	if err := d.DeployAppleContainer(cfg, &paths, "com.example.mc"); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(paths.ScriptPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(script), "-e MEMORY='75%'") || !strings.Contains(string(script), "-m 6G") {
		t.Fatalf("run script = %s", script)
	}
}

func TestComputeMemoryMax(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"2G", "3G"},
		{"4G", "5G"},
		{"8G", "9G"},
		{"512M", "1536M"},
		{"1024M", "2048M"},
		{"", "3G"},
		{"bad", "3G"},
	}
	for _, tt := range tests {
		got := computeMemoryMax(tt.input)
		if got != tt.want {
			t.Errorf("computeMemoryMax(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestSubstitutePropertiesNeutralizesControlChars(t *testing.T) {
	t.Parallel()

	cfg := &config.ServerConfig{
		Port:         25565,
		MOTD:         "Welcome\nrcon.password=hacked\nop-permission-level=4",
		Difficulty:   "normal",
		GameMode:     "survival",
		MaxPlayers:   20,
		RCONPassword: "secret",
	}

	got := substituteProperties("motd=%%MC_MOTD%%\nrcon.password=%%MC_RCON_PASSWORD%%\n", cfg)

	// The injected text must stay on the motd line rather than becoming its
	// own property entries.
	for _, line := range strings.Split(got, "\n") {
		if strings.HasPrefix(line, "rcon.password=") && line != "rcon.password=secret" {
			t.Fatalf("MOTD injected a property line: %q", line)
		}
		if strings.HasPrefix(line, "op-permission-level=") {
			t.Fatalf("MOTD injected a property line: %q", line)
		}
	}
	if !strings.Contains(got, "motd=Welcome rcon.password=hacked op-permission-level=4") {
		t.Fatalf("unexpected motd line in:\n%s", got)
	}
}

func TestDeployAppleContainer(t *testing.T) {
	d := setupTestFS(t)

	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Port = 25565
	cfg.Memory = "4G"
	cfg.GCType = "zgc"
	cfg.MOTD = "Dad's \"best\" $server"
	cfg.Difficulty = "hard"

	paths := AppleContainerPaths{
		EnvFile:    "/Users/dad/.config/mc-dad-server/.env",
		ScriptPath: filepath.Join(dir, "bin", "run-container.sh"),
		PlistPath:  filepath.Join(dir, "LaunchAgents", "com.example.mc.plist"),
		LogDir:     filepath.Join(dir, "Logs"),
	}
	if err := d.DeployAppleContainer(cfg, &paths, "com.example.mc"); err != nil {
		t.Fatalf("DeployAppleContainer() error: %v", err)
	}

	script, err := os.ReadFile(paths.ScriptPath)
	if err != nil {
		t.Fatalf("reading run script: %v", err)
	}
	if info, _ := os.Stat(paths.ScriptPath); info.Mode().Perm()&0o100 == 0 && runtime.GOOS != "windows" {
		t.Errorf("run script not executable: %v", info.Mode())
	}
	for _, want := range []string{
		"exec container run --progress none --name \"${NAME}\"",
		"-p 25565:25565/tcp",
		"-p 19132:19132/udp",
		"-p 127.0.0.1:25575:25575/tcp",
		"-v minecraft-worlds:/minecraft/worlds",
		"--env-file '" + paths.EnvFile + "'",
		"-e MEMORY='4G'",
		"-e GC_TYPE='zgc'",
		"-e DIFFICULTY='hard'",
		`-e MOTD='Dad'\''s "best" $server'`,
		"-e RCON_PORT=25575",
		"-m 5G",
		"--cap-drop ALL",
		`IMAGE="mc-dad-server:latest"`,
	} {
		if !strings.Contains(string(script), want) {
			t.Errorf("run script missing %q", want)
		}
	}
	if strings.Contains(string(script), ":Z") {
		t.Error("run script must not use SELinux :Z labels (unsupported by Apple container)")
	}
	if strings.Contains(string(script), "server.properties:") {
		t.Error("run script must not bind-mount config files (Paper rewrites them in place)")
	}

	plist, err := os.ReadFile(paths.PlistPath)
	if err != nil {
		t.Fatalf("reading plist: %v", err)
	}
	for _, want := range []string{
		"<string>com.example.mc</string>",
		"<string>" + paths.ScriptPath + "</string>",
		"<key>SuccessfulExit</key>",
		paths.LogDir + "/minecraft-container.log",
	} {
		if !strings.Contains(string(plist), want) {
			t.Errorf("plist missing %q", want)
		}
	}
	if strings.Contains(string(script)+string(plist), "{{") {
		t.Error("unsubstituted template placeholders")
	}
}

func TestDeployComposeQuotesTheMOTD(t *testing.T) {
	d := setupTestFS(t)
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.MOTD = `The "Coughlin" Server \u00a7a`

	if err := d.DeployCompose(cfg, dir); err != nil {
		t.Fatalf("d.DeployCompose() error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if want := `MOTD: "The \"Coughlin\" Server \\u00a7a"`; !strings.Contains(string(data), want) {
		t.Errorf("compose.yml lacks %s:\n%s", want, data)
	}
}

func TestDeployAppleContainerEscapesPlistXML(t *testing.T) {
	d := setupTestFS(t)

	subdir := "Mom & Dad <mc>"
	if runtime.GOOS == "windows" {
		subdir = "Mom & Dad 'mc'"
	}
	dir := filepath.Join(t.TempDir(), subdir)
	cfg := config.DefaultConfig()
	paths := AppleContainerPaths{
		EnvFile:    filepath.Join(dir, ".env"),
		ScriptPath: filepath.Join(dir, "bin", "run-container.sh"),
		PlistPath:  filepath.Join(dir, "LaunchAgents", "com.example.mc.plist"),
		LogDir:     filepath.Join(dir, "Logs"),
	}
	if err := d.DeployAppleContainer(cfg, &paths, "com.example.mc"); err != nil {
		t.Fatalf("DeployAppleContainer() error: %v", err)
	}

	data, err := os.ReadFile(paths.PlistPath)
	if err != nil {
		t.Fatalf("reading plist: %v", err)
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	var stringsFound []string
	var inString bool
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("generated Apple container plist is not valid XML: %v\n%s", err, data)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			inString = tok.Name.Local == "string"
		case xml.EndElement:
			inString = false
		case xml.CharData:
			if inString {
				stringsFound = append(stringsFound, string(tok))
			}
		}
	}
	foundScript := false
	for _, s := range stringsFound {
		if s == paths.ScriptPath {
			foundScript = true
		}
	}
	if !foundScript {
		t.Errorf("decoded XML strings = %q, want %q", stringsFound, paths.ScriptPath)
	}
}

func TestDeployComposeQuotesVersion(t *testing.T) {
	d := setupTestFS(t)
	dir := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Dir = dir
	cfg.ServerType = "vanilla"
	cfg.Version = "1.21.4\"\n      RCON_PASSWORD: \"injected"

	if err := d.DeployCompose(cfg, dir); err != nil {
		t.Fatalf("d.DeployCompose() error: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	want := `VERSION: "1.21.4\"\n      RCON_PASSWORD: \"injected"`
	if !strings.Contains(content, want) {
		t.Errorf("compose.yml did not YAML-quote VERSION:\n%s", content)
	}
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "RCON_PASSWORD:") {
			t.Fatalf("VERSION injected a separate YAML environment key:\n%s", content)
		}
	}
}

func TestDeployAppleContainerPlistValidXMLWithDoubleHyphenPath(t *testing.T) {
	d := setupTestFS(t)

	dir := filepath.Join(t.TempDir(), "mc--server")
	cfg := config.DefaultConfig()
	paths := AppleContainerPaths{
		EnvFile:    filepath.Join(dir, ".env"),
		ScriptPath: filepath.Join(dir, "bin", "run-container.sh"),
		PlistPath:  filepath.Join(dir, "LaunchAgents", "com.example--mc.plist"),
		LogDir:     filepath.Join(dir, "Logs"),
	}
	if err := d.DeployAppleContainer(cfg, &paths, "com.example--mc"); err != nil {
		t.Fatalf("DeployAppleContainer() error: %v", err)
	}

	data, err := os.ReadFile(paths.PlistPath)
	if err != nil {
		t.Fatalf("reading plist: %v", err)
	}
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("generated Apple container plist is not valid XML: %v\n%s", err, data)
		}
		if comment, ok := tok.(xml.Comment); ok {
			if strings.Contains(string(comment), "--") || strings.HasSuffix(string(comment), "-") {
				t.Fatalf("XML comment contains illegal '--' or trailing '-' per XML 1.0 §2.5: %q", string(comment))
			}
		}
	}
}
