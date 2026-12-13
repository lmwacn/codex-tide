//go:build (darwin && cgo) || windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"

	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type menuEntry struct {
	Symbol    string      `json:"symbol,omitempty"`
	Title     string      `json:"title,omitempty"`
	Tooltip   string      `json:"tooltip,omitempty"`
	Action    string      `json:"action,omitempty"`
	Separator bool        `json:"separator,omitempty"`
	Checked   bool        `json:"checked,omitempty"`
	Children  []menuEntry `json:"children,omitempty"`
}

type menuModel struct {
	Remaining *int        `json:"remaining,omitempty"`
	Title     string      `json:"title"`
	Items     []menuEntry `json:"items"`
	Panel     panelModel  `json:"panel"`
}

type menuController struct {
	monitor      monitorSettings
	monitorErr   error
	resetting    bool
	preferences  preferences
	inspecting   bool
	inspectAgain bool
	notice       string
	noticeTimer  *time.Timer

	store    accountStore
	quota    quotaClient
	services menuServices

	mu           sync.Mutex
	profiles     []profile
	results      map[string]quotaResult
	showBalance  bool
	refreshing   bool
	pendingAll   bool
	generation   uint64
	refreshError error
	mutating     bool
	loginCancel  context.CancelFunc
	loginDone    chan struct{}
	loginURL     string
	loginTarget  string
}

var controller *menuController

func init() { runtime.LockOSThread() }

func expandPath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, path[2:])
	}
	return filepath.Abs(path)
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		displayMessage("Tide 启动失败", err.Error())
		os.Exit(1)
	}
}

func run() error {
	authPath := "~/.codex/auth.json"
	if home := os.Getenv("CODEX_HOME"); home != "" {
		authPath = filepath.Join(home, "auth.json")
	}
	canonical := flag.String("auth-file", authPath, "Codex 登录文件")
	root := flag.String("account-store", "~/.hua-quota", "多账号凭据和额度历史目录")
	base := flag.String("base-url", "https://chatgpt.com", "额度接口地址")
	interval := flag.Duration("interval", 60*time.Second, "主账号刷新间隔，如 60s")
	project := flag.String("project-dir", sourceProject(), "趋势面板和项目同步服务所在的项目目录")
	watch := flag.Bool("sync-local-projects", false, "退出桌面客户端后同步本地项目")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("菜单栏不接受位置参数")
	}
	address, err := url.Parse(*base)
	if err != nil || address.User != nil || address.Host == "" || (address.Scheme != "https" &&
		(address.Scheme != "http" || (address.Hostname() != "127.0.0.1" && address.Hostname() != "::1" && address.Hostname() != "localhost"))) {
		return errors.New("额度接口地址须为 HTTPS 或本机 HTTP")
	}
	canonicalPath, err := expandPath(*canonical)
	if err != nil {
		return err
	}
	storePath, err := expandPath(*root)
	if err != nil {
		return err
	}
	store := accountStore{root: storePath, canonical: canonicalPath}
	if err := protectDirectory(store.root); err != nil {
		return err
	}
	if ok, err := acquireInstance(); err != nil || !ok {
		return err
	}
	history := quotaDatabase(filepath.Join(storePath, "usage-history.sqlite3"))
	if err := history.initialize(); err != nil {
		return err
	}
	controller = &menuController{
		services: menuServices{project: *project, auth: canonicalPath, store: storePath, base: *base, watch: *watch},
		store:    store, results: make(map[string]quotaResult), showBalance: showBalance(),
		quota: quotaClient{base: strings.TrimRight(*base, "/"), cache: history, http: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		}},
	}
	if *project != "" {
		controller.services.project, err = expandPath(*project)
		if err != nil {
			return err
		}
	}
	if *watch {
		if _, err := controller.services.request("ready"); err != nil {
			return err
		}
	}
	controller.loadMonitor()
	if controller.monitorErr != nil {
		return controller.monitorErr
	}
	controller.services.shared = controller.sharedQuota
	if err := store.bootstrap(); err != nil {
		displayMessage("无法添加当前账号", err.Error())
	}
	go controller.watchLogin()
	go controller.poll(max(60*time.Second, *interval))
	runNative()
	return nil
}

func (c *menuController) poll(interval time.Duration) {
	c.mu.Lock()
	c.renderLocked()
	c.mu.Unlock()
	c.refresh(true)
	regular := time.NewTicker(interval)
	defer regular.Stop()
	all := time.NewTicker(max(5*time.Minute, interval))
	defer all.Stop()
	for {
		select {
		case <-regular.C:
			c.refresh(false)
		case <-all.C:
			c.refresh(true)
		}
	}
}

func (c *menuController) refresh(all bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refreshing || c.mutating || c.resetting {
		c.pendingAll = c.pendingAll || all
		return
	}
	c.refreshing = true
	c.renderLocked()
	generation := c.generation
	go c.fetch(all || c.monitor.Reset.Enabled, generation, c.monitor.Source)
}

func (c *menuController) fetch(all bool, generation uint64, source string) {
	local, err := c.store.profiles(true)
	results := make(map[string]quotaResult)
	var remote []profile
	var remoteErr error
	var remoteResults map[string]quotaResult
	var shared sync.WaitGroup
	if source == "magpie" {
		shared.Add(1)
		go func() {
			defer shared.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			remote, remoteResults, remoteErr = fetchMagpie(ctx)
			if remoteErr != nil {
				var cacheErr error
				remote, remoteResults, cacheErr = c.loadSnapshot()
				remoteErr = errors.Join(remoteErr, cacheErr)
				return
			}
			for _, p := range remote {
				r := remoteResults[p.Name]
				if r.Usage != nil && !r.Cached && r.Err == nil {
					if e := c.quota.cache.record(p.ID, r); e != nil {
						r.Err = e
						remoteResults[p.Name] = r
					}
				}
			}
		}()
	}
	if err == nil {
		c.mu.Lock()
		pin := c.monitor.Pin
		initial := len(c.profiles) == 0
		c.mu.Unlock()
		if initial {
			c.showRecentProfiles(local, generation)
		}
		target := selectedProfile(local)
		if containsProfile(local, pin) {
			target = pin
		}
		var group sync.WaitGroup
		var resultLock sync.Mutex
		slots := make(chan struct{}, 3)
		for _, item := range local {
			if !all && item.Name != target {
				continue
			}
			slots <- struct{}{}
			group.Add(1)
			go func() {
				defer group.Done()
				defer func() { <-slots }()
				result := c.quota.fetch(context.Background(), item, item.Path)
				resultLock.Lock()
				results[item.Name] = result
				resultLock.Unlock()
			}()
		}
		group.Wait()
	}
	shared.Wait()
	for _, p := range remote {
		if !containsProfile(local, p.Name) {
			results[p.Name] = remoteResults[p.Name]
		}
	}
	c.mu.Lock()
	if generation == c.generation && err == nil {
		c.profiles = combineProfiles(local, remote, c.monitor.Pin)
		for name, result := range results {
			c.results[name] = result
		}
		for name := range c.results {
			if !containsProfile(c.profiles, name) {
				delete(c.results, name)
			}
		}
	}
	current := generation == c.generation
	if current {
		c.refreshError = errors.Join(err, remoteErr)
		if c.refreshError == nil {
			c.refreshError = c.saveSnapshotLocked()
		}
	}
	c.refreshing = false
	again := c.pendingAll
	c.pendingAll = false
	c.renderLocked()
	c.mu.Unlock()
	if current && err == nil {
		c.autoReset(local, results)
	}
	if again {
		c.refresh(true)
	}
}

func (c *menuController) showRecentProfiles(profiles []profile, generation uint64) {
	c.mu.Lock()
	var missing []profile
	for _, item := range profiles {
		if _, exists := c.results[item.Name]; !exists {
			missing = append(missing, item)
		}
	}
	c.mu.Unlock()
	recent := make(map[string]quotaResult)
	now := time.Now()
	for _, item := range missing {
		if item.Err != nil {
			continue
		}
		key := item.ID
		if key == "" {
			key = item.Name
		}
		usage, at, err := c.quota.cache.recent(key, now)
		if err == nil && usage != nil {
			recent[item.Name] = quotaResult{Usage: usage, Windows: quotaWindows(usage), Observed: at, Cached: true}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation == c.generation {
		c.profiles = combineProfiles(profiles, nil, c.monitor.Pin)
		for name, result := range recent {
			c.results[name] = result
		}
		c.renderLocked()
	}
}

func selectedProfile(profiles []profile) string {
	for _, item := range profiles {
		if item.Selected {
			return item.Name
		}
	}
	if len(profiles) > 0 {
		return profiles[0].Name
	}
	return ""
}

func containsProfile(profiles []profile, name string) bool {
	for _, item := range profiles {
		if item.Name == name {
			return true
		}
	}
	return false
}

func line(title string) menuEntry { return menuEntry{Title: title} }

func action(title, name string) menuEntry { return menuEntry{Title: title, Action: name} }

func divider() menuEntry { return menuEntry{Separator: true} }

func balanceText(value float64) string {
	sign := ""
	if value < 0 {
		sign = "-"
		value = -value
	}
	formatted := fmt.Sprintf("%.2f", math.Round(value*100)/100)
	whole, fraction, _ := strings.Cut(formatted, ".")
	for at := len(whole) - 3; at > 0; at -= 3 {
		whole = whole[:at] + "," + whole[at:]
	}
	return sign + whole + "." + fraction
}

func windowText(window quotaWindow) string {
	if window.Used == nil {
		return window.Label + "：暂无"
	}
	used := int(math.Round(math.Max(0, math.Min(100, *window.Used))))
	text := fmt.Sprintf("%s：剩余 %d%%", window.Label, 100-used)
	if window.Reset != nil {
		text += " · " + time.Unix(int64(*window.Reset), 0).Format("01-02 15:04") + " 重置"
	}
	return text
}

func remainingPercent(result quotaResult) *int {
	summary := statusWindow(result.Windows, time.Now())
	if summary == nil || summary.Fraction == nil {
		return nil
	}
	percent := int(math.Round(*summary.Fraction * 100))
	return &percent
}

func statusText(result quotaResult, showBalance bool) string {
	title := "—"
	if summary := statusWindow(result.Windows, time.Now()); summary != nil && summary.Fraction != nil {
		title = summary.Remaining
	}
	balance := numeric(mapAt(result.Usage, "credits")["balance"])
	if showBalance && balance != nil && *balance > 0 {
		title += " · " + balanceText(*balance) + " 点（$" + balanceText(*balance/25) + "）"
	}
	if result.Cached {
		title += "*"
	}
	return title
}

func accountDetails(result quotaResult) []menuEntry {
	var items []menuEntry
	if plan := textAt(result.Usage, "plan_type"); plan != "" {
		items = append(items, line("套餐："+strings.ToUpper(plan)))
	}
	for _, window := range result.Windows {
		items = append(items, line(windowText(window)))
	}
	return append(items, accountSupplement(result)...)
}

func accountSupplement(result quotaResult) []menuEntry {
	var items []menuEntry
	if balance := numeric(mapAt(result.Usage, "credits")["balance"]); balance != nil {
		items = append(items, line("点数："+balanceText(*balance)+" 点（$"+balanceText(*balance/25)+"）"))
	}
	var expiry []string
	for _, value := range listAt(result.Reset, "credits") {
		credit, _ := value.(map[string]any)
		if at := textAt(credit, "expires_at"); at != "" {
			expiry = append(expiry, at)
		}
	}
	sort.Strings(expiry)
	var credits []menuEntry
	for _, at := range expiry {
		if date, err := time.Parse(time.RFC3339Nano, at); err == nil {
			at = date.Local().Format("2006-01-02 15:04")
		}
		credits = append(credits, line(at))
	}
	count := numeric(mapAt(result.Usage, "rate_limit_reset_credits")["available_count"])
	creditTitle := "重置卡"
	if count != nil {
		creditTitle = fmt.Sprintf("重置卡：%.0f 张", *count)
	} else if result.Reset != nil {
		creditTitle = fmt.Sprintf("重置卡：%d 张", len(listAt(result.Reset, "credits")))
	}
	if len(credits) == 0 {
		placeholder := "暂无可用重置卡"
		if result.Reset == nil {
			placeholder = "暂时无法获取到期时间"
		}
		credits = append(credits, line(placeholder))
	}
	items = append(items, menuEntry{Title: creditTitle, Children: credits})
	if result.Err != nil {
		title := "查询失败"
		if errors.Is(result.Err, errLoginExpired) {
			title = "需要重新授权"
		}
		items = append(items, menuEntry{Title: title, Tooltip: result.Err.Error()})
	} else if result.Usage == nil {
		items = append(items, line("额度待刷新"))
	}
	if result.Usage != nil {
		label := "更新"
		if result.Cached {
			label = "缓存"
		}
		items = append(items, line(label+"："+result.Observed.Local().Format("15:04:05")))
	}
	return items
}

func accountActions(item profile, main string) []menuEntry {
	var actions []menuEntry
	if item.Name == main {
		actions = append(actions, line("顶栏主账号"))
	} else {
		actions = append(actions, action("设为顶栏主账号", "select:"+item.Name))
	}
	if item.Active {
		actions = append(actions, line("ChatGPT 当前账号"))
	}
	return append(actions, action("打开账号 JSON 所在位置", "reveal:"+item.Name),
		action("重新授权…", "reauthorize:"+item.Name), action("重命名账号…", "rename:"+item.Name),
		action("删除账号…", "delete:"+item.Name))
}

func (c *menuController) renderLocked() {
	model := menuModel{Title: "—"}
	main := selectedProfile(c.profiles)
	var accounts []menuEntry
	for _, item := range c.profiles {
		result := c.results[item.Name]
		title := item.Label
		if item.Active {
			title = "✓ " + title
		}
		if result.Usage != nil {
			title += " · " + statusText(result, false)
		}
		details := accountDetails(result)
		if item.Name == main {
			model.Title = statusText(result, c.showBalance)
			model.Remaining = remainingPercent(result)
			model.Items = append([]menuEntry{line("顶栏主账号：" + item.Label)}, details...)
		}
		details = append(details, divider())
		details = append(details, c.monitorActions(item, main, result)...)
		accounts = append(accounts, menuEntry{Title: title, Children: details})
	}
	if c.refreshError != nil {
		model.Items = append(model.Items, line(c.refreshError.Error()))
	}
	if c.mutating {
		model.Items = append(model.Items, line("正在更新账号…"))
	}
	management := []menuEntry{action("添加当前账号…", "add-current"), action("从 auth.json 导入…", "import")}
	if c.loginCancel == nil {
		management = append(management, action("一键同步当前账号与额度", "sync-accounts"), action("网页登录添加账号…", "login"),
			action("网页登录生成临时 JSON…", "temporary-login"))
	} else {
		if c.loginURL != "" {
			management = append(management, action("打开或复制授权链接…", "reopen-login"))
		}
		management = append(management, action("取消网页授权", "cancel-login"))
	}
	balance := menuEntry{Title: "菜单栏显示点数", Action: "balance", Checked: c.showBalance}
	if c.monitor.Source == "magpie" {
		if c.loginCancel == nil {
			management = append(management, action("添加到喜鹊…", "magpie-add"))
		}
		management = append(management, action("打开喜鹊", "open-magpie"))
	}
	accounts = append(accounts, divider())
	accounts = append(accounts, management...)
	model.Items = append(model.Items, divider(), menuEntry{Title: "账号监控", Children: accounts},
		action("刷新所有账号", "refresh"))
	settings := []menuEntry{

		{Title: "额度趋势", Action: "dashboard", Symbol: "chart.xyaxis.line"},
		{Title: "同步本地项目…", Action: "sync", Symbol: "arrow.triangle.2.circlepath"},
		divider(), balance, divider(), action("退出 Tide", "quit"),
	}
	model.Items = append(model.Items, settings...)
	model.Panel = c.panelModelLocked(main, management, settings)
	encoded, err := json.Marshal(model)
	if err == nil {
		updateNative(string(encoded))
	}
}

func (c *menuController) change(work func() error) {
	c.mu.Lock()
	if c.mutating || c.loginCancel != nil || c.resetting {
		c.mu.Unlock()
		displayMessage("账号操作进行中", "请等待当前操作完成。")
		return
	}
	c.mutating = true
	c.generation++
	c.renderLocked()
	c.mu.Unlock()
	go func() {
		err := work()
		c.mu.Lock()
		c.mutating = false
		c.renderLocked()
		c.mu.Unlock()
		if err != nil {
			displayMessage("账号操作未完成", err.Error())
		}
		c.refresh(true)
	}()
}

func (c *menuController) addFromFile(path string) {
	data, err := readRegular(path)
	if err != nil {
		displayMessage("无法导入账号", err.Error())
		return
	}
	auth, err := decodeCredentials(data)
	if err != nil {
		displayMessage("无法导入账号", err.Error())
		return
	}
	initial := auth.Email
	if initial == "" {
		initial = "Codex 账号"
	}
	if label := ask("账号显示名称", initial); label != "" {
		c.change(func() error { return c.add(label, data) })
	}
}

func (c *menuController) add(label string, data []byte) error {
	auth, err := decodeCredentials(data)
	if err != nil {
		return err
	}
	initial := suggestAlias(auth.Email)
	profiles, err := c.store.profiles(false)
	if err != nil {
		return err
	}
	alias := initial
	for i := 2; containsProfile(profiles, alias); i++ {
		alias = fmt.Sprintf("%s-%d", initial, i)
	}
	return c.store.add(alias, label, data)
}

func (c *menuController) startMagpieLogin() {
	c.mu.Lock()
	if c.loginCancel != nil || c.mutating || c.resetting || c.monitor.Source != "magpie" {
		c.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.loginDone, c.loginCancel = done, cancel
	c.renderLocked()
	c.mu.Unlock()
	go func() {
		defer cancel()
		err := syncMagpie(ctx)
		c.mu.Lock()
		c.loginCancel, c.loginDone = nil, nil
		close(done)
		c.renderLocked()
		c.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			displayMessage("喜鹊授权未完成", err.Error())
			return
		}
		c.feedback("已授权，正在同步喜鹊账号…")
		c.refresh(true)
	}()
}

func (c *menuController) startLogin(label, target string, temporary bool) {
	c.mu.Lock()
	if c.loginCancel != nil || c.mutating || c.resetting {
		c.mu.Unlock()
		displayMessage("账号操作进行中", "请等待当前操作完成。")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	c.loginCancel = cancel
	c.loginDone = done
	c.loginTarget = target
	c.renderLocked()
	c.mu.Unlock()
	go func() {
		defer close(done)
		defer cancel()
		data, err := webLogin(ctx, func(address string) {
			c.mu.Lock()
			c.loginURL = address
			c.renderLocked()
			c.mu.Unlock()
			showAuthorizationURL(address)
		})
		c.mu.Lock()
		c.loginCancel = nil
		c.loginDone = nil
		c.loginTarget = ""
		c.loginURL = ""
		c.renderLocked()
		c.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				displayMessage("网页授权未完成", err.Error())
			}
			return
		}
		if temporary {
			dir, err := os.MkdirTemp("", "hua-quota-auth-")
			if err == nil {
				path := filepath.Join(dir, "auth.json")
				err = writePrivate(path, data)
				if err == nil {
					showFile(path)
				} else {
					os.RemoveAll(dir)
				}
			}
			if err != nil {
				displayMessage("无法保存临时 JSON", err.Error())
			}
			return
		}
		c.change(func() error {
			if target != "" {
				return c.store.change(target, "reauthorize", "", data)
			}
			return c.add(label, data)
		})
	}()
}

func (c *menuController) feedback(message string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.noticeTimer != nil {
		c.noticeTimer.Stop()
	}
	c.notice = message
	c.renderLocked()
	var timer *time.Timer
	timer = time.AfterFunc(4*time.Second, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.noticeTimer == timer {
			c.notice = ""
			c.noticeTimer = nil
			c.renderLocked()
		}
	})
	c.noticeTimer = timer
}

func (c *menuController) checkForUpdate(version string) {
	c.feedback("正在检查更新…")
	message, err := checkRelease(version)
	if err != nil {
		c.feedback("检查更新失败：" + err.Error())
		return
	}
	c.feedback(message)
}

func (c *menuController) inspectSettings() {
	c.mu.Lock()
	if c.inspecting {
		c.inspectAgain = true
		c.mu.Unlock()
		return
	}
	c.inspecting = true
	for {

		c.mu.Unlock()
		prefs := inspectPreferences()
		c.mu.Lock()
		if c.inspectAgain {
			c.inspectAgain = false
			continue
		}
		c.preferences = prefs
		c.inspecting = false
		c.renderLocked()
		c.mu.Unlock()
		return
	}
}

func handleMenuAction(value string) {
	if nativeAction(value) {
		return
	}
	c := controller
	if c == nil {
		return
	}
	operation, name, _ := strings.Cut(value, ":")
	if c.monitorAction(operation, name) || c.resetAction(operation, name) {
		return
	}
	if operation == "check-release" {
		go c.checkForUpdate(name)
		return
	}
	c.mu.Lock()
	var item profile
	for _, candidate := range c.profiles {
		if candidate.Name == name {
			item = candidate
			break
		}
	}
	c.mu.Unlock()
	if name != "" && item.Name == "" {
		return
	}
	switch operation {
	case "inspect-settings":
		go c.inspectSettings()
	case "startup-on", "startup-off":
		go func() {
			if err := setStartup(operation == "startup-on"); err != nil {
				displayMessage("登录启动设置失败", err.Error())
			}
			c.inspectSettings()
		}()
	case "quit":
		c.mu.Lock()
		c.quitLocked()
		c.mu.Unlock()
	case "dashboard", "sync":
		go func() {
			reply, err := c.services.request(operation)
			if err == nil && operation == "dashboard" {
				err = openURL(reply.URL)
			}
			if err != nil {
				displayMessage("操作未完成", err.Error())
			} else if operation == "sync" {
				message := "没有需要更新的本地项目。"
				if reply.Changed {
					message = "已同步本地项目。"
				}
				displayMessage("本地项目同步", message)
			}
		}()
	case "refresh":
		c.refresh(true)
	case "balance":
		c.mu.Lock()
		c.showBalance = !c.showBalance
		saveBalance(c.showBalance)
		c.renderLocked()
		c.mu.Unlock()
	case "sync-accounts":
		c.change(func() error {
			rows, err := c.store.profiles(true)
			if err != nil {
				return err
			}
			for _, p := range rows {
				if p.Active {
					c.feedback("当前账号已在列表，正在刷新额度")
					return nil
				}
			}
			raw, err := readRegular(c.store.canonical)
			if errors.Is(err, os.ErrNotExist) {
				c.feedback("未找到本地登录，正在刷新已有账号")
				return nil
			}
			if err != nil {
				return err
			}
			auth, err := decodeCredentials(raw)
			if err != nil {
				return err
			}
			label := auth.Email
			if label == "" {
				label = "Codex 账号"
			}
			if err := c.add(label, raw); err != nil {
				return err
			}
			c.feedback("已添加当前账号，正在刷新额度")
			return nil
		})
	case "add-current":
		c.addFromFile(c.store.canonical)
	case "import":
		if path := chooseAuthFile(); path != "" {
			c.addFromFile(path)
		}
	case "switch-login":
		c.switchLogin(item)
	case "note", "clear-note":
		c.mu.Lock()
		previous := c.monitor.note(item)
		c.mu.Unlock()
		var note string
		if operation == "note" {
			note = strings.TrimSpace(ask("「"+item.Label+"」的 Tide 备注", previous))
			if note == "" {
				return
			}
		} else if !confirm("清除「"+item.Label+"」的备注？", previous) {
			return
		}
		c.mu.Lock()
		err := c.saveNoteLocked(item, note)
		if err == nil {
			c.renderLocked()
		}
		c.mu.Unlock()
		if err != nil {
			displayMessage("备注未保存", err.Error())
		}
	case "rename":
		if label := ask("账号显示名称", item.Label); label != "" {
			c.change(func() error { return c.store.change(name, "rename", label, nil) })
		}
	case "delete":
		if confirm("删除「"+item.Label+"」？", "将移除保存的登录凭据，历史额度会保留。") {
			c.change(func() error { return c.store.change(name, "delete", "", nil) })
		}
	case "magpie-add":
		if confirm("添加到喜鹊？", "在浏览器授权一次即可。喜鹊管理账号，Tide 自动同步额度。") {
			c.startMagpieLogin()
		}
	case "reveal":
		showFile(item.Path)
	case "reauthorize":
		c.startLogin("", name, false)
	case "login":
		if label := ask("新账号显示名称", ""); label != "" {
			c.startLogin(label, "", false)
		}
	case "temporary-login":
		c.startLogin("", "", true)
	case "reopen-login":
		c.mu.Lock()
		address := c.loginURL
		if name != "" && name != c.loginTarget {
			address = ""
		}
		c.mu.Unlock()
		if address != "" {
			showAuthorizationURL(address)
		}
	case "cancel-login":
		c.mu.Lock()
		if c.loginCancel != nil {
			c.loginCancel()
		}
		c.mu.Unlock()
	}
}

func (c *menuController) quitLocked() {
	done := c.loginDone
	if c.loginCancel != nil {
		c.loginCancel()
	}
	go func() {
		if done != nil {
			<-done
		}
		detachStartup()
		quitNative()
	}()
}
