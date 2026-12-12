package main

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

func spokenUsername(username string) string {
	if !aideUsername.MatchString(username) || spokenNameParts(username) == "" {
		return ""
	}
	return strings.ToLower(username)
}

func spokenNameParts(username string) string {
	return strings.Join(strings.FieldsFunc(username, func(r rune) bool {
		return strings.ContainsRune("_.-", r)
	}), " ")
}

// Preserve punctuation inside handles so "tester-other" cannot call "tester".
// Both the written handle and its spoken words match the same account.
func wakeText(text, username string) string {
	words := strings.FieldsFunc(strings.ToLower(norm.NFC.String(text)), func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("_.-@", r))
	})
	for i, word := range words {
		word = strings.TrimPrefix(word, "@")
		if word != username {
			word = strings.TrimRight(word, ".")
		}
		if word == username {
			word = spokenNameParts(username)
		}
		words[i] = word
	}
	return strings.Join(strings.Fields(strings.Join(words, " ")), " ")
}

func (m model) voiceUsername() string {
	if m.client == nil || m.client.sess == nil {
		return ""
	}
	return spokenUsername(m.client.sess.Username)
}

type voiceAliases struct {
	username string
	profile  []string
}

func (a voiceAliases) names() []string {
	if a.username == "" {
		return a.profile
	}
	return append([]string{a.username}, a.profile...)
}

func (m model) voiceAliases() voiceAliases {
	if m.client == nil || m.client.sess == nil {
		return voiceAliases{}
	}
	s := m.client.sess
	aliases := voiceAliases{username: m.voiceUsername()}
	display, first, last := s.Name, s.FirstName, s.LastName
	if m.sh != nil && m.sh.live != nil {
		for _, user := range m.sh.live.users {
			if user.UserID != s.UserID {
				continue
			}
			if user.Name != "" && user.Name != display {
				display, first, last = user.Name, "", ""
			}
			if user.FirstName != "" {
				first = user.FirstName
			}
			if user.LastName != "" {
				last = user.LastName
			}
			break
		}
	}
	for _, name := range spokenProfileNames(display, first, last) {
		if name != "" && name != aliases.username && !slices.Contains(aliases.profile, name) {
			aliases.profile = append(aliases.profile, name)
		}
	}
	return aliases
}

func spokenProfileNames(display, first, last string) [2]string {
	var firstWord, lastWord string
	for _, part := range strings.Fields(display) {
		if !strings.ContainsFunc(part, unicode.IsLetter) {
			continue
		}
		if firstWord == "" {
			firstWord = part
		} else {
			lastWord = part
		}
	}
	if first == "" {
		first = firstWord
	}
	if last == "" {
		last = lastWord
	}
	normalize := func(name string) string {
		name = wakeText(greetingText(name, 80), "")
		if !strings.ContainsFunc(name, unicode.IsLetter) {
			return ""
		}
		return name
	}
	return [2]string{normalize(first), normalize(last)}
}

// otherWakeMatches gives the address model public labels for people whose
// name or handle could also be the name spoken in this utterance.
func (m model) otherWakeMatches(aliases voiceAliases, text string) []string {
	var spoken []string
	for _, alias := range aliases.profile {
		if heardWakeName(text, alias) {
			spoken = append(spoken, alias)
		}
	}
	if len(spoken) == 0 {
		return nil
	}
	var matches []string
	for _, user := range m.sh.live.users {
		if user.UserID == m.client.sess.UserID {
			continue
		}
		names := spokenProfileNames(user.Name, user.FirstName, user.LastName)
		for _, alias := range spoken {
			if alias == names[0] || alias == names[1] || alias == spokenUsername(user.Username) {
				if label := userLabel(user); label != "" && !slices.Contains(matches, label) {
					matches = append(matches, label)
				}
				break
			}
		}
		if len(matches) == 4 {
			break
		}
	}
	return matches
}

func heardWakeName(text, name string) bool {
	return name != "" && strings.Contains(" "+wakeText(text, name)+" ", " "+spokenNameParts(name)+" ")
}

var wakeGreetings = []string{"hey ", "hi ", "hello ", "ഹേയ് "}

func hasSpeechQuotes(text string) bool {
	return strings.ContainsAny(text, "\"“”„«»‘") || strings.HasPrefix(strings.TrimSpace(text), "'") ||
		(strings.Contains(text, " '") && strings.HasSuffix(strings.TrimSpace(text), "'"))
}

func bareWakeName(text, name string) bool {
	if name == "" || hasSpeechQuotes(text) {
		return false
	}
	spoken, name := wakeText(text, name), spokenNameParts(name)
	return spoken == name || slices.ContainsFunc(wakeGreetings, func(greeting string) bool {
		return spoken == greeting+name
	})
}

func directVoiceCall(text, name string) bool {
	if name == "" || hasSpeechQuotes(text) {
		return false
	}
	if bareWakeName(text, name) {
		return true
	}
	if i := strings.IndexAny(text, ",!:"); i >= 0 {
		return bareWakeName(text[:i], name)
	}
	return false
}

var stopPhrases = []string{
	"stop", "stop it", "stop talking", "shut up", "be quiet", "quiet", "enough", "that s enough",
	"cancel", "never mind", "nevermind", "hush", "silence", "stop stop", "ok stop", "okay stop",
	"നിർത്തൂ", "നിർത്തു",
}

func isStopRequest(text, username string) bool {
	if username == "" || hasSpeechQuotes(text) || strings.ContainsRune(text, '?') {
		return false
	}
	spoken, username := wakeText(text, username), spokenNameParts(username)
	for _, greeting := range wakeGreetings {
		spoken = strings.TrimPrefix(spoken, greeting)
	}
	spoken = strings.TrimPrefix(strings.TrimPrefix(spoken, "okay "), "ok ")
	// Match the complete command, with the exact username at either end.
	command, matched := strings.CutPrefix(spoken, username+" ")
	if !matched {
		command, matched = strings.CutSuffix(spoken, " "+username)
	}
	if !matched {
		return false
	}
	for _, polite := range []string{"please", "ദയവായി"} {
		command = strings.TrimPrefix(command, polite+" ")
		command = strings.TrimSuffix(command, " "+polite)
	}
	return slices.Contains(stopPhrases, command)
}
