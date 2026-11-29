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

//go:build !windows

package supervisor

import (
	"fmt"
	"os"
	"path/filepath"
)

// syncDir flushes the parent directory entry to disk after an atomic rename,
// ensuring the updated state file reference survives abrupt power loss (POSIX fsync(2)).
func syncDir(dirPath string) error {
	dir, err := os.Open(filepath.Clean(dirPath))
	if err != nil {
		return fmt.Errorf("failed to open parent directory for fsync: %w", err)
	}
	syncErr := dir.Sync()
	closeErr := dir.Close()
	if syncErr != nil {
		return fmt.Errorf("failed to fsync parent directory: %w", syncErr)
	}
	if closeErr != nil {
		return fmt.Errorf("failed to close parent directory after fsync: %w", closeErr)
	}
	return nil
}
