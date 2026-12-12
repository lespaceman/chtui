package main

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Profile photos are drawn with half-block characters: each terminal cell
// shows two stacked pixels (foreground on top, background below). That works
// in any truecolor terminal and lays out like ordinary text.

const thumbSize = 32 // photos are kept as 32x32 RGB thumbnails

type thumb [thumbSize * thumbSize * 3]byte

type avatarMsg struct {
	url string
	img *thumb // nil if the photo could not be loaded
}

// avatarStore fetches and caches photos. Only Update touches it.
type avatarStore struct {
	imgs     map[string]*thumb
	failed   map[string]bool
	inflight map[string]bool
	queue    []string
	rendered map[string]string
}

func newAvatarStore() *avatarStore {
	return &avatarStore{imgs: map[string]*thumb{}, failed: map[string]bool{}, inflight: map[string]bool{}, rendered: map[string]string{}}
}

// want queues photos that are not loaded yet and returns the fetches to start.
func (a *avatarStore) want(urls ...string) tea.Cmd {
	for _, u := range urls {
		if u == "" || a.imgs[u] != nil || a.failed[u] || a.inflight[u] {
			continue
		}
		queued := false
		for _, q := range a.queue {
			queued = queued || q == u
		}
		if !queued {
			a.queue = append(a.queue, u)
		}
	}
	return a.pump()
}

// pump keeps a few downloads running at a time.
func (a *avatarStore) pump() tea.Cmd {
	var cmds []tea.Cmd
	for len(a.inflight) < 6 && len(a.queue) > 0 {
		u := a.queue[0]
		a.queue = a.queue[1:]
		a.inflight[u] = true
		cmds = append(cmds, func() tea.Msg { return avatarMsg{u, loadThumb(u)} })
	}
	return tea.Batch(cmds...)
}

func (a *avatarStore) done(msg avatarMsg) tea.Cmd {
	delete(a.inflight, msg.url)
	if msg.img == nil {
		a.failed[msg.url] = true
	} else {
		a.imgs[msg.url] = msg.img
	}
	return a.pump()
}

func thumbPath(url string) string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	sum := sha1.Sum([]byte(url))
	return filepath.Join(dir, "chtui", "avatars", hex.EncodeToString(sum[:]))
}

var photoClient = &http.Client{Timeout: 15 * time.Second}

// loadThumb returns the photo at url as a thumbnail, from the disk cache or the network.
func loadThumb(url string) *thumb {
	path := thumbPath(url)
	if raw, err := os.ReadFile(path); err == nil && len(raw) == len(thumb{}) {
		t := thumb(raw)
		return &t
	}
	res, err := photoClient.Get(url)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil
	}
	img, _, err := image.Decode(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return nil
	}
	t := shrink(img)
	if os.MkdirAll(filepath.Dir(path), 0o700) == nil {
		os.WriteFile(path, t[:], 0o600)
	}
	return t
}

// shrink box-averages img down to a square thumbnail, cropping to the centre square.
func shrink(img image.Image) *thumb {
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	x0, y0 := b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2
	var t thumb
	for ty := range thumbSize {
		for tx := range thumbSize {
			var r, g, bl, n uint32
			for y := y0 + ty*side/thumbSize; y < max(y0+(ty+1)*side/thumbSize, y0+ty*side/thumbSize+1); y++ {
				for x := x0 + tx*side/thumbSize; x < max(x0+(tx+1)*side/thumbSize, x0+tx*side/thumbSize+1); x++ {
					pr, pg, pb, _ := img.At(x, y).RGBA()
					r, g, bl, n = r+pr>>8, g+pg>>8, bl+pb>>8, n+1
				}
			}
			i := (ty*thumbSize + tx) * 3
			t[i], t[i+1], t[i+2] = byte(r/n), byte(g/n), byte(bl/n)
		}
	}
	return &t
}

// pixel averages the thumbnail area that maps to pixel (x, y) of a w-by-h picture.
func (t *thumb) pixel(x, y, w, h int) (r, g, b int) {
	n := 0
	for ty := y * thumbSize / h; ty < max((y+1)*thumbSize/h, y*thumbSize/h+1); ty++ {
		for tx := x * thumbSize / w; tx < max((x+1)*thumbSize/w, x*thumbSize/w+1); tx++ {
			i := (ty*thumbSize + tx) * 3
			r, g, b, n = r+int(t[i]), g+int(t[i+1]), b+int(t[i+2]), n+1
		}
	}
	return r / n, g / n, b / n
}

// render draws a person's photo cols wide and rows tall. Until the photo
// loads, or if there is none, it draws their initials on a colour of their own.
func (a *avatarStore) render(url string, id int64, name string, cols, rows int) string {
	t := a.imgs[url]
	key := fmt.Sprintf("%s|%d|%d|%d|%t", url, id, cols, rows, t != nil)
	if s, ok := a.rendered[key]; ok {
		return s
	}
	var b strings.Builder
	if t != nil {
		for y := range rows {
			for x := range cols {
				r1, g1, b1 := t.pixel(x, 2*y, cols, 2*rows)
				r2, g2, b2 := t.pixel(x, 2*y+1, cols, 2*rows)
				fmt.Fprintf(&b, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm▀", r1, g1, b1, r2, g2, b2)
			}
			b.WriteString("\x1b[0m")
			if y < rows-1 {
				b.WriteByte('\n')
			}
		}
	} else {
		palette := [][3]int{{125, 86, 244}, {242, 93, 148}, {4, 181, 117}, {0, 150, 200}, {214, 120, 40}, {150, 90, 200}, {90, 86, 224}, {200, 70, 110}}
		c := palette[int(uint64(id)%uint64(len(palette)))]
		label := []rune(initials(name))
		if len(label) > cols {
			label = label[:cols]
		}
		for y := range rows {
			line := []rune(strings.Repeat(" ", cols))
			if y == rows/2 {
				copy(line[(cols-len(label))/2:], label)
			}
			fmt.Fprintf(&b, "\x1b[1;38;2;255;253;245;48;2;%d;%d;%dm%s\x1b[0m", c[0], c[1], c[2], string(line))
			if y < rows-1 {
				b.WriteByte('\n')
			}
		}
	}
	s := b.String()
	a.rendered[key] = s
	return s
}

// initials picks up to two plain letters from a name.
func initials(name string) string {
	var out []rune
	for _, word := range strings.Fields(name) {
		for _, r := range word {
			if unicode.IsLetter(r) && r < 0x250 { // letters every terminal draws one cell wide
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "·"
	}
	return string(out)
}
