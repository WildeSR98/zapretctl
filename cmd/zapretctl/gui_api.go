package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"zapretctl/internal/appupdate"
	"zapretctl/internal/autostart"
	"zapretctl/internal/diag"
	"zapretctl/internal/fakes"
	"zapretctl/internal/i18n"
	"zapretctl/internal/probe"
	"zapretctl/internal/selfupdate"
	"zapretctl/internal/settings"
	"zapretctl/internal/setup"
	"zapretctl/internal/sitelist"
	"zapretctl/internal/strategy"
	"zapretctl/internal/update"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

var errNeedAdmin = errors.New("требуются права администратора")

func needAdminError(what string) error {
	return fmt.Errorf("%w: %s", errNeedAdmin, what)
}

type guiApp struct {
	layout      zapret.Layout
	mu          sync.Mutex
	job         *guiJob
	nextJobID   int64
	lastVersion *versionCheckInfo
	lastDiag    []diag.Check
	appUpdate   *appupdate.Status
	restarting  bool // окно уже перезапускается после самообновления
}

type versionCheckInfo struct {
	Local        string `json:"local"`
	Remote       string `json:"remote"`
	Available    bool   `json:"available"`
	ReleasePage  string `json:"releasePage"`
	DownloadPage string `json:"downloadPage"`
	CheckedAt    string `json:"checkedAt"`
}

type guiJob struct {
	mu         sync.Mutex
	ID         int64
	Kind       string
	Title      string
	State      string // running | done | error | cancelled
	Message    string
	Logs       []string
	Done       int
	Total      int
	Err        string
	Result     any
	cancel     context.CancelFunc
	StartedAt  time.Time
	FinishedAt time.Time
}

func (j *guiJob) logf(format string, args ...any) {
	text := strings.ReplaceAll(fmt.Sprintf(format, args...), "\r\n", "\n")
	text = strings.TrimRight(text, "\n")
	if text == "" {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	j.Logs = append(j.Logs, strings.Split(text, "\n")...)
	if len(j.Logs) > 3000 {
		j.Logs = append([]string(nil), j.Logs[len(j.Logs)-3000:]...)
	}
}

func (j *guiJob) setProgress(done, total int) {
	j.mu.Lock()
	j.Done, j.Total = done, total
	j.mu.Unlock()
}

func (j *guiJob) setMessage(s string) {
	j.mu.Lock()
	j.Message = s
	j.mu.Unlock()
}

func (j *guiJob) isRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.State == "running"
}

func (j *guiJob) cancelJob() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.State == "running" && j.cancel != nil {
		j.cancel()
	}
}

func (j *guiJob) finish(err error, res any) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.Result = res
	j.FinishedAt = time.Now()
	switch {
	case err == nil:
		j.State = "done"
	case errors.Is(err, context.Canceled):
		j.State = "cancelled"
		j.Err = "отменено пользователем"
	default:
		j.State = "error"
		j.Err = err.Error()
		j.Logs = append(j.Logs, "ОШИБКА: "+err.Error())
	}
}

func (j *guiJob) snapshot() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()
	logs := make([]string, len(j.Logs))
	copy(logs, j.Logs)
	m := map[string]any{
		"id":        j.ID,
		"kind":      j.Kind,
		"title":     j.Title,
		"state":     j.State,
		"message":   j.Message,
		"logs":      logs,
		"done":      j.Done,
		"total":     j.Total,
		"error":     j.Err,
		"result":    j.Result,
		"startedAt": j.StartedAt.Format("15:04:05"),
	}
	if !j.FinishedAt.IsZero() {
		m["finishedAt"] = j.FinishedAt.Format("15:04:05")
	}
	return m
}

func newGUIApp(layout zapret.Layout) *guiApp {
	return &guiApp{layout: layout}
}

func (a *guiApp) startJob(kind, title string, fn func(ctx context.Context, j *guiJob) (any, error)) (any, error) {
	a.mu.Lock()
	if a.job != nil && a.job.isRunning() {
		running := a.job.Title
		a.mu.Unlock()
		return nil, fmt.Errorf("уже выполняется другая операция: %s", running)
	}
	a.nextJobID++
	ctx, cancel := context.WithCancel(context.Background())
	j := &guiJob{
		ID:        a.nextJobID,
		Kind:      kind,
		Title:     title,
		State:     "running",
		Message:   "Выполняется…",
		cancel:    cancel,
		StartedAt: time.Now(),
	}
	a.job = j
	a.mu.Unlock()

	go func() {
		defer cancel()
		res, err := fn(ctx, j)
		j.finish(err, res)
		notifyJobFinished(j)
	}()
	return map[string]any{"jobId": j.ID}, nil
}

func (a *guiApp) currentJob() *guiJob {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.job
}

// handle — единственная точка входа из JavaScript: zret(method, payloadJSON).
// Всегда возвращает JSON-строку {"ok":true,"data":...} или {"ok":false,...}.
func (a *guiApp) handle(method, payload string) string {
	var req guiReq
	if strings.TrimSpace(payload) != "" {
		if err := json.Unmarshal([]byte(payload), &req); err != nil {
			return errJSON("bad_request", fmt.Errorf("некорректный запрос: %w", err))
		}
	}
	var (
		data any
		err  error
	)
	// До первой настройки доступны только статус, задача, установка и повышение прав.
	if a.setupMode() && !slices.Contains([]string{"status", "job", "dismiss-job", "action", "elevate", "open-url", "set-settings"}, method) {
		return errJSON("", errors.New("дистрибутив ещё не установлен — сначала завершите настройку"))
	}
	switch method {
	case "status":
		data, err = a.status()
	case "strategies":
		data, err = a.strategies()
	case "fakes":
		data, err = fakes.List(a.layout.Bin)
	case "set-fake":
		data, err = a.setFake(req)
	case "dump":
		data, err = a.dump(req.Name)
	case "diagnose":
		checks := diag.Run(a.layout)
		a.mu.Lock()
		a.lastDiag = checks
		a.mu.Unlock()
		data = checks
	case "get-settings":
		data, err = settings.Load(a.layout)
	case "set-settings":
		if req.Settings == nil {
			err = errors.New("нет настроек")
			break
		}
		if a.setupMode() {
			// Дистрибутива и файла настроек ещё нет: запоминаем только язык
			// окна, он сохранится в настройках после установки.
			cfg := *req.Settings
			cfg.Normalize()
			setNativeLang(cfg.Lang)
			data = cfg
			break
		}
		if werr := settings.Save(a.layout, *req.Settings); werr != nil {
			err = werr
			break
		}
		setNativeLang(req.Settings.Lang)
		data, err = settings.Load(a.layout)
	case "auto-history":
		data, err = sitelist.History(a.layout)
	case "auto-remove":
		var removed []string
		if removed, err = sitelist.RemoveAuto(a.layout, req.Host); err == nil {
			data = map[string]any{"removed": removed, "message": strings.Join(removed, "; ")}
		}
	case "log-tail":
		var path, content string
		path, content, err = winws.LatestLog(a.layout)
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		data = map[string]any{"path": path, "content": content}
	case "save-diagnostics":
		data, err = a.saveDiagnostics()
	case "job":
		if j := a.currentJob(); j != nil {
			data = j.snapshot()
		}
	case "reports":
		data, err = a.reports()
	case "report":
		data, err = a.report(req.Report)
	case "open-url":
		err = a.openURL(req.URL)
		data = map[string]any{}
	case "open-folder":
		err = a.openFolder(req.Which)
		data = map[string]any{}
	case "elevate":
		if winservice.IsElevated() {
			data = map[string]any{"already": true}
			break
		}
		if err = relaunchElevated(a.layout); err != nil {
			break
		}
		data = map[string]any{"restarting": true}
	case "hide-window":
		if !trayOK.Load() {
			err = errors.New("трей недоступен в этой среде — окно не сворачиваю")
			break
		}
		hideMainWindow()
		data = map[string]any{}
	case "set-autostart":
		if err = setAutostart(a.layout, req.Enable); err == nil {
			data = map[string]any{"autostart": req.Enable}
		}
	case "set-filter":
		data, err = a.setFilter(req)
	case "action":
		data, err = a.action(req)
	case "dismiss-job":
		a.mu.Lock()
		if a.job != nil && !a.job.isRunning() {
			a.job = nil
		}
		a.mu.Unlock()
		data = map[string]any{}
	default:
		err = fmt.Errorf("неизвестный метод %q", method)
	}
	if err != nil {
		if errors.Is(err, errNeedAdmin) {
			return errJSON("need_admin", err)
		}
		return errJSON("", err)
	}
	return okJSON(data)
}

type guiReq struct {
	Name     string             `json:"name"`
	Type     string             `json:"type"`
	Mode     string             `json:"mode"`
	Names    []string           `json:"names"`
	URLs     []string           `json:"urls"`
	URL      string             `json:"url"`
	Host     string             `json:"host"`
	Settings *settings.Settings `json:"settings"`
	All      bool               `json:"all"`
	Apply    bool               `json:"apply"`
	Add      bool               `json:"add"`
	// StopService — ручной запуск подтверждён: работающая служба останавливается.
	StopService bool    `json:"stopService"`
	Root        string  `json:"root"` // папка дистрибутива для первой настройки
	TCP         string  `json:"tcp"`  // диапазон портов Game Filter
	UDP         string  `json:"udp"`
	Init        float64 `json:"init"`
	Timeout     float64 `json:"timeout"`
	Workers     int     `json:"workers"`
	Value       string  `json:"value"`
	Enable      bool    `json:"enable"` // включён/выключен автозапуск окна
	Kind        string  `json:"kind"`
	Which       string  `json:"which"`
	Report      string  `json:"report"`
}

func okJSON(data any) string {
	b, err := json.Marshal(map[string]any{"ok": true, "data": data})
	if err != nil {
		return errJSON("", err)
	}
	return string(b)
}

func errJSON(code string, err error) string {
	m := map[string]any{"ok": false, "error": err.Error()}
	if code != "" {
		m["code"] = code
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func (a *guiApp) filtersStatus() map[string]any {
	tcp, udp, gfStatus := a.layout.GameFilter()
	tcpRange, udpRange := a.layout.GameFilterRanges()
	return map[string]any{
		"game": map[string]any{
			"status": gfStatus, "tcp": tcp, "udp": udp,
			"rangeTCP": tcpRange, "rangeUDP": udpRange,
		},
		"ipset":      a.layout.IpsetStatus(),
		"autoUpdate": a.layout.AutoUpdateCheckEnabled(),
		// Пусто в сборке 1.x — там YouTube WS нет.
		"youtubeWS": a.layout.YouTubeWSMode(),
	}
}

// setupMode сообщает, что дистрибутив ещё не установлен: окно показывает
// первую настройку.
func (a *guiApp) setupMode() bool {
	return a.layout.Root == ""
}

func (a *guiApp) status() (any, error) {
	l := a.layout
	if a.setupMode() {
		plan, _ := setup.Plan("")
		return map[string]any{
			"setup":      true,
			"appVersion": appVersion,
			"elevated":   winservice.IsElevated(),
			"job":        a.jobSnapshot(),
			"updatedAt":  time.Now().Format("15:04:05"),
			// Настроек ещё нет: язык окна — как у Windows, пока его не сменили.
			"lang": currentLang(),
			"setupInfo": map[string]any{
				"root": plan.Root, "home": plan.Home, "movingExes": setup.MovesExes(),
			},
		}, nil
	}
	version, _ := update.LocalVersion(l.Root)
	zState, zInstalled, zErr := winservice.Query(winservice.Name)
	dState, dInstalled, dErr := winservice.Query(winservice.DivertName)
	binaryPath := ""
	if zInstalled {
		binaryPath = winservice.BinaryPath(winservice.Name)
	}
	cfg, _ := settings.Load(l)
	autoStart, _ := autostart.Enabled()
	svcErr := func(e error) string {
		if e == nil {
			return ""
		}
		return e.Error()
	}
	a.mu.Lock()
	lastVC := a.lastVersion
	lastDiag := a.lastDiag
	appUpd := a.appUpdate
	a.mu.Unlock()
	data := map[string]any{
		"root":         l.Root,
		"version":      version,
		"appVersion":   appVersion,
		"appUpdate":    appUpd,
		"hostsPath":    update.HostsPath(),
		"elevated":     winservice.IsElevated(),
		"winwsRunning": winws.Running(),
		"filters":      a.filtersStatus(),
		"services": map[string]any{
			"zapret":    map[string]any{"installed": zInstalled, "state": zState, "error": svcErr(zErr), "binaryPath": binaryPath, "strategy": winservice.Strategy()},
			"windivert": map[string]any{"installed": dInstalled, "state": dState, "error": svcErr(dErr)},
		},
		"settings":     cfg,
		"autostart":    autoStart,
		"job":          a.jobSnapshot(),
		"versionCheck": lastVC,
		"lastDiag":     lastDiag,
		"updatedAt":    time.Now().Format("15:04:05"),
	}
	return data, nil
}

func (a *guiApp) jobSnapshot() any {
	if j := a.currentJob(); j != nil {
		return j.snapshot()
	}
	return nil
}

type strategyInfo struct {
	Name     string `json:"name"`
	Summary  string `json:"summary"`
	ArgCount int    `json:"argCount"`
	Source   string `json:"source"`
}

func (a *guiApp) strategies() (any, error) {
	list, err := loadStrategies(a.layout)
	if err != nil {
		return nil, err
	}
	out := make([]strategyInfo, 0, len(list))
	for _, s := range list {
		out = append(out, strategyInfo{Name: s.Name, Summary: strategySummary(s), ArgCount: len(s.Args), Source: filepath.Base(s.Source)})
	}
	return out, nil
}

func (a *guiApp) dump(name string) (any, error) {
	s, err := findOne(a.layout, name)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"name": s.Name,
		"exe":  a.layout.WinwsPath(),
		"dir":  a.layout.Bin,
		"args": s.Expand(varsFor(a.layout)),
	}, nil
}

func strategySummary(s strategy.Strategy) string {
	joined := strings.Join(s.Args, " ")
	var tags []string
	if strings.Contains(joined, "multisplit") {
		tags = append(tags, "multisplit")
	}
	if strings.Contains(joined, "--dpi-desync=fake") {
		tags = append(tags, "fake")
	}
	if strings.Contains(joined, "fake-tls") {
		tags = append(tags, "fake TLS")
	}
	if strings.Contains(joined, "fake-quic") || strings.Contains(joined, "fake-discord") || strings.Contains(joined, "fake-stun") {
		tags = append(tags, "fake QUIC/STUN")
	}
	if strings.Contains(joined, "--dpi-desync-any-protocol=1") {
		tags = append(tags, "любой протокол")
	}
	if strings.Contains(joined, "--lua-desync") || strings.Contains(joined, "--lua-init") {
		tags = append(tags, "Lua-движок")
	}
	if i := strings.Index(joined, "--dpi-desync-split-seqovl="); i >= 0 {
		rest := joined[i+len("--dpi-desync-split-seqovl="):]
		if j := strings.IndexAny(rest, " "); j >= 0 {
			rest = rest[:j]
		}
		tags = append(tags, "seqovl "+rest)
	}
	if len(tags) == 0 {
		return "стратегия zapret"
	}
	return strings.Join(tags, " · ")
}

func (a *guiApp) reports() (any, error) {
	dir := filepath.Join(a.layout.Utils, "test results")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []any{}, nil
		}
		return nil, err
	}
	type reportInfo struct {
		Name    string `json:"name"`
		Size    int64  `json:"size"`
		ModTime string `json:"modTime"`
	}
	out := make([]reportInfo, 0)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".txt") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, reportInfo{Name: e.Name(), Size: info.Size(), ModTime: info.ModTime().Format("2006-01-02 15:04:05")})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	if len(out) > 50 {
		out = out[:50]
	}
	return out, nil
}

func (a *guiApp) report(name string) (any, error) {
	if name == "" || filepath.Base(name) != name || !strings.HasSuffix(strings.ToLower(name), ".txt") {
		return nil, errors.New("некорректное имя отчёта")
	}
	data, err := os.ReadFile(filepath.Join(a.layout.Utils, "test results", name))
	if err != nil {
		return nil, err
	}
	if len(data) > 2<<20 {
		data = data[:2<<20]
	}
	return map[string]any{"name": name, "content": string(data)}, nil
}

func (a *guiApp) openURL(u string) error {
	// Интерфейс — доверенный код, но открывать из него разрешаем только
	// страницы репозитория Flowseal.
	if !strings.HasPrefix(u, "https://github.com/") {
		return errors.New("открывать разрешено только ссылки github.com")
	}
	return openURL(u)
}

func (a *guiApp) openFolder(which string) error {
	var dir string
	switch which {
	case "logs":
		dir = filepath.Join(a.layout.Utils, "logs")
	case "reports":
		dir = filepath.Join(a.layout.Utils, "test results")
	case "updates":
		dir = filepath.Join(a.layout.Utils, "updates")
	case "root":
		dir = a.layout.Root
	default:
		return fmt.Errorf("неизвестная папка %q", which)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return exec.Command("explorer.exe", dir).Start()
}

func (a *guiApp) setFilter(req guiReq) (any, error) {
	l := a.layout
	switch req.Kind {
	case "game":
		if err := l.SetGameFilter(req.Value); err != nil {
			return nil, err
		}
	case "ipset":
		want := strings.ToLower(strings.TrimSpace(req.Value))
		if want == "cycle" {
			if _, err := l.CycleIpset(); err != nil {
				return nil, err
			}
		} else {
			switch want {
			case "loaded", "none", "any":
			default:
				return nil, fmt.Errorf("неизвестный режим IPSet Filter %q", req.Value)
			}
			for i := 0; i < 3 && l.IpsetStatus() != want; i++ {
				if _, err := l.CycleIpset(); err != nil {
					return nil, err
				}
			}
			if l.IpsetStatus() != want {
				return nil, fmt.Errorf("не удалось переключить IPSet Filter в %q", want)
			}
		}
	case "autoupdate":
		cur := l.AutoUpdateCheckEnabled()
		switch strings.ToLower(strings.TrimSpace(req.Value)) {
		case "toggle":
			if _, err := l.ToggleAutoUpdateCheck(); err != nil {
				return nil, err
			}
		case "on", "enable", "enabled":
			if !cur {
				if _, err := l.ToggleAutoUpdateCheck(); err != nil {
					return nil, err
				}
			}
		case "off", "disable", "disabled":
			if cur {
				if _, err := l.ToggleAutoUpdateCheck(); err != nil {
					return nil, err
				}
			}
		default:
			return nil, fmt.Errorf("неизвестное значение %q", req.Value)
		}
	case "game-ports":
		if err := l.SetGameFilterPorts(req.TCP, req.UDP); err != nil {
			return nil, err
		}
	case "youtube-ws":
		if err := l.SetYouTubeWS(req.Value); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("неизвестный фильтр %q", req.Kind)
	}
	return a.filtersStatus(), nil
}

// setFake заменяет активную заготовку для Discord или Game Filter и возвращает
// новый список заготовок.
func (a *guiApp) setFake(req guiReq) (any, error) {
	kind := fakes.Kind(strings.ToLower(strings.TrimSpace(req.Kind)))
	if kind != fakes.Discord && kind != fakes.Game {
		return nil, fmt.Errorf("неизвестный тип заготовки %q (допустимо: discord, game)", req.Kind)
	}
	if _, err := fakes.Set(a.layout.Bin, kind, req.Value); err != nil {
		return nil, err
	}
	return fakes.List(a.layout.Bin)
}

// serviceActive сообщает, установлена ли служба zapret и работает ли она
// (не остановлена).
func serviceActive() (bool, error) {
	state, installed, err := winservice.Query(winservice.Name)
	return installed && state != "STOPPED", err
}

// ensureCanRun проверяет, что ручной запуск не конфликтует с уже работающим
// движком. Работающая служба — не препятствие: вопрос об её остановке задаёт
// вызывающий (cmdRun, GUI).
func ensureCanRun() error {
	if winws.Running() {
		return errors.New("winws.exe уже запущен — сначала остановите его")
	}
	return nil
}

func (a *guiApp) action(req guiReq) (any, error) {
	l := a.layout
	elevated := winservice.IsElevated()

	// До первой настройки доступна только сама настройка.
	if a.setupMode() && req.Type != "setup" {
		return nil, errors.New("дистрибутив ещё не установлен — сначала завершите настройку")
	}
	switch req.Type {
	case "setup":
		if !a.setupMode() {
			return nil, errors.New("дистрибутив уже установлен")
		}
		return a.startJob("setup", "Установка zapret-discord-youtube", func(ctx context.Context, j *guiJob) (any, error) {
			info, err := setup.Install(ctx, req.Root, j.logf, func(done, total int64) {
				if total > 0 {
					j.setMessage(fmt.Sprintf("Скачано %.1f из %.1f МБ", float64(done)/1048576, float64(total)/1048576))
				}
			})
			if err != nil {
				if errors.Is(err, fs.ErrPermission) {
					return nil, needAdminError("запись в " + setup.HomeDir())
				}
				return nil, err
			}
			// Язык, выбранный в окне первого запуска, переносится в настройки.
			cfg := settings.Default()
			cfg.Lang = currentLang()
			if werr := settings.Save(zapret.Layout{Root: info.Root}, cfg); werr != nil {
				j.logf("настройки: %v", werr) // без файла останутся значения по умолчанию
			}
			j.setMessage("Дистрибутив установлен. Окно сейчас перезапустится.")
			exe, args := setup.LaunchExe(info)
			a.restartSoon(func() error { return relaunch(exe, args) })
			return info, nil
		})

	case "run":
		s, err := findOne(l, req.Name)
		if err != nil {
			return nil, err
		}
		if !elevated {
			return nil, needAdminError("запуск winws.exe")
		}
		active, err := serviceActive()
		if err != nil {
			return nil, err
		}
		if active && !req.StopService {
			return nil, errors.New("служба zapret запущена: для ручного запуска подтвердите её остановку")
		}
		return a.startJob("run", "Запуск стратегии «"+s.Name+"»", func(ctx context.Context, j *guiJob) (any, error) {
			if active {
				j.logf("Останавливаю службу zapret…")
				if err := winservice.Stop(); err != nil {
					return nil, err
				}
				j.logf("Служба zapret остановлена. Обратно её запускает кнопка «Запустить службу».")
			}
			if err := ensureCanRun(); err != nil {
				return nil, err
			}
			pid, err := winws.Start(l, s.Name, s.Expand(varsFor(l)))
			if err != nil {
				return nil, err
			}
			j.logf("winws.exe запущен, PID %d", pid)
			j.logf("Стратегия: %s", s.Name)
			j.logf("Лог процесса: %s", filepath.Join(l.Utils, "logs"))
			j.setMessage("winws.exe работает")
			return map[string]any{"pid": pid, "strategy": s.Name}, nil
		})

	case "start-service":
		if !elevated {
			return nil, needAdminError("запуск службы")
		}
		return a.startJob("start-service", "Запуск службы zapret", func(ctx context.Context, j *guiJob) (any, error) {
			if err := ensureCanRun(); err != nil {
				return nil, err
			}
			if err := winservice.Start(); err != nil {
				return nil, err
			}
			j.logf("Служба zapret запущена.")
			j.setMessage("Служба работает")
			return map[string]any{}, nil
		})

	case "stop":
		if !elevated {
			return nil, needAdminError("остановка winws.exe/службы")
		}
		return a.startJob("stop", "Остановка zapret", func(ctx context.Context, j *guiJob) (any, error) {
			state, installed, _ := winservice.Query(winservice.Name)
			if installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING")) {
				j.logf("Останавливаю службу zapret…")
				if err := winservice.Stop(); err != nil {
					return nil, err
				}
				j.logf("Служба остановлена.")
			}
			if err := winws.StopAll(); err != nil {
				return nil, err
			}
			j.logf("winws.exe остановлен.")
			j.setMessage("Остановлено")
			return map[string]any{}, nil
		})

	case "install":
		if !elevated {
			return nil, needAdminError("установка службы")
		}
		s, err := findOne(l, req.Name)
		if err != nil {
			return nil, err
		}
		return a.startJob("install", "Установка службы «"+s.Name+"»", func(ctx context.Context, j *guiJob) (any, error) {
			if winws.Running() {
				j.logf("Останавливаю запущенный вручную winws.exe…")
				if err := winws.StopAll(); err != nil {
					return nil, err
				}
			}
			if err := winservice.Install(l, s.Name, s.Expand(varsFor(l))); err != nil {
				return nil, err
			}
			j.logf("Служба zapret установлена (автозапуск) и запущена со стратегией %q.", s.Name)
			j.setMessage("Служба работает")
			return map[string]any{"strategy": s.Name}, nil
		})

	case "uninstall":
		if !elevated {
			return nil, needAdminError("удаление службы")
		}
		return a.startJob("uninstall", "Удаление службы zapret", func(ctx context.Context, j *guiJob) (any, error) {
			if err := winservice.Uninstall(); err != nil {
				return nil, err
			}
			if err := winws.StopAll(); err != nil {
				return nil, err
			}
			j.logf("Служба zapret удалена.")
			j.setMessage("Служба удалена")
			return map[string]any{}, nil
		})

	case "self-update":
		return a.startJob("self-update", "Обновление zapretctl", func(ctx context.Context, j *guiJob) (any, error) {
			res, err := appupdate.Install(ctx, a.layout, appVersion, j.logf)
			if errors.Is(err, appupdate.ErrAlreadyLatest) {
				j.setMessage("Установлена последняя версия zapretctl")
				return res, nil
			}
			if err != nil {
				return nil, err
			}
			j.setMessage(fmt.Sprintf("zapretctl обновлён: %s → %s. Окно сейчас перезапустится.", res.From, res.To))
			a.restartSoon(func() error { return relaunchGUI(a.layout) })
			return res, nil
		})

	case "self-rollback":
		return a.startJob("self-rollback", "Возврат прежней версии zapretctl", func(ctx context.Context, j *guiJob) (any, error) {
			res, err := appupdate.Rollback(a.layout, appVersion, j.logf)
			if err != nil {
				return nil, err
			}
			j.setMessage(fmt.Sprintf("zapretctl возвращён к версии %s. Окно сейчас перезапустится.", res.To))
			a.restartSoon(func() error { return relaunchGUI(a.layout) })
			return res, nil
		})

	case "check-updates":
		return a.startJob("check-updates", "Проверка обновлений", func(ctx context.Context, j *guiJob) (any, error) {
			cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			local, remote, err := update.CheckVersion(cctx, l.Root)
			if err != nil {
				return nil, err
			}
			info := &versionCheckInfo{
				Local: local, Remote: remote, Available: local != remote,
				ReleasePage: update.ReleasesURL + remote, DownloadPage: update.LatestURL,
				CheckedAt: time.Now().Format("15:04:05"),
			}
			a.mu.Lock()
			a.lastVersion = info
			a.mu.Unlock()
			if local == remote {
				j.logf("Установлена последняя версия: %s", local)
				j.setMessage("Обновлений нет")
			} else {
				j.logf("Доступна новая версия: %s (установлена %s)", remote, local)
				j.logf("Страница релиза: %s", info.ReleasePage)
				j.setMessage("Доступна версия " + remote)
			}
			return info, nil
		})

	case "update-ipset":
		return a.startJob("update-ipset", "Обновление IPSet", func(ctx context.Context, j *guiJob) (any, error) {
			j.logf("Скачиваю и вливаю lists\\ipset-all.txt…")
			res, err := update.Ipset(ctx, l)
			if err != nil {
				return nil, err
			}
			j.logf("ipset-all.txt: %s.", res.Summary())
			j.setMessage("IPSet обновлён — перезапустите zapret")
			return res, nil
		})

	case "update-lists":
		return a.startJob("update-lists", "Обновление всех списков", func(ctx context.Context, j *guiJob) (any, error) {
			j.logf("Скачиваю списки…")
			res, err := update.UpdateLists(ctx, l)
			if err != nil {
				return nil, err
			}
			j.logf("ipset-all.txt: %s.", res.Ipset.Summary())
			for _, u := range res.Hosts {
				j.logf("%s: %s.", u.Name, u.Summary())
			}
			if res.Backup != "" {
				j.logf("Прежние файлы: %s", res.Backup)
			}
			j.setMessage("Списки обновлены — перезапустите zapret")
			return res, nil
		})

	case "site-check":
		if len(req.URLs) == 0 {
			return nil, errors.New("укажите хотя бы один адрес сайта")
		}
		return a.siteCheckJob("Проверка сайтов", req.URLs, secondsOrDefault(req.Timeout, 10), req.Add)

	case "site-check-targets":
		targets, terr := probe.LoadTargets(filepath.Join(l.Utils, "targets.txt"))
		if terr != nil {
			return nil, terr
		}
		var urls []string
		for _, t := range targets {
			if t.URL != "" {
				urls = append(urls, t.URL)
			}
		}
		if len(urls) == 0 {
			return nil, errors.New("в utils\\targets.txt нет URL-целей")
		}
		return a.siteCheckJob("Проверка целей targets.txt", urls, secondsOrDefault(req.Timeout, 10), req.Add)

	case "fix-site":
		return a.fixSiteAction(req)

	case "auto-update":
		return a.autoUpdateAction()

	case "rollback-update":
		return a.rollbackUpdateAction()

	case "diag-fix":
		return a.diagFixAction(req)

	case "update-hosts":
		if req.Apply && !elevated {
			return nil, needAdminError("изменение hosts")
		}
		title := "Проверка hosts"
		if req.Apply {
			title = "Обновление hosts"
		}
		return a.startJob("update-hosts", title, func(ctx context.Context, j *guiJob) (any, error) {
			block, err := update.FetchHosts(ctx)
			if err != nil {
				return nil, err
			}
			hostsPath := update.HostsPath()
			existing, err := os.ReadFile(hostsPath)
			if err != nil {
				return nil, fmt.Errorf("чтение %s: %w", hostsPath, err)
			}
			candidate := filepath.Join(l.Utils, "hosts.update.txt")
			if err := os.WriteFile(candidate, block, 0o644); err != nil {
				return nil, err
			}
			merge, err := update.HostsUpdate(l, existing, block)
			if err != nil {
				return nil, err
			}
			res := map[string]any{"hostsPath": hostsPath, "candidate": candidate, "needsUpdate": false, "applied": false, "summary": merge.Summary()}
			if !merge.Changed {
				j.logf("hosts в порядке: записи из репозитория уже присутствуют.")
				j.setMessage("hosts актуален")
				return res, nil
			}
			res["needsUpdate"] = true
			j.logf("hosts требует обновления: %s.", merge.Summary())
			j.logf("Скачанный блок сохранён: %s", candidate)
			if !req.Apply {
				j.setMessage("hosts требует обновления")
				return res, nil
			}
			backup, _, err := update.ApplyHosts(l, hostsPath, block)
			if err != nil {
				return nil, err
			}
			res["applied"] = true
			res["backup"] = backup
			j.logf("Блок hosts обновлён. Резервная копия: %s", backup)
			j.setMessage("hosts обновлён")
			return res, nil
		})

	case "download-update":
		return a.startJob("download-update", "Скачивание обновления", func(ctx context.Context, j *guiJob) (any, error) {
			j.logf("Запрашиваю последний релиз на GitHub…")
			res, err := update.DownloadLatest(ctx, l, func(done, total int64) {
				if total > 0 {
					j.setMessage(fmt.Sprintf("Скачано %.1f из %.1f МБ", float64(done)/1048576, float64(total)/1048576))
				}
			})
			if err != nil {
				return nil, err
			}
			j.logf("Архив сохранён: %s", res.Path)
			j.logf("Размер: %d байт, SHA-256: %s", res.Size, res.SHA256)
			j.logf("Рядом сохранён %s.sha256. Распакуйте архив вручную; текущая сборка не изменялась.", filepath.Base(res.Path))
			j.setMessage("Архив " + res.Tag + " скачан")
			return res, nil
		})

	case "test":
		if !elevated {
			return nil, needAdminError("запуск тестов")
		}
		if _, installed, _ := winservice.Query(winservice.Name); installed {
			return nil, errors.New("служба zapret установлена — удалите её перед тестами")
		}
		list, err := loadStrategies(l)
		if err != nil {
			return nil, err
		}
		selected, err := selectStrategies(list, req.All, req.Names)
		if err != nil {
			return nil, err
		}
		names := make([]string, 0, len(selected))
		for _, s := range selected {
			names = append(names, s.Name)
		}
		opt := testOptions{
			mode:    "standard",
			names:   names,
			init:    secondsOrDefault(req.Init, 5),
			timeout: secondsOrDefault(req.Timeout, 5),
			workers: req.Workers,
			host:    strings.TrimSpace(req.Host),
		}
		if req.Mode == "dpi" {
			opt.mode = "dpi"
		}
		if opt.workers < 1 {
			opt.workers = 8
		}
		title := "Standard tests"
		if opt.mode == "dpi" {
			title = "DPI checkers (TCP 16–20 KB)"
		}
		return a.startJob("test", "Тесты: "+title, func(ctx context.Context, j *guiJob) (any, error) {
			out, err := executeTests(ctx, l, opt, func(format string, args ...any) {
				j.logf(format, args...)
			}, func(done, total int) {
				j.setProgress(done, total)
				j.setMessage(fmt.Sprintf("Проверено стратегий: %d из %d", done, total))
			})
			if err != nil {
				return nil, err
			}
			recommendTests(a.layout, false) // тесты пройдены — рекомендация снята
			j.setMessage("Тесты завершены")
			return out, nil
		})

	case "cancel":
		if j := a.currentJob(); j != nil {
			j.cancelJob()
		}
		return map[string]any{}, nil

	case "dismiss-job":
		a.mu.Lock()
		if a.job != nil && !a.job.isRunning() {
			a.job = nil
		}
		a.mu.Unlock()
		return map[string]any{}, nil

	default:
		return nil, fmt.Errorf("неизвестное действие %q", req.Type)
	}
}

func secondsOrDefault(v, def float64) time.Duration {
	if v <= 0 {
		v = def
	}
	return time.Duration(v * float64(time.Second))
}

func (a *guiApp) siteCheckJob(title string, urls []string, timeout time.Duration, add bool) (any, error) {
	l := a.layout
	return a.startJob("site-check", title, func(ctx context.Context, j *guiJob) (any, error) {
		j.setMessage("Проверяю сайты…")
		reports, err := sitelist.Check(ctx, l, urls, sitelist.DefaultOptions(timeout, add))
		if err != nil {
			return nil, err
		}
		added := 0
		for _, r := range reports {
			host := r.Host
			if host == "" {
				host = r.Input
			}
			if r.Reachable {
				j.logf("OK   %s — загружается (%s)", host, r.Probe)
				continue
			}
			if r.AddedHost || len(r.AddedIPs) > 0 {
				added++
			}
			j.logf("FAIL %s — не загружается (%s)", host, r.Probe)
			if r.Message != "" {
				j.logf("     %s", r.Message)
			}
		}
		j.setMessage(fmt.Sprintf("Проверено адресов: %d, изменено: %d", len(reports), added))
		return reports, nil
	})
}

func (a *guiApp) fixSiteAction(req guiReq) (any, error) {
	raw := strings.TrimSpace(req.URL)
	if raw == "" && len(req.URLs) > 0 {
		raw = strings.TrimSpace(req.URLs[0])
	}
	if raw == "" {
		return nil, errors.New("укажите адрес сайта")
	}
	if !winservice.IsElevated() {
		return nil, needAdminError("перезапуск zapret для проверки сайта")
	}
	l := a.layout
	strategyName := strings.TrimSpace(req.Name)
	timeout := secondsOrDefault(req.Timeout, 10)
	return a.startJob("fix-site", "Починка доступа к сайту", func(ctx context.Context, j *guiJob) (any, error) {
		j.setMessage("Проверяю сайт…")
		reports, err := sitelist.Check(ctx, l, []string{raw}, sitelist.DefaultOptions(timeout, true))
		if err != nil {
			return nil, err
		}
		if len(reports) == 0 {
			return nil, errors.New("нет результата проверки")
		}
		r := reports[0]
		res := map[string]any{"report": r, "restarted": false, "afterReachable": r.Reachable}
		if r.Reachable {
			j.logf("Сайт загружается — ничего менять не нужно.")
			j.setMessage("Сайт доступен")
			return res, nil
		}
		if r.Host == "" {
			j.logf("%s", r.Message)
			j.setMessage("Некорректный адрес")
			return res, nil
		}
		j.logf("Сайт не загружается (%s).", r.Probe)
		if r.Message != "" {
			j.logf("%s", r.Message)
		}
		if r.Excluded || (!r.AddedHost && len(r.AddedIPs) == 0) {
			j.setMessage("Список не изменён: " + r.Message)
			return res, nil
		}
		state, installed, _ := winservice.Query(winservice.Name)
		serviceRunning := installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING"))
		restarted := false
		if installed {
			if serviceRunning {
				if err := winservice.Stop(); err != nil {
					return nil, err
				}
			}
			if err := winservice.Start(); err != nil {
				return nil, err
			}
			restarted = true
			j.logf("Служба zapret перезапущена.")
		} else if winws.Running() {
			snaps, err := winws.TakeSnapshot()
			if err != nil {
				return nil, err
			}
			if err := winws.StopAll(); err != nil {
				return nil, err
			}
			if err := winws.RestoreSnapshot(l, snaps); err != nil {
				return nil, err
			}
			restarted = true
			j.logf("Запущенный winws.exe перезапущен.")
		} else if strategyName != "" {
			s, err := findOne(l, strategyName)
			if err != nil {
				return nil, err
			}
			if _, err := winws.Start(l, s.Name, s.Expand(varsFor(l))); err != nil {
				return nil, err
			}
			restarted = true
			j.logf("Запущен winws.exe со стратегией %q.", s.Name)
		} else {
			j.logf("zapret не был запущен — стратегия не передана, перезапуск не выполнялся.")
		}
		res["restarted"] = restarted
		if !restarted {
			j.setMessage("Списки изменены — запустите zapret и проверьте сайт снова")
			return res, nil
		}
		if err := sleepCtx(ctx, 1500*time.Millisecond); err != nil {
			return nil, err
		}
		j.setMessage("Проверяю сайт после перезапуска…")
		afterReports, err := sitelist.Check(ctx, l, []string{raw}, sitelist.DefaultOptions(timeout, false))
		if err != nil {
			return nil, err
		}
		after := afterReports[0]
		res["afterReachable"] = after.Reachable
		res["afterProbe"] = after.Probe
		if after.Reachable {
			j.logf("Сайт загружается после перезапуска: %s", after.Probe)
			j.setMessage("Доступ к сайту восстановлен")
		} else {
			j.logf("Сайт всё ещё не загружается: %s", after.Probe)
			j.logf("Попробуйте вкладку «Тесты» и выберите другую стратегию.")
			j.setMessage("Списки обновлены, но сайт всё ещё недоступен")
		}
		return res, nil
	})
}

func (a *guiApp) autoUpdateAction() (any, error) {
	if !winservice.IsElevated() {
		state, installed, _ := winservice.Query(winservice.Name)
		running := installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING"))
		if running || winws.Running() {
			return nil, needAdminError("остановить zapret перед обновлением")
		}
	}
	return a.startJob("auto-update", "Автообновление zapret", func(ctx context.Context, j *guiJob) (any, error) {
		res, err := selfupdate.InstallLatest(ctx, a.layout, j.logf)
		if err != nil {
			if errors.Is(err, selfupdate.ErrNeedAdmin) {
				return nil, needAdminError(err.Error())
			}
			return nil, err
		}
		a.mu.Lock()
		a.lastVersion = &versionCheckInfo{
			Local: res.To, Remote: res.To, Available: false,
			ReleasePage: update.ReleasesURL + res.To, DownloadPage: update.LatestURL,
			CheckedAt: time.Now().Format("15:04:05"),
		}
		a.mu.Unlock()
		// После обновления дистрибутива прежняя стратегия могла перестать
		// работать; если версия не изменилась, рекомендовать нечего.
		if !res.AlreadyLatest {
			recommendTests(a.layout, true)
		}
		j.setMessage(res.Message)
		return res, nil
	})
}

// setAutostart включает или выключает запуск окна при входе в Windows.
func setAutostart(l zapret.Layout, enable bool) error {
	if !enable {
		return autostart.Set(false, "")
	}
	exe, args, err := guiLaunch(l.Root)
	if err != nil {
		return err
	}
	return autostart.Set(true, autostart.Command(exe, args...))
}

// recommendTests помечает, что дистрибутив обновился и стратегии стоит
// проверить тестами. Плашка на главной вкладке держится, пока тесты не
// пройдены или её не скрыли.
func recommendTests(l zapret.Layout, on bool) {
	cfg, err := settings.Load(l)
	if err != nil || cfg.TestsRecommended == on {
		return
	}
	cfg.TestsRecommended = on
	_ = settings.Save(l, cfg)
}

// selfUpdateLoop следит за релизами самого zapretctl: при запуске окна и раз
// в 6 часов. Найдя новую версию и дождавшись свободной от фоновых задач
// минуты, обновляет файлы программы и перезапускает окно; служба и движок не
// перезапускаются.
func (a *guiApp) selfUpdateLoop() {
	delay := 6 * time.Hour
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		info, err := appupdate.CheckLatest(ctx)
		cancel()
		st := appupdate.Status{Local: appVersion, CheckedAt: time.Now().Format("15:04:05"), CanRollback: appupdate.CanRollback(a.layout)}
		if err != nil {
			st.Error = err.Error()
		} else {
			st.Latest = info.Version
			st.Available, _ = appupdate.IsNewer(info.Version, appVersion)
		}
		a.mu.Lock()
		a.appUpdate = &st
		job, restarting := a.job, a.restarting
		a.mu.Unlock()
		if st.Available && !restarting {
			if job == nil || !job.isRunning() {
				a.applyAppUpdate()
				return
			}
			delay = time.Minute // окно занято фоновой задачей — повторить скорее
		}
		time.Sleep(delay)
	}
}

// applyAppUpdate обновляет файлы программы до последнего релиза и
// перезапускает окно. При ошибке окно продолжает работать.
func (a *guiApp) applyAppUpdate() {
	if _, err := appupdate.Install(context.Background(), a.layout, appVersion, nil); err != nil {
		a.mu.Lock()
		if a.appUpdate != nil {
			a.appUpdate.Error = err.Error()
		}
		a.mu.Unlock()
		return
	}
	a.restartSoon(func() error { return relaunchGUI(a.layout) })
}

// restartSoon перезапускает окно (новой версией или после первой настройки) —
// с задержкой, чтобы задача успела показать результат.
func (a *guiApp) restartSoon(launch func() error) {
	a.mu.Lock()
	if a.restarting {
		a.mu.Unlock()
		return
	}
	a.restarting = true
	a.mu.Unlock()
	time.AfterFunc(1500*time.Millisecond, func() {
		if err := launch(); err != nil {
			a.mu.Lock()
			a.restarting = false
			if a.appUpdate != nil {
				a.appUpdate.Error = "не удалось перезапустить окно: " + err.Error()
			}
			a.mu.Unlock()
			if a.setupMode() {
				showMessageBox(i18n.T(currentLang(), "Не удалось перезапустить окно zapretctl: ") + err.Error() +
					i18n.T(currentLang(), "\nЗакройте окно и запустите программу заново."))
			}
		}
	})
}

func (a *guiApp) rollbackUpdateAction() (any, error) {
	if !winservice.IsElevated() {
		state, installed, _ := winservice.Query(winservice.Name)
		running := installed && (strings.EqualFold(state, "RUNNING") || strings.EqualFold(state, "START_PENDING"))
		if running || winws.Running() {
			return nil, needAdminError("остановить zapret перед откатом")
		}
	}
	return a.startJob("rollback-update", "Откат обновления", func(ctx context.Context, j *guiJob) (any, error) {
		res, err := selfupdate.RollbackLast(a.layout, j.logf)
		if err != nil {
			if errors.Is(err, selfupdate.ErrNeedAdmin) {
				return nil, needAdminError(err.Error())
			}
			return nil, err
		}
		a.mu.Lock()
		a.lastVersion = nil
		a.mu.Unlock()
		j.setMessage(res.Message)
		return res, nil
	})
}

func (a *guiApp) diagFixAction(req guiReq) (any, error) {
	if !winservice.IsElevated() {
		return nil, needAdminError("исправление диагностики")
	}
	kind := req.Value
	return a.startJob("diag-fix", "Диагностика: исправление", func(ctx context.Context, j *guiJob) (any, error) {
		msg, err := diag.Fix(kind)
		if err != nil {
			return nil, err
		}
		j.logf("%s", msg)
		j.setMessage(msg)
		return map[string]any{"message": msg}, nil
	})
}

func (a *guiApp) saveDiagnostics() (any, error) {
	checks := diag.Run(a.layout)
	var b strings.Builder
	b.WriteString("Диагностика zapretctl — " + time.Now().Format("2006-01-02 15:04:05") + "\n\n")
	for _, c := range checks {
		label := strings.ToUpper(c.Status)
		fmt.Fprintf(&b, "[%s] %s — %s\n", label, c.Title, c.Detail)
		if c.Link != "" {
			fmt.Fprintf(&b, "       %s\n", c.Link)
		}
	}
	dir := filepath.Join(a.layout.Utils, "test results")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "diagnostics-"+time.Now().Format("2006-01-02_15-04-05")+".txt")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return nil, err
	}
	return map[string]any{"path": path}, nil
}
