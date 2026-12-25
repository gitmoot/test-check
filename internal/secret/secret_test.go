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
		"MAX_KEYS=1000000", "NUM_KEYS=100000", "KEYS_PER_PAGE=500000",
		"VAPID_SUBJECT=mailto:admin@example.com", "PKG=npm:lodash@4.17.21", "OWNER=user:alice@example.org", "EMPTY_TOKEN=", "EMPTY_DSN=host=localhost password= dbname=test", `EMPTY_JSON={"password":""}`,
		"REMOTE=git@github.com:owner/repo", "PG=postgres://postgres@localhost/x",
	}
	secrets := []string{
		"OPENROUTER_API_KEY=value-of-key", "DB_PASSWORD=value-of-password", "PGPASSWORD=value-of-pg", "MYSQL_PWD=value-of-pwd",
		"GATEWAY_AUTH=value-of-auth", "SESSION_COOKIE=value-of-cookie", "db_token=value-of-lower", "STRIPE_KEY2=value-of-second",
		"DATABASE_URL=postgres://user:value-in-url@db/x", "SLASH=amqp://user:value/in/slash@mq/x", "DSN=root:value-in-dsn@tcp(db:3306)/x",
		"SSHPASS=value-of-ssh", "API_KEYS=value-of-keys", "PLAIN=user:value-in-plain@db:3306/x", "HOSTS=user:value-many@h1:3306,h2:3306/db", "V6=user:value-six@[::1]:5432/db", "QUERY=user:value-query@db:5432?ssl=1",
		"AT=user:value@with-at@db:3306/x", "SPACED=Server=x;Password= value-spaced;",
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
		"value-of-second", "value-of-ssh", "value-of-keys", "value-in-plain", "value-many", "value-six", "value-query", "value@with-at", "value-spaced", "value-in-url", "value/in/slash", "value-in-dsn", "value-as-user", "value-in-ado", "value-of-kept"} {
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
		`curl -H 'X-Api-Key:header-value' http://localhost/`:     "header-value",
		`curl -H "Authorization: Bearer header-value"`:           "header-value",
		`curl -d '{"token":"inner-value"}' http://localhost/`:    "inner-value",
		`curl -d '{"a":[{"password": "inner-value"}]}'`:          "inner-value",
		`env "DB_PASSWORD=ab12,cd34efgh" sh x.sh`:                "ab12,cd34efgh",
		`sh -c 'DB_PASSWORD=ab12,cd34efgh sh x.sh'`:              "ab12,cd34efgh",
		`mysql --password=inner-value`:                           "inner-value",
		`sh -c "sh -c 'DB_PASSWORD=inner-value sh x.sh'"`:        "inner-value",
		`DB_PASSWORD='$inner-value' sh x.sh`:                     "$inner-value",
	} {
		mask := Split(nil, nil, command).Mask
		if got := mask.Text("got " + printed + " here"); got != "got *** here" {
			t.Errorf("%s: output %q", command, got)
		}
		got := mask.Command(command)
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
		if got := mask.Command(command); got != command && !strings.Contains(command, "$") {
			t.Errorf("command changed: %q", got)
		}
		words := "pytest-9.2.0 python3 auth_test testDebugUnitTest integration FROM_SHELL"
		if got := mask.Text(words); got != words {
			t.Errorf("%s: ordinary output changed: %q", command, got)
		}
	}
}

func TestHidingInACommandKeepsTheRest(t *testing.T) {
	for command, want := range map[string]string{
		`env "API_KEY=foobar99" sh -c "sh v_test.sh visible"`:       `env "API_KEY=***" sh -c "sh v_test.sh visible"`,
		`sh -c "DB_PASSWORD=\"foobar99\" sh v_test.sh visible"`:     `sh -c "DB_PASSWORD=*** sh v_test.sh visible"`,
		`API_KEY=foobar99 OTHER_KEY= sh v_test.sh`:                  `API_KEY=*** OTHER_KEY= sh v_test.sh`,
		`curl -H 'X-Api-Key:foobar99' http://localhost && echo end`: `curl -H 'X-Api-Key:***' http://localhost && echo end`,
	} {
		if got := Split(nil, nil, command).Mask.Command(command); got != want {
			t.Errorf("command = %q, want %q", got, want)
		}
	}
}

func TestShellWordsNeverPanicOrLoseAValueSeeded(t *testing.T) {
	random := rand.New(rand.NewSource(2))
	pieces := []string{"'", `"`, `\`, " ", "=", ":", "$", "{", "}", ";", "\n", "a", "KEY", "API_KEY=", "ü", "x y"}
	for i := 0; i < 500; i++ {
		var b strings.Builder
		for n := random.Intn(12); n > 0; n-- {
			b.WriteString(pieces[random.Intn(len(pieces))])
		}
		_ = inCommand(b.String(), 3)
		// A correctly quoted value is found whole, whatever is in it.
		value := "v" + b.String() + "-end-9"
		quoted := "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
		mask := Split(nil, nil, "true; API_KEY="+quoted+" sh x.sh").Mask
		if got := mask.Text("<" + value + ">"); got != "<***>" {
			t.Fatalf("run %d: %q left as %q", i, value, got)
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
		`{"access_token":"` + s + `"}`, "client_secret=" + s, `{"accessToken": "` + s + `"}`, "DB_PASSWORD = " + s, "API_KEY= " + s, `password= "` + s + `"`, "MY_API_KEYS=" + s,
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
		"KEYS=5 TOTAL_KEYS: 42", "next_token: expected ident", "invalid_token: expired", "test_refresh_token: ok", "test_password: ok", "next_token = tokens[0]",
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

// Names are found anywhere in a word, and the value is hidden both in the
// command and where a test prints it alone.
func TestSecretNamesAreFoundInsideCommandWords(t *testing.T) {
	const value = "foobar99"
	for _, command := range []string{
		`mvn -Dsonar.token=foobar99 test`,
		`mvn -Dspring.datasource.password=foobar99 test`,
		`curl 'http://localhost/api?token=foobar99'`,
		`curl 'http://localhost/api?token=foobar99&page=2'`,
		`curl -d 'user=me&password=foobar99'`,
		`curl --header='X-Api-Key: foobar99'`,
		`curl -H'X-Api-Key: foobar99'`,
		`curl -H 'token: foobar99'`,
		`curl -H 'apikey: foobar99'`,
		`curl -H 'Cookie: foobar99'`,
		`helm --set auth.token=foobar99,x=1`,
		`npm --//registry.npmjs.org/:_authToken=foobar99`,
		`dotnet test -p:ApiToken=foobar99`,
		`docker run --env=API_KEY=foobar99 x`,
		`dotnet test -p:ApiToken='foobar99',x=1`,
		`curl -H "Key: foobar99"`,
		`tool "--password= foobar99"`,
		`SqlPackage /TargetPassword:foobar99`,
		`tool /password:foobar99 /api-key:foobar99`,
		`curl -d '{"key": "foobar99"}'`,
		`curl --data='{"token":"foobar99"}'`,
		`curl -d '{"token":"foobar99","n":'$N'}'`,
		`sh -c "curl -H 'token: foobar99'"`,
	} {
		mask := Split(nil, nil, command).Mask
		if got := mask.Command(command); strings.Contains(got, value) {
			t.Errorf("command shows the secret: %s", got)
		}
		if got := mask.Text("got " + value); strings.Contains(got, value) {
			t.Errorf("%s: output shows the secret: %s", command, got)
		}
	}
}

func TestEscapedSecretsAreHiddenInTheCommand(t *testing.T) {
	for command, want := range map[string]string{
		`curl -H "X-Api-Key: foo\$bar99" u`:                                      `curl -H "X-Api-Key: ***" u`,
		`curl -H 'X-Api-Key: it'\''s-foobar99'`:                                  `curl -H 'X-Api-Key: ***'`,
		`curl -d "{\"token\":\"foo\$bar99\"}"`:                                   `curl -d "{\"token\":\"***\"}"`,
		"curl -d '{\"token\":\"a\\u0041bcdefg\",\"x\":\"shown\"}'":               "curl -d '{\"token\":\"***\",\"x\":\"shown\"}'",
		`sh -c "DATABASE_URL=postgres://u:p%40ssword99@h/db sh v_test.sh shown"`: `sh -c "DATABASE_URL=postgres://u:***@h/db sh v_test.sh shown"`,
		`env "api_token=foo\$bar99" sh x.sh`:                                     `env "api_token=***" sh x.sh`,
	} {
		if got := Split(nil, nil, command).Mask.Command(command); got != want {
			t.Errorf("command = %s, want %s", got, want)
		}
	}
}

func TestOrdinaryCommandsStayReadable(t *testing.T) {
	for _, command := range []string{
		`bazel test //auth:auth_test`,
		`bazel test //my_auth:auth_test`,
		`bazel test @repo//pkg/my_auth:auth_test`,
		`pytest tests/test_auth.py::TestToken::test_visible`,
		`cargo test reset_token::tests::visible`,
		`curl -H "Authorization: Bearer $TOKEN" u`,
		`curl "http://localhost/?token=$TOKEN"`,
		`go test -run 'TestToken/a:b' ./...`,
		`API_KEY= pytest tests/test_auth.py`,
	} {
		if got := Split(nil, nil, command).Mask.Command(command); got != command {
			t.Errorf("command = %s, want %s", got, command)
		}
	}
}

func TestOneWordNamesInOutput(t *testing.T) {
	for _, text := range []string{"COOKIE=opaque-1", "AUTH=opaque-1", "KEY=opaque-1", "CREDENTIALS=opaque-1", "test_password=opaque-1"} {
		if got := (Mask{}).Text(text); strings.Contains(got, "opaque-1") {
			t.Errorf("output shows the secret: %s", got)
		}
	}
	for _, text := range []string{"PASS=5", "PASS: a", "test_password: ok-passed"} {
		if got := (Mask{}).Text(text); got != text {
			t.Errorf("Text(%q) = %q", text, got)
		}
	}
}

func TestLoginsWithSeveralHostsAreRemoved(t *testing.T) {
	for _, hosts := range []string{"h1,h2:3306/db", "h1,h2/db", "h1:1,h2:2", "[fe80::1%25eth0]:5432"} {
		s := Split([]string{"DSN=user:hunter2222@" + hosts}, nil, "")
		if len(s.Env) != 0 || strings.Contains(s.Mask.Text("hunter2222"), "hunter") {
			t.Errorf("%s: login passed on: %v", hosts, s.Env)
		}
	}
}

func TestKnownValueIsHiddenWholeInTheCommand(t *testing.T) {
	for value, command := range map[string]string{
		"ab12cd;ef34gh": `echo "KEY=ab12cd;ef34gh"`,
		"ab12cd ef34gh": `echo 'token=ab12cd ef34gh'`,
	} {
		if got := Split([]string{"PW_KEY=" + value}, nil, command).Mask.Command(command); strings.Contains(got, "34gh") {
			t.Errorf("command shows part of the secret: %s", got)
		}
	}
}

func TestBase64PaddingIsNotTheNextName(t *testing.T) {
	const value = "c2VjcmV0dmFsdWU"
	if got := (Mask{}).Text("API_KEY= " + value + "=\n"); strings.Contains(got, value) {
		t.Errorf("output shows the secret: %s", got)
	}
	if s := Split([]string{"DSN=Password= " + value + "=;x=1"}, nil, ""); len(s.Env) != 0 {
		t.Errorf("secret passed on: %v", s.Env)
	}
}
