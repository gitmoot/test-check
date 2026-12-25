package secret

import (
	"encoding/json"
	"regexp"
	"strings"
)

var (
	assignmentWord = regexp.MustCompile(`(?s)^-{0,2}([A-Za-z_][A-Za-z0-9_-]*)=(.+)$`)
	// A header name has several parts: "auth:test" is a build target.
	headerWord = regexp.MustCompile(`(?s)^([A-Za-z0-9]+(?:[_-][A-Za-z0-9]+)+|Authorization|Cookie):\s*(\S.*)$`)
)

// inCommand returns the secrets written in a shell command. A word with spaces
// in it may itself be a command, as after sh -c, and is read the same way.
func inCommand(command string, depth int) (values []string) {
	for _, w := range shellWords(command) {
		values = append(values, credentials(w.value)...)
		// NAME='a b' is one value; in 'NAME=a sh x.sh' the quotes hold a command.
		m := assignmentWord.FindStringSubmatch(w.value)
		outside := m != nil && strings.HasPrefix(strings.TrimLeft(w.written, "-"), m[1]+"=")
		if m != nil && isSecretName(m[1]) && (outside || !strings.ContainsAny(w.value, " \t\n;")) {
			if w.expands && shellLookup.MatchString(m[2]) {
				continue
			}
			values = append(values, m[2])
			if outside {
				_, written, _ := strings.Cut(w.written, "=")
				values = append(values, written)
			}
			continue
		}
		if m := headerWord.FindStringSubmatch(w.value); m != nil && (isSecretName(m[1]) || m[1] == "Authorization") {
			if parts := strings.Fields(m[2]); !(w.expands && shellLookup.MatchString(parts[len(parts)-1])) {
				values = append(values, m[2], parts[len(parts)-1])
			}
			continue
		}
		if strings.HasPrefix(w.value, "{") || strings.HasPrefix(w.value, "[") {
			var data any
			if json.Unmarshal([]byte(w.value), &data) == nil {
				values = append(values, inJSON(data)...)
				continue
			}
		}
		if depth > 0 && strings.ContainsAny(w.value, " \t\n;") {
			values = append(values, inCommand(w.value, depth-1)...)
		}
	}
	return values
}

func inJSON(data any) (values []string) {
	switch data := data.(type) {
	case []any:
		for _, item := range data {
			values = append(values, inJSON(item)...)
		}
	case map[string]any:
		for name, item := range data {
			if text, ok := item.(string); ok && (isSecretName(name) || isCredentialField(name)) {
				values = append(values, text)
				continue
			}
			values = append(values, inJSON(item)...)
		}
	}
	return values
}

// word is one word of a shell command, as written and as the shell passes it
// on. expands: a $ in it is replaced by the shell, so it is not the value.
type word struct {
	written, value string
	expands        bool
}

// shellWords splits a command as sh does, without expanding anything. An
// unfinished quote ends with the text.
func shellWords(text string) (words []word) {
	var b strings.Builder
	start, quote, expands := -1, byte(0), false
	end := func(at int) {
		if start >= 0 {
			words = append(words, word{text[start:at], b.String(), expands})
		}
		b.Reset()
		start, expands = -1, false
	}
	for i := 0; i < len(text); i++ {
		c := text[i]
		if quote == 0 && strings.IndexByte(" \t\r\n;|&()<>", c) >= 0 {
			end(i)
			continue
		}
		if start < 0 {
			start = i
		}
		switch {
		case quote != 0 && c == quote:
			quote = 0
		case quote == '\'':
			b.WriteByte(c)
		case c == '\\' && i+1 < len(text):
			i++
			// Inside double quotes a backslash is dropped only before these.
			if quote == '"' && strings.IndexByte("\"\\$`\n", text[i]) < 0 {
				b.WriteByte('\\')
			}
			b.WriteByte(text[i])
		case quote == 0 && (c == '"' || c == '\''):
			quote = c
		default:
			expands = expands || c == '$'
			b.WriteByte(c)
		}
	}
	end(len(text))
	return words
}
