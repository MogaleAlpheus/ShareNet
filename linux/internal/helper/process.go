package helper

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// StartOptions configures a privileged helper launch.
type StartOptions struct {
	// Executable is the helper-capable binary (sharenet). It must be absolute.
	Executable string
	// Args are passed after the executable. Normally just "helper".
	Args []string
	// Pkexec overrides the pkexec path (tests use it).
	Pkexec string
	// HandshakeTimeout bounds the first Status call. The polkit prompt can stay
	// open for a while, so this is deliberately generous.
	HandshakeTimeout time.Duration
}

// Process is a helper running as root and the RPC client bound to it.
type Process struct {
	cmd    *exec.Cmd
	client *Client
	stdin  io.WriteCloser
	stdout io.ReadCloser

	mu      sync.Mutex
	closed  bool
	waitErr error
	done    chan struct{}
}

// Start launches the helper through pkexec and waits until it answers.
func Start(options StartOptions) (*Process, error) {
	if options.Executable == "" {
		return nil, errors.New("no helper executable was found")
	}
	absolute, err := filepath.Abs(options.Executable)
	if err != nil {
		return nil, err
	}
	if !isExecutable(absolute) {
		return nil, fmt.Errorf("%s is not executable", absolute)
	}

	pkexec := options.Pkexec
	if pkexec == "" {
		pkexec, err = exec.LookPath("pkexec")
		if err != nil {
			return nil, errors.New(
				"pkexec is required to grant ShareNet administrator rights: " +
					"install polkit (Fedora: sudo dnf install polkit)",
			)
		}
	}

	args := append([]string{absolute}, options.Args...)
	cmd := exec.Command(pkexec, args...)
	// Put pkexec and the helper it spawns in one process group, so a forced
	// stop cannot leave a root helper behind.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = os.Stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not start pkexec: %w", err)
	}

	conn := &pipeConn{reader: stdout, writer: stdin}
	process := &Process{
		cmd:    cmd,
		client: NewClient(conn),
		stdin:  stdin,
		stdout: stdout,
		done:   make(chan struct{}),
	}
	go func() {
		process.waitErr = cmd.Wait()
		close(process.done)
	}()

	timeout := options.HandshakeTimeout
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	if _, err := process.waitForStatus(timeout); err != nil {
		process.Stop()
		return nil, fmt.Errorf("the administrator helper did not start: %w", err)
	}
	return process, nil
}

// Client returns the RPC client. It is valid until Stop is called.
func (p *Process) Client() *Client {
	if p == nil {
		return nil
	}
	return p.client
}

// Alive reports whether the helper process is still running.
func (p *Process) Alive() bool {
	if p == nil {
		return false
	}
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// Stop disconnects the tunnel and shuts the helper down. It is safe to call
// more than once.
func (p *Process) Stop() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.closed = true
	p.mu.Unlock()

	// Ask the controller to put networking back before the process exits.
	disconnected := make(chan struct{})
	go func() {
		_ = p.client.Disconnect()
		close(disconnected)
	}()
	select {
	case <-disconnected:
	case <-time.After(10 * time.Second):
	}

	// Closing stdin makes the helper's RPC loop see EOF and exit.
	_ = p.stdin.Close()
	_ = p.client.Close()

	select {
	case <-p.done:
		return
	case <-time.After(10 * time.Second):
	}

	// pkexec and the helper share a process group; signal the whole group.
	if p.cmd.Process != nil {
		_ = syscall.Kill(-p.cmd.Process.Pid, syscall.SIGKILL)
	}
	<-p.done
}

func (p *Process) waitForStatus(timeout time.Duration) (Status, error) {
	type result struct {
		status Status
		err    error
	}
	finished := make(chan result, 1)
	go func() {
		status, err := p.client.Status()
		finished <- result{status: status, err: err}
	}()

	select {
	case answer := <-finished:
		return answer.status, answer.err
	case <-p.done:
		// pkexec exited before answering (usually the user cancelled the
		// polkit prompt).
		if exitErr, ok := p.waitErr.(*exec.ExitError); ok {
			switch exitErr.ExitCode() {
			case 126:
				return Status{}, errors.New("administrator rights were not granted; the password prompt was cancelled")
			case 127:
				return Status{}, errors.New(
					"administrator rights could not be obtained; install ShareNet so its polkit action is available",
				)
			}
		}
		return Status{}, fmt.Errorf("the helper exited before it was ready: %v", p.waitErr)
	case <-time.After(timeout):
		return Status{}, errors.New("the polkit prompt timed out")
	}
}

// FindExecutable looks for the helper-capable sharenet binary. Set
// SHARENET_HELPER to override it.
func FindExecutable() (string, error) {
	if override := os.Getenv("SHARENET_HELPER"); override != "" {
		absolute, err := filepath.Abs(override)
		if err != nil {
			return "", err
		}
		if !isExecutable(absolute) {
			return "", fmt.Errorf("SHARENET_HELPER points to %s, which is not executable", absolute)
		}
		return absolute, nil
	}

	if executable, err := os.Executable(); err == nil {
		dir := filepath.Dir(executable)
		// Installed layouts put sharenet beside the desktop binary; development
		// layouts keep it in dist/ or tools/ a few levels up.
		for level := 0; level < 6 && dir != "" && dir != "/" && dir != "."; level++ {
			for _, name := range []string{"sharenet", "sharenet-cli", "dist/sharenet", "tools/sharenet"} {
				candidate := filepath.Join(dir, name)
				if isExecutable(candidate) {
					return candidate, nil
				}
			}
			dir = filepath.Dir(dir)
		}
	}

	path, err := exec.LookPath("sharenet")
	if err != nil {
		return "", errors.New(
			"could not find the sharenet helper beside this program or on PATH; " +
				"reinstall ShareNet or set SHARENET_HELPER",
		)
	}
	return filepath.Abs(path)
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode()&0o111 != 0
}

// pipeConn adapts a child's stdin/stdout to the io.ReadWriteCloser net/rpc
// wants.
type pipeConn struct {
	reader io.ReadCloser
	writer io.WriteCloser
}

func (c *pipeConn) Read(p []byte) (int, error)  { return c.reader.Read(p) }
func (c *pipeConn) Write(p []byte) (int, error) { return c.writer.Write(p) }
func (c *pipeConn) Close() error {
	writerErr := c.writer.Close()
	readerErr := c.reader.Close()
	if writerErr != nil {
		return writerErr
	}
	return readerErr
}
