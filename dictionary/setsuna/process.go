package setsuna

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// request is a line to "setsuna-engine daemon".
type request struct {
	ID      int    `json:"id"`
	Context string `json:"context"`
	Reading string `json:"reading"`
}

// response is a line from it: that of a request, or the first one, which
// says that it has read the models.
type response struct {
	Ready      bool     `json:"ready"`
	ID         int      `json:"id"`
	Candidates []string `json:"candidates"`
	Error      string   `json:"error"`
}

// errExited: the engine exited (process.err tells why).
var errExited = errors.New("setsuna-engine exited")

// process is "setsuna-engine daemon" running.
type process struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	// ready is closed once it has read the models, and done once it has
	// exited.
	ready, done chan struct{}
	// answers are its responses, until it exits.
	answers chan response
	// asked and answered are the numbers of the last request and of the
	// last response read, for one at a time (Dictionary.busy).
	asked, answered int
	// reason is why it exited, once done is closed.
	reason error
}

// start runs command, the engine and its arguments.
func start(command []string) (*process, error) {
	cmd := exec.Command(command[0], command[1:]...)
	hideWindow(cmd)
	// A program that it left behind does not hold up the end.
	cmd.WaitDelay = time.Second
	var log tail
	cmd.Stderr = &log
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{
		cmd:   cmd,
		stdin: stdin,
		ready: make(chan struct{}),
		done:  make(chan struct{}),
		// Never more than one is on its way (ask).
		answers: make(chan response, 1),
	}
	go func() {
		defer close(p.done)
		err := p.read(stdout)
		p.stop()
		werr := cmd.Wait()
		p.reason = fmt.Errorf("%s: %w", command[0], cmp.Or(err, werr, errExited))
		if s := log.String(); s != "" {
			p.reason = fmt.Errorf("%w: %s", p.reason, s)
		}
	}()
	return p, nil
}

// read reads the responses until the end, or one that is none.
func (p *process) read(stdout io.Reader) error {
	lines := json.NewDecoder(bufio.NewReader(stdout))
	ready := false
	for {
		var r response
		if err := lines.Decode(&r); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("not a response: %w", err)
		}
		switch {
		case !ready && r.Ready:
			ready = true
			close(p.ready)
		case !ready || r.Ready:
			return errors.New("not a response: no ready line first")
		default:
			select {
			case p.answers <- r:
			default:
				return errors.New("a response without a request")
			}
		}
	}
}

// ask makes the request r and waits for its response. One that ctx did not
// wait for is still on its way: it is read first, so that the engine has one
// request at most, and a key typed does not wait for those before it.
func (p *process) ask(ctx context.Context, r request) (*response, error) {
	select {
	case <-p.ready:
	case <-p.done:
		return nil, errExited
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	for p.answered < p.asked {
		if _, err := p.answer(ctx); err != nil {
			return nil, err
		}
	}
	r.ID = p.asked + 1
	line, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	p.asked++
	if _, err := p.stdin.Write(append(line, '\n')); err != nil {
		p.stop()
		<-p.done
		return nil, errExited
	}
	a, err := p.answer(ctx)
	if err != nil {
		return nil, err
	}
	if a.ID != r.ID {
		return nil, fmt.Errorf("setsuna-engine answered %d for %d", a.ID, r.ID)
	}
	if a.Error != "" {
		return nil, errors.New(a.Error)
	}
	return a, nil
}

// answer reads a response.
func (p *process) answer(ctx context.Context) (*response, error) {
	select {
	case a := <-p.answers:
		p.answered++
		return &a, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.done:
		return nil, errExited
	}
}

// stop makes the engine exit: it has nothing to save.
func (p *process) stop() {
	p.stdin.Close()
	p.cmd.Process.Kill()
}

func (p *process) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// err is why the engine exited.
func (p *process) err() error {
	<-p.done
	return p.reason
}

// tail keeps the end of what is written to it.
type tail struct{ b []byte }

const maxTail = 1000

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if n := len(t.b) - maxTail; n > 0 {
		t.b = t.b[:copy(t.b, t.b[n:])]
	}
	return len(p), nil
}

// String is it as one line, without the settings that the engine says when
// it starts.
func (t *tail) String() string {
	var out []string
	for l := range strings.Lines(string(bytes.ToValidUTF8(t.b, nil))) {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "[engine]") {
			out = append(out, l)
		}
	}
	return strings.Join(out, " ")
}
