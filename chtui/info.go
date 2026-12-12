package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
)

// The details view shows everything Clubhouse sent about a room or a person,
// ids included, as a flat list of fields.

// infoFirst are the fields worth reading first; the rest follow alphabetically.
var infoFirst = []string{"channel", "channel_id", "topic", "url", "creator_user_profile_id", "time_created",
	"user_id", "name", "username", "photo_url"}

type infoRow struct{ key, value string }

// flatten turns decoded JSON into rows, naming nested fields like "club.name" and "links[0].url".
func flatten(prefix string, v any, rows *[]infoRow) {
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		rank := func(k string) int {
			if prefix == "" {
				for i, f := range infoFirst {
					if f == k {
						return i
					}
				}
			}
			return len(infoFirst)
		}
		sort.Slice(keys, func(i, j int) bool {
			if ri, rj := rank(keys[i]), rank(keys[j]); ri != rj {
				return ri < rj
			}
			return keys[i] < keys[j]
		})
		for _, k := range keys {
			name := k
			if prefix != "" {
				name = prefix + "." + k
			}
			if strings.Contains(strings.ToLower(k), "token") { // audio and messaging credentials
				if s, _ := v[k].(string); s != "" {
					*rows = append(*rows, infoRow{name, "(hidden: a secret credential)"})
					continue
				}
			}
			flatten(name, v[k], rows)
		}
		if len(keys) == 0 {
			*rows = append(*rows, infoRow{prefix, "{}"})
		}
	case []any:
		simple := true
		for _, item := range v {
			switch item.(type) {
			case map[string]any, []any:
				simple = false
			}
		}
		switch {
		case len(v) == 0:
			*rows = append(*rows, infoRow{prefix, "[]"})
		case simple:
			parts := make([]string, 0, len(v))
			for i, item := range v {
				if i == 12 {
					parts = append(parts, fmt.Sprintf("… %d more", len(v)-i))
					break
				}
				parts = append(parts, fmt.Sprint(item))
			}
			*rows = append(*rows, infoRow{prefix, strings.Join(parts, ", ")})
		default:
			for i, item := range v {
				if i == 5 {
					*rows = append(*rows, infoRow{prefix, fmt.Sprintf("… %d more entries not shown", len(v)-i)})
					break
				}
				flatten(fmt.Sprintf("%s[%d]", prefix, i), item, rows)
			}
		}
	case nil:
		*rows = append(*rows, infoRow{prefix, "null"})
	default:
		*rows = append(*rows, infoRow{prefix, fmt.Sprint(v)}) // json.Number keeps long ids exact
	}
}

// infoText renders raw JSON as a two-column list, skipping the named top-level fields.
func infoText(raw json.RawMessage, width int, skip ...string) string {
	var data map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber() // ids can be longer than a float holds exactly
	if len(raw) == 0 || dec.Decode(&data) != nil {
		return dim.Render("Clubhouse sent no details for this.")
	}
	for _, k := range skip {
		delete(data, k)
	}
	var rows []infoRow
	flatten("", data, &rows)
	keyW := 0
	for _, r := range rows {
		keyW = max(keyW, lipgloss.Width(r.key))
	}
	keyW = min(keyW, max(width/2-2, 12))
	var b strings.Builder
	for _, r := range rows {
		key := lipgloss.NewStyle().Foreground(cyan).Width(keyW + 2).Render(clip(r.key, keyW))
		value := base
		switch r.value {
		case "null", "[]", "{}", "false", "":
			value = fainter
		}
		val := value.Width(max(width-keyW-2, 10)).Render(clean(r.value))
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, key, val) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// openInfo shows the details view for one room or person.
func (m *model) openInfo(title string, raw json.RawMessage, skip ...string) {
	m.showInfo, m.infoTitle = true, title
	m.info.SetWidth(m.innerWidth())
	m.info.SetHeight(max(m.height-m.chromeHeight()-2, 4))
	m.info.SetContent(infoText(raw, m.innerWidth(), skip...))
	m.info.GotoTop()
}
