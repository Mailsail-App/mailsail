# Mailsail Helm chart (example)

An example of running Mailsail on Kubernetes. It is a starting point, not
a supported product: read it, and adapt it to your cluster.

```bash
helm install mailsail deploy/helm/mailsail \
  --set image.repository=registry.example.com/mailsail --set image.tag=v1 \
  --set publicURL=https://mail.example.com \
  --set ingress.enabled=true --set ingress.host=mail.example.com
```

No image is published yet: build one with `docker build` in the repository
and push it to a registry your cluster can pull from.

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
