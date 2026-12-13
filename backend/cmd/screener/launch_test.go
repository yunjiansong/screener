package main

import (
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"stockscreener/internal/config"
)

func TestLocalURL(t *testing.T) {
	for addr, want := range map[string]string{
		config.Default().Listen: "http://127.0.0.1:8090/",
		"localhost:8191":        "http://localhost:8191/",
		"127.0.0.2:8123":        "http://127.0.0.2:8123/",
		":8100":                 "http://127.0.0.1:8100/",
		"0.0.0.0:8100":          "http://127.0.0.1:8100/",
		"[::]:8123":             "http://[::1]:8123/",
		"[::1]:8091":            "http://[::1]:8091/",
		"example.org:8090":      "",
		"192.0.2.10:8090":       "",
		"127.0.0.1:0":           "",
		"127.0.0.1:65536":       "",
		"invalid":               "",
	} {
		if got, err := localURL(addr); got != want || (err == nil) != (want != "") {
			t.Errorf("localURL(%q) = %q, %v, want %q", addr, got, err, want)
		}
	}
}

type uiTransport func(*http.Request) (*http.Response, error)

func (f uiTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCheckUI(t *testing.T) {
	const home = "<title>CareySon 选股系统</title>"
	const valid = `{"revision":"0","values":{"dislocation":{"maxDrawdown":-0.2}}}`
	for _, tt := range []struct {
		name, title string
		status      int // zero means never probe the API
		payload     string
		wantError   string
	}{
		{"current", home, 200, valid, ""},
		{"old server with current frontend", home, 404, "", "旧版选股服务"},
		{"other service", "<title>Other</title>", 0, "", "未识别"},
		{"forbidden", home, 403, "", "配置接口返回"},
		{"SPA fallback", home, 200, home, "不兼容"},
		{"missing threshold", home, 200, `{"revision":"1","values":{}}`, "不兼容"},
		{"missing revision", home, 200, `{"values":{"dislocation":{"maxDrawdown":-0.2}}}`, "不兼容"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: uiTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.Host != "127.0.0.1:8191" {
					t.Fatalf("unexpected request %s %s", req.Method, req.URL)
				}
				status, body := http.StatusOK, tt.title
				switch req.URL.Path {
				case "/":
				case "/api/admin/thresholds":
					status, body = tt.status, tt.payload
				default:
					t.Fatal(req.URL)
				}
				return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			err := checkUI(client, "http://127.0.0.1:8191/")
			if (err != nil) != (tt.wantError != "") || (err != nil && !strings.Contains(err.Error(), tt.wantError)) {
				t.Fatalf("checkUI() = %v, want %q", err, tt.wantError)
			}
			if tt.status == 0 && calls != 1 || tt.status != 0 && calls != 2 {
				t.Fatalf("unexpected probe count %d", calls)
			}
		})
	}
}

// Run the fatal startup path in a subprocess with a syntactically invalid
// address. This cannot create a listener or contact a running service.
func TestBindFailureBeforeStore(t *testing.T) {
	if path := os.Getenv("SCREENER_TEST_BAD_BIND_CONFIG"); path != "" {
		os.Args = []string{"screener", "-config", path, "-open", "serve"}
		flag.CommandLine = flag.NewFlagSet("screener", flag.ExitOnError)
		main()
		return
	}
	dir := t.TempDir()
	data := filepath.Join(dir, "data")
	path := filepath.Join(dir, "config.json")
	b, err := json.Marshal(map[string]string{"listen": "invalid:listen:address", "dataDir": data})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestBindFailureBeforeStore$")
	cmd.Env = append(os.Environ(), "SCREENER_TEST_BAD_BIND_CONFIG="+path)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "无法监听") {
		t.Fatalf("unexpected startup result: %s, %v", out, err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("data directory touched after failed bind: %v", err)
	}
}
