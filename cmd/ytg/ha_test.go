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

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sh0jitmy/ytagarasu/pkg/supervisor"
)

func TestRunVRRPCheck(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	healthyStatePath := filepath.Join(tmpDir, "healthy.state")
	unhealthyStatePath := filepath.Join(tmpDir, "unhealthy.state")

	healthyState := supervisor.SupervisorState{
		ManifestPath: "manifest.yaml",
		UpdatedAt:    time.Now(),
		Processes: map[string]supervisor.ProcessRuntimeStatus{
			"his-api": {Name: "his-api", PID: 1234, State: supervisor.StateRunning},
		},
	}
	data, err := json.Marshal(healthyState)
	if err != nil {
		t.Fatalf("marshal healthy state: %v", err)
	}
	if writeErr := os.WriteFile(healthyStatePath, data, 0600); writeErr != nil {
		t.Fatalf("write healthy state: %v", writeErr)
	}

	unhealthyState := supervisor.SupervisorState{
		ManifestPath: "manifest.yaml",
		UpdatedAt:    time.Now(),
		Processes: map[string]supervisor.ProcessRuntimeStatus{
			"his-api": {Name: "his-api", PID: 1234, State: supervisor.StateCrashed},
		},
	}
	uData, err := json.Marshal(unhealthyState)
	if err != nil {
		t.Fatalf("marshal unhealthy state: %v", err)
	}
	if writeErr := os.WriteFile(unhealthyStatePath, uData, 0600); writeErr != nil {
		t.Fatalf("write unhealthy state: %v", writeErr)
	}

	t.Run("healthy returns exit 0 and JSON", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		code := runVRRPCheck([]string{"--state", healthyStatePath, "--json"}, &out, &errOut)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (out=%s err=%s)", code, out.String(), errOut.String())
		}
		var res supervisor.VRRPCheckResult
		if err := json.Unmarshal(out.Bytes(), &res); err != nil {
			t.Fatalf("unmarshal JSON output: %v", err)
		}
		if !res.Healthy || res.RunningCount != 1 {
			t.Fatalf("unexpected VRRPCheckResult: %+v", res)
		}
	})

	t.Run("crashed process returns exit 1", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		code := runVRRPCheck([]string{"--state", unhealthyStatePath}, &out, &errOut)
		if code != 1 {
			t.Fatalf("expected exit 1, got %d (out=%s)", code, out.String())
		}
		if !strings.Contains(out.String(), "UNHEALTHY") {
			t.Fatalf("expected UNHEALTHY output, got %q", out.String())
		}
	})

	t.Run("missing state file returns exit 1", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		code := runVRRPCheck([]string{"--state", filepath.Join(tmpDir, "missing.state")}, &out, &errOut)
		if code != 1 {
			t.Fatalf("expected exit 1, got %d", code)
		}
	})
}

func TestRunKeepalivedConf(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "manifest.yaml")
	content := `
version: "1.0"
bundleVersion: "1.0.0"
release: "v1.0.0"
targets:
  - os: "ubuntu"
    release: "24.04"
    arch: "amd64"
applications:
  - name: "his-api"
    type: "golang"
    destination: "/opt/his/api"
ha:
  virtualIP: "192.168.10.100/24"
  interface: "eth0"
  virtualRouterID: 51
  state: "MASTER"
  priority: 120
`
	if err := os.WriteFile(manifestPath, []byte(content), 0600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	var out, errOut bytes.Buffer
	code := runKeepalivedConf([]string{"-c", manifestPath, "--name", "VI_PLANT"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (err=%s)", code, errOut.String())
	}
	if !strings.Contains(out.String(), "vrrp_instance VI_PLANT") || !strings.Contains(out.String(), "192.168.10.100/24") {
		t.Fatalf("unexpected keepalived output:\n%s", out.String())
	}
}
