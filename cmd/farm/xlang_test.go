// xlang_test.go — Story 11 Wave 2 follow-up: cross-language interoperability
// of the §3b actions envelope and the §3a data plane.
//
// The Python trainer side (ml/protocol.py: ControlPlaneClient, DataPlaneReader,
// ActionPayload) is driven against the Go farm end-to-end:
//
//  1. trainer-shaped §3b actions (flat env_id/cmd/target_x/target_y, NO
//     batch_seq) are consumed and applied by the farm — non-skip move-to
//     commands change env state (their digests diverge from the all-skip
//     control, while the skip env stays identical);
//  2. the farm's §3a ring is parsed byte-exact by the Python DataPlaneReader
//     (sha256 agreement between the Go-side file and the Python-side read);
//  3. malformed control lines hard-error the farm binary (exit 1, never a
//     stall), and stdout stays strictly JSON-lines;
//  4. determinism: same seed + same action sequence => identical digest chain
//     through the fixed path (two independent runs).
//
// Runtime is kept small: batch=4, horizon=6, act interval 1.
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"citiesandzombies/game"
)

// xlangConfig is the small deterministic config for the cross-language tests:
// batch=4 envs, tiny horizon, act interval 1 (every tick is a decision tick),
// and a hard episode cap so the farm exits after one full wave of episodes.
func xlangConfig(batch int, horizon int64) config {
	return config{
		batch:       batch,
		seed:        42,
		waveGrowth:  game.WaveGrowth,
		waveInt:     game.WaveInterval,
		scoreWt:     game.ScoreWeight,
		horizon:     horizon,
		actInterval: 1,
		maxEpisodes: int64(batch),
		numUnits:    game.InitialUnits,
	}
}

// repoRoot walks up from the test's working directory (cmd/farm) to go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("go.mod not found above %s", dir)
		}
		dir = parent
	}
}

// driverScript is the Python trainer driver (cmd/farm/testdata).
func driverScript(t *testing.T) string {
	t.Helper()
	p := filepath.Join(repoRoot(t), "cmd", "farm", "testdata", "trainer_driver.py")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("trainer driver: %v", err)
	}
	return p
}

// buildFarmBinary builds cmd/farm for the subprocess scenarios (the go build
// cache makes repeat builds cheap).
func buildFarmBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "farm")
	cmd := exec.Command("go", "build", "-o", bin, "./cmd/farm")
	cmd.Dir = repoRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/farm: %v\n%s", err, out)
	}
	return bin
}

// xlangRunResult mirrors the Python driver's result JSON.
type xlangRunResult struct {
	Mode          string      `json:"mode"`
	SchemaVersion int         `json:"schema_version"`
	FirstEnvIDs   []int       `json:"first_env_ids"`
	SlotCount     int         `json:"slot_count"`
	SlotBytes     int         `json:"slot_bytes"`
	SHA256        string      `json:"sha256"`
	Ends          int         `json:"ends"`
	Digests       []string    `json:"digests"`
	EndsDetail    []endDetail `json:"ends_detail"`
	NBatches      int         `json:"n_batches"`
}

// endDetail is one episode_end record as the driver collected it: the episode
// sequence and the per-episode params hash (protocol §5) — the observable
// attribution of an outcome to the exact configuration it ran under.
type endDetail struct {
	EpisodeSeq int64  `json:"episode_seq"`
	ParamsHash string `json:"params_hash"`
}

// pipeIO bridges an in-process farm's control plane to a Python trainer
// subprocess over pipes: Emit writes to the subprocess's stdin; a reader
// goroutine feeds parseControlMessage-decoded messages from its stdout.
type pipeIO struct {
	in   *bufio.Reader
	out  io.WriteCloser
	msgs chan any
	errs chan error
}

func newPipeIO(stdout io.Reader, stdin io.WriteCloser) *pipeIO {
	p := &pipeIO{
		in:   bufio.NewReader(stdout),
		out:  stdin,
		msgs: make(chan any, 256),
		errs: make(chan error, 8),
	}
	go func() {
		sc := bufio.NewScanner(p.in)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 {
				continue
			}
			msg, err := parseControlMessage(line)
			if err != nil {
				select {
				case p.errs <- err:
				default:
				}
				return
			}
			p.msgs <- msg
		}
		close(p.msgs)
	}()
	return p
}

func (p *pipeIO) Emit(msg any) error {
	b, err := encodeMessage(msg)
	if err != nil {
		return err
	}
	_, err = p.out.Write(b)
	return err
}

func (p *pipeIO) WaitMessage() (any, bool) {
	m, ok := <-p.msgs
	return m, ok
}

func (p *pipeIO) PeekMessage() (any, bool, error) {
	select {
	case m, ok := <-p.msgs:
		if !ok {
			return nil, false, io.EOF
		}
		return m, true, nil
	default:
		return nil, false, nil
	}
}

// runTrainerScenario starts the Python trainer driver against an in-process
// farm bridged by pipes and returns the driver's result, the farm (for direct
// world inspection) and the ring path. diag receives the farm's stderr
// diagnostics (nil = os.Stderr).
func runTrainerScenario(t *testing.T, mode string, cfg config, diag io.Writer) (xlangRunResult, *farm, string) {
	t.Helper()
	tmp := t.TempDir()
	ringPath := filepath.Join(tmp, "ring.bin")
	resultPath := filepath.Join(tmp, "result.json")

	r, err := openRing(ringPath, 2*cfg.batch)
	if err != nil {
		t.Fatalf("openRing: %v", err)
	}
	t.Cleanup(func() { r.close() })
	f := newFarm(cfg, r)
	if diag != nil {
		f.diag = diag
	}

	// Two pipes: go -> python (farm stdin) and python -> go (farm stdout).
	pyInR, pyInW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	pyOutR, pyOutW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	py := exec.Command("python3", driverScript(t), mode, ringPath, resultPath)
	py.Stdin = pyInR
	py.Stdout = pyOutW
	py.Stderr = os.Stderr // driver diagnostics: stderr only
	if err := py.Start(); err != nil {
		t.Fatalf("start python trainer: %v", err)
	}
	pyOutW.Close() // Go keeps only the read end

	pio := newPipeIO(pyOutR, pyInW)
	runErr := make(chan error, 1)
	go func() { runErr <- f.run(pio) }()

	// The farm must not stall: it exits on max-episodes; closing the
	// trainer's stdin write end then lets the driver see EOF and unwind.
	select {
	case err := <-runErr:
		if err != nil {
			t.Fatalf("farm run: %v", err)
		}
		pyInW.Close()
	case <-time.After(30 * time.Second):
		_ = py.Process.Kill()
		t.Fatal("farm stalled")
	}
	pyDone := make(chan error, 1)
	go func() { pyDone <- py.Wait() }()
	select {
	case err := <-pyDone:
		if err != nil {
			t.Fatalf("python trainer driver: %v", err)
		}
	case <-time.After(120 * time.Second):
		_ = py.Process.Kill()
		t.Fatal("python trainer driver timed out")
	}
	select {
	case err := <-pio.errs:
		t.Fatalf("control-plane message from trainer rejected: %v", err)
	default:
	}

	b, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("read driver result: %v", err)
	}
	var res xlangRunResult
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("driver result JSON: %v", err)
	}
	return res, f, ringPath
}

// TestCrossLanguageTrainerShapeRoundTrip is the mission's core interop test:
// Python-emitted trainer-shaped actions are applied by the Go farm; the farm's
// data plane is byte-exact through the Python reader; malformed input is a
// hard error; determinism holds through the fixed path.
func TestCrossLanguageTrainerShapeRoundTrip(t *testing.T) {
	if game.ObsSchemaVersion != 1 {
		t.Fatalf("ObsSchemaVersion = %d, want 1 (frozen v1)", game.ObsSchemaVersion)
	}
	cfg := xlangConfig(4, 6)

	res1, f1, ring1 := runTrainerScenario(t, "mixed", cfg, os.Stderr)
	// Determinism (mission 5): same seed + same action sequence => identical
	// digest chain through the fixed path, independent run.
	res2, _, _ := runTrainerScenario(t, "mixed", cfg, os.Stderr)
	// Control: every action is a skip (§3b cmd 0, no meaningful target).
	resSkip, fSkip, _ := runTrainerScenario(t, "allskip", cfg, os.Stderr)

	// §3b wire: the driver's ActionPayload batches only parse against the
	// fixed §3b parser; the schema version is pinned end to end.
	if res1.SchemaVersion != 1 {
		t.Fatalf("schema_version = %d, want 1", res1.SchemaVersion)
	}
	if res1.Ends != cfg.batch || len(res1.FirstEnvIDs) != cfg.batch {
		t.Fatalf("ends/env count = %d/%d, want %d/%d", res1.Ends, len(res1.FirstEnvIDs), cfg.batch, cfg.batch)
	}
	if res1.NBatches < 1 {
		t.Fatalf("driver saw %d obs_batch_ready messages, want >= 1", res1.NBatches)
	}

	// §3a byte-exact: the Python DataPlaneReader's view of the quiesced ring
	// matches the Go-side file byte for byte (sha256 agreement).
	goBlob, err := os.ReadFile(ring1)
	if err != nil {
		t.Fatalf("read ring: %v", err)
	}
	sum := sha256.Sum256(goBlob)
	if hex.EncodeToString(sum[:]) != res1.SHA256 {
		t.Fatalf("ring sha256: go=%s python=%s", hex.EncodeToString(sum[:]), res1.SHA256)
	}
	if res1.SlotCount != 2*cfg.batch {
		t.Fatalf("slot_count = %d, want %d", res1.SlotCount, 2*cfg.batch)
	}
	if res1.SlotBytes != 600020 {
		t.Fatalf("slot_bytes = %d, want 600020 (§3a)", res1.SlotBytes)
	}

	// Determinism: identical digest sets across independent runs.
	if !reflect.DeepEqual(res1.Digests, res2.Digests) {
		t.Fatalf("digest divergence across identical runs:\n run1=%v\n run2=%v", res1.Digests, res2.Digests)
	}

	// Non-skip actions took effect: move-to envs (1..3) diverge from the
	// all-skip control; the skip env (0) stays identical.
	for _, id := range []int{1, 2, 3} {
		if f1.pool[id].digest.Hex() == fSkip.pool[id].digest.Hex() {
			t.Fatalf("env %d: move-to action had no effect (digest == all-skip control)", id)
		}
	}
	if f1.pool[0].digest.Hex() != fSkip.pool[0].digest.Hex() {
		t.Fatal("env 0 (skip) diverged from the all-skip control")
	}
	if reflect.DeepEqual(res1.Digests, resSkip.Digests) {
		t.Fatal("mixed digest set == all-skip digest set: non-skip actions had no effect")
	}
}

// TestFarmBinaryHardErrorsOnMalformedInput is the negative test: a malformed
// control line hard-errors the farm (exit 1, clean error), never stalls, and
// stdout stays strictly JSON-lines (diagnostics go to stderr).
func TestFarmBinaryHardErrorsOnMalformedInput(t *testing.T) {
	bin := buildFarmBinary(t)
	cases := []struct {
		name string
		line string
	}{
		{"unknown-type", `{"type":"nonsense"}`},
		{"not-json", `this is not json`},
		{"missing-env-id", `{"type":"actions","actions":[{"cmd":1,"target_x":0,"target_y":0}]}`},
		{"missing-cmd", `{"type":"actions","actions":[{"env_id":0,"target_x":0,"target_y":0}]}`},
		{"cmd-without-target", `{"type":"actions","actions":[{"env_id":0,"cmd":1}]}`},
		{"bad-type-env-id", `{"type":"actions","actions":[{"env_id":"0","cmd":0}]}`},
		{"bad-type-cmd", `{"type":"actions","actions":[{"env_id":0,"cmd":"1","target_x":0,"target_y":0}]}`},
		{"cmd-out-of-range", `{"type":"actions","actions":[{"env_id":0,"cmd":9}]}`},
		{"missing-actions-array", `{"type":"actions"}`},
		{"farm-only-message", `{"type":"obs_batch_ready"}`},
		// §3c params discipline: missing fields / wrong types / out-of-range
		// values are hard errors, never silent (same as the actions cases).
		{"params-all-missing", `{"type":"params"}`},
		{"params-missing-num-units", `{"type":"params","wave_growth":2.0,"wave_interval":50}`},
		{"params-string-growth", `{"type":"params","wave_growth":"2.0","wave_interval":50,"num_units":0}`},
		{"params-string-interval", `{"type":"params","wave_growth":2.0,"wave_interval":"50","num_units":0}`},
		{"params-bool-units", `{"type":"params","wave_growth":2.0,"wave_interval":50,"num_units":true}`},
		{"params-zero-growth", `{"type":"params","wave_growth":0,"wave_interval":50,"num_units":0}`},
		{"params-zero-interval", `{"type":"params","wave_growth":2.0,"wave_interval":0,"num_units":0}`},
		{"params-negative-units", `{"type":"params","wave_growth":2.0,"wave_interval":50,"num_units":-1}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ring := filepath.Join(t.TempDir(), "ring.bin")
			cmd := exec.Command(bin, "-batch", "4", "-seed", "42", "-horizon", "6",
				"-actinterval", "1", "-mmap", ring, "-max-episodes", "4")
			var stdout, stderr bytes.Buffer
			cmd.Stdin = stringReader(c.line + "\n")
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			done := make(chan error, 1)
			if err := cmd.Start(); err != nil {
				t.Fatalf("start farm: %v", err)
			}
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				var ee *exec.ExitError
				if !errors.As(err, &ee) {
					t.Fatalf("want exit 1 (hard error), got: %v", err)
				}
				if ee.ExitCode() != 1 {
					t.Fatalf("exit code = %d, want 1", ee.ExitCode())
				}
			case <-time.After(30 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatal("farm stalled on malformed input (no exit)")
			}
			// The rejection is logged to stderr — never silent.
			if stderr.Len() == 0 {
				t.Fatal("no diagnostic on stderr for malformed line")
			}
			// stdout purity: every line is a valid frozen control message.
			for _, line := range bytes.Split(bytes.TrimRight(stdout.Bytes(), "\n"), []byte("\n")) {
				if len(line) == 0 {
					continue
				}
				var head struct {
					Type string `json:"type"`
				}
				if err := json.Unmarshal(line, &head); err != nil {
					t.Fatalf("stdout line is not JSON (control plane corrupted): %q", line)
				}
				switch head.Type {
				case MsgObsBatchReady, MsgActions, MsgFreeze, MsgUnfreeze, MsgEpisodeEnd, MsgShutdown:
				default:
					t.Fatalf("stdout line has unknown type %q: %q", head.Type, line)
				}
			}
		})
	}
}

// TestCrossLanguageBinarySession drives the REAL farm binary with the Python
// trainer twice (same seed + same action sequence) and asserts clean exit,
// JSON-lines-pure stdout and identical digest chains — determinism through
// the production path.
func TestCrossLanguageBinarySession(t *testing.T) {
	bin := buildFarmBinary(t)
	d1 := runBinarySession(t, bin)
	d2 := runBinarySession(t, bin)
	if !reflect.DeepEqual(d1, d2) {
		t.Fatalf("binary session digest divergence:\n run1=%v\n run2=%v", d1, d2)
	}
}

func runBinarySession(t *testing.T, bin string) []string {
	t.Helper()
	tmp := t.TempDir()
	ring := filepath.Join(tmp, "ring.bin")
	result := filepath.Join(tmp, "result.json")

	// farm <-> driver pipes (driver = the Python trainer).
	farmOutR, farmOutW, err := os.Pipe() // driver's stdin <- farm's stdout
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	driverOutR, driverOutW, err := os.Pipe() // farm's stdin <- driver's stdout
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}

	capture := &syncBuffer{}
	farmCmd := exec.Command(bin, "-batch", "4", "-seed", "42", "-horizon", "6",
		"-actinterval", "1", "-mmap", ring, "-max-episodes", "4")
	farmCmd.Stdout = io.MultiWriter(farmOutW, capture)
	farmCmd.Stdin = driverOutR
	farmCmd.Stderr = io.Discard
	driverCmd := exec.Command("python3", driverScript(t), "mixed", ring, result)
	driverCmd.Stdin = farmOutR
	driverCmd.Stdout = driverOutW
	driverCmd.Stderr = os.Stderr

	if err := farmCmd.Start(); err != nil {
		t.Fatalf("start farm: %v", err)
	}
	if err := driverCmd.Start(); err != nil {
		t.Fatalf("start driver: %v", err)
	}
	// fd hygiene: the children hold their own dups of these pipes. Closing
	// the Go-side copies lets child exit propagate EOF. farmOutW stays open
	// (the capture MultiWriter writes to it) until the farm has exited —
	// closing it early would SIGPIPE the farm's stdout.
	driverOutW.Close()
	farmOutR.Close()

	farmDone := make(chan error, 1)
	go func() { farmDone <- farmCmd.Wait() }()
	var ferr error
	select {
	case ferr = <-farmDone:
	case <-time.After(120 * time.Second):
		_ = farmCmd.Process.Kill()
		t.Fatal("farm stalled")
	}
	if ferr != nil {
		t.Fatalf("farm exit: %v", ferr)
	}
	// The farm exited: closing farmOutW gives the driver EOF, and it unwinds.
	farmOutW.Close()
	driverDone := make(chan error, 1)
	go func() { driverDone <- driverCmd.Wait() }()
	select {
	case err := <-driverDone:
		if err != nil {
			t.Fatalf("driver exit: %v", err)
		}
	case <-time.After(120 * time.Second):
		_ = driverCmd.Process.Kill()
		t.Fatal("driver stalled after farm exit")
	}

	// stdout purity: the farm's control plane stayed strictly JSON-lines.
	for _, line := range bytes.Split(bytes.TrimRight(capture.Bytes(), "\n"), []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			t.Fatalf("farm stdout line is not JSON: %q", line)
		}
		switch head.Type {
		case MsgObsBatchReady, MsgActions, MsgFreeze, MsgUnfreeze, MsgEpisodeEnd, MsgShutdown:
		default:
			t.Fatalf("farm stdout unknown type %q", head.Type)
		}
	}

	b, err := os.ReadFile(result)
	if err != nil {
		t.Fatalf("read driver result: %v", err)
	}
	var res xlangRunResult
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("driver result JSON: %v", err)
	}
	if res.Ends != 4 {
		t.Fatalf("episode ends = %d, want 4", res.Ends)
	}
	return res.Digests
}

// TestCrossLanguageParamsMessageApplied is the T16 cross-language round-trip:
// the Python-side encoder (ml/protocol.py build_params_message /
// ControlPlaneClient.send_params) emits the §3c params message; the Go farm
// parses it and APPLIES it at the episode boundary — never mid-episode.
//
// Proof that the per-World knobs actually changed on a live params message:
// every episode_end carries the params_hash of the exact per-episode Params
// that episode ran under. The initial pool (episode_seq 0..batch-1) ran with
// the startup knobs; the boundary-refilled episodes (seq >= batch) ran with
// the §3c message knobs (wave_growth 2.0, wave_interval 50, num_units 0) —
// the hashes must match the farm-side Params.hash() of those exact values.
func TestCrossLanguageParamsMessageApplied(t *testing.T) {
	cfg := xlangConfig(4, 20)
	cfg.maxEpisodes = 8 // 4 initial envs (startup params) + 4 refilled (curriculum params)
	diag := &syncBuffer{}
	res, f, _ := runTrainerScenario(t, "params", cfg, diag)

	if res.Ends != 8 || len(res.EndsDetail) != 8 {
		t.Fatalf("episode ends = %d, ends_detail = %d; want 8/8", res.Ends, len(res.EndsDetail))
	}
	// The farm applied the message (a boundary occurred during the run).
	if f.cfg.waveGrowth != 2.0 || f.cfg.waveInt != 50 || f.cfg.numUnits != 0 {
		t.Fatalf("farm cfg after run = (%v, %d, %d), want (2, 50, 0)", f.cfg.waveGrowth, f.cfg.waveInt, f.cfg.numUnits)
	}
	// Old->new application log on stderr (§3c; stderr-only diagnostics).
	log := diag.Bytes()
	for _, want := range []string{"wave_growth 1.2 -> 2", "wave_interval 100 -> 50", "num_units 4 -> 0"} {
		if !strings.Contains(string(log), want) {
			t.Fatalf("farm stderr missing %q; got: %s", want, log)
		}
	}
	// Per-episode attribution: episode_seq 0..3 ran with the startup knobs;
	// the boundary-refilled episodes ran with the §3c message knobs. Each
	// episode_end.params_hash must equal the hash of that exact configuration.
	for _, d := range res.EndsDetail {
		want := Params{
			Seed:         cfg.seed + d.EpisodeSeq,
			HorizonTicks: cfg.horizon,
			ActInterval:  cfg.actInterval,
			WaveGrowth:   cfg.waveGrowth,
			WaveInterval: cfg.waveInt,
			ScoreWeight:  cfg.scoreWt,
			NumUnits:     cfg.numUnits,
		}
		if d.EpisodeSeq >= int64(cfg.batch) {
			want.WaveGrowth = 2.0
			want.WaveInterval = 50
			want.NumUnits = 0
		}
		if want.hash() != d.ParamsHash {
			t.Fatalf("episode_seq %d: params_hash = %s, want %s (episode ran under %+v)",
				d.EpisodeSeq, d.ParamsHash, want.hash(), want)
		}
	}
}

// syncBuffer is a mutex-guarded bytes.Buffer for the stdout capture.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]byte, s.buf.Len())
	copy(out, s.buf.Bytes())
	return out
}

// stringReader is a tiny io.Reader over a string (avoids importing strings).
func stringReader(s string) io.Reader { return bytes.NewReader([]byte(s)) }
