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
	"strings"
	"testing"
	"time"

	"github.com/sh0jitmy/ytagarasu/internal/manifest"
)

func TestEvaluateVRRPHealth(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 11, 29, 0, 0, 30, 0, time.UTC)

	tests := []struct {
		name        string
		state       *SupervisorState
		ha          *manifest.HAConfig
		maxStale    time.Duration
		wantHealthy bool
		wantContain string
	}{
		{
			name: "all processes running and fresh state",
			state: &SupervisorState{
				UpdatedAt: now.Add(-2 * time.Second),
				Processes: map[string]ProcessRuntimeStatus{
					"api": {Name: "api", State: StateRunning},
					"db":  {Name: "db", State: StateRunning},
				},
			},
			wantHealthy: true,
			wantContain: "all 2 supervised processes running",
		},
		{
			name: "single crashed process triggers failover",
			state: &SupervisorState{
				UpdatedAt: now.Add(-1 * time.Second),
				Processes: map[string]ProcessRuntimeStatus{
					"api": {Name: "api", State: StateRunning},
					"db":  {Name: "db", State: StateCrashed},
				},
			},
			wantHealthy: false,
			wantContain: "db:CRASHED",
		},
		{
			name: "stale supervisor state triggers failover",
			state: &SupervisorState{
				UpdatedAt: now.Add(-30 * time.Second),
				Processes: map[string]ProcessRuntimeStatus{
					"api": {Name: "api", State: StateRunning},
				},
			},
			maxStale:    15 * time.Second,
			wantHealthy: false,
			wantContain: "stale",
		},
		{
			name: "requiredProcesses ignores non-critical stopped worker",
			state: &SupervisorState{
				UpdatedAt: now.Add(-3 * time.Second),
				Processes: map[string]ProcessRuntimeStatus{
					"api":    {Name: "api", State: StateRunning},
					"report": {Name: "report", State: StateStopped},
				},
			},
			ha: &manifest.HAConfig{
				RequiredProcesses: []string{"api"},
			},
			wantHealthy: true,
			wantContain: "all 1 supervised processes running",
		},
		{
			name: "requiredProcesses missing process fails check",
			state: &SupervisorState{
				UpdatedAt: now.Add(-2 * time.Second),
				Processes: map[string]ProcessRuntimeStatus{
					"api": {Name: "api", State: StateRunning},
				},
			},
			ha: &manifest.HAConfig{
				RequiredProcesses: []string{"api", "plc-gateway"},
			},
			wantHealthy: false,
			wantContain: "plc-gateway:MISSING",
		},
		{
			name:        "nil state fails check",
			state:       nil,
			wantHealthy: false,
			wantContain: "unavailable",
		},
		{
			name: "empty process list fails check",
			state: &SupervisorState{
				UpdatedAt: now.Add(-1 * time.Second),
				Processes: map[string]ProcessRuntimeStatus{},
			},
			wantHealthy: false,
			wantContain: "no supervised processes",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := EvaluateVRRPHealth(tc.state, tc.ha, tc.maxStale, now)
			if res.Healthy != tc.wantHealthy {
				t.Fatalf("Healthy = %v, want %v (reason: %s)", res.Healthy, tc.wantHealthy, res.Reason)
			}
			if tc.wantContain != "" && !strings.Contains(res.Reason, tc.wantContain) {
				t.Fatalf("Reason %q does not contain %q", res.Reason, tc.wantContain)
			}
		})
	}
}

func TestRenderKeepalivedConfig(t *testing.T) {
	t.Parallel()

	ha := &manifest.HAConfig{
		VirtualIP:       "192.168.10.100/24",
		Interface:       "eth0",
		VirtualRouterID: 51,
		State:           "MASTER",
		Priority:        110,
		AuthPass:        "ytgpass",
	}

	conf, err := RenderKeepalivedConfig(ha, "VI_HOSPITAL", "/usr/local/bin/ytg supervisor ha vrrp-check -c /etc/ytagarasu/manifest.yaml")
	if err != nil {
		t.Fatalf("RenderKeepalivedConfig failed: %v", err)
	}

	for _, expected := range []string{
		"vrrp_script chk_ytagarasu",
		"script \"/usr/local/bin/ytg supervisor ha vrrp-check -c /etc/ytagarasu/manifest.yaml\"",
		"vrrp_instance VI_HOSPITAL",
		"state MASTER",
		"interface eth0",
		"virtual_router_id 51",
		"priority 110",
		"auth_pass ytgpass",
		"192.168.10.100/24",
		"track_script",
	} {
		if !strings.Contains(conf, expected) {
			t.Errorf("rendered config missing %q:\n%s", expected, conf)
		}
	}

	if _, err := RenderKeepalivedConfig(ha, "VI_BAD\n}", ""); err == nil {
		t.Fatalf("expected error for unsafe instance name, got nil")
	}
	if _, err := RenderKeepalivedConfig(ha, "VI_OK", "ytg; rm -rf /"); err == nil {
		t.Fatalf("expected error for unsafe checkCmd, got nil")
	}
}
