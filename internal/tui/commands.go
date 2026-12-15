package tui

import (
	"os"
	"os/exec"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/shawnfeng0/ncmpv/internal/api"
	"github.com/shawnfeng0/ncmpv/internal/client"
	"github.com/shawnfeng0/ncmpv/internal/lyric"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

// apiMu coordinates concurrent NetEase API calls against cookie-jar replacement.
// Read calls run concurrently under RLock; login/client rebuilds use Lock.
var apiMu sync.RWMutex

type ranksMsg struct {
	ranks []model.Rank
	err   error
}

func loadRanks(ac *api.Client) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		ranks, err := ac.Ranks()
		return ranksMsg{ranks: ranks, err: err}
	}
}

type songsMsg struct {
	playlistID int64
	title      string
	songs      []model.Song
	err        error
	gen        int
}

func loadRankSongs(ac *api.Client, rank model.Rank, gen int) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		songs, err := ac.PlaylistSongs(rank.ID)
		return songsMsg{playlistID: rank.ID, title: rank.Name, songs: songs, err: err, gen: gen}
	}
}

func searchSongs(ac *api.Client, keyword string, gen int) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		res, err := ac.Search(keyword, "song", 50, 0)
		msg := songsMsg{title: "搜索 “" + keyword + "”", err: err, gen: gen}
		if res != nil {
			msg.songs = res.Songs
		}
		return msg
	}
}

type dailyMsg struct {
	songs []model.Song
	err   error
}

func loadDaily(ac *api.Client) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		songs, err := ac.DailySongs()
		return dailyMsg{songs: songs, err: err}
	}
}

type fmMsg struct {
	songs []model.Song
	err   error
}

func loadFM(ac *api.Client) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		songs, err := ac.PersonalFM()
		return fmMsg{songs: songs, err: err}
	}
}

type playlistsMsg struct {
	playlists []model.Playlist
	err       error
}

func loadUserPlaylists(ac *api.Client, uid int64) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		pls, err := ac.UserPlaylists(uid)
		return playlistsMsg{playlists: pls, err: err}
	}
}

type likedIDsMsg struct {
	ids map[int64]bool
	err error
}

func loadLikedIDs(ac *api.Client, uid int64) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		ids, err := ac.LikedIDs(uid)
		return likedIDsMsg{ids: ids, err: err}
	}
}

func loadCollection(ac *api.Client, id int64, kind string, gen int) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		switch kind {
		case "album":
			info, err := ac.Album(id)
			if err != nil {
				return songsMsg{title: "专辑", err: err, gen: gen}
			}
			return songsMsg{title: "专辑 · " + info.Name, songs: info.Songs, gen: gen}
		case "playlist":
			info, songs, err := ac.Playlist(id)
			if err != nil {
				return songsMsg{title: "歌单", err: err, gen: gen}
			}
			return songsMsg{playlistID: id, title: "歌单 · " + info.Name, songs: songs, gen: gen}
		default:
			info, songs, err := ac.Playlist(id)
			if err == nil {
				return songsMsg{playlistID: id, title: "歌单 · " + info.Name, songs: songs, gen: gen}
			}
			firstErr := err
			aInfo, aErr := ac.Album(id)
			if aErr != nil {
				return songsMsg{title: "歌单 / 专辑", err: firstErr, gen: gen}
			}
			return songsMsg{title: "专辑 · " + aInfo.Name, songs: aInfo.Songs, gen: gen}
		}
	}
}

type queueMsg struct {
	songs []model.Song
	index int
	err   error
}

func loadQueue() tea.Cmd {
	return func() tea.Msg {
		var v struct {
			Index int          `json:"index"`
			Songs []model.Song `json:"songs"`
		}
		err := client.Call("queue", nil, &v)
		return queueMsg{songs: v.Songs, index: v.Index, err: err}
	}
}

type statusMsg struct {
	st  model.Status
	err error
}

func loadStatus() tea.Cmd {
	return func() tea.Msg {
		var st model.Status
		err := client.Call("status", nil, &st)
		return statusMsg{st: st, err: err}
	}
}

type lyricsMsg struct {
	songID int64
	lines  []lyric.MergedLine
	err    error
}

func loadLyrics(ac *api.Client, songID int64) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		l, err := ac.Lyrics(songID)
		msg := lyricsMsg{songID: songID, err: err}
		if err == nil && l != nil {
			msg.lines = lyric.Merge(l.Original, l.Translated)
		}
		return msg
	}
}

type accountMsg struct {
	user *model.User
	err  error
}

func loadAccount(ac *api.Client) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		u, err := ac.Account()
		return accountMsg{user: u, err: err}
	}
}

type opMsg struct {
	text string
	err  error
}

func callCmd(name string, args any, text string) tea.Cmd {
	return func() tea.Msg {
		err := client.CallTimeout(name, args, nil, 90*time.Second)
		return opMsg{text: text, err: err}
	}
}

func playQueueCmd(songs []model.Song, index int, shuffle bool) tea.Cmd {
	return callCmd("play_queue", map[string]any{
		"songs":   songs,
		"index":   index,
		"shuffle": shuffle,
	}, "开始播放")
}

func enqueueCmd(song model.Song, next bool) tea.Cmd {
	return callCmd("enqueue", map[string]any{
		"songs": []model.Song{song},
		"next":  next,
	}, "已加入队列")
}

type ensureMsg struct {
	err error
}

func ensureDaemonCmd() tea.Cmd {
	return func() tea.Msg {
		return ensureMsg{err: client.EnsureDaemon()}
	}
}

type likeMsg struct {
	songID int64
	like   bool
	text   string
	err    error
}

func likeSongCmd(ac *api.Client, songID int64, like bool) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		err := ac.LikeSong(songID, like)
		action := "已加入喜欢"
		if !like {
			action = "已取消喜欢"
		}
		return likeMsg{songID: songID, like: like, text: action, err: err}
	}
}

type deletePlaylistMsg struct {
	plID int64
	text string
	err  error
}

func deletePlaylistCmd(ac *api.Client, plID int64, name string) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		err := ac.DeletePlaylist(plID)
		return deletePlaylistMsg{
			plID: plID,
			text: "已删除歌单「" + name + "」",
			err:  err,
		}
	}
}

type deletePlaylistTrackMsg struct {
	playlistID int64
	songID     int64
	text       string
	err        error
}

func deletePlaylistTrackCmd(ac *api.Client, plID, songID int64, songName string) tea.Cmd {
	return func() tea.Msg {
		apiMu.RLock()
		defer apiMu.RUnlock()
		err := ac.DeletePlaylistTrack(plID, []int64{songID})
		return deletePlaylistTrackMsg{
			playlistID: plID,
			songID:     songID,
			text:       "已从歌单移除「" + songName + "」",
			err:        err,
		}
	}
}

type loginDoneMsg struct {
	err error
}

func loginCmd(force bool) tea.Cmd {
	exe, err := os.Executable()
	if err != nil {
		return func() tea.Msg { return loginDoneMsg{err: err} }
	}
	args := []string{"login"}
	if force {
		args = append(args, "--force")
	}
	c := exec.Command(exe, args...)
	return tea.ExecProcess(c, func(err error) tea.Msg {
		return loginDoneMsg{err: err}
	})
}

func shutdownAndQuitCmd() tea.Cmd {
	return func() tea.Msg {
		_ = client.CallTimeout("shutdown", nil, nil, 2*time.Second)
		return tea.Quit()
	}
}

type tickMsg time.Time

func tickCmd() tea.Cmd {
	return tea.Tick(500*time.Millisecond, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}
