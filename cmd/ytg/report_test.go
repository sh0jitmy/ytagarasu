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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/sh0jitmy/ytagarasu/pkg/supervisor"
)

func TestRunReportCommand_AuditHTMLAndXSSProtection(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	manifestPath := filepath.Join(tmpDir, "manifest.yaml")
	statePath := filepath.Join(tmpDir, "supervisor.state")
	htmlOutPath := filepath.Join(tmpDir, "certificate.html")

	var hookPath, hookBody string
	if runtime.GOOS == "windows" {
		hookPath = filepath.Join(tmpDir, "beep.cmd")
		hookBody = "@echo off\r\necho BEEP_SENT:%YTG_DEPLOY_STATUS%\r\n"
	} else {
		hookPath = filepath.Join(tmpDir, "beep.sh")
		hookBody = "#!/bin/sh\necho \"BEEP_SENT:${YTG_DEPLOY_STATUS}\"\n"
	}
	// #nosec G306 -- Executable test script inside isolated t.TempDir
	if err := os.WriteFile(hookPath, []byte(hookBody), 0700); err != nil {
		t.Fatalf("write hook: %v", err)
	}

	manifestContent := "version: \"1.0\"\n" +
		"bundleVersion: \"1.2.3\"\n" +
		"release: \"v1.2.3-<script>alert(1)</script>\"\n" +
		"postDeployHook: " + jsonQuote(hookPath) + "\n" +
		"targets:\n" +
		"  - os: \"ubuntu\"\n" +
		"    release: \"24.04\"\n" +
		"    arch: \"amd64\"\n" +
		"applications:\n" +
		"  - name: \"his-core\"\n" +
		"    type: \"golang\"\n" +
		"    destination: \"/opt/his/core\"\n"
	if err := os.WriteFile(manifestPath, []byte(manifestContent), 0600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}

	st := supervisor.SupervisorState{
		ManifestPath: manifestPath,
		UpdatedAt:    time.Now(),
		Processes: map[string]supervisor.ProcessRuntimeStatus{
			"his-core": {
				Name:        "his-core",
				PID:         4242,
				State:       supervisor.StateRunning,
				StartedAt:   time.Now().Add(-5 * time.Minute),
				CurrentPath: "/opt/his/core",
			},
		},
	}
	stBytes, err := json.Marshal(st)
	if err != nil {
		t.Fatalf("marshal state: %v", err)
	}
	if writeErr := os.WriteFile(statePath, stBytes, 0600); writeErr != nil {
		t.Fatalf("write state: %v", writeErr)
	}

	t.Run("renders A4 zero-CDN HTML with escaped XSS and runs post_deploy_hook", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		code := runReportCommand([]string{
			"--format", "audit-html",
			"-c", manifestPath,
			"--state", statePath,
			"-o", htmlOutPath,
			"--run-hook",
		}, &out, &errOut)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (err=%s)", code, errOut.String())
		}

		htmlBytes, readErr := os.ReadFile(filepath.Clean(htmlOutPath))
		if readErr != nil {
			t.Fatalf("read generated HTML: %v", readErr)
		}
		htmlStr := string(htmlBytes)

		for _, mustHave := range []string{
			"@page { size: A4;",
			"デプロイ完了証明書",
			"his-core",
			"BEEP_SENT:WARN",
			"&lt;script&gt;alert(1)&lt;/script&gt;",
		} {
			if !strings.Contains(htmlStr, mustHave) {
				t.Errorf("generated HTML missing %q", mustHave)
			}
		}
		if strings.Contains(htmlStr, "<script>alert(1)</script>") {
			t.Errorf("unescaped script tag found in audit HTML")
		}
		if strings.Contains(htmlStr, "https://") || strings.Contains(htmlStr, "http://") {
			t.Errorf("external CDN/HTTP reference detected in Zero-CDN audit HTML")
		}
	})

	t.Run("outputs structured JSON format", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		code := runReportCommand([]string{
			"--format", "json",
			"-c", manifestPath,
			"--state", statePath,
		}, &out, &errOut)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (err=%s)", code, errOut.String())
		}
		var cert AuditCertificateData
		if unmarshalErr := json.Unmarshal(out.Bytes(), &cert); unmarshalErr != nil {
			t.Fatalf("unmarshal json report: %v", unmarshalErr)
		}
		if cert.RunningCount != 1 || cert.TotalCount != 1 || cert.ManifestSHA256 == "" {
			t.Fatalf("unexpected cert JSON: %+v", cert)
		}
	})

	t.Run("rejects unsupported format", func(t *testing.T) {
		t.Parallel()
		var out, errOut bytes.Buffer
		code := runReportCommand([]string{"--format", "pdf", "-c", manifestPath}, &out, &errOut)
		if code != 1 {
			t.Fatalf("expected exit 1 for unsupported format, got %d", code)
		}
	})
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
