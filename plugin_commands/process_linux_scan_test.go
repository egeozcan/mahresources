//go:build linux

package plugin_commands

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type linuxProc struct {
	PID             int
	PGID            int
	State           string
	Threads         int // 0 means 1
	RunID           string
	MainExited      bool // the environment is only under task/, as when the main thread exited
	MalformedStat   bool
	MalformedStatus bool
}

func fakeProcTree(t *testing.T, processes ...linuxProc) string {
	t.Helper()
	root := t.TempDir()
	for _, process := range processes {
		dir := filepath.Join(root, strconv.Itoa(process.PID))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		threads := max(process.Threads, 1)
		stat := fmt.Sprintf("%d (fake process) %s 1 %d %d 0 -1 0 0 0 0 0 0 0 0 0 20 0 %d 0\n", process.PID, process.State, process.PGID, process.PGID, threads)
		if process.MalformedStat {
			stat = "malformed stat\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o600); err != nil {
			t.Fatal(err)
		}
		status := fmt.Sprintf("Name:\tfake\nState:\t%s (synthetic)\nNSpgid:\t%d\nThreads:\t%d\n", process.State, process.PGID, threads)
		if process.MalformedStatus {
			status = "Name:\tfake\n"
		}
		if err := os.WriteFile(filepath.Join(dir, "status"), []byte(status), 0o600); err != nil {
			t.Fatal(err)
		}
		if process.RunID != "" {
			environ := []byte("PATH=/bin\x00MAHR_COMMAND_RUN_ID=" + process.RunID + "\x00")
			if process.MainExited {
				dir = filepath.Join(dir, "task", strconv.Itoa(process.PID+1))
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "environ"), environ, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}

func TestLinuxInspectorDoesNotReviveZombieOnlyGroupWithSignalZero(t *testing.T) {
	root := fakeProcTree(t, linuxProc{PID: 210, PGID: 210, State: "Z"})
	probes := 0
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		probes++
		return nil // Linux signal zero succeeds for a zombie-only group.
	})
	if err != nil || got.State != GroupDead || probes != 0 {
		t.Fatalf("identity=%+v probes=%d err=%v", got, probes, err)
	}
}

func TestLinuxInspectorKeepsGroupAliveWhenOnlyTheMainThreadExited(t *testing.T) {
	for _, malformedStat := range []bool{false, true} {
		root := fakeProcTree(t, linuxProc{PID: 210, PGID: 210, State: "Z", Threads: 2, MalformedStat: malformedStat})
		got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
			t.Fatal("live target group must not use the fallback probe")
			return nil
		})
		if err != nil || got.State != GroupAliveUnverified || len(got.PIDs) != 1 || got.PIDs[0] != 210 {
			t.Fatalf("malformedStat=%t identity=%+v err=%v", malformedStat, got, err)
		}
	}
}

func TestLinuxInspectorReadsTheRunFromALiveThreadWhenTheMainThreadExited(t *testing.T) {
	root := fakeProcTree(t, linuxProc{PID: 210, PGID: 210, State: "Z", Threads: 2, RunID: "run-a", MainExited: true})
	for runID, want := range map[string]GroupState{"run-a": GroupAliveOwned, "run-b": GroupAliveUnverified} {
		got, err := inspectLinuxGroup(root, 210, runID, func(int) error {
			t.Fatal("live target group must not use the fallback probe")
			return nil
		})
		if err != nil || got.State != want || len(got.PIDs) != 1 || got.PIDs[0] != 210 {
			t.Fatalf("run %s: identity=%+v err=%v, want %v", runID, got, err, want)
		}
	}
}

// The same against the kernel: the process is recognised, killed and seen dead.
func TestNativeInspectorOwnsAndKillsAProcessWhoseMainThreadExited(t *testing.T) {
	cmd := exec.Command(os.Args[0], helperProcessFlag, "exit-main-thread")
	cmd.Env = append(os.Environ(), "MAHR_COMMAND_RUN_ID=run-a")
	configureDetachedProcess(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	t.Cleanup(func() {
		select {
		case <-exited: // the ID is free, and may be someone else's by now
		default:
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			<-exited
		}
	})
	stat := filepath.Join("/proc", strconv.Itoa(pgid), "stat")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		data, err := os.ReadFile(stat)
		if err == nil && strings.Contains(string(data), ") Z ") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the main thread did not exit: %s %v", data, err)
		}
	}

	inspector := nativeProcessInspector{}
	got, err := inspector.InspectGroup(pgid, "run-a")
	if err != nil || got.State != GroupAliveOwned {
		t.Fatalf("identity=%+v err=%v, want owned", got, err)
	}
	if other, err := inspector.InspectGroup(pgid, "run-b"); err != nil || other.State != GroupAliveUnverified {
		t.Fatalf("another run: identity=%+v err=%v, want unverified", other, err)
	}
	if err := inspector.KillGroup(pgid); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the group survived KillGroup")
	}
	if got, err := inspector.InspectGroup(pgid, "run-a"); err != nil || got.State != GroupDead {
		t.Fatalf("after the kill: identity=%+v err=%v, want dead", got, err)
	}
}

func TestLinuxInspectorUsesStatusToIgnoreMalformedStatFromAnotherGroup(t *testing.T) {
	root := fakeProcTree(t,
		linuxProc{PID: 210, PGID: 210, State: "Z"},
		linuxProc{PID: 211, PGID: 999, State: "S", MalformedStat: true},
	)
	probes := 0
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		probes++
		return nil
	})
	if err != nil || got.State != GroupDead || probes != 0 {
		t.Fatalf("identity=%+v probes=%d err=%v", got, probes, err)
	}
}

func TestLinuxInspectorFindsOwnedLiveTargetMember(t *testing.T) {
	root := fakeProcTree(t, linuxProc{PID: 212, PGID: 210, State: "S", RunID: "run-a"})
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		t.Fatal("live target group must not use the fallback probe")
		return nil
	})
	if err != nil || got.State != GroupAliveOwned || len(got.PIDs) != 1 || got.PIDs[0] != 212 {
		t.Fatalf("identity=%+v err=%v", got, err)
	}
}

func TestLinuxInspectorUsesStatusFallbackForOwnedLiveTargetMember(t *testing.T) {
	root := fakeProcTree(t, linuxProc{
		PID: 213, PGID: 210, State: "S", RunID: "run-a", MalformedStat: true,
	})
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		t.Fatal("live target found through status must not use the fallback probe")
		return nil
	})
	if err != nil || got.State != GroupAliveOwned || len(got.PIDs) != 1 || got.PIDs[0] != 213 {
		t.Fatalf("identity=%+v err=%v", got, err)
	}
}

func TestLinuxInspectorUsesStatusFallbackForZombieTargetMember(t *testing.T) {
	root := fakeProcTree(t, linuxProc{
		PID: 214, PGID: 210, State: "Z", MalformedStat: true,
	})
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		t.Fatal("zombie target found through status must not use the fallback probe")
		return nil
	})
	if err != nil || got.State != GroupDead {
		t.Fatalf("identity=%+v err=%v", got, err)
	}
}

func TestLinuxInspectorStatusFallbackLiveTargetWinsOverZombieTarget(t *testing.T) {
	root := fakeProcTree(t,
		linuxProc{PID: 215, PGID: 210, State: "Z"},
		linuxProc{PID: 216, PGID: 210, State: "S", RunID: "run-a", MalformedStat: true},
	)
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		t.Fatal("mixed target group must not use the fallback probe")
		return nil
	})
	if err != nil || got.State != GroupAliveOwned || len(got.PIDs) != 1 || got.PIDs[0] != 216 {
		t.Fatalf("identity=%+v err=%v", got, err)
	}
}

func TestLinuxInspectorUsesProbeWhenNoTargetWasObserved(t *testing.T) {
	root := fakeProcTree(t, linuxProc{PID: 213, PGID: 999, State: "S"})
	got, err := inspectLinuxGroup(root, 210, "run-a", func(pid int) error {
		if pid != -210 {
			t.Fatalf("probe pid = %d, want -210", pid)
		}
		return nil
	})
	if err != nil || got.State != GroupAliveUnverified {
		t.Fatalf("identity=%+v err=%v", got, err)
	}
}

func TestLinuxInspectorReportsDeadWhenNoTargetWasObservedAndProbeGetsESRCH(t *testing.T) {
	root := fakeProcTree(t)
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error { return syscall.ESRCH })
	if err != nil || got.State != GroupDead {
		t.Fatalf("identity=%+v err=%v", got, err)
	}
}

func TestLinuxInspectorDoesNotClassifyAllZombieWhenSampleRemainsUnresolved(t *testing.T) {
	root := fakeProcTree(t,
		linuxProc{PID: 214, PGID: 210, State: "Z"},
		linuxProc{PID: 215, MalformedStat: true, MalformedStatus: true},
	)
	probes := 0
	got, err := inspectLinuxGroup(root, 210, "run-a", func(int) error {
		probes++
		return syscall.ESRCH
	})
	if err == nil && got.State == GroupDead {
		t.Fatalf("unresolved sample produced dead identity: %+v", got)
	}
	if err == nil && got.State != GroupAliveUnverified {
		t.Fatalf("identity=%+v, want unverified or an inspection error", got)
	}
	if probes != 0 {
		t.Fatalf("unresolved scan used fallback probe %d times", probes)
	}
}

func TestLinuxInspectorReturnsUnexpectedProbeError(t *testing.T) {
	root := fakeProcTree(t)
	probeErr := errors.New("probe failed")
	_, err := inspectLinuxGroup(root, 210, "run-a", func(int) error { return probeErr })
	if !errors.Is(err, probeErr) {
		t.Fatalf("error = %v, want %v", err, probeErr)
	}
}
