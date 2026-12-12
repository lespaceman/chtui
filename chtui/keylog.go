package main

// Key log: set CHTUI_KEYLOG to a file path and every key the terminal sends
// is appended to it, with the screen chtui was on. It exists to find keys
// that a terminal, tmux or ssh swallows before they reach chtui.

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

var (
	keyLogOnce sync.Once
	keyLogFile *os.File
)

func keyLog() *os.File {
	keyLogOnce.Do(func() {
		path := strings.TrimSpace(os.Getenv("CHTUI_KEYLOG"))
		if path == "" {
			return
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err == nil {
			keyLogFile = f
			fmt.Fprintf(f, "--- chtui key log started %s (TERM=%s TERM_PROGRAM=%s TMUX=%t)\n",
				time.Now().Format(time.RFC3339), os.Getenv("TERM"), os.Getenv("TERM_PROGRAM"), os.Getenv("TMUX") != "")
		}
	})
	return keyLogFile
}

// logInput records key events and any input message chtui does not define
// itself, such as an escape sequence the terminal sent that was not understood.
func (m model) logInput(msg tea.Msg) {
	f := keyLog()
	if f == nil {
		return
	}
	at := time.Now().Format("15:04:05.000")
	switch k := msg.(type) {
	case tea.KeyPressMsg:
		fmt.Fprintf(f, "%s press   %-14q code=%#x text=%q mod=%v screen=%v asking=%t picking=%t info=%t help=%t\n",
			at, k.String(), k.Code, k.Text, k.Mod, m.screen, m.asking, m.picking, m.showInfo, m.showHelp)
	case tea.KeyReleaseMsg:
		fmt.Fprintf(f, "%s release %-14q code=%#x\n", at, k.String(), k.Code)
	default:
		if t := fmt.Sprintf("%T", msg); !strings.HasPrefix(t, "main.") && !strings.Contains(t, "Tick") &&
			!strings.Contains(t, "spinner.") && !strings.Contains(t, "WindowSize") && !strings.Contains(t, "Mouse") {
			fmt.Fprintf(f, "%s other   %s %+v\n", at, t, msg)
		}
	}
}
