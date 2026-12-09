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
package connectors

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckHealth(t *testing.T) {
	for _, tc := range []struct {
		name       string
		database   int
		wantStatus string
	}{
		{name: "healthy", database: http.StatusOK, wantStatus: "healthy"},
		{name: "database degraded", database: http.StatusServiceUnavailable, wantStatus: "degraded"},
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

			client, err := NewMicrocksClient(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			report, err := client.CheckHealth("")
			if err != nil {
				t.Fatal(err)
			}
			if report.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", report.Status, tc.wantStatus)
			}
			if report.Version != "1.2.3" || report.Checks["api"].Status != "healthy" {
				t.Fatalf("unexpected API result: %+v", report)
			}
		})
	}
}

func TestCheckHealthUnreachable(t *testing.T) {
	client, err := NewMicrocksClient("http://user:secret@127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	report, err := client.CheckHealth("")
	if err == nil {
		t.Fatal("expected a connection error")
	}
	if strings.Contains(report.Error, "secret") || strings.Contains(report.ServerURL, "secret") {
		t.Fatalf("unreachable report exposed URL credentials: %+v", report)
	}
}

func TestCheckHealthDoesNotTrustMissingKeycloakConfig(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version/info":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"versionId":"1.2.3"}`))
		case "/api/health":
		case "/api/keycloak/config":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{}`))
		case "/api/features/config":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"async-api":{"enabled":"false"}}`))
		}
	}))
	defer server.Close()
	client, err := NewMicrocksClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	report, err := client.CheckHealth("")
	if err == nil {
		t.Fatal("expected malformed Keycloak config to fail")
	}
	if report.Status != "unreachable" || report.Checks["keycloak"].Status != "unknown" {
		t.Fatalf("unexpected malformed-config report: %+v", report)
	}
}

func TestCheckHealthReportsFailuresAndRedactsServerCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version/info":
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"versionId":"1.2.3"}`))
		case "/api/health":
		case "/api/keycloak/config":
			http.Error(w, "unavailable", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	client, err := NewMicrocksClient(strings.Replace(server.URL, "http://", "http://user:secret@", 1))
	if err != nil {
		t.Fatal(err)
	}
	report, err := client.CheckHealth("")
	if err == nil {
		t.Fatal("expected a Keycloak config API error")
	}
	if report.Status != "unreachable" || !strings.Contains(report.Error, "HTTP 500") {
		t.Fatalf("unexpected failure report: %+v", report)
	}
	if strings.Contains(report.ServerURL, "secret") || strings.Contains(report.Error, "secret") {
		t.Fatalf("report exposed URL credentials: %+v", report)
	}
}

func TestCheckHealthProbesConfiguredAsyncMinion(t *testing.T) {
	asyncServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/q/health/ready" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"UP"}`))
	}))
	defer asyncServer.Close()

	microcksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			w.Write([]byte(`{"async-api":{"enabled":"true"}}`))
		}
	}))
	defer microcksServer.Close()

	client, err := NewMicrocksClient(microcksServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	report, err := client.CheckHealth(asyncServer.URL)
	if err != nil {
		t.Fatal(err)
	}
	if report.Checks["asyncMinion"].Status != "healthy" {
		t.Fatalf("Async Minion status = %q, want healthy", report.Checks["asyncMinion"].Status)
	}
}
