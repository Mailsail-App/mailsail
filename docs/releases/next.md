Changes on dev that are not released yet. Add a line with each change; at
release time this becomes docs/releases/vX.Y.Z.md and VERSION names X.Y.Z.

**Changes**

- Hosted installs: each workspace opens at its own subdomain, such as
  `acme.mailsail.app`, with its name on the sign-in page.
  `GET /tls/allowed?domain=` lets a TLS proxy get certificates on demand for
  those addresses only (docs/hosting.md, "Workspace web addresses").
