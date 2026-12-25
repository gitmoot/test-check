package secret

import (
	"encoding/json"
	"math/rand"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestSplitRemovesOnlyWhatLooksLikeASecret(t *testing.T) {
	environ := []string{
		"PATH=/bin", "HOME=/root", "PWD=/work", "OLDPWD=/old", "GOCACHE=/cache", "GOTOOLCHAIN=local",
		"GIT_AUTHOR_NAME=someone", "SSH_AUTH_SOCK=/run/agent", "BROKER_TOKEN_FILE=/etc/token", "API_URL=https://example.org/x",
		"OPENROUTER_API_KEY=value-of-key", "DB_PASSWORD=value-of-password", "MYSQL_PWD=value-of-pwd", "GATEWAY_AUTH=value-of-auth",
		"DATABASE_URL=postgres://user:value-in-url@db/x", "KEPT_TOKEN=value-of-kept",
	}
	env, removed, mask := Split(environ, []string{"KEPT_TOKEN"})
	if want := append(append([]string{}, environ[:10]...), "KEPT_TOKEN=value-of-kept"); !reflect.DeepEqual(env, want) {
		t.Errorf("env = %q, want %q", env, want)
	}
	if want := []string{"DATABASE_URL", "DB_PASSWORD", "GATEWAY_AUTH", "MYSQL_PWD", "OPENROUTER_API_KEY"}; !reflect.DeepEqual(removed, want) {
		t.Errorf("removed = %q, want %q", removed, want)
	}
	for _, value := range []string{"value-of-key", "value-of-password", "value-of-pwd", "value-of-auth", "value-in-url", "value-of-kept"} {
		if got := mask.Text("got " + value + " here"); got != "got *** here" {
			t.Errorf("mask.Text with %s = %q", value, got)
		}
	}
	if got := mask.Text("open /etc/token: someone in /run/agent"); got != "open /etc/token: someone in /run/agent" {
		t.Errorf("ordinary values were hidden: %q", got)
	}
}

func TestTextHidesSecretsTheEnvironmentDoesNotKnow(t *testing.T) {
	const s = "Zx81-unknown-value"
	for _, text := range []string{
		"DB_PASSWORD=" + s, "DB_PASSWORD='" + s + " and more'", `"DB_PASSWORD": "` + s + `"`, `{\"password\": \"` + s + `\"}`,
		"host=db password=" + s + " user=x", "postgres://user:" + s + "@db/x", "Authorization: Bearer " + s, "authorization: Basic " + s,
		"-----BEGIN RSA PRIVATE KEY-----\n" + s + "\n-----END RSA PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----\n" + s,
		"key sk-" + s + s, "ghp_" + strings.Repeat("a1B2", 9) + "\nSTRIPE_SECRET=" + s,
	} {
		if got := (Mask{}).Text(text); strings.Contains(got, "unknown") || strings.Contains(got, "a1B2") {
			t.Errorf("Text(%q) = %q", text, got)
		}
	}
	for _, text := range []string{
		"--- FAIL: TestKeyOrder (0.00s)", "keys_test.go:12: got key: b, want a", "monkey: 3 tokens", "FAILED tests/test_token.py::test_a - assert 1 == 2",
		"http://localhost:8080/a@b", "undefined: Tokenizer",
	} {
		if got := (Mask{}).Text(text); got != text {
			t.Errorf("Text(%q) = %q, want it unchanged", text, got)
		}
	}
}

func TestTextNeverLeavesAKnownValueSeeded(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	const alphabet = "abcXYZ019 -_=+/%\\\"'@:&?#$*.,;\n\tü漢"
	runes := []rune(alphabet)
	word := func(least, most int) string {
		var b strings.Builder
		for n := least + random.Intn(most-least+1); n > 0; n-- {
			b.WriteRune(runes[random.Intn(len(runes))])
		}
		return b.String()
	}
	for i := 0; i < 500; i++ {
		first := "a" + word(minValue, 40) + "z"
		// One value inside another is the case where order matters.
		second := first + word(1, 10) + "q"
		_, _, mask := Split([]string{"A_KEY=" + first, "B_KEY=" + second}, nil)
		quoted, _ := json.Marshal(second)
		text := word(0, 30) + first + word(0, 30) + second + "|" + url.QueryEscape(first) + "|" + string(quoted) + word(0, 30)
		got := mask.Text(text)
		for _, value := range []string{first, second, url.QueryEscape(first), string(quoted[1 : len(quoted)-1])} {
			if strings.Contains(got, value) {
				t.Fatalf("run %d: %q still in %q", i, value, got)
			}
		}
		if tail := second[len(first):]; len(tail) > 4 && strings.Contains(got, "***"+tail) {
			t.Fatalf("run %d: the rest %q of the longer value is still in %q", i, tail, got)
		}
	}
}
