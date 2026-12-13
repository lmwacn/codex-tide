# Tide for Windows

Windows 和 macOS 共享 Go 核心。Windows 版使用原生托盘、悬浮条和内嵌 WebView2 面板，无需安装 Python、Tk 或 uv。

## 安装与升级

1. 在 Windows 10/11 上按系统架构选包。Intel 和 AMD 的 64 位电脑选 `Tide-windows-amd64.zip`，Windows on ARM 选 `Tide-windows-arm64.zip`。可在 [Windows 构建记录](https://github.com/lmwacn/codex-tide/actions/workflows/windows.yml) 下载对应提交的 `Tide-Windows` 构建产物，解压后再选择其中一个 ZIP。
2. 若曾使用旧版 Tide 接管，请先等任务结束，在旧版关闭接管和网关并确认 Codex 可正常使用。然后从托盘退出旧版。将所选 ZIP 完整解压到固定的用户目录，双击 `Tide.exe`。若看不到图标，请展开任务栏的隐藏图标。
3. 左键单击托盘图标或悬浮条打开面板。若提示缺少 WebView2，请安装 [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)。右键托盘仍可使用原生菜单。
4. 按需在「设置」开启「登录时启动」。该选项仅为当前 Windows 用户登记程序路径。移动安装目录前请先关闭此选项，移动后再开启。若以前手动添加过旧版启动项，请停用旧项，避免重复启动。

默认沿用 `%USERPROFILE%\.hua-quota` 中的账号、历史和 `windows-widget.json`。若旧版使用了自定义目录，请继续指定同一目录。源码中的 `启动Windows悬浮条.vbs` 和 `python main.py widget` 仅用于启动项目根目录或 `dist` 中的 `Tide.exe`，优先使用根目录的文件。

## 使用

- **账号来源**　在「设置」选择「Tide 本地」或「喜鹊同步」。本地模式可以添加账号、拖动排序和置顶。网页授权需要 Codex CLI。置顶仅改变展示，不会切换登录。
- **喜鹊**　安装到 `%LOCALAPPDATA%\Programs\magpie` 后，选择喜鹊来源即可同步已有账号。通过「添加账号 → 添加到喜鹊…」授权一次即可。原本地账号不会自动迁移。
- **重置卡**　本地模式可在账号菜单手动使用，也可在「设置」开启自动使用。默认关闭。开启后按到期时间、剩余额度或智能条件实际用卡。同一账号请只在一处开启自动使用，可在「使用记录」核对结果。
- **悬浮条**　关闭「固定当前位置」后可拖动，松手保存位置。隐藏后可右键托盘重新显示。悬浮条覆盖任务栏时不会为系统图标预留位置。
- **本地数据**　「额度趋势」在浏览器打开本机面板。手动「同步本地项目」前请正常退出 Codex 桌面端。

## 可选启动参数

默认每 60 秒刷新主账号。已设置 `CODEX_HOME` 时从该目录读取 `auth.json`。未设置时默认读取用户目录下的 `.codex\auth.json`。以下 PowerShell 示例使用自定义刷新间隔和明确指定的本地路径。

```powershell
.\Tide.exe --interval 2m --auth-file "$HOME\.codex\auth.json" --account-store "$HOME\.hua-quota"
```

登录启动项仅记录可执行文件路径。使用自定义参数时请自行保留带参数的启动方式。账号目录、登录文件和用卡记录请保存在只有本人能访问的目录中，不要上传到 Issue 或日志。
