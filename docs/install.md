# Installing atlas

How to get the `atlas` binary onto a machine and keep it running. This is the
operator's guide — for setting up a *development* checkout see
[`DEVELOPMENT.md`](../DEVELOPMENT.md), and for containers see
[`deploy/`](../deploy/).

| I want to… | Go to |
|------------|-------|
| Run the binary on a Linux server | [Linux, step by step](#linux-step-by-step) |
| Run it on Windows Server | [Windows Server](#windows-server) |
| Run it on macOS | [macOS](#macos) |
| Try it out for five minutes | [Quick try](#quick-try) |
| Run it in Docker or Kubernetes | [`deploy/README.md`](../deploy/README.md) |
| Look up a flag or environment variable | [Configuration reference](#configuration-reference) |
| Build it myself | [Building from source](#building-from-source) |

> 🚧 Atlas is a **developer preview (`0.x`)**. The on-disk format is not stable
> between releases yet — treat an upgrade as a migration, keep backups, and do
> not put irreplaceable data in it. See [`CHANGELOG.md`](../CHANGELOG.md).

## What you need

Almost nothing, and that is deliberate. Atlas is one self-contained binary
([ADR-0011](adr/0011-single-binary-distribution-and-web-ui.md)): the engine, the
HTTP API, and the whole web UI are compiled into it.

- **No database.** Atlas embeds its own write-ahead log and state store.
- **No message broker, no external services.**
- **No runtime dependencies.** The builds are `CGO_ENABLED=0`, statically linked.
- **One CPU core and a few hundred MB of RAM** are enough to start; the engine is
  a single-writer design, so it wants fast local disk more than many cores.

Optional extras, each off unless you ask for it:

| If you want | You also need |
|-------------|---------------|
| Script tasks in Python / JavaScript / PowerShell | `python3` / `node` / `pwsh` on `PATH` |
| The event log mirrored for search and reporting | An OpenSearch cluster ([ADR-0114](adr/0114-opensearch-event-exporter.md)) |
| DMN models served centrally instead of from disk | A temis endpoint (`ATLAS_DMN_RESOLVER_URL`) |

A missing script interpreter does not stop the server from booting — it logs a
warning and the tasks in that language park until you install it.

## Two rules to read before anything else

**One process per data directory.** Atlas is a single-writer engine: exactly one
`atlas serve` may own a data directory at a time. Two processes pointed at the
same directory will corrupt it. This is also why the Helm chart is a one-replica
StatefulSet and must never become a Deployment.

**Nothing should reach atlas in the clear.** The binary can terminate TLS itself —
`--tls-cert` and `--tls-key` make `--addr` a TLS 1.3 listener — but it does not by
default, and a TLS-terminating reverse proxy is still the other good answer. Pick
one before anyone outside the host can reach it. TLS is not authorization either
way: `/healthz` and `/readyz` answer whoever can reach the port. See
[TLS: in the binary, or in front of it](#8-tls-in-the-binary-or-in-front-of-it).

## Quick try

If you only want to see it run, and will throw the directory away afterwards:

```bash
curl -fsSLO https://github.com/pblumer/atlas/releases/download/v0.33.0/atlas_0.33.0_linux_amd64.tar.gz
tar -xzf atlas_0.33.0_linux_amd64.tar.gz
./atlas_0.33.0_linux_amd64/atlas serve
```

Then open <http://127.0.0.1:8080/>. Authentication is off, so there is no login —
which is exactly why this is a "try it" recipe and not an install. For anything
that outlives the afternoon, follow the steps below.

The URL names the version rather than using `/releases/latest/`: while atlas is
pre-1.0 every release is published as a **prerelease**, and GitHub's "latest"
never points at one — so a `/latest/` link would 404. Bump the version here when
you cut a release, as in the steps below.

## Linux, step by step

### 1. Download the release and check it

Releases are at <https://github.com/pblumer/atlas/releases>. Each one carries a
`SHA256SUMS` asset covering every archive; verify against it rather than trusting
the transfer. Substitute the version and architecture you want — `linux_amd64`,
`linux_arm64`, or `linux_arm` (ARMv6, for a 32-bit Raspberry Pi OS).

```bash
VERSION=0.33.0
ARCH=linux_amd64
BASE=https://github.com/pblumer/atlas/releases/download/v${VERSION}

curl -fsSLO ${BASE}/atlas_${VERSION}_${ARCH}.tar.gz
curl -fsSLO ${BASE}/SHA256SUMS
sha256sum --check --ignore-missing SHA256SUMS
```

`sha256sum` must print `atlas_0.33.0_linux_amd64.tar.gz: OK`. If it prints
anything else, stop — do not unpack the archive.

### 2. Put the binary on the system

```bash
tar -xzf atlas_${VERSION}_${ARCH}.tar.gz
sudo install -m 0755 atlas_${VERSION}_${ARCH}/atlas /usr/local/bin/atlas
atlas version
```

The archive also contains `LICENSE`, `README.md`, and `CHANGELOG.md`. `atlas
version` prints the release plus the git commit it was built from, and that same
string is what the UI and `GET /api/v1/info` report — handy when you are asked
"which build is that box running?".

### 3. Create a service user and a data directory

Atlas needs no privileges beyond its own data directory, so do not run it as
root.

```bash
sudo useradd --system --home-dir /var/lib/atlas --shell /usr/sbin/nologin atlas
sudo mkdir -p /var/lib/atlas
sudo chown atlas:atlas /var/lib/atlas
sudo chmod 0750 /var/lib/atlas
```

Put this directory on local disk, not on NFS or a network share. Every commit
ends in an `fsync`, and the durability guarantee is only as good as that call.

### 4. Start it once by hand

Before wiring up a service, confirm it comes up:

```bash
sudo -u atlas atlas serve --addr 127.0.0.1:8080 --data-dir /var/lib/atlas
```

You should see it open the data directory and then:

```
time=2026-01-31T09:14:02.117Z level=INFO msg="listening; recovery is complete and this instance is ready" event=server.listening addr=127.0.0.1:8080 ui=http://127.0.0.1:8080/ mcp=http://127.0.0.1:8080/mcp
```

Check it from another shell, then stop it with `Ctrl-C`:

```bash
curl -fsS http://127.0.0.1:8080/healthz
```

Binding to `127.0.0.1` on the first run is on purpose. A login is required by
default, so the first start also seeds an administrator and logs a generated
password once (step 6) — binding to loopback means that window is not reachable
from anywhere else while you collect it.

### 5. Run it as a systemd service

Write `/etc/systemd/system/atlas.service`:

```ini
[Unit]
Description=Atlas BPMN workflow engine
Documentation=https://github.com/pblumer/atlas
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=atlas
Group=atlas
ExecStart=/usr/local/bin/atlas serve --addr 127.0.0.1:8080 --data-dir /var/lib/atlas --auth
Restart=on-failure
RestartSec=5s

# Atlas shuts down cleanly on SIGTERM; give it a little longer than its own
# --shutdown-timeout (10s by default) so in-flight requests finish first.
KillSignal=SIGTERM
TimeoutStopSec=30s

# Credentials, read from a root-owned file rather than the unit, so they stay out
# of `systemctl show` and the journal.
EnvironmentFile=-/etc/atlas/atlas.env

# It only ever needs its own data directory.
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/atlas

[Install]
WantedBy=multi-user.target
```

Then:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now atlas
sudo systemctl status atlas
journalctl -u atlas -f
```

> If you enable script tasks, `ProtectSystem=strict` and `PrivateTmp=true` also
> apply to the interpreters atlas spawns. Loosen them only as far as your scripts
> actually need.
>
> For scripts that need neither local files nor network services, add
> `--script-sandbox=strict`. The per-execution boundary is narrower than the
> systemd unit: only the installed runtime and private scratch remain readable,
> and new sockets are denied. It requires Linux Landlock ABI 3 or newer and fails
> startup if the kernel cannot enforce it.

### 6. The administrator account

Authentication is **on by default**; the unit above passes `--auth` explicitly so
the file says what it relies on. On the **first** start with an empty user store,
atlas seeds one administrator:

```bash
sudo mkdir -p /etc/atlas
sudo tee /etc/atlas/atlas.env >/dev/null <<'EOF'
ATLAS_ADMIN_USERNAME=admin
ATLAS_ADMIN_PASSWORD=change-me-to-something-long
EOF
sudo chmod 0600 /etc/atlas/atlas.env
sudo systemctl restart atlas
```

If you leave `ATLAS_ADMIN_PASSWORD` unset, atlas generates a password and logs it
**once** at startup — read it out of `journalctl -u atlas` and change it. Either
way, remove the password from `atlas.env` after the first successful login; it is
only consulted while the user store is empty.

Locked out later? Recovery runs against the data directory, with or without the
server running:

```bash
sudo -u atlas atlas reset-password --data-dir /var/lib/atlas admin
# or, to create an admin that does not exist yet:
sudo -u atlas atlas reset-password --data-dir /var/lib/atlas --create-admin patrick
# or to supply the password instead of having one generated:
printf '%s' 'a-strong-password' | sudo -u atlas atlas reset-password \
  --data-dir /var/lib/atlas --password-stdin admin
```

### Roles: who may do what

Being signed in is one question; what that account may do is another. Every
endpoint names the role it needs, and the server checks it before the request
reaches anything — for a browser session, an API token, a deploy token, an OAuth
grant and every MCP tool call alike.

| Role | May |
|---|---|
| `admin` | everything, including accounts, credentials, secrets, settings, backup and restore |
| `modeler` | author drafts, forms and decisions — and **deploy** them |
| `operator` | start, cancel, terminate and repair instances; read runtime data |
| `user` | work on tasks and read what they are given |
| `productmanager` | maintain the shop's catalogues and products, and publish releases — without deploying |
| `feedreader` | read the event feed (`GET /api/v1/events`) and nothing else — what a CMDB's or a billing system's `events` token carries, narrowed to some catalogues if its reach names them |

An account carries **several** roles, not one: they are a list, not a ladder, so a
modeller who also starts test instances holds `modeler` *and* `operator`. An
administrator reaches everything.

A few runtime operations stay with `admin` because they were admin-only before and
this release takes nothing away from anybody: rewriting a running instance's
variables, migrating instances onto another version, and reading a worker's job
history.

Grant them in the Console under **Organization → Users**, where each role is listed
with what it lets the person do. The navigation then offers only the apps and
screens that person can actually use.

Two things to know when you upgrade an installation that predates this:

- **Every existing account keeps what it could do** — `modeler`, `operator` and
  `user`, so everything except administration. Nothing stops working, and nothing is
  narrower than it was until you narrow it. The startup log says how many accounts
  were carried over (`event=auth.roles_upgraded`).
- **What you narrow, stays narrow.** The carry-over runs once per account, so an
  account you set back to `user` is still `user` after the next restart.

New accounts get `user`; `productmanager` and `feedreader` are never carried over by
the upgrade, only granted. An API token carries the roles of the account that minted
it and is **never** an administrator, whoever mints it — except an `events` token,
which carries `feedreader` and nothing else. With `--auth=false` there is
no account and none of this is enforced.

### Single sign-on with an identity provider

Optional, and off unless you configure it. With no provider set, atlas
authenticates people exactly as it did before — a local password, no outbound
connection, no dependency on anybody else being up.

Point it at an OpenID Connect provider (Entra ID, Keycloak, Google, Auth0, any
compliant one) with three settings:

```bash
sudo tee -a /etc/atlas/atlas.env >/dev/null <<'EOF'
ATLAS_OIDC_ISSUER=https://login.example.com/realms/atlas
ATLAS_OIDC_CLIENT_ID=atlas
ATLAS_OIDC_CLIENT_SECRET=the-secret-the-provider-issued
ATLAS_EXTERNAL_URL=https://atlas.example.com
EOF
sudo systemctl restart atlas
```

`ATLAS_EXTERNAL_URL` matters here: the redirect URI is built from it, so it has to
be the origin people actually reach. Register **`<external-url>/auth/oidc/callback`**
as the redirect URI at your provider — that exact string, or the provider will
refuse the login.

Two more settings if you need them: `ATLAS_OIDC_SCOPES` (default
`openid profile email`) and `ATLAS_OIDC_NAME`, which is what the button on the
login screen says. The client secret may be omitted for a provider that registered
atlas as a public client; the flow uses PKCE either way.

What to expect once it is on:

- The login screen gains a **Sign in with …** button and keeps the password form.
- A first sign-in **creates an account** — source `oidc`, linked to the provider's
  subject — with the `user` role and nothing else. Grant more under
  **Organization → Users**, as for any account.
- The link is the provider's subject, not the email address. A person whose name
  or address changes at the provider keeps their account; a matching local account
  is *not* adopted, so somebody with both has two records until you remove one.
- Sign-in is refused, with the reason in the server log and not on screen, when the
  token is for another audience, has expired, carries the wrong nonce, or is signed
  by a key the provider does not publish.

**Keep one local administrator.** A provider that is unreachable — an expired
certificate, a moved discovery document, a closed network path — takes federated
sign-in with it. The local password remains the way back in, and atlas refuses to
leave an instance without an enabled administrator.

#### Letting the provider's groups decide roles

Optional, and off until you turn it on. Under **Organization → Single sign-on** you
name one claim in the provider's token and a list of exact values it may carry, and
each value names the atlas roles it grants and the groups it puts a person in. From
that moment, onboarding and offboarding are a group membership somebody already
maintains: the role and the shared projects arrive at the next sign-in, and go away
at the sign-in after the membership does.

The claim is whatever your provider emits — `groups` for many, `roles`, or a dotted
path like `realm_access.roles` for Keycloak. Values are compared exactly; atlas does
not interpret them, so a group name, an object id and a role name all work as long
as the token carries that string.

Four things worth knowing before switching it on:

- **Roles become the provider's to decide.** While the mapping is on, a role granted
  by hand under **Organization → Users** is replaced at that person's next sign-in.
  If you want to grant roles here, leave the mapping off.
- **Group membership follows only for the groups your rules name.** A group no rule
  mentions is left alone, so a membership you added by hand there survives.
- **Nothing is granted by absence.** Somebody the provider says nothing about
  matches no rule and gets `user` — which everybody who can sign in holds, mapping
  or not.
- **A rule that cannot work is refused when you save it**, not silently ignored at
  every login: a role atlas does not enforce, or a group that no longer exists.

The mapping cannot lock you out of the local administrator account, which is not
federated. If a mapping does leave the instance without a federated administrator,
sign in locally — or reset that password on the host with
`atlas reset-password --data-dir <dir> <username>` — and fix the rules.

### 7. Back up the vault key

With the vault enabled (the default), the first start generates a master key at
`<data-dir>/vault.key` and encrypts every stored worker secret with it. **A
data directory without its key is not recoverable** — the secrets in it cannot be
read back.

Two ways to handle it, pick one:

- **Back up `vault.key` separately** from the data directory, so a stolen backup
  of one is not enough to read the other.
- **Supply the key yourself** via `ATLAS_VAULT_KEY` (32 bytes as 64 hex chars or
  base64) or `ATLAS_VAULT_KEY_FILE`. An operator-provided key is never written to
  disk, which is the stronger posture — see
  [ADR-0070](adr/0070-vault-on-by-default-with-generated-key.md).

A generated key is readable by the account `atlas serve` runs as and nobody else. On
Windows that is an access list rather than a file mode, and releases up to and
including 0.7.0 did not set one: a key they generated kept the rights of the data
directory, which can include every local user. Restrict it once, as that account or
an administrator, before relying on it:

```powershell
icacls <data-dir>\vault.key /inheritance:r /grant:r "<account>:F"
```

### 8. TLS: in the binary, or in front of it

Two answers, and the one you want depends on what else is on the host.

**In the binary.** Give `atlas serve` a certificate and it terminates TLS itself
([ADR-0191](adr/0191-built-in-tls-listener.md)):

```bash
atlas serve --data-dir /var/lib/atlas/data \
  --tls-cert /etc/atlas/tls.crt --tls-key /etc/atlas/tls.key
```

- **Both files or neither.** Naming one without the other stops the server rather
  than falling back to plaintext on the port you believed you had just secured.
- **TLS 1.3 only.** The suites are fixed by the protocol, so there is no cipher
  list to configure, nothing to weaken, and no `--tls-min-version`. A client that
  cannot negotiate 1.3 is refused rather than quietly downgraded — worth knowing if
  TLS-inspecting middleboxes or Windows PowerShell 5.1 on unpatched hosts are in
  the picture.
- **A renewal needs no restart.** Both files are re-read when either changes on
  disk, so `certbot renew` (or your cert-manager) is enough on its own. A renewal
  caught half-written keeps the previous certificate in service and logs
  `server.tls_reload_failed`; that is a warning to act on, not an outage.
- **Several names, several certificates.** Where the server is reached under names
  that are certified apart — the Console's name and the hosted apps' origin, an
  internal name and a public one — list the certificates separated by commas, and
  their keys in the same order:
  `--tls-cert atlas.crt,apps.crt --tls-key atlas.key,apps.key`. atlas presents each
  client the certificate made for the name it asks for (SNI); the first pair answers
  every other name and clients that ask by address. Lists of different lengths stop
  the server
  ([the record](adr/0562-tls-certificates-by-name.md)).
- **`--external-url` is usually unnecessary here.** Atlas derives its public origin
  from the request, and a client that reached it over TLS is told `https://`. Set it
  where clients arrive by an address the certificate does not name.
- The certificate and key are read as the user `atlas serve` runs as. Keep them
  `0600` and owned by that user; a key readable by everyone is the one file here
  worth being strict about.

Two more settings do what a proxy would otherwise do beside TLS, and both are off
unless you set them ([the record](adr/0560-https-redirect-and-hsts.md)):

- **`--redirect-addr :80`** answers plain HTTP on a second address by redirecting GET
  and HEAD to `https://` on the host the request names; every other method is
  refused, and nothing of the server is served there. The redirect names port 443
  unless `--external-url` is an `https` origin with another port. It needs
  `--tls-cert`.
- **`--hsts-max-age SECONDS`** sends `Strict-Transport-Security: max-age=…` with every
  answer to a request that arrived over HTTPS, so a browser that visited once asks
  over HTTPS by itself for that long. Read this before setting it: the policy binds
  the **whole host name on every port** in each browser. Another service under the
  same name that answers plain HTTP stops working there, and taking TLS away later
  locks people out until the time has passed. Start with `300`, raise it once
  everything works (`31536000` is a year), and set `0` before taking TLS away, which
  tells browsers to forget it. It is never sent with `includeSubDomains` or `preload`.

Three headers need no setting, because they bind nothing but atlas's own answers. Every
answer carries `X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, and
`Content-Security-Policy: frame-ancestors 'self'` with `X-Frame-Options: SAMEORIGIN`, so
a page of another site cannot show the Console in a frame. The one thing meant to be
framed elsewhere stays frameable: a public start form under `/public/forms/`
([embedding](adr/0186-embed-public-forms-cross-origin.md)). A proxy in front may set
stricter values of its own; it should not remove these.

One rule goes with them ([the record](adr/0563-cross-origin-protection.md)): a
browser's request that changes something is accepted only from atlas's own origin. A
browser says where a request comes from (`Sec-Fetch-Site`, `Origin`), and anything but
`GET`, `HEAD` and `OPTIONS` from another origin is answered `403` and logged as
`auth.cross_origin_refused`. Clients that are not browsers send neither header and are
not affected; the public forms and the OAuth client endpoints are exempt. The one way
to meet this by accident is a proxy that does not pass `Host` on, in front of a Console
used over plain HTTP or from an old browser: pass `Host` on, as the example below does,
or set `--external-url`, whose origin is always accepted as atlas's own.

Where TLS is on, the server also opens a second listener on `127.0.0.1` with an
ephemeral port, in plaintext, for its own child processes — the MCP adapter's
loopback calls and any worker this server supervises. It is not reachable from
another host and needs no configuration; it exists because a certificate issued
for `atlas.example.com` carries no name for `127.0.0.1`, and the alternative
would be a switch to skip verification, which atlas deliberately does not have.

**In front of it.** The other answer, and still a good one where a proxy is on the
host anyway — it does certificates for everything else you run, and it is where
path rules belong. Atlas then serves plain HTTP and the proxy terminates TLS. An
nginx sketch:

```nginx
server {
    listen 443 ssl;
    server_name atlas.example.com;

    ssl_certificate     /etc/letsencrypt/live/atlas.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/atlas.example.com/privkey.pem;

    location / {
        proxy_pass         http://127.0.0.1:8080;
        proxy_set_header   Host              $host;
        proxy_set_header   X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;

        # Long-poll and streaming endpoints (collaboration, logs) outlive the
        # default 60s read timeout.
        proxy_read_timeout 300s;
        proxy_buffering    off;
    }
}
```

Keep the `X-Forwarded-Proto` line whatever proxy you use. Behind a proxy atlas sees
plain HTTP, and that header is the only thing telling it the browser came over HTTPS:
with it the session cookie and the single sign-on cookies carry `Secure`, and a
browser never sends them over `http://`; without it they do not carry the attribute.
`Strict-Transport-Security` is the proxy's to set here; atlas sends it only where you ask it to, with `--hsts-max-age`, and then also for a request a proxy marks as HTTPS — so set it in one of the two places, not both.

`/mcp` — the endpoint an AI agent drives the server through — is gated by
`--auth` like the rest of the API
([ADR-0196](adr/0196-authenticated-mcp-transport.md)).
A request that carries no credential is answered with `401`, and a tool call acts
as whoever made it, with exactly their permissions. It used to be open at the
transport level whatever `--auth` said, so a proxy rule was the only thing in
front of it; if you are upgrading, that rule is now belt and braces rather than
the protection itself.

If you do not want an agent surface at all, block it at the proxy:

```nginx
location /mcp { deny all; }
```

#### The client's address behind a proxy

Behind a proxy or load balancer every connection comes from the proxy, and by default
that is the address atlas records: the login throttle charges everybody to the proxy's
one bucket, and every audit line's `client_ip` names the proxy. Name the proxy with
`--trusted-proxies` (or `ATLAS_TRUSTED_PROXIES`) and atlas takes the client's address
from it instead — but only from it
([ADR-0448](adr/0448-trusted-proxies.md)):

```bash
atlas serve ... --trusted-proxies 10.179.2.139
```

How the proxy says who the client is depends on what it is:

- **A proxy that speaks HTTP** — the nginx sketch above, HAProxy in `mode http`,
  Traefik, a cloud application load balancer — appends the client to
  `X-Forwarded-For`. Atlas reads that header right to left and stops at the first
  address that is not a listed proxy, so whatever a client wrote into the header
  itself is never read.
- **A load balancer that forwards TCP** and leaves TLS to atlas (`--tls-cert`) cannot
  add a header to a stream it does not decrypt. Have it send the PROXY protocol
  instead — v1 or v2, atlas detects which. In HAProxy:

  ```
  backend atlas
      mode tcp
      server atlas1 10.179.2.20:8443 send-proxy-v2 check
  ```

A connection from a listed proxy that sends neither is served as before, with the
proxy as the client. A connection from any other address is never read for either: a
PROXY header from it is just the first bytes of a TLS stream, and the handshake
refuses it. Audit lines from a request a proxy vouched for carry the proxy as `via`
beside `client_ip`, so a request that came round the balancer — no `via` — stands
out. Only the public listener reads proxies; the plaintext loopback listener for this
server's own children never does.

**Point the balancer's health check at `/readyz`, over HTTPS.** A TCP check — connect,
close — tells the balancer the port is open, not that this instance can serve:
`/readyz` answers whether it can, unauthenticated, for exactly this caller. A TCP
check against the TLS port also produces a `server.tls_handshake_aborted` line per
interval; it is written at DEBUG, so it is not in the log unless you ask for
`--log-level=debug`. The checker must speak TLS 1.3.

**What TLS does not cover, whichever way you terminate it.** Encryption is not
authorization. `/healthz` and `/readyz` are unauthenticated by design, because a
kubelet has no credential to offer, and turning the built-in listener on does not
change that: on a port that is reachable beyond the host, keep a proxy in front of
them if their answers are not for everyone. `/metrics` is not among them any more —
since [ADR-0198](adr/0198-metrics-behind-the-boundary.md) it is gated by `--auth`
like the API, and a scraper presents a token scoped `metrics` (see
[Credentials for machines](#credentials-for-machines)).

**Publishing to another atlas whose CA is your own.** A deployment target must be
`https://` ([ADR-0129](adr/0129-remote-deployment-targets.md)), and the certificate
on the receiving server is usually issued by an internal CA that the sending host
has never heard of. Point `--tls-ca` at that CA's PEM bundle on the *sending*
server, and at the same bundle on any `atlas worker --server https://…` running on
another host or `atlas mcp --server https://…` an agent drives it through:

```bash
atlas serve --tls-ca /etc/atlas/internal-ca.pem …
atlas worker --server https://atlas.example.com --tls-ca /etc/atlas/internal-ca.pem …
atlas mcp --server https://atlas.example.com --tls-ca /etc/atlas/internal-ca.pem
```

It is added to the host's roots rather than replacing them, and it reaches only
those two conversations — a Worker Type calling a third party keeps the host's
trust store, because that endpoint is somebody else's. There is no switch to skip
verification anywhere in atlas, and there will not be one: it would be the first
thing reached for when a certificate is wrong, which is exactly when it must not
be available.

### Who may configure a worker

A **worker** — one configured target of a Worker Type, which the Console used to call
a connector ([ADR-0203](adr/0203-worker-execution-model.md)) — has an **owner**:
whoever created it. They, whoever they share it with, and administrators can see its
endpoint and credential reference, change it, delete it, or give it an inbound
subscription ([ADR-0205](adr/0205-connector-ownership-and-event-delivery.md)).
Everybody else still sees that it exists — its name, Worker Type and whether it is
usable — because that is what the modeler needs to author a task against it.

Sharing is in **Console → Workers**, beside each worker: add a person or a whole
group as *may see it* or *may change it*, and withdraw either at any time. Ownership
can be handed on, which is how a worker survives the person who made it — an
ownerless worker is administrators-only.

**Its events reach only the processes you allow.** An inbound subscription claims
the message name it publishes under: a process deployed by somebody who cannot
reach the worker will not be delivered those events, and pointing a worker at a name
somebody else's process already listens for is refused rather than silently
forwarding your post to them. Both refusals name the message, never the other
party. If a deploy or a subscription is refused this way, rename the message in
your model — or ask whoever owns the worker to share it with you.

One thing this does **not** do: it does not reach the runtime. A deployed process
resolves its worker by name whoever started it, and while a message correlates the
engine still matches on name and key alone. This is a gate at the two points where a
model and a worker meet, not isolation inside the engine.

**Upgrading:** workers stored before this carry no owner and become
administrators-only until one is assigned. An administrator can hand each to its
real owner from the same page. Processes deployed before this carry no deployer
either, so they keep any message name they already listen for until they are
redeployed — deploy them again to bring them under the claim.

### What a script can reach with `--script-sandbox=off`

`off` is the default, for upgrade compatibility
([ADR-0303](adr/0303-script-sandbox-isolation.md)). It is worth knowing what it means
before a model author writes the first script task, because it comes down to one
sentence: **a script runs under the operating-system account of the atlas process
that starts it, so it can read every file that process can read.** In the container
image that is uid 65532, which owns `/data`.

What that reaches, with `off`:

- **The data directory.** The log, the state store, the user and API-token stores, the
  OAuth grants and the settings — readable, and writable, past every check the API
  makes.
- **The vault key, and so every stored credential.** A key atlas generated lives in
  the data directory beside the ciphertext it protects; one you mount with
  `ATLAS_VAULT_KEY_FILE` has to be readable by the same account. Either way a script
  can read the key and the vault, and with both, decrypt every Worker's credentials.
  The same holds for the TLS private key (`--tls-key`), a file the server must read.
- **The environment of atlas processes under the same account.** A script does not
  inherit its worker's environment — the interpreter starts from a short allowlist
  with no atlas credential in it — but it can read `/proc/<pid>/environ` of the
  server or worker process that started it. That holds `ATLAS_VAULT_KEY` and
  `ATLAS_OIDC_CLIENT_SECRET` when they are given that way, and in a supervised worker
  `ATLAS_TOKEN`, which is always set there: the token you configured, or else the
  server's own credential, which is limited to the routes a worker uses (scope
  `worker`). A secret passed as a flag instead, such as `--oidc-client-secret`, is in
  `/proc/<pid>/cmdline`. Whether a host's `kernel.yama.ptrace_scope` closes these
  paths has not been verified; do not count on it.
- **The network.** Unrestricted. In Kubernetes the containers of a pod share one
  network namespace, so the atlas API is reachable over loopback.

What it does not hand over directly: passwords are stored as bcrypt hashes and API
tokens as SHA-256 hashes, and each run is bounded — in wall-clock time (30 seconds by
default, `--script-timeout`), in output (8 MB of stdout by default, the `Payload`
budget), and in what it leaves behind: at the limit it ends with everything it
started, its process group on Linux and macOS, its Job Object on Windows.

So treat **whoever may deploy a script task as somebody who holds the data directory
and the vault key**. Three ways to narrow that:

| Setting | What a script reaches |
|---|---|
| `--script-sandbox=off` (default) | Everything above |
| `--script-sandbox=strict` (Linux, Landlock ABI 3+) | The installed runtime and private per-run scratch; no `/data`, no other files, no new sockets |
| An external worker under its own account | Whatever that account can reach — run it on another host or as another user, without the vault key or the data directory |

`strict` is the narrowest, and refuses to start where the kernel cannot enforce it,
or where an enabled interpreter cannot run inside it. Scripts that need a mounted
file or a network service do not run under it; give those an external worker with
its own account instead of loosening the server.

### Connecting a hosted AI connector

> **A different "connector".** This section is about an *MCP client* — claude.ai's
> custom connectors and their equivalents — not about atlas workers. The atlas
> concept that used to carry this name is a **worker** (above).

A connector that runs on somebody else's infrastructure — claude.ai's, for
instance — has nowhere for you to paste a token. Those connect over OAuth
([ADR-0200](adr/0200-mcp-oauth-resource-server.md)): you register the application
once, and each person who uses it approves it in their own browser and gets a
token that carries *them*.

One thing has to be right first: set `--external-url` to the address people reach
atlas at. Behind a TLS proxy atlas cannot work it out, and every URL it publishes
would name `http://`, which no hosted connector can use.

Then do it in the Console: **Console → AI access → Connect an assistant**. Pick the
application, press Create, and the page hands you the three values the connector's
own dialog is asking for — MCP server URL, client id, and a **secret shown exactly
once** — each with a copy button. (It also checks the published address for you and
says so if it is not one a connector could reach.) The same page lists what is
registered and every approval given, and is where an approval is withdrawn.

For scripting, the endpoint behind that form is
`POST /api/v1/oauth-clients` with `{"name": …, "redirectUris": [ … ]}`; only the
fingerprint of the secret is stored, so a lost one is reissued rather than looked
up. The redirect URI must match what the connector uses, character for character:
it is where the authorization code is sent, so it is matched whole and never by
prefix.

What each person then gets is confined to what they approved. A connector set up
against `/mcp` drives the MCP tools and is refused at `/api/v1`; an application that
asks for the resource `<origin>/tasks` — a wiki that shows each person's tasks and
completes them with their forms — reaches only `GET /api/v1/auth/me`, that person's
tasks, taking them on, giving them back and completing them, the form a task names
and the values it opens with, all as that person; the token expires in two hours and
renews itself silently. Anyone can see their own approvals at
`GET /api/v1/oauth-grants` and withdraw one with `DELETE`; an administrator sees
and can withdraw everyone's, and deleting the client withdraws all of them at
once — all of it on the same **AI access** page, for people who do not use the API.
Disabling an account revokes its approvals with it. The application can give its own
approval back too: `POST /oauth/revoke` ([RFC 7009](https://www.rfc-editor.org/rfc/rfc7009.html),
advertised as `revocation_endpoint`) takes either of its tokens with the client's id and
secret, and ends the whole grant — which is what a connected system should call when its
user disconnects.

Somebody who signs in only through your identity provider (see
[Single sign-on](#single-sign-on-with-an-identity-provider)) is offered it on the consent
page as on the Console's sign-in, and comes back to the same request to approve it.

Registering a client is not the same as being able to use it: an application may
*ask*, and only a person can say yes.

#### Connecting another system

A system such as a wiki that shows atlas's processes and mirrors people's tasks does not
need a client entered here, nor API tokens copied into its environment: an administrator
starts the connection in that system and approves it on atlas's consent screen, choosing
what it may read — `diagrams`, `tasklist`, `events`, each optionally narrowed to projects
— and whether its people may connect without a consent screen of their own
([ADR-0512](adr/0512-connected-systems.md)). The system names itself by the URL of a
document it publishes and signs its token requests with a key from it, so no secret
exists to copy. **Console → Administration → Connected systems** lists the connected
systems and disconnects them; each person sees theirs under **Connected accounts**.

atlas reads that document from public addresses only. A system inside the same network
needs `--client-metadata-allow-private` (`ATLAS_CLIENT_METADATA_ALLOW_PRIVATE=on`); the
read uses no outbound proxy. What a system implements is in
[Connecting a system to atlas](integrations/connected-systems.md).

#### Letting connectors register themselves

If entering each client by hand is more ceremony than you want, `--oauth-dynamic-registration`
(or `ATLAS_OAUTH_DYNAMIC_REGISTRATION=1`) opens [RFC 7591](https://www.rfc-editor.org/rfc/rfc7591.html)
self-registration. A connector then needs nothing but the MCP URL: it registers
itself, and the person approves it as usual.

**It is off by default, and it is worth understanding what turning it on means.**
It is the only unauthenticated endpoint in atlas that writes durable state:
anyone who can reach the port may create a client record and appear on your
people's consent screens under a name they chose. What makes that liveable is
that the consent screen **says so** — a self-registered application is labelled
there, in as many words, so nobody mistakes it for one you vetted. Nothing is
reached until a person approves, and what they approve is bounded by their own
account.

The number of self-registered clients is capped; past the cap, registering evicts
the oldest one nobody approved. An approved client is never evicted, so a flood
cannot take somebody's access away — but a client that has registered and is
still waiting for its person to approve can be, and would have to register again.
The AI access page marks which clients registered themselves, and
`auth.oauth_client_self_registered` records each one as it happens.

Leave it off if your connectors are few and known; an administrator registering
them by hand is the stronger posture, and it is why that is the default.

## Windows Server

The release includes a `windows_amd64` build. Note that this is the **binary** on
Windows — Windows *containers* are not supported.

### 1. Download and verify

In an elevated PowerShell:

```powershell
$Version = '0.33.0'
$Base = "https://github.com/pblumer/atlas/releases/download/v$Version"
Invoke-WebRequest "$Base/atlas_${Version}_windows_amd64.zip" -OutFile atlas.zip
Invoke-WebRequest "$Base/SHA256SUMS" -OutFile SHA256SUMS

$expected = (Select-String -Path SHA256SUMS -Pattern "atlas_${Version}_windows_amd64.zip").Line.Split(' ')[0]
$actual   = (Get-FileHash atlas.zip -Algorithm SHA256).Hash.ToLower()
if ($expected -ne $actual) { throw "checksum mismatch - do not use this download" }

Expand-Archive atlas.zip -DestinationPath C:\Atlas
New-Item -ItemType Directory -Force -Path C:\Atlas\data | Out-Null
```

### 2. Try it in the foreground

```powershell
C:\Atlas\atlas_0.33.0_windows_amd64\atlas.exe serve --addr 127.0.0.1:8080 --data-dir C:\Atlas\data
```

### 3. Run it as a Windows service

`atlas.exe` is a plain console program — it does not implement the Windows
Service Control Manager protocol, so `sc.exe create` pointed straight at it will
register but fail to start ("did not respond in a timely fashion"). Use a service
wrapper. With [WinSW](https://github.com/winsw/winsw), place `atlas-service.xml`
next to the wrapper executable:

```xml
<service>
  <id>atlas</id>
  <name>Atlas BPMN workflow engine</name>
  <description>Durable BPMN 2.x workflow engine.</description>
  <executable>C:\Atlas\atlas_0.33.0_windows_amd64\atlas.exe</executable>
  <arguments>serve --addr 127.0.0.1:8080 --data-dir C:\Atlas\data --auth</arguments>
  <workingdirectory>C:\Atlas</workingdirectory>
  <onfailure action="restart" delay="5 sec"/>
  <log mode="roll-by-size"/>
  <stoptimeout>30 sec</stoptimeout>
</service>
```

```powershell
C:\Atlas\atlas-service.exe install
Start-Service atlas
```

[`deploy/windows/install-atlas-service.ps1`](../deploy/windows/install-atlas-service.ps1)
does all of this section in one run — WinSW, the virtual account
`NT SERVICE\atlas`, access lists, a foreground smoke test, the bootstrap
administrator, and the vault key — and run again it upgrades in place, backing
the data directory up first. `Get-Help .\install-atlas-service.ps1 -Full` lists
its parameters.

[NSSM](https://nssm.cc/) works equally well if you prefer it. Whichever you pick,
set the service to stop with `SIGTERM`-equivalent behaviour and allow ~30 seconds
so the engine finishes in-flight work.

Then, as on Linux: grant the service account write access to `C:\Atlas\data`
only, give it a certificate (`--tls-cert`/`--tls-key`, PEM files — the Windows
certificate store is not read) or put IIS in front as the TLS terminator, and set
`ATLAS_ADMIN_USERNAME` / `ATLAS_ADMIN_PASSWORD` as machine-level environment
variables before the first start with `--auth`.

**Outbound proxy.** On Windows, `atlas serve` and every worker follow the proxy settings
of the account they run as, the way PowerShell and every other .NET program do: a PAC
script, automatic detection (WPAD), or a proxy and bypass list in Internet Options — which
a group policy usually sets. A proxy variable (`HTTPS_PROXY`, `HTTP_PROXY`) set for the
service still wins, and `ATLAS_SYSTEM_PROXY=off` makes Atlas read only the variables, as it
did before. Loopback and the host's own addresses — and so the supervised workers' way
back to their server — never go through a proxy. The startup line `outbound_proxy.selected` says which source a process
follows. A proxy that demands Windows authentication (NTLM, Kerberos) is out of reach for
the Go workers either way; give the server an exception there.

**PowerShell script tasks** run through `pwsh` — that is PowerShell **Core** (7+),
not the Windows PowerShell 5.1 that ships with the OS. Install it separately if
you need them, or start with `--powershell=false`.

### 4. Upgrade a service the script installed

Run `install-atlas-service.ps1` again, in an elevated PowerShell. Where a service of
that name exists and points at the script's wrapper
(`<InstallRoot>\service\<ServiceName>-service.exe`), the script switches to update mode.
It then does these steps in this order:

1. It tries the new `atlas.exe` in the foreground with a throw-away data directory
   while the old service keeps running (skip with `-SkipSmokeTest`).
2. It stops the service.
3. It copies the data directory to `<InstallRoot>\backup\data-<yyyyMMdd-HHmmss>`, with
   `config\vault.key` if there is one (skip with `-SkipBackup`). Old backups are never
   deleted.
4. It replaces `<InstallRoot>\bin\atlas.exe`, but only if the new file differs from it.
5. It **rewrites the WinSW configuration from the parameters of this run** and starts
   the service again.

Step 5 is the trap. The script does not read the old configuration back: every start
parameter you gave at installation has to be given again. A parameter you leave out
falls back to its default. Leave out `-Addr`, `-TlsCert` and `-TlsKey` on a server
installed with TLS on `:8443`, and the service comes back on `http://127.0.0.1:8080`.
A non-local `-Addr` without its certificate stops the script before anything has been
changed. A loopback address does not. Before the upgrade, read the current start line
from the configuration and repeat it:

```powershell
Select-String -Path D:\atlas\service\atlas-service.xml -Pattern '<arguments>'
```

Then unpack the release next to the installation and point the script at the binary.
The archive holds a folder `atlas_<version>_windows_amd64`, so the binary is one level
down:

```powershell
$Version = '0.33.0'
$Base = "https://github.com/pblumer/atlas/releases/download/v$Version"
$Dir  = "D:\atlas\releases\$Version"
New-Item -ItemType Directory -Force -Path $Dir | Out-Null
Invoke-WebRequest "$Base/atlas_${Version}_windows_amd64.zip" -OutFile "$Dir\atlas.zip"
Invoke-WebRequest "$Base/SHA256SUMS" -OutFile "$Dir\SHA256SUMS"
$expected = (Select-String -Path "$Dir\SHA256SUMS" -Pattern "atlas_${Version}_windows_amd64.zip").Line.Split(' ')[0]
if ($expected -ne (Get-FileHash "$Dir\atlas.zip" -Algorithm SHA256).Hash.ToLower()) { throw "checksum mismatch - do not use this download" }
Expand-Archive "$Dir\atlas.zip" -DestinationPath $Dir

# Local only, as installed with the defaults:
.\install-atlas-service.ps1 -AtlasExe "$Dir\atlas_${Version}_windows_amd64\atlas.exe"

# TLS in the binary: the script's own copies under config\ can be named directly.
.\install-atlas-service.ps1 -AtlasExe "$Dir\atlas_${Version}_windows_amd64\atlas.exe" `
    -Addr ':8443' -TlsCert D:\atlas\config\tls.crt -TlsKey D:\atlas\config\tls.key `
    -ExternalUrl 'https://atlas.example.ch:8443'

# Behind IIS/ARR:
.\install-atlas-service.ps1 -AtlasExe "$Dir\atlas_${Version}_windows_amd64\atlas.exe" `
    -ExternalUrl 'https://atlas.example.ch'
```

If the script itself was downloaded, unblock it first
(`Unblock-File .\install-atlas-service.ps1`) or start it with
`powershell -ExecutionPolicy Bypass -File .\install-atlas-service.ps1 …`.

What each parameter does in update mode:

| Parameter | In update mode |
| --- | --- |
| `-InstallRoot`, `-ServiceName` | **Repeat** if not the defaults (`D:\atlas`, `atlas`). With another `-ServiceName` the script takes the run for a new installation. It stops there only if an `atlas.exe` is running. With another `-InstallRoot` it finds the service, sees that it points elsewhere, and stops. |
| `-DataDir` | **Repeat** if not the default. The default is `<InstallRoot>\data`, or an existing `<InstallRoot>\atlas-data` when `data` does not exist. |
| `-AtlasExe` | The new binary. **Recommended always.** |
| `-Version` | Downloads and verifies a release, but only when no `atlas.exe` is found under `-InstallRoot`. That search skips `bin`, `data`, `backup`, `service`, `logs` and `config`, and takes the newest file. After one installation a `releases\<old>\atlas.exe` is usually there, so `-Version` alone silently keeps the old binary. Use `-AtlasExe`. |
| `-Addr`, `-TlsCert`, `-TlsKey`, `-ExternalUrl`, `-AllowPlaintext` | **Repeat.** They are written into the configuration again. |
| `-ExtraArgs`, `-KeepAllInterpreters` | **Repeat** if you used them. The `--powershell`/`--python`/`--javascript=false` flags are worked out again from the machine `PATH` on every run. |
| `-OpenFirewall`, `-FirewallProfile` | Optional. Without them the existing rule stays as it is. With them it is recreated for the port in `-Addr`, which is needed when the port changes. |
| `-DefenderExclusion` | Optional. An existing exclusion stays. |
| `-AdminUsername`, `-AdminPassword` | Ignored. The script seeds an administrator only while the user store is empty. |
| `-VaultKeyMode` | Leave out. An existing `config\vault.key` is detected and kept. `File` on an installation whose key is `data\vault.key` stops the script. |
| `-WinSWPath`, `-WinSWUrl`, `-WinSWSha256` | Ignored. The wrapper under `service\` is kept. |
| `-ReadyTimeoutSec` | How long to wait for `recovery is complete` after the start (default 300 s). Raise it for a large data directory. |
| `-SkipSmokeTest`, `-SkipBackup` | Leave out. |

At the end the script prints the version now running. `Get-Content
D:\atlas\service\atlas-service.xml` shows the configuration it wrote.

**Going back.** Downgrading over newer data is not supported (see
[Upgrading](#upgrading)). The script does not keep the previous binary. It stays only
where you unpacked it, for instance `D:\atlas\releases\<old version>`. To go back:

1. Stop the service.
2. Replace the data directory with the backup from step 3. If the backup holds a
   folder `_config`, that is the copy of `config\vault.key`: put it back under
   `config\`, not into the data directory.
3. Run the script with `-AtlasExe` pointing at the old binary and `-SkipBackup`.

## macOS

`darwin_amd64` and `darwin_arm64` builds are published. Installation is the same
as Linux (download, verify against `SHA256SUMS`, `install` the binary). The
binaries are **not notarized**, so Gatekeeper will quarantine a downloaded
archive; clear it explicitly once you have verified the checksum:

```bash
xattr -d com.apple.quarantine ./atlas
```

For a background service, write a `launchd` plist under
`~/Library/LaunchAgents/` (per-user) or `/Library/LaunchDaemons/` (system-wide)
with `ProgramArguments` set to the same `serve` invocation.

## Configuration reference

Everything is optional — `atlas serve` with no arguments starts a working server.
Flags are listed with their defaults; `atlas serve -h` prints the same list.

### `atlas serve`

| Flag | Default | What it does |
|------|---------|--------------|
| `--addr` | `:8080` | HTTP listen address |
| `--data-dir` | `atlas-data` | WAL, state store, and every other durable file |
| `--auth` | `true` | Require login for the API, the UI and `/mcp`. `--auth=false` runs the server open — development and demos only; it logs a warning (`auth.disabled`) at startup. Sign-in attempts are throttled per address and per account, and every one is recorded (see [Logs](#logs)) |
| `--oauth-dynamic-registration` | `false` | Let an OAuth client register itself ([RFC 7591](https://www.rfc-editor.org/rfc/rfc7591.html)), so a hosted MCP connector can be connected with nothing but this server's URL. Off by default: it is the only unauthenticated endpoint that writes durable state, and anyone who can reach the port could then appear on your people's consent screens under a name they chose — where such a client is labelled as self-registered ([ADR-0200](adr/0200-mcp-oauth-resource-server.md)). Also `ATLAS_OAUTH_DYNAMIC_REGISTRATION=1` |
| `--client-metadata-allow-private` | `false` | Let atlas read a connected system's client ID metadata document from a private, loopback or link-local address ([ADR-0512](adr/0512-connected-systems.md)). Off by default: anyone can send an authorization request naming a URL, so with this on anyone could make atlas send a GET to a host inside its network. For a connected system that runs beside atlas in one network. Also `ATLAS_CLIENT_METADATA_ALLOW_PRIVATE=on` |
| `--external-url` | *(derived)* | Public origin this server is reachable under, e.g. `https://atlas.example.com`. **Set this behind a reverse proxy:** the scheme such a request arrives with is `http`, so every absolute URL atlas publishes — the OAuth discovery documents, the `WWW-Authenticate` challenge, the authorization and token endpoints — would name something no client can use ([ADR-0200](adr/0200-mcp-oauth-resource-server.md)). With `--tls-cert` and clients reaching the server by the name on its certificate, the derived origin is already right; set it anyway if they reach it by anything else. Also `ATLAS_EXTERNAL_URL` |
| `--tls-cert` | *(none)* | PEM certificate chain to serve `--addr` with. With `--tls-key`, this server terminates TLS 1.3 itself instead of a proxy doing it; unset, it serves plain HTTP. Both or neither — one alone refuses to start. The pair is re-read when either file changes, so a renewal needs no restart ([ADR-0191](adr/0191-built-in-tls-listener.md)). Several certificates, separated by commas, are chosen by the name a client asks for; the first answers every other name ([the record](adr/0562-tls-certificates-by-name.md)). Also `ATLAS_TLS_CERT` |
| `--tls-key` | *(none)* | PEM private key for `--tls-cert`; for several certificates, their keys separated by commas in the same order. Also `ATLAS_TLS_KEY` |
| `--redirect-addr` | *(none)* | With `--tls-cert`: address to answer plain HTTP on, e.g. `:80`, by redirecting GET and HEAD to `https://` on the host the request names. Every other method is refused and nothing of the server is served there. Names port 443 unless `--external-url` is an `https` origin with another port ([the record](adr/0560-https-redirect-and-hsts.md)). Also `ATLAS_REDIRECT_ADDR` |
| `--hsts-max-age` | *(none)* | Seconds of the `Strict-Transport-Security` policy sent with every answer to a request that arrived over HTTPS, this server's own or a proxy's. It binds the whole host name on every port in each browser until the time runs out; `0` withdraws it. Never with `includeSubDomains` or `preload` ([the record](adr/0560-https-redirect-and-hsts.md)). Also `ATLAS_HSTS_MAX_AGE` |
| `--trusted-proxies` | *(none)* | Addresses or CIDR prefixes of the load balancers in front of this server, comma-separated, e.g. `10.179.2.139` or `10.179.2.0/28`. On a connection from one of them the client's address is taken from a PROXY protocol header (v1 or v2) or from `X-Forwarded-For`; from anywhere else neither is read. A prefix covering every address is refused. See [The client's address behind a proxy](#the-clients-address-behind-a-proxy) ([ADR-0448](adr/0448-trusted-proxies.md)). Also `ATLAS_TRUSTED_PROXIES` |
| `--tls-ca` | *(none)* | PEM bundle of certificate authorities to trust **in addition to** the host's, when this server calls another atlas — publishing to a deployment target and reading its status back ([ADR-0129](adr/0129-remote-deployment-targets.md)). For an internally issued peer certificate. It also counts for the wiki this installation works with: the catalogue's content sources read with it, and a supervised wikiwikibangbang worker is handed it ([the record](adr/0561-tls-ca-reaches-the-wiki.md)). Never replaces the system roots, never skips verification, and does not touch Worker Types calling third parties. `atlas worker` and `atlas mcp` take the same flag, for their own hop to an `https://` server, and `atlas worker` for the wikis it writes to. Also `ATLAS_TLS_CA` |
| `--oidc-issuer` | *(none)* | OpenID Connect issuer URL. Setting it makes atlas a relying party: the login screen gains a "Sign in with …" button and two routes are mounted. With it unset nothing is mounted and no outbound connection is made. Also `ATLAS_OIDC_ISSUER` |
| `--oidc-client-id` | *(none)* | Client id this server was registered under at that provider. Also `ATLAS_OIDC_CLIENT_ID` |
| `--oidc-client-secret` | *(none)* | Client secret, if the provider issued one; omit it for a public client (the flow uses PKCE either way). Prefer `ATLAS_OIDC_CLIENT_SECRET`, so it stays out of `ps` |
| `--oidc-scopes` | `openid profile email` | Scopes requested at the provider. Also `ATLAS_OIDC_SCOPES` |
| `--oidc-name` | *(the issuer host)* | What the button on the login screen says. Also `ATLAS_OIDC_NAME` |
| `--shutdown-timeout` | `10s` | Grace period for in-flight requests on shutdown |
| `--docs` | `true` | Serve `/api/docs` and `/api/v1/openapi.json` |
| `--catalogue` | `true` | Serve the shop, the catalogue, the orders and the inventory. `--catalogue=false` runs atlas as a workflow engine without them: every route tagged *Catalogue* or *Order* answers 404 like an endpoint that never existed, `/shop.html` is not served, the Console leaves Shop, Catalogue, Reconciliation and Access review out of its menus, the MCP adapter does not offer their tools, the event feed is neither served nor pushed to its subscriptions (which keep their cursors), and the shop's fulfilment and approval processes are not filed into the system project. Nothing stored is removed and deployed processes run unchanged; setting it back to `true` is a restart. An order still in fulfilment when the area is switched off fails its next call to the order routes like any REST task meeting a 404: the job is retried and, its retries spent, becomes an incident, which can be retried once the area is on again. The start then logs one WARN, `event=server.catalogue_disabled_in_flight`, naming how many such processes are running and which, and the Console's dashboard shows an administrator the same notice for as long as it is true (`GET /api/v1/catalogue-switch`) ([ADR-0434](adr/0434-the-catalogue-can-be-switched-off.md)). Also `ATLAS_CATALOGUE=false`, which is read strictly: a value that is not a boolean stops the start rather than leaving the shop on |
| `--catalogue-purge` | `true` | Let an administrator delete a catalogue or a product for good: its releases, its own products, the orders placed from it, the process instances still working them and the holds they granted. On by default (opt-out), meant for development and test installations. **Set `--catalogue-purge=false` on a production installation**: there a product is withdrawn and a catalogue kept, because orders and held rights resolve through them, and with the flag `DELETE /api/v1/catalogs/{id}` and `DELETE /api/v1/catalog-products/{id}` answer 403. `GET …/deletion` shows what a purge would remove either way, and the delete needs `?confirm=` repeating the id. Cancelled instances do not undo what they did in a target system, and holds leave the inventory without deprovisioning. While the purge is on, every start logs one WARN, `event=server.catalogue_purge_enabled`, so a production installation upgraded without the flag says so in its log and an alert can match it ([ADR-0469](adr/0469-catalogue-purge.md)). Also `ATLAS_CATALOGUE_PURGE=false`, read as strictly as `ATLAS_CATALOGUE`: a value that is not a boolean stops the start rather than leaving the purge on |
| `--mcp-shop` | `true` | Offer the shop's customer side to agents over MCP: the catalogues a person may order from, placing, reading, withdrawing, correcting, returning and changing orders, the shop's tasks, deciding one's own approvals and asking a customer's action. An agent always acts as the person whose credential its MCP connection carries — their OAuth grant or session on `/mcp`, or the API token `atlas mcp --token` was started with — with that person's rights and under their name. On by default (opt-out). `--mcp-shop=false` answers those routes with 403 naming the setting when the request came through MCP, and serves the portal unchanged; an operator's or the system's action stays available to agents. The server tells an MCP request by the `/mcp` transport's stamp and by the `X-Atlas-MCP-Adapter` header every Atlas MCP adapter sends; a third-party client that does not send it is not refused ([ADR-0550](adr/0550-mcp-shop-customer-side.md)). `GET /api/v1/info` answers `mcpShop`. Also `ATLAS_MCP_SHOP=false`, read as strictly as `ATLAS_CATALOGUE_PURGE` |
| `--vault` | `true` | Encrypted secret vault for worker credentials |
| `--user-provisioning` | `true` | Let the system project's approved processes manage atlas logins |
| `--powershell` | `true` | Run PowerShell script tasks via `pwsh` |
| `--python` | `true` | Run Python script tasks via `python3` |
| `--javascript` | `true` | Run JavaScript script tasks via `node` |
| `--script-timeout` | `30s` | Wall-clock limit for one script task. At the limit the script ends with everything it started: its process group on Linux and macOS, its Job Object on Windows |
| `--script-sandbox` | `off` | `off` preserves existing filesystem/network access. `strict` (also `ATLAS_SCRIPT_SANDBOX=strict`) requires Linux Landlock ABI 3+, exposes only the installed runtime, the process metadata a runtime reads to start, and private per-run scratch; denies socket creation; and fails closed when unavailable. It starts each enabled interpreter once at boot and refuses to start if one cannot run inside the profile ([ADR-0303](adr/0303-script-sandbox-isolation.md)) |
| `--checkpoint-interval` | `5m` | How often to snapshot applied state so restarts replay less log; `0` disables |
| `--checkpoint-keep` | `3` | How many checkpoints to retain |
| `--compact-wal` | `false` | Delete WAL segments already covered by a checkpoint and every consumer watermark. Irreversible, so opt-in; requires checkpointing. Also `ATLAS_COMPACT_WAL=true`, read as strictly as the other switches. Without it an administrator can still compact once — from the storage card on the Console's dashboard, or with `POST /api/v1/checkpoints?compact=true` — under the same gates, which is also how a server frozen below its reserve gives WAL space back without a restart ([ADR-0486](adr/0486-operator-history-purge-and-compaction.md)) |
| `--instance-purge` | `true` | Let an administrator delete a process version's finished instances for good — those that finished before a cut-off — from Operations or with `POST /api/v1/processes/{key}/history-purge`, in batches. Running instances are never touched, and with the OpenSearch exporter on nothing is deleted before the exporter has it. On by default (opt-out), meant for development and test installations. **Set `--instance-purge=false` on a production installation**, where the history is evidence; the route then answers 403 and `GET …/history-purge` still says what a purge would consider. The purge does not free disk by itself: it adds one event per instance to the WAL until compaction removes the prefix. While it is on, every start logs one WARN, `event=server.instance_purge_enabled`. Also `ATLAS_INSTANCE_PURGE=false` ([ADR-0486](adr/0486-operator-history-purge-and-compaction.md)) |
| `--replay-full-max-iterations` | `500` | The largest multi-instance body the Operations replay still loads in full, with every step and token of every iteration. An instance with a larger body, or with more than four times this across its bodies, opens in the bounded view with the Multi-Instance Explorer, which pages on the server. `0` to `500`; `500` is also the ceiling, because the full timeline grows with the square of the iteration count, and a value outside the range stops the start. Lower it where iterations run many steps each — a multi-instance subprocess — so that a few hundred of them already make the full history slow; `0` sends every instance with a multi-instance activity to the bounded view. Reported to the browser as `fullReplayMaxIterations` in `GET /api/v1/info`. Also `ATLAS_REPLAY_FULL_MAX_ITERATIONS` ([ADR-0517](adr/0517-scalable-instance-replay.md)) |
| `--storage-reserve-mb` | `1024` | Disk space, in MiB, the server keeps free under the data directory. Below it the server refuses new writes with HTTP 507 and starts no work of its own — timers wait, the retention sweep and the inbound bridge pause, in-process workers lease nothing — while reads, sign-ins, checkpoints and the reports of jobs already leased go on; it resumes by itself once the reserve and a quarter of it are free. The Console's dashboard shows the disk, the reserve and a forecast to an administrator, `GET /api/v1/storage` answers the same, and `/metrics` carries `atlas_storage_*`. `0` keeps the monitoring and turns the freeze off ([ADR-0481](adr/0481-storage-guard.md)). Also `ATLAS_STORAGE_RESERVE_MB` |
| `--knowledge` | `true` | Run the knowledge engine (AKE10, [ADR-0590](adr/0590-knowledge-engine-first-slice.md), on by default since ADR-draft-knowledge-on-by-default): a store of assertions about applications, processes, capabilities and policies, with their provenance and verification, in `<data-dir>/knowledge/`, and an index over it and the objects the rest of atlas owns. On by default; with `--knowledge=false` nothing of the engine exists — no directory, no store, no routes. It needs `--auth`, because every answer is filtered by who asks: with `--auth=false` it stays off, and `--knowledge --auth=false` (or `ATLAS_KNOWLEDGE=true` with `--auth=false`) does not start. At start the index is built in the background, and until it is, every route under `/api/v1/knowledge/` answers 503 `knowledge_index_building`. The read routes are `POST /api/v1/knowledge/query`, `POST /api/v1/knowledge/projection` (the whole estate at one altitude, clustered above 400 nodes), `POST /api/v1/knowledge/cypher` (Atlas Graph Query, a read-only Cypher-like language, with its vocabulary at `GET /api/v1/knowledge/schema`; see [knowledge-query-language.md](knowledge-query-language.md)), `GET /api/v1/knowledge/search` and `GET /api/v1/knowledge/assertions/{id}`; a person with `modeler` asserts with `POST /api/v1/knowledge/assertions`, and any signed-in person or an agent acting for one proposes with `POST /api/v1/knowledge/proposals` (see the API explorer). Each proposal starts the system process `atlas-knowledge-verification`: a task for the group `knowledge-verifiers`, which an administrator creates and fills, and only a person in it who neither wrote the statement nor had an agent propose it, and who may see it, makes it verified, rejected or disputed. An administrator imports a JSON Lines file of statements with `POST /api/v1/knowledge/imports`: one statement per line plus an `item` id, written as imported and unverified under the source `source:file/<sha256>`. Importing the same file again writes nothing, long `text` goes to the document store and is kept there, and the file may be at most the data upload limit (`ATLAS_LIMIT_DATA_UPLOAD`, 16 MiB by default). `GET /api/v1/knowledge/ontology` shows the vocabulary. A predicate an extension declares as personal data is enciphered under the person's key in the vault: each statement of it names the person in `dataSubject`, and erasing that person with `DELETE /api/v1/personal-data/{subject}` makes the value unreadable here as in processes and documents, and rebuilds the index without the statement (it needs the vault, which is on by default). An agent over MCP gets the tools `atlas_knowledge_query`, `atlas_knowledge_projection`, `atlas_knowledge_cypher`, `atlas_knowledge_schema`, `atlas_knowledge_search`, `atlas_knowledge_read`, `atlas_knowledge_ontology` and `atlas_knowledge_propose`, and only from a server that runs the engine; it reads as its person and only proposes. An administrator proposes an extension of it (new namespaces and predicates) with `POST /api/v1/knowledge/ontology/extensions`; it goes through the same process, to the administrators, and applies only once a second administrator has verified it. Turning it off again leaves `knowledge/` in place, and the whole-instance snapshot carries it either way. How to use it: [knowledge-engine.md](knowledge-engine.md). Also `ATLAS_KNOWLEDGE=false`, read as strictly as `ATLAS_CATALOGUE` |
| `--knowledge-retention` | (keep) | How long a retired knowledge statement is kept, by the kind of its subject ([ADR-0587](adr/0587-knowledge-engine-security.md), AKE10 PR 13b): comma-separated `kind=duration` pairs over `policy`, `source` and `assertion`, such as `source=8760h,assertion=2160h`, or `kind=keep`. Once superseded or rejected for longer, a statement's content (its object or value, qualifiers and digest) is purged and a tombstone stays: who wrote it, when, about what, what replaced it and its verification history, read with `purged: true`. A kind not named is kept, which is every kind's default; live statements are never purged. Purges run hourly while any kind has a retention, and compact the store so the bytes leave its files; backups taken earlier keep them. An erasure purges the person's statements whatever the retention. A value that names another kind or no positive duration does not start. Also `ATLAS_KNOWLEDGE_RETENTION` |
| `--knowledge-proposal-quota` | `50` | How many knowledge statements one person, or the agents acting for them, may propose per sliding hour ([ADR-0587](adr/0587-knowledge-engine-security.md) T14). One over answers 429 `proposal_quota` with `Retry-After`, and writes a `knowledge.refused` line. Assertions by people are not counted. `0` turns proposals off; a negative value does not start. The count lives in memory, so a restart resets it. Also `ATLAS_KNOWLEDGE_PROPOSAL_QUOTA` |
| `--metrics` | `true` | Serve the Prometheus exposition at `/metrics`. Gated by `--auth` like every other route — give the scraper an API token scoped `metrics` (see [Credentials for machines](#credentials-for-machines)) |
| `--log-format` | `text` | `text` for a terminal, `json` for a log shipper — see [Logs](#logs) |
| `--log-level` | `info` | Least severe line written: `debug`, `info`, `warn` or `error` — see [Logs](#logs) |
| `--trace-endpoint` | `$OTEL_EXPORTER_OTLP_ENDPOINT` | OTLP/HTTP collector base URL to export request traces to; empty disables tracing — see [Traces](#traces) |
| `--trace-sample-ratio` | `0.1` | Fraction of traces to record, `0` to `1` |
| `--opensearch-url` | `$ATLAS_OPENSEARCH_URL` | Mirror the event log into OpenSearch; empty disables |
| `--opensearch-index` | `$ATLAS_OPENSEARCH_INDEX` | Index the exporter writes to |
| `--retention-max-age` | `$ATLAS_RETENTION_MAX_AGE` | Hard-delete finished instances older than this once exported, e.g. `720h`; `0` disables. A process may override it with its own `atlas:historyTtl` (ADR-0144) |
| `--retention-interval` | `1m` | How often the retention sweep runs |
| `--retention-batch` | `1000` | Finished instances one sweep evaluates; with `--retention-interval` this bounds how fast a backlog drains |
| `--trigger-receipt-ttl` | `720h` | How long a directed trigger's receipt is kept (ADR-0425): a sender retrying the same `triggerId` within it gets the first instance back |
| `--event-feed-ttl` | `720h` | How long a row of the event feed `GET /api/v1/events` serves is kept (ADR-0429 §5): a consumer whose cursor is older is answered 410 with the oldest cursor still held |
| `--event-log-ttl` | `720h` | How long a row of the event log `GET /api/v1/event-log` serves is kept (ADR-0472): every signal thrown, message sent and where each arrived |

The boolean flags above are all **on by default**, so they are turned off with an
explicit `=false` — `--vault=false`, not `--no-vault`.

### Other subcommands

| Command | Purpose |
|---------|---------|
| `atlas serve [flags]` | Run the engine, API, and UI. This is the default when no subcommand is given. |
| `atlas mcp [--server URL] [--token TOKEN] [--tls-ca FILE]` | Model Context Protocol adapter on stdio, proxying to a running server (default `http://localhost:8080`). `--token` (or `ATLAS_TOKEN`) is what it authenticates with against a server running `--auth`; `--tls-ca` (or `ATLAS_TLS_CA`) names a CA bundle to trust in addition to the host's, for an `https://` server whose certificate an internal CA issued |
| `atlas reset-password [--data-dir DIR] [--create-admin] [--password-stdin] USERNAME` | Reset a local user's password straight against the data directory |
| `atlas version` | Version, git revision, and Go toolchain |
| `atlas help` | Usage |

### Environment variables

Secrets live here rather than in flags, so they never show up in `ps` or shell
history.

| Variable | Used for |
|----------|----------|
| `ATLAS_TOKEN` | The credential `atlas worker` and `atlas mcp` authenticate with, and what supervised workers are given if you set it on the server. It must be an **API token** the server accepts (see below); an arbitrary value is refused, and the server warns at startup if you set one |
| `--allow-unsigned-worker-types` (flag) | Admit Worker Type artifacts installed through `POST /api/v1/worker-types/installed` although their signature is not verified — signatures are not verified yet, so without it nothing can be installed. Each artifact is still checked against its manifest's sha256 at install and before every start, and runs with an allowlisted environment. Development only ([ADR-0535](adr/0535-worker-types-as-distributed-artifacts.md)) |
| `ATLAS_WORKERS_BINARY` | Which executable the server's supervised workers run. Unset, the server uses `atlas-workers` (`atlas-workers.exe` on Windows) when it sits beside the `atlas` binary — the release archives and the container image ship it there — and otherwise its own `atlas worker` mode. `self` keeps the server's own binary; a path names another worker-only executable. `atlas-workers` takes the same flags and variables as `atlas worker` ([ADR-0535](adr/0535-worker-types-as-distributed-artifacts.md)) |
| `ATLAS_TLS_CA` | A CA bundle `atlas serve`, `atlas worker` and `atlas mcp` trust **in addition to** the host's roots when they call another atlas over `https`, and `atlas serve` and `atlas worker` when they call this installation's wiki. For an internally issued certificate; it never replaces the system roots and never skips verification |
| `ATLAS_ADMIN_USERNAME` | Bootstrap admin name (default `admin`); only read while the user store is empty and `--auth` is on |
| `ATLAS_ADMIN_PASSWORD` | Bootstrap admin password; if unset, one is generated and logged once |
| `ATLAS_VAULT_KEY` | Vault master key, 64 hex chars or base64; never written to disk |
| `ATLAS_VAULT_KEY_FILE` | Path to a file holding that key |
| `ATLAS_OIDC_ISSUER`, `ATLAS_OIDC_CLIENT_ID`, `ATLAS_OIDC_CLIENT_SECRET` | Defaults for the three `--oidc-*` flags above — the way to configure single sign-on without putting the secret on the command line ([Single sign-on](#single-sign-on-with-an-identity-provider)) |
| `ATLAS_OIDC_SCOPES`, `ATLAS_OIDC_NAME` | Defaults for `--oidc-scopes` and `--oidc-name` |
| `ATLAS_OPENSEARCH_URL` | Default for `--opensearch-url` |
| `ATLAS_OPENSEARCH_INDEX` | Default for `--opensearch-index` |
| `ATLAS_OPENSEARCH_USERNAME`, `ATLAS_OPENSEARCH_PASSWORD` | Exporter credentials (env-only) |
| `ATLAS_RETENTION_MAX_AGE` | Default for `--retention-max-age` |
| `ATLAS_RETENTION_INTERVAL` | Default for `--retention-interval` |
| `ATLAS_RETENTION_BATCH` | Default for `--retention-batch` |
| `ATLAS_TRIGGER_RECEIPT_TTL` | Default for `--trigger-receipt-ttl`: how long a directed trigger's receipt is kept (ADR-0425), 720h when unset |
| `ATLAS_EVENT_FEED_TTL` | Default for `--event-feed-ttl`: how long a row of the event feed is kept (ADR-0429 §5), 720h when unset |
| `ATLAS_EVENT_LOG_TTL` | Default for `--event-log-ttl`: how long a row of the event log is kept (ADR-0472), 720h when unset |
| `ATLAS_DMN_RESOLVER_URL`, `ATLAS_DMN_RESOLVER_TOKEN` | Resolve DMN models from a remote service instead of `<data-dir>/dmn-models` |
| `ATLAS_TEMIS_CONNECTORS` | Comma-separated temis worker names, each configured by `ATLAS_TEMIS_<NAME>_URL` and `ATLAS_TEMIS_<NAME>_TOKEN`. The variable keeps the pre-ADR-0203 spelling |
| `ATLAS_AGENT_CONNECTORS` | Comma-separated agent model names, each configured by `ATLAS_AGENT_<NAME>_API_KEY` and, optionally, `_ENDPOINT`, `_MODEL`, `_PROTOCOL` (`messages`, the default, or `chat-completions`), `_AUTH` (`x-api-key` or `bearer`), `_THINKING` (`off`), `_MAX_TOKENS` and `_ANSWER_VARIABLE`. A name is what `<atlas:agentConnector connector="…">` refers to, so a container reaches the provider it was modelled against, and `_MODEL` is the **default** a step that names none asks — a task or a container may name its own with `model="…"`, so one name serves a cheap classification and a strong piece of advice ([ADR-0256](adr/0256-the-model-is-authored-the-provider-is-configured.md)). The key is required unless `_ENDPOINT` is set, because a self-hosted endpoint may need none. **Normally you do not set these**: add the model under Console → Workers instead and atlas supervises a worker for it, picking the model up with no restart ([ADR-0255](adr/0255-agent-models-are-console-workers.md)) — these variables remain the way to configure a worker you start yourself. The same names serve both of the kind's job types: an agent container's round (`io.atlas.ai.agent`) and an ai service task's single call (`io.atlas.ai.task`). Both run **only** on a worker ([ADR-0164](adr/0164-no-in-process-service-tasks.md)/[ADR-0254](adr/0254-agent-rounds-on-a-worker.md)) |
| `ATLAS_CONNECTOR_<REF>_TOKEN` | Bearer token for the credential reference `<REF>` a REST task names. The variable keeps the pre-ADR-0203 spelling |
| `ATLAS_AD_MOCK`, `ATLAS_AD_MOCK_SEED` | Serve Active Directory tasks against a mock directory in the worker's memory, optionally seeded from an LDIF or DSML file ([ADR-0181](adr/0181-ad-connector-mock-mode.md)). For a worker atlas supervises, prefer the switch in Console → Workers → Active Directory: it needs no restart. These variables remain the way to configure a worker you start yourself, and the way a server decides before anyone has used that switch |
| `ATLAS_LIMIT_*` | The installation's resource budgets — how much a caller, a called service, or a running process may make this server hold at once. One variable per budget, in bytes (or in steps for the two engine ones, and in requests for the token endpoint's throttle): see [Resource budgets](#resource-budgets) below. Normally you do not set these |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | Default for `--trace-endpoint`; the standard OpenTelemetry variable, honored so a deployment that already sets it needs no atlas-specific flag |
| `OTEL_SERVICE_NAME` | Name this process reports on exported traces (default `atlas`) |

### Resource budgets

Every ceiling on externally supplied input has a name and a default, and every one
can be raised or lowered with an environment variable. **Most installations never
touch these.** They exist because the defaults are estimates, and an estimate you
cannot move is a number that will be wrong for somebody.

A budget cannot be turned off. A value that is missing, not a positive whole number,
or too large for its field leaves the default standing and is logged at startup — the
one configuration mistake that must never be silent is a ceiling that quietly went
away.

| Variable | Default | What it holds |
|----------|---------|---------------|
| `ATLAS_LIMIT_ERROR_BODY` | 4 KiB | How much of a failed response is quoted in the error message |
| `ATLAS_LIMIT_THEME` | 4 KiB | A UI theme document |
| `ATLAS_LIMIT_REGISTRATION` | 16 KiB | A self-service handshake: an OAuth client registering itself, a node announcing itself |
| `ATLAS_LIMIT_REQUEST` | 64 KiB | One ordinary JSON request, or a peer atlas's answer |
| `ATLAS_LIMIT_SETTINGS` | 256 KiB | A configuration document a person edits — mock configuration, a script's source |
| `ATLAS_LIMIT_ASSET` | 512 KiB | A logo, or a generated form answer holding one |
| `ATLAS_LIMIT_DEFINITION` | 1 MiB | A form, a collaboration payload, the answer of a service a process called |
| `ATLAS_LIMIT_GENERATED` | 2 MiB | A document this server produced or renders back |
| `ATLAS_LIMIT_MODEL_UPLOAD` | 4 MiB | A BPMN, DMN or XOML document |
| `ATLAS_LIMIT_PAYLOAD` | 8 MiB | The largest thing that travels in one piece: a model provider's answer, a script's output |
| `ATLAS_LIMIT_DOCUMENT` | 35 MiB | One document a Worker carries between two outside systems without it becoming a variable — a mail attachment exported to an object store, a message read to be forwarded. Held in the Worker Instance's memory, never the engine's |
| `ATLAS_LIMIT_DATA_UPLOAD` | 16 MiB | A CSV, a playground scenario, or a knowledge import file |
| `ATLAS_LIMIT_IMPORT` | 24 MiB | A document imported from another tool |
| `ATLAS_LIMIT_APP_BUNDLE` | 32 MiB | An application's whole source or export |
| `ATLAS_LIMIT_ARCHIVE` | 1 GiB | A backup being restored, compressed *and* decompressed |
| `ATLAS_LIMIT_TOKEN_STEPS` | 10000 | How many elements one token may drive in a single run before the engine parks it — the guard against a cycle of automatic elements |
| `ATLAS_LIMIT_ITERATIONS` | 100000 | How many iterations one multi-instance activity may ask for before the engine refuses it |
| `ATLAS_LIMIT_VARIABLE` | 1 MiB | How large one process variable's value may be. A variable is a business record; past this it is a document |
| `ATLAS_LIMIT_COLLECTION` | 16 MiB | How large a multi-instance activity's assembled output collection may be — a separate, larger budget, because a legitimate loop accumulates more than one record weighs |
| `ATLAS_LIMIT_TOKEN_ENDPOINT_BURST` | 300 | How many requests one address may make at once to the OAuth token and revocation endpoints — enough for a server-side client, such as a wiki, to renew all its people's tokens after its own restart |
| `ATLAS_LIMIT_TOKEN_ENDPOINT_RATE` | 10 | How many of those requests per second the address earns back |
| `ATLAS_LIMIT_CLIENT_METADATA` | 64 KiB | How much of a connected system's client ID metadata document atlas reads ([ADR-0512](adr/0512-connected-systems.md)) |
| `ATLAS_LIMIT_CLIENT_METADATA_SECONDS` | 5 | How long atlas waits for that document before it tells the person on the consent screen that it could not be read |
| `ATLAS_LIMIT_CLIENT_METADATA_HOST_BURST` | 10 | How many such documents atlas reads from one host at once — a document is cached, so a working system needs one read an hour |
| `ATLAS_LIMIT_CLIENT_METADATA_HOST_RATE` | 1 | How many of those reads per second the host earns back |

`TOKEN_STEPS` and `ITERATIONS` are counts, not bytes, and they are different guards: a
hundred thousand iterations are a hundred thousand tokens taking one step each, which
the step budget is deliberately built not to stop.

`TOKEN_ENDPOINT_BURST` and `TOKEN_ENDPOINT_RATE` are a throttle per client address, apart
from the one the public forms use, so form traffic through the same proxy does not refuse
a client's renewals. A client past it is answered `429` with the OAuth error
`temporarily_unavailable` and tries again.

A value past `VARIABLE` or `COLLECTION` is not written and not silently dropped: the
element that produced it is parked with an incident naming the variable and both
sizes, and resolving it writes the value again — so correcting the data, or raising
the budget, lets the instance carry on.

### Endpoints

| Path | What it is |
|------|------------|
| `/` | Web UI — modeler, operations, tasks, and the in-app handbook |
| `/api/v1/…` | JSON API |
| `/api/docs` | API explorer (disable with `--docs=false`) |
| `/metrics` | Prometheus exposition — gated by `--auth`; scrape with a token scoped `metrics` |
| `/healthz` | Liveness — is the process alive. Unconditional; never gated by `--auth` |
| `/readyz` | Readiness — should this instance be routed traffic. Never gated by `--auth` |
| `/mcp` | Model Context Protocol endpoint — gated by `--auth`; a tool call acts as the caller |
| `/api/v1/openapi.json`, `/api/docs` | The API description and explorer — served with `--docs`, and gated by `--auth` like the rest of the API |

An external worker leases a job with `POST /api/v1/jobs/{key}/activate` and reports the
outcome with `.../complete` or `.../fail` ([ADR-0007](adr/0007-job-worker-protocol.md)).
A lease holds the job for `leaseMs` (5 minutes by default, 24 hours at most) and takes it
off the list other workers are offered; when it elapses the job is offered again, so a
worker that crashes does not park its work forever. Leasing a job someone else holds is a
`409`. Pulling by job *type* — "give me the next `send-email` job" — is not available yet;
the ADR records why.

#### Health and readiness

`/healthz` and `/readyz` answer different questions and are not interchangeable.

`GET /healthz` always returns `200 ok`. That is the point: the only remedy a liveness
probe has is a restart, so it must not fail for anything a restart would not fix. Point
a liveness probe here.

`GET /readyz` returns `200 ok` only when this instance can actually serve, and `503`
with a one-line reason otherwise:

| Reason | What it means |
|--------|---------------|
| `server is shutting down` | Shutdown has begun; work handed to it now would be dropped |
| `startup recovery has not finished` | The log has not been replayed, so state does not yet describe reality |
| `state store is not readable: …` | A point read of the state store failed |
| `the partition writer is not responding` | The goroutine that owns the engine did not answer within two seconds — a blocked fsync on a hung volume looks like this |

Point a readiness probe (and, in Kubernetes, the startup probe) here. Neither endpoint is
gated by `--auth`, because a kubelet carries no session.

Note that the server does not open its listening port until startup recovery has
finished, so a probe that gets a connection refused during a restart is seeing that
replay. Give the startup probe enough budget to wait it out rather than restarting into
a replay that then starts over — the bundled Helm chart allows ten minutes.

### Logs

Every line atlas writes carries a stable **`event=` name** beside the sentence. The
sentence explains, the name identifies — so an alert matches on `event=checkpoint.failed`
and keeps working when the wording changes, and values arrive as fields instead of buried
in English.

```
time=2026-01-31T09:19:02.884Z level=INFO msg="published a recovery checkpoint; recovery replays only past it" event=checkpoint.published position=48213
time=2026-01-31T09:19:02.885Z level=WARN msg="wal compaction failed; will retry next tick" event=wal_compaction.failed error="no space left on device"
```

`--log-format=json` emits the same records as one JSON object per line, for a shipper
that would otherwise need a parsing rule of its own. Text is the default because a
terminal is the audience atlas has always had.

```json
{"time":"2026-01-31T09:19:02.884Z","level":"INFO","msg":"published a recovery checkpoint; recovery replays only past it","event":"checkpoint.published","position":48213}
```

`--log-level` sets the least severe line written: `debug`, `info` (the default),
`warn` or `error`. Debug holds lines that are true but not news — so far one: a
connection that closed before its TLS handshake began, which is what a load balancer's
TCP health check looks like (`server.tls_handshake_aborted`, with the peer as
`remote`). Every other complaint from the HTTP server itself — a client that cannot
speak TLS 1.3, a certificate it refused — stays at INFO in the HTTP server's own words.

Everything goes to **stderr**, including lines from libraries, so `journalctl -u atlas`
and `docker logs` see one stream in one shape. The most recent lines are also readable
over the API at `GET /api/v1/logs` and in the UI, which is a diagnostic tail rather than
storage — it is bounded and does not survive a restart.

Event names an operator is most likely to alert on:

| Event | Level | Meaning |
|-------|-------|---------|
| `server.listening` | INFO | The listener is up. It comes *after* recovery, so this is also "this instance finished starting" |
| `server.shutting_down` | INFO | SIGTERM received; in-flight requests are being drained |
| `server.trusted_proxies` | INFO | Said once at start where `--trusted-proxies` names any: the list as the server understood it |
| `server.tls_handshake_aborted` | DEBUG | A connection to the TLS listener closed before its handshake began, with the peer as `remote` — a TCP health check, or a port scan |
| `command.failed` | ERROR | A command exited non-zero |
| `checkpoint.published` | INFO | A recovery checkpoint was captured, with the log `position` it covers |
| `checkpoint.failed` | WARN | The checkpoint pass failed; the next tick retries. Persistent failures mean restarts replay more log |
| `wal_compaction.failed` | WARN | Compaction failed; segments are kept. Safe, but the log keeps growing |
| `wal_compaction.inert` | WARN | `--compact-wal` without `--checkpoint-interval` — it is doing nothing |
| `exporter.tick_failed` | WARN | An OpenSearch export tick failed; lag grows until it recovers |
| `retention.purged` | INFO | Finished instances were hard-deleted, with how many |
| `history.purged` | INFO | An administrator deleted a batch of a version's finished instances, with `by`, `process`, `version`, `instances` and `held` |
| `server.instance_purge_enabled` | WARN | Said at every start while an administrator may delete finished instances for good; set `--instance-purge=false` on production |
| `knowledge.enabled` | INFO | Said once at start when the knowledge engine runs, naming the store's directory as `dir` |
| `knowledge.index_ready` | INFO | The knowledge index finished its first build; from here on `/api/v1/knowledge/` answers instead of 503 |
| `knowledge.index_build_failed` | WARN | A knowledge index build failed, with the reason as `error`. The first build is retried every few seconds and the routes answer 503 until one succeeds; a later failure leaves the previous index in service. Also said when the store does not close cleanly at shutdown |
| `knowledge.query` | INFO | One knowledge query: who asked (and the client acting for them), the SHA-256 digest of the query, its start ids and step count, how many nodes, placeholders and visits it answered, and the status. Never what it answered |
| `knowledge.search` | INFO | One knowledge search: who asked, the digest of the search, kind and limit, the number of hits and the status. Never the hits |
| `knowledge.projection` | INFO | One knowledge projection (the Atlas Graph view's opening): who asked (and the client acting for them), the SHA-256 digest of what was asked, its layers and how many applications it was scoped to, how many nodes, edges and clusters it drew, whether it clustered, and the status. Never what it drew |
| `knowledge.cypher` | INFO | One Atlas Graph Query: who asked (and the client acting for them), the SHA-256 digest of the text and its parameters, its clauses in order (such as `MATCH,WHERE,WITH,RETURN`), whether it asked for observed numbers, how many rows, visits and scanned nodes it answered with and the bound that made it partial, the refused feature when it did not compile, and the status. Never the text, its parameters or what it answered |
| `knowledge.read` | INFO | One point read of a knowledge statement: who asked, the statement's id and the status. Never its content |
| `knowledge.refused` | WARN | A knowledge write refused for a reason worth a trail: `reason` is `provenance` (the payload named who wrote it or how; `fields` lists which), `ontology` (the vocabulary does not allow it; `predicate`), `hidden` (an end or the replaced statement is not visible to the writer), `container` (the writer may not file into `container`), `agent` (an agent tried to assert), `agent_verifies` (an agent tried to complete a verification task; `task`), `agent_extends` (an agent tried to propose an ontology extension), `quota`, or `no_person` (a credential that names no person). With who asked, the client acting for them, and the status. Never the statement |
| `knowledge.purged` | INFO | A purge turned knowledge statements into tombstones: `retired` counts those past their kind's `--knowledge-retention`, `erased` those an erasure made unreadable. Never what they said. A purge that fails is reported as `knowledge.index_build_failed` and tried again |
| `knowledge.verification_not_started` | WARN | A knowledge proposal or ontology extension was written but its verification process could not be started, with the statement's id as `assertion` (or the extension's as `extension`) and the reason as `error`. The proposal stays unverified, which is never shown as a fact; it needs the system process `atlas-knowledge-verification` deployed |
| `wal_compaction.requested` | INFO | An administrator asked for one compaction pass on a server not started with `--compact-wal`, with `by` |
| `profile.downloaded` | INFO | An administrator took a runtime profile or trace from `/api/v1/debug/pprof/{profile}`, with `actor`, `profile`, for a recording `seconds`, and `summary` when it was the list an agent reads |
| `order.instance_unrecorded` | WARN | An instance working an order position started but could not be noted on the order; the shop shows no tasks for that position |
| `script_worker.binary_missing` | WARN | A script language is enabled but its interpreter is absent; those tasks park |
| `feed.push_failing` | WARN | A push subscription's endpoint refused a batch or did not answer, said once when the failures begin; delivery holds and retries on a widening interval, and nothing is skipped |
| `feed.push_recovered` | INFO | A held push subscription's endpoint accepted a batch again |
| `inbound_watch.failing` | WARN | An inbound watch cannot read its source — its Worker has no mailbox or no client, is switched off, or the source refused or did not answer the read — said once when it begins, with the `subscription`, `worker` and `messageName`; the watch's listing carries the newest reason as `lastError` while it lasts |
| `inbound_watch.recovered` | INFO | A failing inbound watch read its source again |
| `feed.subscription_disabled` | WARN | The event feed's retention dropped rows a push subscription had not delivered, so delivery switched it off with the reason; enable it again from the oldest event held or from now |
| `auth.admin_seeded` | WARN | The bootstrap administrator was created with a generated password |
| `auth.disabled` | WARN | The server was started with `--auth=false` and requires no login for anything |

**The security audit trail.** Every line below carries the acting principal
(`actor`, `actor_id`) where the request has one, and the `client_ip` always — behind
a proxy listed in `--trusted-proxies`, the client that proxy named, with the proxy
itself as `via`. None
of them carries a password, a hash or a token. Ship them with `--log-format=json`.

| Event | Level | Meaning |
|-------|-------|---------|
| `auth.login` | INFO | A successful sign-in, with `username` and `user_id` |
| `auth.login_failed` | WARN | A refused sign-in, with the `username` attempted and a `reason` (`no such account`, `account disabled`, `wrong password`). The response says only "invalid credentials" — the reason is for you, not for the caller |
| `auth.login_throttled` | WARN | An attempt refused before any password check, because the address or the account had spent its budget |
| `auth.logout` | INFO | A session was ended by its owner |
| `auth.denied` | WARN | A signed-in caller was refused for lacking the admin role, with the `method` and `path`. Anonymous `401`s are deliberately *not* logged — they would bury this under every probe that finds the port |
| `auth.cross_origin_refused` | WARN | A browser sent a state-changing request from another origin, and it was refused before it was authenticated, with the `path`, the `origin` the browser named and the `host` the request arrived for. Either a page elsewhere tried to act as a signed-in person, or a proxy in front rewrites `Host` — see below |
| `auth.user_created`, `auth.user_updated`, `auth.user_deleted` | INFO | The account lifecycle, naming both the actor and the subject; the update line carries the `roles` and `disabled` state that resulted |
| `auth.password_set` | INFO | An administrator replaced a user's password (that it happened and for whom — never the password) |
| `content.source_changed` | INFO | An administrator created, changed or removed a content source, by `source`, naming its `base_url` and `credentials_ref` — never the token |
| `content.unlinked` | INFO | A product manager removed a product's content binding or one language page of it, with the `item`, the `pages`, the `lang` and the `reason` they had to give |
| `content.quarantined` | WARN | A recheck found a bound page protected, unreadable or gone, the account's standing wrong or the source unreachable; the product's source content is withheld until a refresh passes. Names the `item`, the `source` and the `reason` |
| `content.quarantine_lifted` | INFO | A refresh passed every rule and ended a product's quarantine |
| `content.source_unreachable`, `content.source_recovered` | WARN / INFO | The recheck could not reach a content source, said once when the failures begin, and that it answers again — which lifts no quarantine |
| `content.watch_failed` | WARN | The source refused to watch a bound page; the fifteen-minute sweep still rechecks it |
| `feed.subscription_changed` | INFO | An administrator created, changed or deleted a push subscription of the event feed, by `subscription_id`; a create names the `worker_id` and every change the `reach` |
| `auth.token_minted`, `auth.token_revoked` | INFO | A machine credential — an API token or a deploy token — was issued or revoked, by `token_id` and `token_name`; a mint also records its `scope` and `expires_at`, and `vault_secret` — the name, never the value — when the token was sealed in the vault |
| `auth.worker_token_unknown` | WARN | `ATLAS_TOKEN` is set to a value this server does not accept. Supervised workers are handed it instead of the server's own token and will be refused at every poll — mint an API token with scope `worker`, or unset the variable |

Event names are treated as an API: renaming one is a breaking change and appears under
_Changed_ in the [changelog](../CHANGELOG.md). Secrets never become fields — the seeded
admin password stays inside the message text precisely because a field is what a log
shipper extracts and keeps.

### Credentials for machines

A person signs in; a machine presents an **API token**. Mint one as an
administrator in **Console → Administration → API tokens**: name the machine, choose a scope — the page
says in one sentence what each reaches and which roles the token will carry — and a
lifetime in days (365 by default, at most 1825; 0 never expires and asks you to
confirm it). The secret is shown exactly once, with a copy button, because the server
stores only its SHA-256; the page drops it when you press *Done* or leave it.

The same page lists every token with its scope, roles, reach, expiry and who minted it
when, marks an expired one, and revokes one after asking. A token with less than 30 days
left is marked with the days it has, and the Console's dashboard says so to every
administrator until it is replaced and revoked — an expired token is refused like an
unknown one, so a machine that still holds it fails on its next call.

To be told without opening the Console, alert on `/metrics`. Three gauges without
labels cover it: `atlas_api_tokens_expiring_soon` (tokens still accepted with less than
the same 30 days left), `atlas_api_tokens_expired` (expired and not yet revoked) and
`atlas_api_token_next_expiry_timestamp_seconds` (the next expiry as a Unix time, `+Inf`
when none expires). Alert on the first two together — a token leaves "soon" by
expiring, so a rule on the first alone resolves just as the machine starts failing:

```yaml
groups:
  - name: atlas-api-tokens
    rules:
      - alert: AtlasApiTokenExpiringSoon
        expr: atlas_api_tokens_expiring_soon > 0
        labels: { severity: warning }
      - alert: AtlasApiTokenExpired
        expr: atlas_api_tokens_expired > 0
        labels: { severity: critical }
      # a margin of your own instead of 30 days
      - alert: AtlasApiTokenExpiresThisWeek
        expr: atlas_api_token_next_expiry_timestamp_seconds - time() < 7 * 86400
        labels: { severity: critical }
```

The metrics say how many, never which: a token's name would be a label invented by the
data, and anyone holding a `metrics` token reads `/metrics`. The Console's list says
which.

Without the Console — from a script, say — the route is the same one the page uses, sent
with an administrator's session cookie:

```bash
curl -sS -X POST http://127.0.0.1:8080/api/v1/api-tokens \
  -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"name":"worker on host-b","scope":"worker","expiresInDays":90}'
# {"id":"…","name":"worker on host-b","scope":"worker","expiresAt":…,"token":"atlasat_…"}
```

| Scope | Reaches |
|-------|---------|
| `worker` | Only what `atlas worker` does: lease a batch of jobs, settle each one, and post a preview mail back to the outbox. Nothing else — the right scope for a worker running in another network zone |
| `metrics` | Only `GET /metrics`. The narrowest scope there is, for a Prometheus scraper |
| `status` | Only `GET /api/v1/node`, this server's descriptor — for another Atlas asking who this server is |
| `diagrams` | Only `GET /api/v1/processes`, `GET /api/v1/processes/{key}/xml` and `GET /api/v1/processes/{key}/runtime/counts`: the deployed processes, a definition's model and the counts of its runtime overlay — for a system that shows the processes elsewhere, such as a wiki that draws a process's newest version. It cannot deploy, start or read instances, and it never reads an incident's message: the whole overlay, `/runtime`, is refused (ADR-0493) |
| `tasklist` | Only `GET /api/v1/tasks` and `GET /api/v1/tasks/{key}`: the open user tasks as the token's roles see them — an administrator's token lists every open task — for a system that keeps a copy of the open tasks, such as a wiki that shows them as its own. It cannot take a task on, give one back or complete one, nor read a form, an instance or a variable (ADR-0510) |
| `events` | Only `GET /api/v1/events`, the event feed of action outcomes, granted and revoked rights, and the engine's facts — incidents and the life of user tasks. The token carries the `feedreader` role and no other, so it reads the feed and nothing else — the right scope for a CMDB or a billing system that follows the feed. Without a `reach` it reads the whole feed; with `"reach":["<catalogue id>", …]` it reads only the events about products those catalogues maintain (each event names that catalogue as `homeCatalog`), and none of the engine's facts. Name only catalogues you maintain |
| `landscape` | Only the derived landscape — `GET /api/v1/panorama/mesh`, its ArchiMate projection, and the descriptor — for another Atlas asking for its picture. It **must** state `"reach":["<application id>", …]`, the applications it may see, and you can name only applications you can see yourself |
| `directory` | Only `GET` and `POST /api/v1/directory-sync`, for the scheduled process that mirrors accounts from a directory. It cannot deploy |
| `inventory` | Only `GET` and `POST /api/v1/inventory-load` and `POST /api/v1/reconciliation`, for the process that loads a target system's holdings and compares them |
| `full` | Everything a signed-in non-admin reaches, for a CI job or an MCP adapter whose calls cannot be enumerated in advance. Broad by design, and never an admin: user management, secrets and backups stay refused. It does **not** read the event feed, which needs `feedreader` |

**A token for the server's own processes goes straight into the vault.** The shop's
system processes call Atlas with the vault secret `atlas` (ADR-0411), which needs a
`full` token — it carries `operator`. Tick *Seal it in the vault directly* on the
Console page, or add `"vaultSecret":"atlas"` to the request: the server seals the secret
under that name and the response carries no `token` at all, so it never leaves the
server. An existing secret of that name is replaced — mint the new token, then revoke
the old one, and that is a rotation. Without a vault (`--vault=false`) the request is
refused with `503` and no token is minted.

Then hand it over as `--token` or `ATLAS_TOKEN`:

```bash
atlas worker --server https://atlas.example.com --token "$ATLAS_TOKEN" --connector script
atlas mcp    --server https://atlas.example.com --token "$ATLAS_TOKEN"
```

Where that server's certificate comes from your own CA rather than a public one,
add `--tls-ca /etc/atlas/internal-ca.pem` (or `ATLAS_TLS_CA`) to either command.
On a person's own machine the host trust store usually already carries it and the
flag is unnecessary.

`--connector` names the **Worker Type** this instance serves, not a configured
worker: it keeps the pre-ADR-0203 spelling, like the `ATLAS_*_CONNECTORS` variables
below. One such process is a *Worker Instance*, and starting more of them against the
same server is how a job type is scaled.

For Prometheus, that is two lines in the scrape config:

```yaml
scrape_configs:
  - job_name: atlas
    authorization:
      credentials: atlasat_…      # a token scoped "metrics"
    static_configs:
      - targets: ['atlas.example.com:8080']
```

`GET /api/v1/api-tokens` lists what exists (identity, scope, lifetime, and the vault
secret a token was sealed as — never a secret) and `DELETE /api/v1/api-tokens/{id}`
revokes one, effective on the next request; the Console page is a front for both. An
expired token is refused exactly like an unknown one, and its record stays listed so you
can see what needs reissuing.

A **deploy token** (`atlasat_` vs `atlasdt_`) is the separate, narrower credential
a peer atlas uses to publish a bundle here; see
[ADR-0129](adr/0129-remote-deployment-targets.md).

### Pushing the event feed to another system

A system that cannot poll — a billing service or a CMDB that offers an inbound webhook and
nothing else — can be **sent** the event feed instead of reading it with an `events`
token. Two steps, both an administrator's:

1. **A worker for the endpoint.** In **Console → Workers → New worker**, type
   **CloudEvents endpoint**: the receiver's address, which must be `https` (plain `http`
   only for a loopback host), and optionally a vault key whose value is sent as
   `Authorization: Bearer`.
2. **A subscription.** In that worker's menu, **Feed…**, or over HTTP:

```bash
curl -sS -X POST http://127.0.0.1:8080/api/v1/feed-subscriptions \
  -b cookies.txt -H 'Content-Type: application/json' \
  -d '{"workerId":"<worker id>","reach":["<catalogue id>"],"from":"oldest"}'
```

`reach` narrows it to the catalogues named, as an `events` token's does; leave it out to
send the whole feed. `from` is `oldest` (the oldest event the feed still holds, the default)
or `now`. Atlas then POSTs the feed's events after the subscription's cursor, up to
`batchSize` (default 100) at a time, as a JSON array with
`Content-Type: application/cloudevents-batch+json`, and moves the cursor when the receiver
answers `2xx`. The events are exactly what `GET /api/v1/events` answers.

- **At least once.** A batch accepted just before a restart can arrive again; deduplicate
  by each event's `id`.
- **A refusal is held, never skipped.** The cursor stays put and the next attempt waits
  10 s, doubling to 5 min, until the receiver accepts. `GET /api/v1/feed-subscriptions`
  (and the panel, and the MCP tool `atlas_feed_subscriptions`) shows the hold with the
  receiver's last answer; `feed.push_failing` is logged once when it starts.
- **Falling behind the retention switches it off.** If `--event-feed-ttl` drops events a
  subscription had not delivered, it is disabled with the reason rather than continuing
  past the gap. `PATCH /api/v1/feed-subscriptions/{id}` with
  `{"enabled":true,"from":"oldest"}` (or `"now"`) resumes it.

Delivery runs inside the server, off its processing loop, every two seconds
([ADR-0433](adr/0433-the-event-feed-is-pushed-to-a-cloudevents-endpoint.md)).
Allow outbound `https` from the server to each receiver.

### Traces

Off unless you point atlas at a collector. `--trace-endpoint=http://collector:4318`
(or the standard `OTEL_EXPORTER_OTLP_ENDPOINT`) turns on OpenTelemetry tracing for the
`/api/v1` surface; atlas posts to `<endpoint>/v1/traces` in OTLP's JSON encoding, which
every OTLP/HTTP receiver accepts.

```bash
atlas serve --trace-endpoint http://collector:4318 --trace-sample-ratio 0.1
```

What you get, and what you deliberately do not:

| | |
|---|---|
| **Traced** | Every `/api/v1` request, as a server span named for its route |
| **Not traced** | `/healthz`, `/readyz`, `/metrics`, and the static UI — they run on a timer forever and would bury the spans you are looking for |
| **Not traced** | The engine's batch loop. A span costs an allocation, a clock read and a lock; the single writer takes none of them, and a test enforces it |

A span is named for the **route pattern** — `GET /api/v1/instances/{key}` — never the URL
that matched it, so the number of distinct span names is fixed by the code rather than
growing with your instances. The attributes are the method, the route and the response
status; the raw target and query string are not recorded.

Incoming **W3C `traceparent`** headers are honored, so a request that arrives from
another traced service continues that trace instead of starting a new one. A caller that
already decided to sample is always respected, whatever `--trace-sample-ratio` says — a
half-recorded distributed trace is worse than none.

Sampling applies to traces atlas starts. `0.1` records one in ten; `0` records nothing;
`1` records everything, which is fine for a quiet server and expensive for a busy one.

If the collector is down, slow, or rejecting payloads, requests are unaffected: export
happens on its own goroutine after the response is sent. That makes a collector outage an
observability problem rather than an availability one.

## The data directory

Everything durable lives under `--data-dir`. Back up the whole directory as a
unit; the parts are not independently consistent.

| Path | Contents |
|------|----------|
| `wal/` | The write-ahead log — the source of truth |
| `state/` | Materialized state (embedded LSM store), rebuildable from the WAL |
| `checkpoints/` | Recovery checkpoints, so a restart replays only the log after the newest one |
| `vault.key` | Vault master key, only when generated rather than supplied — readable by the account `atlas serve` runs as and nobody else: mode `0600`, on Windows an access list for that account alone |
| `vault/` | Encrypted worker secrets |
| `deployments/`, `drafts/`, `forms/`, `projects/`, `releases/`, `users/`, `connectors/`, `settings/`, … | Design-time and administrative stores |
| `dmn-models/` | DMN models, unless resolved remotely |
| `exporter/` | OpenSearch export position, when the exporter is on |
| `knowledge/` | The knowledge engine's store (its own embedded LSM store), only once a server ran with `--knowledge`. Not rebuildable: it is the only copy of what people asserted. The whole-instance snapshot carries a consistent copy of it; turning `--knowledge` off leaves it in place, and deleting the directory is how its data is removed |

### Backups

The engine holds these files open, so the safe order is:

1. `systemctl stop atlas`
2. Archive the whole `--data-dir` (plus `vault.key`, if you keep it elsewhere)
3. `systemctl start atlas`

A filesystem or volume snapshot works without stopping, provided it is atomic
across the entire directory. Copying the tree file-by-file on a running server
does **not** — you will capture a WAL and a state store from different moments.

Atlas can also export a whole-instance snapshot through the API and stage a
restore that is applied on the next start; see
[ADR-0109](adr/0109-full-instance-snapshot.md).

## Upgrading

While atlas is `0.x`, on-disk formats can change between releases. Read
[`CHANGELOG.md`](../CHANGELOG.md) first, then:

```bash
sudo systemctl stop atlas
# back up /var/lib/atlas here
sudo install -m 0755 ./atlas /usr/local/bin/atlas
sudo systemctl start atlas
journalctl -u atlas -n 50
```

Downgrading is not supported: a newer build may have written state an older one
cannot read. Restore the backup instead.

On Windows, with the service installed by `install-atlas-service.ps1`, follow
[Upgrade a service the script installed](#4-upgrade-a-service-the-script-installed).

## Uninstalling

```bash
sudo systemctl disable --now atlas
sudo rm /etc/systemd/system/atlas.service /usr/local/bin/atlas
sudo systemctl daemon-reload
sudo rm -rf /var/lib/atlas /etc/atlas   # deletes all process data
```

## Building from source

You do not need this to run atlas, but it is two commands. Go 1.26+ and no CGO:

```bash
git clone https://github.com/pblumer/atlas.git
cd atlas
go build -o atlas ./cmd/atlas
```

`make build` does the same with the release flags. See
[`DEVELOPMENT.md`](../DEVELOPMENT.md) for the test and lint sequence.

## Troubleshooting

**`bind: address already in use`** — something else holds the port. Pick another
with `--addr :9090`, or find the holder: `sudo ss -lptn 'sport = :8080'`.

**`permission denied` on the data directory** — the service user does not own it:
`sudo chown -R atlas:atlas /var/lib/atlas`.

**The server hangs on start, or the log stops after "opening data directory"** —
another `atlas serve` already owns that directory. Only one may.

**`WARNING: python script worker enabled but "python3" was not found on PATH`** —
exactly what it says. Install the interpreter, or start with `--python=false`.
Tasks in that language park until it is available; nothing is lost.

**No login prompt appears** — the server was started with `--auth=false`. Nothing is protected in that mode;
add the flag and restart.

**You cannot log in** — use `atlas reset-password` against the data directory
(see [step 6](#6-turn-on-authentication)). It works whether or not the server is
running, because login re-reads the user store on every attempt.

**Recovery takes a long time after a crash** — the WAL is replayed from the
newest usable checkpoint. If checkpointing was disabled (`--checkpoint-interval
0`), replay starts at genesis. Re-enable it.

## Where to go next

- The **in-app handbook** at `/` in the UI — onboarding, BPMN and DMN from
  scratch, designing and running processes, testing and simulation
- **[Postman onboarding kit](../postman/)** — drive the HTTP API end to end
- **[Deploying atlas](../deploy/README.md)** — container image and Helm chart
- **[Architecture overview](ARCHITECTURE.md)** — how the engine works inside
