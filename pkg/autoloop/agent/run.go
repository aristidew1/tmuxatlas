package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/loops"
)

const defaultTimeout = 45 * time.Minute

// Run executes one action and always returns a Result: failures are reported in Err.
func Run(ctx context.Context, req Request) Result {
	started := time.Now()
	res := run(ctx, req)
	res.Duration = time.Since(started)
	return res
}

func run(ctx context.Context, req Request) Result {
	schemaPath := ""
	if req.CLI == Codex && len(req.Schema) > 0 {
		f, err := os.CreateTemp("", "atlas-schema-*.json")
		if err != nil {
			return Result{Err: err.Error(), ExitCode: 1}
		}
		_, werr := f.Write(req.Schema)
		f.Close()
		defer os.Remove(f.Name())
		if werr != nil {
			return Result{Err: werr.Error(), ExitCode: 1}
		}
		schemaPath = f.Name()
	}
	args, err := Args(req, schemaPath)
	if err != nil {
		return Result{Err: err.Error(), ExitCode: 1}
	}
	bin := req.Binary
	if bin == "" {
		bin, err = exec.LookPath(req.CLI)
		if err != nil {
			return Result{Err: fmt.Sprintf("%s introuvable : %v", req.CLI, err), ExitCode: 127}
		}
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Dir = req.Dir
	cmd.Env = Environment(req)
	cmd.Stdin = nil // /dev/null: Codex waits for more input on an open stdin
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3 * time.Second

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{Err: err.Error(), ExitCode: 1}
	}
	stderr := &tail{max: 16 * 1024}
	var logFile *os.File
	if req.LogPath != "" {
		if err := os.MkdirAll(filepath.Dir(req.LogPath), 0o700); err == nil {
			logFile, _ = os.OpenFile(req.LogPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		}
	}
	if logFile != nil {
		defer logFile.Close()
		cmd.Stderr = io.MultiWriter(stderr, logFile)
	} else {
		cmd.Stderr = stderr
	}
	if err := cmd.Start(); err != nil {
		return Result{Err: err.Error(), ExitCode: 1}
	}
	if req.OnStart != nil {
		req.OnStart(cmd.Process.Pid)
	}

	parser := NewParser(req.CLI)
	quotaSeen := 0
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if logFile != nil {
			_, _ = logFile.WriteString(line + "\n")
		}
		for _, ev := range parser.Line(line) {
			if req.OnEvent != nil && ev != "" {
				req.OnEvent(ev)
			}
		}
		if req.OnQuota != nil {
			if qs := parser.Quotas(); len(qs) != quotaSeen {
				quotaSeen = len(qs)
				for _, q := range qs {
					req.OnQuota(q)
				}
			}
		}
	}
	// Drain what the scanner could not read (a line over 16 MiB) so the CLI never blocks.
	_, _ = io.Copy(io.Discard, stdout)
	waitErr := cmd.Wait()

	res := parser.Finish()
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = 1
		}
	}
	switch {
	case ctx.Err() != nil:
		res.Interrupted = true
		res.Err = "interrompu"
		return res
	case runCtx.Err() == context.DeadlineExceeded:
		res.Err = fmt.Sprintf("délai dépassé (%s)", timeout)
		return res
	}
	if res.ExitCode != 0 && res.Err == "" {
		res.Err = fmt.Sprintf("%s s’est terminé avec le code %d", req.CLI, res.ExitCode)
	}
	if res.ExitCode != 0 || res.Err != "" {
		text := stderr.String() + "\n" + res.Err + "\n" + res.Text
		code := res.ExitCode
		if code == 0 {
			code = 1
		}
		if limited, resetAt, reason := loops.DetectRateLimit(text, code, time.Now()); limited {
			res.RateLimited = true
			if resetAt.After(res.ResetAt) {
				res.ResetAt = resetAt
			}
			if reason != "" {
				res.Err = reason
			}
		}
		if res.Err == fmt.Sprintf("%s s’est terminé avec le code %d", req.CLI, res.ExitCode) {
			if msg := lastLine(stderr.String()); msg != "" {
				res.Err += " : " + msg
			}
		}
	}
	return res
}

// tail keeps the end of a stream.
type tail struct {
	max  int
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if len(t.data) > t.max {
		t.data = t.data[len(t.data)-t.max:]
	}
	return len(p), nil
}

func (t *tail) String() string { return string(t.data) }

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return shorten(l, 200)
		}
	}
	return ""
}
