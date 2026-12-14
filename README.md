# Tide

<img src="assets/tide-icon.png" alt="Tide" width="104">

一个本地优先的 Codex 额度监控工具，提供 Windows 托盘与悬浮条、macOS 菜单栏、多账号管理、Web 趋势面板和命令行查询。

> [!IMPORTANT]
> 本项目是社区工具，与 OpenAI 无隶属或官方合作关系。Codex/ChatGPT 额度查询依赖网页端接口，该接口不是公开 API，可能随时发生变化。

## 账号监控

Tide 监控本机保存的 Codex 账号，展示剩余额度、重置时间、点数和重置卡。添加账号、重新授权、调整顺序和自动用卡都在 Tide 中完成。置顶和拖动排序只影响展示，不会切换 Codex 登录。

> [!IMPORTANT]
> 从旧版升级前，若曾启用 Tide 接管，请先等待任务结束，在旧版关闭接管和网关，确认 Codex 可以正常使用后再退出旧版。新版不再提供本地网关，也不会代替旧版恢复客户端配置。

## 界面预览

macOS 菜单栏。截图使用示例账号和模拟额度。

| 多账号额度 | 深色模式与低额度提醒 |
| --- | --- |
| ![浅色模式：置顶账号的周额度与重置卡倒计时，备用账号的五小时和周额度](docs/images/menubar-accounts.png) | ![深色模式：18% 周额度显示黄色仪表，耗尽的周额度显示红色 0%](docs/images/menubar-dark.png) |

点击「切换登录」后，确认框贴在按钮旁。确认后才会切换。

<img src="docs/images/menubar-switch.png" width="563" alt="个人账号的切换登录按钮右侧显示确认框，包含取消和确认切换选项">

## 运行要求

- Windows 10/11 需 Microsoft Edge WebView2 Runtime 才能打开完整面板。macOS 菜单栏要求 macOS 12 或更高版本。两个桌面端都无需 Python。
- 额度查询默认使用 `~/.codex/auth.json`。设置了 `CODEX_HOME` 时，桌面端使用该目录中的登录文件。使用 Tide 网页授权需要 Codex 命令行程序。
- 单独使用 `main.py` 的命令行功能需要 Python 3.10 或更高版本。

## 快速开始

### Windows 托盘与悬浮条

在 [Windows 构建记录](https://github.com/lmwacn/codex-tide/actions/workflows/windows.yml) 中选择通过检查的构建，下载 `Tide-Windows`。解压后按架构选择 `Tide-windows-amd64.zip`（Intel/AMD x64）或 `Tide-windows-arm64.zip`，完整解压到固定目录，双击 `Tide.exe`。

升级前请退出旧版。账号、历史与悬浮条设置沿用原数据目录。左键打开面板，右键打开原生菜单。安装、迁移、登录启动和悬浮条设置见 [Windows 使用说明](docs/windows.md)。也可以在仓库根目录用 Go 1.23+ 构建两个架构的压缩包，输出位于 `dist/`。

```sh
go run ./scripts/build-windows.go
```

### Go 版 macOS 菜单栏

安装 Go 1.23 或更新版本和 Xcode Command Line Tools 后，在项目目录构建并启动：

```bash
MACOSX_DEPLOYMENT_TARGET=12.0 CGO_ENABLED=1 \
  CGO_CFLAGS="-O2 -g -mmacosx-version-min=12.0" \
  go build -o /tmp/tide ./cmd/hua-quota-monitor
/tmp/tide
```

可通过 `--account-store`、`--auth-file` 或 `--interval 2m` 指定本地数据目录、登录文件或刷新间隔。

## 账号与额度

打开菜单栏或托盘图标查看账号。账号达到 5 个时，可以按名称或套餐搜索。清空搜索后，拖动本地账号卡片上的手柄可以调整顺序。点击图钉将账号置顶。蓝色勾标记当前登录账号。

菜单栏和 Windows 悬浮条优先显示置顶账号的 5 小时剩余额度，含 0%。没有 5 小时数据时显示长周期额度。账号卡片会分别显示 5 小时和本周额度，悬停在重置倒计时上可查看具体时间。有重置卡时，卡片底部显示数量和最近到期时间。

### 添加账号

可以监控已登录的 Codex 账号，或导入自己的登录文件。通过 Tide 网页登录时需安装 Codex CLI。以前从喜鹊同步过来的账号不会继续出现，需要在 Tide 里重新添加。

非当前登录账号的卡片上有「切换登录 ›」。点一下会在按钮旁弹出确认框。确认后替换当前 Codex 登录：桌面端未打开时会打开它；已经打开时保留窗口并重连后台。后台若正在跑任务，会再确认是否中断任务后重启。已开启本地项目同步时，会先退出客户端、同步项目，再重新打开。

### 重置卡

可在账号的「•••」菜单手动使用重置卡。要定期检查，请到「设置 → 重置卡」开启「自动使用重置卡」。**默认关闭。开启后策略适用于所有账号，使用重置卡后无法撤销。** Tide 需要保持运行并成功刷新额度。电脑休眠、网络中断或刷新间隔过长都可能错过使用时间。

| 使用条件 | 触发时机 |
| --- | --- |
| 即将到期 | 距到期不超过指定分钟数，默认 120 分钟 |
| 额度不足 | 主额度窗口中最低的剩余百分比不高于阈值，默认 10% |
| 智能 | 满足「额度不足」，或进入到期时间范围且剩余额度低于 50% |

可设置提前 1 至 43200 分钟、剩余阈值 0% 至 100%。「最后 30 分钟强制使用」可在任一模式下忽略上述阈值。自动用卡仍要求账号已有额度消耗。Tide 优先使用最早到期的有效卡，提交前重新核对账号、额度和卡片。缓存数据不会触发用卡。

可开启使用前后通知，在「使用记录」核对最近 10 条记录。结果不确定时请先刷新核实，Tide 不会自动重复提交同一张待核实的卡。

### 趋势面板与本地项目同步

在桌面面板的「设置」页底部选择「额度趋势」。Go 核心在本机回环地址启动临时端口，再次打开时复用，退出 Tide 后关闭。正常退出 Codex 桌面端后，可在「设置」选择「同步本地项目…」。两项功能均内置于桌面应用。

也可以单独启动 Web 面板：

```bash
python3 main.py dashboard
```

独立 Python 面板默认监听 `127.0.0.1:48763`。端口被占用时会自动尝试后续端口。指定端口或禁止自动打开浏览器：

```bash
python3 main.py dashboard --port 49173
python3 main.py dashboard --no-open
```

## 查询 Codex 额度

```bash
python3 main.py codex
python3 main.py codex --json
```

程序默认读取 `~/.codex/auth.json`。也可以指定其他登录文件：

```bash
python3 main.py codex --auth-file /path/to/auth.json
```

输出包括账号实际拥有的额度窗口及重置时间、Codex plan、点数、重置卡数量与到期时间。当接口没有返回主账号的 5 小时窗口时，Web 面板会显示“5 小时·无限额”说明卡片，但不会将其作为采样写入历史。

## 多账号管理

使用 Tide 本地账号时可执行以下操作。

- 添加当前账号。
- 通过 Codex CLI 的浏览器登录流程添加账号。授权链接生成后，可复制到自选浏览器或点击“打开默认浏览器”，不会自动打开浏览器。等待期间再次点击网页授权入口，可重新复制、打开链接或取消授权。取消后清理本次临时凭据，不添加或覆盖账号。
- 在账号子菜单点击“重新授权…”更新失效登录态，使用原账号完成网页登录后自动刷新额度。保留账号名称、主账号设置和历史记录，登录其他账号时拒绝覆盖。
- 从其他 `auth.json` 导入账号。
- 设置菜单栏主账号和修改显示名称。
- 在每个账号的子菜单查看重置卡到期时间。
- 删除监控账号（删除本地保存的凭据和显示名称，保留历史记录。不改变 Codex 当前登录）。

也可以通过命令行管理：

```bash
# 导入当前登录账号，并设为菜单栏主账号
python3 main.py account import personal --display-name "个人 Pro" --current

# 导入另一个登录文件
python3 main.py account import work --auth-file /path/to/auth.json

# 查看、选择和重命名账号
python3 main.py account list
python3 main.py account use work
python3 main.py account rename work "工作账号"

# 更新已存在账号的凭据
python3 main.py account import work --auth-file /path/to/auth.json --replace
```

在 macOS 上使用 `/tmp/tide --sync-local-projects` 可开启本地项目同步。菜单栏会在桌面客户端退出后同步已在本机登录过的账号。也可单独运行 `python3 main.py sync-projects`，或加 `--watch` 持续监听退出。首次以已有本地项目置顶和手动排序的账号为基准，之后任一账号的排序和置顶改动都可以同步。自定义分组也会同步名称、分组顺序、折叠状态，以及组内本机聊天和本地项目的归属与顺序。首次优先采用当前账号已有的分组，否则采用已有分组的账号，之后支持双向改名、移动和删除。分组内的云端聊天、远程主机内容及其他账号私有内容保留在各自账号。如果多个账号在同一次同步前修改了同一项，优先采用退出时仍在使用且修改过该项的账号。各入口共用原本的磁盘目录。新版客户端中，已在本机登录过的菜单栏账号也会同步活动视图的栏目设置、置顶栏目的折叠状态和本机置顶聊天排序。本机置顶成员由客户端的共享数据库管理。云端项目、云端聊天置顶、通知与搜索缓存随账号管理。该功能依赖桌面客户端的本地状态格式，同步前会在账号存储目录中保存最近一次备份。

重新授权客户端当前账号时，也会更新 `~/.codex/auth.json`，避免旧凭据自动同步回来。重新授权其他账号只更新工具保存的凭据。

## 缓存与历史记录

运行数据默认位于 `~/.hua-quota/`：

```text
~/.hua-quota/
├── accounts/                 # 多账号凭据（Unix 目录 0700、文件 0600。Windows 使用目录 ACL）
├── state.json                # 主账号与账号索引
├── monitor.json              # 备注、展示顺序与重置卡偏好
├── reset-history.json        # 本地用卡记录
├── windows-widget.json       # Windows 悬浮条位置、固定状态和外观
└── usage-history.sqlite3     # 额度采样和短期缓存
```

- 每个账号、每个额度窗口分别记录，不会互相混合。
- 每次成功刷新都会留下采样，即使百分比没有变化。
- 失败刷新不会写入历史，也不会延长缓存有效期。
- 缓存有效期为 10 分钟，历史默认保留 30 天。
- SQLite 中不保存 token 或 Cookie。

Web 页面会先展示本地账号 10 分钟内的 SQLite 快照，然后异步替换为实时结果。额度趋势统一在 Web 面板查看。

## OpenAI Admin API 用量与费用

复制环境变量示例并填写组织 Admin API Key：

```bash
cp .env.example .env
```

常用查询：

```bash
python3 main.py api --window 5h
python3 main.py api --window week --group-by model
python3 main.py api --kind costs --window month
python3 main.py api --window 2026-07-01..2026-07-02 --bucket 1h
python3 main.py api --window 5h --group-by model --json
```

`--window` 支持 `5h`、`today`、`week`、`month`、`30d` 或自定义日期范围。日期不带时区时按本机时区解释。

其他 Usage 类型：

```bash
python3 main.py api --kind usage --usage-type images --window week
python3 main.py api --kind usage --usage-type web_searches --window today --group-by model
```

可选类型包括 `completions`、`embeddings`、`moderations`、`images`、`audio_speeches`、`audio_transcriptions`、`vector_stores`、`code_interpreter_sessions`、`file_searches` 和 `web_searches`。

## 高级：探测 ChatGPT 网页接口

如果已经从浏览器导出了 Cookie，可以请求指定的 ChatGPT 网页端接口：

```bash
python3 main.py chatgpt \
  --url "https://chatgpt.com/your-endpoint" \
  --cookie-file ./cookies.txt
```

`cookies.txt` 支持完整 Cookie header 或 Netscape cookie 文件格式。程序会输出原始 JSON，并扫描 `quota`、`limit`、`usage`、`remaining`、`reset` 等疑似额度字段。

## 数据与安全

- Web 服务默认只监听本机回环地址 `127.0.0.1`，不要在不可信网络中改为公开监听地址。
- `auth.json`、`.env`、Cookie 和 `~/.hua-quota/accounts/` 都包含敏感信息，不要提交到 Git、上传日志或发送给他人。
- 网页授权在一次性隔离目录中执行，成功或失败后都会清理。应用不会读取你的账号密码。
- 发现安全问题时，请参阅 [SECURITY.md](SECURITY.md)，不要在公开 Issue 中粘贴凭据。

## 开发

```bash
python3 -m py_compile main.py src/*.py tests/*.py
python3 -m unittest discover -s tests -v
```

两个桌面端的测试与打包命令见 [贡献指南](CONTRIBUTING.md)。

- `cmd/hua-quota-monitor/` 包含桌面端共享的 Go 核心，负责账号、额度、重置卡、趋势面板和项目同步。
- `panel_darwin.m` 实现 macOS 的 AppKit 面板。`tray_windows.go`、`webview_windows.go` 和 `winui/` 实现 Windows 托盘、悬浮条和内嵌面板。
- `main.py` 与 `src/` 保留独立的 Python 命令行工具。

欢迎提交 Issue 和 Pull Request。参与开发前请阅读 [CONTRIBUTING.md](CONTRIBUTING.md)。

## License

[MIT](LICENSE) © 2026 田小檬
