// main.go — Story 11 T7: cmd/farm entry point (generalizes cmd/bench).
//
// Stdout is the control plane only (JSON-lines): obs_batch_ready,
// episode_end, shutdown. Diagnostics and warnings go to stderr. The mmap data
// plane file is the only other artifact.
//
// Exit codes: 0 clean (trainer shut down, stdin EOF, max-episodes reached,
// help requested) · 1 runtime error (protocol violation, mmap/IO failure) ·
// 2 argument/validation error.
package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
)

// stdioIO is the production farmIO: stdout for the control plane, stdin-fed
// channel for trainer messages.
type stdioIO struct {
	out    *bufio.Writer
	msgs   <-chan any
	stderr io.Writer
}

func (s *stdioIO) Emit(msg any) error {
	b, err := encodeMessage(msg)
	if err != nil {
		return err
	}
	if _, err := s.out.Write(b); err != nil {
		return err
	}
	return s.out.Flush()
}

func (s *stdioIO) WaitMessage() (any, bool) {
	msg, ok := <-s.msgs
	return msg, ok
}

func (s *stdioIO) PeekMessage() (any, bool, error) {
	select {
	case msg, ok := <-s.msgs:
		if !ok {
			return nil, false, io.EOF
		}
		return msg, true, nil
	default:
		return nil, false, nil
	}
}

// readControlPlane is the sole producer on the farm's input channel: it
// parses one JSON line per message and never blocks the scheduler beyond the
// channel buffer (the reader is idle-cheap and the channel is buffered).
// Its goroutine's only droppable work is logging malformed lines to stderr.
func readControlPlane(in io.Reader, out chan<- any, stderr io.Writer) {
	defer close(out)
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		msg, err := parseControlMessage(line)
		if err != nil {
			fmt.Fprintf(stderr, "farm: ignoring control line: %v\n", err)
			continue
		}
		out <- msg
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(stderr, "farm: control-plane read error: %v\n", err)
	}
}

func main() {
	cfg, err := parseFlags(os.Args[1:], os.Stderr)
	if err != nil {
		var he errHelp
		if errors.As(err, &he) {
			os.Exit(0)
		}
		fmt.Fprintln(os.Stderr, "farm:", err)
		os.Exit(2)
	}

	// Schema check at startup: a mismatch is a hard error.
	if err := checkSchemaVersion(); err != nil {
		fmt.Fprintln(os.Stderr, "farm:", err)
		os.Exit(1)
	}

	ring, err := openRing(cfg.resolvedMmap(), 2*cfg.batch)
	if err != nil {
		fmt.Fprintln(os.Stderr, "farm:", err)
		os.Exit(1)
	}
	defer ring.close()

	msgs := make(chan any, 128)
	go readControlPlane(os.Stdin, msgs, os.Stderr)

	farm := newFarm(cfg, ring)
	io := &stdioIO{out: bufio.NewWriter(os.Stdout), msgs: msgs, stderr: os.Stderr}
	if err := farm.run(io); err != nil {
		fmt.Fprintln(os.Stderr, "farm:", err)
		os.Exit(1)
	}
}
