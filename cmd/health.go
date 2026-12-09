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
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/microcks/microcks-cli/pkg/config"
	"github.com/microcks/microcks-cli/pkg/connectors"
	clierrors "github.com/microcks/microcks-cli/pkg/errors"
	"github.com/spf13/cobra"
)

type healthExitError struct{ code int }

func (e healthExitError) Error() string { return "" }

// NewHealthCommand adds diagnostics without requiring an OAuth refresh first.
func NewHealthCommand(opts *connectors.ClientOptions) *cobra.Command {
	var asJSON, watch bool
	var interval time.Duration
	var asyncURL string
	cmd := &cobra.Command{
		Use:   "health",
		Short: "Check the health of a Microcks server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if interval <= 0 {
				return clierrors.Wrapf(clierrors.KindUsage, "--interval must be greater than zero")
			}
			client, err := healthClient(cmd, opts)
			if err != nil {
				return err
			}
			writer := cmd.OutOrStdout()
			lastCode := 0
			print := func() (int, error) {
				report, err := client.CheckHealth(asyncURL)
				if err != nil {
					if cmd.Context().Err() != nil {
						return lastCode, nil
					}
					report.Status = "unreachable"
				}
				if err := writeHealthReport(writer, report, asJSON, watch); err != nil {
					return 1, err
				}
				if report.Status == "unreachable" {
					lastCode = 1
					return lastCode, nil
				}
				if report.Status == "degraded" {
					lastCode = 2
					return lastCode, nil
				}
				lastCode = 0
				return lastCode, nil
			}
			code, err := print()
			if err != nil || !watch {
				if err != nil {
					return err
				}
				if code != 0 {
					return healthExitError{code: code}
				}
				return nil
			}

			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-cmd.Context().Done():
					if code != 0 {
						return healthExitError{code: code}
					}
					return nil
				case <-ticker.C:
					code, err = print()
					if err != nil {
						return err
					}
				}
			}
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the health report as JSON")
	cmd.Flags().BoolVar(&watch, "watch", false, "Refresh the health report until canceled")
	cmd.Flags().DurationVar(&interval, "interval", 5*time.Second, "Time between health checks in watch mode")
	cmd.Flags().StringVar(&asyncURL, "async-minion-url", "", "Async Minion base URL for readiness checks")
	return cmd
}

func healthClient(cmd *cobra.Command, opts *connectors.ClientOptions) (connectors.MicrocksClient, error) {
	insecureTLS := opts.InsecureTLS
	server := opts.ServerAddr
	if server == "" {
		local, err := config.ReadLocalConfig(opts.ConfigPath)
		if err != nil {
			return nil, clierrors.Wrap(clierrors.KindEnvironment, err)
		}
		if local == nil {
			return nil, clierrors.Wrapf(clierrors.KindUsage, "please login to perform this operation")
		}
		name := opts.Context
		if name == "" {
			name = local.CurrentContext
		}
		ctx, err := local.ResolveContext(name)
		if err != nil {
			return nil, clierrors.Wrap(clierrors.KindNotFound, err)
		}
		server = ctx.Server.Server
		insecureTLS = insecureTLS || ctx.Server.InsecureTLS
	}
	config.InsecureTLS = insecureTLS
	config.CaCertPaths = opts.CaCertPaths
	config.Verbose = opts.Verbose
	client, err := connectors.NewMicrocksClientWithContext(cmd.Context(), server)
	if err != nil {
		return nil, err
	}
	return client, nil
}

func writeHealthReport(w io.Writer, report connectors.HealthReport, asJSON, watch bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		if !watch {
			enc.SetIndent("", "  ")
		}
		return enc.Encode(report)
	}
	if _, err := fmt.Fprintf(w, "Microcks: %s (%s)\nStatus: %s\nLatency: %d ms\n", report.ServerURL, report.Version, report.Status, report.LatencyMS); err != nil {
		return err
	}
	for name, check := range report.Checks {
		if _, err := fmt.Fprintf(w, "%s: %s%s\n", name, check.Status, detailSuffix(check.Detail)); err != nil {
			return err
		}
	}
	return nil
}

func detailSuffix(detail string) string {
	if detail == "" {
		return ""
	}
	return " (" + strings.TrimSpace(detail) + ")"
}
