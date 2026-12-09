/*
 * Copyright The Microcks Authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *  http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */
package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHealthCommandJSONAndExitCode(t *testing.T) {
	for _, tc := range []struct {
		name       string
		database   int
		wantStatus string
		wantCode   int
	}{
		{name: "healthy", database: http.StatusOK, wantStatus: "healthy", wantCode: 0},
		{name: "degraded", database: http.StatusServiceUnavailable, wantStatus: "degraded", wantCode: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/version/info":
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`{"versionId":"1.2.3"}`))
				case "/api/health":
					w.WriteHeader(tc.database)
				case "/api/keycloak/config":
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`{"enabled":false}`))
				case "/api/features/config":
					w.Header().Set("Content-Type", "application/json")
					w.Write([]byte(`{"async-api":{"enabled":"false"}}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()

			root, err := NewCommand()
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			root.SetOut(&out)
			root.SetArgs([]string{"health", "--json", "--microcksURL", server.URL})
			err = root.Execute()
			if got := ExitCodeFor(err); got != tc.wantCode {
				t.Fatalf("exit code = %d, want %d (err %v)", got, tc.wantCode, err)
			}
			var report map[string]any
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatalf("invalid JSON output %q: %v", out.String(), err)
			}
			if report["status"] != tc.wantStatus {
				t.Fatalf("status = %v, want %q", report["status"], tc.wantStatus)
			}
		})
	}
}

func TestHealthCommandUnreachableExitCodeAndReason(t *testing.T) {
	root, err := NewCommand()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"health", "--json", "--microcksURL", "http://127.0.0.1:1"})
	err = root.Execute()
	if got := ExitCodeFor(err); got != 1 {
		t.Fatalf("exit code = %d, want 1 (err %v)", got, err)
	}
	var report map[string]any
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON output %q: %v", out.String(), err)
	}
	if report["status"] != "unreachable" || report["error"] == "" {
		t.Fatalf("unreachable report has no diagnostic: %v", report)
	}
}

func TestHealthWatchStopsOnContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version/info":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"versionId":"1.2.3"}`))
		case "/api/health":
		case "/api/keycloak/config":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"enabled":false}`))
		case "/api/features/config":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"async-api":{"enabled":"false"}}`))
		}
	}))
	defer server.Close()

	root, err := NewCommand()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root.SetContext(ctx)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"health", "--watch", "--interval", "1ms", "--microcksURL", server.URL})
	done := make(chan error, 1)
	go func() { done <- root.Execute() }()
	time.Sleep(250 * time.Millisecond)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watch returned error after cancellation: %v", err)
	}
	if strings.Count(out.String(), "Status:") < 2 {
		t.Fatalf("watch did not refresh output: %q", out.String())
	}
}

func TestHealthUsesConfiguredContextWithoutOAuth(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version/info":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"versionId":"1.2.3"}`))
		case "/api/health":
		case "/api/keycloak/config":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"enabled":false}`))
		case "/api/features/config":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"async-api":{"enabled":"false"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	configPath := filepath.Join(t.TempDir(), "config")
	config := "current-context: test\ncontexts:\n- name: test\n  server: " + server.URL + "\n  user: test\nservers:\n- name: local\n  server: " + server.URL + "\n  insecureTLS: true\nusers:\n- name: test\n  auth-token: stale\n  refresh-token: stale\n"
	if err := os.WriteFile(configPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	root, err := NewCommand()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"health", "--json", "--config", configPath})
	err = root.Execute()
	if err != nil {
		t.Fatalf("health with saved context returned error: %v", err)
	}
	var report map[string]any
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("invalid JSON output %q: %v", out.String(), err)
	}
	if report["status"] != "healthy" {
		t.Fatalf("status = %v, want healthy", report["status"])
	}
}
