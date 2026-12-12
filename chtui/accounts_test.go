package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// testConfig points the config directory at an empty temp dir for one test.
func testConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "chtui")
	oldDir, oldFile := configDirOverride, sessionFile
	configDirOverride, sessionFile = dir, ""
	t.Cleanup(func() { configDirOverride, sessionFile = oldDir, oldFile })
	return dir
}

const (
	testTokenA = "tok-AAAA-secret-0123456789abcdef"
	testTokenB = "tok-BBBB-secret-0123456789abcdef"
)

// signIn saves a login under an account name, the way the interface does after a sign-in.
func signIn(t *testing.T, name string, uid int64, token string) {
	t.Helper()
	old := sessionFile
	defer func() { sessionFile = old }()
	who, err := resolveLaunch("", "", name)
	if err != nil {
		t.Fatal(err)
	}
	sessionFile = who.path
	s := &Session{UserID: uid, Name: "Person " + name, Username: "user_" + name, Token: token, DeviceID: "DEVICE-" + strings.ToUpper(name) + "-0123456789"}
	if err := s.save(); err != nil {
		t.Fatal(err)
	}
}

func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestAccountNames(t *testing.T) {
	for _, bad := range []string{"", ".", "..", "../x", "a/b", `a\b`, "a b", "A", "x.json", "-x", "_x", "é", strings.Repeat("a", 33), "a\x00b", "/etc/passwd"} {
		if checkAccountName(bad) == nil {
			t.Errorf("name %q was accepted", bad)
		}
	}
	for _, good := range []string{"a", "default", "listener", "test-2", "obs_1", strings.Repeat("a", 32)} {
		if err := checkAccountName(good); err != nil {
			t.Errorf("name %q was refused: %v", good, err)
		}
	}
}

// Every entry point that takes a name refuses one that could leave the accounts directory.
func TestAccountNamesRejectedEverywhere(t *testing.T) {
	dir := testConfig(t)
	signIn(t, "a", 1, testTokenA)
	for _, bad := range []string{"../a", "a/../a", "/tmp/x", ".."} {
		if _, err := resolveLaunch("", bad, ""); err == nil {
			t.Errorf("--account %q was accepted", bad)
		}
		if _, err := resolveLaunch("", "", bad); err == nil {
			t.Errorf("login %q was accepted", bad)
		}
		var out, errOut bytes.Buffer
		if accountsMain([]string{"use", bad}, &out, &errOut) == 0 {
			t.Errorf("accounts use %q succeeded", bad)
		}
		if _, _, err := diagSessions("", bad, "", "a"); err == nil {
			t.Errorf("--listener-account %q was accepted", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "active")); err == nil {
		t.Error("a refused name still changed the selection")
	}
}

// Accounts are separate files: signing one in leaves the others, and the old default, as they were.
func TestAccountsAreIsolated(t *testing.T) {
	dir := testConfig(t)
	signIn(t, "default", 1, testTokenA)
	legacy := filepath.Join(dir, "session.json")
	before, err := os.ReadFile(legacy)
	if err != nil {
		t.Fatalf("the default account is not kept in the original file: %v", err)
	}
	signIn(t, "second", 2, testTokenB)

	if after, _ := os.ReadFile(legacy); !bytes.Equal(before, after) {
		t.Error("signing in a second account changed the default one")
	}
	a, b := loadSessionFrom(accountPath("default")), loadSessionFrom(accountPath("second"))
	if a == nil || b == nil || a.UserID != 1 || b.UserID != 2 || a.Token != testTokenA || b.Token != testTokenB {
		t.Fatalf("accounts mixed up: %+v", []any{a != nil, b != nil})
	}
	if accountPath("second") != filepath.Join(dir, "accounts", "second.json") {
		t.Errorf("second account kept at %s", accountPath("second"))
	}

	// An account that is signed in is never signed in over.
	if _, err := resolveLaunch("", "", "second"); err == nil {
		t.Error("login second was allowed although it is already signed in")
	}
	if _, err := resolveLaunch("", "", "default"); err == nil {
		t.Error("login default was allowed although it is already signed in")
	}
	if got := loadSessionFrom(accountPath("second")); got == nil || got.UserID != 2 {
		t.Error("the refused login changed the account")
	}

	// Signing a new account in does not create its file until the login is saved.
	who, err := resolveLaunch("", "", "third")
	if err != nil || !who.login || who.path != accountPath("third") {
		t.Fatalf("login third: %+v, %v", who, err)
	}
	if _, err := os.Stat(who.path); err == nil {
		t.Error("login created a file before signing in")
	}
}

func TestFirstNamedAccountSecuresExistingConfigDirectory(t *testing.T) {
	dir := testConfig(t)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	signIn(t, "second", 2, testTokenB)
	for _, path := range []string{dir, accountsDir()} {
		if got := mode(t, path); got != 0o700 {
			t.Errorf("%s has mode %o, want 700", path, got)
		}
	}
}

func TestAccountFilesArePrivate(t *testing.T) {
	dir := testConfig(t)
	// A config directory and a login file left open by something older.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	signIn(t, "default", 1, testTokenA)
	signIn(t, "second", 2, testTokenB)
	var out, errOut bytes.Buffer
	if accountsMain([]string{"use", "second"}, &out, &errOut) != 0 {
		t.Fatal(errOut.String())
	}
	for _, f := range []string{"session.json", "accounts/second.json", "active"} {
		if m := mode(t, filepath.Join(dir, f)); m != 0o600 {
			t.Errorf("%s has mode %o, want 600", f, m)
		}
	}
	for _, d := range []string{"", "accounts"} {
		if m := mode(t, filepath.Join(dir, d)); m != 0o700 {
			t.Errorf("directory %q has mode %o, want 700", d, m)
		}
	}
	// Replacing a login keeps it private and leaves no temporary files behind.
	sessionFile = accountPath("second")
	if err := (&Session{UserID: 2, Token: testTokenB + "x"}).save(); err != nil {
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "accounts"))
	if len(entries) != 1 || mode(t, accountPath("second")) != 0o600 {
		t.Errorf("after replacing: %d files, mode %o", len(entries), mode(t, accountPath("second")))
	}
}

// A login that cannot be saved is reported, not dropped.
func TestSaveFailureIsReported(t *testing.T) {
	dir := testConfig(t)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// "accounts" is a file, so nothing can be saved inside it.
	if err := os.WriteFile(filepath.Join(dir, "accounts"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	sessionFile = accountPath("second")
	if err := (&Session{UserID: 2, Token: testTokenB}).save(); err == nil {
		t.Fatal("saving into an impossible place reported success")
	}

	// The interface shows it after a sign-in.
	client := newClient("http://127.0.0.1:1")
	m := newModel(client, Audio{}, &shared{})
	m.account = "second"
	next, _ := m.Update(signedInMsg{sess: &Session{UserID: 2, Token: testTokenB}})
	if got := next.(model).err; !strings.Contains(got, "could not save the login") {
		t.Errorf("the interface says %q after a failed save", got)
	}
	if strings.Contains(next.(model).err, testTokenB) {
		t.Error("the error shows the token")
	}
}

func TestAccountSelectionPersists(t *testing.T) {
	testConfig(t)
	signIn(t, "default", 1, testTokenA)
	signIn(t, "second", 2, testTokenB)
	run := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := accountsMain(args, &out, &errOut)
		return code, out.String() + errOut.String()
	}

	if who, err := resolveLaunch("", "", ""); err != nil || who.path != "" || who.name != "default" {
		t.Fatalf("before any selection: %+v, %v", who, err)
	}
	code, text := run("use", "second")
	if code != 0 || !strings.Contains(text, "already running") {
		t.Fatalf("accounts use second: %d %q", code, text)
	}
	// The selection is read back from disk on the next launch.
	if who, err := resolveLaunch("", "", ""); err != nil || who.path != accountPath("second") || who.name != "second" {
		t.Fatalf("after selecting second: %+v, %v", who, err)
	}
	// An unknown account is refused, says how to sign it in, and leaves the selection alone.
	code, text = run("use", "nobody")
	if code == 0 || !strings.Contains(text, "chtui login nobody") {
		t.Errorf("accounts use nobody: %d %q", code, text)
	}
	if activeAccount() != "second" {
		t.Errorf("a refused selection changed the default to %q", activeAccount())
	}
	// --account overrides the selection for one run without changing it.
	if who, err := resolveLaunch("", "default", ""); err != nil || who.path != accountPath("default") {
		t.Errorf("--account default: %+v, %v", who, err)
	}
	if activeAccount() != "second" {
		t.Error("--account changed the saved selection")
	}
	if code, _ := run("use", "default"); code != 0 || activeAccount() != "default" {
		t.Error("could not go back to default")
	}
	// A selected account whose login has gone is an error with a way out, not a silent switch.
	run("use", "second")
	os.Remove(accountPath("second"))
	if _, err := resolveLaunch("", "", ""); err == nil || !strings.Contains(err.Error(), "chtui accounts use default") {
		t.Errorf("selected account without a login: %v", err)
	}
	if code, _ := run("bogus"); code == 0 {
		t.Error("an unknown accounts command succeeded")
	}
}

func TestLaunchFlags(t *testing.T) {
	testConfig(t)
	signIn(t, "second", 2, testTokenB)
	var out, errOut bytes.Buffer
	accountsMain([]string{"use", "second"}, &out, &errOut)

	// --session keeps working as before: the file given is used as it is, whatever is selected.
	custom := filepath.Join(t.TempDir(), "my-login.json")
	who, err := resolveLaunch(custom, "", "")
	if err != nil || who.path != custom || who.name != "" || who.login {
		t.Errorf("--session: %+v, %v", who, err)
	}
	sessionFile = who.path
	if sessionPath() != custom {
		t.Errorf("--session saves to %s", sessionPath())
	}
	if err := (&Session{UserID: 9, Token: testTokenA}).save(); err != nil {
		t.Fatal(err)
	}
	if s := loadSession(); s == nil || s.UserID != 9 {
		t.Error("the --session file does not hold the login saved to it")
	}
	if s := loadSessionFrom(accountPath("second")); s == nil || s.UserID != 2 {
		t.Error("--session touched a named account")
	}
	sessionFile = ""

	for _, c := range [][3]string{{custom, "second", ""}, {custom, "", "third"}, {"", "second", "third"}, {custom, "second", "third"}} {
		if _, err := resolveLaunch(c[0], c[1], c[2]); err == nil {
			t.Errorf("session=%q account=%q login=%q was accepted", c[0], c[1], c[2])
		}
	}
	_, err = resolveLaunch("", "nobody", "")
	if err == nil || !strings.Contains(err.Error(), "chtui login nobody") || !strings.Contains(err.Error(), "second") {
		t.Errorf("--account nobody: %v", err)
	}
}

// Nothing that lists or describes accounts shows a credential.
func TestAccountOutputHasNoCredentials(t *testing.T) {
	testConfig(t)
	signIn(t, "default", 1, testTokenA)
	signIn(t, "second", 2, testTokenB)
	signIn(t, "copy", 1, testTokenA) // the same Clubhouse account under another name

	var text bytes.Buffer
	accountsMain(nil, &text, &text)
	accountsMain([]string{"use", "second"}, &text, &text)
	accountsMain(nil, &text, &text)
	accountsMain([]string{"use", "nobody"}, &text, &text)
	for _, c := range [][3]string{{"", "", "second"}, {"", "nobody", ""}, {"x", "second", ""}} {
		if _, err := resolveLaunch(c[0], c[1], c[2]); err != nil {
			text.WriteString(err.Error())
		}
	}
	_, _, err := diagSessions("", "default", "", "copy")
	text.WriteString(err.Error())
	got := text.String()

	for _, want := range []string{"Person second", "@user_second", "user 2", accountPath("second"), "* second", `same Clubhouse account as "default"`} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %q\n%s", want, got)
		}
	}
	for _, secret := range []string{"tok-", "secret", "0123456789abcdef", "DEVICE-"} {
		if strings.Contains(got, secret) {
			t.Errorf("output contains %q\n%s", secret, got)
		}
	}
}

func TestDiagSessions(t *testing.T) {
	testConfig(t)
	signIn(t, "listener", 1, testTokenA)
	signIn(t, "observer", 2, testTokenB)
	signIn(t, "copy", 1, testTokenA)
	file := filepath.Join(t.TempDir(), "observer.json")
	raw, _ := json.Marshal(Session{UserID: 2, Token: testTokenB})
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	listenerFile := accountPath("listener")

	ok := [][4]string{
		{"", "listener", "", "observer"},
		{"", "listener", file, ""},   // a name and a file together
		{listenerFile, "", file, ""}, // files only, as before
		{listenerFile, "", "", "observer"},
	}
	for _, c := range ok {
		l, o, err := diagSessions(c[0], c[1], c[2], c[3])
		if err != nil || l.UserID != 1 || o.UserID != 2 {
			t.Errorf("%v: %v", c, err)
		}
	}
	bad := map[string][4]string{
		"both for the listener":         {listenerFile, "listener", "", "observer"},
		"both for the observer":         {"", "listener", file, "observer"},
		"same account, different names": {"", "listener", "", "copy"},
		"same account, name and file":   {"", "copy", listenerFile, ""},
		"same account, same name":       {"", "listener", "", "listener"},
		"unknown account":               {"", "listener", "", "nobody"},
		"file without a login":          {filepath.Join(t.TempDir(), "none.json"), "", "", "observer"},
	}
	for name, c := range bad {
		if _, _, err := diagSessions(c[0], c[1], c[2], c[3]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A live run given one Clubhouse account twice stops before any request is made.
func TestDiagRefusesSameAccountBeforeAnyRequest(t *testing.T) {
	testConfig(t)
	signIn(t, "listener", 1, testTokenA)
	signIn(t, "copy", 1, testTokenA)
	signIn(t, "observer", 2, testTokenB)
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(500) }))
	defer srv.Close()

	base := []string{"--api", srv.URL, "--room", "testroom", "--confirm-test", "--clubdeck", filepath.Join(t.TempDir(), "no-clubdeck.app")}
	for _, args := range [][]string{
		{"--listener-account", "listener", "--observer-account", "copy"},
		{"--listener-account", "listener", "--observer-session", accountPath("copy")},
		{"--listener-account", "listener", "--listener-session", accountPath("listener"), "--observer-account", "observer"},
		{"--listener-account", "listener", "--observer-account", "../observer"},
		{"--listener-account", "listener"},
		// Two different accounts get past the account checks and stop at the missing audio SDK, still before any request.
		{"--listener-account", "listener", "--observer-account", "observer"},
	} {
		if code := diagMain(append(args, base...)); code == 0 {
			t.Errorf("diag %v started", args)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests were made", n)
	}
}
