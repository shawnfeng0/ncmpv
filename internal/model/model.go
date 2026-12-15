// Package model contains the data types shared by the CLI and the daemon.
package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Artist is a NetEase Cloud Music artist.
type Artist struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// Album is the album information embedded in a song.
type Album struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	PicURL string `json:"picUrl"`
}

// Song is a track returned by the NetEase API.
type Song struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Artists     []Artist `json:"artists"`
	Album       Album    `json:"album"`
	Duration    int      `json:"duration"` // milliseconds
	Fee         int      `json:"fee"`
	NoCopyright bool     `json:"no_copyright,omitempty"`
}

// UnmarshalJSON accepts both the new (ar/al/dt) and legacy
// (artists/album/duration) field names used by different endpoints.
func (s *Song) UnmarshalJSON(data []byte) error {
	var raw struct {
		ID              int64           `json:"id"`
		Name            string          `json:"name"`
		Ar              []Artist        `json:"ar"`
		Artists         []Artist        `json:"artists"`
		Al              Album           `json:"al"`
		Album           Album           `json:"album"`
		Dt              int             `json:"dt"`
		Duration        int             `json:"duration"`
		Fee             int             `json:"fee"`
		NoCopyright     bool            `json:"no_copyright"`
		NoCopyrightRcmd json.RawMessage `json:"noCopyrightRcmd"`
		Privilege       *struct {
			St int `json:"st"`
			Pl int `json:"pl"`
			Cp int `json:"cp"`
		} `json:"privilege"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.ID = raw.ID
	s.Name = raw.Name
	s.Artists = raw.Ar
	if len(s.Artists) == 0 {
		s.Artists = raw.Artists
	}
	s.Album = raw.Al
	if s.Album.ID == 0 && s.Album.Name == "" {
		s.Album = raw.Album
	}
	s.Duration = raw.Dt
	if s.Duration == 0 {
		s.Duration = raw.Duration
	}
	s.Fee = raw.Fee
	s.NoCopyright = raw.NoCopyright
	if !s.NoCopyright {
		if raw.Privilege != nil {
			s.NoCopyright = raw.Privilege.St < 0 || (raw.Privilege.Pl == 0 && raw.Privilege.Cp == 0)
		} else if len(raw.NoCopyrightRcmd) > 0 && string(raw.NoCopyrightRcmd) != "null" && raw.Fee != 1 {
			s.NoCopyright = true
		}
	}
	return nil
}

// ArtistNames joins all artist names with a comma.
func (s Song) ArtistNames() string {
	if len(s.Artists) == 0 {
		return "未知歌手"
	}
	names := make([]string, 0, len(s.Artists))
	for _, a := range s.Artists {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	if len(names) == 0 {
		return "未知歌手"
	}
	return strings.Join(names, ", ")
}

// DurationText formats the song duration as mm:ss.
func (s Song) DurationText() string {
	d := time.Duration(s.Duration) * time.Millisecond
	if d <= 0 {
		return "--:--"
	}
	return fmt.Sprintf("%02d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

// Label returns a one-line description used by the CLI.
func (s Song) Label() string {
	return fmt.Sprintf("%s - %s", s.Name, s.ArtistNames())
}

// Rank is a NetEase toplist entry.
type Rank struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Frequency string `json:"updateFrequency"`
}

// Playlist is a user or official playlist.
type Playlist struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Cover      string `json:"cover"`
	TrackCount int    `json:"trackCount"`
	Creator    string `json:"creator"`
	CreatorID  int64  `json:"creatorId,omitempty"`
}

// AlbumInfo is an album with its track list.
type AlbumInfo struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Artist string `json:"artist"`
	Cover  string `json:"cover"`
	Songs  []Song `json:"songs,omitempty"`
}

// User is the logged-in NetEase account.
type User struct {
	ID       int64  `json:"id"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
	VIP      bool   `json:"vip"`
}

// SearchResult holds the result of a search.
type SearchResult struct {
	Songs     []Song      `json:"songs,omitempty"`
	Albums    []AlbumInfo `json:"albums,omitempty"`
	Playlists []Playlist  `json:"playlists,omitempty"`
	Artists   []Artist    `json:"artists,omitempty"`
}

// Lyrics holds original and translated lyrics.
type Lyrics struct {
	Original   string `json:"original"`
	Translated string `json:"translated"`
}

// Status is the daemon playback status.
type Status struct {
	Playing  bool    `json:"playing"`
	Paused   bool    `json:"paused"`
	Idle     bool    `json:"idle"`
	Position float64 `json:"position"`
	Duration float64 `json:"duration"`
	Volume   int     `json:"volume"`
	Index    int     `json:"index"`
	QueueLen int     `json:"queue_len"`
	Shuffle  bool    `json:"shuffle"`
	Repeat   string  `json:"repeat"`
	Quality  string  `json:"quality"`
	Current  *Song   `json:"current,omitempty"`
}
