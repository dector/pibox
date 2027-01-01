package tools

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"time"

	"github.com/dector/pibox"
)

type bashConfig struct {
	timeout  time.Duration
	env      []string
	maxBytes int
}

// BashOption configures the bash tool.
type BashOption func(*bashConfig)

// WithTimeout changes the default 30 second command timeout.
func WithTimeout(d time.Duration) BashOption {
	return func(c *bashConfig) {
		if d > 0 {
			c.timeout = d
		}
	}
}

// WithEnv supplies the complete environment as KEY=value entries. By default
// bash starts with an empty environment, not the application's credentials.
func WithEnv(env ...string) BashOption { return func(c *bashConfig) { c.env = slices.Clone(env) } }

// WithMaxOutputBytes changes the default 64 KiB combined stdout/stderr limit.
func WithMaxOutputBytes(n int) BashOption {
	return func(c *bashConfig) {
		if n > 0 {
			c.maxBytes = n
		}
	}
}

// Bash registers bash. This grants arbitrary host execution; dir is only
// the initial working directory, not a filesystem or network boundary.
func Bash(dir string, opts ...BashOption) pibox.Option {
	c := bashConfig{timeout: 30 * time.Second, maxBytes: defaultBytes}
	for _, opt := range opts {
		opt(&c)
	}
	tool := spec("bash", "Run a Bash command and return combined stdout/stderr and exit code.", object{
		"command": str("Shell command to execute"),
	}, "command")
	return pibox.WithTool(tool, func(ctx context.Context, in struct{ Command string }) (object, error) {
		if in.Command == "" {
			return nil, errors.New("command is required")
		}
		ctx, cancel := context.WithTimeout(ctx, c.timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "bash", "--noprofile", "--norc", "-c", in.Command)
		cmd.Dir = dir
		cmd.Env = append([]string{}, c.env...)
		cmd.WaitDelay = time.Second
		configureCancel(cmd)
		out := &boundedOutput{remaining: c.maxBytes}
		cmd.Stdout = out
		cmd.Stderr = out
		err := cmd.Run()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			return nil, err
		}
		return object{"output": out.buf.String(), "exitCode": cmd.ProcessState.ExitCode(), "truncated": out.truncated}, nil
	})
}

type boundedOutput struct {
	buf       bytes.Buffer
	remaining int
	truncated bool
}

// Keep draining the pipe after hitting the storage limit.
func (o *boundedOutput) Write(b []byte) (int, error) {
	n := min(len(b), o.remaining)
	o.buf.Write(b[:n])
	o.remaining -= n
	if n < len(b) {
		o.truncated = true
	}
	return len(b), nil
}
