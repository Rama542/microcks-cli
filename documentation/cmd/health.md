# `microcks health`

Check the configured Microcks server and report its version, response time, database health, Keycloak discovery status, and Async Minion status.

```bash
microcks health
microcks health --json
microcks health --watch --interval 5s
microcks health --async-minion-url http://localhost:8081
```

The command uses the selected context or `--microcksURL`. It does not need an OAuth token to run the health probes.

Async Minion runs separately from Microcks. Its status is `unknown` unless async APIs are disabled or you provide its base URL with `--async-minion-url`. When supplied, the command checks `/q/health/ready`.

Keycloak status checks whether the realm's OIDC discovery document is reachable. It does not query Keycloak's management health endpoint.

The JSON output contains `serverUrl`, `status`, `latencyMs`, `version`, and a `checks` object. Reports include an `error` string when a required Microcks probe fails. Individual check status values are `healthy`, `degraded`, `disabled`, or `unknown`.

Health command exit codes:

| Code | Meaning |
| ---- | ------- |
| 0 | Microcks and reported checks are healthy |
| 1 | Microcks could not be reached or did not return a valid version response |
| 2 | Microcks responded, but a checked subsystem is degraded |

With `--watch`, the command reports immediately and then at each interval. Cancel it with Ctrl+C. It exits using the last completed health result.
