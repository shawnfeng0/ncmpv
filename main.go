// Package main is the entrypoint for ncmpv, a lightweight Linux terminal
// NetEase Cloud Music player backed by a persistent daemon and mpv.
package main

import (
	"fmt"
	"os"

	"golang.org/x/term"

	"github.com/shawnfeng0/ncmpv/internal/auth"
	"github.com/shawnfeng0/ncmpv/internal/client"
	"github.com/shawnfeng0/ncmpv/internal/config"
	"github.com/shawnfeng0/ncmpv/internal/daemon"
	"github.com/shawnfeng0/ncmpv/internal/tui"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "help", "-h", "--help":
			printHelp()
			return 0
		case "version", "-v", "--version":
			fmt.Printf("ncmpv %s\n", config.Version)
			return 0
		case "daemon":
			cfg, err := config.Load()
			if err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			if err := daemon.Serve(cfg); err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			return 0
		case "login":
			cfg, err := config.Load()
			if err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			if err := auth.Login(cfg, args[1:]); err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			return 0
		case "logout":
			cfg, err := config.Load()
			if err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			if err := auth.Logout(cfg); err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			return 0
		case "shutdown":
			if client.Ping() != nil {
				fmt.Println("daemon 未运行")
				return 0
			}
			if err := client.Call("shutdown", nil, nil); err != nil {
				fmt.Fprintln(os.Stderr, "错误:", err)
				return 1
			}
			fmt.Println("daemon 已停止")
			return 0
		default:
			fmt.Fprintf(os.Stderr, "未知参数 %q\n\n", args[0])
			printHelp()
			return 2
		}
	}

	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "错误: ncmpv 需要在交互式终端中运行（使用 ncmpv --help 查看帮助）")
		return 1
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return 1
	}
	if err := tui.Run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		return 1
	}
	return 0
}

func printHelp() {
	fmt.Printf(`ncmpv %s - 网易云音乐 Linux 终端播放器

用法:
  ncmpv                        打开交互式终端界面（TUI）
  ncmpv login [--force]        扫码登录（支持 --cookie "..."）
  ncmpv logout                 退出登录并清除本地 cookie
  ncmpv shutdown               停止后台播放守护进程
  ncmpv version                显示版本号
`, config.Version)
}
