package tui

import (
	"fmt"

	"github.com/shawnfeng0/ncmpv/internal/model"
)

type item struct {
	title    string
	meta     string
	song     *model.Song
	rank     *model.Rank
	playlist *model.Playlist
}

type list struct {
	items  []item
	cursor int
	offset int
}

func (l *list) setItems(items []item) {
	l.items = items
	l.cursor = 0
	l.offset = 0
}

func (l *list) len() int { return len(l.items) }

func (l *list) selected() (item, bool) {
	if l.cursor < 0 || l.cursor >= len(l.items) {
		return item{}, false
	}
	return l.items[l.cursor], true
}

func (l *list) move(delta int) {
	if len(l.items) == 0 {
		return
	}
	l.cursor = clampInt(l.cursor+delta, 0, len(l.items)-1)
}

func (l *list) top() {
	if len(l.items) > 0 {
		l.cursor = 0
	}
}

func (l *list) bottom() {
	if len(l.items) > 0 {
		l.cursor = len(l.items) - 1
	}
}

func (l *list) ensureVisible(height int) {
	if height <= 0 || len(l.items) == 0 {
		l.offset = 0
		return
	}
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+height {
		l.offset = l.cursor - height + 1
	}
	max := len(l.items) - height
	if max < 0 {
		max = 0
	}
	if l.offset > max {
		l.offset = max
	}
	if l.offset < 0 {
		l.offset = 0
	}
}

func (l *list) songsOf() []model.Song {
	out := make([]model.Song, 0, len(l.items))
	for _, it := range l.items {
		if it.song != nil {
			out = append(out, *it.song)
		}
	}
	return out
}

func rankItems(ranks []model.Rank) []item {
	items := make([]item, 0, len(ranks))
	for i := range ranks {
		r := ranks[i]
		items = append(items, item{
			title: r.Name,
			meta:  r.Frequency,
			rank:  &r,
		})
	}
	return items
}

func playlistItems(playlists []model.Playlist) []item {
	items := make([]item, 0, len(playlists))
	for i := range playlists {
		p := playlists[i]
		meta := fmt.Sprintf("%d 首 · %s", p.TrackCount, p.Creator)
		if p.Creator == "" {
			meta = fmt.Sprintf("%d 首", p.TrackCount)
		}
		items = append(items, item{
			title:    p.Name,
			meta:     meta,
			playlist: &playlists[i],
		})
	}
	return items
}

func songItems(songs []model.Song) []item {
	items := make([]item, 0, len(songs))
	for i := range songs {
		s := songs[i]
		meta := fmt.Sprintf("%s · %s", s.ArtistNames(), s.DurationText())
		if s.NoCopyright {
			meta = "[无版权] " + meta
		}
		items = append(items, item{
			title: s.Name,
			meta:  meta,
			song:  &s,
		})
	}
	return items
}
