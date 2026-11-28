// Copyright 2026 [Copyright Holder]
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
// Author: [YOUR_NAME]

package supervisor

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSaveState_DirFsyncAndAtomicReplace(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	statePath := filepath.Join(tmpDir, "supervisor.state")

	ms, err := NewManifestSupervisorFromYAML([]byte(`
version: "1.0"
services:
  - name: "edge-plc"
    binary: "edge-plc"
`))
	if err != nil {
		t.Fatalf("NewManifestSupervisorFromYAML failed: %v", err)
	}

	if saveErr := ms.SaveState(statePath); saveErr != nil {
		t.Fatalf("SaveState failed: %v", saveErr)
	}

	if _, statErr := os.Stat(statePath + ".tmp"); !os.IsNotExist(statErr) {
		t.Fatalf("expected temporary state file to be removed after atomic rename")
	}

	loaded, quarantined, recErr := RecoverState(statePath)
	if recErr != nil {
		t.Fatalf("RecoverState failed: %v", recErr)
	}
	if quarantined {
		t.Fatalf("healthy state file should not be quarantined")
	}
	if loaded == nil || len(loaded.Processes) != 1 {
		t.Fatalf("expected 1 recovered process, got %+v", loaded)
	}
}

func TestRecoverState_CorruptAndOrphanTmp(t *testing.T) {
	t.Parallel()

	t.Run("quarantines corrupt JSON and cleans orphan tmp", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		statePath := filepath.Join(tmpDir, "supervisor.state")
		tmpPath := statePath + ".tmp"

		if err := os.WriteFile(statePath, []byte(`{"broken":`), 0600); err != nil {
			t.Fatalf("write corrupt state: %v", err)
		}
		if err := os.WriteFile(tmpPath, []byte(`partial`), 0600); err != nil {
			t.Fatalf("write orphan tmp: %v", err)
		}

		state, quarantined, err := RecoverState(statePath)
		if err != nil {
			t.Fatalf("RecoverState returned error: %v", err)
		}
		if !quarantined {
			t.Fatalf("expected corrupt file to be quarantined")
		}
		if state != nil {
			t.Fatalf("expected nil state when quarantined, got %+v", state)
		}
		if _, statErr := os.Stat(tmpPath); !os.IsNotExist(statErr) {
			t.Fatalf("expected orphan .tmp file to be deleted")
		}
		if _, statErr := os.Stat(statePath + ".corrupt"); statErr != nil {
			t.Fatalf("expected .corrupt quarantine file to exist: %v", statErr)
		}
	})

	t.Run("missing state file returns nil without error", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		state, quarantined, err := RecoverState(filepath.Join(tmpDir, "nonexistent.state"))
		if err != nil || quarantined || state != nil {
			t.Fatalf("unexpected result for missing state: state=%+v quarantined=%v err=%v", state, quarantined, err)
		}
	})
}

func TestBaseSupervisor_GracePeriodAndCrashLoopProtection(t *testing.T) {
	t.Parallel()

	t.Run("grace period transitions from true to false", func(t *testing.T) {
		t.Parallel()
		binary := "sleep"
		args := []string{"5"}
		if runtime.GOOS == "windows" {
			binary = "powershell"
			args = []string{"-Command", "Start-Sleep -Seconds 5"}
		}

		sup := NewProcessSupervisor(ProcessConfig{
			Name:        "db-warmup",
			Binary:      binary,
			Args:        args,
			GracePeriod: 150 * time.Millisecond,
		})

		if err := sup.Start(context.Background()); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		defer func() {
			_ = sup.Stop(1 * time.Second)
		}()

		st := sup.Status()
		if !st.InGracePeriod {
			t.Fatalf("expected InGracePeriod=true immediately after Start")
		}

		time.Sleep(200 * time.Millisecond)
		st = sup.Status()
		if st.InGracePeriod {
			t.Fatalf("expected InGracePeriod=false after GracePeriod elapsed")
		}
	})

	t.Run("flapping exhaustion transitions to StateFailed", func(t *testing.T) {
		t.Parallel()
		binary := "sh"
		args := []string{"-c", "exit 1"}
		if runtime.GOOS == "windows" {
			binary = "cmd"
			args = []string{"/C", "exit 1"}
		}

		sup := NewProcessSupervisor(ProcessConfig{
			Name:           "flapping-worker",
			Binary:         binary,
			Args:           args,
			AutoRestart:    true,
			MaxRetries:     1,
			InitialBackoff: 20 * time.Millisecond,
			FlappingWindow: 5 * time.Second,
		})

		if err := sup.Start(context.Background()); err != nil {
			t.Fatalf("Start failed: %v", err)
		}
		defer func() {
			_ = sup.Stop(1 * time.Second)
		}()

		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			if sup.Status().State == StateFailed {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("expected process to reach StateFailed after MaxRetries exhaustion, got %s", sup.Status().State)
	})
}
