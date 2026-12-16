# Moov Mail — moovd container image (ghcr.io/gruponu/moov: moovd + moovctl).
#
# Multi-stage, and deliberately built from the VENDORED tree: `go build -mod=vendor`
# needs no network at all, so the binaries cannot be changed by an upstream
# module disappearing or being retagged. It is also the only honest way to ship
# go-imap/v2, which is pinned by commit and carries Moov's own patch set
# (patches/README.md) — a proxy fetch would silently drop those patches. CI
# proves vendor/ is exactly what go.sum plus the patch set produce (ci.yml,
# job `vendor`).
#
# Reproducibility, stated precisely. Both base images are pinned by DIGEST (a
# tag can be repointed; a digest cannot), the Go toolchain is fixed, and the
# build uses -trimpath with no VCS stamping, so the same commit and the same
# build arguments (VERSION, COMMIT, BUILD_DATE) produce the same binaries. The
# IMAGE bytes are a different matter: layer timestamps and file metadata are
# not normalized here, so two builds of one commit are equivalent but not
# guaranteed bit-identical. Trust in a release image rests on its signature and
# provenance attestation (.github/workflows/release.yml), not on rebuilding it.
#
# The runtime is distroless/static: no shell, no package manager, no libc to
# patch. moovd is a static Go binary, so nothing else is needed, and an attacker
# who reaches code execution finds no tools to pivot with.
#
# Multi-arch (linux/amd64, linux/arm64): the build stage runs on the BUILDER's
# platform and cross-compiles (CGO is off, so Go needs nothing else). Only the
# runtime stage is per-target, and it runs no commands — so an arm64 image is
# built natively fast, with no emulation.

# ---------------------------------------------------------------------------
# Build stage
# ---------------------------------------------------------------------------
# golang:1.27.5-bookworm, the multi-arch index digest. Pinned to the exact Go
# release CI builds with (GO_VERSION in .github/workflows/ci.yml); both move
# together when Go ships a security release, and Dependabot (docker ecosystem)
# proposes the digest bumps.
FROM --platform=$BUILDPLATFORM golang:1.27.5-bookworm@sha256:d4287285014a0f2664e06158c254c19ac707abbdc2120e66cf6a5b6b6d29ed8f AS build

WORKDIR /src

# The vendored tree makes the build hermetic, so the whole source is copied in
# one layer: there is no `go mod download` step whose cache would be worth
# preserving separately.
COPY . .

# Build metadata, stamped into internal/version so a running container can be
# traced back to a commit. Passed in by the build command; they default to
# "unknown" rather than failing, so a plain `docker build .` still works.
ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

# Set by BuildKit for each platform of a multi-platform build.
ARG TARGETOS=linux
ARG TARGETARCH

# CGO is off: it is what makes the binary static, which is what lets the runtime
# stage be distroless/static rather than a distro with a libc.
#
# -trimpath keeps absolute build paths out of the binary (reproducibility and a
# small information leak closed); -w -s drop DWARF and the symbol table, which
# roughly halves the binary and removes nothing a production stack trace needs
# (Go panics carry their own line tables).
ENV CGO_ENABLED=0 GOFLAGS=-mod=vendor
RUN export GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
 && for cmd in moovd moovctl; do \
      go build \
        -trimpath \
        -ldflags "-w -s \
          -X github.com/GrupoNU/moov/internal/version.Version=${VERSION} \
          -X github.com/GrupoNU/moov/internal/version.Commit=${COMMIT} \
          -X github.com/GrupoNU/moov/internal/version.Date=${BUILD_DATE}" \
        -o "/out/${cmd}" "./cmd/${cmd}" || exit 1; \
    done

# Third-party license notices of exactly what the binaries link, for the
# target platform (tools/thirdpartylicenses; NOTICE explains the layout). The
# tool itself is built for the builder's platform — it runs here — and asks
# `go list` about the TARGET through GOOS/GOARCH. It fails the build if a
# linked module ships no license file.
RUN go build -o /tmp/thirdpartylicenses ./tools/thirdpartylicenses \
 && GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" \
      /tmp/thirdpartylicenses -out /out/doc/third_party/go ./cmd/moovd ./cmd/moovctl \
 && cp LICENSE NOTICE /out/doc/

# An empty directory for the runtime stage to copy in as the blob root and the
# branding directory. It has to be built HERE because the distroless runtime
# has no mkdir to make it with.
RUN mkdir -p /blobroot

# ---------------------------------------------------------------------------
# Runtime stage
# ---------------------------------------------------------------------------
# distroless/static-debian12:nonroot, the multi-arch index digest: CA
# certificates (moovd speaks TLS to Dovecot and to the Mailcow API),
# /etc/passwd with a nonroot user, tzdata, and nothing else.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab

ARG VERSION=dev
ARG COMMIT=unknown
ARG BUILD_DATE=unknown

# OCI annotations, so `docker inspect` answers "what is this" without the
# registry. The release workflow sets the same keys from docker/metadata-action.
LABEL org.opencontainers.image.title="moov" \
      org.opencontainers.image.description="Moov Mail: moovd (sync engine and JMAP server) and moovctl" \
      org.opencontainers.image.licenses="AGPL-3.0-or-later" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${COMMIT}" \
      org.opencontainers.image.created="${BUILD_DATE}"

# The blob root, created in the image and OWNED BY nonroot.
#
# This line is load-bearing and was found the hard way. Docker seeds an empty
# named volume from the image's directory at that path — including its owner. If
# the path does not exist in the image, the volume is created root-owned, and a
# container running as uid 65532 then fails its first blob write with EACCES
# while every other part of the daemon looks healthy. Creating it here with the
# right owner makes the volume inherit that ownership instead.
#
# distroless has no shell and no mkdir, so this uses COPY --chown from a stage
# that does have them: build (debian) prepares the empty directory.
COPY --from=build --chown=nonroot:nonroot /blobroot /var/lib/moov/blobs

# Declared so a deployment that forgets to mount a volume gets an anonymous one
# rather than writing blobs into the container's writable layer, where they would
# vanish on the next `docker compose up -d --force-recreate`.
VOLUME ["/var/lib/moov/blobs"]

# The per-domain branding directory (MOOV_BRANDING_DIR), owned by nonroot for
# the same reason as the blob root: a named volume mounted here inherits this
# owner, and the brand panel and `moovctl branding set` write into it. A
# root-owned volume fails those writes with "permission denied".
COPY --from=build --chown=nonroot:nonroot /blobroot /etc/moov/branding

# License, NOTICE and the third-party notices (root-owned, read-only to the
# daemon: nothing at runtime needs to write them).
COPY --from=build /out/doc /usr/share/doc/moov

COPY --from=build /out/moovd /usr/local/bin/moovd
COPY --from=build /out/moovctl /usr/local/bin/moovctl

# nonroot (uid 65532) comes from the base image. moovd binds 8620 and 8080 —
# both above 1024, so no capability is needed to drop.
USER nonroot:nonroot

# Documentation only (nothing is published to the host; the deploy compose keeps
# every port on internal networks — see deploy/README.md).
#   8620  JMAP API (RFC 8620, the mnemonic)
#   8080  operational HTTP: /healthz, /metrics
EXPOSE 8620 8080

ENTRYPOINT ["/usr/local/bin/moovd"]
