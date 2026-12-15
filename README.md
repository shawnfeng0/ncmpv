# ncmpv

`ncmpv` 是一个轻量、稳定的 Linux 终端网易云音乐播放器，采用 **常驻后台守护进程（Daemon）+ 终端交互界面（TUI）** 分离架构，底层由 **mpv** 播放，并原生支持 **MPRIS D-Bus** 桌面媒体控制。

---

## 核心特性

- **界面与播放分离**：播放器常驻后台 `daemon`，退出或关闭终端后音乐继续播放；再次打开 `ncmpv` 自动接管当前队列与进度。
- **高稳定性**：Daemon 对每个请求独立捕获 panic；mpv 进程通过 Linux `Pdeathsig` 与守护进程绑定，退出不留孤儿进程；mpv 异常崩溃时自动重建；队列和播放偏好持久化到 `state.json`。
- **现代终端界面**：基于 `bubbletea` + `lipgloss` 构建的中性灰蓝风格 TUI，支持键盘与鼠标双操作、实时歌词逐行高亮与红心状态显示。
- **桌面多媒体集成**：原生注册 `org.mpris.MediaPlayer2.ncmpv` D-Bus 服务，完美对接 KDE Plasma 媒体小部件、GNOME 媒体控制、`playerctl` 及系统多媒体按键（播放/暂停/切歌/进度/音量/循环/随机）。
- **核心听歌功能齐全**：二维码扫码登录、我的歌单（含删除自建歌单二次确认）、每日推荐、私人 FM、官方排行榜、歌曲搜索、打开歌单/专辑链接、播放队列管理、红心喜欢/取消喜欢。

---

## 环境要求

- Linux（使用 Unix Socket、`Pdeathsig`、D-Bus MPRIS）
- [mpv](https://mpv.io/)（音频播放后端）
- 从源码编译需要 Go 1.26+

```sh
# Arch / Manjaro
sudo pacman -S mpv

# Debian / Ubuntu
sudo apt install mpv

# Fedora
sudo dnf install mpv
```

---

## 安装

### 方式一：下载预编译二进制（推荐）

从 [Releases](https://github.com/shawnfeng0/ncmpv/releases) 页面下载对应架构（`linux-amd64` 或 `linux-arm64`）的压缩包：

```sh
tar -xzf ncmpv-v*-linux-amd64.tar.gz
install -Dm755 ncmpv-*/ncmpv ~/.local/bin/ncmpv
```

### 方式二：从源码编译安装

```sh
git clone https://github.com/shawnfeng0/ncmpv.git
cd ncmpv

make build
make install   # 默认安装到 ~/.local/bin/ncmpv
```

---

## 快速开始

在终端直接运行：

```sh
ncmpv
```

首次使用按 **`L`**（或点击右上角“未登录 · L 登录”）显示二维码，用网易云音乐 App 扫码即可登录。

其他辅助命令：

```sh
ncmpv login [--force]          # 扫码登录（也支持 --cookie "MUSIC_U=..." 或 --cookie - 从标准输入导入）
ncmpv logout                   # 退出登录并清除本地 cookie
ncmpv shutdown                 # 停止后台播放守护进程
ncmpv version                  # 查看版本
```

---

## 快捷键

| 按键 | 功能 |
| --- | --- |
| `Tab` / `Shift+Tab` | 切换标签页（我的歌单 · 每日推荐 · 私人FM · 排行榜 · 队列 · 歌词 · 帮助） |
| `↑` / `↓` 或 `j` / `k` | 上下移动（`g`/`G` 跳顶/底，`PgUp`/`PgDn` 翻页） |
| `Enter` | 打开歌单/榜单；播放选中歌曲；在队列中跳转 |
| `空格` | 暂停 / 继续 |
| `n` / `p` 或 `]` / `[` | 下一首 / 上一首 |
| `←` / `→` | 快退 / 快进 5 秒 |
| `+` / `-` | 音量 +5 / -5 |
| `s` | 随机播放开关 |
| `r` | 循环模式切换（关 → 列表循环 → 单曲循环） |
| `a` / `A` | 加入队列末尾 / 插入到下一首 |
| `l` / `f` | 切换喜欢 / 取消喜欢（作用于列表选中曲或当前播放曲） |
| `d` / `Delete` | 删除自建歌单或歌单内歌曲（需 `y` 二次确认）；在队列页移除选中歌曲 |
| `C` | 清空播放队列（需 `y` 二次确认） |
| `/` | 搜索歌曲 |
| `o` | 输入歌单/专辑 ID 或网易云链接并打开 |
| `R` | 刷新当前列表（在私人FM页可换一批推荐） |
| `L` | 扫码登录 / 重新登录 |
| `Esc` | 返回上一层或回到“我的歌单” |
| `?` | 打开 / 关闭快捷键帮助 |
| `q` / `Ctrl+C` | 退出终端界面（后台继续播放） |
| `Q` | 停止播放并关闭后台守护进程后退出 |

---

## 鼠标操作

- **列表**：单击选中，双击打开歌单或开始播放，右键加入队列末尾，滚轮上下滚动。
- **导航**：点击顶部标签切换页面，点击 `←` 标题或鼠标侧键返回，点击右上角登录状态触发登录。
- **播放栏**：点击 `♥`/`♡` 喜欢或取消喜欢当前曲目，点击歌名暂停/继续，点击或拖动进度条跳转，滚轮调节音量，点击 `队列`/`随机`/`循环` 快速切换。
- **歌词页**：点击任意一句歌词直接跳转到对应时间点。

---

## 配置与运行时路径

| 路径 | 说明 |
| --- | --- |
| `~/.config/ncmpv/config.json` | 音质（`exhigh`/`lossless`/`hires` 等）、音量、mpv 路径、Cookie（`0600`） |
| `~/.local/state/ncmpv/state.json` | 播放队列、当前位置、音量、随机/循环状态持久化 |
| `~/.local/state/ncmpv/daemon.log` | 后台守护进程日志（自动按 5MB 轮转） |
| `$XDG_RUNTIME_DIR/ncmpv.sock` | TUI 与 Daemon 的 Unix Socket |

环境变量覆盖（适合调试或指定音频输出）：

```sh
NCMPV_CONFIG_DIR=/path/to/config
NCMPV_STATE_DIR=/path/to/state
NCMPV_SOCKET=/path/to/ncmpv.sock
NCMPV_MPV_AO=pipewire   # 透传给 mpv 的 --ao 参数
```

---

## 鸣谢与许可证

- 网易云音乐协议层使用 [go-musicfox/netease-music](https://github.com/go-musicfox/netease-music)（MIT License）。
- 终端界面基于 [Charmbracelet](https://charm.sh/) 的 `bubbletea`、`bubbles`、`lipgloss` 构建（MIT License）。
- 音频播放后端基于 [mpv](https://mpv.io/)。

本项目依据 [GNU General Public License v3.0](LICENSE) 开源。
