package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"zapretctl/internal/dpi"
	"zapretctl/internal/probe"
	"zapretctl/internal/strategy"
	"zapretctl/internal/winservice"
	"zapretctl/internal/winws"
	"zapretctl/internal/zapret"
)

type testOptions struct {
	mode    string // "standard" или "dpi"
	all     bool
	names   []string
	init    time.Duration
	timeout time.Duration
	workers int
	host    string // DPI: проверить только этот хост вместо suite.v2.json
}

type testSummary struct {
	Name    string `json:"name"`
	OK      int    `json:"ok"`
	Fail    int    `json:"fail"`
	Unsup   int    `json:"unsup"`
	Blocked int    `json:"blocked"`
}

type testOutcome struct {
	Mode       string        `json:"mode"`
	Summaries  []testSummary `json:"summaries"`
	Best       string        `json:"best"`
	ReportPath string        `json:"reportPath"`
}

// cmdTest — CLI-обёртка над executeTests (флаги + выбор стратегий).
func cmdTest(l zapret.Layout, rest []string) error {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	all := fs.Bool("all", false, "проверить все стратегии из general*.bat")
	useDPI := fs.Bool("dpi", false, "DPI checkers (TCP 16–20 КБ) вместо проверки targets.txt")
	initWait := fs.Duration("init", 5*time.Second, "пауза после запуска winws.exe")
	timeout := fs.Duration("timeout", 5*time.Second, "таймаут одной проверки")
	workers := fs.Int("workers", 8, "сколько целей проверять параллельно")
	host := fs.String("host", "", "DPI: проверять только этот хост (иначе suite.v2.json)")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	opt := testOptions{
		mode:    "standard",
		all:     *all,
		names:   fs.Args(),
		init:    *initWait,
		timeout: *timeout,
		workers: *workers,
		host:    *host,
	}
	if *useDPI {
		opt.mode = "dpi"
	}
	_, err := executeTests(context.Background(), l, opt, func(format string, args ...any) {
		fmt.Printf(format, args...)
	}, nil)
	return err
}

// runTests — совместимая обёртка для терминального режима.
func runTests(l zapret.Layout, opt testOptions) error {
	_, err := executeTests(context.Background(), l, opt, func(format string, args ...any) {
		fmt.Printf(format, args...)
	}, nil)
	return err
}

// executeTests прогоняет выбранные стратегии, как utils\test zapret.ps1:
// запоминает запущенные winws.exe, для каждой стратегии запускает движок,
// ждёт инициализации, проверяет доступность и всё возвращает назад.
// logf и progress могут быть nil; ctx позволяет отменить прогон.
func executeTests(ctx context.Context, l zapret.Layout, opt testOptions, logf func(string, ...any), progress func(done, total int)) (testOutcome, error) {
	var outcome testOutcome
	outcome.Mode = opt.mode
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if !winservice.IsElevated() {
		return outcome, errors.New("тесты запускают winws.exe — нужны права администратора")
	}
	list, err := loadStrategies(l)
	if err != nil {
		return outcome, err
	}
	selected, err := selectStrategies(list, opt.all, opt.names)
	if err != nil {
		return outcome, err
	}
	if opt.workers < 1 {
		opt.workers = 1
	}

	var targets []probe.Target
	var servers []dpi.Server
	switch opt.mode {
	case "standard":
		targets, err = probe.LoadTargets(filepath.Join(l.Utils, "targets.txt"))
		if err != nil {
			return outcome, err
		}
		if len(targets) == 0 {
			return outcome, errors.New("в utils\\targets.txt нет целей")
		}
	case "dpi":
		if opt.host != "" {
			servers = []dpi.Server{{ID: "CUSTOM", Provider: "Custom", Host: opt.host}}
		} else {
			fctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			servers, err = dpi.FetchSuite(fctx)
			cancel()
			if err != nil {
				return outcome, err
			}
		}
	default:
		return outcome, fmt.Errorf("неизвестный режим тестов %q", opt.mode)
	}

	// Работающая служба на время тестов останавливается и запускается снова;
	// ручной winws.exe восстанавливается из снимка. Остановленная служба
	// остаётся остановленной.
	var snaps []winws.Snapshot
	var snapErr error
	resumeService := false
	state, installed, _ := winservice.Query(winservice.Name)
	if installed && state != "STOPPED" {
		logf("ВНИМАНИЕ: на время тестов служба zapret будет остановлена — обход не работает.\n")
		if err := winservice.Stop(); err != nil {
			return outcome, err
		}
		resumeService = state == "RUNNING"
	} else {
		snaps, snapErr = winws.TakeSnapshot()
		if snapErr != nil {
			logf("предупреждение: не удалось сохранить список запущенных winws.exe: %v\n", snapErr)
		}
	}
	defer func() {
		_ = winws.StopAll()
		if resumeService {
			if err := winservice.Start(); err != nil {
				logf("предупреждение: не удалось снова запустить службу zapret: %v\n", err)
				return
			}
			logf("\nСлужба zapret запущена снова.\n")
			return
		}
		if snapErr != nil || len(snaps) == 0 {
			return
		}
		if err := winws.RestoreSnapshot(l, snaps); err != nil {
			logf("предупреждение: не все winws.exe восстановлены: %v\n", err)
			return
		}
		logf("\nВосстановлено процессов winws.exe: %d\n", len(snaps))
	}()

	reportPath := filepath.Join(l.Utils, "test results", "test_results_"+time.Now().Format("2006-01-02_15-04-05")+".txt")
	var report strings.Builder
	var summaries []testSummary
	modeName := map[string]string{"standard": "standard tests", "dpi": "DPI checkers (TCP 16–20 KB)"}[opt.mode]
	logf("Режим: %s, стратегий: %d\n", modeName, len(selected))
	if !resumeService && snapErr == nil && len(snaps) > 0 {
		logf("ВНИМАНИЕ: тест временно завершает запущенный winws.exe и восстановит его в конце.\n")
	}
	if progress != nil {
		progress(0, len(selected))
	}

	for idx, s := range selected {
		if err := ctx.Err(); err != nil {
			return outcome, err
		}
		logf("\n=== %s ===\n", s.Name)
		report.WriteString("Config: " + s.Name + " (Type: " + opt.mode + ")\n")
		if err := winws.StopAll(); err != nil {
			return outcome, err
		}
		if _, err := winws.Start(l, s.Name, s.Expand(varsFor(l))); err != nil {
			logf("  не удалось запустить: %v\n", err)
			if progress != nil {
				progress(idx+1, len(selected))
			}
			continue
		}
		if err := sleepCtx(ctx, opt.init); err != nil {
			return outcome, err
		}

		sum := testSummary{Name: s.Name}
		switch opt.mode {
		case "standard":
			results := probe.CheckAll(ctx, targets, opt.timeout, opt.workers)
			if err := ctx.Err(); err != nil {
				return outcome, err
			}
			for _, r := range results {
				mark := "FAIL"
				if r.OK {
					mark = "OK"
					sum.OK++
				} else {
					sum.Fail++
				}
				logf("  %-4s %-24s %s\n", mark, r.Target.Name, r.Detail)
				report.WriteString(fmt.Sprintf("  %s : %s (%s)\n", r.Target.Name, mark, r.Detail))
			}
			logf("  итог: OK %d, FAIL %d\n", sum.OK, sum.Fail)
		case "dpi":
			results := dpi.CheckAll(ctx, servers, opt.timeout, opt.workers)
			if err := ctx.Err(); err != nil {
				return outcome, err
			}
			for _, r := range results {
				logf("  [%s] %s %s (%s)\n", r.Server.ID, r.Server.Provider, r.Server.Country, r.Server.Host)
				report.WriteString(fmt.Sprintf("  Target: [%s] %s (%s) - %s\n", r.Server.Country, r.Server.ID, r.Server.Provider, r.Server.Host))
				for _, c := range r.Cases {
					switch c.Status {
					case "OK":
						sum.OK++
					case "UNSUP":
						sum.Unsup++
					case "LIKELY_BLOCKED":
						sum.Blocked++
					default:
						sum.Fail++
					}
					line := fmt.Sprintf("    %-8s %-15s code=%-4s up=%5.1f KB down=%5.1f KB time=%.2fs", c.Label, c.Status, c.Code, float64(c.UpBytes)/1024, float64(c.DownBytes)/1024, c.Elapsed.Seconds())
					if c.Detail != "" {
						line += "  " + c.Detail
					}
					logf("%s\n", line)
					report.WriteString(line + "\n")
				}
			}
			logf("  итог: OK %d, FAIL %d, UNSUP %d, LIKELY_BLOCKED %d\n", sum.OK, sum.Fail, sum.Unsup, sum.Blocked)
		}
		summaries = append(summaries, sum)
		report.WriteString("\n")
		if err := winws.StopAll(); err != nil {
			return outcome, err
		}
		if progress != nil {
			progress(idx+1, len(selected))
		}
	}

	if err := ctx.Err(); err != nil {
		return outcome, err
	}

	// Итоговая аналитика и лучшая стратегия — как в PowerShell-версии.
	logf("\n=== ANALYTICS ===\n")
	report.WriteString("=== ANALYTICS ===\n")
	best, bestOK := "", -1
	for _, s := range summaries {
		line := fmt.Sprintf("%-32s OK: %d, FAIL: %d, UNSUP: %d, BLOCKED: %d", s.Name, s.OK, s.Fail, s.Unsup, s.Blocked)
		logf("%s\n", line)
		report.WriteString(line + "\n")
		if s.OK > bestOK {
			best, bestOK = s.Name, s.OK
		}
	}
	if best != "" {
		logf("Лучшая стратегия: %s\n", best)
		report.WriteString("Best strategy: " + best + "\n")
	}

	if err := os.MkdirAll(filepath.Dir(reportPath), 0o755); err != nil {
		return outcome, fmt.Errorf("создание каталога результатов: %w", err)
	}
	if err := os.WriteFile(reportPath, []byte(report.String()), 0o644); err != nil {
		return outcome, fmt.Errorf("запись результатов: %w", err)
	}
	logf("Результаты сохранены: %s\n", reportPath)
	outcome.Summaries = summaries
	outcome.Best = best
	outcome.ReportPath = reportPath
	return outcome, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func selectStrategies(list []strategy.Strategy, all bool, names []string) ([]strategy.Strategy, error) {
	if all {
		return list, nil
	}
	if len(names) == 0 {
		return nil, errors.New("укажите ИМЯ... или -all; список: zapretctl list")
	}
	selected := make([]strategy.Strategy, 0, len(names))
	for _, n := range names {
		s, ok := strategy.Find(list, n)
		if !ok {
			return nil, fmt.Errorf("стратегия %q не найдена", n)
		}
		selected = append(selected, s)
	}
	return selected, nil
}
