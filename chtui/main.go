// chtui signs in to Clubhouse, joins (or starts) a room and streams an audio
// input device into it.
//
// The HTTP API follows ../clubdeck-api. Audio goes through the Agora SDK that
// ships inside Clubdeck.app, so Clubdeck must be installed.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func main() {
	args, login := os.Args[1:], ""
	if len(args) > 0 {
		switch args[0] {
		case "diag":
			os.Exit(diagMain(args[1:]))
		case "debate":
			os.Exit(debateMain(args[1:], os.Stdout, os.Stderr))
		case "cofollows":
			os.Exit(cofollowsMain(args[1:], os.Stdout, os.Stderr))
		case "accounts":
			os.Exit(accountsMain(args[1:], os.Stdout, os.Stderr))
		case "login":
			if len(args) < 2 || strings.HasPrefix(args[1], "-") {
				fmt.Fprint(os.Stderr, "chtui login NAME: give the new account a name, for example `chtui login listener`\n\n"+accountsUsage)
				os.Exit(2)
			}
			login, args = args[1], args[2:]
		}
	}
	flag.Usage = func() {
		fmt.Fprint(os.Stderr, "chtui [flags]            open the interface\nchtui accounts           list saved accounts; `chtui accounts use NAME` picks the default\nchtui login NAME         sign another account in under NAME\nchtui debate             run a two-agent room debate; see `chtui debate -h`\nchtui cofollows USER_ID  export a user's cofollows (Friends tab) as CSV; see `chtui cofollows -h`\nchtui diag               diagnostic mode; see `chtui diag -h`\n\nFlags:\n")
		flag.PrintDefaults()
	}
	session := flag.String("session", "", "keep the login in this file instead of an account (not with --account)")
	account := flag.String("account", "", "open this saved account; see `chtui accounts`")
	clubdeck := flag.String("clubdeck", "/Applications/Clubdeck.app", "path to Clubdeck.app, which provides the Agora audio SDK")
	api := flag.String("api", defaultAPI, "Clubhouse API root")
	bitrate := flag.Int("bitrate", 192, "stereo bitrate to publish at, in kbps (the audio profile alone gives 128)")
	listDevices := flag.Bool("devices", false, "print the audio input and output devices and exit")
	flag.CommandLine.Parse(args)
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "chtui: unexpected argument %q\n", flag.Arg(0))
		flag.Usage()
		os.Exit(2)
	}
	who, err := resolveLaunch(*session, *account, login)
	if err != nil {
		fmt.Fprintln(os.Stderr, "chtui:", err)
		os.Exit(1)
	}
	sessionFile = who.path

	client := newClient(*api)
	client.sess = loadSession()
	// CHTUI_FAKE_AUDIO=1 simulates the audio helper, to try the interface without going on air.
	audio := Audio{clubdeck: *clubdeck, appID: defaultAgoraKey, bitrate: *bitrate, fake: os.Getenv("CHTUI_FAKE_AUDIO") != ""}
	if client.sess != nil && client.sess.AgoraKey != "" {
		audio.appID = client.sess.AgoraKey
	}

	if *listDevices {
		inputs, outputs, err := audio.ListDevices()
		if err != nil {
			fmt.Fprintln(os.Stderr, "chtui:", err)
			os.Exit(1)
		}
		fmt.Println("Inputs:")
		for _, d := range inputs {
			fmt.Println("  " + d.Name)
		}
		fmt.Println("Outputs:")
		for _, d := range outputs {
			fmt.Println("  " + d.Name)
		}
		return
	}

	sh := &shared{}
	m := newModel(client, audio, sh)
	if err := m.greeter.validateTranscriptionProfile(); err != nil {
		fmt.Fprintln(os.Stderr, "chtui:", err)
		os.Exit(2)
	}
	if who.login || (who.name != "" && who.name != defaultAccount) {
		// An explicit login uses phone sign-in, including login default.
		// Other named accounts also keep Clubdeck's saved login separate.
		m.account, m.clubdeck = who.name, nil
	}
	_, err = tea.NewProgram(m).Run()
	if who.login {
		if s := loadSession(); s != nil {
			fmt.Printf("Saved the account %q (%s).\nOpen it with: chtui --account %s\nMake it the default with: chtui accounts use %s\n", who.name, describeSession(s), who.name, who.name)
		} else {
			fmt.Printf("The account %q was not signed in; nothing was saved.\n", who.name)
		}
	}
	if sh.live != nil { // killed mid-stream: still leave the room
		fmt.Println(closeLive(client, sh.live, sh.live.room.Created))
	}
	waitLid() // let lid-close sleep be switched back on before we go
	if err != nil {
		fmt.Fprintln(os.Stderr, "chtui:", err)
		os.Exit(1)
	}
}
