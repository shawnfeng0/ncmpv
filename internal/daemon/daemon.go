// Package daemon runs the background playback process.
package daemon

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/shawnfeng0/ncmpv/internal/api"
	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/model"
	"github.com/shawnfeng0/ncmpv/internal/mpris"
	"github.com/shawnfeng0/ncmpv/internal/mpv"
)

// Request is a command sent over the Unix socket.
type Request struct {
	Cmd  string          `json:"cmd"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Response is the daemon reply.
type Response struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	Data  any    `json:"data,omitempty"`
}

type state struct {
	Queue   []model.Song `json:"queue"`
	Index   int          `json:"index"`
	Playing bool         `json:"playing"`
	Paused  bool         `json:"paused"`
	Volume  int          `json:"volume"`
	Shuffle bool         `json:"shuffle"`
	Repeat  string       `json:"repeat"`
}

// Daemon holds the queue, mpv process and socket listener.
type Daemon struct {
	cfg *config.Config

	mu     sync.Mutex
	state  state
	player *mpv.Player
	loadAt time.Time

	listener net.Listener
	mpris    *mpris.Controller
	logger   *log.Logger
	logFile  *os.File

	shutdown     chan struct{}
	shutdownOnce sync.Once
}

// Serve starts the daemon and blocks until it is shut down.
func Serve(cfg *config.Config) error {
	sock := config.SocketPath()
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		return err
	}
	if isRunning(sock) {
		return fmt.Errorf("daemon 已在运行（%s）", sock)
	}
	_ = os.Remove(sock)

	d := &Daemon{cfg: cfg, shutdown: make(chan struct{})}
	d.state.Volume = cfg.Volume
	d.state.Repeat = "off"
	d.loadState()

	if err := os.MkdirAll(config.StateDir(), 0o700); err != nil {
		return err
	}
	if st, err := os.Stat(config.LogPath()); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(config.LogPath(), config.LogPath()+".old")
	}
	if f, err := os.OpenFile(config.LogPath(), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		d.logFile = f
		d.logger = log.New(f, "", log.LstdFlags)
	} else {
		d.logger = log.New(io.Discard, "", 0)
	}

	ln, err := net.Listen("unix", sock)
	if err != nil {
		return fmt.Errorf("监听 socket 失败: %w", err)
	}
	_ = os.Chmod(sock, 0o600)
	d.listener = ln
	_ = os.WriteFile(filepath.Join(config.StateDir(), "daemon.pid"), []byte(strconv.Itoa(os.Getpid())), 0o600)
	d.logger.Printf("daemon started: socket=%s pid=%d version=%s", sock, os.Getpid(), config.Version)

	if mc, err := mpris.New(d); err == nil {
		d.mpris = mc
		d.mu.Lock()
		d.syncMPRISLocked(d.buildStatusLocked())
		d.mu.Unlock()
		d.logger.Printf("mpris registered")
	} else {
		d.logger.Printf("mpris unavailable: %v", err)
	}

	go d.monitor()
	go d.watchSignals()

	d.acceptLoop()
	d.cleanup()
	return nil
}

func (d *Daemon) acceptLoop() {
	for {
		conn, err := d.listener.Accept()
		if err != nil {
			select {
			case <-d.shutdown:
				return
			default:
				d.logger.Printf("accept error: %v", err)
				return
			}
		}
		go d.serveConn(conn)
	}
}

func (d *Daemon) serveConn(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	dec := json.NewDecoder(io.LimitReader(conn, 8<<20))
	enc := json.NewEncoder(conn)

	var req Request
	if err := dec.Decode(&req); err != nil {
		_ = enc.Encode(Response{OK: false, Error: "bad request: " + err.Error()})
		return
	}

	resp := d.safeHandle(req)
	if err := enc.Encode(resp); err != nil {
		d.logger.Printf("write response: %v", err)
	}
}

func (d *Daemon) safeHandle(req Request) (resp Response) {
	defer func() {
		if r := recover(); r != nil {
			d.logger.Printf("panic handling %q: %v", req.Cmd, r)
			resp = Response{OK: false, Error: fmt.Sprintf("内部错误: %v", r)}
		}
	}()
	return d.handle(req)
}

func (d *Daemon) handle(req Request) Response {
	// ping must not wait for a long-running playback operation, otherwise a
	// second CLI invocation could conclude that the daemon is dead.
	if req.Cmd == "ping" {
		return ok(map[string]any{"pong": true, "pid": os.Getpid(), "version": config.Version})
	}

	d.mu.Lock()
	defer d.mu.Unlock()

	switch req.Cmd {
	case "status":
		return ok(d.buildStatusLocked())
	case "queue":
		return ok(map[string]any{
			"index": d.state.Index,
			"songs": d.state.Queue,
		})
	case "play":
		return d.handlePlayLocked()
	case "play_queue":
		return d.handlePlayQueueLocked(req.Args)
	case "enqueue":
		return d.handleEnqueueLocked(req.Args)
	case "pause":
		return d.handlePauseLocked(true)
	case "resume":
		return d.handlePauseLocked(false)
	case "toggle":
		if !d.state.Playing {
			return d.handlePauseLocked(false)
		}
		return d.handlePauseLocked(!d.state.Paused)
	case "stop":
		return d.handleStopLocked()
	case "next":
		return d.handleNextLocked()
	case "prev":
		return d.handlePrevLocked()
	case "seek":
		return d.handleSeekLocked(req.Args)
	case "volume":
		return d.handleVolumeLocked(req.Args)
	case "jump":
		return d.handleJumpLocked(req.Args)
	case "remove":
		return d.handleRemoveLocked(req.Args)
	case "clear":
		return d.handleClearLocked()
	case "shuffle":
		return d.handleShuffleLocked(req.Args)
	case "repeat":
		return d.handleRepeatLocked(req.Args)
	case "shutdown":
		go func() {
			time.Sleep(50 * time.Millisecond)
			d.Shutdown()
		}()
		return ok(map[string]any{"bye": true})
	default:
		return fail(fmt.Errorf("未知命令 %q", req.Cmd))
	}
}

func (d *Daemon) buildStatusLocked() model.Status {
	st := model.Status{
		Playing:  d.state.Playing,
		Paused:   d.state.Paused,
		Volume:   d.state.Volume,
		Index:    d.state.Index,
		QueueLen: len(d.state.Queue),
		Shuffle:  d.state.Shuffle,
		Repeat:   d.state.Repeat,
		Quality:  d.cfg.Quality,
	}
	if d.state.Index >= 0 && d.state.Index < len(d.state.Queue) {
		song := d.state.Queue[d.state.Index]
		st.Current = &song
	}
	if d.player != nil && d.player.Alive() {
		if ps, err := d.player.Status(); err == nil {
			st.Idle = ps.Idle
			st.Position = ps.Position
			st.Duration = ps.Duration
			if st.Paused != ps.Paused && !ps.Idle {
				st.Paused = ps.Paused
			}
		}
	}
	d.syncMPRISLocked(st)
	return st
}

func (d *Daemon) syncMPRISLocked(st model.Status) {
	if d.mpris != nil {
		d.mpris.UpdateState(st)
	}
}

func (d *Daemon) handlePlayLocked() Response {
	if len(d.state.Queue) == 0 {
		return fail(errors.New("播放队列为空"))
	}
	if d.state.Playing && !d.state.Paused {
		return ok(d.buildStatusLocked())
	}
	if d.state.Paused && d.player != nil {
		if err := d.player.Pause(false); err == nil {
			d.state.Paused = false
			d.state.Playing = true
			return ok(d.buildStatusLocked())
		}
	}
	if err := d.playIndexLocked(d.state.Index); err != nil {
		return fail(err)
	}
	return ok(d.buildStatusLocked())
}

type playQueueArgs struct {
	Songs   []model.Song `json:"songs"`
	Index   int          `json:"index"`
	Shuffle *bool        `json:"shuffle,omitempty"`
}

func (d *Daemon) handlePlayQueueLocked(raw json.RawMessage) Response {
	var args playQueueArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if len(args.Songs) == 0 {
		return fail(errors.New("没有可播放的歌曲"))
	}
	d.state.Queue = append([]model.Song(nil), args.Songs...)
	if args.Index < 0 {
		args.Index = 0
	}
	if args.Index >= len(d.state.Queue) {
		args.Index = len(d.state.Queue) - 1
	}
	if args.Shuffle != nil && *args.Shuffle {
		d.state.Shuffle = true
	}
	if d.state.Shuffle && len(d.state.Queue) > 1 {
		// Keep the user-selected track first and shuffle the rest.
		d.state.Queue[0], d.state.Queue[args.Index] = d.state.Queue[args.Index], d.state.Queue[0]
		rest := d.state.Queue[1:]
		rand.Shuffle(len(rest), func(i, j int) {
			rest[i], rest[j] = rest[j], rest[i]
		})
		args.Index = 0
	}
	if err := d.playAtOrAfterLocked(args.Index); err != nil {
		return fail(err)
	}
	return ok(d.buildStatusLocked())
}

// playAtOrAfterLocked starts the first playable song at or after start,
// wrapping around the queue. Candidate URLs are resolved in batches so
// skipping copyright/VIP restricted tracks only takes a single HTTP call.
func (d *Daemon) playAtOrAfterLocked(start int) error {
	n := len(d.state.Queue)
	if n == 0 {
		return errors.New("播放队列为空")
	}
	if start < 0 {
		start = 0
	}
	candidates := make([]int, n)
	for i := 0; i < n; i++ {
		candidates[i] = (start + i) % n
	}
	return d.playFirstPlayableLocked(candidates)
}

func (d *Daemon) playFirstPlayableLocked(candidates []int) error {
	if len(candidates) == 0 || len(d.state.Queue) == 0 {
		return errors.New("播放队列为空")
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	var filtered []int
	var lastErr error
	for _, idx := range candidates {
		if idx < 0 || idx >= len(d.state.Queue) {
			continue
		}
		song := d.state.Queue[idx]
		if song.NoCopyright {
			lastErr = fmt.Errorf("%s 暂无版权", song.Label())
			continue
		}
		// Without a login, VIP-only tracks (fee == 1) cannot be played.
		if !cfg.HasLogin() && song.Fee == 1 {
			lastErr = fmt.Errorf("%s 需要 VIP 或登录", song.Label())
			continue
		}
		filtered = append(filtered, idx)
	}
	if len(filtered) == 0 {
		if lastErr == nil {
			lastErr = errors.New("没有可播放的歌曲")
		}
		return fmt.Errorf("队列中的歌曲都无法播放: %w", lastErr)
	}

	ac, err := api.New(cfg)
	if err != nil {
		return err
	}

	const batchSize = 30
	for start := 0; start < len(filtered); start += batchSize {
		end := start + batchSize
		if end > len(filtered) {
			end = len(filtered)
		}
		chunk := filtered[start:end]
		ids := make([]int64, len(chunk))
		for i, idx := range chunk {
			ids[i] = d.state.Queue[idx].ID
		}
		urls, err := ac.SongURLs(ids, cfg.Quality)
		if err != nil {
			lastErr = err
			continue
		}
		for _, idx := range chunk {
			song := d.state.Queue[idx]
			su, ok := urls[song.ID]
			if !ok || su.URL == "" {
				lastErr = fmt.Errorf("无法获取播放地址（%s）", song.Label())
				d.logf("skip %d: %s (copyright/VIP unavailable)", idx, song.Label())
				continue
			}
			if err := d.startTrackLocked(idx, cfg, su); err != nil {
				lastErr = err
				d.logf("skip %d: %v", idx, err)
				continue
			}
			return nil
		}
	}
	if lastErr == nil {
		lastErr = errors.New("没有可播放的歌曲")
	}
	return fmt.Errorf("队列中的歌曲都无法播放: %w", lastErr)
}

func (d *Daemon) logf(format string, args ...any) {
	if d.logger != nil {
		d.logger.Printf(format, args...)
	}
}

type enqueueArgs struct {
	Songs []model.Song `json:"songs"`
	Next  bool         `json:"next"`
}

func (d *Daemon) handleEnqueueLocked(raw json.RawMessage) Response {
	var args enqueueArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if len(args.Songs) == 0 {
		return fail(errors.New("没有可添加的歌曲"))
	}
	pos := len(d.state.Queue)
	if args.Next && len(d.state.Queue) > 0 {
		pos = d.state.Index + 1
	}
	if pos > len(d.state.Queue) {
		pos = len(d.state.Queue)
	}
	queue := make([]model.Song, 0, len(d.state.Queue)+len(args.Songs))
	queue = append(queue, d.state.Queue[:pos]...)
	queue = append(queue, args.Songs...)
	queue = append(queue, d.state.Queue[pos:]...)
	d.state.Queue = queue
	if !d.state.Playing && len(d.state.Queue) > 0 {
		d.state.Index = 0
	}
	d.saveStateLocked()
	return ok(map[string]any{"queue_len": len(d.state.Queue)})
}

func (d *Daemon) handlePauseLocked(pause bool) Response {
	if !d.state.Playing || d.player == nil {
		if pause {
			return fail(errors.New("当前没有正在播放的歌曲"))
		}
		if len(d.state.Queue) == 0 {
			return fail(errors.New("播放队列为空"))
		}
		if err := d.playIndexLocked(d.state.Index); err != nil {
			return fail(err)
		}
		return ok(d.buildStatusLocked())
	}
	if err := d.player.Pause(pause); err != nil {
		return fail(err)
	}
	d.state.Paused = pause
	d.state.Playing = true
	return ok(d.buildStatusLocked())
}

func (d *Daemon) handleStopLocked() Response {
	if d.player != nil {
		_ = d.player.Stop()
	}
	d.state.Playing = false
	d.state.Paused = false
	d.saveStateLocked()
	return ok(d.buildStatusLocked())
}

func (d *Daemon) handleNextLocked() Response {
	if len(d.state.Queue) == 0 {
		return fail(errors.New("播放队列为空"))
	}
	if err := d.advanceLocked(1, false); err != nil {
		return fail(err)
	}
	return ok(d.buildStatusLocked())
}

func (d *Daemon) handlePrevLocked() Response {
	if len(d.state.Queue) == 0 {
		return fail(errors.New("播放队列为空"))
	}
	if d.player != nil {
		if st, err := d.player.Status(); err == nil && st.Position > 3 {
			_ = d.player.Seek(0)
			return ok(d.buildStatusLocked())
		}
	}
	if err := d.advanceLocked(-1, false); err != nil {
		return fail(err)
	}
	return ok(d.buildStatusLocked())
}

type seekArgs struct {
	Seconds  float64 `json:"seconds"`
	Relative bool    `json:"relative"`
}

func (d *Daemon) handleSeekLocked(raw json.RawMessage) Response {
	var args seekArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if d.player == nil {
		return fail(errors.New("当前没有正在播放的歌曲"))
	}
	var err error
	if args.Relative {
		err = d.player.SeekRelative(args.Seconds)
	} else {
		err = d.player.Seek(args.Seconds)
	}
	if err != nil {
		return fail(err)
	}
	st := d.buildStatusLocked()
	if d.mpris != nil {
		d.mpris.EmitSeeked(st.Position)
	}
	return ok(st)
}

type volumeArgs struct {
	Level int  `json:"level"`
	Delta *int `json:"delta,omitempty"`
}

func (d *Daemon) handleVolumeLocked(raw json.RawMessage) Response {
	var args volumeArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if args.Delta != nil {
		args.Level = d.state.Volume + *args.Delta
	}
	if args.Level < 0 {
		args.Level = 0
	}
	if args.Level > 100 {
		args.Level = 100
	}
	d.state.Volume = args.Level
	if d.player != nil {
		if err := d.player.SetVolume(args.Level); err != nil {
			return fail(err)
		}
	}
	d.saveStateLocked()
	return ok(d.buildStatusLocked())
}

type jumpArgs struct {
	Index int `json:"index"`
}

func (d *Daemon) handleJumpLocked(raw json.RawMessage) Response {
	var args jumpArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if args.Index < 0 || args.Index >= len(d.state.Queue) {
		return fail(fmt.Errorf("队列索引 %d 超出范围", args.Index))
	}
	if err := d.playIndexLocked(args.Index); err != nil {
		return fail(err)
	}
	return ok(d.buildStatusLocked())
}

func (d *Daemon) handleRemoveLocked(raw json.RawMessage) Response {
	var args jumpArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if args.Index < 0 || args.Index >= len(d.state.Queue) {
		return fail(fmt.Errorf("队列索引 %d 超出范围", args.Index))
	}
	d.state.Queue = append(d.state.Queue[:args.Index], d.state.Queue[args.Index+1:]...)
	if len(d.state.Queue) == 0 {
		d.state.Index = 0
		d.state.Playing = false
		if d.player != nil {
			_ = d.player.Stop()
		}
		d.saveStateLocked()
		return ok(d.buildStatusLocked())
	}
	if args.Index < d.state.Index {
		d.state.Index--
	} else if args.Index == d.state.Index {
		if d.state.Index >= len(d.state.Queue) {
			d.state.Index = 0
		}
		if d.state.Playing {
			if err := d.playIndexLocked(d.state.Index); err != nil {
				return fail(err)
			}
		}
	}
	d.saveStateLocked()
	return ok(d.buildStatusLocked())
}

func (d *Daemon) handleClearLocked() Response {
	d.state.Queue = nil
	d.state.Index = 0
	d.state.Playing = false
	d.state.Paused = false
	if d.player != nil {
		_ = d.player.Stop()
	}
	d.saveStateLocked()
	return ok(d.buildStatusLocked())
}

type shuffleArgs struct {
	On bool `json:"on"`
}

func (d *Daemon) handleShuffleLocked(raw json.RawMessage) Response {
	var args shuffleArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	d.state.Shuffle = args.On
	d.saveStateLocked()
	return ok(d.buildStatusLocked())
}

type repeatArgs struct {
	Mode  string `json:"mode"`
	Cycle int    `json:"cycle,omitempty"`
}

func (d *Daemon) handleRepeatLocked(raw json.RawMessage) Response {
	var args repeatArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return fail(err)
	}
	if args.Cycle != 0 {
		steps := args.Cycle
		if steps < 0 {
			steps = 1
		}
		for i := 0; i < steps; i++ {
			d.state.Repeat = nextRepeatMode(d.state.Repeat)
		}
		d.saveStateLocked()
		return ok(d.buildStatusLocked())
	}
	switch args.Mode {
	case "off", "one", "all":
	default:
		return fail(errors.New("repeat 模式必须是 off、one 或 all"))
	}
	d.state.Repeat = args.Mode
	d.saveStateLocked()
	return ok(d.buildStatusLocked())
}

func nextRepeatMode(mode string) string {
	switch mode {
	case "off":
		return "all"
	case "all":
		return "one"
	default:
		return "off"
	}
}

// playIndexLocked resolves and starts the song at index i.
func (d *Daemon) playIndexLocked(i int) error {
	if len(d.state.Queue) == 0 {
		return errors.New("播放队列为空")
	}
	if i < 0 || i >= len(d.state.Queue) {
		i = 0
	}
	song := d.state.Queue[i]

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ac, err := api.New(cfg)
	if err != nil {
		return err
	}
	songURL, err := ac.SongURL(song.ID, cfg.Quality)
	if err != nil {
		return fmt.Errorf("获取播放地址失败（%s）: %w", song.Label(), err)
	}
	return d.startTrackLocked(i, cfg, songURL)
}

func (d *Daemon) startTrackLocked(i int, cfg *config.Config, songURL api.SongURL) error {
	song := d.state.Queue[i]
	if songURL.Trial {
		d.logf("warning: only a trial stream is available for %q", song.Label())
	}

	p, err := d.ensurePlayerLocked(cfg)
	if err != nil {
		return err
	}
	if err := p.Load(songURL.URL); err != nil {
		if !p.Alive() {
			_ = p.Close()
			d.player = nil
			p, err = d.ensurePlayerLocked(cfg)
			if err != nil {
				return err
			}
			if err := p.Load(songURL.URL); err != nil {
				return err
			}
		} else {
			return err
		}
	}
	d.state.Index = i
	d.state.Playing = true
	d.state.Paused = false
	d.loadAt = time.Now()
	d.saveStateLocked()
	d.logf("playing [%d/%d] %s (%s)", i+1, len(d.state.Queue), song.Label(), songURL.Level)
	return nil
}

func (d *Daemon) ensurePlayerLocked(cfg *config.Config) (*mpv.Player, error) {
	if d.player != nil {
		if d.player.Alive() {
			return d.player, nil
		}
		_ = d.player.Close()
		d.player = nil
	}
	p, err := mpv.Start(cfg.MPVPath, "", d.state.Volume)
	if err != nil {
		return nil, err
	}
	d.player = p
	return p, nil
}

// advanceLocked moves by delta and plays the next valid song using batch URL
// resolution so consecutive restricted tracks are skipped in a single call.
func (d *Daemon) advanceLocked(delta int, auto bool) error {
	n := len(d.state.Queue)
	if n == 0 {
		return errors.New("播放队列为空")
	}
	if d.state.Shuffle && n > 1 {
		perm := rand.Perm(n)
		candidates := make([]int, 0, n)
		for _, idx := range perm {
			if idx != d.state.Index {
				candidates = append(candidates, idx)
			}
		}
		candidates = append(candidates, d.state.Index)
		return d.playFirstPlayableLocked(candidates)
	}

	idx := d.state.Index + delta
	if idx >= n {
		if auto && d.state.Repeat != "all" {
			d.state.Playing = false
			d.state.Paused = false
			if d.player != nil {
				_ = d.player.Stop()
			}
			d.saveStateLocked()
			return nil
		}
		idx = 0
	} else if idx < 0 {
		idx = n - 1
	}

	step := 1
	if delta < 0 {
		step = -1
	}
	candidates := make([]int, n)
	for i := 0; i < n; i++ {
		candidates[i] = ((idx+i*step)%n + n) % n
	}
	return d.playFirstPlayableLocked(candidates)
}

// autoAdvanceLocked is called when mpv reports end of file.
func (d *Daemon) autoAdvanceLocked() {
	if d.state.Repeat == "one" {
		if err := d.playIndexLocked(d.state.Index); err != nil {
			d.logger.Printf("repeat one failed: %v", err)
			_ = d.advanceLocked(1, true)
		}
		return
	}
	if err := d.advanceLocked(1, true); err != nil {
		d.logger.Printf("auto advance failed: %v", err)
		d.state.Playing = false
		d.saveStateLocked()
	}
}

func (d *Daemon) monitor() {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-d.shutdown:
			return
		case <-ticker.C:
			d.tick()
		}
	}
}

func (d *Daemon) tick() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.player == nil || !d.state.Playing {
		return
	}
	if time.Since(d.loadAt) < 1500*time.Millisecond {
		return
	}
	st, err := d.player.Status()
	if err != nil {
		d.logger.Printf("player status failed, resetting: %v", err)
		_ = d.player.Close()
		d.player = nil
		d.state.Playing = false
		d.saveStateLocked()
		d.syncMPRISLocked(d.buildStatusLocked())
		return
	}
	if d.mpris != nil {
		ms := model.Status{
			Playing:  d.state.Playing,
			Paused:   st.Paused,
			Idle:     st.Idle,
			Position: st.Position,
			Duration: st.Duration,
			Volume:   d.state.Volume,
			Index:    d.state.Index,
			QueueLen: len(d.state.Queue),
			Shuffle:  d.state.Shuffle,
			Repeat:   d.state.Repeat,
			Quality:  d.cfg.Quality,
		}
		if d.state.Index >= 0 && d.state.Index < len(d.state.Queue) {
			song := d.state.Queue[d.state.Index]
			ms.Current = &song
		}
		d.mpris.UpdateState(ms)
	}
	if st.Paused || (!st.Idle && !st.Eof) {
		return
	}
	d.autoAdvanceLocked()
	d.syncMPRISLocked(d.buildStatusLocked())
}

func (d *Daemon) watchSignals() {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	select {
	case <-d.shutdown:
		return
	case sig := <-ch:
		d.logger.Printf("received signal %v, shutting down", sig)
		d.Shutdown()
	}
}

// Shutdown stops playback, closes the listener and removes runtime files.
func (d *Daemon) Shutdown() {
	d.shutdownOnce.Do(func() {
		close(d.shutdown)
		if d.listener != nil {
			_ = d.listener.Close()
		}
		d.mu.Lock()
		d.saveStateLocked()
		if d.player != nil {
			_ = d.player.Close()
			d.player = nil
		}
		d.mu.Unlock()
	})
}

func (d *Daemon) cleanup() {
	if d.mpris != nil {
		d.mpris.Close()
	}
	_ = os.Remove(config.SocketPath())
	_ = os.Remove(filepath.Join(config.StateDir(), "daemon.pid"))
	if d.logger != nil {
		d.logger.Printf("daemon stopped")
	}
	if d.logFile != nil {
		_ = d.logFile.Close()
	}
}

func (d *Daemon) loadState() {
	data, err := os.ReadFile(config.StatePath())
	if err != nil {
		return
	}
	var st state
	if err := json.Unmarshal(data, &st); err != nil {
		return
	}
	if st.Volume < 0 || st.Volume > 100 {
		st.Volume = d.cfg.Volume
	}
	if st.Repeat == "" {
		st.Repeat = "off"
	}
	// A daemon restart does not resume audio automatically.
	st.Playing = false
	st.Paused = false
	if st.Index >= len(st.Queue) {
		st.Index = 0
	}
	d.state = st
}

func (d *Daemon) saveStateLocked() {
	data, err := json.MarshalIndent(d.state, "", "  ")
	if err != nil {
		return
	}
	dir := config.StateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	path := config.StatePath()
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

// isRunning reports whether another daemon answers on sock.
func isRunning(sock string) bool {
	conn, err := net.DialTimeout("unix", sock, 300*time.Millisecond)
	if err != nil {
		return false
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(300 * time.Millisecond))
	if err := json.NewEncoder(conn).Encode(Request{Cmd: "ping"}); err != nil {
		return false
	}
	var resp Response
	return json.NewDecoder(conn).Decode(&resp) == nil && resp.OK
}

func ok(data any) Response    { return Response{OK: true, Data: data} }
func fail(err error) Response { return Response{OK: false, Error: err.Error()} }

// Methods below implement mpris.Handler for desktop media controls.

func (d *Daemon) Play() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	resp := d.handlePlayLocked()
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}

func (d *Daemon) Pause() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	resp := d.handlePauseLocked(true)
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}

func (d *Daemon) Toggle() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.state.Playing {
		resp := d.handlePauseLocked(false)
		if !resp.OK {
			return errors.New(resp.Error)
		}
		return nil
	}
	resp := d.handlePauseLocked(!d.state.Paused)
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}

func (d *Daemon) Next() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	resp := d.handleNextLocked()
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}

func (d *Daemon) Prev() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	resp := d.handlePrevLocked()
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}

func (d *Daemon) Stop() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	resp := d.handleStopLocked()
	if !resp.OK {
		return errors.New(resp.Error)
	}
	return nil
}

func (d *Daemon) SeekRelative(seconds float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.player == nil || !d.player.Alive() {
		return errors.New("当前没有正在播放的歌曲")
	}
	if err := d.player.SeekRelative(seconds); err != nil {
		return err
	}
	st := d.buildStatusLocked()
	if d.mpris != nil {
		d.mpris.EmitSeeked(st.Position)
	}
	return nil
}

func (d *Daemon) SeekAbsolute(seconds float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.player == nil || !d.player.Alive() {
		return errors.New("当前没有正在播放的歌曲")
	}
	if err := d.player.Seek(seconds); err != nil {
		return err
	}
	st := d.buildStatusLocked()
	if d.mpris != nil {
		d.mpris.EmitSeeked(st.Position)
	}
	return nil
}

func (d *Daemon) SetVolume(level int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if level < 0 {
		level = 0
	}
	if level > 100 {
		level = 100
	}
	d.state.Volume = level
	if d.player != nil && d.player.Alive() {
		if err := d.player.SetVolume(level); err != nil {
			return err
		}
	}
	d.saveStateLocked()
	d.buildStatusLocked()
	return nil
}

func (d *Daemon) SetShuffle(on bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Shuffle = on
	d.saveStateLocked()
	d.buildStatusLocked()
	return nil
}

func (d *Daemon) SetRepeat(mode string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch mode {
	case "off", "one", "all":
	default:
		return errors.New("repeat 模式必须是 off、one 或 all")
	}
	d.state.Repeat = mode
	d.saveStateLocked()
	d.buildStatusLocked()
	return nil
}

func (d *Daemon) Quit() {
	d.Shutdown()
}
