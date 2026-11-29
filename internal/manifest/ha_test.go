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

package manifest

import (
	"errors"
	"testing"
)

func TestValidateHA(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		ha      *HAConfig
		wantErr bool
	}{
		{
			name: "valid MASTER config with CIDR and authPass",
			ha: &HAConfig{
				VirtualIP:         "192.168.10.100/24",
				Interface:         "eth0",
				VirtualRouterID:   51,
				State:             "MASTER",
				Priority:          110,
				AuthPass:          "ytg2026",
				CheckIntervalSec:  2,
				Fall:              2,
				Rise:              2,
				MaxStateStaleSec:  15,
				RequiredProcesses: []string{"api", "postgres"},
			},
			wantErr: false,
		},
		{
			name: "valid bare IPv4 with defaults",
			ha: &HAConfig{
				VirtualIP:       "10.0.0.50",
				Interface:       "ens192",
				VirtualRouterID: 1,
			},
			wantErr: false,
		},
		{
			name:    "nil HA config",
			ha:      nil,
			wantErr: true,
		},
		{
			name: "invalid virtualIP",
			ha: &HAConfig{
				VirtualIP:       "999.999.1.1/24",
				Interface:       "eth0",
				VirtualRouterID: 51,
			},
			wantErr: true,
		},
		{
			name: "interface with keepalived injection delimiter",
			ha: &HAConfig{
				VirtualIP:       "192.168.10.100/24",
				Interface:       "eth0\nnotify_master /tmp/evil.sh",
				VirtualRouterID: 51,
			},
			wantErr: true,
		},
		{
			name: "virtualRouterID out of RFC 5798 range (0)",
			ha: &HAConfig{
				VirtualIP:       "192.168.10.100/24",
				Interface:       "eth0",
				VirtualRouterID: 0,
			},
			wantErr: true,
		},
		{
			name: "virtualRouterID out of RFC 5798 range (256)",
			ha: &HAConfig{
				VirtualIP:       "192.168.10.100/24",
				Interface:       "eth0",
				VirtualRouterID: 256,
			},
			wantErr: true,
		},
		{
			name: "invalid state",
			ha: &HAConfig{
				VirtualIP:       "192.168.10.100/24",
				Interface:       "eth0",
				VirtualRouterID: 51,
				State:           "ACTIVE",
			},
			wantErr: true,
		},
		{
			name: "priority out of range (255)",
			ha: &HAConfig{
				VirtualIP:       "192.168.10.100/24",
				Interface:       "eth0",
				VirtualRouterID: 51,
				Priority:        255,
			},
			wantErr: true,
		},
		{
			name: "authPass exceeds 8 characters",
			ha: &HAConfig{
				VirtualIP:       "192.168.10.100/24",
				Interface:       "eth0",
				VirtualRouterID: 51,
				AuthPass:        "too-long-pass",
			},
			wantErr: true,
		},
		{
			name: "negative timing parameter",
			ha: &HAConfig{
				VirtualIP:        "192.168.10.100/24",
				Interface:        "eth0",
				VirtualRouterID:  51,
				MaxStateStaleSec: -1,
			},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateHA(tc.ha)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				if !errors.Is(err, ErrInvalidHA) {
					t.Fatalf("expected ErrInvalidHA, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestParseManifestWithHA(t *testing.T) {
	t.Parallel()

	raw := []byte(`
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
  virtualIP: "192.168.100.10/24"
  interface: "eth0"
  virtualRouterID: 51
  state: "MASTER"
  priority: 120
  authPass: "hispass1"
  requiredProcesses:
    - "his-api"
`)

	m, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if m.HA == nil {
		t.Fatalf("expected HA section to be parsed")
	}
	if m.HA.VirtualIP != "192.168.100.10/24" || m.HA.VirtualRouterID != 51 || m.HA.Priority != 120 {
		t.Fatalf("unexpected HA config parsed: %+v", m.HA)
	}
}
