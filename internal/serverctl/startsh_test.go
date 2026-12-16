package serverctl

import (
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	mcdadserver "github.com/KevinTCoughlin/mc-dad-server"
	"github.com/KevinTCoughlin/mc-dad-server/internal/config"
	"github.com/KevinTCoughlin/mc-dad-server/internal/configs"
)

// The Bun sidecar gets its RCON password from start.sh, which reads
// server.properties with awk. These tests run that code with every sh and
// awk on the machine and compare it with propertyValue, which matches
// java.util.Properties.load.

// hostilePropertyFiles are files that a simple line match reads wrongly,
// plus passwords that would do harm if the shell evaluated them.
var hostilePropertyFiles = []string{
	"rcon.password=$(touch pwned)\n",
	"rcon.password=`touch pwned`\n",
	"rcon.password=${HOME}$PATH\n",
	"rcon.password=* ? [a]\n",
	"rcon.password=-n\n",
	"rcon.password=-e \\\\n\n",
	"rcon.password=%s%n%%\n",
	"rcon.password='\"; touch pwned; \"'\n",
	"rcon.password=a b  c\t\n",
	"rcon.password=\\ \\ \n",
	"rcon.password=ends in a newline\\n\n",
	"rcon.password=\\n\\n\n",
	"rcon.password=cr\\r\n",
	"rcon.password=tab\\tform\\ffeed\n",
	"rcon.password=x\\\\\\\n  y\n",
	"rcon.password=x\\\\\\\\\n  y=z\n",
	"rcon.password=a\\\r\n  b\r\n",
	"rcon.password=a\\\r  b\r",
	"rcon.password=old\rrcon.password=new\r",
	"rcon.password=old\r\rrcon.password=new",
	"rcon.password=one\nrcon.password=two",
	"rcon.password=old\n\\\nrcon.password=new\n",
	"rcon.password=keep\\\n\nrcon.password\n",
	"rcon.password",
	"rcon.password\\",
	"rcon.password=cut short\\",
	"rcon.pass\\\n  word=split key\n",
	"rcon\\ password=space key\nrcon.password=real\n",
	"rcon.passwor\\u0064=escaped key\n",
	"\f\t rcon.password\f\f=\f value\n",
	"rcon.password=:=x\n",
	"rcon.password :=x\n",
	"rcon.password\t \t:\t x\n",
	"rcon.password==x\n",
	"rcon.password\\==x\n",
	"=rcon.password=x\n",
	"rcon.password=\\uD83D\n",
	"rcon.password=\\uDE00\\uD83D\n",
	"rcon.password=\\uD83D\\u0041\n",
	"rcon.password=\\uD83Dx\\uDE00\n",
	"rcon.password=\\uD83D\\uDE0\n",
	"rcon.password=\\u00E9\\u20AC\\u0041\\u007f\\u0080\\u07ff\\u0800\\uffff\n",
	"rcon.password=\\u12\n",
	"motd=\\uzzzz\nrcon.password=other key is malformed\n",
	"rcon.password=raw \xff\xfe\xc3 bytes \xc3\xa9\n",
	"rcon.password=\xc3\\\n",
	// bash 5.3 aborted on this one in a UTF-8 locale.
	"\trcon.password = \xc3\\\\\n\nmotd \n",
	"#rcon.password=nope\n  !rcon.password=nope\n\\\n#nope\n",
	"rcon.password=a\\\n#not a comment\n",
	"rcon.password=a\\\n   \n#comment\n",
	"\n\n\r\n\r",
	"",
}

// randomPropertyFile builds a server.properties from pieces that stress the
// parser: separators, escapes, continuations, comments and line breaks.
func randomPropertyFile(r *rand.Rand) string {
	pick := func(s []string) string { return s[r.IntN(len(s))] }
	indents := []string{"", "", "", " ", "\t", "\f", "  \t"}
	keys := []string{
		"rcon.password", "rcon.password", "rcon.password", `rcon\.password`,
		`rcon.passwor\u0064`, "rcon.pass\\\n  word", "rcon.password.old", "rcon",
		"motd", `rcon\ password`, `rcon.password\=`, "",
	}
	seps := []string{"=", "=", ":", " ", "\t", "\f", " = ", "  :  ", "==", "=:", ":=", " =\t", ""}
	pieces := []string{
		"a", "Z", "0", "hunter2", " ", "  ", "\t", "\f", `\`, `\\`, `\=`, "=",
		":", `\:`, "#", "!", `\#`, `\!`, `\ `, `\t`, `\n`, `\r`, `\f`, `\a`,
		`\u00e9`, `\u00E9`, `\u20ac`, `\uD83D\uDE00`, `\ud83d`, `\uDE00`,
		`\uD83D\u0041`, `\u12`, `\uzz12`, "é", "\xff", "\xc3", "$", "`", `"`,
		"'", "$(id)", "*", "%s", "-n", "\\\n", "\\\r\n", "\\\r", "\\\n  #x",
		"\\\n\n", `\\` + "\n",
	}
	breaks := []string{"\n", "\n", "\n", "\r\n", "\r", "\\\n", "\n\n", ""}

	var b strings.Builder
	for range 1 + r.IntN(5) {
		b.WriteString(pick(indents))
		switch r.IntN(10) {
		case 0:
			b.WriteString(pick([]string{"#", "!"}))
			b.WriteString(pick(keys))
			b.WriteString(pick(pieces))
		case 1:
			b.WriteString(pick(indents))
		default:
			b.WriteString(pick(keys))
			b.WriteString(pick(seps))
			for range r.IntN(8) {
				b.WriteString(pick(pieces))
			}
		}
		b.WriteString(pick(breaks))
	}
	return b.String()
}

// renderStartScript renders start.sh as install writes it.
func renderStartScript(t *testing.T, enableBun bool) string {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Dir = t.TempDir()
	cfg.EnableBun = enableBun
	if err := configs.NewDeployer(mcdadserver.Embedded).DeployStartScript(cfg); err != nil {
		t.Fatalf("DeployStartScript: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(cfg.Dir, "start.sh"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// passwordFunctions returns the server_property and rcon_password
// functions cut from the rendered start.sh, and checks that the sidecar
// gets its password from them.
func passwordFunctions(t *testing.T, script string) string {
	t.Helper()
	var out []string
	want := map[string]bool{"server_property() {": true, "rcon_password() {": true}
	in := false
	for _, line := range strings.Split(script, "\n") {
		switch {
		case want[line]:
			delete(want, line)
			in = true
			out = append(out, line)
		case in:
			out = append(out, line)
			in = line != "}"
		}
	}
	if len(want) > 0 || in {
		t.Fatalf("start.sh is missing complete functions: %v", want)
	}
	if !strings.Contains(script, "\n    rcon_password\n") || !strings.Contains(script, `"RCON_PASSWORD=$RCON_PASS"`) {
		t.Fatal("start.sh does not pass rcon_password's RCON_PASS to the sidecar")
	}
	return strings.Join(out, "\n") + "\n"
}

type tool struct {
	name string
	argv []string
}

// findTools returns the installed commands among candidates, one per real
// binary. A candidate "busybox X" runs X from busybox.
func findTools(candidates ...string) []tool {
	var out []tool
	seen := map[string]bool{}
	for _, c := range candidates {
		argv := strings.Fields(c)
		path, err := exec.LookPath(argv[0])
		if err != nil {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			resolved = path
		}
		id := resolved + " " + strings.Join(argv[1:], " ")
		if argv[0] == "busybox" {
			id = c // busybox applets are often symlinks to one binary
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, tool{name: strings.ReplaceAll(c, " ", "-"), argv: append([]string{path}, argv[1:]...)})
	}
	return out
}

// awkShim returns a directory whose awk runs a.
func awkShim(t *testing.T, a tool) string {
	t.Helper()
	dir := t.TempDir()
	quoted := make([]string, len(a.argv))
	for i, s := range a.argv {
		quoted[i] = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	shim := "#!/bin/sh\nexec " + strings.Join(quoted, " ") + ` "$@"` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "awk"), []byte(shim), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// utf8Locale returns a UTF-8 locale, the usual one for a server. bash
// treats text differently in one, and has crashed on a password there.
func utf8Locale() string {
	if runtime.GOOS == "darwin" {
		return "en_US.UTF-8"
	}
	return "C.UTF-8"
}

// readWithShell runs the start.sh password functions under sh with awk on
// each file and returns what RCON_PASS held. Every file gets its own
// directory, as rcon_password reads ./server.properties.
func readWithShell(t *testing.T, funcs string, sh, awk tool, files []string) []string {
	t.Helper()
	dir := t.TempDir()
	var list strings.Builder
	for i, f := range files {
		d := filepath.Join(dir, fmt.Sprint(i))
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "server.properties"), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
		list.WriteString(d + "\n")
	}
	listFile := filepath.Join(dir, "list")
	if err := os.WriteFile(listFile, []byte(list.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	driver := funcs + "while IFS= read -r d; do\n(\ncd \"$d\" || exit 1\nrcon_password\n" +
		"printf '%s' \"$RCON_PASS\" > out\n) || exit 1\ndone < \"$1\"\n"
	driverFile := filepath.Join(dir, "driver.sh")
	if err := os.WriteFile(driverFile, []byte(driver), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), sh.argv[0], append(sh.argv[1:], driverFile, listFile)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"PATH="+awkShim(t, awk)+string(os.PathListSeparator)+os.Getenv("PATH"),
		"LC_ALL="+utf8Locale())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s with %s: %v\n%s", sh.name, awk.name, err, out)
	}
	got := make([]string, len(files))
	for i := range files {
		d := filepath.Join(dir, fmt.Sprint(i))
		data, err := os.ReadFile(filepath.Join(d, "out"))
		if err != nil {
			t.Fatal(err)
		}
		got[i] = string(data)
		if _, err := os.Stat(filepath.Join(d, "pwned")); err == nil {
			t.Errorf("%s with %s ran a command from %q", sh.name, awk.name, files[i])
		}
	}
	return got
}

// expected is what the server would use: propertyValue's answer. A
// missing key or a file the server cannot load gives an empty password.
func expected(file string) string {
	v, _ := propertyValue(file, "rcon.password")
	return v
}

func compare(t *testing.T, label string, files, got []string) {
	t.Helper()
	failures := 0
	for i, f := range files {
		if want := expected(f); got[i] != want {
			t.Errorf("%s: file %q: start.sh read %q, server uses %q", label, f, got[i], want)
			failures++
			if failures == 10 {
				t.Fatalf("%s: stopping after %d mismatches", label, failures)
			}
		}
	}
}

func shellsAndAwks(t *testing.T) (shells, awks []tool) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("start.sh does not run on Windows")
	}
	shells = findTools("sh", "dash", "bash", "busybox sh", "ksh", "mksh")
	awks = findTools("awk", "gawk", "mawk", "nawk", "original-awk", "bwk-awk", "busybox awk")
	if len(shells) == 0 || len(awks) == 0 {
		t.Skip("no sh or awk installed")
	}
	return shells, awks
}

// TestStartScriptReadsRCONPasswordLikeTheServer runs the known and hostile
// files under every shell and awk pair.
func TestStartScriptReadsRCONPasswordLikeTheServer(t *testing.T) {
	shells, awks := shellsAndAwks(t)
	funcs := passwordFunctions(t, renderStartScript(t, true))
	files := append([]string(nil), hostilePropertyFiles...)
	for _, tt := range rconPasswordCases {
		files = append(files, tt.props)
		if expected(tt.props) != tt.want {
			t.Fatalf("propertyValue(%q) disagrees with the table", tt.props)
		}
	}
	for _, sh := range shells {
		for _, awk := range awks {
			t.Run(sh.name+"/"+awk.name, func(t *testing.T) {
				t.Parallel()
				compare(t, sh.name+" with "+awk.name, files, readWithShell(t, funcs, sh, awk, files))
			})
		}
	}
}

// TestStartScriptReadsRandomPropertiesLikeTheServer compares start.sh with
// propertyValue on seeded random files, with each awk.
func TestStartScriptReadsRandomPropertiesLikeTheServer(t *testing.T) {
	shells, awks := shellsAndAwks(t)
	funcs := passwordFunctions(t, renderStartScript(t, true))
	n := 3000
	if testing.Short() {
		n = 300
	}
	r := rand.New(rand.NewPCG(122, 2026))
	files := make([]string, 0, n)
	for len(files) < n {
		f := randomPropertyFile(r)
		// The environment cannot hold a NUL, so no password can have one.
		if strings.ContainsRune(f, 0) || strings.ContainsRune(expected(f), 0) {
			continue
		}
		files = append(files, f)
	}
	for _, awk := range awks {
		t.Run(awk.name, func(t *testing.T) {
			t.Parallel()
			compare(t, shells[0].name+" with "+awk.name, files, readWithShell(t, funcs, shells[0], awk, files))
		})
	}
}

// TestStartScriptPassesRCONPasswordToSidecar runs the whole start.sh under
// bash with a stand-in java and sidecar, and checks the password the
// sidecar gets in RCON_PASSWORD.
func TestStartScriptPassesRCONPasswordToSidecar(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("start.sh does not run on Windows")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	script := renderStartScript(t, true)
	files := append([]string(nil), hostilePropertyFiles...)
	for _, tt := range rconPasswordCases {
		files = append(files, tt.props)
	}
	for i, f := range files {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			out := filepath.Join(dir, "sidecar-password")
			writeFile := func(name, data string, perm os.FileMode) {
				t.Helper()
				p := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(data), perm); err != nil {
					t.Fatal(err)
				}
			}
			writeFile("start.sh", script, 0o755)
			writeFile("server.properties", f, 0o600)
			// The sidecar records its password; java waits for it, so
			// start.sh does not stop the sidecar before it has run.
			writeFile("bun-scripts/mc-dad-admin", "#!/bin/sh\nprintf '%s' \"$RCON_PASSWORD\" > \"$SIDECAR_OUT.tmp\" && mv \"$SIDECAR_OUT.tmp\" \"$SIDECAR_OUT\"\n", 0o755)
			writeFile("jdk/bin/java", "#!/bin/sh\ni=0\nwhile [ ! -e \"$SIDECAR_OUT\" ] && [ $i -lt 1000 ]; do sleep 0.01; i=$((i+1)); done\n", 0o755)

			cmd := exec.CommandContext(t.Context(), bash, filepath.Join(dir, "start.sh"))
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "LC_ALL="+utf8Locale(), "JAVA_HOME="+filepath.Join(dir, "jdk"), "SIDECAR_OUT="+out, "RCON_PASSWORD=")
			cmd.WaitDelay = 5 * time.Second
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("start.sh: %v\n%s", err, b)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("sidecar did not run: %v", err)
			}
			if want := expected(f); string(got) != want {
				t.Errorf("file %q: sidecar got %q, server uses %q", f, got, want)
			}
			if _, err := os.Stat(filepath.Join(dir, "pwned")); err == nil {
				t.Errorf("start.sh ran a command from %q", f)
			}
		})
	}
}

// TestStartScriptShellcheck lints both forms of start.sh.
func TestStartScriptShellcheck(t *testing.T) {
	shellcheck, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Skip("shellcheck not installed")
	}
	for _, bun := range []bool{false, true} {
		t.Run(fmt.Sprint("bun=", bun), func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "start.sh")
			if err := os.WriteFile(p, []byte(renderStartScript(t, bun)), 0o600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.CommandContext(t.Context(), shellcheck, "-s", "bash", p).CombinedOutput(); err != nil {
				t.Errorf("shellcheck: %v\n%s", err, out)
			}
		})
	}
}
