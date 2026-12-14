package agents

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

type CLIRunner interface {
	Detect() []DetectedCLI
	Run(ctx context.Context, cliID, workspaceDir, prompt string, imagePaths []string) (string, error)
}

type cliSpec struct {
	id   string
	name string
	bin  string
}

var supportedCLIs = []cliSpec{
	{id: "agy", name: "Antigravity (agy)", bin: "agy"},
	{id: "codex", name: "OpenAI Codex (codex)", bin: "codex"},
	{id: "claude", name: "Claude Code (claude)", bin: "claude"},
	{id: "gemini", name: "Gemini CLI (gemini)", bin: "gemini"},
}

type LocalCLIRunner struct {
	Timeout time.Duration
}

func NewLocalCLIRunner() *LocalCLIRunner {
	return &LocalCLIRunner{Timeout: 3 * time.Minute}
}

func (r *LocalCLIRunner) Detect() []DetectedCLI {
	out := make([]DetectedCLI, 0, len(supportedCLIs))
	for _, spec := range supportedCLIs {
		p, err := exec.LookPath(spec.bin)
		out = append(out, DetectedCLI{
			ID:         spec.id,
			Name:       spec.name,
			BinaryPath: p,
			Available:  err == nil && p != "",
		})
	}
	return out
}

func (r *LocalCLIRunner) Run(ctx context.Context, cliID, workspaceDir, prompt string, imagePaths []string) (string, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 3 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var (
		bin  string
		args []string
	)
	switch strings.ToLower(strings.TrimSpace(cliID)) {
	case "agy":
		bin = "agy"
		args = []string{"-p", prompt, "--sandbox", "--disable-slash-commands"}
	case "codex":
		bin = "codex"
		args = []string{"exec", "-C", workspaceDir, "-s", "read-only", "--skip-git-repo-check"}
		// Attach up to 10 staged images directly for multimodal inspection.
		maxAttach := len(imagePaths)
		if maxAttach > 10 {
			maxAttach = 10
		}
		for _, img := range imagePaths[:maxAttach] {
			args = append(args, "-i", img)
		}
		args = append(args, prompt)
	case "claude":
		bin = "claude"
		args = []string{"-p", prompt, "--allowedTools", "Read,Glob,Grep,LS"}
	case "gemini":
		bin = "gemini"
		args = []string{"-p", prompt}
	default:
		return "", fmt.Errorf("unsupported agent CLI %q (allowed: agy, codex, claude, gemini)", cliID)
	}

	resolvedBin, err := exec.LookPath(bin)
	if err != nil {
		return "", fmt.Errorf("%s CLI is not installed or not in PATH", bin)
	}

	cmd := exec.CommandContext(runCtx, resolvedBin, args...)
	cmd.Dir = workspaceDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		errText := strings.TrimSpace(stderr.String())
		if errText == "" {
			errText = strings.TrimSpace(stdout.String())
		}
		if errText != "" {
			return "", fmt.Errorf("%s failed: %w\n%s", bin, err, errText)
		}
		return "", fmt.Errorf("%s failed: %w", bin, err)
	}

	reply := strings.TrimSpace(stdout.String())
	if reply == "" {
		reply = strings.TrimSpace(stderr.String())
	}
	if reply == "" {
		reply = "(No output returned by " + bin + ")"
	}
	return reply, nil
}
