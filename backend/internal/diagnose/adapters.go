package diagnose

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EngineAdapter encapsulates one locally installed, logged-in agent CLI:
// sandboxed invocation arguments, and structured output parsing.
type EngineAdapter interface {
	Name() string
	Label() string
	ManualOnly() bool
	Concurrency() int
	BuildInvocation(o runOpts, dir, promptFile, outFile, prompt string, schema []byte) (args []string, stdin string, err error)
	ParseOutput(o runOpts, outFile string, stdout, stderr []byte) (*runOutput, error)
}

var adapters = []EngineAdapter{
	codexAdapter{},
	claudeAdapter{},
	agyAdapter{},
	grokAdapter{},
}

var adapterByName = func() map[string]EngineAdapter {
	m := make(map[string]EngineAdapter, len(adapters))
	for _, a := range adapters {
		m[a.Name()] = a
	}
	return m
}()

// ---------- codex ----------

type codexAdapter struct{}

func (codexAdapter) Name() string     { return "codex" }
func (codexAdapter) Label() string    { return "Codex（ChatGPT 订阅）" }
func (codexAdapter) ManualOnly() bool { return false }
func (codexAdapter) Concurrency() int { return 3 }

func (codexAdapter) BuildInvocation(o runOpts, dir, _, outFile, prompt string, schema []byte) ([]string, string, error) {
	schemaFile := filepath.Join(dir, "schema.json")
	if err := os.WriteFile(schemaFile, schema, 0o644); err != nil {
		return nil, "", err
	}
	args := []string{"exec", "--skip-git-repo-check", "--ephemeral", "-s", "read-only", "-C", dir,
		"--output-schema", schemaFile, "-o", outFile, "--color", "never"}
	if m, eff, ok := strings.Cut(o.Model, ":"); ok {
		args = append(args, "--ignore-user-config")
		if m != "" {
			args = append(args, "-m", m)
		}
		if eff != "" {
			args = append(args, "-c", fmt.Sprintf("model_reasoning_effort=%q", eff))
		}
	} else {
		args = append(args, "-c", "notify=[]", "-c", "mcp_servers={}", "-c", `web_search="disabled"`)
		if o.Model != "" {
			args = append(args, "-m", o.Model)
		}
	}
	return append(args, "-"), prompt, nil
}

func (codexAdapter) ParseOutput(o runOpts, outFile string, stdout, stderr []byte) (*runOutput, error) {
	b, err := os.ReadFile(outFile)
	if err != nil {
		return nil, fmt.Errorf("codex 没有输出结果：%s", tail(string(stderr)+string(stdout), 600))
	}
	out := &runOutput{JSON: extractJSON(b), Model: o.Model}
	if out.Model == "" {
		for _, line := range strings.Split(string(stderr)+"\n"+string(stdout), "\n") {
			if m, ok := strings.CutPrefix(strings.TrimSpace(line), "model: "); ok {
				out.Model = m
				break
			}
		}
	}
	return out, nil
}

// ---------- claude ----------

type claudeAdapter struct{}

func (claudeAdapter) Name() string     { return "claude" }
func (claudeAdapter) Label() string    { return "Claude Code（Claude 订阅）" }
func (claudeAdapter) ManualOnly() bool { return true }
func (claudeAdapter) Concurrency() int { return 1 }

func (claudeAdapter) BuildInvocation(o runOpts, _, _, _, prompt string, schema []byte) ([]string, string, error) {
	args := []string{"-p", "--output-format", "json", "--json-schema", string(schema), "--tools", "", "--no-session-persistence"}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	return args, prompt, nil
}

func (claudeAdapter) ParseOutput(o runOpts, _ string, stdout, _ []byte) (*runOutput, error) {
	return parseEnvelopeOutput("claude", o, stdout)
}

// ---------- agy ----------

type agyAdapter struct{}

func (agyAdapter) Name() string     { return "agy" }
func (agyAdapter) Label() string    { return "Antigravity（Google 账号 · Gemini）" }
func (agyAdapter) ManualOnly() bool { return false }
func (agyAdapter) Concurrency() int { return 1 }

func (agyAdapter) BuildInvocation(o runOpts, _, _, _, prompt string, schema []byte) ([]string, string, error) {
	args := []string{"-p", prompt, "--output-format", "json", "--json-schema", string(schema), "--sandbox",
		"--disable-slash-commands", "--print-timeout", o.Timeout.String()}
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	return args, "", nil
}

func (agyAdapter) ParseOutput(o runOpts, _ string, stdout, _ []byte) (*runOutput, error) {
	return parseEnvelopeOutput("agy", o, stdout)
}

// ---------- grok ----------

type grokAdapter struct{}

func (grokAdapter) Name() string     { return "grok" }
func (grokAdapter) Label() string    { return "Grok（X / xAI 账号）" }
func (grokAdapter) ManualOnly() bool { return false }
func (grokAdapter) Concurrency() int { return 1 }

func (grokAdapter) BuildInvocation(o runOpts, dir, promptFile, _, _ string, schema []byte) ([]string, string, error) {
	// Grok's --tools allow-list silently falls back to *all* tools when a name is unknown, so
	// tools are removed by deny-list instead, and nothing is auto-approved: dontAsk denies
	// anything not explicitly allowed. The X search tools run on xAI's side.
	deny := grokLocalTools
	if !o.Search {
		deny += "," + grokSearchTools
	}
	args := []string{"--prompt-file", promptFile, "--output-format", "json", "--json-schema", string(schema),
		"--cwd", dir, "--no-subagents", "--no-plan", "--disallowed-tools", deny, "--permission-mode", "dontAsk"}
	if o.Search {
		args = append(args, "--allow", "web_search", "--allow", "web_fetch", "--allow", "open_page", "--max-turns", "40")
	} else {
		args = append(args, "--disable-web-search", "--max-turns", "4")
	}
	if o.Model != "" {
		args = append(args, "-m", o.Model)
	}
	return args, "", nil
}

func (grokAdapter) ParseOutput(o runOpts, _ string, stdout, _ []byte) (*runOutput, error) {
	out, err := parseEnvelopeOutput("grok", o, stdout)
	if err != nil {
		return nil, err
	}
	out.Meta.MaxTurns = 4
	if o.Search {
		out.Meta.MaxTurns, out.Meta.Tools = 40, grokXTools
	}
	return out, nil
}

func parseEnvelopeOutput(engine string, o runOpts, stdout []byte) (*runOutput, error) {
	js, model, err := parseEnvelope(engine, stdout)
	if err != nil {
		return nil, err
	}
	out := &runOutput{JSON: js, Model: o.Model}
	if out.Model == "" {
		out.Model = model
	}
	usageOf(stdout, &out.Meta)
	return out, nil
}
