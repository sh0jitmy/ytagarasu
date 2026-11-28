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
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sh0jitmy/ytagarasu/internal/manifest"
)

// DefaultVRRPMaxStateStale is the maximum allowed age of supervisor state before
// VRRP health checks treat the local supervisor as hung and trigger VIP failover.
const DefaultVRRPMaxStateStale = 15 * time.Second

// VRRPCheckResult describes the health verdict returned to Keepalived track_script.
type VRRPCheckResult struct {
	Healthy      bool     `json:"healthy"`
	Reason       string   `json:"reason"`
	RunningCount int      `json:"running_count"`
	TotalCount   int      `json:"total_count"`
	StateAgeSec  float64  `json:"state_age_sec"`
	Unhealthy    []string `json:"unhealthy,omitempty"`
	CheckedAt    string   `json:"checked_at"`
}

// EvaluateVRRPHealth determines whether this node is healthy enough to hold the VRRP VIP.
// All supervised processes (or ha.RequiredProcesses when specified) must be RUNNING
// and the supervisor state timestamp must be fresher than maxStale.
func EvaluateVRRPHealth(state *SupervisorState, ha *manifest.HAConfig, maxStale time.Duration, now time.Time) VRRPCheckResult {
	res := VRRPCheckResult{
		CheckedAt: now.UTC().Format(time.RFC3339),
	}

	if state == nil {
		res.Reason = "supervisor state unavailable"
		return res
	}

	if maxStale <= 0 {
		if ha != nil && ha.MaxStateStaleSec > 0 {
			maxStale = time.Duration(ha.MaxStateStaleSec) * time.Second
		} else {
			maxStale = DefaultVRRPMaxStateStale
		}
	}

	if state.UpdatedAt.IsZero() {
		res.Reason = "supervisor state timestamp missing"
		return res
	}

	age := now.Sub(state.UpdatedAt)
	if age < 0 {
		age = 0
	}
	res.StateAgeSec = age.Seconds()
	if age > maxStale {
		res.Reason = fmt.Sprintf("supervisor state stale (age %.1fs > max %.1fs)", age.Seconds(), maxStale.Seconds())
		return res
	}

	if len(state.Processes) == 0 {
		res.Reason = "no supervised processes registered"
		return res
	}

	targets := make([]string, 0, len(state.Processes))
	if ha != nil && len(ha.RequiredProcesses) > 0 {
		targets = append(targets, ha.RequiredProcesses...)
	} else {
		for name := range state.Processes {
			targets = append(targets, name)
		}
	}
	sort.Strings(targets)

	res.TotalCount = len(targets)
	for _, name := range targets {
		proc, ok := state.Processes[name]
		if !ok {
			res.Unhealthy = append(res.Unhealthy, fmt.Sprintf("%s:MISSING", name))
			continue
		}
		if proc.State != StateRunning {
			res.Unhealthy = append(res.Unhealthy, fmt.Sprintf("%s:%s", name, proc.State))
			continue
		}
		res.RunningCount++
	}

	if len(res.Unhealthy) > 0 {
		res.Reason = fmt.Sprintf("unhealthy processes: %s", strings.Join(res.Unhealthy, ", "))
		return res
	}

	res.Healthy = true
	res.Reason = fmt.Sprintf("all %d supervised processes running", res.RunningCount)
	return res
}

// RenderKeepalivedConfig generates a deterministic Keepalived VRRP configuration snippet
// wired to ytg's vrrp-check track_script for 2-node Active-Standby VIP failover.
func RenderKeepalivedConfig(ha *manifest.HAConfig, instanceName, checkCmd string) (string, error) {
	if err := manifest.ValidateHA(ha); err != nil {
		return "", err
	}

	if strings.TrimSpace(instanceName) == "" {
		instanceName = "VI_YTAGARASU"
	}
	if strings.ContainsAny(instanceName, " \t\r\n{};#\"'") {
		return "", fmt.Errorf("invalid keepalived instance name %q", instanceName)
	}

	if strings.TrimSpace(checkCmd) == "" {
		checkCmd = "/usr/local/bin/ytg supervisor ha vrrp-check"
	}
	if strings.ContainsAny(checkCmd, "\r\n{};#\"'") {
		return "", fmt.Errorf("invalid keepalived check command %q", checkCmd)
	}

	state := strings.ToUpper(strings.TrimSpace(ha.State))
	if state == "" {
		state = "BACKUP"
	}
	priority := ha.Priority
	if priority == 0 {
		priority = 100
	}
	interval := ha.CheckIntervalSec
	if interval == 0 {
		interval = 2
	}
	fall := ha.Fall
	if fall == 0 {
		fall = 2
	}
	rise := ha.Rise
	if rise == 0 {
		rise = 2
	}

	var b strings.Builder
	fmt.Fprintf(&b, "vrrp_script chk_ytagarasu {\n")
	fmt.Fprintf(&b, "    script \"%s\"\n", checkCmd)
	fmt.Fprintf(&b, "    interval %d\n", interval)
	fmt.Fprintf(&b, "    fall %d\n", fall)
	fmt.Fprintf(&b, "    rise %d\n", rise)
	fmt.Fprintf(&b, "}\n\n")
	fmt.Fprintf(&b, "vrrp_instance %s {\n", instanceName)
	fmt.Fprintf(&b, "    state %s\n", state)
	fmt.Fprintf(&b, "    interface %s\n", strings.TrimSpace(ha.Interface))
	fmt.Fprintf(&b, "    virtual_router_id %d\n", ha.VirtualRouterID)
	fmt.Fprintf(&b, "    priority %d\n", priority)
	fmt.Fprintf(&b, "    advert_int 1\n")
	if ha.AuthPass != "" {
		fmt.Fprintf(&b, "    authentication {\n")
		fmt.Fprintf(&b, "        auth_type PASS\n")
		fmt.Fprintf(&b, "        auth_pass %s\n", ha.AuthPass)
		fmt.Fprintf(&b, "    }\n")
	}
	fmt.Fprintf(&b, "    virtual_ipaddress {\n")
	fmt.Fprintf(&b, "        %s\n", strings.TrimSpace(ha.VirtualIP))
	fmt.Fprintf(&b, "    }\n")
	fmt.Fprintf(&b, "    track_script {\n")
	fmt.Fprintf(&b, "        chk_ytagarasu\n")
	fmt.Fprintf(&b, "    }\n")
	fmt.Fprintf(&b, "}\n")

	return b.String(), nil
}
