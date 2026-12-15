// Package client talks to the ncmpv daemon over its Unix socket.
package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/daemon"
)

// ErrNotRunning is returned when no daemon answers.
var ErrNotRunning = errors.New("daemon 未运行")

// Ping checks whether the daemon is alive.
func Ping() error {
	_, err := PingVersion()
	return err
}

// PingVersion checks whether the daemon is alive and returns its version string.
func PingVersion() (string, error) {
	conn, err := net.DialTimeout("unix", config.SocketPath(), 500*time.Millisecond)
	if err != nil {
		return "", ErrNotRunning
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(time.Second))
	if err := json.NewEncoder(conn).Encode(daemon.Request{Cmd: "ping"}); err != nil {
		return "", ErrNotRunning
	}
	var resp struct {
		OK   bool `json:"ok"`
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.NewDecoder(conn).Decode(&resp); err != nil || !resp.OK {
		return "", ErrNotRunning
	}
	return resp.Data.Version, nil
}

// Call sends a command to the daemon with the default timeout.
func Call(cmd string, args any, out any) error {
	return CallTimeout(cmd, args, out, 10*time.Second)
}

// CallTimeout sends a command to the daemon with a custom timeout.
func CallTimeout(cmd string, args any, out any, timeout time.Duration) error {
	conn, err := net.DialTimeout("unix", config.SocketPath(), time.Second)
	if err != nil {
		return fmt.Errorf("%w（可运行 ncmpv daemon 启动）", ErrNotRunning)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	req := daemon.Request{Cmd: cmd}
	if args != nil {
		raw, err := json.Marshal(args)
		if err != nil {
			return err
		}
		req.Args = raw
	}
	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return err
	}
	var resp daemon.Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return err
	}
	if !resp.OK {
		if resp.Error == "" {
			resp.Error = "未知错误"
		}
		return errors.New(resp.Error)
	}
	if out == nil || resp.Data == nil {
		return nil
	}
	raw, err := json.Marshal(resp.Data)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

// EnsureDaemon starts the daemon in the background if it is not running,
// or restarts it if an outdated daemon version is holding the socket.
func EnsureDaemon() error {
	if ver, err := PingVersion(); err == nil {
		if ver == config.Version {
			return nil
		}
		_ = CallTimeout("shutdown", nil, nil, 2*time.Second)
		for i := 0; i < 30; i++ {
			time.Sleep(100 * time.Millisecond)
			if Ping() != nil {
				break
			}
		}
	}

	if err := os.MkdirAll(config.StateDir(), 0o700); err != nil {
		return err
	}
	logPath := config.LogPath()
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "daemon", "--foreground")
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Env = os.Environ()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 daemon 失败: %w", err)
	}
	_ = cmd.Process.Release()

	for i := 0; i < 100; i++ {
		time.Sleep(100 * time.Millisecond)
		if Ping() == nil {
			return nil
		}
	}
	tail := logTail(logPath, 8)
	if tail == "" {
		return fmt.Errorf("daemon 启动超时（日志：%s）", logPath)
	}
	return fmt.Errorf("daemon 启动超时：\n%s", tail)
}

func logTail(path string, lines int) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.Join(parts, "\n")
}

// SocketExists reports whether a socket file exists.
func SocketExists() bool {
	_, err := os.Stat(filepath.Clean(config.SocketPath()))
	return err == nil
}
