// Package tui implements the interactive terminal interface for ncmpv.
package tui

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/shawnfeng0/ncmpv/internal/api"
	"github.com/shawnfeng0/ncmpv/internal/client"
	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/lyric"
	"github.com/shawnfeng0/ncmpv/internal/model"
)

type viewKind int

const (
	viewPlaylists viewKind = iota
	viewDaily
	viewFM
	viewRanks
	viewQueue
	viewLyrics
	viewHelp
	viewSongs
)

type tabDef struct {
	view viewKind
	name string
}

var tabs = []tabDef{
	{viewPlaylists, "我的歌单"},
	{viewDaily, "每日推荐"},
	{viewFM, "私人FM"},
	{viewRanks, "排行榜"},
	{viewQueue, "队列"},
	{viewLyrics, "歌词"},
	{viewHelp, "帮助"},
}

type confirmKind int

const (
	confirmDeletePlaylist confirmKind = iota + 1
	confirmDeletePlaylistTrack
	confirmClearQueue
)

type confirmPrompt struct {
	kind       confirmKind
	id         int64
	playlistID int64
	label      string
}

func (c confirmPrompt) text() string {
	switch c.kind {
	case confirmDeletePlaylist:
		return fmt.Sprintf("确认删除歌单「%s」？[y 确认 / n 或 Esc 取消]", c.label)
	case confirmDeletePlaylistTrack:
		return fmt.Sprintf("确认从歌单移除「%s」？[y 确认 / n 或 Esc 取消]", c.label)
	case confirmClearQueue:
		return "确认清空播放队列？[y 确认 / n 或 Esc 取消]"
	default:
		return "确认执行此操作？[y 确认 / n 或 Esc 取消]"
	}
}

// Model is the bubbletea model for the ncmpv TUI.
type Model struct {
	cfg *config.Config
	api *api.Client

	width, height int
	ready         bool

	view                  viewKind
	tabIdx                int
	songsReturn           viewKind
	helpReturn            viewKind
	songsTitle            string
	songsRawTitle         string
	songsPlaylistID       int64
	songsPlaylistEditable bool
	songsPlaylistIsFav    bool
	songsCache            map[int64][]model.Song

	playlists list
	daily     list
	fm        list
	ranks     list
	songs     list
	queue     list

	playlistsLoaded  bool
	playlistsLoading bool
	playlistsErr     error
	accountLoading   bool
	dailyLoaded      bool
	dailyLoading     bool
	dailyErr         error
	fmLoaded         bool
	fmLoading        bool
	fmErr            error
	ranksLoading     bool
	ranksErr         error
	songsLoading     bool
	songsErr         error
	songsGen         int
	queueLoading     bool
	queueErr         error

	status     model.Status
	statusErr  error
	statusBusy bool
	lastEnsure time.Time
	tickN      int

	lyrics        []lyric.MergedLine
	lyricSongID   int64
	lyricsLoading bool
	lyricErr      error

	user     *model.User
	likedIDs map[int64]bool

	search    textinput.Model
	searching bool
	opening   bool
	confirm   *confirmPrompt

	spinner spinner.Model

	busy      bool
	notice    string
	noticeErr bool
	noticeAt  time.Time

	lastClickView viewKind
	lastClickIdx  int
	lastClickAt   time.Time
}

// Run starts the interactive player. The daemon is started on demand so
// playback continues seamlessly in the background after the TUI exits.
func Run(cfg *config.Config) error {
	if err := client.EnsureDaemon(); err != nil {
		return err
	}
	ac, err := api.New(cfg)
	if err != nil {
		return err
	}
	p := tea.NewProgram(New(cfg, ac), tea.WithAltScreen(), tea.WithMouseCellMotion())
	_, err = p.Run()
	return err
}

// New creates a TUI model.
func New(cfg *config.Config, ac *api.Client) Model {
	ti := textinput.New()
	ti.Prompt = "搜索 "
	ti.Placeholder = "歌曲名、歌手或关键词"
	ti.CharLimit = 100
	ti.Width = 40

	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot))
	sp.Style = lipgloss.NewStyle().Foreground(colorAccent)

	var cachedUser *model.User
	if cfg.HasLogin() && cfg.UserID > 0 {
		cachedUser = &model.User{ID: cfg.UserID, Nickname: cfg.Nickname}
	}

	return Model{
		cfg:              cfg,
		api:              ac,
		width:            80,
		height:           24,
		view:             viewPlaylists,
		tabIdx:           0,
		songsReturn:      viewPlaylists,
		helpReturn:       viewPlaylists,
		playlistsLoading: cfg.HasLogin() && cfg.UserID > 0,
		accountLoading:   cfg.HasLogin(),
		statusBusy:       true,
		status: model.Status{
			Volume:  cfg.Volume,
			Repeat:  "off",
			Quality: cfg.Quality,
		},
		user:       cachedUser,
		likedIDs:   map[int64]bool{},
		songsCache: map[int64][]model.Song{},
		search:     ti,
		spinner:    sp,
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.spinner.Tick,
		tickCmd(),
		loadStatus(),
	}
	if m.cfg.HasLogin() {
		if m.cfg.UserID > 0 {
			// Load user playlists immediately using cached UID without waiting
			// for an Account() round-trip; refresh account & liked IDs in parallel.
			cmds = append(cmds,
				loadUserPlaylists(m.api, m.cfg.UserID),
				loadLikedIDs(m.api, m.cfg.UserID),
				loadAccount(m.api),
			)
		} else {
			cmds = append(cmds, loadAccount(m.api))
		}
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		m.search.Width = clampInt(m.width-24, 10, 60)
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		cmds = append(cmds, cmd)

	case ranksMsg:
		m.ranksLoading = false
		if msg.err != nil {
			m.ranksErr = msg.err
			cmds = append(cmds, m.fail("排行榜加载失败: "+clean(msg.err.Error())))
		} else {
			m.ranksErr = nil
			m.ranks.setItems(rankItems(msg.ranks))
		}

	case songsMsg:
		if msg.gen != m.songsGen {
			break
		}
		m.songsLoading = false
		if msg.err != nil {
			m.songsErr = msg.err
			cmds = append(cmds, m.fail("加载失败: "+clean(msg.err.Error())))
		} else {
			m.songsErr = nil
			m.songs.setItems(songItems(msg.songs))
			m.songsRawTitle = msg.title
			m.songsTitle = fmt.Sprintf("%s（%d 首）", msg.title, len(msg.songs))
			if msg.playlistID > 0 {
				if m.songsCache == nil {
					m.songsCache = map[int64][]model.Song{}
				}
				m.songsCache[msg.playlistID] = append([]model.Song(nil), msg.songs...)
			}
		}

	case dailyMsg:
		m.dailyLoading = false
		if msg.err != nil {
			m.dailyErr = msg.err
			m.dailyLoaded = false
			cmds = append(cmds, m.fail("每日推荐加载失败: "+clean(msg.err.Error())))
		} else {
			m.dailyErr = nil
			m.dailyLoaded = true
			m.daily.setItems(songItems(msg.songs))
		}

	case fmMsg:
		m.fmLoading = false
		if msg.err != nil {
			m.fmErr = msg.err
			m.fmLoaded = false
			cmds = append(cmds, m.fail("私人FM加载失败: "+clean(msg.err.Error())))
		} else {
			m.fmErr = nil
			m.fmLoaded = true
			m.fm.setItems(songItems(msg.songs))
		}

	case playlistsMsg:
		m.playlistsLoading = false
		if msg.err != nil {
			m.playlistsErr = msg.err
			m.playlistsLoaded = false
			cmds = append(cmds, m.fail("歌单加载失败: "+clean(msg.err.Error())))
		} else {
			m.playlistsErr = nil
			m.playlistsLoaded = true
			m.playlists.setItems(playlistItems(msg.playlists))
		}

	case likedIDsMsg:
		if msg.err == nil && msg.ids != nil {
			m.likedIDs = msg.ids
		}

	case queueMsg:
		m.queueLoading = false
		if msg.err != nil {
			m.queueErr = msg.err
		} else {
			m.queueErr = nil
			cur := m.queue.cursor
			m.queue.setItems(songItems(msg.songs))
			if cur < m.queue.len() {
				m.queue.cursor = cur
			}
		}

	case statusMsg:
		m.statusBusy = false
		if msg.err != nil {
			m.statusErr = msg.err
			break
		}
		m.statusErr = nil
		m.status = msg.st
		id := currentSongID(msg.st)
		if id != m.lyricSongID {
			m.lyricSongID = id
			m.lyrics = nil
			m.lyricErr = nil
			if id != 0 {
				m.lyricsLoading = true
				cmds = append(cmds, loadLyrics(m.api, id))
			} else {
				m.lyricsLoading = false
			}
		}

	case lyricsMsg:
		if msg.songID == m.lyricSongID {
			m.lyricsLoading = false
			if msg.err != nil {
				m.lyricErr = msg.err
			} else {
				m.lyricErr = nil
				m.lyrics = msg.lines
			}
		}

	case accountMsg:
		m.accountLoading = false
		if msg.err != nil {
			if !m.playlistsLoaded {
				m.playlistsLoading = false
				m.playlistsErr = msg.err
			}
			break
		}
		if msg.user != nil {
			m.user = msg.user
			if m.cfg != nil && (m.cfg.UserID != msg.user.ID || m.cfg.Nickname != msg.user.Nickname) {
				m.cfg.UserID = msg.user.ID
				m.cfg.Nickname = msg.user.Nickname
				_ = m.cfg.Save()
			}
			if !m.playlistsLoaded && !m.playlistsLoading {
				m.playlistsLoading = true
				m.playlistsErr = nil
				cmds = append(cmds, loadUserPlaylists(m.api, msg.user.ID))
			}
			if len(m.likedIDs) == 0 {
				cmds = append(cmds, loadLikedIDs(m.api, msg.user.ID))
			}
		}

	case likeMsg:
		if msg.err != nil {
			cmds = append(cmds, m.fail("操作失败: "+clean(msg.err.Error())))
		} else {
			if m.likedIDs == nil {
				m.likedIDs = map[int64]bool{}
			}
			if msg.like {
				m.likedIDs[msg.songID] = true
			} else {
				delete(m.likedIDs, msg.songID)
			}
			m.setNotice(msg.text, false)
		}

	case deletePlaylistMsg:
		if msg.err != nil {
			cmds = append(cmds, m.fail("删除歌单失败: "+clean(msg.err.Error())))
		} else {
			m.setNotice(msg.text, false)
			delete(m.songsCache, msg.plID)
			m.playlistsLoaded = false
			if m.user != nil {
				m.playlistsLoading = true
				cmds = append(cmds, loadUserPlaylists(m.api, m.user.ID))
			}
		}

	case deletePlaylistTrackMsg:
		if msg.err != nil {
			cmds = append(cmds, m.fail("移除歌曲失败: "+clean(msg.err.Error())))
		} else {
			m.setNotice(msg.text, false)
			if m.songsPlaylistID == msg.playlistID {
				filtered := make([]item, 0, len(m.songs.items))
				for _, it := range m.songs.items {
					if it.song != nil && it.song.ID == msg.songID {
						continue
					}
					filtered = append(filtered, it)
				}
				cur := m.songs.cursor
				m.songs.items = filtered
				if cur >= len(filtered) && len(filtered) > 0 {
					m.songs.cursor = len(filtered) - 1
				} else if len(filtered) == 0 {
					m.songs.cursor = 0
				}
				m.songsTitle = fmt.Sprintf("%s（%d 首）", m.songsRawTitle, len(filtered))
				if m.songsCache != nil {
					m.songsCache[msg.playlistID] = m.songs.songsOf()
				}
				if m.songsPlaylistIsFav {
					delete(m.likedIDs, msg.songID)
				}
			} else {
				delete(m.songsCache, msg.playlistID)
			}
			m.playlistsLoaded = false
		}

	case loginDoneMsg:
		if msg.err != nil {
			cmds = append(cmds, m.fail("登录失败: "+clean(msg.err.Error())))
			break
		}
		if cfg, err := config.Load(); err == nil {
			m.cfg = cfg
			apiMu.Lock()
			ac, err := api.New(cfg)
			apiMu.Unlock()
			if err == nil {
				m.api = ac
			}
			m.user = nil
			m.likedIDs = map[int64]bool{}
			m.songsCache = map[int64][]model.Song{}
			m.dailyLoaded = false
			m.fmLoaded = false
			m.playlistsLoaded = false
			m.playlistsLoading = false
			if cfg.HasLogin() {
				m.playlistsErr = nil
				m.accountLoading = true
				cmds = append(cmds, loadAccount(m.api))
			} else {
				m.accountLoading = false
			}
		}
		m.setNotice("登录完成", false)

	case ensureMsg:
		if msg.err != nil {
			cmds = append(cmds, m.fail("daemon 连接失败: "+msg.err.Error()))
		} else if !m.statusBusy {
			m.statusBusy = true
			cmds = append(cmds, loadStatus())
		}

	case opMsg:
		m.busy = false
		if msg.err != nil {
			cmds = append(cmds, m.fail(msg.err.Error()))
		} else if msg.text != "" {
			m.setNotice(msg.text, false)
		}
		if !m.statusBusy {
			m.statusBusy = true
			cmds = append(cmds, loadStatus())
		}
		if m.view == viewQueue && !m.queueLoading {
			m.queueLoading = true
			cmds = append(cmds, loadQueue())
		}

	case tickMsg:
		m.tickN++
		cmds = append(cmds, tickCmd())
		if !m.busy && !m.statusBusy {
			m.statusBusy = true
			cmds = append(cmds, loadStatus())
		}
		if m.view == viewQueue && !m.busy && !m.queueLoading && m.tickN%4 == 0 {
			m.queueLoading = true
			cmds = append(cmds, loadQueue())
		}
		if m.statusErr != nil && time.Since(m.lastEnsure) > 5*time.Second {
			m.lastEnsure = time.Now()
			cmds = append(cmds, ensureDaemonCmd())
		}
	}

	return m, batch(cmds...)
}

func (m Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	if m.confirm != nil {
		switch key {
		case "ctrl+c":
			return m, tea.Quit
		case "y", "Y":
			c := *m.confirm
			m.confirm = nil
			return m.executeConfirm(c)
		default:
			m.confirm = nil
			m.setNotice("已取消", false)
			return m, nil
		}
	}

	if m.searching || m.opening {
		switch key {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			m.closeInput()
			return m, nil
		case "enter":
			value := strings.TrimSpace(m.search.Value())
			if value == "" {
				return m, nil
			}
			wasSearch := m.searching
			m.closeInput()
			m.songsReturn = tabs[m.tabIdx].view
			m.songsGen++
			m.songsLoading = true
			m.songsErr = nil
			m.songsPlaylistID = 0
			m.songsPlaylistEditable = false
			m.songsPlaylistIsFav = false
			m.songs.setItems(nil)
			m.view = viewSongs
			if wasSearch {
				m.songsRawTitle = "搜索 “" + value + "”"
				m.songsTitle = m.songsRawTitle
				return m, searchSongs(m.api, value, m.songsGen)
			}
			id, kind := parseCollectionTarget(value)
			if id == 0 {
				m.songsLoading = false
				m.view = m.songsReturn
				m.setNotice("无法从输入中解析歌单/专辑 ID", true)
				return m, nil
			}
			m.songsRawTitle = "打开 “" + value + "”"
			m.songsTitle = m.songsRawTitle
			return m, loadCollection(m.api, id, kind, m.songsGen)
		}
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(msg)
		return m, cmd
	}

	// Bubbletea may batch adjacent printable runes (fast typing, key repeat or
	// paste) into one KeyMsg. Split them so shortcuts such as "rr" run once
	// per key press.
	if msg.Type == tea.KeyRunes && len(msg.Runes) > 1 && !msg.Paste {
		var cur tea.Model = m
		var cmds []tea.Cmd
		for _, r := range msg.Runes {
			var cmd tea.Cmd
			cur, cmd = cur.(Model).handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: msg.Alt})
			cmds = append(cmds, cmd)
		}
		return cur, batch(cmds...)
	}

	switch key {
	case "ctrl+c", "q":
		return m, tea.Quit
	case "Q":
		return m, shutdownAndQuitCmd()

	case "/":
		m.searching = true
		m.opening = false
		m.search.Prompt = "搜索 "
		m.search.Placeholder = "歌曲名、歌手或关键词"
		m.search.Reset()
		return m, m.search.Focus()

	case "o":
		m.opening = true
		m.searching = false
		m.search.Prompt = "打开 "
		m.search.Placeholder = "歌单/专辑 ID 或链接"
		m.search.Reset()
		return m, m.search.Focus()

	case "?":
		if m.view == viewHelp {
			m.view = m.helpReturn
		} else {
			m.helpReturn = m.view
			m.view = viewHelp
		}
		return m, nil

	case "tab":
		return m, m.nextTab(1)
	case "shift+tab":
		return m, m.nextTab(-1)

	case "esc":
		return m, m.goBack()

	case "enter":
		return m.enterSelected()

	case " ":
		return m, callCmd("toggle", nil, "")
	case "n", "]":
		return m, callCmd("next", nil, "")
	case "p", "[":
		return m, callCmd("prev", nil, "")
	case "left":
		return m, callCmd("seek", map[string]any{"seconds": -5.0, "relative": true}, "")
	case "right":
		return m, callCmd("seek", map[string]any{"seconds": 5.0, "relative": true}, "")
	case "+", "=":
		return m, m.adjustVolume(5)
	case "-", "_":
		return m, m.adjustVolume(-5)
	case "s":
		return m, m.toggleShuffle()
	case "r":
		return m, m.cycleRepeat()

	case "a", "A":
		return m.enqueueSelected(key == "A")

	case "l":
		return m.toggleLikeTarget()
	case "f":
		return m.unlikeTarget()

	case "d", "delete":
		return m.handleDeleteKey()
	case "C":
		if m.view == viewQueue && m.queue.len() > 0 {
			m.confirm = &confirmPrompt{kind: confirmClearQueue}
		}
		return m, nil

	case "R":
		return m, m.refresh()

	case "L":
		return m, loginCmd(m.cfg.HasLogin())

	case "g", "home":
		if l := m.activeList(); l != nil {
			l.top()
		}
		return m, nil
	case "G", "end":
		if l := m.activeList(); l != nil {
			l.bottom()
		}
		return m, nil
	case "up", "k":
		if l := m.activeList(); l != nil {
			l.move(-1)
		}
		return m, nil
	case "down", "j":
		if l := m.activeList(); l != nil {
			l.move(1)
		}
		return m, nil
	case "pgup", "ctrl+u":
		if l := m.activeList(); l != nil {
			l.move(-10)
		}
		return m, nil
	case "pgdown", "ctrl+d":
		if l := m.activeList(); l != nil {
			l.move(10)
		}
		return m, nil
	}

	return m, nil
}

func (m Model) executeConfirm(c confirmPrompt) (tea.Model, tea.Cmd) {
	switch c.kind {
	case confirmDeletePlaylist:
		return m, deletePlaylistCmd(m.api, c.id, c.label)
	case confirmDeletePlaylistTrack:
		return m, deletePlaylistTrackCmd(m.api, c.playlistID, c.id, c.label)
	case confirmClearQueue:
		return m, callCmd("clear", nil, "已清空队列")
	}
	return m, nil
}

func (m Model) handleDeleteKey() (tea.Model, tea.Cmd) {
	switch m.view {
	case viewPlaylists:
		it, ok := m.playlists.selected()
		if !ok || it.playlist == nil {
			return m, nil
		}
		if !m.cfg.HasLogin() {
			return m, m.fail("请先按 L 登录")
		}
		pl := *it.playlist
		if m.user != nil && pl.CreatorID != 0 && pl.CreatorID != m.user.ID {
			return m, m.fail("只能删除自己创建的歌单")
		}
		if m.playlists.cursor == 0 && strings.Contains(pl.Name, "喜欢的音乐") {
			return m, m.fail("不能删除「我喜欢的音乐」歌单")
		}
		m.confirm = &confirmPrompt{
			kind:  confirmDeletePlaylist,
			id:    pl.ID,
			label: pl.Name,
		}
		return m, nil

	case viewSongs:
		it, ok := m.songs.selected()
		if !ok || it.song == nil {
			return m, nil
		}
		if !m.songsPlaylistEditable || m.songsPlaylistID == 0 {
			return m, m.fail("只能从自己创建的歌单移除歌曲")
		}
		if !m.cfg.HasLogin() {
			return m, m.fail("请先按 L 登录")
		}
		m.confirm = &confirmPrompt{
			kind:       confirmDeletePlaylistTrack,
			playlistID: m.songsPlaylistID,
			id:         it.song.ID,
			label:      it.song.Name,
		}
		return m, nil

	case viewQueue:
		if m.queue.len() == 0 {
			return m, nil
		}
		return m, callCmd("remove", map[string]any{"index": m.queue.cursor}, "已从队列移除")
	}
	return m, nil
}

func (m *Model) nextTab(delta int) tea.Cmd {
	n := len(tabs)
	m.tabIdx = ((m.tabIdx+delta)%n + n) % n
	m.view = tabs[m.tabIdx].view
	return m.enterView()
}

func (m *Model) switchTab(idx int) tea.Cmd {
	if idx < 0 || idx >= len(tabs) {
		return nil
	}
	m.tabIdx = idx
	m.view = tabs[idx].view
	return m.enterView()
}

func (m *Model) goBack() tea.Cmd {
	switch m.view {
	case viewSongs:
		m.view = m.songsReturn
		return m.enterView()
	case viewHelp:
		m.view = m.helpReturn
	case viewPlaylists:
		// already at root
	default:
		m.tabIdx = 0
		m.view = viewPlaylists
		return m.enterView()
	}
	return nil
}

func (m *Model) adjustVolume(delta int) tea.Cmd {
	level := clampInt(m.status.Volume+delta, 0, 100)
	m.status.Volume = level
	m.setNotice(fmt.Sprintf("音量 %d", level), false)
	return callCmd("volume", map[string]any{"delta": delta}, "")
}

func (m *Model) toggleShuffle() tea.Cmd {
	m.status.Shuffle = !m.status.Shuffle
	m.setNotice("随机播放: "+onOff(m.status.Shuffle), false)
	return callCmd("shuffle", map[string]any{"on": m.status.Shuffle}, "")
}

func (m *Model) cycleRepeat() tea.Cmd {
	mode := nextRepeat(m.status.Repeat)
	m.status.Repeat = mode
	m.setNotice("循环模式: "+repeatText(mode), false)
	return callCmd("repeat", map[string]any{"cycle": 1}, "")
}

func (m Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if !m.ready || m.width < 40 || m.height < 10 {
		return m, nil
	}
	if m.confirm != nil && msg.Action == tea.MouseActionPress {
		m.confirm = nil
		m.setNotice("已取消", false)
		return m, nil
	}
	if (m.searching || m.opening) && msg.Y < m.height-1 && msg.Action == tea.MouseActionPress {
		m.closeInput()
	}
	if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonBackward {
		return m, m.goBack()
	}

	bodyH := m.height - 6
	if bodyH < 0 {
		bodyH = 0
	}

	// Player bar: wheel changes volume; clicks seek, toggle, like, or toggle modes.
	playerTop := m.height - 4
	if msg.Y >= playerTop && msg.Y <= m.height-2 {
		if msg.Button == tea.MouseButtonWheelUp {
			return m, m.adjustVolume(5)
		}
		if msg.Button == tea.MouseButtonWheelDown {
			return m, m.adjustVolume(-5)
		}
		return m.handlePlayerMouse(msg, playerTop)
	}

	// Body area (header title at row 2, items at rows 3..2+bodyH-1).
	if msg.Y >= 2 && msg.Y < 2+bodyH {
		return m.handleBodyMouse(msg, bodyH)
	}

	if msg.Action != tea.MouseActionPress || msg.Button != tea.MouseButtonLeft {
		return m, nil
	}

	// Row 0: top header login status on the right (accounts for 1-cell padding).
	if msg.Y == 0 {
		login := m.loginLabel()
		startX := m.width - 2 - lipgloss.Width(login)
		if msg.X >= startX {
			return m, loginCmd(m.cfg.HasLogin())
		}
		return m, nil
	}

	// Row 1: tab bar.
	if msg.Y == 1 {
		x := 0
		for i, t := range tabs {
			w := lipgloss.Width(styleTab.Render(t.name))
			if msg.X >= x && msg.X < x+w {
				return m, m.switchTab(i)
			}
			x += w + 1
		}
	}

	return m, nil
}

func (m Model) handleBodyMouse(msg tea.MouseMsg, bodyH int) (tea.Model, tea.Cmd) {
	rows := bodyH - 1
	if rows <= 0 {
		return m, nil
	}

	if msg.Y == 2 && msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft {
		if m.view == viewSongs || m.view == viewHelp {
			return m, m.goBack()
		}
		return m, nil
	}

	if m.view == viewLyrics {
		if msg.Action == tea.MouseActionPress && msg.Button == tea.MouseButtonLeft && msg.Y >= 3 && m.status.Duration > 0 && len(m.lyrics) > 0 {
			_, start := m.lyricsWindow(rows)
			j := start + (msg.Y - 3)
			if j >= 0 && j < len(m.lyrics) {
				sec := m.lyrics[j].Time.Seconds()
				return m, callCmd("seek", map[string]any{"seconds": sec, "relative": false}, "")
			}
		}
		return m, nil
	}

	l := m.activeList()
	if l == nil || l.len() == 0 {
		return m, nil
	}

	switch msg.Button {
	case tea.MouseButtonWheelUp:
		l.move(-3)
		return m, nil
	case tea.MouseButtonWheelDown:
		l.move(3)
		return m, nil
	}

	if msg.Action != tea.MouseActionPress || msg.Y < 3 {
		return m, nil
	}
	l.ensureVisible(rows)
	idx := l.offset + (msg.Y - 3)
	if idx < 0 || idx >= l.len() {
		return m, nil
	}

	switch msg.Button {
	case tea.MouseButtonLeft:
		now := time.Now()
		if m.lastClickView == m.view && m.lastClickIdx == idx && now.Sub(m.lastClickAt) < 500*time.Millisecond {
			l.cursor = idx
			m.lastClickAt = time.Time{}
			return m.enterSelected()
		}
		l.cursor = idx
		m.lastClickView = m.view
		m.lastClickIdx = idx
		m.lastClickAt = now
		return m, nil

	case tea.MouseButtonRight:
		l.cursor = idx
		return m.enqueueSelected(false)
	}

	return m, nil
}

func (m Model) handlePlayerMouse(msg tea.MouseMsg, playerTop int) (tea.Model, tea.Cmd) {
	isLeft := msg.Button == tea.MouseButtonLeft &&
		(msg.Action == tea.MouseActionPress || msg.Action == tea.MouseActionMotion)
	if !isLeft {
		return m, nil
	}

	// Progress bar line (supports click and drag).
	if msg.Y == playerTop+1 {
		if m.status.Duration <= 0 {
			return m, nil
		}
		barStart, barW := m.progressBarBounds()
		if msg.X >= barStart && msg.X < barStart+barW {
			denom := float64(barW - 1)
			if denom < 1 {
				denom = 1
			}
			frac := float64(msg.X-barStart) / denom
			if frac < 0 {
				frac = 0
			}
			if frac > 1 {
				frac = 1
			}
			sec := frac * m.status.Duration
			if m.status.Duration > 1 && sec > m.status.Duration-0.5 {
				sec = m.status.Duration - 0.5
			}
			m.status.Position = sec
			return m, callCmd("seek", map[string]any{"seconds": sec, "relative": false}, "")
		}
		return m, nil
	}

	if msg.Action != tea.MouseActionPress {
		return m, nil
	}

	// Title / heart / play-pause line.
	if msg.Y == playerTop {
		if m.status.Current == nil {
			return m, nil
		}
		// Heart sits at columns 2..3 ("▶ ♥ title").
		if msg.X >= 2 && msg.X <= 3 {
			return m.toggleLikeSong(*m.status.Current)
		}
		return m, callCmd("toggle", nil, "")
	}

	// Meta / control line: " 队列 X/Y · 音量 N · 随机 关 · 循环 关 · 音质 ..."
	if msg.Y == playerTop+2 {
		segs, _ := m.metaSegments()
		x := 1
		for i, seg := range segs {
			w := lipgloss.Width(seg)
			if msg.X >= x && msg.X < x+w {
				switch i {
				case 0:
					return m, m.switchTab(tabIndex(viewQueue))
				case 2:
					return m, m.toggleShuffle()
				case 3:
					return m, m.cycleRepeat()
				}
				return m, nil
			}
			x += w + 3 // " · "
		}
	}
	return m, nil
}

func (m *Model) enterView() tea.Cmd {
	switch m.view {
	case viewRanks:
		if m.ranks.len() == 0 && !m.ranksLoading {
			m.ranksLoading = true
			m.ranksErr = nil
			return loadRanks(m.api)
		}
	case viewDaily:
		if !m.cfg.HasLogin() {
			return nil
		}
		if !m.dailyLoaded && !m.dailyLoading {
			m.dailyLoading = true
			m.dailyErr = nil
			return loadDaily(m.api)
		}
	case viewFM:
		if !m.cfg.HasLogin() {
			return nil
		}
		if !m.fmLoaded && !m.fmLoading {
			m.fmLoading = true
			m.fmErr = nil
			return loadFM(m.api)
		}
	case viewPlaylists:
		if !m.cfg.HasLogin() {
			m.playlistsLoading = false
			return nil
		}
		if !m.playlistsLoaded && !m.playlistsLoading {
			m.playlistsErr = nil
			if m.user != nil && m.user.ID > 0 {
				m.playlistsLoading = true
				return loadUserPlaylists(m.api, m.user.ID)
			}
			if !m.accountLoading {
				m.accountLoading = true
				return loadAccount(m.api)
			}
		}
	case viewQueue:
		if !m.queueLoading {
			m.queueLoading = true
			m.queueErr = nil
			return loadQueue()
		}
	}
	return nil
}

func (m *Model) refresh() tea.Cmd {
	switch m.view {
	case viewRanks:
		m.ranksLoading = true
		m.ranksErr = nil
		return loadRanks(m.api)
	case viewDaily:
		if !m.cfg.HasLogin() {
			return m.fail("请先按 L 登录")
		}
		m.dailyLoading = true
		m.dailyErr = nil
		m.dailyLoaded = false
		return loadDaily(m.api)
	case viewFM:
		if !m.cfg.HasLogin() {
			return m.fail("请先按 L 登录")
		}
		m.fmLoading = true
		m.fmErr = nil
		m.fmLoaded = false
		return loadFM(m.api)
	case viewPlaylists:
		if !m.cfg.HasLogin() {
			return m.fail("请先按 L 登录")
		}
		m.playlistsErr = nil
		m.playlistsLoaded = false
		if m.user != nil && m.user.ID > 0 {
			m.playlistsLoading = true
			return loadUserPlaylists(m.api, m.user.ID)
		}
		m.playlistsLoading = false
		m.accountLoading = true
		return loadAccount(m.api)
	case viewSongs:
		if m.songsPlaylistID == 0 {
			return nil
		}
		delete(m.songsCache, m.songsPlaylistID)
		m.songsGen++
		m.songsLoading = true
		m.songsErr = nil
		return loadRankSongs(m.api, model.Rank{ID: m.songsPlaylistID, Name: m.songsRawTitle}, m.songsGen)
	case viewQueue:
		m.queueLoading = true
		m.queueErr = nil
		return loadQueue()
	}
	return nil
}

func (m Model) enterSelected() (tea.Model, tea.Cmd) {
	switch m.view {
	case viewRanks:
		it, ok := m.ranks.selected()
		if !ok || it.rank == nil {
			return m, nil
		}
		rank := *it.rank
		m.songsReturn = viewRanks
		m.songsRawTitle = rank.Name
		m.songsPlaylistID = rank.ID
		m.songsPlaylistEditable = false
		m.songsPlaylistIsFav = false
		m.songsErr = nil
		m.view = viewSongs
		if cached, ok := m.songsCache[rank.ID]; ok {
			m.songsLoading = false
			m.songs.setItems(songItems(cached))
			m.songsTitle = fmt.Sprintf("%s（%d 首）", rank.Name, len(cached))
			return m, nil
		}
		m.songsGen++
		m.songsTitle = rank.Name
		m.songsLoading = true
		m.songs.setItems(nil)
		return m, loadRankSongs(m.api, rank, m.songsGen)

	case viewSongs:
		it, ok := m.songs.selected()
		if !ok || it.song == nil {
			return m, nil
		}
		if it.song.NoCopyright {
			return m, m.fail("「" + it.song.Name + "」暂无版权，无法播放")
		}
		idx := songIndexAt(&m.songs, m.songs.cursor)
		if idx < 0 {
			return m, nil
		}
		m.busy = true
		return m, playQueueCmd(m.songs.songsOf(), idx, false)

	case viewDaily:
		it, ok := m.daily.selected()
		if !ok || it.song == nil {
			return m, nil
		}
		if it.song.NoCopyright {
			return m, m.fail("「" + it.song.Name + "」暂无版权，无法播放")
		}
		idx := songIndexAt(&m.daily, m.daily.cursor)
		if idx < 0 {
			return m, nil
		}
		m.busy = true
		return m, playQueueCmd(m.daily.songsOf(), idx, false)

	case viewFM:
		it, ok := m.fm.selected()
		if !ok || it.song == nil {
			return m, nil
		}
		if it.song.NoCopyright {
			return m, m.fail("「" + it.song.Name + "」暂无版权，无法播放")
		}
		idx := songIndexAt(&m.fm, m.fm.cursor)
		if idx < 0 {
			return m, nil
		}
		m.busy = true
		return m, playQueueCmd(m.fm.songsOf(), idx, false)

	case viewPlaylists:
		it, ok := m.playlists.selected()
		if !ok || it.playlist == nil {
			return m, nil
		}
		pl := *it.playlist
		m.songsReturn = viewPlaylists
		m.songsRawTitle = pl.Name
		m.songsPlaylistID = pl.ID
		m.songsPlaylistEditable = m.user != nil && (pl.CreatorID == 0 || pl.CreatorID == m.user.ID)
		m.songsPlaylistIsFav = m.playlists.cursor == 0 && strings.Contains(pl.Name, "喜欢的音乐")
		m.songsErr = nil
		m.view = viewSongs
		if cached, ok := m.songsCache[pl.ID]; ok {
			m.songsLoading = false
			m.songs.setItems(songItems(cached))
			m.songsTitle = fmt.Sprintf("%s（%d 首）", pl.Name, len(cached))
			return m, nil
		}
		m.songsGen++
		m.songsTitle = pl.Name
		m.songsLoading = true
		m.songs.setItems(nil)
		return m, loadRankSongs(m.api, model.Rank{ID: pl.ID, Name: pl.Name}, m.songsGen)

	case viewQueue:
		if m.queue.len() == 0 {
			return m, nil
		}
		return m, callCmd("jump", map[string]any{"index": m.queue.cursor}, "跳转播放")
	}
	return m, nil
}

func (m Model) enqueueSelected(next bool) (tea.Model, tea.Cmd) {
	l := m.activeList()
	if l == nil {
		return m, nil
	}
	it, ok := l.selected()
	if !ok || it.song == nil {
		return m, nil
	}
	return m, enqueueCmd(*it.song, next)
}

func (m Model) targetSong() (model.Song, bool) {
	if l := m.activeList(); l != nil {
		if it, ok := l.selected(); ok && it.song != nil {
			return *it.song, true
		}
	}
	if m.status.Current != nil {
		return *m.status.Current, true
	}
	return model.Song{}, false
}

func (m Model) toggleLikeTarget() (tea.Model, tea.Cmd) {
	song, ok := m.targetSong()
	if !ok {
		return m, nil
	}
	return m.toggleLikeSong(song)
}

func (m Model) toggleLikeSong(song model.Song) (tea.Model, tea.Cmd) {
	if !m.cfg.HasLogin() {
		return m, m.fail("请先按 L 扫码登录")
	}
	like := !m.likedIDs[song.ID]
	return m, likeSongCmd(m.api, song.ID, like)
}

func (m Model) unlikeTarget() (tea.Model, tea.Cmd) {
	song, ok := m.targetSong()
	if !ok {
		return m, nil
	}
	if !m.cfg.HasLogin() {
		return m, m.fail("请先按 L 扫码登录")
	}
	return m, likeSongCmd(m.api, song.ID, false)
}

func (m *Model) activeList() *list {
	switch m.view {
	case viewPlaylists:
		return &m.playlists
	case viewDaily:
		return &m.daily
	case viewFM:
		return &m.fm
	case viewRanks:
		return &m.ranks
	case viewSongs:
		return &m.songs
	case viewQueue:
		return &m.queue
	}
	return nil
}

func (m *Model) fail(text string) tea.Cmd {
	m.setNotice(text, true)
	return nil
}

func (m *Model) setNotice(text string, isErr bool) {
	m.notice = text
	m.noticeErr = isErr
	m.noticeAt = time.Now()
}

func (m *Model) closeInput() {
	m.searching = false
	m.opening = false
	m.search.Blur()
	m.search.Reset()
}

var digitsRe = regexp.MustCompile(`\d{3,}`)

// parseCollectionTarget extracts a playlist/album ID from a URL, a bare ID or
// a prefixed value such as "album:123".
func parseCollectionTarget(raw string) (int64, string) {
	low := strings.ToLower(strings.TrimSpace(raw))
	kind := "auto"
	switch {
	case strings.Contains(low, "/album") || strings.HasPrefix(low, "album:"):
		kind = "album"
	case strings.Contains(low, "/playlist") || strings.HasPrefix(low, "playlist:"):
		kind = "playlist"
	}

	if i := strings.Index(low, "id="); i >= 0 {
		value := low[i+3:]
		if end := strings.IndexAny(value, "&#"); end >= 0 {
			value = value[:end]
		}
		if id, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64); err == nil && id > 0 {
			return id, kind
		}
	}

	best := ""
	for _, match := range digitsRe.FindAllString(raw, -1) {
		if len(match) > len(best) {
			best = match
		}
	}
	id, err := strconv.ParseInt(best, 10, 64)
	if err != nil || id <= 0 {
		return 0, kind
	}
	return id, kind
}

// View renders the whole screen. It returns exactly terminal-height lines so
// that the alternate screen never scrolls.
func (m Model) View() string {
	if !m.ready {
		return "正在启动 ncmpv…"
	}
	if m.width < 40 || m.height < 10 {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, "终端窗口太小")
	}

	bodyH := m.height - 6
	if bodyH < 0 {
		bodyH = 0
	}

	lines := make([]string, 0, m.height)
	lines = append(lines, m.headerLine(), m.tabLine())
	lines = append(lines, m.bodyLines(bodyH)...)
	lines = append(lines, m.playerLines()...)
	lines = append(lines, m.footerLine())

	for len(lines) < m.height {
		lines = append(lines, "")
	}
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	return strings.Join(lines, "\n")
}

func (m Model) loginLabel() string {
	login := "未登录 · L 登录"
	if m.cfg.HasLogin() {
		login = "已登录"
		if m.user != nil && m.user.Nickname != "" {
			login = "已登录 · " + m.user.Nickname
		}
	}
	return login
}

func (m Model) headerLine() string {
	left := "♪ ncmpv  网易云音乐"
	if m.busy {
		left += "  " + m.spinner.View()
	}
	// Subtract 2 columns for styleHeader's horizontal Padding(0, 1) so the
	// rendered line never exceeds terminal width and wraps.
	innerW := m.width - 2
	if innerW < 2 {
		innerW = 2
	}
	return styleHeader.Render(fitBoth(left, m.loginLabel(), innerW))
}

func (m Model) tabLine() string {
	active := m.tabIdx
	switch m.view {
	case viewHelp:
		active = tabIndex(viewHelp)
	case viewLyrics:
		active = tabIndex(viewLyrics)
	case viewPlaylists, viewDaily, viewFM, viewRanks, viewQueue:
		active = tabIndex(m.view)
	}

	parts := make([]string, 0, len(tabs))
	for i, t := range tabs {
		if i == active {
			parts = append(parts, styleTabActive.Render(t.name))
		} else {
			parts = append(parts, styleTab.Render(t.name))
		}
	}
	line := strings.Join(parts, " ")
	if w := lipgloss.Width(line); w < m.width-1 {
		line += strings.Repeat(" ", m.width-1-w)
	}
	return line
}

func (m Model) bodyLines(h int) []string {
	if h <= 0 {
		return nil
	}
	switch m.view {
	case viewPlaylists:
		if !m.cfg.HasLogin() {
			return m.loginRequiredBody("我的歌单", h)
		}
		return m.listBody("我的歌单（d 删除自建歌单）", &m.playlists, m.playlistsLoading || m.accountLoading, m.playlistsErr, h)
	case viewDaily:
		if !m.cfg.HasLogin() {
			return m.loginRequiredBody("每日推荐", h)
		}
		return m.listBody("每日推荐", &m.daily, m.dailyLoading, m.dailyErr, h)
	case viewFM:
		if !m.cfg.HasLogin() {
			return m.loginRequiredBody("私人FM", h)
		}
		return m.listBody("私人FM（R 换一批）", &m.fm, m.fmLoading, m.fmErr, h)
	case viewRanks:
		return m.listBody("官方排行榜", &m.ranks, m.ranksLoading, m.ranksErr, h)
	case viewSongs:
		title := "← " + m.songsTitle
		if m.songsPlaylistEditable {
			title += " · d 移除歌曲"
		}
		return m.listBody(title, &m.songs, m.songsLoading, m.songsErr, h)
	case viewQueue:
		return m.listBody("播放队列（d 移除 · C 清空）", &m.queue, m.queueLoading, m.queueErr, h)
	case viewLyrics:
		return m.lyricsBody(h)
	case viewHelp:
		return m.helpBody(h)
	}
	return nil
}

func (m Model) loginRequiredBody(title string, h int) []string {
	out := []string{
		styleDim.Render(fit(title, m.width)),
		styleDim.Render("  未登录，按 L 扫码登录（或点击右上角登录）"),
	}
	return padLines(out, h)
}

func (m Model) listBody(title string, l *list, loading bool, err error, h int) []string {
	out := []string{styleDim.Render(fit(title, m.width))}
	rows := h - 1
	if rows <= 0 {
		return out
	}

	switch {
	case loading && l.len() == 0:
		out = append(out, " "+m.spinner.View()+" 加载中…")
	case err != nil && l.len() == 0:
		out = append(out, styleErr.Render(truncate("加载失败: "+clean(err.Error()), m.width)))
	case l.len() == 0:
		out = append(out, styleDim.Render("  暂无内容"))
	default:
		l.ensureVisible(rows)
		for i := 0; i < rows; i++ {
			idx := l.offset + i
			if idx >= l.len() {
				out = append(out, "")
				continue
			}
			out = append(out, m.rowLine(l, idx))
		}
	}
	return padLines(out, h)
}

func (m Model) rowLine(l *list, idx int) string {
	it := l.items[idx]
	marker := "  "
	if it.song != nil && m.status.Current != nil && it.song.ID == m.status.Current.ID {
		marker = "♪ "
	}
	if idx == l.cursor {
		marker = "› "
	}
	title := it.title
	if it.song != nil && m.likedIDs[it.song.ID] {
		title = "♥ " + title
	}
	left := fmt.Sprintf("%s%2d  %s", marker, idx+1, title)
	row := fitBoth(left, it.meta, m.width)
	if idx == l.cursor {
		return styleSelected.Render(row)
	}
	if it.song != nil && it.song.NoCopyright {
		return styleDim.Render(row)
	}
	return row
}

func (m Model) progressBarBounds() (startX, width int) {
	posText := fmtSeconds(m.status.Position)
	durText := "--:--"
	if m.status.Duration > 0 {
		durText = fmtSeconds(m.status.Duration)
	}
	startX = 2 + len(posText)
	width = clampInt(m.width-len(posText)-len(durText)-4, 10, 80)
	return startX, width
}

func (m Model) metaSegments() ([]string, string) {
	st := m.status
	queuePos := 0
	if st.Current != nil && st.QueueLen > 0 {
		queuePos = st.Index + 1
	}
	segs := []string{
		fmt.Sprintf("队列 %d/%d", queuePos, st.QueueLen),
		fmt.Sprintf("音量 %d", st.Volume),
		"随机 " + onOff(st.Shuffle),
		"循环 " + repeatText(st.Repeat),
		"音质 " + st.Quality,
	}
	return segs, strings.Join(segs, " · ")
}

func (m Model) playerLines() []string {
	st := m.status

	icon := "■"
	title := "未在播放"
	right := ""
	heartStr := ""
	prefixW := 2
	if st.Current != nil {
		switch {
		case st.Paused:
			icon = "⏸"
		case st.Playing:
			icon = "▶"
		default:
			icon = "■"
		}
		if m.likedIDs[st.Current.ID] {
			heartStr = styleHeart.Render("♥") + " "
		} else {
			heartStr = styleDim.Render("♡") + " "
		}
		prefixW = 4
		title = st.Current.Label()
		right = fmtSeconds(st.Position)
		if st.Duration > 0 {
			right += " / " + fmtSeconds(st.Duration)
		}
	}
	if m.statusErr != nil {
		title = "播放器未连接"
		right = clean(m.statusErr.Error())
		heartStr = ""
		prefixW = 2
	}

	line1 := styleAccent.Render(icon+" ") + heartStr + fitBoth(title, right, m.width-prefixW)

	posText := fmtSeconds(st.Position)
	durText := "--:--"
	frac := 0.0
	if st.Duration > 0 {
		durText = fmtSeconds(st.Duration)
		frac = st.Position / st.Duration
		if frac < 0 {
			frac = 0
		}
		if frac > 1 {
			frac = 1
		}
	}
	_, barW := m.progressBarBounds()
	filled := int(frac * float64(barW))
	if filled > barW {
		filled = barW
	}
	bar := styleBarFilled.Render(strings.Repeat("━", filled)) +
		styleBarEmpty.Render(strings.Repeat("─", barW-filled))
	line2 := " " + styleDim.Render(posText) + " " + bar + " " + styleDim.Render(durText)

	_, meta := m.metaSegments()
	lyricLine := m.currentLyric()

	line3 := styleDim.Render(fitBoth(" "+meta, lyricLine, m.width))

	return []string{line1, line2, line3}
}

func (m Model) currentLyric() string {
	if len(m.lyrics) == 0 {
		return ""
	}
	pos := time.Duration(m.status.Position * float64(time.Second))
	l, ok := lyric.Current(m.lyrics, pos)
	if !ok {
		return ""
	}
	text := l.Text
	if l.Translation != "" {
		text += " / " + l.Translation
	}
	return text
}

func (m Model) lyricsBody(h int) []string {
	title := "歌词"
	if m.status.Current != nil {
		title = "歌词 · " + m.status.Current.Label()
	}
	out := []string{styleDim.Render(fit(title, m.width))}
	rows := h - 1
	if rows <= 0 {
		return out
	}

	if m.lyricSongID == 0 {
		out = append(out, styleDim.Render("  暂无正在播放的歌曲"))
		return padLines(out, h)
	}
	if m.lyricsLoading && len(m.lyrics) == 0 {
		out = append(out, " "+m.spinner.View()+" 加载歌词…")
		return padLines(out, h)
	}
	if len(m.lyrics) == 0 {
		msg := "  暂无歌词"
		if m.lyricErr != nil {
			msg = "  歌词加载失败: " + clean(m.lyricErr.Error())
		}
		out = append(out, styleDim.Render(truncate(msg, m.width)))
		return padLines(out, h)
	}

	idx, start := m.lyricsWindow(rows)

	for i := 0; i < rows; i++ {
		j := start + i
		if j >= len(m.lyrics) {
			out = append(out, "")
			continue
		}
		l := m.lyrics[j]
		text := truncate(l.Text, m.width)
		if l.Translation != "" && lipgloss.Width(text)+3 < m.width {
			text += "  " + truncate(l.Translation, m.width-lipgloss.Width(text)-2)
		}
		var styled string
		switch {
		case j == idx:
			styled = styleAccent.Render(text)
		case j < idx:
			styled = styleDim.Render(text)
		default:
			styled = text
		}
		out = append(out, lipgloss.PlaceHorizontal(m.width, lipgloss.Center, styled))
	}
	return padLines(out, h)
}

func (m Model) lyricsWindow(rows int) (idx, start int) {
	pos := time.Duration(m.status.Position * float64(time.Second))
	idx = lyric.Index(m.lyrics, pos)
	if idx < 0 {
		idx = 0
	}
	start = idx - rows/2
	if start < 0 {
		start = 0
	}
	if maxStart := len(m.lyrics) - rows; start > maxStart {
		start = maxStart
	}
	if start < 0 {
		start = 0
	}
	return idx, start
}

func (m Model) helpBody(h int) []string {
	out := []string{styleDim.Render(fit("← 快捷键", m.width))}
	rows := h - 1
	for i := 0; i < rows; i++ {
		if i < len(helpLines) {
			line := helpLines[i]
			if strings.HasPrefix(line, "#") {
				out = append(out, styleAccent.Render(strings.TrimPrefix(line, "#")))
			} else {
				out = append(out, truncate(line, m.width))
			}
		} else {
			out = append(out, "")
		}
	}
	return out
}

func (m Model) footerLine() string {
	if m.confirm != nil {
		return styleWarn.Render(fit(m.confirm.text(), m.width))
	}
	if m.searching || m.opening {
		return m.search.View()
	}
	if m.notice != "" && time.Since(m.noticeAt) < 5*time.Second {
		style := styleOK
		if m.noticeErr {
			style = styleErr
		}
		return style.Render(fit(m.notice, m.width))
	}
	if m.busy {
		return styleDim.Render(fit(" "+m.spinner.View()+" 正在解析播放地址…", m.width))
	}
	hint := "空格 暂停 · n/p 切歌 · / 搜索 · Enter 播放 · l 喜欢 · Tab 切换 · ? 帮助 · q 退出(Q 停止)"
	if m.view == viewHelp {
		hint = "? / Esc 返回 · q 退出（后台继续） · Q 停止播放并退出"
	} else if m.width < 100 {
		hint = "空格 暂停 · / 搜索 · Enter 播放 · l 喜欢 · ? 帮助 · q 退出"
	}
	return styleDim.Render(fit(hint, m.width))
}

var helpLines = []string{
	"#播放",
	"  空格 / n / p    暂停继续 · 下一首 · 上一首",
	"  ← / → / + / -   快退快进 5 秒 · 音量 ±5",
	"  s / r           随机开关 · 循环（关→列表→单曲）",
	"  Enter / a / A   播放 · 加入队列末尾 · 下一首",
	"  l / f           切换喜欢 · 取消喜欢（列表选中或当前曲）",
	"#浏览与管理",
	"  ↑↓ / j k / g G  移动 · 顶部 / 底部（PgUp/PgDn 翻页）",
	"  Tab / Shift+Tab 切换标签 · Esc 返回 · R 刷新",
	"  / / o           搜索歌曲 · 打开歌单/专辑 ID 或链接",
	"  d / C           删除自建歌单或歌单/队列歌曲（二次确认）· 清空队列",
	"  L               扫码登录 / 重新登录",
	"  q / Q           退出界面（后台继续）· 停止播放并退出",
	"#鼠标",
	"  单击/双击/右键   选中 · 打开或播放 · 加入队列",
	"  滚轮 / 点击控制  列表滚动 · 播放栏调音量 · 点击进度条/♥/标签",
}

func currentSongID(st model.Status) int64 {
	if st.Current == nil {
		return 0
	}
	return st.Current.ID
}

func songIndexAt(l *list, cursor int) int {
	if cursor < 0 || cursor >= len(l.items) {
		return -1
	}
	n := 0
	for i := 0; i <= cursor; i++ {
		if l.items[i].song == nil {
			continue
		}
		if i == cursor {
			return n
		}
		n++
	}
	return -1
}

func tabIndex(v viewKind) int {
	for i, t := range tabs {
		if t.view == v {
			return i
		}
	}
	return 0
}

func nextRepeat(mode string) string {
	switch mode {
	case "off":
		return "all"
	case "all":
		return "one"
	default:
		return "off"
	}
}

func repeatText(mode string) string {
	switch mode {
	case "all":
		return "列表"
	case "one":
		return "单曲"
	default:
		return "关"
	}
}

func onOff(v bool) string {
	if v {
		return "开"
	}
	return "关"
}

func fmtSeconds(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	s := int(sec)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func clean(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.TrimSpace(s)
}

func padLines(lines []string, h int) []string {
	if len(lines) > h {
		return lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	return lines
}

func batch(cmds ...tea.Cmd) tea.Cmd {
	out := make([]tea.Cmd, 0, len(cmds))
	for _, c := range cmds {
		if c != nil {
			out = append(out, c)
		}
	}
	switch len(out) {
	case 0:
		return nil
	case 1:
		return out[0]
	default:
		return tea.Batch(out...)
	}
}
