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
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/microcks/microcks-cli/pkg/errors"
)

// HealthReport is the stable result returned by the health command.
type HealthReport struct {
	ServerURL string                 `json:"serverUrl"`
	Status    string                 `json:"status"`
	LatencyMS int64                  `json:"latencyMs"`
	Version   string                 `json:"version,omitempty"`
	Error     string                 `json:"error,omitempty"`
	Checks    map[string]HealthCheck `json:"checks"`
}

// HealthCheck describes the result of one subsystem probe.
type HealthCheck struct {
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type healthVersion struct {
	VersionID string `json:"versionId"`
}

type keycloakConfig struct {
	Enabled       *bool  `json:"enabled"`
	AuthServerURL string `json:"auth-server-url"`
	Realm         string `json:"realm"`
}

func (c *microcksClient) CheckHealth(asyncMinionURL string) (HealthReport, error) {
	serverURL := *c.APIURL
	serverURL.User = nil
	serverURL.RawQuery = ""
	serverURL.Fragment = ""
	report := HealthReport{ServerURL: strings.TrimSuffix(serverURL.String(), "/api/"), Status: "healthy", Checks: map[string]HealthCheck{}}

	started := time.Now()
	var version healthVersion
	err := c.healthGet("version/info", &version)
	report.LatencyMS = time.Since(started).Milliseconds()
	if err != nil {
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["api"] = HealthCheck{Status: "unreachable", Detail: report.Error}
		return report, err
	}
	if version.VersionID == "" {
		err = errors.Wrapf(errors.KindAPI, "Microcks version response is missing versionId")
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["api"] = HealthCheck{Status: "unreachable", Detail: report.Error}
		return report, err
	}
	report.Version = version.VersionID
	report.Checks["api"] = HealthCheck{Status: "healthy"}

	resp, err := c.requestHealth("health")
	if err != nil {
		if c.ctx.Err() != nil {
			return report, err
		}
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["database"] = HealthCheck{Status: "unknown", Detail: report.Error}
		return report, err
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		report.Checks["database"] = HealthCheck{Status: "healthy"}
	} else if resp.StatusCode == http.StatusServiceUnavailable {
		report.Checks["database"] = HealthCheck{Status: "degraded", Detail: "Microcks health endpoint returned HTTP 503"}
		report.Status = "degraded"
	} else {
		err = errors.Wrapf(errors.KindAPI, "Microcks health endpoint returned HTTP %d", resp.StatusCode)
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["database"] = HealthCheck{Status: "unknown", Detail: report.Error}
		return report, err
	}

	var kc keycloakConfig
	if err := c.healthGet("keycloak/config", &kc); err != nil {
		if c.ctx.Err() != nil {
			return report, err
		}
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["keycloak"] = HealthCheck{Status: "unknown", Detail: report.Error}
		return report, err
	} else if kc.Enabled == nil {
		err = errors.Wrapf(errors.KindAPI, "Keycloak config response is missing enabled")
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["keycloak"] = HealthCheck{Status: "unknown", Detail: report.Error}
		return report, err
	} else if !*kc.Enabled {
		report.Checks["keycloak"] = HealthCheck{Status: "disabled"}
	} else {
		if kc.AuthServerURL == "" || kc.Realm == "" {
			err = errors.Wrapf(errors.KindAPI, "Keycloak config response is missing auth-server-url or realm")
			report.Status = "unreachable"
			report.Error = sanitizeHealthError(err)
			report.Checks["keycloak"] = HealthCheck{Status: "unknown", Detail: report.Error}
			return report, err
		} else {
			discoveryURL := strings.TrimRight(kc.AuthServerURL, "/") + "/realms/" + url.PathEscape(kc.Realm) + "/.well-known/openid-configuration"
			var discovery struct {
				Issuer string `json:"issuer"`
			}
			if err := c.healthGetURL(discoveryURL, &discovery); err != nil || discovery.Issuer == "" {
				if c.ctx.Err() != nil {
					return report, c.ctx.Err()
				}
				detail := "OIDC discovery response is missing issuer"
				if err != nil {
					detail = sanitizeHealthError(err)
				}
				report.Checks["keycloak"] = HealthCheck{Status: "degraded", Detail: detail}
				report.Status = "degraded"
			} else {
				report.Checks["keycloak"] = HealthCheck{Status: "healthy", Detail: "OIDC discovery is reachable"}
			}
		}
	}

	var features map[string]map[string]string
	if err := c.healthGet("features/config", &features); err != nil {
		if c.ctx.Err() != nil {
			return report, err
		}
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["asyncMinion"] = HealthCheck{Status: "unknown", Detail: report.Error}
		return report, err
	} else if enabled := strings.ToLower(features["async-api"]["enabled"]); enabled == "false" {
		report.Checks["asyncMinion"] = HealthCheck{Status: "disabled"}
	} else if enabled != "true" {
		err = errors.Wrapf(errors.KindAPI, "Microcks features config response is missing async-api.enabled")
		report.Status = "unreachable"
		report.Error = sanitizeHealthError(err)
		report.Checks["asyncMinion"] = HealthCheck{Status: "unknown", Detail: report.Error}
		return report, err
	} else if asyncMinionURL == "" {
		report.Checks["asyncMinion"] = HealthCheck{Status: "unknown", Detail: "set --async-minion-url to check readiness"}
	} else {
		var readiness struct {
			Status string `json:"status"`
		}
		readyURL := strings.TrimRight(asyncMinionURL, "/") + "/q/health/ready"
		if err := c.healthGetURL(readyURL, &readiness); err != nil || !strings.EqualFold(readiness.Status, "UP") {
			if c.ctx.Err() != nil {
				return report, c.ctx.Err()
			}
			detail := "Async Minion readiness status is not UP"
			if err != nil {
				detail = sanitizeHealthError(err)
			}
			report.Checks["asyncMinion"] = HealthCheck{Status: "degraded", Detail: detail}
			report.Status = "degraded"
		} else {
			report.Checks["asyncMinion"] = HealthCheck{Status: "healthy"}
		}
	}
	return report, nil
}

func (c *microcksClient) healthGet(path string, out any) error {
	u := c.APIURL.ResolveReference(&url.URL{Path: path})
	return c.healthGetURL(u.String(), out)
}

func (c *microcksClient) healthGetURL(rawURL string, out any) error {
	resp, err := c.requestHealthURL(rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return errors.Wrapf(errors.KindAPI, "health probe returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return errors.Wrap(errors.KindAPI, fmt.Errorf("parsing health probe response: %w", err))
	}
	return nil
}

func (c *microcksClient) requestHealth(path string) (*http.Response, error) {
	u := c.APIURL.ResolveReference(&url.URL{Path: path})
	return c.requestHealthURL(u.String())
}

func (c *microcksClient) requestHealthURL(rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(c.ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.Wrap(errors.KindUsage, err)
	}
	req.Header.Set("Accept", "application/json")
	client := *c.httpClient
	if client.Timeout == 0 || client.Timeout > 5*time.Second {
		client.Timeout = 5 * time.Second
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.Wrap(errors.KindConnection, err)
	}
	return resp, nil
}

var healthUserInfoPattern = regexp.MustCompile(`(?i)(https?://)[^/\s@]+@`)

func sanitizeHealthError(err error) string {
	if err == nil {
		return ""
	}
	return healthUserInfoPattern.ReplaceAllString(err.Error(), `${1}[redacted]@`)
}
