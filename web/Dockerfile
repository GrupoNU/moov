# Muu — muu-web container image (ghcr.io/gruponu/muu-web).
#
# The public front of an installation in one container: Caddy terminating TLS
# (automatic HTTPS), serving the built PWA, and proxying the API routes to
# muud, configured through the environment (deploy/Caddyfile documents it):
#
#   MUU_DOMAINS     required  site address(es), space- and/or comma-separated
#   MUU_ACME_EMAIL  required  ACME account contact
#   MUU_UPSTREAM    optional  muud's JMAP listener, default muud:8620
#
# Build from the REPOSITORY ROOT (it needs deploy/, LICENSE and NOTICE):
#
#   docker build -f web/Dockerfile \
#     --build-arg VERSION=1.2.3 --build-arg COMMIT=$(git rev-parse HEAD) \
#     --build-arg MUU_SOURCE_URL=https://github.com/you/your-fork .
#
# MUU_SOURCE_URL is the repository the app's footer offers as its source
# (AGPL-3.0 §13). A fork running modified code must point it at its own.
#
# Runtime contract: runs as uid:gid 65532:65532, never root. Ports 80 and 443
# (443/udp too, for HTTP/3, if published). State in two volumes, both present
# in the image and owned by 65532 so named volumes inherit that owner: /data
# (certificates and ACME account — losing it means re-issuing) and /config
# (Caddy's autosaved config; XDG_DATA_HOME / XDG_CONFIG_HOME point there).
# Everything else can be read-only. The intended hardening is:
#
#   read_only: true
#   tmpfs: [/tmp]
#   cap_drop: [ALL]                      # no cap_add at all
#   security_opt: [no-new-privileges:true]
#   sysctls: { net.ipv4.ip_unprivileged_port_start: 0 }
#
# Binding :80/:443 as non-root relies ONLY on that namespaced sysctl (Docker
# already sets it to 0 in a container's own network namespace by default; the
# compose states it explicitly). The image deliberately carries NO file
# capability on the caddy binary: the official image ships it with
# cap_net_bind_service=p, which is stripped below. A file capability would be
# ignored under no-new-privileges anyway, and one with the effective bit set
# makes exec FAIL outright when the capability is outside the bounding set
# (cap_drop: [ALL]) — the configuration above.
#
# Health: HEALTHCHECK probes http://127.0.0.1:8081/healthz, a loopback-only
# listener of the baked Caddyfile (busybox wget, no extra package).
#
# Reproducibility: both base images are pinned by multi-arch index digest and
# the npm tree by its lockfile. The runtime stage installs nothing.

# ---------------------------------------------------------------------------
# Build stage: the PWA. Platform-independent output, so it always runs on the
# builder's own platform — never emulated, even for the arm64 image.
# ---------------------------------------------------------------------------
# node:22.24.0-bookworm-slim (Node 22 LTS, the CI toolchain: NODE_VERSION in
# .github/workflows/ci.yml), multi-arch index digest.
FROM --platform=$BUILDPLATFORM node:22.24.0-bookworm-slim@sha256:bb1bfa8eeb0ecbb463fc52f1b689d147b73f53cc57ab6cf0d22eb27504e27070 AS web

WORKDIR /src/web

# The type-aware build is memory-hungry; the default heap is too small for it
# on small builders.
ENV NODE_OPTIONS=--max-old-space-size=4096 \
    npm_config_update_notifier=false \
    npm_config_fund=false \
    npm_config_audit=false

# Dependencies first, in their own layer, keyed on the lockfile alone.
# `npm ci` installs exactly the lockfile and fails if package.json drifted.
# --ignore-scripts: no dependency gets to run code at install time. Nothing in
# the tree needs an install script to build (esbuild resolves its platform
# binary from optionalDependencies).
# @muu/core is linked source, not a published package: web/package.json names it
# as "file:../packages/core", so it keeps its place next to web/. It has no
# runtime dependencies, so nothing is installed for it.
COPY packages/core/package.json /src/packages/core/package.json
COPY web/package.json web/package-lock.json ./
RUN npm ci --ignore-scripts

COPY packages/core/ /src/packages/core/
COPY web/ ./

ARG VERSION=dev
ARG COMMIT=unknown
ARG MUU_SOURCE_URL=

# `vite build` alone: typechecking, lint and tests are CI's gates (ci.yml, job
# `web`), and repeating them here would only slow the image down. MUU_COMMIT
# and MUU_SOURCE_URL are read by vite.config.ts (src/build/buildInfo.ts); an
# invalid MUU_SOURCE_URL fails the build.
RUN MUU_COMMIT="${COMMIT}" MUU_SOURCE_URL="${MUU_SOURCE_URL}" npx --no-install vite build

# License notices: Muu's own, and those of every npm package the bundle
# contains (web/tools/third-party-licenses.mjs fails on a package without one).
COPY LICENSE NOTICE /out/doc/
RUN node tools/third-party-licenses.mjs /out/doc/third_party/npm

# ---------------------------------------------------------------------------
# Runtime stage: Caddy.
# ---------------------------------------------------------------------------
# caddy:2.11.9-alpine, multi-arch index digest. The official image: Caddy is
# redistributed unmodified (Apache-2.0).
FROM caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

LABEL org.opencontainers.image.title="muu-web" \
      org.opencontainers.image.description="Muu: the PWA and the TLS edge (Caddy) in front of muud" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}"

# One layer: strip the base image's file capability from caddy (a plain copy
# drops extended attributes, so no setcap tool is needed), create the
# unprivileged user (65532, the same uid as the muu image's distroless
# `nonroot`, so one chown serves both when an operator bind-mounts host
# directories), and hand it the two state directories. Named volumes are
# seeded from the image INCLUDING ownership, so /data and /config come up
# writable by 65532 with no init step.
RUN cp /usr/bin/caddy /usr/bin/caddy.nocap \
 && mv /usr/bin/caddy.nocap /usr/bin/caddy \
 && chmod 0755 /usr/bin/caddy \
 && addgroup -S -g 65532 muu \
 && adduser -S -D -H -u 65532 -G muu -h /data -s /sbin/nologin muu \
 && mkdir -p /data/caddy /config/caddy \
 && chown -R 65532:65532 /data /config \
 && rm -f /usr/share/caddy/index.html

COPY deploy/Caddyfile /etc/caddy/Caddyfile
COPY --chmod=0755 web/docker/entrypoint.sh /usr/local/bin/muu-web-entrypoint
COPY --from=web /src/web/dist /srv/muu-pwa
COPY --from=web /out/doc /usr/share/doc/muu

USER 65532:65532

# 80: ACME HTTP-01 and the redirect to HTTPS. 443: the app (TCP; UDP for
# HTTP/3). The base image's 2019 (admin API) is not used: the Caddyfile turns
# the admin API off.
EXPOSE 80 443 443/udp

# The base image declares VOLUME /config /data already; restated for clarity.
VOLUME ["/data", "/config"]

# Loopback-only health listener of deploy/Caddyfile. start-period covers the
# first certificate issuance, which happens in the background and does not
# block this probe.
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --retries=3 \
  CMD ["wget", "-q", "-T", "4", "-O", "/dev/null", "http://127.0.0.1:8081/healthz"]

ENTRYPOINT ["/usr/local/bin/muu-web-entrypoint"]
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
