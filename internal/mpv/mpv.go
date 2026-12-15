// Package mpv controls an mpv process over its JSON IPC socket.
package mpv

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36"

const ipcTimeout = 5 * time.Second

// Status is a snapshot of mpv playback state.
type Status struct {
	Position float64
	Duration float64
	Paused   bool
	Idle     bool
	Eof      bool
	Volume   float64
	Title    string
}

// Player owns one mpv subprocess and its IPC connection.
type Player struct {
	cmd    *exec.Cmd
	ipc    *ipcClient
	sock   string
	waitCh chan error
	exited atomic.Bool
}

// Start launches mpv in idle mode and connects to its IPC socket.
func Start(mpvPath, sock string, volume int) (*Player, error) {
	if mpvPath == "" {
		mpvPath = "mpv"
	}
	if sock == "" {
		sock = fmt.Sprintf("%s/ncmpv-mpv-%d.sock", os.TempDir(), os.Getpid())
	}
	// Unix socket paths are limited to ~104 bytes on Linux.
	if len(sock) > 100 {
		sock = fmt.Sprintf("%s/ncmpv-mpv-%d.sock", os.TempDir(), os.Getpid())
	}
	_ = os.Remove(sock)

	args := []string{
		"--no-config",
		"--no-video",
		"--idle=yes",
		"--no-terminal",
		"--really-quiet",
		"--input-ipc-server=" + sock,
		"--volume=" + strconv.Itoa(clampVolume(volume)),
		"--cache=yes",
		"--cache-pause=yes",
		"--demuxer-max-bytes=64MiB",
		"--demuxer-max-back-bytes=32MiB",
		"--gapless-audio=yes",
		"--prefetch-playlist=no",
		"--audio-client-name=ncmpv",
		"--user-agent=" + userAgent,
		"--http-header-fields=Referer: https://music.163.com/",
	}
	// Useful for headless testing or forcing a specific audio output.
	if ao := os.Getenv("NCMPV_MPV_AO"); ao != "" {
		args = append(args, "--ao="+ao)
	}
	cmd := exec.Command(mpvPath, args...)
	stderr := &tailBuffer{max: 8192}
	cmd.Stdout = io.Discard
	cmd.Stderr = stderr
	// Make sure mpv dies with the daemon even if the daemon is killed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("无法启动 mpv（请先安装：sudo pacman -S mpv）: %w", err)
	}
	p := &Player{
		cmd:    cmd,
		sock:   sock,
		waitCh: make(chan error, 1),
	}
	go func() {
		err := cmd.Wait()
		p.exited.Store(true)
		p.waitCh <- err
	}()

	// Wait for the IPC socket to appear, then connect.
	var lastErr error
	for i := 0; i < 100; i++ {
		select {
		case werr := <-p.waitCh:
			_ = os.Remove(sock)
			msg := stderr.String()
			if msg == "" && werr != nil {
				msg = werr.Error()
			}
			return nil, fmt.Errorf("mpv 已退出: %s", msg)
		default:
		}
		if _, err := os.Stat(sock); err == nil {
			ipc, err := dial(sock)
			if err == nil {
				p.ipc = ipc
				return p, nil
			}
			lastErr = err
		} else {
			lastErr = err
		}
		time.Sleep(20 * time.Millisecond)
	}

	_ = cmd.Process.Kill()
	<-p.waitCh
	_ = os.Remove(sock)
	msg := stderr.String()
	if msg == "" && lastErr != nil {
		msg = lastErr.Error()
	}
	return nil, fmt.Errorf("mpv 启动失败: %s", msg)
}

// Alive reports whether the mpv subprocess has not exited.
func (p *Player) Alive() bool {
	return p != nil && !p.exited.Load()
}

// Load replaces the current stream with url.
func (p *Player) Load(url string) error {
	if url == "" {
		return errors.New("empty stream url")
	}
	if _, err := p.ipc.Call("loadfile", url, "replace"); err != nil {
		return err
	}
	_, _ = p.ipc.Call("set_property", "pause", false)
	return nil
}

// Pause pauses or resumes playback.
func (p *Player) Pause(paused bool) error {
	_, err := p.ipc.Call("set_property", "pause", paused)
	return err
}

// Seek seeks to an absolute position in seconds.
func (p *Player) Seek(seconds float64) error {
	if seconds < 0 {
		seconds = 0
	}
	_, err := p.ipc.Call("seek", seconds, "absolute")
	return err
}

// SeekRelative seeks by a relative number of seconds.
func (p *Player) SeekRelative(delta float64) error {
	_, err := p.ipc.Call("seek", delta, "relative")
	return err
}

// Stop stops playback but keeps the mpv process alive.
func (p *Player) Stop() error {
	_, err := p.ipc.Call("stop")
	return err
}

// SetVolume sets the mpv volume (0-100).
func (p *Player) SetVolume(volume int) error {
	_, err := p.ipc.Call("set_property", "volume", clampVolume(volume))
	return err
}

// GetVolume returns the current mpv volume.
func (p *Player) GetVolume() (int, error) {
	v, err := p.ipc.GetFloat("volume")
	return int(v), err
}

// Status reads the current playback state. Properties that are unavailable
// while mpv is idle (for example time-pos after EOF) are reported as zero.
func (p *Player) Status() (Status, error) {
	var st Status
	if v, err := p.ipc.GetFloat("time-pos"); err == nil {
		st.Position = v
	} else if !isUnavailable(err) {
		return st, err
	}
	if v, err := p.ipc.GetFloat("duration"); err == nil {
		st.Duration = v
	} else if !isUnavailable(err) {
		return st, err
	}
	if v, err := p.ipc.GetBool("pause"); err == nil {
		st.Paused = v
	} else if !isUnavailable(err) {
		return st, err
	}
	if v, err := p.ipc.GetBool("idle-active"); err == nil {
		st.Idle = v
	} else if !isUnavailable(err) {
		return st, err
	}
	// eof-reached and media-title are optional and may not exist.
	st.Eof, _ = p.ipc.GetBool("eof-reached")
	if v, err := p.ipc.GetFloat("volume"); err == nil {
		st.Volume = v
	}
	st.Title, _ = p.ipc.GetString("media-title")
	return st, nil
}

func isUnavailable(err error) bool {
	return err != nil && strings.Contains(err.Error(), "property unavailable")
}

// Close quits mpv and removes the IPC socket.
func (p *Player) Close() error {
	if p == nil {
		return nil
	}
	if p.Alive() {
		if p.ipc != nil {
			_, _ = p.ipc.Call("quit")
		}
		select {
		case <-p.waitCh:
		case <-time.After(2 * time.Second):
			if p.cmd != nil && p.cmd.Process != nil {
				_ = p.cmd.Process.Kill()
			}
			<-p.waitCh
		}
	}
	if p.ipc != nil {
		_ = p.ipc.Close()
	}
	_ = os.Remove(p.sock)
	return nil
}

func clampVolume(v int) int {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

// ipcClient multiplexes commands over one mpv IPC connection.
type ipcClient struct {
	conn   net.Conn
	reader *bufio.Reader
	mu     sync.Mutex
	id     int
}

func dial(sock string) (*ipcClient, error) {
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err != nil {
		return nil, err
	}
	return &ipcClient{conn: conn, reader: bufio.NewReaderSize(conn, 1<<20)}, nil
}

func (c *ipcClient) Close() error { return c.conn.Close() }

func (c *ipcClient) Call(args ...any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	_ = c.conn.SetDeadline(time.Now().Add(ipcTimeout))
	defer func() { _ = c.conn.SetDeadline(time.Time{}) }()

	c.id++
	id := c.id
	req := map[string]any{"command": args, "request_id": id}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	data = append(data, '\n')
	if _, err := c.conn.Write(data); err != nil {
		return nil, err
	}

	for {
		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			return nil, err
		}
		var resp struct {
			Error     string          `json:"error"`
			Data      json.RawMessage `json:"data"`
			RequestID int             `json:"request_id"`
			Event     string          `json:"event"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			continue
		}
		if resp.Event != "" || resp.RequestID != id {
			continue
		}
		if resp.Error != "" && resp.Error != "success" {
			return nil, fmt.Errorf("mpv: %s", resp.Error)
		}
		return resp.Data, nil
	}
}

func (c *ipcClient) GetFloat(name string) (float64, error) {
	data, err := c.Call("get_property", name)
	if err != nil {
		return 0, err
	}
	if len(data) == 0 || string(data) == "null" {
		return 0, nil
	}
	var v float64
	if err := json.Unmarshal(data, &v); err != nil {
		return 0, nil
	}
	return v, nil
}

func (c *ipcClient) GetBool(name string) (bool, error) {
	data, err := c.Call("get_property", name)
	if err != nil {
		return false, err
	}
	if len(data) == 0 || string(data) == "null" {
		return false, nil
	}
	var v bool
	if err := json.Unmarshal(data, &v); err != nil {
		return false, nil
	}
	return v, nil
}

func (c *ipcClient) GetString(name string) (string, error) {
	data, err := c.Call("get_property", name)
	if err != nil {
		return "", err
	}
	if len(data) == 0 || string(data) == "null" {
		return "", nil
	}
	var v string
	if err := json.Unmarshal(data, &v); err != nil {
		return "", nil
	}
	return v, nil
}

// tailBuffer keeps the last max bytes written to it for error reporting.
type tailBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf.Write(p)
	if b.buf.Len() > b.max {
		trimmed := b.buf.Bytes()[b.buf.Len()-b.max:]
		b.buf.Reset()
		b.buf.Write(trimmed)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
