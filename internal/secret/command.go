package secret

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"
)

var (
	assignmentWord = regexp.MustCompile(`(?s)^-{0,2}([A-Za-z_][A-Za-z0-9_-]*)=(.+)$`)
	headerName     = regexp.MustCompile(`(?i)^(?:Authorization|Cookie)$`)
	scheme         = regexp.MustCompile(`(?i)^(?:Bearer|Basic|Digest|Negotiate)$`)
	// The start of a build target, //pkg/auth:auth_test or @repo//auth:auth_test.
	buildPackage = regexp.MustCompile(`^[^/:?&]*//[^:?&]*$`)
)

// maxDepth is how many commands inside commands are read.
const maxDepth = 3

// inCommand returns the secrets written in a shell command. A word with spaces
// in it may itself be a command, as after sh -c, and is read the same way.
func inCommand(command string, depth int) (values []string) {
	values = inText(command)
	for _, w := range shellWords(command) {
		values = append(values, w.secrets(depth)...)
		if w.assigns() {
			_, written, _ := strings.Cut(w.written, "=")
			values = append(values, written)
		}
	}
	return values
}

// hideEscaped hides the secrets in command in the spelling used there, such as
// foo\$bar for foo$bar. A word is hidden whole if its secret is not found in it.
func hideEscaped(command string) string {
	words := shellWords(command)
	for i := len(words) - 1; i >= 0; i-- {
		w := words[i]
		values := w.secrets(maxDepth)
		sort.Slice(values, func(i, j int) bool { return len(values[i]) > len(values[j]) })
		text := w.written
		for _, value := range values {
			if len(value) < minValue {
				continue
			}
			spelled := escaped(value)
			if !spelled.MatchString(w.written) {
				text = hidden
				break
			}
			text = spelled.ReplaceAllLiteralString(text, hidden)
		}
		command = command[:w.start] + text + command[w.start+len(w.written):]
	}
	return command
}

// escaped matches value as a command may spell it: with shell quotes and
// backslashes anywhere in it, percent-encoded or with JSON escapes.
func escaped(value string) *regexp.Regexp {
	var b strings.Builder
	for i, r := range value {
		if i > 0 {
			b.WriteString(`["'\\]*`)
		}
		fmt.Fprintf(&b, `(?:%s|(?i:`, regexp.QuoteMeta(string(r)))
		for _, c := range []byte(string(r)) {
			fmt.Fprintf(&b, `%%%02x`, c)
		}
		b.WriteByte('|')
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&b, `\\+u%04x`, unit)
		}
		b.WriteString(`)`)
		if at := strings.IndexRune("\n\r\t\b\f", r); at >= 0 {
			b.WriteString(`|\\+` + "nrtbf"[at:at+1])
		}
		b.WriteString(`)`)
	}
	return regexp.MustCompile(b.String())
}

// ends returns value and its shorter readings: it may end at the next field,
// and the scheme of a header comes before it.
func ends(value string, expands bool) (values []string) {
	value = strings.TrimSpace(value)
	last := value[strings.LastIndexAny(value, " \t\n")+1:]
	if expands && (shellLookup.MatchString(value) || shellLookup.MatchString(last)) {
		return nil
	}
	if scheme.MatchString(value) {
		return nil // the word after it is the secret
	}
	values = append(values, value, last)
	for _, value := range []string{value, last} {
		if at := strings.IndexAny(value, "&,;\"'\\}"); at > 0 {
			values = append(values, value[:at])
		}
	}
	return values
}

// inText returns what follows a secret name in command as it is written,
// without reading it as shell words: x=1,KEY='a b' has a quote inside a word.
func inText(command string) (values []string) {
	for _, m := range label.FindAllStringSubmatchIndex(command, -1) {
		if v := labelValue.FindStringSubmatch(command[m[1]:]); v != nil && namesSecret(command, m) {
			values = append(values, ends(v[1]+v[2]+v[3], true)...)
		}
	}
	return values
}

// namesSecret decides whether the label at m, a match in a command, is the name
// of a secret that has a value.
func namesSecret(text string, m []int) bool {
	name := strings.Trim(text[m[2]:m[3]], "-")
	spaced := m[8] < m[9]
	secret := isSecretName(name) || isCredentialField(name, false)
	switch {
	case text[m[6]:m[7]] == "=":
		// "NAME= word" gives NAME an empty value, "--name= word" does not.
		empty := spaced && m[4] == m[5] && name == text[m[2]:m[3]] && !strings.Contains(name, "-") &&
			(m[2] == 0 || strings.IndexByte(" \t\n\"';|&(", text[m[2]-1]) >= 0)
		return secret && !empty
	case strings.ContainsAny(text[m[3]:m[4]], `"'`):
		return secret
	case strings.HasPrefix(text[m[1]:], ":"):
		return false // TestToken::test_x
	}
	word := text[strings.LastIndexAny(text[:m[2]], " \t\n\"'=(")+1 : m[2]]
	return !buildPackage.MatchString(word) && isHeaderName(name, spaced)
}

// assigns reports NAME='a b', where the quotes hold one secret value. In
// 'NAME=a sh x.sh' they hold a command.
func (w word) assigns() bool {
	m := assignmentWord.FindStringSubmatch(w.value)
	return m != nil && isSecretName(m[1]) && strings.HasPrefix(strings.TrimLeft(w.written, "-"), m[1]+"=") &&
		!(w.expands && shellLookup.MatchString(m[2]))
}

// secrets returns the secrets in one word. The name may stand anywhere in it:
// -Dsonar.token=x, url?token=x, --header='X-Api-Key: x', {"token":"x"}.
func (w word) secrets(depth int) (values []string) {
	values = credentials(w.value)
	add := func(value string) { values = append(values, ends(value, w.expands)...) }
	if w.assigns() {
		_, value, _ := strings.Cut(w.value, "=")
		add(value)
	}
	for _, m := range label.FindAllStringSubmatchIndex(w.value, -1) {
		if !namesSecret(w.value, m) {
			continue
		}
		rest := w.value[m[1]:]
		header := w.value[m[6]:m[7]] == ":" && m[8] < m[9] && !strings.ContainsAny(w.value[m[3]:m[4]], "\"'")
		if header && !strings.HasPrefix(rest, `"`) && !strings.HasPrefix(rest, "'") {
			// Authorization: Basic x
			add(rest)
			continue
		}
		if quoted := labelValue.FindStringSubmatch(rest); quoted != nil && quoted[1]+quoted[2] != "" {
			add(quoted[1] + quoted[2])
			continue
		}
		rest = strings.TrimLeft(rest, "\\\"'")
		if at := strings.IndexAny(rest, " \t\n;"); at >= 0 {
			rest = rest[:at]
		}
		add(rest)
	}
	if at := strings.IndexAny(w.value, "{["); at >= 0 {
		var data any
		if json.Unmarshal([]byte(w.value[at:]), &data) == nil {
			values = append(values, inJSON(data)...)
		}
	}
	if depth > 0 && strings.ContainsAny(w.value, " \t\n;") {
		values = append(values, inCommand(w.value, depth-1)...)
	}
	return values
}

// isHeaderName decides for NAME: value in a command. A general word without a
// space after it is no header: "auth:test" is a build target.
func isHeaderName(name string, spaced bool) bool {
	return headerName.MatchString(name) || isCredentialField(name, false) || plainSecret.MatchString(strings.ToUpper(name)) ||
		(spaced || strings.ContainsAny(name, "_-")) && isSecretName(name)
}

func inJSON(data any) (values []string) {
	switch data := data.(type) {
	case []any:
		for _, item := range data {
			values = append(values, inJSON(item)...)
		}
	case map[string]any:
		for name, item := range data {
			if text, ok := item.(string); ok && (isSecretName(name) || isCredentialField(name, false)) {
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
	start          int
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
			words = append(words, word{start, text[start:at], b.String(), expands})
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
