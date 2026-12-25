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
)

var (
	secretName = regexp.MustCompile(`(?i)(PASS|SECRET|TOKEN|KEY|CREDENTIAL|COOKIE|AUTH(_|$)|_PWD$)`)
	// These name a place, not a value. A URL with a password in it still counts.
	placeName = regexp.MustCompile(`(?i)_(FILE|PATH|DIR|HOME|SOCK|URL|URI|HOST|PORT)$`)

	privateKey  = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(?:-----END [A-Z ]*PRIVATE KEY-----|\z)`)
	urlPassword = regexp.MustCompile(`(://[^/\s:@"']*:)[^\s/"']+@`)
	bearer      = regexp.MustCompile(`(?i)\b(bearer\s+|authorization\\*["']?\s*[:=]\s*\\*["']?(?:basic\s+)?)[A-Za-z0-9._~+/=-]{8,}`)
	knownToken  = regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|xox[abeprs]-[A-Za-z0-9-]{10,}|AKIA[0-9A-Z]{16}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]+)`)
	// NAME=value in capitals as in an environment, and password in any case.
	assignment = regexp.MustCompile(`((?:\b[A-Z0-9_]*(?:PASS|SECRET|TOKEN|KEY|CREDENTIAL)[A-Z0-9_]*|(?i:\b[a-z0-9_]*passw(?:or)?d))\\*["']?\s*[=:]\s*)(?:\\*"[^"\n]*"|\\*'[^'\n]*'|[^\s"',;]+)`)
)

// Mask hides secrets in text. The zero value hides only what looks like one.
type Mask struct{ values *strings.Replacer }

// Split divides a process environment: env goes to the tests, removed names
// the variables that do not because they look like secrets. A name in keep is
// passed on. The values of all of them are hidden by the mask.
func Split(environ, keep []string) (env, removed []string, mask Mask) {
	kept := make(map[string]bool, len(keep))
	for _, name := range keep {
		kept[name] = true
	}
	var values []string
	for _, entry := range environ {
		name, value, _ := strings.Cut(entry, "=")
		password := passwordInURL(value)
		isSecret := secretName.MatchString(name) && !placeName.MatchString(name)
		if isSecret {
			values = append(values, value)
		}
		if password != "" {
			values = append(values, password)
		}
		if (isSecret || password != "") && !kept[name] {
			removed = append(removed, name)
			continue
		}
		env = append(env, entry)
	}
	sort.Strings(removed)
	return env, removed, newMask(values)
}

func passwordInURL(value string) string {
	if !strings.Contains(value, "://") {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil {
		if urlPassword.MatchString(value) {
			return value
		}
		return ""
	}
	if parsed.User == nil {
		return ""
	}
	password, _ := parsed.User.Password()
	return password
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
	text = urlPassword.ReplaceAllString(text, "${1}"+hidden+"@")
	text = bearer.ReplaceAllString(text, "${1}"+hidden)
	text = knownToken.ReplaceAllLiteralString(text, hidden)
	return assignment.ReplaceAllString(text, "${1}"+hidden)
}
