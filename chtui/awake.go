package main

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// Keeping the Mac awake while we are in a room's audio has two parts:
//
//   - caffeinate holds off idle sleep for as long as the audio helper lives.
//   - Closing the lid sleeps a MacBook no matter what caffeinate says, unless
//     "pmset disablesleep" is on. That needs root, so it only works when sudo
//     lets us run that one command without a password (see lidSetupHint).
//
// With both in place the Mac, and whatever is playing into the input device
// (Spotify), keeps running with the lid shut.

const lidSudoers = "/etc/sudoers.d/chtui-lid"

// lidWatchdog turns lid-close sleep back on when it is told to stop, or when
// chtui ($1) is gone, so a crash cannot leave the Mac awake in a bag forever.
const lidWatchdog = `trap 'exit 0' TERM INT HUP
trap '/usr/bin/sudo -n /usr/bin/pmset -a disablesleep 0' EXIT
while kill -0 "$1" 2>/dev/null; do sleep 1; done`

var lid struct {
	sync.Mutex
	users    int           // streams that want the lid guard
	watchdog *exec.Cmd     // set while we are the one who turned sleep off
	gone     chan struct{} // closed when the last watchdog has put sleep back
	note     string        // what we told the user when the guard went up
}

func lidSetupHint() string {
	user := os.Getenv("USER")
	if user == "" {
		user = "$USER"
	}
	return "Closing the lid will still sleep the Mac and cut the stream. To allow it, run once:  " +
		"echo '" + user + " ALL=(root) NOPASSWD: /usr/bin/pmset -a disablesleep 0, /usr/bin/pmset -a disablesleep 1' | sudo tee " +
		lidSudoers + " && sudo chmod 440 " + lidSudoers
}

// lidSleepDisabled reports whether "pmset disablesleep" is already on.
func lidSleepDisabled() bool {
	out, err := exec.Command("/usr/bin/pmset", "-g").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "SleepDisabled" {
			return f[1] == "1"
		}
	}
	return false
}

func pmsetDisableSleep(on string) error {
	return exec.Command("/usr/bin/sudo", "-n", "/usr/bin/pmset", "-a", "disablesleep", on).Run()
}

// holdLid turns lid-close sleep off for the first stream and returns what to tell the user.
func holdLid() string {
	lid.Lock()
	defer lid.Unlock()
	lid.users++
	if lid.users > 1 {
		return ""
	}
	if lid.gone != nil { // a watchdog from a moment ago is still putting sleep back
		<-lid.gone
		lid.gone = nil
	}
	if lidSleepDisabled() {
		lid.note = "Keeping the Mac awake. Lid-close sleep is already off, so the stream survives a closed lid."
		return lid.note
	}
	if pmsetDisableSleep("1") != nil {
		lid.note = "Keeping the Mac awake while idle. " + lidSetupHint()
		return lid.note
	}
	w := exec.Command("/bin/sh", "-c", lidWatchdog, "chtui-lid", strconv.Itoa(os.Getpid()))
	w.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // a Ctrl-C in the terminal must not race it
	if w.Start() != nil {
		pmsetDisableSleep("0")
		lid.note = "Keeping the Mac awake while idle. Could not guard lid-close sleep, so closing the lid will cut the stream."
		return lid.note
	}
	lid.watchdog = w
	lid.note = "Keeping the Mac awake, lid closed included, until you leave the room. On battery it will run until the battery is empty."
	return lid.note
}

// releaseLid puts lid-close sleep back when the last stream is gone.
func releaseLid() {
	lid.Lock()
	defer lid.Unlock()
	lid.users--
	if lid.users > 0 || lid.watchdog == nil {
		return
	}
	w := lid.watchdog
	lid.watchdog = nil
	gone := make(chan struct{})
	lid.gone = gone
	w.Process.Signal(syscall.SIGTERM)
	go func() {
		w.Wait()
		close(gone)
	}()
}

// keepAwake holds the Mac awake for as long as pid (the audio helper) lives.
// It returns a line for the log and a func to call once pid has exited.
func keepAwake(pid int) (string, func()) {
	// -i idle sleep, -m disk sleep, -s system sleep on AC power; -w ends it with the helper.
	c := exec.Command("/usr/bin/caffeinate", "-ims", "-w", strconv.Itoa(pid))
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if c.Start() == nil {
		go c.Wait()
	}
	return holdLid(), releaseLid
}

// waitLid blocks until lid-close sleep is back on, for use right before chtui exits.
func waitLid() {
	lid.Lock()
	gone := lid.gone
	lid.Unlock()
	if gone != nil {
		<-gone
	}
}
