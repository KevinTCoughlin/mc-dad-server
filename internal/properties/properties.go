// Package properties reads Java .properties files (such as Minecraft's
// server.properties) the way java.util.Properties.load does.
package properties

import (
	"strings"
	"unicode"
	"unicode/utf16"
)

// Value returns the value of key in a Java .properties file, read the way
// java.util.Properties.load reads server.properties for the server: leading
// whitespace and # or ! comment lines are skipped, the key ends at the first
// unescaped =, : or whitespace, a line ending in an odd number of backslashes
// continues on the next, backslash escapes are decoded, and the last line for
// a key wins. Trailing whitespace is part of the value.
//
// The server writes the file back with Properties.store, which escapes =,
// :, #, ! and \ in a value. found is false when the key is absent or the file
// is one the server could not load (a malformed \uXXXX escape).
func Value(data, key string) (value string, found bool) {
	for _, line := range logicalLines(data) {
		k, v, ok := splitProperty(line)
		if !ok {
			return "", false
		}
		if k == key {
			value, found = v, true
		}
	}
	return value, found
}

// logicalLines joins continued lines and drops comments and blank lines.
// Each logical line keeps its escapes; leading whitespace is removed from
// every natural line.
func logicalLines(data string) []string {
	var out []string
	var cur strings.Builder
	continuing := false
	for data != "" {
		var line string
		i := strings.IndexAny(data, "\r\n")
		if i < 0 {
			line, data = data, ""
		} else {
			line = data[:i]
			if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			data = data[i+1:]
		}
		line = strings.TrimLeft(line, " \t\f")
		// Java checks for a comment while the logical line is still
		// empty, so a lone backslash before a # line makes it a comment.
		if cur.Len() == 0 && line != "" && (line[0] == '#' || line[0] == '!') {
			continuing = false
			continue
		}
		if line == "" && (!continuing || cur.Len() == 0) {
			continuing = false
			continue
		}
		// An odd run of trailing backslashes escapes the line break.
		n := len(line) - len(strings.TrimRight(line, `\`))
		if n%2 == 1 {
			cur.WriteString(line[:len(line)-1])
			continuing = true
			continue
		}
		cur.WriteString(line)
		out = append(out, cur.String())
		cur.Reset()
		continuing = false
	}
	if continuing && cur.Len() > 0 {
		// Java keeps a key or value cut short by the end of the file.
		out = append(out, cur.String())
	}
	return out
}

// splitProperty splits one logical line into its decoded key and value,
// as Properties.load0 does. ok is false for a malformed \uXXXX escape,
// which makes Java's load throw.
func splitProperty(line string) (key, value string, ok bool) {
	keyLen, valueStart := len(line), len(line)
	hasSep, escaped := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if !escaped && (c == '=' || c == ':') {
			keyLen, valueStart, hasSep = i, i+1, true
			break
		}
		if !escaped && (c == ' ' || c == '\t' || c == '\f') {
			keyLen, valueStart = i, i+1
			break
		}
		escaped = c == '\\' && !escaped
	}
	for valueStart < len(line) {
		c := line[valueStart]
		if c != ' ' && c != '\t' && c != '\f' {
			if hasSep || (c != '=' && c != ':') {
				break
			}
			hasSep = true
		}
		valueStart++
	}
	if key, ok = unescapeProperty(line[:keyLen]); !ok {
		return "", "", false
	}
	value, ok = unescapeProperty(line[valueStart:])
	return key, value, ok
}

// unescapeProperty decodes \uXXXX, \t, \n, \r and \f, and drops the
// backslash before any other character, as Properties.loadConvert does.
func unescapeProperty(s string) (string, bool) {
	if !strings.Contains(s, `\`) {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i == len(s) {
			break // a lone backslash at the end is dropped
		}
		switch s[i] {
		case 'u':
			if i+5 > len(s) {
				return "", false
			}
			r, ok := hex4(s[i+1 : i+5])
			if !ok {
				return "", false
			}
			i += 4
			// Java builds UTF-16, so a character outside the BMP is a
			// surrogate pair: two escapes in a row.
			if utf16.IsSurrogate(r) && i+6 < len(s) && strings.HasPrefix(s[i+1:], `\u`) {
				if lo, ok := hex4(s[i+3 : i+7]); ok {
					if pair := utf16.DecodeRune(r, lo); pair != unicode.ReplacementChar {
						r = pair
						i += 6
					}
				}
			}
			b.WriteRune(r)
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 'f':
			b.WriteByte('\f')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), true
}

// hex4 decodes four hex digits.
func hex4(h string) (rune, bool) {
	if len(h) != 4 {
		return 0, false
	}
	var r rune
	for i := 0; i < 4; i++ {
		c := h[i]
		switch {
		case '0' <= c && c <= '9':
			r = r<<4 | rune(c-'0')
		case 'a' <= c && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case 'A' <= c && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return 0, false
		}
	}
	return r, true
}
