package main

// Named accounts: several saved logins, one file each, and which of them a
// plain "chtui" opens. Everything here is local; nothing calls Clubhouse.
//
//	<config>/chtui/session.json          the account named "default" (the original place)
//	<config>/chtui/accounts/NAME.json    every other account
//	<config>/chtui/active                the name "chtui" opens with; absent means default

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const defaultAccount = "default"

// configDirOverride replaces the config directory, for tests.
var configDirOverride string

func configDir() string {
	if configDirOverride != "" {
		return configDirOverride
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "chtui")
}

func accountsDir() string { return filepath.Join(configDir(), "accounts") }
func activePath() string  { return filepath.Join(configDir(), "active") }

// A name becomes a file name, so it is kept to characters that cannot leave
// the accounts directory or collide on a case-insensitive disk.
var accountName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

func checkAccountName(name string) error {
	if !accountName.MatchString(name) {
		return fmt.Errorf("%q is not a usable account name: use 1 to 32 lowercase letters, digits, - or _, starting with a letter or digit", name)
	}
	return nil
}

// accountPath is where the named account's login is kept. The name must have passed checkAccountName.
func accountPath(name string) string {
	if name == defaultAccount {
		return filepath.Join(configDir(), "session.json")
	}
	return filepath.Join(accountsDir(), name+".json")
}

// writePrivate replaces a file holding credentials or settings so that only
// the user can read it, whatever permissions the old file had. Directories
// chtui owns are made private too.
func writePrivate(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if dir == accountsDir() {
		if err := os.Chmod(configDir(), 0o700); err != nil {
			return err
		}
	}
	if dir == configDir() || dir == accountsDir() {
		if err := os.Chmod(dir, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, ".chtui-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// activeAccount is the account a plain "chtui" opens with.
func activeAccount() string {
	raw, err := os.ReadFile(activePath())
	name := strings.TrimSpace(string(raw))
	if err != nil || checkAccountName(name) != nil {
		return defaultAccount
	}
	return name
}

// savedAccounts lists the accounts on this machine: default first, then by name.
func savedAccounts() []string {
	names := []string{defaultAccount}
	entries, _ := os.ReadDir(accountsDir())
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if ok && !e.IsDir() && name != defaultAccount && checkAccountName(name) == nil {
			names = append(names, name)
		}
	}
	slices.Sort(names[1:])
	return names
}

// sameAccountAs names another saved account holding the same Clubhouse user, if any.
func sameAccountAs(name string, userID int64) string {
	for _, other := range savedAccounts() {
		if other == name {
			continue
		}
		if s := loadSessionFrom(accountPath(other)); s != nil && s.UserID == userID {
			return other
		}
	}
	return ""
}

func signedInNames() string {
	var names []string
	for _, n := range savedAccounts() {
		if loadSessionFrom(accountPath(n)) != nil {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return "none yet"
	}
	return strings.Join(names, ", ")
}

func noSuchAccount(name string) error {
	return fmt.Errorf("there is no saved login for the account %q (signed in: %s). Sign it in with: chtui login %s", name, signedInNames(), name)
}

// launch says which login file a run of the interface uses.
type launch struct {
	path  string // empty for the default file
	name  string // the account's name, when it has one
	login bool   // signing a new account in
}

// resolveLaunch works out the login file from --session, --account and
// "chtui login NAME", of which at most one may be given. With none, the
// account chosen with "chtui accounts use" is opened.
func resolveLaunch(session, account, login string) (launch, error) {
	given := 0
	for _, v := range []string{session, account, login} {
		if v != "" {
			given++
		}
	}
	if given > 1 {
		return launch{}, errors.New("give only one of --session FILE, --account NAME and login NAME: each names where the login is kept")
	}
	switch {
	case login != "":
		if err := checkAccountName(login); err != nil {
			return launch{}, err
		}
		path := accountPath(login)
		if s := loadSessionFrom(path); s != nil {
			return launch{}, fmt.Errorf("the account %q is already signed in as %s. Open it with `chtui --account %s`, or pick another name; to replace it, sign out there first (press o on the rooms screen)",
				login, describeSession(s), login)
		}
		return launch{path: path, name: login, login: true}, nil
	case account != "":
		if err := checkAccountName(account); err != nil {
			return launch{}, err
		}
		path := accountPath(account)
		if loadSessionFrom(path) == nil && account != defaultAccount {
			return launch{}, noSuchAccount(account)
		}
		return launch{path: path, name: account}, nil
	case session != "":
		return launch{path: session}, nil
	}
	name := activeAccount()
	if name == defaultAccount {
		return launch{name: defaultAccount}, nil
	}
	if loadSessionFrom(accountPath(name)) == nil {
		return launch{}, fmt.Errorf("the selected account %q has no saved login. Sign it in with `chtui login %s`, or go back with `chtui accounts use default`", name, name)
	}
	return launch{path: accountPath(name), name: name}, nil
}

// describeSession names the person a login belongs to. It never includes credentials.
func describeSession(s *Session) string {
	who := s.Name
	if who == "" {
		who = "(no name)"
	}
	if s.Username != "" {
		who += " (@" + s.Username + ")"
	}
	return fmt.Sprintf("%s, user %d", who, s.UserID)
}

const accountsUsage = `Accounts are saved logins, each in its own file. Managing them never contacts Clubhouse.

  chtui accounts              list the saved accounts and which one opens by default
  chtui accounts use NAME     open NAME from now on when chtui is started without --account
  chtui login NAME            sign a new account in under NAME (asks for a phone number and a code)
  chtui --account NAME        open chtui as NAME, this once

The login chtui had before accounts existed is the account "default".
`

// accountsMain is "chtui accounts". It returns the exit code.
func accountsMain(args []string, out, errOut io.Writer) int {
	fail := func(format string, a ...any) int {
		fmt.Fprintf(errOut, "chtui accounts: "+format+"\n", a...)
		return 1
	}
	switch {
	case len(args) == 0 || (len(args) == 1 && args[0] == "list"):
		listAccounts(out)
		return 0
	case len(args) == 2 && args[0] == "use":
		name := args[1]
		if err := checkAccountName(name); err != nil {
			return fail("%v", err)
		}
		s := loadSessionFrom(accountPath(name))
		if s == nil && name != defaultAccount {
			return fail("%v", noSuchAccount(name))
		}
		if err := writePrivate(activePath(), []byte(name+"\n")); err != nil {
			return fail("could not save the selection: %v", err)
		}
		who := "not signed in yet"
		if s != nil {
			who = describeSession(s)
		}
		fmt.Fprintf(out, "chtui now opens as %q (%s).\nA chtui that is already running keeps the account it started with; quit and start it again to switch.\n", name, who)
		return 0
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help"):
		fmt.Fprint(out, accountsUsage)
		return 0
	}
	fmt.Fprint(errOut, accountsUsage)
	return 2
}

func listAccounts(out io.Writer) {
	active := activeAccount()
	seen := map[int64]string{}
	fmt.Fprintln(out, "Saved accounts (* opens by default):")
	for _, name := range savedAccounts() {
		mark := " "
		if name == active {
			mark = "*"
		}
		s := loadSessionFrom(accountPath(name))
		who := "not signed in"
		if s != nil {
			who = describeSession(s)
			if first, dup := seen[s.UserID]; dup {
				who += fmt.Sprintf(" [same Clubhouse account as %q]", first)
			} else {
				seen[s.UserID] = name
			}
		}
		fmt.Fprintf(out, "%s %-12s %s\n    %s\n", mark, name, who, accountPath(name))
	}
	if !slices.Contains(savedAccounts(), active) {
		fmt.Fprintf(out, "* %-12s selected, but it has no saved login\n", active)
	}
	fmt.Fprint(out, "\nSign another account in:  chtui login NAME\nOpen one this once:       chtui --account NAME\nChange the default:       chtui accounts use NAME\n")
}

// diagSessions loads the two logins a live diagnostic run uses, each given
// either as a file or as an account name, and checks they are two different
// Clubhouse accounts. It reads local files only.
func diagSessions(listenerFile, listenerAccount, observerFile, observerAccount string) (listener, observer *Session, err error) {
	pick := func(role, file, account string) (*Session, error) {
		if file != "" && account != "" {
			return nil, fmt.Errorf("give either --%s-session or --%s-account, not both", role, role)
		}
		if account != "" {
			if err := checkAccountName(account); err != nil {
				return nil, fmt.Errorf("--%s-account: %w", role, err)
			}
			s := loadSessionFrom(accountPath(account))
			if s == nil {
				return nil, fmt.Errorf("--%s-account: %w", role, noSuchAccount(account))
			}
			return s, nil
		}
		s := loadSessionFrom(file)
		if s == nil {
			return nil, fmt.Errorf("--%s-session: %s holds no login; sign in with `chtui --session %s`, or use a named account (`chtui login NAME`, then --%s-account NAME)", role, file, file, role)
		}
		return s, nil
	}
	if listener, err = pick("listener", listenerFile, listenerAccount); err != nil {
		return nil, nil, err
	}
	if observer, err = pick("observer", observerFile, observerAccount); err != nil {
		return nil, nil, err
	}
	if listener.UserID == observer.UserID {
		return nil, nil, fmt.Errorf("the listener and the observer are the same Clubhouse account (user %d), whatever the names or files say; the observer must be a separate account. Sign a second one in with `chtui login NAME`", listener.UserID)
	}
	return listener, observer, nil
}
