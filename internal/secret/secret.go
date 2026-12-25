// Package secret keeps credentials of the calling session away from test runs
// and out of what a run saves or prints. It is a net for accidents, not a
// boundary: a test can still read files the user can read.
package secret

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
)

const (
	hidden = "***"
	// Shorter values ("1", "true", "test") are ordinary words in test output.
	minValue = 6
	// Lines of a multi-line value, such as a private key, are hidden one by one.
	minLine = 16
	// Text searches at most this much before the wanted end of a long output.
	window = 64 << 10
)

// Session is a process environment divided for a test run. The zero value
// passes the environment on and hides only what looks like a secret.
type Session struct {
	// Env is what the tests get.
	Env []string
	// Removed names the variables they do not get.
	Removed []string
	Mask    Mask
}

// Mask hides secrets in text. The zero value hides only what looks like one.
type Mask struct{ values *strings.Replacer }

// Split divides environ for running command. Variables that hold a secret are
// removed unless keep names them; their values, and secrets written in the
// command itself, are hidden by the mask.
func Split(environ, keep []string, command string) Session {
	kept := make(map[string]bool, len(keep))
	for _, name := range keep {
		kept[name] = true
	}
	var s Session
	values := assigned(command, isSecretName, true)
	values = append(values, credentials(command)...)
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		found := credentials(value)
		found = append(found, assigned(value, isPasswordName, false)...)
		if isSecretName(name) {
			found = append(found, value)
		}
		values = append(values, found...)
		if len(found) > 0 && !kept[name] {
			s.Removed = append(s.Removed, name)
			continue
		}
		s.Env = append(s.Env, entry)
	}
	sort.Strings(s.Removed)
	s.Mask = newMask(values)
	return s
}

var (
	secretWord = regexp.MustCompile(`^(?:PASS|AUTH|KEY|COOKIES?|CREDENTIALS?|.*(?:PASSWORD|PASSWD|PASSPHRASE|SECRETS?|TOKEN|APIKEY|ACCESSKEY|PRIVATEKEY))[0-9]*$`)
	placeWord  = regexp.MustCompile(`^(?:FILE|PATH|DIR|HOME|SOCK|URL|URI|HOST|PORT)$`)
	// camelCase or a last word in lower case, as in JSON, headers and DSNs.
	lowerPassword = regexp.MustCompile(`^(?:(?:[a-zA-Z0-9]+[_-])*(?:[Pp]assw(?:or)?d|[Pp]assphrase|api[_-]?key|Pwd)|[a-z][a-zA-Z0-9]*Passw(?:or)?d)$`)
)

// isSecretName is the one decision which variable holds a secret. It looks at
// whole words: MAX_TOKENS, KEYCLOAK_REALM and COMPASS_MODE are settings.
func isSecretName(name string) bool {
	words := strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return r == '_' || r == '-' })
	if len(words) == 0 || placeWord.MatchString(words[len(words)-1]) {
		return false
	}
	if len(words) > 1 && words[len(words)-1] == "PWD" {
		return true
	}
	for _, word := range words {
		if secretWord.MatchString(word) {
			return true
		}
	}
	return false
}

func isPasswordName(name string) bool { return lowerPassword.MatchString(name) }

// isSecretLabel decides for NAME=value or NAME: value in running text, where
// only names written like a variable count: test runners print "PASS:" and
// failures print "got key: b".
func isSecretLabel(name string, colon bool) bool {
	if isPasswordName(name) {
		return true
	}
	if name != strings.ToUpper(name) || colon && !strings.ContainsAny(name, "_-") {
		return false
	}
	return isSecretName(name)
}

var (
	label       = regexp.MustCompile(`([A-Za-z0-9_-]+)\\*["']?[ \t]*([=:])[ \t]*`)
	labelValue  = regexp.MustCompile(`^(?:\\*"([^"\n]*?)\\*"|\\*'([^'\n]*?)\\*'|([^\s"',;=:][^\s"',;]*))`)
	shellLookup = regexp.MustCompile(`^\$(?:\w|\{|\()`)
)

// eachAssignment calls visit with the position of every value whose name the
// caller accepts.
func eachAssignment(text string, accept func(name string, colon bool) bool, visit func(start, end int, value string, literal bool)) {
	from := 0
	for from < len(text) {
		m := label.FindStringSubmatchIndex(text[from:])
		if m == nil {
			return
		}
		name, at := strings.Trim(text[from+m[2]:from+m[3]], "-"), from+m[1]
		from = at
		if !accept(name, text[m[4]-m[1]+at] == ':') {
			continue
		}
		v := labelValue.FindStringSubmatchIndex(text[at:])
		if v == nil {
			continue
		}
		for group := 1; group <= 3; group++ {
			if v[2*group] >= 0 {
				visit(at+v[2*group], at+v[2*group+1], text[at+v[2*group]:at+v[2*group+1]], group == 2)
			}
		}
		from = at + v[1]
	}
}

// assigned returns the values given to accepted names in text. In a command, a
// reference such as $NAME is not itself a value.
func assigned(text string, accept func(string) bool, command bool) (values []string) {
	eachAssignment(text, func(name string, _ bool) bool { return accept(name) }, func(_, _ int, value string, literal bool) {
		if command && !literal && shellLookup.MatchString(value) {
			return
		}
		values = append(values, value)
	})
	return values
}

var (
	// user:password@ in a URL. The password may contain an unescaped slash,
	// but host:8080/path@x is a port, see portPath.
	urlPassword = regexp.MustCompile(`(://[^/\s:@"']*:)([^\s/"']+|[^\s@"']+)@`)
	portPath    = regexp.MustCompile(`^[0-9]{1,5}/`)
	// https://token@host, as git and Sentry use it.
	urlToken = regexp.MustCompile(`(https?://)([^\s/:@"']{12,})@`)
	// user:password@tcp(host), as the Go MySQL driver uses it.
	driverPassword = regexp.MustCompile(`([A-Za-z0-9_.%-]+:)([^\s/"']+)@(?:tcp|unix)\(`)
	// The same form without a known end is accepted only as a whole value.
	plainPassword = regexp.MustCompile(`^([^\s:/@]+:)([^\s@/][^\s@]*)@([^\s:]+)`)

	privateKey = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`)
	bearer     = regexp.MustCompile(`(?i)\b(bearer\s+|authorization\\*["']?\s*[:=]\s*\\*["']?(?:basic\s+)?)[A-Za-z0-9._~+/=-]{8,}`)
	knownToken = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abeprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+)`)
)

// credentials returns the passwords and tokens inside URLs and DSNs in value.
func credentials(value string) (found []string) {
	for _, m := range urlPassword.FindAllStringSubmatch(value, -1) {
		if portPath.MatchString(m[2]) {
			continue
		}
		found = append(found, m[2])
		if plain, err := url.PathUnescape(m[2]); err == nil {
			found = append(found, plain)
		}
	}
	for _, m := range urlToken.FindAllStringSubmatch(value, -1) {
		found = append(found, m[2])
	}
	for _, m := range driverPassword.FindAllStringSubmatch(value, -1) {
		found = append(found, m[2])
	}
	// image:tag@sha256:… is a container image, not a login.
	if m := plainPassword.FindStringSubmatch(value); m != nil && m[3] != "sha256" {
		found = append(found, m[2])
	}
	return found
}

func newMask(values []string) Mask {
	forms := map[string]bool{}
	add := func(value string, least int) {
		if len(value) < least {
			return
		}
		forms[value] = true
		forms[url.QueryEscape(value)] = true
		forms[url.PathEscape(value)] = true
		if quoted, err := json.Marshal(value); err == nil {
			forms[string(quoted[1:len(quoted)-1])] = true
		}
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		add(value, minValue)
		if strings.Contains(value, "\n") {
			for _, line := range strings.Split(value, "\n") {
				add(strings.TrimSpace(line), minLine)
			}
		}
	}
	if len(forms) == 0 {
		return Mask{}
	}
	ordered := make([]string, 0, len(forms))
	for form := range forms {
		ordered = append(ordered, form)
	}
	// The replacer prefers the earlier entry: a value that contains another
	// one must come first, or its rest would stay visible.
	sort.Slice(ordered, func(i, j int) bool {
		if len(ordered[i]) != len(ordered[j]) {
			return len(ordered[i]) > len(ordered[j])
		}
		return ordered[i] < ordered[j]
	})
	pairs := make([]string, 0, 2*len(ordered))
	for _, form := range ordered {
		pairs = append(pairs, form, hidden)
	}
	return Mask{values: strings.NewReplacer(pairs...)}
}

// Text returns text with secrets replaced by ***.
func (m Mask) Text(text string) string {
	if text == "" {
		return text
	}
	if m.values != nil {
		text = m.values.Replace(text)
	}
	text = privateKey.ReplaceAllLiteralString(text, hidden)
	text = urlPassword.ReplaceAllStringFunc(text, func(match string) string {
		part := urlPassword.FindStringSubmatch(match)
		if portPath.MatchString(part[2]) {
			return match
		}
		return part[1] + hidden + "@"
	})
	text = urlToken.ReplaceAllString(text, "${1}"+hidden+"@")
	text = driverPassword.ReplaceAllStringFunc(text, func(match string) string {
		part := driverPassword.FindStringSubmatch(match)
		return part[1] + hidden + match[len(part[1])+len(part[2]):]
	})
	text = bearer.ReplaceAllString(text, "${1}"+hidden)
	text = knownToken.ReplaceAllLiteralString(text, hidden)

	var out strings.Builder
	done := 0
	eachAssignment(text, isSecretLabel, func(start, end int, _ string, _ bool) {
		out.WriteString(text[done:start])
		out.WriteString(hidden)
		done = end
	})
	if done == 0 {
		return text
	}
	out.WriteString(text[done:])
	return out.String()
}

// Tail returns about the last size bytes of text with secrets hidden. It hides
// before it cuts, so no half of a secret is left, and does not search far more
// of a long output than it returns.
func (m Mask) Tail(text string, size int) string {
	masked := ""
	if len(text) > window+size {
		masked = m.Text(text[len(text)-window-size:])
	}
	// A secret cut by the window can only be at its very start. If hiding
	// shortened the window so much that this start is wanted, search all.
	if len(masked) < size+window/4 {
		masked = m.Text(text)
	}
	if len(masked) <= size {
		return masked
	}
	return "..." + strings.ToValidUTF8(masked[len(masked)-size:], "")
}
