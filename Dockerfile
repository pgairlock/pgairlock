# Release image, assembled by GoReleaser (dockers_v2) from the prebuilt static binary.
# Distroless static base, non-root user, no shell.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETPLATFORM
COPY ${TARGETPLATFORM}/pgairlock /usr/local/bin/pgairlock
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/pgairlock"]
CMD ["--help"]
