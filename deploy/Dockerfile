# SPDX-License-Identifier: GPL-3.0-or-later
#
# Runnel's image (D57; docs/02-architecture.md, section 11.2). The release
# workflow builds it from the binary it has just built and tested, and
# publishes it as ghcr.io/gureetk/runnel. To build one from a release, put
# that release's runnel-linux-amd64, checked against its SHA256SUMS, beside
# this file, and run there:
#
#   docker build --build-arg RUNNEL_VERSION=v0.4.0 -t runnel:v0.4.0 .
FROM alpine:3.24
ARG RUNNEL_VERSION=dev
# ffmpeg and ffprobe, built with VA-API; Intel's VA-API driver (iHD, D50);
# the time zones, for TZ. The server runs as runnel, uid and gid 8610, and
# keeps its data in /var/lib/runnel, which only it may read.
RUN apk add --no-cache ffmpeg intel-media-driver tzdata \
 && addgroup -S -g 8610 runnel \
 && adduser -S -D -H -u 8610 -G runnel -h /var/lib/runnel -s /sbin/nologin runnel \
 && mkdir -m 700 /var/lib/runnel \
 && chown runnel:runnel /var/lib/runnel
COPY --chmod=755 runnel-linux-amd64 /usr/local/bin/runnel
# As the unit has them, and RUNNEL_INSTALL, so that the web interface says
# how to update a container.
ENV RUNNEL_DATA=/var/lib/runnel GOMEMLIMIT=64MiB RUNNEL_INSTALL=container
LABEL org.opencontainers.image.title=Runnel \
      org.opencontainers.image.source=https://github.com/gureetk/runnel \
      org.opencontainers.image.licenses=GPL-3.0-or-later \
      org.opencontainers.image.version=$RUNNEL_VERSION
USER runnel
VOLUME /var/lib/runnel
EXPOSE 8610
# Whether the server answers, asked at its own RUNNEL_LISTEN. A start may
# check the encoders and migrate the database before it answers: what fails
# in its first two minutes does not count.
HEALTHCHECK --interval=30s --timeout=5s --start-period=2m --retries=3 \
    CMD ["/usr/local/bin/runnel", "health"]
ENTRYPOINT ["/usr/local/bin/runnel"]
CMD ["serve"]
