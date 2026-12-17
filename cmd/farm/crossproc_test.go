// crossproc_test.go — Story 11 T18 (Go side): cross-process digest
// determinism across the farm <-> trainer boundary.
//
// T18 asks: same seed => same digest, across processes. This file pins the
// strongest form of that claim on the Go side: the farm binary runs as REAL
// separate OS processes, fed the identical scripted §3b actions sequence over
// stdin (hand-built flat wire shape, NOT the in-process Actions struct), and
// the resulting episode digest chains, control-plane stream and §3a ring
// file must be identical across processes.
//
// Tests:
//
//   - TestCrossProcessDigestDeterminism: two farm OS processes, same seed,
//     same scripted §3b flat actions lines over stdin; assert identical
//     episode_end digest chains, identical obs_batch_ready stream, identical
//     §3a ring-file sha256, clean exit on both.
//   - TestCrossProcessGoNativeMatchesPythonTrainer: the Go-native scripted
//     session's digest chain equals the Python trainer driver's chain for the
//     identical scenario — the two wire producers (hand-built Go lines vs
//     ml.protocol.ActionPayload) drive the identical simulation.
//
// Runtime stays small: batch=4, horizon=6, act interval 1 (six decision
// waves per episode run).
package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
	"time"
)

// crossprocFlags are the farm flags for the cross-process sessions: identical
// to the xlang binary-session config (batch=4, seed=42, horizon=6, act
// interval 1, episode cap 4) so the Go-native and Python-driver runs are
// directly comparable.
func crossprocFlags(ringPath string) []string {
	return []string{"-batch", "4", "-seed", "42", "-horizon", "6",
		"-actinterval", "1", "-mmap", ringPath, "-max-episodes", "4"}
}

// scriptedActionsLine is ONE §3b flat actions line in the FROZEN wire shape
// ({"type":"actions","actions":[{"env_id":..,"cmd":..,"target_x":..,
// "target_y":..}]}, NO batch_seq), hand-built as raw JSON — it mirrors
// trainer_driver.py's "mixed" mode: env 0 skips; envs 1..3 move-to distinct
// in-grid corners (W=200, H=150). The actions array is deliberately in
// NON-env-id order: the farm must route by self-describing env_id, never by
// position (§3b).
func scriptedActionsLine() string {
	return `{"type":"actions","actions":[` +
		`{"env_id":3,"cmd":1,"target_x":0,"target_y":149},` +
		`{"env_id":1,"cmd":1,"target_x":0,"target_y":0},` +
		`{"env_id":0,"cmd":0},` +
		`{"env_id":2,"cmd":1,"target_x":199,"target_y":0}]}` + "\n"
}

// crossProcResult is everything one farm OS-process run produced.
type crossProcResult struct {
	digests []string // episode_end digests, emission order
	batches []string // obs_batch_ready stream, canonical "env_ids|slot_indices"
	ringSHA string   // sha256 of the §3a ring file after the process exited
	exitErr error    // process exit status (nil = clean exit 0)
	stderr  string   // process stderr (diagnostics only)
}

// runFarmProcess spawns the farm binary as a REAL separate OS process, feeds
// it the identical scripted §3b actions line for every obs_batch_ready it
// emits (lockstep: one response per batch), and returns the captured control
// plane + ring digest. The farm exits on its own once max-episodes is
// reached; a watchdog fails the test if it stalls.
func runFarmProcess(t *testing.T, bin, ringPath string) crossProcResult {
	t.Helper()
	cmd := exec.Command(bin, crossprocFlags(ringPath)...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("farm stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("farm stdout pipe: %v", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start farm process: %v", err)
	}

	res := crossProcResult{}
	script := scriptedActionsLine()
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	sawShutdown := false
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var head struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			t.Fatalf("farm stdout line is not JSON (control plane corrupted): %q", line)
		}
		switch head.Type {
		case MsgObsBatchReady:
			var m ObsBatchReady
			if err := json.Unmarshal(line, &m); err != nil {
				t.Fatalf("obs_batch_ready decode: %v", err)
			}
			if m.SchemaVersion != 1 {
				t.Fatalf("obs_batch_ready schema_version = %d, want 1", m.SchemaVersion)
			}
			res.batches = append(res.batches, fmt.Sprintf("%v|%v", m.EnvIDs, m.SlotIndices))
			if sawShutdown {
				t.Fatal("obs_batch_ready received after shutdown")
			}
			// Feed the scripted §3b actions line for this batch.
			if _, err := stdin.Write([]byte(script)); err != nil {
				t.Fatalf("feed §3b actions line to farm stdin: %v", err)
			}
		case MsgEpisodeEnd:
			var m EpisodeEnd
			if err := json.Unmarshal(line, &m); err != nil {
				t.Fatalf("episode_end decode: %v", err)
			}
			res.digests = append(res.digests, m.Digest)
		case MsgShutdown:
			sawShutdown = true
		default:
			t.Fatalf("unexpected farm stdout message type %q: %q", head.Type, line)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read farm stdout: %v", err)
	}
	_ = stdin.Close()

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case res.exitErr = <-waitDone:
	case <-time.After(120 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("farm process stalled (no exit)")
	}
	res.stderr = stderr.String()

	blob, err := os.ReadFile(ringPath)
	if err != nil {
		t.Fatalf("read ring file %s: %v", ringPath, err)
	}
	sum := sha256.Sum256(blob)
	res.ringSHA = hex.EncodeToString(sum[:])
	return res
}

// TestCrossProcessDigestDeterminism is T18's core: the SAME seed + SAME
// scripted §3b actions sequence, fed over stdin to two REAL separate farm OS
// processes, must produce identical episode digest chains, identical
// control-plane streams and byte-identical §3a ring files.
func TestCrossProcessDigestDeterminism(t *testing.T) {
	bin := buildFarmBinary(t)

	r1 := runFarmProcess(t, bin, filepath.Join(t.TempDir(), "ring.bin"))
	r2 := runFarmProcess(t, bin, filepath.Join(t.TempDir(), "ring.bin"))

	if r1.exitErr != nil {
		t.Fatalf("farm process 1 exit: %v (stderr: %s)", r1.exitErr, r1.stderr)
	}
	if r2.exitErr != nil {
		t.Fatalf("farm process 2 exit: %v (stderr: %s)", r2.exitErr, r2.stderr)
	}

	// Episode cap: horizon 6 with max-episodes 4 ends the run at four episodes.
	if len(r1.digests) != 4 || len(r2.digests) != 4 {
		t.Fatalf("episode_end counts: p1=%d p2=%d, want 4/4", len(r1.digests), len(r2.digests))
	}
	for i, d := range r1.digests {
		if !hex64.MatchString(d) {
			t.Fatalf("process 1 episode %d digest %q is not 64 hex chars", i, d)
		}
	}

	// THE T18 CLAIM: identical digest chains across OS processes.
	if !reflect.DeepEqual(r1.digests, r2.digests) {
		t.Fatalf("cross-process digest divergence:\n p1=%v\n p2=%v", r1.digests, r2.digests)
	}

	// Control-plane stream identity (obs_batch_ready env_ids/slot_indices),
	// including the exact count: horizon 6 / act interval 1 => six waves.
	if !reflect.DeepEqual(r1.batches, r2.batches) {
		t.Fatalf("cross-process obs_batch_ready stream divergence:\n p1=%v\n p2=%v", r1.batches, r2.batches)
	}
	if len(r1.batches) != 6 || len(r2.batches) != 6 {
		t.Fatalf("obs_batch_ready counts: p1=%d p2=%d, want 6/6", len(r1.batches), len(r2.batches))
	}

	// §3a data plane: byte-identical ring files across processes.
	if r1.ringSHA != r2.ringSHA {
		t.Fatalf("cross-process ring sha256 divergence: p1=%s p2=%s", r1.ringSHA, r2.ringSHA)
	}

	t.Logf("cross-process episode digests (p1==p2, emission order): %v", r1.digests)
	t.Logf("cross-process ring sha256: %s", r1.ringSHA)
}

// TestCrossProcessGoNativeMatchesPythonTrainer pins the boundary from both
// sides: the Go-native hand-built §3b-line session (runFarmProcess) and the
// Python trainer driver session (ml.protocol.ActionPayload via
// runBinarySession) drive the identical simulation — identical episode digest
// chains — proving the two wire producers are equivalent across the process
// boundary.
func TestCrossProcessGoNativeMatchesPythonTrainer(t *testing.T) {
	bin := buildFarmBinary(t)

	goRes := runFarmProcess(t, bin, filepath.Join(t.TempDir(), "ring.bin"))
	if goRes.exitErr != nil {
		t.Fatalf("farm process exit: %v (stderr: %s)", goRes.exitErr, goRes.stderr)
	}
	pyDigests := runBinarySession(t, bin) // driver collects episode_end digests (sorted)

	sortedGo := append([]string(nil), goRes.digests...)
	sort.Strings(sortedGo)
	if !reflect.DeepEqual(sortedGo, pyDigests) {
		t.Fatalf("go-native vs python trainer digest divergence:\n go=%v\n py=%v", sortedGo, pyDigests)
	}
	t.Logf("go-native digests == python driver digests: %v", sortedGo)
}
