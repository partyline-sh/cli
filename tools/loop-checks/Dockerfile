# Checks for loops that touch Go, the relay and the phone app, with no network at check time.
# Build from the repository root: docker build -t partyline-checks:go1.26.10-node24-1 -f tools/loop-checks/Dockerfile .
FROM node:24-bookworm AS node
FROM golang:1.26.10-bookworm
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -s ../lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm && ln -s ../lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && apt-get update && apt-get install -y --no-install-recommends tmux locales-all procps lsof && rm -rf /var/lib/apt/lists/*
COPY mobile/package.json mobile/package-lock.json /opt/checks/mobile/
COPY relay/package.json relay/package-lock.json /opt/checks/relay/
RUN cd /opt/checks/mobile && npm ci --no-audit --no-fund --ignore-scripts && cd ../relay && npm ci --no-audit --no-fund
# tmux and git need the checking user to have a name.
ARG UID=501
RUN useradd --no-create-home --uid "$UID" --shell /bin/sh checks || true
ENV LANG=C.UTF-8 TERM=xterm-256color
