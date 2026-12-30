# The image ghcr.io/otfabric/adsctl: the binary of a release and the example of the
# documentation, and nothing else. The context has <arch>/adsctl for each platform:
# "make image" and the release workflow put them there.
FROM gcr.io/distroless/static-debian12:nonroot@sha256:afa5c872c891853ca7fcf1f12c3edb23f7eeef36189728842dd51042ff57f7ab
ARG TARGETARCH
COPY ${TARGETARCH}/adsctl /adsctl
COPY example /example
COPY licenses /licenses
USER 65532:65532
EXPOSE 48898
HEALTHCHECK --interval=10s --timeout=10s --retries=3 CMD ["/adsctl", "serve", "--check"]
ENTRYPOINT ["/adsctl"]
CMD ["--help"]
