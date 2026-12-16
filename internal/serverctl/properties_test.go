package serverctl

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// rconPasswordCases are server.properties files as the server writes and
// reads them. Each want is what java.util.Properties.load returns for the
// file (checked against Java 25). start.sh reads the same files in
// startsh_test.go.
var rconPasswordCases = []struct {
	name, props, want string
}{
	{"plain", "rcon.password=hunter2\n", "hunter2"},
	{"crlf", "rcon.password=hunter2\r\n", "hunter2"},
	// What Properties.store writes for " p@ss=w:rd#1!\é ".
	{"stored escapes", "#Minecraft server properties\nrcon.password=\\ p@ss\\=w\\:rd\\#1\\!\\\\é \n", " p@ss=w:rd#1!\\é "},
	{"backslash written by entrypoint.sh", `rcon.password=a\\b` + "\n", `a\b`},
	{"unicode escape", `rcon.password=caf\u00e9` + "\n", "café"},
	{"surrogate pair", `rcon.password=\uD83D\uDE00` + "\n", "😀"},
	{"trailing spaces are kept", "rcon.password=hunter2  \n", "hunter2  "},
	{"last line wins", "rcon.password=old\nrcon.password=new\n", "new"},
	{"spaces around the separator", "rcon.password = hunter2\n", "hunter2"},
	{"colon separator", "rcon.password:hunter2\n", "hunter2"},
	{"whitespace separator", "rcon.password hunter2\n", "hunter2"},
	{"indented", "   rcon.password=hunter2\n", "hunter2"},
	{"continued line", "rcon.password=hun\\\n    ter2\n", "hunter2"},
	{"comment", "#rcon.password=nope\n!rcon.password=nope\nrcon.password=yes\n", "yes"},
	{"comment after a lone backslash", "rcon.password=yes\n\\\n#rcon.password=nope\n", "yes"},
	{"escaped key", `rcon\.password=hunter2` + "\n", "hunter2"},
	{"another key with the prefix", "rcon.password.old=x\nrcon.password=hunter2\n", "hunter2"},
	{"empty", "rcon.password=\n", ""},
	{"malformed unicode escape", `rcon.password=\u00zz` + "\n", ""},
}

// TestReadRCONPasswordAsTheServerReadsIt covers server.properties as the
// server writes and reads it.
func TestReadRCONPasswordAsTheServerReadsIt(t *testing.T) {
	t.Setenv("RCON_PASSWORD", "")
	for _, tt := range rconPasswordCases {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "server.properties"), []byte(tt.props), 0o600); err != nil {
				t.Fatal(err)
			}
			if got := ReadRCONPassword(dir); got != tt.want {
				t.Errorf("ReadRCONPassword(%q) = %q, want %q", tt.props, got, tt.want)
			}
		})
	}
}

// storeProperty escapes a value the way Properties.store writes it with a
// Writer: \, =, :, # and ! get a backslash, a leading space becomes "\ ",
// and tab, line breaks and form feed become \t, \n, \r and \f.
func storeProperty(v string) string {
	var b strings.Builder
	for i, r := range v {
		switch r {
		case ' ':
			if i == 0 {
				b.WriteString(`\ `)
			} else {
				b.WriteByte(' ')
			}
		case '\t':
			b.WriteString(`\t`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\f':
			b.WriteString(`\f`)
		case '\\', '=', ':', '#', '!':
			b.WriteByte('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func FuzzPropertyValue(f *testing.F) {
	f.Add("hunter2", "server-port=25565\n")
	f.Add(" p@ss=w:rd#1!\\é ", "rcon.password=old\\\n")
	f.Add("a\\b", "#c\n\\\n")
	f.Add("\U0001F600\t\r\n\f", "rcon.password\\")
	f.Fuzz(func(t *testing.T, pass, other string) {
		// Arbitrary bytes never panic.
		_, _ = propertyValue(other, "rcon.password")
		_, _ = propertyValue(pass, "rcon.password")

		if strings.ContainsRune(pass, '�') || !utf8Valid(pass) {
			return
		}
		// A password the server stored reads back unchanged, after any
		// other well-formed lines.
		file := "#Minecraft server properties\nmotd=" + storeProperty(other) + "\nrcon.password=" + storeProperty(pass) + "\n"
		got, found := propertyValue(file, "rcon.password")
		if !found || got != pass {
			t.Fatalf("stored %q as %q, read %q (found %v)", pass, file, got, found)
		}
	})
}

func utf8Valid(s string) bool {
	return strings.ToValidUTF8(s, "�") == s
}
