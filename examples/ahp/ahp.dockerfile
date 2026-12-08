# syntax=docker/dockerfile:1
FROM dhi.io/node:24-debian13-dev AS build
USER root
WORKDIR /opt/ahp
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-audit --no-fund

# Node and flock are private to this helper. An overlay must not replace a
# workload's Node or depend on one happening to exist on its PATH. Relocating
# the C++ runtime with an RPATH also avoids exporting LD_LIBRARY_PATH to ACP
# children. The loader and libc remain the composed glibc base's contract.
RUN apt-get update \
 && apt-get install -y --no-install-recommends patchelf util-linux \
 && rm -rf /var/lib/apt/lists/* /var/cache/apt/archives/*.deb \
 && mkdir -p /out/opt/ahp/bin /out/opt/ahp/lib /out/usr/local/bin \
 && cp /usr/bin/node /out/opt/ahp/bin/node \
 && cp /usr/bin/flock /out/opt/ahp/bin/flock \
 && for library in libstdc++.so.6 libgcc_s.so.1; do \
      path=$(ldd /usr/bin/node | awk -v name="$library" '$1 == name {print $3}'); \
      if [ -n "$path" ]; then cp -L "$path" /out/opt/ahp/lib/; fi; \
    done \
 && patchelf --set-rpath '$ORIGIN/../lib' /out/opt/ahp/bin/node \
 && cp -a /opt/ahp/node_modules /out/opt/ahp/ \
 && cp package.json package-lock.json /out/opt/ahp/
COPY scripts/discover.mjs /out/opt/ahp/scripts/discover.mjs
COPY --chmod=0755 scripts/ahp-gateway /out/usr/local/bin/ahp-gateway
# npm archives can retain publisher UIDs. Keep every overlay path root-owned
# and stay out of /home so a workload's mounted home keeps its ownership.
RUN chown -R 0:0 /out

FROM scratch AS overlay
COPY --from=build /out /

# This base has no Node. The test target uses the actual overlay files and
# runs offline as the workload user, including the shipped launcher.
FROM dhi.io/debian-base:trixie-dev AS test
USER root
COPY --from=overlay / /
COPY scripts/*.test.mjs scripts/fake-acp.mjs /opt/ahp/scripts/
# Recovery is source-forwarded from the host, so only the test image carries
# its source. Exercise the same command without adding it to the overlay.
COPY scripts/restart.mjs /opt/ahp/scripts/restart.mjs
COPY ahp.yaml /opt/ahp/ahp.yaml
RUN ! command -v node \
 && mkdir -p /home/agent \
 && chown 1000:1000 /home/agent
USER 1000:1000
ENV HOME=/home/agent
WORKDIR /home/agent
ENTRYPOINT ["/opt/ahp/bin/node", "--test", "/opt/ahp/scripts/discover.test.mjs", "/opt/ahp/scripts/gateway.test.mjs", "/opt/ahp/scripts/restart.test.mjs"]

# The Kit frontend exports a mixin's delta from its final FROM. An alias
# of the populated overlay would yield an empty delta and lose the helper.
FROM scratch
COPY --from=overlay / /
