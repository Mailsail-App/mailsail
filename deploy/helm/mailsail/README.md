# Mailsail Helm chart (example)

An example of running Mailsail on Kubernetes. It is a starting point, not
a supported product: read it, and adapt it to your cluster.

```bash
helm install mailsail oci://ghcr.io/mailsail-app/charts/mailsail --version 0.0.13 \
  --set publicURL=https://mail.example.com \
  --set ingress.enabled=true --set ingress.host=mail.example.com
```

Each release publishes the chart there and the image to
`ghcr.io/mailsail-app/mailsail` (the chart's `appVersion` is its tag). From a
checkout, `helm install mailsail deploy/helm/mailsail` works the same way.

What it creates:

- The server (a Deployment). With local storage it keeps raw messages,
  attachments and files on one ReadWriteOnce volume, so it runs one
  replica; with `storage.kind=s3` you can raise `replicas`.
- A master key Secret, generated on first install and kept on upgrades and
  on uninstall. Back it up (see the install notes).
- A single PostgreSQL (StatefulSet) unless you give `database.url` or
  `database.existingSecret`. For production use a managed database or an
  operator such as CloudNativePG.
- A LoadBalancer Service for inbound mail on port 25 with
  `externalTrafficPolicy: Local`, so Mailsail sees senders' addresses (SPF
  checks need them). Many clouds block outgoing port 25; Mailsail sends
  through a relay anyway.
- An optional Ingress, and an optional daily backup CronJob
  (`backup.enabled`) that runs `mailsail backup --keep` into a volume of
  its own.

Settings are in [values.yaml](values.yaml); every other `MAILSAIL_*`
setting goes in `extraEnv` (see [docs/configuration.md](../../../docs/configuration.md)).
