# Troubleshooting

Start with the logs: `docker compose logs app`. Every line is JSON; lines
belonging to one request or job share a `trace_id`, which is also returned to
clients in the `X-Trace-Id` response header.

## The app exits immediately with "invalid configuration"

The message lists each missing or invalid setting by environment variable and
YAML key. Fix them all and start again. See the
[configuration reference](configuration.md).

## "connect to database" at startup

The app could not reach PostgreSQL and exits; Compose restarts it. Check that
`MAILSAIL_DATABASE_URL` is right and the database is up
(`docker compose ps postgres`). If you changed `POSTGRES_PASSWORD` after the
first start, the database still has the old password.

## `/readyz` returns 503

The response names the failing check:

- `"database": "unavailable"`: PostgreSQL is down or unreachable.
- `"storage": "unavailable"`: the blob directory is not writable, or the S3
  bucket is missing or unreachable. With S3, verify the endpoint, credentials
  and bucket; set `MAILSAIL_STORAGE_S3_CREATE_BUCKET=true` to create a missing
  bucket at startup.

The cause is in the log under `"msg":"readiness check failed"`.

## "refusing to overwrite a master key"

`mailsail admin genkey --out` found an existing key file and left it alone,
because replacing the key would make stored secrets unreadable. Use
`--if-missing` to make this a no-op, or pick another path.

## Port 8080 is already in use

Set `MAILSAIL_PORT=<other port>` in `.env` and run `docker compose up -d`.

## Queue looks stuck

`/metrics` exposes `mailsail_queue_jobs{state=…}` (backlog is
`available + scheduled + retryable`) and
`mailsail_queue_last_heartbeat_timestamp_seconds`, which should advance about
once a minute. If it does not, check the log for queue errors and the
database connection.
