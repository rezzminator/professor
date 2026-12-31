# pfm-dev — the ONE dev+e2e image: a fresh machine per run for building and
# testing Professor's compiled projects inside the fence
# (docs/dev/isolated-dev-foundation.md).
# The worktree is edited on the HOST; this container only builds and tests it.
# Two targets over one base: `pfm-sim` (the real-simulation fence: the base plus
# a real Google Chrome and a display) and `pfm-dev` (build, test, e2e). pfm-dev
# is the LAST stage, so an untargeted `docker build` of this file still
# produces pfm-dev, never the Chrome image.
FROM ubuntu:24.04@sha256:541f4bc68ba6724c7bbf055e3f8e9fd1be134f690a5521a22e7904249ed82f09 AS pfm-base
# A network that blocks archive.ubuntu.com names its mirror in PFM_APT_MIRROR (an
# Ubuntu archive URL such as https://mirror.example/ubuntu); every Ubuntu archive
# and security URI in the apt sources (deb822 ubuntu.sources on 24.04, a legacy
# sources.list on older bases) points at it before the first apt-get. An arm64
# base reads ports.ubuntu.com/ubuntu-ports, a separate archive: it points at the
# mirror's ubuntu-ports beside it (https://mirror.example/ubuntu-ports).
ARG PFM_APT_MIRROR=
RUN if [ -n "$PFM_APT_MIRROR" ]; then \
      for f in /etc/apt/sources.list /etc/apt/sources.list.d/*.sources; do \
        [ ! -f "$f" ] || sed -i -E "s#https?://[A-Za-z0-9.-]+\.ubuntu\.com/ubuntu(-ports)?/?#${PFM_APT_MIRROR%/}\1/#g" "$f"; \
      done; \
    fi
# The converter sidecar's OCR stack (OpenCV) loads these system libraries on
# import, and `pfm install` stages its models on any fence image. gcc and
# libc6-dev are the C toolchain `go test -race` needs (the race runtime is
# cgo): CGO_ENABLED stays 0 below, so every build stays static, and the gate's
# race step (infra/fence/checks.sh checks_pfm_race) turns cgo on for itself.
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates curl git jq make zsh tmux python3 python3-yaml xz-utils rsync sqlite3 tcpdump iproute2 \
    libgl1 libglib2.0-0 libxcb1 \
    gcc libc6-dev strace ripgrep lsof \
 && rm -rf /var/lib/apt/lists/* \
 && ln -sfn /usr/share/zoneinfo/Etc/UTC /etc/localtime
# A network whose TLS interception proxy re-signs HTTPS with a private root CA
# hands its CA certificates in PFM_EXTRA_CA_PEM_B64 (one line of base64 PEM,
# infra/fence/local-env.sh from PFM_EXTRA_CA_CERTS); each certificate joins the
# system store before the first HTTPS download, one .crt per certificate as
# update-ca-certificates expects. Empty leaves the store unchanged.
ARG PFM_EXTRA_CA_PEM_B64=
RUN if [ -n "$PFM_EXTRA_CA_PEM_B64" ]; then \
      printf '%s' "$PFM_EXTRA_CA_PEM_B64" | base64 -d \
        | awk '/-----BEGIN CERTIFICATE-----/ { n++; f = 1 } f { print > ("/usr/local/share/ca-certificates/pfm-extra-ca-" n ".crt") } /-----END CERTIFICATE-----/ { f = 0 }' \
      && ls /usr/local/share/ca-certificates/pfm-extra-ca-*.crt >/dev/null \
      && update-ca-certificates; \
    fi
# Tools that keep their own CA list read the system store: Node (npm) through
# NODE_EXTRA_CA_CERTS, uv and the harvester's standalone Python through
# SSL_CERT_FILE; curl, git, Go and Ubuntu's python3 read it already.
ENV NODE_EXTRA_CA_CERTS=/etc/ssl/certs/ca-certificates.crt \
    SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
# Go pinned to pfm/go.mod — bump both together or the fence tests a different compiler.
ARG GO_VERSION=1.27.5
ARG TARGETARCH
RUN case "${TARGETARCH}" in amd64|arm64) ;; *) echo "unsupported build architecture: ${TARGETARCH}" >&2; exit 1 ;; esac \
 && curl -fsSL "https://go.dev/dl/go${GO_VERSION}.linux-${TARGETARCH}.tar.gz" | tar -C /usr/local -xz
# golang/go PR 83102's runtime guard, until a Go release carries it (infra/fence/go-runtime-patch.sh).
COPY go-runtime-patch.sh go-runtime-patch.diff /opt/pfm-tools/
RUN bash /opt/pfm-tools/go-runtime-patch.sh /usr/local/go
# shellcheck, rumdl and Node: the pinned, checksum-verified installs CI's Linux gate jobs run too
# (infra/fence/pinned-tools.sh holds every version and digest).
COPY pinned-tools.sh /opt/pfm-tools/
RUN bash /opt/pfm-tools/pinned-tools.sh /usr/local shellcheck rumdl node
# Plugin checks (scripts/check/plugin.sh) run as this ordinary user, with a newer Node and the claude CLI in
# /opt/plugin-tools, first on their PATH alone; every other fence run is root on the Node above.
RUN useradd --create-home --uid 1500 --shell /bin/bash plugin \
 && bash /opt/pfm-tools/pinned-tools.sh /opt/plugin-tools node-plugins
ENV HOME=/root \
    LANG=C.UTF-8 \
    PATH=/usr/local/go/bin:/root/.local/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin \
    CGO_ENABLED=0
# Pinned developer tools (infra/fence/tools.env) — the same versions `make tools`
# installs on the host, so a lint verdict is the same on both sides of the fence.
COPY tools.env tools.sh /opt/pfm-tools/
COPY jscpd/ /opt/pfm-tools/jscpd/
# A network that blocks registry.npmjs.org names its mirror in PFM_NPM_REGISTRY;
# npm rewrites the lockfile's registry.npmjs.org URLs to it, integrity unchanged.
ARG PFM_NPM_REGISTRY=
# The installs' own caches go in the RUN that made them, else the image carries them: a run reads /cache.
RUN if [ -n "$PFM_NPM_REGISTRY" ]; then export NPM_CONFIG_REGISTRY="$PFM_NPM_REGISTRY"; fi \
 && TOOLS_BIN=/usr/local/bin bash /opt/pfm-tools/tools.sh \
 && rm -rf /root/.cache /root/go /root/.npm
# The claude CLI the plugins' checks validate with, at the version their ci.yml pins.
ARG CLAUDE_CODE_VERSION=2.1.355
RUN if [ -n "$PFM_NPM_REGISTRY" ]; then export NPM_CONFIG_REGISTRY="$PFM_NPM_REGISTRY"; fi \
 && PATH="/opt/plugin-tools/bin:$PATH" npm install -g --prefix /opt/plugin-tools "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && PATH="/opt/plugin-tools/bin:$PATH" claude --version \
 && rm -rf /root/.npm
WORKDIR /worktree
# Every image built from this file, by any builder (compose, a plain
# `docker build`), carries
# the fence label; fence housekeeping prunes dangling images by it
# (infra/fence/housekeeping.sh).
LABEL pfm.fence=1

# pfm-sim — the real-simulation fence: the base plus what a real
# desktop brings to live traffic — Google Chrome (patchright's `chrome` channel
# launches only Google Chrome; Chromium reports MISSING by design) and real
# fonts so pages render as they do for a person; the browser runs headless
# only, so the image carries no display. `dev.sh iso sim`
# is the entry point. Google's apt repo serves amd64 and arm64 and keeps only
# the current release, so Chrome is the one unpinned tool here: the image
# prints its version at build time and every sim run prints it in the proof line.
FROM pfm-base AS pfm-sim
RUN apt-get update && apt-get install -y --no-install-recommends \
    fonts-liberation fonts-noto-core fonts-noto-cjk fonts-noto-color-emoji \
 && install -d -m 0755 /etc/apt/keyrings \
 && curl -fsSL https://dl.google.com/linux/linux_signing_key.pub -o /etc/apt/keyrings/google-chrome.asc \
 && echo "deb [signed-by=/etc/apt/keyrings/google-chrome.asc] https://dl.google.com/linux/chrome/deb/ stable main" \
      > /etc/apt/sources.list.d/google-chrome.list \
 && apt-get update && apt-get install -y --no-install-recommends google-chrome-stable \
 && rm -rf /var/lib/apt/lists/* \
 && google-chrome-stable --version

# pfm-dev carries the pinned real headless Herdr.
FROM pfm-base AS pfm-dev
RUN bash /opt/pfm-tools/pinned-tools.sh /usr/local herdr
