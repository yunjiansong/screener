// Command screener finds high-quality US-listed companies whose price looks dislocated from
// their fundamentals, with asymmetric (convex) re-rating potential.
//
//	screener run            run a full screen and print the results
//	screener show TICKER    explain where a company stopped in the latest screen
//	screener profile TICKER print the business overview / revenue / news card as JSON
//	screener alerts         scan the watchlist once and email what fired
//	screener serve          serve the web UI and API (also scans the watchlist on a schedule)
//	screener -open serve    start or reuse the local service and open its UI on macOS
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"stockscreener/internal/api"
	"stockscreener/internal/config"
	"stockscreener/internal/gateway"
	"stockscreener/internal/pipeline"
	"stockscreener/internal/profile"
	"stockscreener/internal/screen"
	"stockscreener/internal/store"
)

func main() {
	cfgPath := flag.String("config", "config.json", "config file (optional; defaults apply)")
	autoOpen := flag.Bool("open", false, "open or reuse the local web UI on macOS")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: screener [-config file] run | show TICKER | profile TICKER | alerts | [-open] serve")
	}
	flag.Parse()
	if flag.NArg() == 0 || (*autoOpen && flag.Arg(0) != "serve") {
		flag.Usage()
		os.Exit(2)
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatal("config: ", err)
	}
	// Opening the store recovers unfinished jobs. Reserve the port before
	// touching the database so a second launch cannot interrupt active work.
	var listener net.Listener
	if flag.Arg(0) == "serve" {
		listener, err = net.Listen("tcp", cfg.Listen)
		if err != nil {
			if *autoOpen && errors.Is(err, syscall.EADDRINUSE) {
				if err := openUI(cfg.Listen); err != nil {
					log.Fatalf("%s 已被占用。%v", cfg.Listen, err)
				}
				return
			}
			log.Fatalf("无法监听 %s，未启动服务。%v", cfg.Listen, err)
		}
		defer listener.Close()
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatal(err)
	}
	st, err := store.Open(filepath.Join(cfg.DataDir, "screener.db"))
	if err != nil {
		log.Fatal("db: ", err)
	}
	defer st.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	switch flag.Arg(0) {
	case "run":
		f, err := pipeline.Run(ctx, cfg, st, func(m string) { log.Println(m) })
		if err != nil {
			log.Fatal(err)
		}
		printResults(st, f, cfg)
	case "show":
		if flag.NArg() < 2 {
			log.Fatal("usage: screener show TICKER")
		}
		show(st, strings.ToUpper(flag.Arg(1)))
	case "profile":
		if flag.NArg() < 2 {
			log.Fatal("usage: screener profile TICKER")
		}
		run, _ := st.LatestDoneRun()
		if run == nil {
			log.Fatal("还没有完成的筛选")
		}
		raw, _ := st.Detail(run.ID, strings.ToUpper(flag.Arg(1)))
		if raw == nil {
			log.Fatalf("%s 不在筛选范围内", flag.Arg(1))
		}
		var e screen.Evaluation
		_ = json.Unmarshal(raw, &e)
		gw := gateway.New(cfg)
		out, _ := json.MarshalIndent(profile.Build(ctx, gw.ProfileClients(), profile.Company{CIK: e.CIK, Ticker: e.Ticker, Name: e.Name}), "", "  ")
		fmt.Println(string(out))
	case "alerts":
		res, err := api.New(ctx, cfg, st).Alerts.Scan(ctx)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("扫描 %d 家观察中的公司，触发 %d 条 %s\n", res.Companies, len(res.Fired), res.Delivery)
		for _, f := range res.Fired {
			fmt.Printf("  %-6s %s：%s\n", f.Ticker, f.Rule, f.Text)
		}
		for _, e := range res.Errors {
			fmt.Println("  错误:", e)
		}
	case "serve":
		addr := cfg.Listen
		if strings.HasSuffix(addr, ":0") {
			addr = listener.Addr().String()
		}
		log.Printf("http://%s", addr)
		app := api.New(ctx, cfg, st)
		go app.Alerts.Loop(ctx) // scheduled watchlist scans
		go app.AI.Loop(ctx)     // AI diagnosis queue + scheduled diagnoses
		srv := &http.Server{Addr: cfg.Listen, Handler: app.Handler()}
		go func() { <-ctx.Done(); _ = srv.Close() }()
		if *autoOpen {
			go func() {
				if err := openUI(addr); err != nil {
					log.Printf("服务已启动，无法自动打开页面。%v", err)
				}
			}()
		}
		if err := srv.Serve(listener); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	default:
		flag.Usage()
		os.Exit(2)
	}
}

// Only probe local addresses. Wildcard listeners must be reached via loopback
// for administrator requests, and the OS may have assigned an ephemeral port.
func localURL(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	p, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || p == 0 {
		return "", fmt.Errorf("无效监听地址 %q", addr)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	case "localhost":
	default:
		if !net.ParseIP(host).IsLoopback() {
			return "", errors.New("仅支持自动打开本机回环地址")
		}
	}
	return "http://" + net.JoinHostPort(host, port) + "/", nil
}

func openUI(addr string) error {
	url, err := localURL(addr)
	if err != nil {
		return err
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{}, // never forward local probes to a proxy
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	if err := checkUI(client, url); err != nil {
		return err
	}
	if err := exec.Command("open", url).Run(); err != nil {
		return fmt.Errorf("请手动打开 %s。%w", url, err)
	}
	return nil
}

func checkUI(client *http.Client, url string) error {
	home, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("无法连接选股系统。%w", err)
	}
	body, err := io.ReadAll(io.LimitReader(home.Body, 64<<10))
	home.Body.Close()
	if err != nil || home.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>CareySon 选股系统</title>") {
		return errors.New("未识别到选股系统首页，请检查端口和前端文件")
	}
	// An older server may serve the latest static files but lack the API.
	res, err := client.Get(url + "api/admin/thresholds")
	if err != nil {
		return fmt.Errorf("无法检查系统配置接口。%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return errors.New("检测到旧版选股服务，缺少系统配置接口。请在原启动窗口按 Control+C 停止旧服务，再打开 start.command")
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("系统配置接口返回 %s，请检查原服务日志", res.Status)
	}
	var settings struct {
		Revision string
		Values   struct {
			Dislocation struct{ MaxDrawdown *float64 }
		}
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&settings); err != nil ||
		settings.Revision == "" || settings.Values.Dislocation.MaxDrawdown == nil {
		return errors.New("系统配置接口不兼容，请检查原服务版本")
	}
	return nil
}

func printResults(st *store.Store, f *pipeline.Funnel, cfg config.Config) {
	fmt.Printf("\n漏斗：上市运营公司 %d → 有财报数据 %d → 质量 %d → 错位 %d → 凸性 %d（取行情 %d 家，用时 %.0fs）\n\n",
		f.Universe, f.WithFundamentals, f.Quality, f.Dislocation, f.Convexity, f.MarketFetched, f.Seconds)
	run, _ := st.LatestDoneRun()
	rows, err := st.Summaries(run.ID, 2)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%-6s %-28s %-5s %6s %7s %6s %6s %7s %6s %5s\n", "代码", "名称", "层", "回撤", "FCF收益", "分位", "上行", "下行", "凸性", "质量")
	for i, r := range rows {
		if i >= 40 {
			break
		}
		fmt.Printf("%-6s %-28.28s L%-4d %6s %7s %6s %6s %7s %6s %5.0f\n", r.Ticker, r.Name, r.Stage,
			p(r.Drawdown), p(r.FCFYield), p(r.Percentile), p(r.Upside), p(r.Downside), x(r.Convexity), r.Quality)
	}
	fmt.Println("\n关注样本：")
	for _, t := range cfg.AlwaysInclude {
		showBrief(st, run.ID, t)
	}
}

func showBrief(st *store.Store, runID int64, ticker string) {
	raw, _ := st.Detail(runID, ticker)
	if raw == nil {
		fmt.Printf("  %-5s 不在筛选范围\n", ticker)
		return
	}
	var e screen.Evaluation
	_ = json.Unmarshal(raw, &e)
	stop := "全部通过"
	for _, c := range e.Checks {
		if !c.Pass {
			stop = fmt.Sprintf("卡在 L%d「%s」: %s（要求 %s）", c.Layer, c.Name, c.Value, c.Rule)
			break
		}
	}
	fmt.Printf("  %-5s 通过 %d 层，质量分 %.0f，%s\n", ticker, e.Stage, e.Quality.Score, stop)
}

func show(st *store.Store, ticker string) {
	run, err := st.LatestDoneRun()
	if err != nil || run == nil {
		log.Fatal("还没有完成的筛选，先运行 screener run")
	}
	raw, _ := st.Detail(run.ID, ticker)
	if raw == nil {
		log.Fatalf("%s 不在筛选范围内", ticker)
	}
	var e screen.Evaluation
	_ = json.Unmarshal(raw, &e)
	fmt.Printf("%s %s  报告币种 %s  %s / %s  通过 %d 层\n\n", e.Ticker, e.Name, e.Currency, e.Sector, e.Industry, e.Stage)
	for _, c := range e.Checks {
		mark := "✓"
		if !c.Pass {
			mark = "✗"
		}
		fmt.Printf("  L%d %s %-22s %-28s 要求 %s\n", c.Layer, mark, c.Name, c.Value, c.Rule)
	}
	for _, h := range e.Hints {
		fmt.Printf("  [%s] %s\n", h.Kind, h.Text)
	}
	for _, n := range e.Notes {
		fmt.Printf("  注: %s\n", n)
	}
	fmt.Println("\n  财年末        收入        FCF     营业利润率")
	for _, y := range e.Years {
		opm := "—"
		if y.OpIncome != nil && y.Revenue != nil && *y.Revenue > 0 {
			opm = fmt.Sprintf("%.1f%%", *y.OpIncome / *y.Revenue * 100)
		}
		fmt.Printf("  %s %10s %10s %8s\n", y.End, big(y.Revenue), big(y.FCF), opm)
	}
}

func p(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", *v*100)
}

func x(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.1fx", *v)
}

func big(v *float64) string {
	if v == nil {
		return "—"
	}
	return fmt.Sprintf("%.2fB", *v/1e9)
}
