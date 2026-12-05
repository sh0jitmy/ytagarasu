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
	"strings"
	"testing"
	"time"
)

func TestRunPostDeployHook(t *testing.T) {
	t.Parallel()

	t.Run("empty hook path is a no-op", func(t *testing.T) {
		t.Parallel()
		out, err := RunPostDeployHook(context.Background(), "", nil, time.Second)
		if err != nil || out != "" {
			t.Fatalf("expected no-op, got out=%q err=%v", out, err)
		}
	})

	t.Run("rejects directory and missing path", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if _, err := RunPostDeployHook(context.Background(), dir, nil, time.Second); err == nil {
			t.Fatalf("expected error for directory path, got nil")
		}
		if _, err := RunPostDeployHook(context.Background(), filepath.Join(dir, "missing.sh"), nil, time.Second); err == nil {
			t.Fatalf("expected error for missing path, got nil")
		}
	})

	t.Run("executes local hook script with env vars", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		var scriptPath, body string
		if runtime.GOOS == "windows" {
			scriptPath = filepath.Join(dir, "notify.cmd")
			body = "@echo off\r\necho HOOK_OK:%YTG_DEPLOY_STATUS%\r\n"
		} else {
			scriptPath = filepath.Join(dir, "notify.sh")
			body = "#!/bin/sh\necho \"HOOK_OK:${YTG_DEPLOY_STATUS}\"\n"
		}
		// #nosec G306 -- Executable test script inside isolated t.TempDir
		if err := os.WriteFile(scriptPath, []byte(body), 0700); err != nil {
			t.Fatalf("write hook script: %v", err)
		}

		out, err := RunPostDeployHook(context.Background(), scriptPath, map[string]string{
			"YTG_DEPLOY_STATUS": "SUCCESS",
		}, 5*time.Second)
		if err != nil {
			t.Fatalf("RunPostDeployHook failed: %v (out=%s)", err, out)
		}
		if !strings.Contains(out, "HOOK_OK:SUCCESS") {
			t.Fatalf("expected HOOK_OK:SUCCESS in output, got %q", out)
		}
	})
}
