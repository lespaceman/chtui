package main

import (
	"bufio"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The audio side runs in a helper process: Clubdeck's own Electron binary,
// started as plain Node, loading the Agora native SDK bundled with Clubdeck.

//go:embed worker.cjs
var workerSource []byte

//go:embed native/transcript.dylib
var transcriptPlugin []byte

// Device is an audio input or output. Its name is what identifies it: the ids
// the SDK hands out change whenever the device is plugged back in.
type Device struct {
	Name string `json:"name"`
}

// AudioEvent is one "@@{json}" line from the worker.
type AudioEvent struct {
	Type            string   `json:"type"`
	Kind            string   `json:"kind"` // "input" or "output", for a lost device
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Message         string   `json:"message"`
	State           string   `json:"state"`
	Why             string   `json:"why"`
	UID             int64    `json:"uid"`
	Level           int      `json:"level"`
	Speaking        bool     `json:"speaking"`
	Muted           bool     `json:"muted"`
	Bytes           int64    `json:"bytes"`
	Kbps            float64  `json:"kbps"`
	Channels        int      `json:"channels"`
	SampleRate      int      `json:"sampleRate"`
	Loss            float64  `json:"loss"`
	RTT             float64  `json:"rtt"`
	RxBytes         int64    `json:"rxBytes"` // audio bytes received so far on this connection
	RxKbps          float64  `json:"rxKbps"`
	Frozen          float64  `json:"frozen"` // share of a remote stream's time spent frozen, in percent
	Devices         []Device `json:"devices"`
	Outputs         []Device `json:"outputs"`
	On              bool     `json:"on"`
	Data            string   `json:"data"` // bounded room-audio chunk, never a model-selected file
	LastVoiceMS     int64    `json:"last_voice_ms"`
	SegmentSequence uint64   `json:"segment_sequence"`
	EndReason       string   `json:"end_reason"`
	StartedMS       int64    `json:"started_ms"`
	AtMS            int64    `json:"at_ms"`
	Completed       bool     `json:"completed"`
	Speakers        []struct {
		UID   int64 `json:"uid"`
		Level int   `json:"level"`
	} `json:"speakers"`
}

type Audio struct {
	clubdeck  string // path to Clubdeck.app
	appID     string
	bitrate   int    // kbps to publish at
	output    string // name of the device the room plays on; empty for the Mac's default
	fake      bool   // simulate the audio helper, for trying the interface without going on air
	diag      bool   // also report what is received from each remote stream
	voiceOnly bool   // publish generated audio with the microphone silenced
}

func (a Audio) bin() string { return filepath.Join(a.clubdeck, "Contents/MacOS/Clubdeck") }
func (a Audio) addon() string {
	return filepath.Join(a.clubdeck, "Contents/Resources/app.asar.unpacked/node_modules/agora-electron-sdk/build/Release/agora_node_ext.node")
}

func (a Audio) check() error {
	for _, p := range []string{a.bin(), a.addon()} {
		if _, err := os.Stat(p); err != nil {
			return fmt.Errorf("audio needs the Agora SDK inside Clubdeck, not found at %s (pass --clubdeck <path to Clubdeck.app>)", p)
		}
	}
	return nil
}

// spawn writes the worker to a private temp dir and starts it with cfg.
func (a Audio) spawn(cfg map[string]any) (*exec.Cmd, string, error) {
	if err := a.check(); err != nil {
		return nil, "", err
	}
	dir, err := os.MkdirTemp("", "chtui-")
	if err != nil {
		return nil, "", err
	}
	script := filepath.Join(dir, "worker.cjs")
	if err := os.WriteFile(script, workerSource, 0o600); err != nil {
		os.RemoveAll(dir)
		return nil, "", err
	}
	if cfg["mode"] == "stream" && !a.voiceOnly {
		plugin := filepath.Join(dir, "transcript.dylib")
		if err := os.WriteFile(plugin, transcriptPlugin, 0o600); err != nil {
			os.RemoveAll(dir)
			return nil, "", err
		}
		cfg["transcriptPlugin"] = plugin
	}
	cfg["addon"] = a.addon()
	cfg["appId"] = a.appID
	cfg["logFile"] = filepath.Join(dir, "agora.log")
	raw, _ := json.Marshal(cfg)
	cmd := exec.Command(a.bin(), script)
	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, "OPENAI_API_KEY=") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "ELECTRON_RUN_AS_NODE=1", "CHTUI_WORKER_CFG="+string(raw))
	// Own process group, so a Ctrl-C in the terminal does not kill it before it leaves the channel.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, dir, nil
}

func parseEvent(line string) (AudioEvent, bool) {
	var e AudioEvent
	rest, ok := strings.CutPrefix(line, "@@")
	if !ok || json.Unmarshal([]byte(rest), &e) != nil {
		return e, false
	}
	return e, true
}

// The last input the user picked, remembered between runs.
// It belongs to the Mac, not to an account, so every account shares it.
func devicePrefPath() string { return filepath.Join(configDir(), "device.json") }

// Devices are remembered by name: ids do not survive a restart.
type devicePref struct {
	Name   string `json:"name"`             // input
	Output string `json:"output,omitempty"` // where the room plays; empty for the Mac's default
}

// plainName drops the "default (…)" the SDK wraps around the Mac's default
// device. Older versions saved names with it.
func plainName(name string) string {
	if rest, ok := strings.CutPrefix(name, "default ("); ok && strings.HasSuffix(rest, ")") {
		return strings.TrimSuffix(rest, ")")
	}
	return name
}

func loadDevicePref() devicePref {
	var p devicePref
	if raw, err := os.ReadFile(devicePrefPath()); err == nil {
		json.Unmarshal(raw, &p)
	}
	p.Name, p.Output = plainName(p.Name), plainName(p.Output)
	return p
}

func saveDevicePref(p devicePref) {
	if os.MkdirAll(filepath.Dir(devicePrefPath()), 0o700) == nil {
		raw, _ := json.Marshal(p)
		os.WriteFile(devicePrefPath(), raw, 0o600)
	}
}

// ListDevices returns the Mac's audio inputs and outputs as the Agora SDK sees them.
func (a Audio) ListDevices() (inputs, outputs []Device, err error) {
	if a.fake {
		return []Device{{Name: "Simulated Microphone"}, {Name: "Simulated Loopback"}},
			[]Device{{Name: "Simulated Speakers"}, {Name: "Simulated Headphones"}}, nil
	}
	cmd, dir, err := a.spawn(map[string]any{"mode": "devices"})
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	outBytes, err := cmd.Output()
	for _, line := range strings.Split(string(outBytes), "\n") {
		e, ok := parseEvent(line)
		if !ok {
			continue
		}
		if e.Type == "devices" {
			return e.Devices, e.Outputs, nil
		}
		if e.Type == "fatal" {
			return nil, nil, errors.New(e.Message)
		}
	}
	if err != nil {
		return nil, nil, fmt.Errorf("could not list audio devices: %w", err)
	}
	return nil, nil, errors.New("could not list audio devices: the audio helper printed nothing")
}

// Stream is a running audio worker connected to one room, publishing or just listening.
type Stream struct {
	Events chan AudioEvent // closed when the worker exits
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	dir    string
	done   chan struct{}
	once   sync.Once
}

// Start connects to a room's audio. As a speaker it publishes the named input;
// as a listener input is ignored. listen says whether the room is played out
// loud, and muted whether a speaker starts with nothing going out.
func (a Audio) Start(channel, token string, uid int64, speaker bool, input string, listen, muted bool) (*Stream, error) {
	if a.fake {
		return fakeStream(), nil
	}
	role := "audience"
	if speaker {
		role = "speaker"
	}
	cmd, dir, err := a.spawn(map[string]any{"mode": "stream", "channel": channel, "token": token, "uid": uid,
		"role": role, "input": input, "listen": listen, "muted": muted, "bitrate": a.bitrate, "output": a.output, "diag": a.diag, "voiceOnly": a.voiceOnly})
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("could not start the audio helper: %w", err)
	}
	s := &Stream{Events: make(chan AudioEvent, 64), cmd: cmd, stdin: stdin, dir: dir, done: make(chan struct{})}
	note, letSleep := keepAwake(cmd.Process.Pid)
	if note != "" {
		s.Events <- AudioEvent{Type: "note", Message: note}
	}
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			if e, ok := parseEvent(sc.Text()); ok {
				s.Events <- e
			}
		}
		cmd.Wait()
		letSleep()
		os.RemoveAll(dir)
		close(s.Events)
		close(s.done)
	}()
	return s, nil
}

func (s *Stream) SetMuted(muted bool) {
	if muted {
		io.WriteString(s.stdin, "mute\n")
	} else {
		io.WriteString(s.stdin, "unmute\n")
	}
}

type greetingPlayback struct {
	ID             string `json:"id"`
	File           string `json:"file"`
	TimeoutMS      int    `json:"timeout_ms"`
	Kind           string `json:"kind,omitempty"`
	ExpiresMS      int64  `json:"expires_ms,omitempty"`
	ContextProfile bool   `json:"context_profile,omitempty"`
	LegacyFloor    bool   `json:"legacy_floor,omitempty"`
}

// PlayGreeting publishes a welcome or Aide reply through Agora's mixer. The
// worker removes it when playback ends; the stream directory is also removed
// on exit. JSON keeps paths and ids out of the line-command syntax.
func (s *Stream) PlayGreeting(command greetingPlayback, audio []byte) error {
	file, err := os.CreateTemp(s.dir, "greeting-*.wav")
	if err != nil {
		return err
	}
	path := file.Name()
	_, err = file.Write(audio)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err == nil {
		command.File = path
		command.TimeoutMS = min(max((len(audio)-44)*1000/48000+7000, 22000), 52000)
		raw, _ := json.Marshal(command)
		_, err = io.WriteString(s.stdin, "greeting "+string(raw)+"\n")
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

func (s *Stream) StopGreeting() { io.WriteString(s.stdin, "greeting-stop\n") }

func (s *Stream) StopWaitingGreeting(id string) {
	io.WriteString(s.stdin, "greeting-stop-waiting "+id+"\n")
}

func (s *Stream) SetTranscript(session string) {
	if session == "" {
		session = "off"
	}
	io.WriteString(s.stdin, "transcript "+session+"\n")
}

// SetDevice switches the input being streamed, by name, without reconnecting.
// A "device" event says what is on air once the switch has really happened.
func (s *Stream) SetDevice(name string) {
	io.WriteString(s.stdin, "device "+name+"\n")
}

// SetOutput switches the device the room plays on, by name, without reconnecting.
func (s *Stream) SetOutput(name string) {
	io.WriteString(s.stdin, "output "+name+"\n")
}

// ToAudience stops publishing but stays connected, for when we are moved off stage.
func (s *Stream) ToAudience() { io.WriteString(s.stdin, "role audience\n") }

// SetListen turns playing the room out loud on or off.
func (s *Stream) SetListen(on bool) {
	if on {
		io.WriteString(s.stdin, "listen on\n")
	} else {
		io.WriteString(s.stdin, "listen off\n")
	}
}

// Stop asks the worker to leave the Agora channel and waits for it to exit.
func (s *Stream) Stop() {
	s.once.Do(func() {
		io.WriteString(s.stdin, "stop\n")
		go func() { // keep the event channel drained so the reader can finish
			for range s.Events {
			}
		}()
		select {
		case <-s.done:
		case <-time.After(5 * time.Second):
			if s.cmd != nil {
				s.cmd.Process.Kill()
			}
			<-s.done
		}
	})
}

// fakeStream stands in for the audio helper: it answers the same commands and
// sends the same events, with made-up levels. Nothing touches the network.
func fakeStream() *Stream {
	r, w := io.Pipe()
	dir, _ := os.MkdirTemp("", "chtui-fake-")
	s := &Stream{Events: make(chan AudioEvent, 64), stdin: w, dir: dir, done: make(chan struct{})}
	cmds := make(chan string)
	go func() {
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			select {
			case cmds <- sc.Text():
			case <-s.done: // stopped: later commands go nowhere, as with the real helper
			}
		}
		close(cmds)
	}()
	go func() {
		defer close(s.done)
		defer close(s.Events)
		defer os.RemoveAll(dir)
		defer r.Close()
		s.Events <- AudioEvent{Type: "state", State: "connected"}
		s.Events <- AudioEvent{Type: "joined"}
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		for n := 0; ; n++ {
			select {
			case cmd, ok := <-cmds:
				switch {
				case !ok || cmd == "stop":
					return
				case cmd == "mute" || cmd == "unmute":
					s.Events <- AudioEvent{Type: "muted", Muted: cmd == "mute"}
				case cmd == "listen on" || cmd == "listen off":
					s.Events <- AudioEvent{Type: "listen", On: cmd == "listen on"}
				case strings.HasPrefix(cmd, "output "):
					s.Events <- AudioEvent{Type: "output", Name: cmd[7:]}
				case strings.HasPrefix(cmd, "device "):
					s.Events <- AudioEvent{Type: "device", Name: cmd[7:]}
				case strings.HasPrefix(cmd, "greeting "):
					var g greetingPlayback
					if json.Unmarshal([]byte(strings.TrimPrefix(cmd, "greeting ")), &g) == nil {
						os.Remove(g.File)
						now := time.Now().UnixMilli()
						if g.ExpiresMS != 0 && now >= g.ExpiresMS {
							s.Events <- AudioEvent{Type: "greeting-error", ID: g.ID, Why: "freshness", AtMS: now, Message: "Voice reply expired before playback."}
							continue
						}
						s.Events <- AudioEvent{Type: "greeting-started", ID: g.ID, AtMS: now}
						s.Events <- AudioEvent{Type: "greeting-ended", ID: g.ID, Completed: true}
					}
				}
			case <-tick.C:
				talk := AudioEvent{Type: "speakers"}
				talk.Speakers = append(talk.Speakers, struct {
					UID   int64 `json:"uid"`
					Level int   `json:"level"`
				}{int64(10 + n/12%3), 20 + n*37%60})
				s.Events <- talk
				s.Events <- AudioEvent{Type: "level", Level: n * 13 % 70}
				s.Events <- AudioEvent{Type: "stats", Bytes: int64(n) * 7200, Kbps: 192, Channels: 2, SampleRate: 48000}
			}
		}
	}()
	return s
}
