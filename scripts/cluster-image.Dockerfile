# Build for the x86-64 Linux worker with an empty context:
# docker build --platform linux/amd64 -t partyline-cluster-browser - < scripts/cluster-image.Dockerfile
FROM debian:trixie-slim@sha256:ab3b3c8c5159eebfca4376430132d53c4d425f869c765ecbe47177a030da575d AS codex
ADD --checksum=sha256:8e5c8e15326c377a93e4fc713120dfe3c3bb0f29582ec89d053ac8c36fb29052 https://registry.npmjs.org/@openai/codex/-/codex-0.174.0-linux-x64.tgz /codex.tgz
RUN mkdir /opt/codex && tar xzf /codex.tgz -C /opt/codex --strip-components=3 package/vendor/x86_64-unknown-linux-musl

FROM debian:trixie-slim@sha256:ab3b3c8c5159eebfca4376430132d53c4d425f869c765ecbe47177a030da575d
RUN apt-get update && apt-get install -y --no-install-recommends \
        ca-certificates chromium chromium-sandbox fonts-liberation git python3 curl \
    && rm -rf /var/lib/apt/lists/*
COPY --from=codex /opt/codex /opt/codex
RUN ln -s /opt/codex/bin/codex /usr/local/bin/codex && ln -s /opt/codex/codex-path/rg /usr/local/bin/rg
ENV PARTYLINE_TEST_CHROME=/usr/lib/chromium/chromium
USER 65534:65534
