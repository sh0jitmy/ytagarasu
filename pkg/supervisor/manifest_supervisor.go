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
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sh0jitmy/ytagarasu/internal/manifest"
	"gopkg.in/yaml.v3"
)

// SupervisorState records running process states for CLI telemetry and management.
type SupervisorState struct {
	ManifestPath string                          `json:"manifest_path"`
	UpdatedAt    time.Time                       `json:"updated_at"`
	Processes    map[string]ProcessRuntimeStatus `json:"processes"`
}

// ManifestSpec represents deployment manifest structure for process supervision.
type ManifestSpec struct {
	Version     string                   `yaml:"version"`
	Release     string                   `yaml:"release,omitempty"`
	ComposeFile string                   `yaml:"composeFile,omitempty"`
	Processes   []ProcessConfig          `yaml:"processes,omitempty"`
	Containers  []manifest.ContainerSpec `yaml:"containers,omitempty"`
	Services    []struct {
		Name          string `yaml:"name"`
		Binary        string `yaml:"binary,omitempty"`
		Action        string `yaml:"action,omitempty"`
		AutoRestart   *bool  `yaml:"auto_restart,omitempty"`
		LogPath       string `yaml:"log_path,omitempty"`
		LogMaxSizeMB  int    `yaml:"log_max_size_mb,omitempty"`
		LogMaxBackups int    `yaml:"log_max_backups,omitempty"`
		LogCompress   bool   `yaml:"log_compress,omitempty"`
	} `yaml:"services,omitempty"`
	Applications []struct {
		Name          string `yaml:"name"`
		Artifact      string `yaml:"artifact,omitempty"`
		Destination   string `yaml:"destination,omitempty"`
		LogPath       string `yaml:"log_path,omitempty"`
		LogMaxSizeMB  int    `yaml:"log_max_size_mb,omitempty"`
		LogMaxBackups int    `yaml:"log_max_backups,omitempty"`
		LogCompress   bool   `yaml:"log_compress,omitempty"`
	} `yaml:"applications,omitempty"`
}

// ManifestSupervisor coordinates multiple supervised processes defined in a manifest.
type ManifestSupervisor struct {
	manifestPath    string
	mu              sync.RWMutex
	supervisors     map[string]ProcessSupervisor
	configs         map[string]ProcessConfig
	containers      []manifest.ContainerSpec
	targetNetworks  []string
	createdNetworks []string
}

// ManifestSupervisorConfig defines runtime guardrails and preflight checks for ManifestSupervisor.
type ManifestSupervisorConfig struct {
	RequireDockerPreflight bool
	PreflightPortCheck     bool
}

// NewManifestSupervisor loads and initializes a manifest-driven supervisor.
func NewManifestSupervisor(manifestPath string) (*ManifestSupervisor, error) {
	return NewManifestSupervisorWithConfig(nil, manifestPath, ManifestSupervisorConfig{})
}

// NewManifestSupervisorWithConfig creates a supervisor from parsed manifest and optional config.
func NewManifestSupervisorWithConfig(m *manifest.Manifest, manifestPath string, cfg ManifestSupervisorConfig) (*ManifestSupervisor, error) {
	var data []byte
	var err error
	if manifestPath != "" {
		cleanPath := filepath.Clean(manifestPath)
		data, err = os.ReadFile(cleanPath)
		if err != nil {
			return nil, fmt.Errorf("failed to read manifest file %s: %w", manifestPath, err)
		}
	} else if m != nil {
		data, err = yaml.Marshal(m)
		if err != nil {
			return nil, fmt.Errorf("failed to marshal manifest: %w", err)
		}
	} else {
		return nil, errors.New("either manifest struct or manifestPath must be provided")
	}

	ms, err := NewManifestSupervisorFromYAMLWithConfig(data, cfg)
	if err != nil {
		return nil, err
	}
	ms.manifestPath = manifestPath
	return ms, nil
}

// NewManifestSupervisorFromYAML constructs ManifestSupervisor from raw YAML bytes.
func NewManifestSupervisorFromYAML(data []byte) (*ManifestSupervisor, error) {
	return NewManifestSupervisorFromYAMLWithConfig(data, ManifestSupervisorConfig{})
}

// NewManifestSupervisorFromYAMLWithConfig constructs ManifestSupervisor from raw YAML bytes with preflight config.
func NewManifestSupervisorFromYAMLWithConfig(data []byte, cfg ManifestSupervisorConfig) (*ManifestSupervisor, error) {
	var spec ManifestSpec
	err := yaml.Unmarshal(data, &spec)
	if err != nil || (len(spec.Processes) == 0 && len(spec.Containers) == 0 && len(spec.Services) == 0 && len(spec.Applications) == 0) {
		// Zero-Conversion Direct Ingestion: Check if this is a standalone docker-compose YAML
		if compManifest, compErr := manifest.ConvertComposeToManifest(data, "compose-app"); compErr == nil && len(compManifest.Containers) > 0 {
			spec.Containers = compManifest.Containers
			if spec.Release == "" {
				spec.Release = compManifest.Release
			}
			err = nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to parse manifest YAML: %w", err)
	}

	if cfg.RequireDockerPreflight && len(spec.Containers) > 0 {
		if err := CheckDockerDaemonReachable(context.Background()); err != nil {
			return nil, fmt.Errorf("preflight failed: %w", err)
		}
	}

	configs := make(map[string]ProcessConfig)

	// 1. Explicit processes section
	for _, proc := range spec.Processes {
		configs[proc.Name] = proc
	}

	// 2. Services section mapping
	for _, svc := range spec.Services {
		if _, exists := configs[svc.Name]; !exists {
			bin := svc.Binary
			if bin == "" {
				bin = svc.Name
			}
			autoRestart := true
			if svc.AutoRestart != nil {
				autoRestart = *svc.AutoRestart
			}
			configs[svc.Name] = ProcessConfig{
				Name:          svc.Name,
				Binary:        bin,
				AutoRestart:   autoRestart,
				MaxRetries:    3,
				LogPath:       svc.LogPath,
				LogMaxSizeMB:  svc.LogMaxSizeMB,
				LogMaxBackups: svc.LogMaxBackups,
				LogCompress:   svc.LogCompress,
			}
		}
	}

	// 3. Applications section mapping fallback
	for _, app := range spec.Applications {
		if _, exists := configs[app.Name]; !exists {
			bin := app.Destination
			if bin == "" {
				bin = app.Artifact
			}
			if bin == "" {
				bin = app.Name
			}
			configs[app.Name] = ProcessConfig{
				Name:          app.Name,
				Binary:        bin,
				AutoRestart:   true,
				MaxRetries:    3,
				LogPath:       app.LogPath,
				LogMaxSizeMB:  app.LogMaxSizeMB,
				LogMaxBackups: app.LogMaxBackups,
				LogCompress:   app.LogCompress,
			}
		}
	}

	// 4. Declarative Containers section mapping
	defaultNet := fmt.Sprintf("ytg-%s-net", SanitizeDockerNetworkName(spec.Release))
	networkSet := make(map[string]bool)
	resolvedContainers := make([]manifest.ContainerSpec, 0, len(spec.Containers))

	for _, ctr := range spec.Containers {
		if ctr.Name == "" {
			continue
		}
		if ctr.Network == "" {
			ctr.Network = defaultNet
		}
		networkSet[ctr.Network] = true
		resolvedContainers = append(resolvedContainers, ctr)

		if _, exists := configs[ctr.Name]; !exists {
			args := []string{"run", "--rm", "--name", ctr.Name}

			if ctr.Network != "" {
				args = append(args, "--network", ctr.Network)
			}

			for _, p := range ctr.Ports {
				trimmed := strings.TrimSpace(p)
				if trimmed != "" {
					args = append(args, "-p", trimmed)
				}
			}

			for _, v := range ctr.Volumes {
				trimmed := strings.TrimSpace(v)
				if trimmed != "" {
					args = append(args, "-v", trimmed)
				}
			}

			for k, v := range ctr.Environment {
				args = append(args, "-e", fmt.Sprintf("%s=%s", k, v))
			}

			args = append(args, ctr.Image)

			if len(ctr.Command) > 0 {
				args = append(args, ctr.Command...)
			}

			autoRestart := true
			if ctr.AutoRestart != nil {
				autoRestart = *ctr.AutoRestart
			}
			maxRetries := ctr.MaxRetries
			if maxRetries <= 0 {
				maxRetries = 5
			}

			primaryPort := 0
			if len(ctr.Ports) > 0 {
				parts := strings.Split(ctr.Ports[0], ":")
				if len(parts) >= 1 {
					_, _ = fmt.Sscanf(parts[0], "%d", &primaryPort)
				}
			}

			configs[ctr.Name] = ProcessConfig{
				Name:           ctr.Name,
				Binary:         "docker",
				Args:           args,
				AutoRestart:    autoRestart,
				MaxRetries:     maxRetries,
				ListenPort:     primaryPort,
				PreflightPort:  cfg.PreflightPortCheck,
				HealthEndpoint: ctr.HealthEndpoint,
				LogPath:        ctr.LogPath,
				LogMaxSizeMB:   ctr.LogMaxSizeMB,
				LogMaxBackups:  ctr.LogMaxBackups,
				LogCompress:    ctr.LogCompress,
			}
		}
	}

	if len(configs) == 0 {
		return nil, errors.New("manifest does not contain any runnable processes, services, or applications")
	}

	supervisors := make(map[string]ProcessSupervisor)
	for name, cfg := range configs {
		supervisors[name] = NewProcessSupervisor(cfg)
	}

	targetNetworks := make([]string, 0, len(networkSet))
	for netName := range networkSet {
		targetNetworks = append(targetNetworks, netName)
	}

	return &ManifestSupervisor{
		supervisors:    supervisors,
		configs:        configs,
		containers:     resolvedContainers,
		targetNetworks: targetNetworks,
	}, nil
}

// StartAll starts all managed processes defined in the manifest.
func (m *ManifestSupervisor) StartAll(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Ensure isolated custom bridge networks exist before starting containers
	if err := m.ensureDockerNetworks(ctx); err != nil {
		return fmt.Errorf("failed ensuring docker networks: %w", err)
	}

	// Ensure all offline container images are loaded before supervision
	if err := m.ensureContainerImagesLoaded(ctx); err != nil {
		return fmt.Errorf("failed ensuring container images: %w", err)
	}

	for name, s := range m.supervisors {
		if err := s.Start(ctx); err != nil {
			return fmt.Errorf("failed to start process %s: %w", name, err)
		}
	}
	return nil
}

// StopAll stops all managed processes with grace period.
func (m *ManifestSupervisor) StopAll(gracePeriod time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var firstErr error
	for name, s := range m.supervisors {
		if err := s.Stop(gracePeriod); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("failed to stop process %s: %w", name, err)
		}
	}

	// Clean up auto-created networks after all processes stop
	m.cleanupDockerNetworks(context.Background())

	return firstErr
}

// RestartProcess restarts a single specific process by name.
func (m *ManifestSupervisor) RestartProcess(ctx context.Context, name string) error {
	m.mu.RLock()
	s, exists := m.supervisors[name]
	m.mu.RUnlock()

	if !exists {
		return fmt.Errorf("process %s not found in manifest", name)
	}
	return s.Restart(ctx)
}

// RestartAll restarts all processes managed by the manifest.
func (m *ManifestSupervisor) RestartAll(ctx context.Context) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for name, s := range m.supervisors {
		if err := s.Restart(ctx); err != nil {
			return fmt.Errorf("failed to restart process %s: %w", name, err)
		}
	}
	return nil
}

// RollbackProcess executes stateful rollback for a single process.
func (m *ManifestSupervisor) RollbackProcess(ctx context.Context, name string) error {
	m.mu.RLock()
	s, exists := m.supervisors[name]
	m.mu.RUnlock()

	if !exists {
		return fmt.Errorf("process %s not found in manifest", name)
	}
	return s.Rollback(ctx)
}

// RollbackAll rolls back all processes managed by the manifest.
func (m *ManifestSupervisor) RollbackAll(ctx context.Context) error {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for name, s := range m.supervisors {
		if err := s.Rollback(ctx); err != nil {
			return fmt.Errorf("failed to rollback process %s: %w", name, err)
		}
	}
	return nil
}

// Status returns runtime status for all processes in the manifest.
func (m *ManifestSupervisor) Status() map[string]ProcessRuntimeStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()

	res := make(map[string]ProcessRuntimeStatus, len(m.supervisors))
	for name, s := range m.supervisors {
		res[name] = s.Status()
	}
	return res
}

// SaveState writes current status to a state file atomically.
func (m *ManifestSupervisor) SaveState(statePath string) error {
	cleanPath := filepath.Clean(statePath)
	tmpPath := cleanPath + ".tmp"

	state := SupervisorState{
		ManifestPath: m.manifestPath,
		UpdatedAt:    time.Now(),
		Processes:    m.Status(),
	}

	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal supervisor state: %w", err)
	}

	f, err := os.OpenFile(filepath.Clean(tmpPath), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600) //nolint:gosec
	if err != nil {
		return fmt.Errorf("failed to open temp state: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("failed to write temp state: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("failed to sync temp state (fsync): %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("failed to close temp state: %w", err)
	}

	if err := os.Rename(tmpPath, cleanPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("failed to atomically commit state: %w", err)
	}

	if err := syncDir(filepath.Dir(cleanPath)); err != nil {
		return fmt.Errorf("failed to sync state directory: %w", err)
	}

	return nil
}

// RecoverState cleans up any orphaned temporary state file left by an abrupt power loss
// and loads the persisted state. If the state file is corrupt or empty, it is quarantined
// to "<statePath>.corrupt" and (nil, true, nil) is returned so boot recovery can proceed cleanly.
func RecoverState(statePath string) (*SupervisorState, bool, error) {
	cleanPath := filepath.Clean(statePath)
	tmpPath := cleanPath + ".tmp"
	_ = os.Remove(tmpPath)

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, false, nil
		}
		return nil, false, fmt.Errorf("failed to read state file during recovery: %w", err)
	}

	var state SupervisorState
	if len(data) == 0 || json.Unmarshal(data, &state) != nil {
		corruptPath := cleanPath + ".corrupt"
		if renameErr := os.Rename(cleanPath, corruptPath); renameErr != nil {
			return nil, false, fmt.Errorf("failed to quarantine corrupt state file: %w", renameErr)
		}
		_ = syncDir(filepath.Dir(cleanPath))
		return nil, true, nil
	}

	return &state, false, nil
}

// LoadState reads supervisor state from a state file with transient retries.
func LoadState(statePath string) (*SupervisorState, error) {
	cleanPath := filepath.Clean(statePath)

	var lastErr error
	for attempt := 0; attempt < 10; attempt++ {
		data, err := os.ReadFile(cleanPath)
		if err != nil {
			lastErr = err
			time.Sleep(50 * time.Millisecond)
			continue
		}

		if len(data) == 0 {
			lastErr = errors.New("state file is currently empty")
			time.Sleep(50 * time.Millisecond)
			continue
		}

		var state SupervisorState
		if err := json.Unmarshal(data, &state); err != nil {
			lastErr = err
			time.Sleep(50 * time.Millisecond)
			continue
		}

		return &state, nil
	}

	return nil, fmt.Errorf("failed to read state file after retries: %w", lastErr)
}

// ensureContainerImagesLoaded loads offline container image archives via `docker load -i`.
func (m *ManifestSupervisor) ensureContainerImagesLoaded(ctx context.Context) error {
	if len(m.containers) == 0 {
		return nil
	}

	// Verify Docker daemon reachable before attempting load
	if err := CheckDockerDaemonReachable(ctx); err != nil {
		return fmt.Errorf("cannot load container images: %w", err)
	}

	baseDir := "."
	if m.manifestPath != "" {
		baseDir = filepath.Dir(m.manifestPath)
	}

	for _, ctr := range m.containers {
		archiveRel := ctr.ImageArchive
		if archiveRel == "" {
			archiveRel = filepath.Join("images", fmt.Sprintf("%s.tar", ctr.Name))
		}
		archivePath := filepath.Join(baseDir, archiveRel)
		cleanArchive := filepath.Clean(archivePath)

		if _, err := os.Stat(cleanArchive); err == nil {
			if valErr := ValidateTarArchive(cleanArchive); valErr != nil {
				return fmt.Errorf("container archive validation failed for %s (%s): %w", ctr.Name, cleanArchive, valErr)
			}
			// Archive exists, load it via docker load -i
			//nolint:gosec // Safe execution of docker load with cleaned file path
			cmd := exec.CommandContext(ctx, "docker", "load", "-i", cleanArchive)
			out, loadErr := cmd.CombinedOutput()
			if loadErr != nil {
				return fmt.Errorf("docker load failed for container %s (%s): %w (output: %s)",
					ctr.Name, cleanArchive, loadErr, string(out))
			}
		}
	}
	return nil
}

// ensureDockerNetworks ensures all custom bridge networks needed by containers exist.
func (m *ManifestSupervisor) ensureDockerNetworks(ctx context.Context) error {
	if len(m.containers) == 0 {
		return nil
	}
	if err := CheckDockerDaemonReachable(ctx); err != nil {
		return fmt.Errorf("cannot configure docker networks: %w", err)
	}
	for _, netName := range m.targetNetworks {
		created, err := EnsureDockerNetwork(ctx, netName)
		if err != nil {
			return fmt.Errorf("failed to ensure docker network %s: %w", netName, err)
		}
		if created {
			m.createdNetworks = append(m.createdNetworks, netName)
		}
	}
	return nil
}

// cleanupDockerNetworks safely removes any networks automatically created during supervision.
func (m *ManifestSupervisor) cleanupDockerNetworks(ctx context.Context) {
	for _, netName := range m.createdNetworks {
		_ = RemoveDockerNetwork(ctx, netName)
	}
	m.createdNetworks = nil
}
