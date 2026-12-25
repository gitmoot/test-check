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
	ordinary := []string{
		"PATH=/bin", "HOME=/root", "PWD=/work", "OLDPWD=/old", "GOCACHE=/cache", "GOTOOLCHAIN=local",
		"GIT_AUTHOR_NAME=someone", "SSH_AUTH_SOCK=/run/agent", "BROKER_TOKEN_FILE=/etc/token", "API_URL=https://example.org/x",
		"MAX_TOKENS=4096000", "TOKENIZERS_PARALLELISM=enabled", "KEYCLOAK_REALM=master-realm", "COMPASS_MODE=needle",
		"CONDA_PASSTHRU=package", "GIT_ASKPASS=/bin/askpass", "GOAUTH=netrc-only", "IMAGE=redis:7@sha256:0123456789", "LISTEN=http://localhost:8080/a@b",
		"VAPID_SUBJECT=mailto:admin@example.com", "PKG=npm:lodash@4.17.21", "OWNER=user:alice@example.org", "EMPTY_TOKEN=", "EMPTY_DSN=host=localhost password= dbname=test", `EMPTY_JSON={"password":""}`,
		"REMOTE=git@github.com:owner/repo", "PG=postgres://postgres@localhost/x",
	}
	secrets := []string{
		"OPENROUTER_API_KEY=value-of-key", "DB_PASSWORD=value-of-password", "PGPASSWORD=value-of-pg", "MYSQL_PWD=value-of-pwd",
		"GATEWAY_AUTH=value-of-auth", "SESSION_COOKIE=value-of-cookie", "db_token=value-of-lower", "STRIPE_KEY2=value-of-second",
		"DATABASE_URL=postgres://user:value-in-url@db/x", "SLASH=amqp://user:value/in/slash@mq/x", "DSN=root:value-in-dsn@tcp(db:3306)/x",
		"SSHPASS=value-of-ssh", "API_KEYS=value-of-keys", "PLAIN=user:value-in-plain@db:3306/x",
		"GIT_REMOTE=https://value-as-user@github.com/x", "ADO=Server=db;Password=value-in-ado;", "KEPT_TOKEN=value-of-kept",
	}
	s := Split(append(append([]string{}, ordinary...), secrets...), []string{"KEPT_TOKEN"}, "sh run.sh")
	if want := append(append([]string{}, ordinary...), "KEPT_TOKEN=value-of-kept"); !reflect.DeepEqual(s.Env, want) {
		t.Errorf("env = %q, want %q", s.Env, want)
	}
	if len(s.Removed) != len(secrets)-1 {
		t.Errorf("removed = %q", s.Removed)
	}
	for _, value := range []string{"value-of-key", "value-of-password", "value-of-pg", "value-of-pwd", "value-of-auth", "value-of-cookie", "value-of-lower",
		"value-of-second", "value-of-ssh", "value-of-keys", "value-in-plain", "value-in-url", "value/in/slash", "value-in-dsn", "value-as-user", "value-in-ado", "value-of-kept"} {
		if got := s.Mask.Text("got " + value + " here"); got != "got *** here" {
			t.Errorf("mask.Text with %s = %q", value, got)
		}
	}
	for _, entry := range ordinary {
		if got := s.Mask.Text(entry); got != entry {
			t.Errorf("ordinary setting changed: %q", got)
		}
	}
}

func TestSecretsInTheCommandAreHiddenEverywhere(t *testing.T) {
	command := `export DB_PASSWORD=inline-one MYSQL_PWD='inline-two' SESSION_COOKIE="inline-three" GATEWAY_AUTH=inline-four; API_KEY=$FROM_SHELL OTHER_KEY="${ALSO_SHELL}" MAX_TOKENS=4096000 sh x.sh`
	mask := Split(nil, nil, command).Mask
	if got := mask.Text(command); strings.Contains(got, "inline-") || !strings.Contains(got, "MAX_TOKENS=4096000 sh x.sh") {
		t.Errorf("command = %q", got)
	}
	if got, want := mask.Text("conn inline-one inline-two inline-three inline-four FROM_SHELL ALSO_SHELL"), "conn *** *** *** *** FROM_SHELL ALSO_SHELL"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestCommandValuesAreReadAsShellWords(t *testing.T) {
	for command, printed := range map[string]string{
		`DB_PASSWORD=ab12,cd34efgh sh x.sh`:                      "ab12,cd34efgh",
		`DB_PASSWORD="ab\"cd-rest-99" sh x.sh`:                   `ab"cd-rest-99`,
		`DB_PASSWORD='it'"rest-value-9" sh x.sh`:                 "itrest-value-9",
		`DB_PASSWORD=back\ slash-9 sh x.sh`:                      "back slash-9",
		`sh -c 'DB_PASSWORD=inner-value sh x.sh'`:                "inner-value",
		`sh -c "DB_PASSWORD='inner-value' sh x.sh"`:              "inner-value",
		`curl -H "X-Auth-Token: header-value" http://localhost/`: "header-value",
	} {
		mask := Split(nil, nil, command).Mask
		if got := mask.Text("got " + printed + " here"); got != "got *** here" {
			t.Errorf("%s: output %q", command, got)
		}
		got := mask.Text(command)
		for _, part := range []string{"cd34", "rest", "slash", "inner", "header-"} {
			if strings.Contains(got, part) {
				t.Errorf("%s: command saved as %q", command, got)
			}
		}
	}
	for _, command := range []string{
		"OPENAI_API_KEY= pytest -v", "API_KEY= python3 -m unittest", "bazel test //auth:auth_test", "./gradlew :auth:testDebugUnitTest", "npm run auth:integration",
		`API_KEY="$FROM_SHELL" sh x.sh`,
	} {
		mask := Split(nil, nil, command).Mask
		if got := mask.Text(command); got != command && !strings.Contains(command, "$") {
			t.Errorf("command changed: %q", got)
		}
		words := "pytest-9.2.0 python3 auth_test testDebugUnitTest integration FROM_SHELL"
		if got := mask.Text(words); got != words {
			t.Errorf("%s: ordinary output changed: %q", command, got)
		}
	}
}

func TestTailHidesBeforeItCuts(t *testing.T) {
	const s = "known-value-0123456789"
	mask := Split([]string{"A_KEY=" + s}, nil, "").Mask
	for _, before := range []int{0, 100, window - 5, window + 10, 3 * window} {
		for end := 1900; end < 2030; end += 6 {
			got := mask.Tail(strings.Repeat("x", before)+s+strings.Repeat("y", end), 2000)
			if strings.Contains(got, "0123") || len(got) > 2003 {
				t.Fatalf("before %d, end %d: %q", before, end, got)
			}
		}
	}
	// Hiding shrinks this output from the searched window to less than the
	// tail, so the value cut at the start of the window would be shown.
	long := strings.Repeat("0123", 75)
	mask = Split([]string{"A_KEY=" + long}, nil, "").Mask
	if got := mask.Tail(strings.Repeat(long, 1000), 2000); strings.Contains(got, "0123") {
		t.Errorf("part of a value left: %.80q", got)
	}
}

func TestTextHidesSecretsTheEnvironmentDoesNotKnow(t *testing.T) {
	const s = "Zx81-unknown-value"
	for _, text := range []string{
		"DB_PASSWORD=" + s, "DB_PASSWORD='" + s + " and more'", `"DB_PASSWORD": "` + s + `"`, `{\"password\": \"` + s + `\"}`,
		"host=db password=" + s + " user=x", "postgres://user:" + s + "@db/x", "Authorization: Bearer " + s, "authorization: Basic " + s,
		"-----BEGIN RSA PRIVATE KEY-----\n" + s + "\n-----END RSA PRIVATE KEY-----", "-----BEGIN PRIVATE KEY-----\n" + s,
		"MYSQL_PWD=" + s, "SESSION_COOKIE: " + s, "GATEWAY_AUTH=" + s, "x-api-key: " + s, `{"dbPassword":"` + s + `"}`, "env:DB_PASSWORD=" + s,
		"root:" + s + "@tcp(db:3306)/x", "https://" + s + "@github.com/x", "Server=db;Password=" + s + ";",
		`{"access_token":"` + s + `"}`, "client_secret=" + s, `{"accessToken": "` + s + `"}`, "DB_PASSWORD = " + s,
		"key sk-" + s + s, "ghp_" + strings.Repeat("a1B2", 9) + "\nSTRIPE_SECRET=" + s,
	} {
		if got := (Mask{}).Text(text); strings.Contains(got, "unknown") || strings.Contains(got, "a1B2") {
			t.Errorf("Text(%q) = %q", text, got)
		}
	}
	for _, text := range []string{
		"--- FAIL: TestKeyOrder (0.00s)", "keys_test.go:12: got key: b, want a", "monkey: 3 tokens", "FAILED tests/test_token.py::test_a - assert 1 == 2",
		"http://localhost:8080/a@b", "undefined: Tokenizer",
		"--- PASS: TestKeyOrder (0.00s)", "=== RUN   TestA\n--- PASS: TestA (0.00s)\nPASS\n=== RUN   TestB\nPASS\nok  \tpkg\t0.1s",
		"test_v.py::TestPassword::test_reset PASSED", "PASS: test_a", "test_password (test_v.TestPassword.test_password) ... ok", "if password == other {", "KEY: x",
		"Done. PASS=5 WARN=0", "token: expected ident", "host=localhost password= dbname=test",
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
		mask := Split([]string{"A_KEY=" + first, "B_KEY=" + second}, nil, "").Mask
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
