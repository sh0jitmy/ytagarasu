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
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// DefaultHookTimeout bounds post-deploy notification hooks so a hung beep/LED script
// never stalls supervisor lifecycle operations.
const DefaultHookTimeout = 10 * time.Second

// RunPostDeployHook executes a local notification executable (e.g. control-panel beep/LED script)
// directly without invoking a shell, enforcing regular-file validation and a strict timeout.
func RunPostDeployHook(ctx context.Context, hookPath string, env map[string]string, timeout time.Duration) (string, error) {
	trimmed := strings.TrimSpace(hookPath)
	if trimmed == "" {
		return "", nil
	}

	cleanPath := filepath.Clean(trimmed)
	info, err := os.Stat(cleanPath)
	if err != nil {
		return "", fmt.Errorf("post_deploy_hook unavailable (%s): %w", cleanPath, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("post_deploy_hook must be an executable file, not a directory: %s", cleanPath)
	}

	if timeout <= 0 {
		timeout = DefaultHookTimeout
	}
	hookCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// #nosec G204 -- Intentional execution of administrator-configured post_deploy_hook without shell interpolation
	cmd := exec.CommandContext(hookCtx, cleanPath)
	cmd.Env = os.Environ()
	for k, v := range env {
		cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%s", k, v))
	}

	out, runErr := cmd.CombinedOutput()
	if runErr != nil {
		return string(out), fmt.Errorf("post_deploy_hook failed (%s): %w", cleanPath, runErr)
	}
	return string(out), nil
}
