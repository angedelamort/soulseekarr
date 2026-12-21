# Remote diagnostics and access

Use a **Diagnostics only** API key to check the Synology from another machine. As long as the daemon’s HTTP server is reachable, the API reports what it can see from inside its container, including when Soulseek or Lidarr is offline. The same checks power **Settings → Check setup**.

## What a check reports

| Area | Diagnostic information |
| --- | --- |
| Service | App version, build platform, and whether local services are ready. |
| Soulseek | Sign-in state, last successful connection, listening port and listener state. Run checks to test external reachability using Soulseek's official port checker. |
| Storage and shares | Read or write access required by each configured role, available bytes, and the configured free-space reserve. Share checks include scan status, the share counts reported by Soulseek, and the last successful response to a matching peer search during the current session. |
| Transfers and imports | Active, queued, and needs-attention counts, with recent sanitized failure summaries and a suggested action when available. |
| Lidarr | Connection, completed-download visibility, and library root checks when a connection is configured. |

Results include a check time and distinguish **Passed**, **Warning**, **Failed**, **Unknown**, and **Not configured**. A finished diagnostics run can contain failed checks. Use an **Unknown** state if the daemon lacks evidence, including for a path on a remote service that cannot be checked safely.

The official [Soulseek port test](http://tools.slsknet.org/porttest.php) uses HTTP and receives the listening port. The daemon checks that the returned IP address matches the address of its Soulseek session and retains the result for that session. Share publication compares the server's file and folder statistics with the indexed counts. Share discoverability passes when a matching search response is sent to another user. An actual completed upload requires a separate transfer.

## API

Create a key under **Settings → Access → API keys** and send it as `Authorization: Bearer <key>`. Use HTTPS for remote requests. A diagnostics key can retrieve the current snapshot and start fresh checks. Imports, queue changes, partial-file cleanup, key management, and settings changes require operator access or a key with the corresponding permission. [OWASP REST security guidance](https://cheatsheetseries.owasp.org/cheatsheets/REST_Security_Cheat_Sheet.html)

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/api/v1/diagnostics` | Read the latest snapshot, with check timestamps. |
| POST | `/api/v1/diagnostics/checks` | Start fresh checks and return `202` with a check-run ID. |
| GET | `/api/v1/diagnostics/checks/{id}` | Get the run state and results. |

```bash
curl --fail-with-body \
  -H "Authorization: Bearer $SOULSEEKARR_DIAGNOSTICS_KEY" \
  https://soulseekarr.example.net/api/v1/diagnostics
```

Use bounded checks with deadlines, reuse an in-flight check run, and keep a small, expiring result history. Probe configured destinations only. Check folder access without modifying media and return sanitized summaries with request IDs for correlation. Exclude secrets, raw logs, and arbitrary network or filesystem targets from the API. The [OpenAPI proposal](../api/diagnostics.openapi.yaml) defines the response fields and authentication.

## Browser sign-in

**Settings → Access → Require sign-in** controls whether the web app prompts for a username and password before opening Search. Sign-in is enabled by default. When disabled, the browser opens Search directly and uses a same-origin session. Anyone who can reach the web UI in that mode can operate it, so keep that entry point on the intended trusted network. The diagnostics key works independently in either mode. For a diagnostics-only remote deployment, expose the diagnostics routes over private HTTPS access and keep browser routes on the local network.

Set `SOULSEEKARR_ADMIN_USERNAME` and `SOULSEEKARR_ADMIN_PASSWORD`, or `admin_username` and `admin_password` under `http` in the YAML configuration, to initialize browser sign-in. Soulseekarr stores the access policy and Argon2id password hash in SQLite. Changing the sign-in policy or password invalidates browser sessions. Cookie-authenticated writes require CSRF protection in both modes. Soulseekarr shows each newly created API key once, stores its digest, and lets the operator revoke it independently of browser sign-in. [OWASP password storage guidance](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) · [OWASP CSRF guidance](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html)

## Acceptance checks

- Run diagnostics from another machine with a diagnostics key while Soulseek or Lidarr is unavailable. Confirm that the response identifies the failed check, its time, and the next action.
- Confirm status works in both browser sign-in modes. A request without a key or valid browser session receives `401`. A diagnostics key used for a transfer or settings change receives `403`.
- Verify that low disk space, a read-only download mount, and an unavailable Lidarr path are distinguishable. Check that responses and logs omit credentials.
- Disable browser sign-in and confirm Search opens directly. Re-enable it and confirm earlier browser sessions must sign in again while existing API keys keep their assigned permissions.
- Revoke one diagnostics key and confirm requests with that key fail while other configured keys still work.
