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
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/sh0jitmy/ytagarasu/internal/manifest"
	"github.com/sh0jitmy/ytagarasu/pkg/supervisor"
)

func handleSupervisorHA(args []string) {
	if len(args) == 0 {
		printSupervisorHAHelpTo(os.Stdout)
		os.Exit(1)
	}

	switch args[0] {
	case "vrrp-check":
		os.Exit(runVRRPCheck(args[1:], os.Stdout, os.Stderr))
	case "keepalived-conf":
		os.Exit(runKeepalivedConf(args[1:], os.Stdout, os.Stderr))
	case "help", "--help", "-h":
		printSupervisorHAHelpTo(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "Unknown supervisor ha subcommand: %s\n", args[0])
		printSupervisorHAHelpTo(os.Stderr)
		os.Exit(1)
	}
}

func runVRRPCheck(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("vrrp-check", flag.ContinueOnError)
	fs.SetOutput(errOut)
	statePath := fs.String("state", defaultStatePath, "Path to supervisor runtime state file")
	manifestPath := fs.String("c", "", "Optional manifest.yaml path for HA policy (requiredProcesses, maxStateStaleSec)")
	manifestAlias := fs.String("manifest", "", "Alias for -c")
	maxStaleSec := fs.Int("max-stale", 0, "Maximum supervisor state age in seconds before failover (default 15)")
	jsonOut := fs.Bool("json", false, "Output check result in JSON format")

	if err := fs.Parse(args); err != nil {
		return 1
	}

	var haCfg *manifest.HAConfig
	mPath := *manifestPath
	if mPath == "" {
		mPath = *manifestAlias
	}
	if mPath != "" {
		m, err := manifest.ParseFile(filepath.Clean(mPath))
		if err != nil {
			res := supervisor.VRRPCheckResult{
				Healthy:   false,
				Reason:    fmt.Sprintf("failed to load manifest %s: %v", mPath, err),
				CheckedAt: time.Now().UTC().Format(time.RFC3339),
			}
			writeVRRPResult(out, res, *jsonOut)
			return 1
		}
		haCfg = m.HA
	}

	state, err := supervisor.LoadState(filepath.Clean(*statePath))
	if err != nil {
		res := supervisor.VRRPCheckResult{
			Healthy:   false,
			Reason:    fmt.Sprintf("failed to load supervisor state: %v", err),
			CheckedAt: time.Now().UTC().Format(time.RFC3339),
		}
		writeVRRPResult(out, res, *jsonOut)
		return 1
	}

	maxStale := time.Duration(*maxStaleSec) * time.Second
	res := supervisor.EvaluateVRRPHealth(state, haCfg, maxStale, time.Now())
	writeVRRPResult(out, res, *jsonOut)
	if !res.Healthy {
		return 1
	}
	return 0
}

func writeVRRPResult(w io.Writer, res supervisor.VRRPCheckResult, asJSON bool) {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		_ = enc.Encode(res)
		return
	}
	if res.Healthy {
		_, _ = fmt.Fprintf(w, "[ytg ha vrrp-check] HEALTHY: %s (state_age=%.1fs)\n", res.Reason, res.StateAgeSec)
		return
	}
	_, _ = fmt.Fprintf(w, "[ytg ha vrrp-check] UNHEALTHY: %s\n", res.Reason)
}

func runKeepalivedConf(args []string, out, errOut io.Writer) int {
	fs := flag.NewFlagSet("keepalived-conf", flag.ContinueOnError)
	fs.SetOutput(errOut)
	manifestPath := fs.String("c", "manifest.yaml", "Path to manifest.yaml containing ha section")
	manifestAlias := fs.String("manifest", "", "Alias for -c")
	instanceName := fs.String("name", "VI_YTAGARASU", "Keepalived vrrp_instance name")
	checkCmd := fs.String("check-cmd", "/usr/local/bin/ytg supervisor ha vrrp-check", "Command invoked by Keepalived track_script")

	if err := fs.Parse(args); err != nil {
		return 1
	}

	mPath := *manifestPath
	if *manifestAlias != "" {
		mPath = *manifestAlias
	}

	m, err := manifest.ParseFile(filepath.Clean(mPath))
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "[ytg ha error] failed to parse manifest %s: %v\n", mPath, err)
		return 1
	}
	if m.HA == nil {
		_, _ = fmt.Fprintf(errOut, "[ytg ha error] manifest %s does not define an 'ha' section\n", mPath)
		return 1
	}

	conf, err := supervisor.RenderKeepalivedConfig(m.HA, *instanceName, *checkCmd)
	if err != nil {
		_, _ = fmt.Fprintf(errOut, "[ytg ha error] failed to render keepalived config: %v\n", err)
		return 1
	}

	_, _ = fmt.Fprint(out, conf)
	return 0
}

func printSupervisorHAHelpTo(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: ytg supervisor ha <subcommand> [options]")
	_, _ = fmt.Fprintln(w)
	_, _ = fmt.Fprintln(w, "Subcommands (2-Node Active-Standby VRRP / Keepalived Integration):")
	_, _ = fmt.Fprintln(w, "  vrrp-check [--state <path>] [-c <manifest.yaml>] [--max-stale <sec>] [--json]")
	_, _ = fmt.Fprintln(w, "      Exit 0 if supervised processes are RUNNING and state is fresh; exit 1 otherwise.")
	_, _ = fmt.Fprintln(w, "  keepalived-conf -c <manifest.yaml> [--name <VI_NAME>] [--check-cmd <cmd>]")
	_, _ = fmt.Fprintln(w, "      Render Keepalived VRRP configuration snippet from manifest ha section.")
}
